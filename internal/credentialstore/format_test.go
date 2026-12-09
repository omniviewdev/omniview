package credentialstore

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// lengthPrefixed is a text field as the format writes it into associated data: a two byte length, then the text.
func lengthPrefixed(s string) []byte {
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(s))), s...)
}

func TestTheFileIsTheBytesTheFormatDocumentsAndItsCryptographyIsTheDocumentedOne(t *testing.T) {
	// Everything below is written against format.go and the stdlib alone, not against the code under
	// test: it is what a second implementation of the format would do.
	custodyKey := bytes.Repeat([]byte{0x11}, 32)
	f := newFixture(t)
	f.custody.fixed = custodyKey
	f.put(withMeta(record("db-1", "kubernetes", KindCredential, "s3cret"), "account", "ops"))
	data := f.storeBytes()
	keyID := string(f.custody.keyIDs()[0])

	// The header.
	require.Equal(t, "OVCREDS\x00", string(data[0:8]), "magic")
	require.Equal(t, []byte{0, 2}, data[8:10], "format version 2, big endian: the version that a new store is made in")
	storeID := data[10:26]
	require.NotEqual(t, make([]byte, 16), storeID, "a random store id")
	require.Equal(t, uint64(1), binary.BigEndian.Uint64(data[26:34]), "generation 1")
	require.Equal(t, byte(16), data[34], "the length of the custody kind")
	require.Equal(t, "development-file", string(data[35:51]), "the custody kind")
	require.Equal(t, keyID, string(data[51:83]), "the key id: 32 hex characters")
	require.Equal(t, uint32(1), binary.BigEndian.Uint32(data[83:87]), "one record")

	// The record.
	at := 87
	field := func() string {
		size := int(data[at])
		text := string(data[at+1 : at+1+size])
		at += 1 + size
		return text
	}
	require.Equal(t, "db-1", field(), "id")
	require.Equal(t, "kubernetes", field(), "owner, in the clear")
	require.Equal(t, "credential", field(), "kind, in the clear")
	wrapped := data[at : at+60]
	at += 60
	payloadSize := int(binary.BigEndian.Uint32(data[at : at+4]))
	at += 4
	payload := data[at : at+payloadSize]
	at += payloadSize
	require.Equal(t, len(data)-32, at, "the tag, and nothing else, follows the last record")
	tag := data[at:]

	// The file tag: HMAC-SHA-256, keyed by HKDF-SHA-256 of the custody key with the store id as salt.
	tagKey, err := hkdf.Key(sha256.New, custodyKey, storeID, "omniview/credentialstore/v1/file-tag-key", 32)
	require.NoError(t, err)
	mac := hmac.New(sha256.New, tagKey)
	mac.Write([]byte("omniview/credentialstore/v1/file-tag"))
	mac.Write(data[:len(data)-32])
	require.True(t, hmac.Equal(mac.Sum(nil), tag), "the tag covers the label and every byte before it")

	// The wrap: AES-256-GCM under the custody key, with the documented associated data.
	block, err := aes.NewCipher(custodyKey)
	require.NoError(t, err)
	wrapAEAD, err := cipher.NewGCM(block)
	require.NoError(t, err)
	version := []byte{0, 2}
	wrapData := bytes.Join([][]byte{
		lengthPrefixed("omniview/credentialstore/v1/wrap"), version, storeID, lengthPrefixed(keyID), lengthPrefixed("db-1"),
	}, nil)
	dataKey, err := wrapAEAD.Open(nil, wrapped[:12], wrapped[12:], wrapData)
	require.NoError(t, err, "the wrap opens under the documented associated data")
	require.Len(t, dataKey, 32)
	_, err = wrapAEAD.Open(nil, wrapped[:12], wrapped[12:], wrapData[:len(wrapData)-1])
	require.Error(t, err, "and under no other")

	// The payload: AES-256-GCM under the data key, bound to the owner and the kind as well.
	dataBlock, err := aes.NewCipher(dataKey)
	require.NoError(t, err)
	payloadAEAD, err := cipher.NewGCM(dataBlock)
	require.NoError(t, err)
	payloadData := bytes.Join([][]byte{
		lengthPrefixed("omniview/credentialstore/v1/payload"), version, storeID, lengthPrefixed(keyID),
		lengthPrefixed("db-1"), lengthPrefixed("kubernetes"), lengthPrefixed("credential"),
	}, nil)
	plain, err := payloadAEAD.Open(nil, payload[:12], payload[12:], payloadData)
	require.NoError(t, err, "the payload opens under the documented associated data")

	// The plaintext: the whole record.
	assert.Equal(t, append([]byte{4}, "db-1"...), plain[:5], "the id")
	assert.Equal(t, append([]byte{10}, "kubernetes"...), plain[5:16], "the owner")
	assert.Equal(t, append([]byte{10}, "credential"...), plain[16:27], "the kind")
	var updated time.Time
	require.NoError(t, updated.UnmarshalBinary(plain[27:42]), "the time, in 15 bytes")
	assert.True(t, updated.Equal(time.Date(2026, time.December, 1, 9, 0, 1, 0, time.UTC)))
	assert.Equal(t, []byte{0, 1}, plain[42:44], "one meta entry")
	assert.Equal(t, append([]byte{7}, "account"...), plain[44:52])
	assert.Equal(t, append([]byte{0, 3}, "ops"...), plain[52:57])
	assert.Equal(t, []byte{0, 0, 0, 6}, plain[57:61], "the length of the secret")
	assert.Equal(t, "s3cret", string(plain[61:]))
}

func TestAnImageIsWrittenAndParsedBackByteForByte(t *testing.T) {
	for name, f := range map[string]*fixture{"one record": small(t), "three records": three(t)} {
		t.Run(name, func(t *testing.T) {
			data := f.storeBytes()
			image, err := parseFile(data, maxFileBytes)
			require.NoError(t, err)

			again := append(image.encode(), data[len(data)-fileTagSize:]...)

			assert.True(t, bytes.Equal(data, again), "what is accepted is written back as it was")
			assert.Len(t, f.image().entries, len(image.entries))
		})
	}
	empty := &fileImage{header: small(t).image().header, entries: nil}
	data := append(empty.encode(), make([]byte, fileTagSize)...)
	parsed, err := parseFile(data, maxFileBytes)
	require.NoError(t, err, "a store with no record is a file")
	assert.Empty(t, parsed.entries)
	assert.Len(t, data, minFileBytes+len(empty.header.custody)-1)
}

func TestTheLargestRecordFitsWhatTheParserAllows(t *testing.T) {
	// If the bounds of the parser were tighter than what a Put accepts, a valid store could not be opened again.
	f := small(t)
	worst := worstCaseRecord()

	made := sealed(t, f.material(), f.image(), worst)

	assert.LessOrEqual(t, len(made.payload), maxPayloadBytes)
	assert.LessOrEqual(t, made.size(), maxEntryBytes)
	assert.Len(t, made.wrapped, wrappedKeySize)
}

func TestTheRecordPlaintextIsParsedStrictly(t *testing.T) {
	rec := withMeta(record("id", "owner", KindCredential, "secret"), "a", "1", "b", "2")
	rec.Updated = time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC)
	plain, err := encodeRecord(&rec)
	require.NoError(t, err)

	decoded, err := decodeRecord(plain)
	require.NoError(t, err)
	assert.True(t, sameRecord(rec, decoded))
	assert.True(t, rec.Updated.Equal(decoded.Updated))

	for length := range plain {
		_, err = decodeRecord(plain[:length])
		require.ErrorIs(t, err, ErrRecordDamaged, "cut to %d of %d bytes", length, len(plain))
	}
	_, err = decodeRecord(append(slices.Clone(plain), 0))
	require.ErrorIs(t, err, ErrRecordDamaged, "a byte too many")

	metaAt := 3 + len(rec.ID) + len(rec.Owner) + len(rec.Kind) + updatedBytes + 2
	reorder := slices.Clone(plain)
	reorder[metaAt+1], reorder[metaAt+1+1+1+2+1] = reorder[metaAt+1+1+1+2+1], reorder[metaAt+1] // The keys a and b swapped.
	_, err = decodeRecord(reorder)
	require.ErrorIs(t, err, ErrRecordDamaged, "meta keys out of order, which encodeRecord never writes")

	duplicate := slices.Clone(plain)
	duplicate[metaAt+1+1+1+2+1] = duplicate[metaAt+1]
	_, err = decodeRecord(duplicate)
	require.ErrorIs(t, err, ErrRecordDamaged, "a meta key twice")

	badKind := slices.Clone(plain)
	badKind[3+len(rec.ID)+len(rec.Owner)] = 'X'
	_, err = decodeRecord(badKind)
	require.ErrorIs(t, err, ErrRecordDamaged, "a kind that is not one")
}

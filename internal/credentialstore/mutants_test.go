package credentialstore

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// testKeys is a key set and the header of a store made for a test that works below the Store.
func testKeys(t *testing.T) (*keySet, header) {
	t.Helper()
	h := header{
		version: formatVersion, storeID: [storeIDSize]byte{9}, generation: 1,
		custody: keycustody.KindDevelopmentFile, keyID: keycustody.NewKeyID(),
	}
	keys, err := newKeySet(bytes.Repeat([]byte{0x33}, keycustody.KeySize), h.storeID)
	require.NoError(t, err)
	return keys, h
}

// testTime is the time a record made by a test below the Store was put at.
func testTime() time.Time { return time.Date(2026, time.December, 1, 9, 0, 0, 0, time.UTC) }

// The clear id, owner and kind of an entry are bound by the seals, so only someone who has the key can make
// an entry whose sealed ones differ from them. The store still refuses it.
func TestASealedIDOwnerOrKindThatIsNotTheClearOneIsRefused(t *testing.T) {
	keys, h := testKeys(t)
	for name, inner := range map[string]Record{
		"id":    record("other-id", "alpha", KindCredential, "the-secret"),
		"owner": record("r1", "other-owner", KindCredential, "the-secret"),
		"kind":  record("r1", "alpha", KindBinding, "the-secret"),
	} {
		t.Run(name, func(t *testing.T) {
			inner.Updated = testTime()
			plain, err := encodeRecord(&inner)
			require.NoError(t, err)
			dataKey := bytes.Repeat([]byte{0x44}, dataKeySize)
			payloadAEAD, err := newDataAEAD(dataKey)
			require.NoError(t, err)
			forged := entry{
				id: "r1", owner: "alpha", kind: KindCredential,
				wrapped: sealWithRandomNonce(keys.wrap, dataKey, h.wrapData("r1")),
				payload: sealWithRandomNonce(payloadAEAD, plain, h.payloadData("r1", "alpha", KindCredential)),
			}

			_, err = keys.open(&h, &forged)

			require.ErrorIs(t, err, ErrRecordDamaged, "the sealed %s is not the clear one", name)
		})
	}
}

func minimalEntries(count int) []entry {
	entries := make([]entry, 0, count)
	for i := range count {
		entries = append(entries, entry{
			id: fmt.Sprintf("r%04d", i), owner: "o", kind: KindCredential,
			wrapped: make([]byte, wrappedKeySize), payload: make([]byte, minPayloadBytes),
		})
	}
	return entries
}

func TestAFileThatHoldsMoreRecordsThanTheLimitIsMalformedWhateverTheyAre(t *testing.T) {
	keys, h := testKeys(t)
	limit := &fileImage{header: h, entries: minimalEntries(MaxRecords)}
	_, err := parseFile(limit.file(keys), maxFileBytes)
	require.NoError(t, err, "the limit itself is a file")

	over := &fileImage{header: h, entries: minimalEntries(MaxRecords + 1)}
	_, err = parseFile(over.file(keys), maxFileBytes)

	require.ErrorIs(t, err, errMalformed, "one record more is not, though every record in it is well formed and in order")
}

func TestARecordCountThatIsHugeIsRefusedBeforeAnythingIsMadeForIt(t *testing.T) {
	keys, h := testKeys(t)
	data := (&fileImage{header: h, entries: nil}).file(keys)
	at := len(fileMagic) + lenSize16 + storeIDSize + lenSize64 + lenSize8 + len(h.custody) + keycustody.KeyIDLength
	binary.BigEndian.PutUint32(data[at:], 0xFFFFFFFF)
	// The counter is the process's, so a run that something else happens to disturb must not be held against
	// the parser: the least of several runs is what it allocates. A parser that allocated for the count would
	// allocate gigabytes, or fail to, every time.
	least := uint64(math.MaxUint64)
	for range 5 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)

		_, err := parseFile(data, maxFileBytes)

		runtime.ReadMemStats(&after)
		require.ErrorIs(t, err, errMalformed)
		least = min(least, after.TotalAlloc-before.TotalAlloc)
	}
	assert.Less(t, least, uint64(1<<20), "a count that asks for gigabytes was not allocated for")
}

func TestThePlaintextDecoderRefusesALengthBeyondTheLimits(t *testing.T) {
	at := func(secret []byte, meta ...string) Record {
		r := withMeta(record("r1", "alpha", KindCredential, ""), meta...).WithSecret(secret)
		r.Updated = testTime()
		return r
	}
	t.Run("a secret", func(t *testing.T) {
		ok := at(make([]byte, MaxSecretBytes))
		plain, err := encodeRecord(&ok)
		require.NoError(t, err)
		_, err = decodeRecord(plain)
		require.NoError(t, err, "the limit itself decodes")

		over := at(make([]byte, MaxSecretBytes+1))
		plain, err = encodeRecord(&over)
		require.NoError(t, err)
		_, err = decodeRecord(plain)
		require.ErrorIs(t, err, ErrRecordDamaged, "one byte more does not, though the plaintext is well formed")
	})
	t.Run("the metadata", func(t *testing.T) {
		var pairs []string
		for i := range 5 {
			pairs = append(pairs, fmt.Sprintf("key%d", i), string(bytes.Repeat([]byte{'v'}, MaxMetaValueBytes-24)))
		}
		over := at(nil, pairs...)
		plain, err := encodeRecord(&over)
		require.NoError(t, err)
		_, err = decodeRecord(plain)
		require.ErrorIs(t, err, ErrRecordDamaged, "metadata beyond its total is refused though every entry is within its own limit")
	})
}

// Only the key holder can make a plaintext whose time is not the one the encoder writes, and the decoder
// refuses it: what it accepts is what the encoder would write again.
func TestADecoderRefusesATimeThatTheEncoderWouldNotWrite(t *testing.T) {
	rec := record("r1", "alpha", KindCredential, "s")
	rec.Updated = testTime()
	plain, err := encodeRecord(&rec)
	require.NoError(t, err)
	_, err = decodeRecord(plain)
	require.NoError(t, err, "the plaintext the encoder wrote decodes")
	// The time follows the three short strings: version, seconds (8), nanoseconds (4), the zone's offset in minutes (2).
	at := 1 + len(rec.ID) + 1 + len(rec.Owner) + 1 + len(rec.Kind)
	for name, offset := range map[string]uint16{"another zone": 60, "a zone with no offset": 0} {
		t.Run(name, func(t *testing.T) {
			forged := bytes.Clone(plain)
			binary.BigEndian.PutUint16(forged[at+13:], offset)

			_, decodeErr := decodeRecord(forged)

			require.ErrorIs(t, decodeErr, ErrRecordDamaged)
		})
	}
}

func TestEveryBufferThatHeldAKeyOrAPlaintextIsZeroWhenTheCallReturns(t *testing.T) {
	keys, h := testKeys(t)
	seen := map[string][]byte{}
	keys.watch = func(name string, buf []byte) { seen[name] = buf }
	rec := record("r1", "alpha", KindCredential, "a secret that is not zeros")
	rec.Updated = testTime()

	made, err := keys.seal(&h, &rec)
	require.NoError(t, err)
	got, err := keys.open(&h, &made)
	require.NoError(t, err)
	got.Wipe()

	for _, name := range []string{"seal plaintext", "seal data key", "open data key", "open plaintext"} {
		require.Contains(t, seen, name, "the buffer is accounted for")
		assert.NotEmpty(t, seen[name], name)
		assert.True(t, onlyZeros(seen[name]), "%s is wiped when the call returns", name)
	}
}

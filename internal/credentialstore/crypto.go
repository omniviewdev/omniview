package credentialstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
)

// Labels. Each keeps a use of a key apart from every other: the two AEAD labels are
// in the associated data of their seals, the file tag label is the first thing the
// HMAC covers, and the key label is the info of the HKDF that derives the HMAC key.
const (
	labelWrap       = "omniview/credentialstore/v1/wrap"
	labelPayload    = "omniview/credentialstore/v1/payload"
	labelFileTag    = "omniview/credentialstore/v1/file-tag"
	labelFileTagKey = "omniview/credentialstore/v1/file-tag-key"
)

// keySet is what one operation derives from the custody key: the AEAD that wraps
// data keys, which is the custody key itself, and the key of the file tag. It is
// made inside Key.With and wiped before it returns.
type keySet struct {
	wrap   cipher.AEAD
	tagKey [sha256.Size]byte
	// watch is told, by name, of each buffer that held a key or a plaintext, after it is
	// wiped, so that a test can see that it is zero. It is nil in the host.
	watch func(name string, buf []byte)
}

// newKeySet derives the keys an operation needs from the custody key, for the store
// with the given id. The AEAD seals with a random 96-bit nonce that it makes itself
// from crypto/rand, and is used for at most one seal for each rewrite of the store,
// but for the rewrite that Reown makes, which seals one for each record (see maxGeneration).
func newKeySet(custodyKey []byte, storeID [storeIDSize]byte) (*keySet, error) {
	block, err := aes.NewCipher(custodyKey)
	if err != nil {
		return nil, err
	}
	wrap, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	tagKey, err := hkdf.Key(sha256.New, custodyKey, storeID[:], labelFileTagKey, sha256.Size)
	if err != nil {
		return nil, err
	}
	defer clear(tagKey)
	keys := &keySet{wrap: wrap, tagKey: [sha256.Size]byte{}, watch: nil}
	copy(keys.tagKey[:], tagKey)
	return keys, nil
}

// wipe zeroes the file tag key. The AEAD keeps its expanded key until it is
// collected: nothing can wipe that.
func (k *keySet) wipe() { clear(k.tagKey[:]) }

// scrub zeroes a buffer that held a data key or a record's plaintext, and tells a
// watching test which one it was.
func (k *keySet) scrub(name string, buf []byte) {
	clear(buf)
	if k.watch != nil {
		k.watch(name, buf)
	}
}

// tag returns the file tag of body: HMAC-SHA-256 over the label and the bytes.
func (k *keySet) tag(body []byte) []byte {
	mac := hmac.New(sha256.New, k.tagKey[:])
	mac.Write([]byte(labelFileTag))
	mac.Write(body)
	return mac.Sum(nil)
}

// verify reports whether tag is the file tag of body, comparing in constant time.
func (k *keySet) verify(body, tag []byte) bool {
	return hmac.Equal(k.tag(body), tag)
}

// adCapacity is room for the associated data of any seal: more than the longest of them.
const adCapacity = 512

// appendField appends a text field with a two byte length before it, so that no two
// lists of fields have the same bytes.
func appendField(dst []byte, s string) []byte {
	return append(appendLen16(dst, len(s)), s...)
}

// bindings returns the associated data both seals share: label, format version,
// store id and key id.
func (h *header) bindings(label string) []byte {
	ad := make([]byte, 0, adCapacity)
	ad = appendField(ad, label)
	ad = binary.BigEndian.AppendUint16(ad, h.version)
	ad = append(ad, h.storeID[:]...)
	return appendField(ad, string(h.keyID))
}

// wrapData is the associated data of the wrap of a record's data key.
func (h *header) wrapData(id string) []byte {
	return appendField(h.bindings(labelWrap), id)
}

// payloadData is the associated data of the seal of a record's payload.
func (h *header) payloadData(id, owner string, kind Kind) []byte {
	ad := appendField(h.bindings(labelPayload), id)
	ad = appendField(ad, owner)
	return appendField(ad, string(kind))
}

// seal encrypts a record under a data key that is new, random and used for this
// one seal, and wraps the data key under the custody key. Both seals get a new
// random nonce.
func (k *keySet) seal(h *header, record *Record) (entry, error) {
	plain, err := encodeRecord(record)
	if err != nil {
		return entry{}, err
	}
	defer k.scrub("seal plaintext", plain)
	var dataKey [dataKeySize]byte
	_, _ = rand.Read(dataKey[:]) // Read never fails.
	defer k.scrub("seal data key", dataKey[:])
	payloadAEAD, err := newDataAEAD(dataKey[:])
	if err != nil {
		return entry{}, err
	}
	return entry{
		id:      record.ID,
		owner:   record.Owner,
		kind:    record.Kind,
		wrapped: sealWithRandomNonce(k.wrap, dataKey[:], h.wrapData(record.ID)),
		payload: sealWithRandomNonce(payloadAEAD, plain, h.payloadData(record.ID, record.Owner, record.Kind)),
	}, nil
}

// sealWithRandomNonce seals with an AEAD that makes its own random nonce, and puts it
// in front of the ciphertext. The nonce argument of such an AEAD is nil.
func sealWithRandomNonce(aead cipher.AEAD, plaintext, ad []byte) []byte {
	return aead.Seal(nil, nil, plaintext, ad) //nolint:gosec // G407: the AEAD is cipher.NewGCMWithRandomNonce, which makes the nonce.
}

// open unwraps the data key of an entry and opens its payload. A seal that fails
// is ErrRecordDamaged: nothing of the record is returned.
func (k *keySet) open(h *header, e *entry) (Record, error) {
	dataKey, err := k.wrap.Open(nil, nil, e.wrapped, h.wrapData(e.id))
	if err != nil {
		return Record{}, ErrRecordDamaged
	}
	defer k.scrub("open data key", dataKey)
	payloadAEAD, err := newDataAEAD(dataKey)
	if err != nil {
		return Record{}, ErrRecordDamaged
	}
	plain, err := payloadAEAD.Open(nil, nil, e.payload, h.payloadData(e.id, e.owner, e.kind))
	if err != nil {
		return Record{}, ErrRecordDamaged
	}
	defer k.scrub("open plaintext", plain)
	record, err := decodeRecord(plain)
	if err != nil {
		return Record{}, err
	}
	if record.ID != e.id || record.Owner != e.owner || record.Kind != e.kind {
		record.Wipe()
		return Record{}, ErrRecordDamaged
	}
	return record, nil
}

// newDataAEAD returns AES-256-GCM under a data key, with random nonces.
func newDataAEAD(dataKey []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(dataKey)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

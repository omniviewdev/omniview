package credentialstore

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The file, format versions 1 and 2. All integers are big endian.
//
//	header
//	  8   magic "OVCREDS\0"
//	  2   format version, 1 or 2
//	  16  store id: random, fixed for the life of the store
//	  8   generation: 1 for the first file, +1 for every committed rewrite
//	  1   custody kind length k, 1 to 32
//	  k   custody kind: the keycustody.Kind that keyed the file
//	  32  key id: the keycustody.KeyID of the custody key, as 32 lowercase hex characters
//	  4   record count n, at most MaxRecords
//	n records, in strictly ascending byte order of id
//	  1   id length, 1 to MaxIDBytes, then id
//	  1   owner length, 1 to MaxOwnerBytes, then owner
//	  1   kind length, 1 to 16, then kind ("credential" or "binding")
//	  60  wrapped data key: nonce(12) || AES-256-GCM(custody key, data key(32)) || tag(16)
//	  4   payload length p, 28 to the payload limit
//	  p   payload: nonce(12) || AES-256-GCM(data key, record plaintext) || tag(16)
//	tag
//	  32  HMAC-SHA-256 over the file tag label followed by every byte above, keyed by
//	      HKDF-SHA-256(custody key, salt: store id, info: the file tag key label)
//
// Every nonce is 96 random bits from crypto/rand, made by the AEAD for each seal
// (cipher.NewGCMWithRandomNonce); every data key is 256 random bits, new each time
// a record is written. A record that a rewrite does not touch is copied byte for
// byte, so its nonces and data key stay.
//
// Versions. Version 2 has the layout of version 1 to the byte, and differs in the number alone. The number is in the header, in the
// associated data of both seals of every record (below) and so in the tag of the file: a record cannot be opened under the other
// version, so a rewrite that changes the version seals every record again, and a file whose number is changed does not authenticate.
// This build writes version 2 (formatVersion) in a store that it makes, and reads version 1 (legacyFormatVersion) as well. A change that
// is not Reown keeps the version of the file that it rewrites; Reown (reown.go) is the one rewrite that makes a store of version 1 a
// store of version 2. A build that knows version 1 alone takes a file of version 2 for one of a newer version
// (errUnsupportedVersion): it opens nothing of it and removes nothing beside it. The reader of version 1 goes when no store that an
// earlier build wrote can be met any more.
//
// What is authenticated. With the custody key, the tag covers every byte of the
// file but the tag itself: header, ids, owners, kinds, wrapped keys, ciphertexts,
// and so their order, their number and the framing between them. Under the tag,
// each record is authenticated again by the associated data of its two seals, which
// bind it to what it belongs to:
//
//	wrap:    label "wrap", format version, store id, key id, record id
//	payload: label "payload", format version, store id, key id, record id, owner, kind
//
// where a label and a text field are written with a two byte length before them, so
// that no two field lists give the same bytes. A record cannot be moved to another
// store, key, id, owner, kind or format version, and its ciphertexts cannot be
// exchanged with another record's, without a seal failing, whether or not the tag
// is checked. The payload holds the whole record, id, owner and kind included, and
// the three are compared with the clear ones after it is opened.
//
// What is not. Before the key is used nothing is authenticated: the parser reads the
// magic, the version, the custody kind and the key id, which decide the state, and
// a flipped bit there changes the state it reports (a different kind reads as
// LockedKindMismatch, a different key id as LockedKeyMissing) before authentication
// could object; it never makes the store Ready. The clear fields stay readable to
// anyone who has the file: store id, generation, custody kind, key id, the number of
// records, their ids, owners and kinds, and the length of their ciphertexts. Owner
// and kind are in the clear because the seals bind them and because List filters on
// them without opening a record. Meta, Secret and Updated are only in the sealed
// payload. UnauthenticatedIndex lists the ids, owners and kinds for a store whose key is
// not available, and says in its own documentation what that is worth.
//
// What the format does not prevent. Someone who can write the file but does not have
// the key can delete it, and can put back an older file that was valid: the tag does
// not name a generation that the reader should have seen, and nothing outside the
// file does. Rollback and deletion are out of scope, as is anyone who can read the
// key.

// Sizes and limits of the format.
const (
	// formatVersion is the version of the files that a new store is made in and that Reown rewrites a store into; legacyFormatVersion is
	// the one before it, which this build still reads (knownVersion).
	formatVersion       uint16 = 2
	legacyFormatVersion uint16 = 1
	fileMagic                  = "OVCREDS\x00"

	// The sizes of the lengths and integers the file is made of.
	lenSize8  = 1
	lenSize16 = 2
	lenSize32 = 4
	lenSize64 = 8

	storeIDSize    = 16
	dataKeySize    = 32
	nonceSize      = 12
	aeadTagSize    = 16
	wrappedKeySize = nonceSize + dataKeySize + aeadTagSize
	fileTagSize    = sha256.Size

	maxCustodyKindBytes = 32
	minPayloadBytes     = nonceSize + aeadTagSize

	// maxPlaintextBytes is the longest record plaintext the limits allow.
	maxPlaintextBytes = (lenSize8 + MaxIDBytes) + (lenSize8 + MaxOwnerBytes) + (lenSize8 + maxKindBytes) + updatedBytes +
		(lenSize16 + MaxMetaEntries*(lenSize8+lenSize16) + MaxMetaBytes) + (lenSize32 + MaxSecretBytes)
	maxPayloadBytes = nonceSize + maxPlaintextBytes + aeadTagSize

	// headerBytes is the size of the header but for the custody kind.
	headerBytes    = len(fileMagic) + lenSize16 + storeIDSize + lenSize64 + lenSize8 + keycustody.KeyIDLength + lenSize32
	maxHeaderBytes = headerBytes + maxCustodyKindBytes
	maxEntryBytes  = (lenSize8 + MaxIDBytes) + (lenSize8 + MaxOwnerBytes) + (lenSize8 + maxKindBytes) +
		wrappedKeySize + lenSize32 + maxPayloadBytes
	// maxFileBytes is the size of the largest file the store holds, and of the most that is read from a file before
	// it is authenticated: a fixed total, and not the sum of what the other limits allow (MaxRecords records of
	// MaxSecretBytes each would be 128 MiB). A change that would make the file larger is refused with ErrStoreFull
	// (see admit), so that every file the store writes is one that it reads, and a file larger than this is damaged.
	maxFileBytes = 16 << 20
	// minFileBytes is the size of the smallest: a header with a one byte custody kind and no records.
	minFileBytes = headerBytes + 1 + fileTagSize
	// identityBytes is the length of the start of a file that names the store and its
	// generation: the magic, the version, the store id and the generation.
	identityBytes = len(fileMagic) + lenSize16 + storeIDSize + lenSize64

	// maxGeneration bounds the rewrites of one store. Each rewrite wraps at most one
	// data key under the custody key, but for the one that Reown makes, which wraps one for each
	// record, and random 96-bit nonces are safe for 2^32 seals under one key: stopping
	// at 2^31 stays under that with a factor of 2, which leaves room for the records of a Reown (see below).
	maxGeneration = 1 << 31
)

var (
	errMalformed          = errors.New("credentialstore: malformed file")
	errUnsupportedVersion = errors.New("credentialstore: unsupported file version")
)

// header is the part of the file that names the store.
type header struct {
	version    uint16
	storeID    [storeIDSize]byte
	generation uint64
	custody    keycustody.Kind
	keyID      keycustody.KeyID
}

// entry is one record as the file holds it. Its slices are never written to.
type entry struct {
	id      string
	owner   string
	kind    Kind
	wrapped []byte
	payload []byte
}

// fileImage is a parsed file: the header and the records in order of id.
type fileImage struct {
	header  header
	entries []entry
}

// next returns the image of the generation that follows: the same records, which
// the caller may replace or drop without touching this image.
func (f *fileImage) next() *fileImage {
	image := &fileImage{header: f.header, entries: slices.Clone(f.entries)}
	image.header.generation++
	return image
}

// find returns the index of the record with the id, or where it would go.
func (f *fileImage) find(id string) (int, bool) {
	return slices.BinarySearchFunc(f.entries, id, func(e entry, target string) int {
		return strings.Compare(e.id, target)
	})
}

func (e *entry) size() int {
	return (lenSize8 + len(e.id)) + (lenSize8 + len(e.owner)) + (lenSize8 + len(e.kind)) +
		wrappedKeySize + lenSize32 + len(e.payload)
}

// size returns the size of the file, with its tag.
func (f *fileImage) size() int {
	size := headerBytes + len(f.header.custody) + fileTagSize
	for i := range f.entries {
		size += f.entries[i].size()
	}
	return size
}

// encode returns the file's bytes without the tag, with room for the tag.
func (f *fileImage) encode() []byte {
	out := make([]byte, 0, f.size())
	out = append(out, fileMagic...)
	out = binary.BigEndian.AppendUint16(out, f.header.version)
	out = append(out, f.header.storeID[:]...)
	out = binary.BigEndian.AppendUint64(out, f.header.generation)
	out = appendShort(out, string(f.header.custody))
	out = append(out, f.header.keyID...)
	out = appendLen32(out, len(f.entries))
	for i := range f.entries {
		e := &f.entries[i]
		out = appendShort(out, e.id)
		out = appendShort(out, e.owner)
		out = appendShort(out, string(e.kind))
		out = append(out, e.wrapped...)
		out = appendLen32(out, len(e.payload))
		out = append(out, e.payload...)
	}
	return out
}

// file returns the bytes of the file: the image as encode writes it, and its tag.
func (f *fileImage) file(keys *keySet) []byte {
	body := f.encode()
	return append(body, keys.tag(body)...)
}

// appendLen8 appends a length as one byte. The limits keep every field it is used
// for under 256 bytes.
func appendLen8(dst []byte, n int) []byte {
	return append(dst, byte(n)) //nolint:gosec // G115: the limits keep n under 256.
}

// appendLen16 appends a length as two bytes. The limits keep every field it is used
// for under 65536 bytes.
func appendLen16(dst []byte, n int) []byte {
	return binary.BigEndian.AppendUint16(dst, uint16(n)) //nolint:gosec // G115: the limits keep n under 65536.
}

// appendLen32 appends a length as four bytes. The limits keep every field it is used
// for far under 2^32 bytes.
func appendLen32(dst []byte, n int) []byte {
	return binary.BigEndian.AppendUint32(dst, uint32(n)) //nolint:gosec // G115: the limits keep n far under 2^32.
}

// cursor reads a byte slice from the front. A read past the end sets bad and gives
// zeros, so that a parser checks once, after reading a run of fields.
type cursor struct {
	b   []byte
	bad bool
}

// take returns the next n bytes, without copying them.
func (c *cursor) take(n int) []byte {
	if c.bad || n < 0 || n > len(c.b) {
		c.bad = true
		return nil
	}
	taken := c.b[:n]
	c.b = c.b[n:]
	return taken
}

func (c *cursor) u8() uint8 {
	if b := c.take(lenSize8); len(b) == lenSize8 {
		return b[0]
	}
	return 0
}

func (c *cursor) u16() uint16 {
	if b := c.take(lenSize16); len(b) == lenSize16 {
		return binary.BigEndian.Uint16(b)
	}
	return 0
}

func (c *cursor) u32() uint32 {
	if b := c.take(lenSize32); len(b) == lenSize32 {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

func (c *cursor) u64() uint64 {
	if b := c.take(lenSize64); len(b) == lenSize64 {
		return binary.BigEndian.Uint64(b)
	}
	return 0
}

// validCustodyKind reports whether k can be written as a custody kind.
func validCustodyKind(k keycustody.Kind) bool {
	if k == "" || len(k) > maxCustodyKindBytes || k[0] < 'a' || k[0] > 'z' {
		return false
	}
	for i := range len(k) {
		if c := k[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// knownVersion says whether this build reads files of the version: the version that it writes, and the one before it.
func knownVersion(version uint16) bool {
	return version == formatVersion || version == legacyFormatVersion
}

// parseFile reads the structure of a file, without a key: it checks every length,
// every charset and the order of the records, and nothing else, so what it returns
// is not authenticated. It never allocates more than the file's own size, and what
// it accepts it would write again byte for byte. A file of a version that this build does not read (knownVersion) is
// errUnsupportedVersion, whatever follows the version and whatever its size, so that
// no build takes a file of another version for damage. A file larger than limit is malformed.
func parseFile(data []byte, limit int) (*fileImage, error) {
	if len(data) >= len(fileMagic)+lenSize16 && string(data[:len(fileMagic)]) == fileMagic &&
		!knownVersion(binary.BigEndian.Uint16(data[len(fileMagic):])) {
		return nil, errUnsupportedVersion
	}
	if len(data) < minFileBytes || len(data) > limit {
		return nil, errMalformed
	}
	cur := cursor{b: data[:len(data)-fileTagSize], bad: false}
	if string(cur.take(len(fileMagic))) != fileMagic {
		return nil, errMalformed
	}
	var h header
	h.version = cur.u16()
	copy(h.storeID[:], cur.take(storeIDSize))
	h.generation = cur.u64()
	h.custody = keycustody.Kind(cur.take(int(cur.u8())))
	h.keyID = keycustody.KeyID(cur.take(keycustody.KeyIDLength))
	count := cur.u32()
	if cur.bad || h.generation == 0 || !validCustodyKind(h.custody) || !h.keyID.Valid() || count > MaxRecords {
		return nil, errMalformed
	}
	image := &fileImage{header: h, entries: make([]entry, 0, count)}
	for range count {
		e := parseEntry(&cur)
		if cur.bad || (len(image.entries) > 0 && e.id <= image.entries[len(image.entries)-1].id) {
			return nil, errMalformed
		}
		image.entries = append(image.entries, e)
	}
	if cur.bad || len(cur.b) != 0 {
		return nil, errMalformed
	}
	return image, nil
}

// parseEntry reads one record. The caller checks the cursor and the order.
func parseEntry(cur *cursor) entry {
	var e entry
	e.id = string(cur.take(int(cur.u8())))
	e.owner = string(cur.take(int(cur.u8())))
	e.kind = Kind(cur.take(int(cur.u8())))
	e.wrapped = cur.take(wrappedKeySize)
	size := cur.u32()
	if size < minPayloadBytes || size > maxPayloadBytes {
		cur.bad = true
		return e
	}
	e.payload = cur.take(int(size))
	if !validID(e.id) || !validOwner(e.owner) || !e.kind.valid() {
		cur.bad = true
	}
	return e
}

// The first record always fits: a file of one record at its largest is within maxFileBytes (a negative constant does not
// compile).
const _ = uint(maxFileBytes - (maxHeaderBytes + maxEntryBytes + fileTagSize))

// A Reown wraps a data key for each of the records of a store in the one generation that it makes: the limit of rewrites leaves room for them
// (a negative constant does not compile).
const _ = uint(1<<32 - (maxGeneration + MaxRecords))

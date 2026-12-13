package credentialstore

import (
	"fmt"
	"slices"
	"time"
	"unicode/utf8"
)

// Kind says what a record is. The set is closed.
type Kind string

const (
	// KindCredential is a record that holds a credential.
	KindCredential Kind = "credential"
	// KindBinding is a record that binds a credential to what may use it.
	KindBinding Kind = "binding"
)

// HostOwner is the owner of the records of kind credential, which belong to the host and to no plugin: a credential is entered
// once, whichever plugin uses it, and a plugin's own records are the bindings that say which credentials it is let use. It
// is a name that the store accepts as an owner and that no plugin has: a trailing dot is not a plugin's ID, which the
// host's door to the records also holds by refusing it by equality. The store neither knows nor checks what an owner stands for.
const HostOwner = "host."

// Limits. A call beyond one is refused, and a file beyond them is damaged.
const (
	// MaxRecords is the most records a store holds.
	MaxRecords = 512
	// MaxIDBytes is the longest record id.
	MaxIDBytes = 64
	// MaxOwnerBytes is the longest owner (plugin id).
	MaxOwnerBytes = 128
	// MaxMetaEntries is the most entries of a record's Meta.
	MaxMetaEntries = 32
	// MaxMetaKeyBytes is the longest key of Meta.
	MaxMetaKeyBytes = 64
	// MaxMetaValueBytes is the longest value of Meta.
	MaxMetaValueBytes = 1024
	// MaxMetaBytes is the most bytes of keys and values together in a record's Meta.
	MaxMetaBytes = 4096
	// MaxSecretBytes is the longest Secret: 256 KiB, the whole of a credential's material and its handle. It is the host's
	// limit of a stored credential and deliberately lower than the SDK's limit of what one credential can carry on the
	// wire (1 MiB, credentialwire.MaxFrameBytes): the largest credentials measured are a kubeconfig of five clusters with
	// RSA-2048 keys and embedded certificates, 26.7 KiB, and with RSA-4096 authorities, 33.4 KiB, so this is about eight
	// times that, and it keeps the file of a full store small (see maxFileBytes).
	MaxSecretBytes = 256 << 10

	maxKindBytes = 16
	// updatedBytes is the size of a time.Time in its binary form.
	updatedBytes = 15
)

// Record is what the store keeps.
//
// ID is opaque to the store: 1 to MaxIDBytes of letters, digits, '.', '_' and '-'.
// Owner is the plugin that owns the record, or HostOwner for a credential that is the host's, in the same charset up to MaxOwnerBytes.
// Meta is a small map of text for labels, and never for credential material: at most
// MaxMetaEntries entries, keys in the charset of ids up to MaxMetaKeyBytes, values of
// valid UTF-8 up to MaxMetaValueBytes, MaxMetaBytes in all. The store encrypts Meta at
// rest, with the secret, but Meta is not secret in memory: it is an ordinary map of
// strings that nothing can wipe, and fmt prints it in cases that the methods of a
// Record do not cover (a Record in an unexported field of another struct, a verb such
// as %p), so whatever must not be read from a log, a core file or a dump belongs in
// the secret and nowhere else. The secret is any bytes, up to MaxSecretBytes, and may
// be empty: WithSecret sets it and Secret returns it. Updated is set by the store,
// from its clock, when the record is put; a value passed to Put is ignored.
//
// A Record renders as a placeholder in every fmt verb, in JSON, in text, in slog and in
// gob, but for Meta in the cases above. fmt does not call those methods on a Record that
// is in an unexported field of another struct, so the secret is not a field of the
// Record: it is held behind a pointer to an unexported type, which fmt prints as an
// address and never follows, and that type holds the bytes behind a pointer of its own,
// because for a verb it cannot use (%s of a pointer) fmt prints what a pointer points
// to, one level down. Every copy of a Record shares its secret, and Wipe wipes it for
// all of them. The secret of a record that Get returns is the caller's: Wipe it when
// done.
type Record struct {
	ID      string
	Owner   string
	Kind    Kind
	Meta    map[string]string
	Updated time.Time
	secret  *secretBytes
}

// secretBytes is what the secret of a Record lives in, behind a pointer, so that
// copies of a Record share it and Wipe wipes it for all of them.
type secretBytes struct {
	data *[]byte
}

// WithSecret returns the record with its secret set to the bytes. The record takes the
// slice over, it does not copy it: from then on the caller does not read it, change it
// or keep a reference to it. Put neither copies nor wipes it, so the caller wipes the
// secret after Put returns, with Wipe on the record, or with clear on the slice if the
// record is no longer at hand.
func (r Record) WithSecret(secret []byte) Record {
	r.secret = &secretBytes{data: &secret}
	return r
}

// Secret returns the secret of the record: the bytes themselves, not a copy.
func (r Record) Secret() []byte {
	if r.secret == nil {
		return nil
	}
	return *r.secret.data
}

// Wipe overwrites the secret with zeros and drops it. Strings cannot be wiped, so
// the values of Meta stay: Meta is not secret.
func (r *Record) Wipe() {
	if r.secret != nil {
		clear(*r.secret.data)
		*r.secret.data = nil
		r.secret = nil
	}
}

// Summary is a record without its Secret: what List returns.
type Summary struct {
	ID      string
	Owner   string
	Kind    Kind
	Meta    map[string]string
	Updated time.Time
	// Damaged says that the record fails authentication, which only ListWithDamaged lists: nothing of it is known but its ID,
	// its Owner and its Kind, which the store keeps in the clear, and its Meta and Updated are empty.
	Damaged bool
}

// valid reports whether k is one of the kinds.
func (k Kind) valid() bool { return k == KindCredential || k == KindBinding }

// isNameByte reports whether c is a letter, a digit, '.', '_' or '-'.
func isNameByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
}

// validName reports whether s is 1 to limit bytes of name bytes.
func validName(s string, limit int) bool {
	if s == "" || len(s) > limit {
		return false
	}
	for i := range len(s) {
		if !isNameByte(s[i]) {
			return false
		}
	}
	return true
}

func validID(s string) bool { return validName(s, MaxIDBytes) }

func validOwner(s string) bool { return validName(s, MaxOwnerBytes) }

// fieldError names a field that is not valid, never its value.
func fieldError(class error, field string) error { return fmt.Errorf("%w: %s", class, field) }

// validate checks every field of a record to put against the limits.
func (r *Record) validate() error {
	if !validID(r.ID) {
		return fieldError(ErrInvalid, "id")
	}
	if !validOwner(r.Owner) {
		return fieldError(ErrInvalid, "owner")
	}
	if !r.Kind.valid() {
		return fieldError(ErrInvalid, "kind")
	}
	if err := validateMeta(r.Meta); err != nil {
		return err
	}
	if len(r.Secret()) > MaxSecretBytes {
		return fieldError(ErrTooLarge, "secret")
	}
	return nil
}

func validateMeta(meta map[string]string) error {
	if len(meta) > MaxMetaEntries {
		return fieldError(ErrTooLarge, "meta")
	}
	total := 0
	for key, value := range meta {
		if !validName(key, MaxMetaKeyBytes) || !utf8.ValidString(value) {
			return fieldError(ErrInvalid, "meta")
		}
		if len(value) > MaxMetaValueBytes {
			return fieldError(ErrTooLarge, "meta")
		}
		total += len(key) + len(value)
	}
	if total > MaxMetaBytes {
		return fieldError(ErrTooLarge, "meta")
	}
	return nil
}

// encodeRecord returns the plaintext that is sealed. It holds the secret: the
// caller wipes it. All integers are big endian:
//
//	u8 id length, id | u8 owner length, owner | u8 kind length, kind
//	updated: time.Time.MarshalBinary of the UTC time, 15 bytes
//	u16 meta count, then for each entry, in ascending key order:
//	    u8 key length, key | u16 value length, value
//	u32 secret length, secret
func encodeRecord(r *Record) ([]byte, error) {
	updated, err := r.Updated.UTC().MarshalBinary()
	if err != nil {
		return nil, fieldError(ErrInvalid, "updated")
	}
	keys := make([]string, 0, len(r.Meta))
	size := r.plaintextSize()
	for key := range r.Meta {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	out := make([]byte, 0, size)
	out = appendShort(out, r.ID)
	out = appendShort(out, r.Owner)
	out = appendShort(out, string(r.Kind))
	out = append(out, updated...)
	out = appendLen16(out, len(keys))
	for _, key := range keys {
		out = appendShort(out, key)
		out = appendLen16(out, len(r.Meta[key]))
		out = append(out, r.Meta[key]...)
	}
	out = appendLen32(out, len(r.Secret()))
	return append(out, r.Secret()...), nil
}

// plaintextSize is the length of the plaintext that encodeRecord returns, and entrySize the length of the record's entry in
// the file once it is sealed: what a change adds to the file, known before anything is sealed.
func (r *Record) plaintextSize() int {
	size := (lenSize8 + len(r.ID)) + (lenSize8 + len(r.Owner)) + (lenSize8 + len(r.Kind)) + updatedBytes +
		lenSize16 + lenSize32 + len(r.Secret())
	for key, value := range r.Meta {
		size += lenSize8 + lenSize16 + len(key) + len(value)
	}
	return size
}

func (r *Record) entrySize() int {
	return (lenSize8 + len(r.ID)) + (lenSize8 + len(r.Owner)) + (lenSize8 + len(r.Kind)) +
		wrappedKeySize + lenSize32 + nonceSize + r.plaintextSize() + aeadTagSize
}

// appendShort appends a string of at most 255 bytes with its length in one byte.
func appendShort(dst []byte, s string) []byte {
	return append(appendLen8(dst, len(s)), s...)
}

// decodeRecord is the inverse of encodeRecord. It is strict: a plaintext that
// encodeRecord could not have produced is refused. The Secret it returns is a copy.
func decodeRecord(plain []byte) (Record, error) {
	var record Record
	cur := cursor{b: plain, bad: false}
	record.ID = string(cur.take(int(cur.u8())))
	record.Owner = string(cur.take(int(cur.u8())))
	record.Kind = Kind(cur.take(int(cur.u8())))
	raw := cur.take(updatedBytes)
	if err := record.Updated.UnmarshalBinary(raw); err != nil {
		return Record{}, ErrRecordDamaged
	}
	record.Updated = record.Updated.UTC()
	if canonical, err := record.Updated.MarshalBinary(); err != nil || !slices.Equal(canonical, raw) {
		// A time that the encoder would not have written: in another zone, or with an
		// offset or a number of nanoseconds that decoding normalized.
		return Record{}, ErrRecordDamaged
	}
	count := int(cur.u16())
	if cur.bad || count > MaxMetaEntries || !validID(record.ID) || !validOwner(record.Owner) || !record.Kind.valid() {
		return Record{}, ErrRecordDamaged
	}
	if count > 0 {
		record.Meta = make(map[string]string, count)
	}
	previous := ""
	total := 0
	for range count {
		key := string(cur.take(int(cur.u8())))
		value := string(cur.take(int(cur.u16())))
		if cur.bad || !validName(key, MaxMetaKeyBytes) || (len(record.Meta) > 0 && key <= previous) ||
			len(value) > MaxMetaValueBytes || !utf8.ValidString(value) {
			return Record{}, ErrRecordDamaged
		}
		previous = key
		total += len(key) + len(value)
		record.Meta[key] = value
	}
	secretLen := cur.u32()
	if cur.bad || total > MaxMetaBytes || secretLen > MaxSecretBytes {
		return Record{}, ErrRecordDamaged
	}
	secret := cur.take(int(secretLen))
	if cur.bad || len(cur.b) != 0 {
		return Record{}, ErrRecordDamaged
	}
	data := slices.Clone(secret)
	if data == nil {
		data = []byte{}
	}
	record.secret = &secretBytes{data: &data}
	return record, nil
}

// summary returns r without its Secret.
func (r *Record) summary() Summary {
	return Summary{ID: r.ID, Owner: r.Owner, Kind: r.Kind, Meta: r.Meta, Updated: r.Updated, Damaged: false}
}

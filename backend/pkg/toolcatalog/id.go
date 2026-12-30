package toolcatalog

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// opScopeValues is the operation that has no type.
	opScopeValues = "scope_values"

	// maxIDBytes bounds an id without its variant suffix.
	maxIDBytes = 256
	// idHashBytes of the digest of a whole id end a cut one, and variantHex of the digest of a descriptor name a variant.
	idHashBytes = 8
	variantHex  = 12
)

// resourceID is the id of an entry of a resource type: <plugin>/<lane>/<type>/<name>, and <plugin>/op/scope_values for the
// operation that has no type. Types and names come from a cluster or a plugin: what could move a separator, forge a suffix
// or hide text is percent-encoded, "/" in the name too, so the last "/" splits type from name and two inputs never give one
// id. An id is looked up, never parsed.
func resourceID(plugin string, lane Lane, typ, name string) string {
	var b strings.Builder
	writeEncoded(&b, plugin, true)
	b.WriteByte('/')
	b.WriteString(string(lane))
	b.WriteByte('/')
	if lane != LaneOp || typ != "" || name != opScopeValues {
		writeEncoded(&b, typ, false)
		b.WriteByte('/')
	}
	writeEncoded(&b, name, true)
	return cutID(b.String())
}

// toolID is the id of a connection or plugin action: <plugin>/<lane>/<name>.
func toolID(plugin string, lane Lane, name string) string {
	var b strings.Builder
	writeEncoded(&b, plugin, true)
	b.WriteByte('/')
	b.WriteString(string(lane))
	b.WriteByte('/')
	writeEncoded(&b, name, true)
	return cutID(b.String())
}

// variantID is the id of one of several descriptors that the connections of a plugin declare under one id. An "@" is
// encoded in every other part of an id.
func variantID(id, digest string) string { return id + "@" + digest[:min(len(digest), variantHex)] }

// cutID cuts an id over maxIDBytes at a rune boundary and ends it in "~" and the start of the SHA-256 of the whole id. A
// "~" is encoded in every part of an id, so a cut id is not an uncut one.
func cutID(id string) string {
	if len(id) <= maxIDBytes {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	end := maxIDBytes - 1 - hex.EncodedLen(idHashBytes)
	for end > 0 && !utf8.RuneStart(id[end]) {
		end--
	}
	return id[:end] + "~" + hex.EncodeToString(sum[:idHashBytes])
}

// writeEncoded writes s with "%", "@", "~", white space, control and format characters and bytes that are not UTF-8 as the
// percent-encoding of their bytes, and "/" too when slash says so.
func writeEncoded(b *strings.Builder, s string, slash bool) {
	const digits = "0123456789ABCDEF"
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		invalid := r == utf8.RuneError && size == 1
		if !invalid && r != '%' && r != '@' && r != '~' && (r != '/' || !slash) &&
			!unicode.IsSpace(r) && !unicode.IsControl(r) && !unicode.Is(unicode.Cf, r) {
			b.WriteString(s[i : i+size])
			i += size
			continue
		}
		for _, c := range []byte(s[i : i+size]) {
			b.WriteByte('%')
			b.WriteByte(digits[c>>4])
			b.WriteByte(digits[c&0x0f])
		}
		i += size
	}
}

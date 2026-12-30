package store

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"sync"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// OTLP/JSON differs from protojson in two ways that matter here: trace and
// span ids are hex, not base64, and enums are numbers, not names
// (https://opentelemetry.io/docs/specs/otlp/#json-protobuf-encoding). The id
// fields are rewritten on the encoded bytes: rewriteIDs finds `"traceId":"..."`,
// `"spanId":"..."` and `"parentSpanId":"..."`. It cannot match inside a JSON
// string, where every quote is escaped.

// Encoded lengths of 16-byte trace ids and 8-byte span ids.
const (
	traceIDHexLen = 32
	spanIDHexLen  = 16
	// Bytes the protojson buffer starts with, and the largest one the pool keeps.
	scratchStart = 4 << 10
	scratchMax   = 1 << 20
	// Room left after the line for the newline the store appends.
	lineTail = 1
)

// scratch holds protojson output between the encode and the id rewrite. It never leaves
// marshalOTLP: the returned line is a fresh slice.
var scratch = sync.Pool{New: func() any { b := make([]byte, 0, scratchStart); return &b }} //nolint:gochecknoglobals // A buffer pool.

func marshalOTLP(m proto.Message) ([]byte, error) {
	bp, ok := scratch.Get().(*[]byte)
	if !ok {
		b := make([]byte, 0, scratchStart)
		bp = &b
	}
	raw, err := protojson.MarshalOptions{UseEnumNumbers: true}.MarshalAppend((*bp)[:0], m)
	if err != nil {
		scratch.Put(bp)
		return nil, err
	}
	out := rewriteIDsInto(make([]byte, 0, len(raw)+len(raw)/16+lineTail), raw, true)
	if cap(raw) <= scratchMax {
		*bp = raw[:0]
		scratch.Put(bp)
	}
	return out, nil
}

func unmarshalOTLP(line []byte, m proto.Message) error {
	return protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(rewriteIDs(line, false), m)
}

// rewriteIDs returns raw with each id value converted: base64 to hex when toHex is set, else
// hex to base64. Values that are not valid for the direction stay as they are. It returns raw
// itself when nothing changes.
func rewriteIDs(raw []byte, toHex bool) []byte {
	if !bytes.Contains(raw, []byte(`Id"`)) {
		return raw
	}
	return rewriteIDsInto(make([]byte, 0, len(raw)+len(raw)/16), raw, toHex)
}

var idKeys = [...]string{`"traceId"`, `"spanId"`, `"parentSpanId"`} //nolint:gochecknoglobals // A closed set.

// rewriteIDsInto appends raw to dst with the id values converted. A match is a key from idKeys,
// a colon, optional JSON whitespace and a quoted value of the direction's alphabet.
func rewriteIDsInto(dst, raw []byte, toHex bool) []byte {
	pos := 0  // raw[:pos] is already in dst
	from := 0 // where the search for the next key resumes
	for {
		k := bytes.Index(raw[from:], []byte(`Id"`))
		if k < 0 {
			return append(dst, raw[pos:]...)
		}
		end := from + k + len(`Id"`) // just past the closing quote of the key
		from = end
		if !endsWithIDKey(raw[:end]) || end >= len(raw) || raw[end] != ':' {
			continue
		}
		v, e, found := idValue(raw, end+1, toHex)
		if !found {
			continue
		}
		dst = append(dst, raw[pos:v]...)
		dst = appendConverted(dst, raw[v:e], toHex)
		pos = e
		from = e + 1
	}
}

// idValue finds the quoted value that starts after the colon at raw[colon-1]. It returns the
// value's start and end, and false when what follows is not a value of the direction's alphabet.
func idValue(raw []byte, colon int, toHex bool) (int, int, bool) {
	v := colon
	for v < len(raw) && isJSONSpace(raw[v]) {
		v++
	}
	if v >= len(raw) || raw[v] != '"' {
		return 0, 0, false
	}
	v++
	e := v
	for e < len(raw) && inAlphabet(raw[e], toHex) {
		e++
	}
	for toHex && e < len(raw) && raw[e] == '=' {
		e++
	}
	return v, e, e < len(raw) && raw[e] == '"'
}

func endsWithIDKey(b []byte) bool {
	for _, k := range idKeys {
		if bytes.HasSuffix(b, []byte(k)) {
			return true
		}
	}
	return false
}

// isJSONSpace matches the whitespace of the regexp class \s.
func isJSONSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }

func inAlphabet(c byte, toHex bool) bool {
	if toHex { // base64
		return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/'
	}
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// appendConverted appends the converted id value, or the value itself when it does not convert.
func appendConverted(dst, value []byte, toHex bool) []byte {
	var buf [32]byte
	if toHex {
		if base64.StdEncoding.DecodedLen(len(value)) > len(buf) {
			id, err := base64.StdEncoding.DecodeString(string(value))
			if err != nil {
				return append(dst, value...)
			}
			return hex.AppendEncode(dst, id)
		}
		n, err := base64.StdEncoding.Decode(buf[:], value)
		if err != nil {
			return append(dst, value...)
		}
		return hex.AppendEncode(dst, buf[:n])
	}
	if len(value) != traceIDHexLen && len(value) != spanIDHexLen {
		return append(dst, value...) // already base64, or not an id
	}
	n, err := hex.Decode(buf[:], value)
	if err != nil {
		return append(dst, value...)
	}
	return base64.StdEncoding.AppendEncode(dst, buf[:n])
}

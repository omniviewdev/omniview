package store

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"regexp"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// OTLP/JSON differs from protojson in two ways that matter here: trace and
// span ids are hex, not base64, and enums are numbers, not names
// (https://opentelemetry.io/docs/specs/otlp/#json-protobuf-encoding). The id
// fields are rewritten on the encoded bytes. The pattern cannot match inside
// a JSON string, where every quote is escaped.
var (
	b64IDField = regexp.MustCompile(`"(traceId|spanId|parentSpanId)":\s*"([A-Za-z0-9+/]*=*)"`)
	hexIDField = regexp.MustCompile(`"(traceId|spanId|parentSpanId)":\s*"([0-9a-fA-F]*)"`)
)

// Encoded lengths of 16-byte trace ids and 8-byte span ids.
const (
	traceIDHexLen = 32
	spanIDHexLen  = 16
)

func marshalOTLP(m proto.Message) ([]byte, error) {
	opts := protojson.MarshalOptions{UseEnumNumbers: true}
	raw, err := opts.Marshal(m)
	if err != nil {
		return nil, err
	}
	return rewriteIDs(raw, b64IDField, func(v []byte) []byte {
		id, decErr := base64.StdEncoding.DecodeString(string(v))
		if decErr != nil {
			return nil
		}
		return []byte(hex.EncodeToString(id))
	}), nil
}

func unmarshalOTLP(line []byte, m proto.Message) error {
	line = rewriteIDs(line, hexIDField, func(v []byte) []byte {
		if len(v) != traceIDHexLen && len(v) != spanIDHexLen {
			return nil // already base64, or not an id
		}
		id, err := hex.DecodeString(string(v))
		if err != nil {
			return nil
		}
		return []byte(base64.StdEncoding.EncodeToString(id))
	})
	return protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(line, m)
}

// rewriteIDs replaces each id value matched by re with conv(value); a nil
// result keeps the value.
func rewriteIDs(raw []byte, re *regexp.Regexp, conv func([]byte) []byte) []byte {
	if !bytes.Contains(raw, []byte(`Id"`)) {
		return raw
	}
	return re.ReplaceAllFunc(raw, func(match []byte) []byte {
		sub := re.FindSubmatchIndex(match)
		value := match[sub[4]:sub[5]]
		repl := conv(value)
		if repl == nil {
			return match
		}
		out := make([]byte, 0, len(match)-len(value)+len(repl))
		out = append(out, match[:sub[4]]...)
		out = append(out, repl...)
		return append(out, match[sub[5]:]...)
	})
}

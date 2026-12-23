package resource

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"

	"google.golang.org/protobuf/encoding/protowire"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// appendGraphJSON writes the native JSON the graph scans without building either
// an SDK Value tree or a map[string]any tree. Only makeSourceMember's retained
// wire is read here. Provider ingress still validates the complete SDK value.
func (d *packedSourceDecoder) appendGraphJSON(dst, wire []byte, depth int) ([]byte, error) {
	const decimal = 10
	f, selectionErr := packedSelection(wire)
	if selectionErr != nil {
		return nil, selectionErr
	}
	switch f.tag {
	case packedNullTag:
		return append(dst, "null"...), nil
	case packedBoolTag:
		return strconv.AppendBool(dst, f.bits == 1), nil
	case packedStringTag:
		return appendGraphString(dst, f.data)
	case packedIntTag:
		return strconv.AppendInt(dst, protowire.DecodeZigZag(f.bits), decimal), nil
	case packedUintTag:
		return strconv.AppendUint(dst, f.bits, decimal), nil
	case packedDoubleTag:
		// encoding/json owns the exponent thresholds and spelling of negative zero.
		number, err := json.Marshal(math.Float64frombits(f.bits))
		if err != nil {
			return nil, err
		}
		return append(dst, number...), nil
	case packedTimestampTag:
		stamp, err := d.timestamp(f.data)
		if err != nil {
			return nil, err
		}
		return append(append(append(dst, '"'), stamp.Timestamp...), '"'), nil
	case packedListTag, packedMapTag:
		return d.appendGraphContainer(dst, f, depth)
	default:
		return nil, unexpectedPackedSource(f.tag, packedMapTag)
	}
}

// The selection and entry readers already checked UTF-8. Copy ordinary strings
// directly and leave JSON escapes, including HTML and line separators, to Go.
func appendGraphString(dst, text []byte) ([]byte, error) {
	for _, b := range text {
		if b < ' ' || b == '"' || b == '\\' || b == '<' || b == '>' || b == '&' || b == 0xe2 {
			quoted, err := json.Marshal(string(text))
			if err != nil {
				return nil, err
			}
			return append(dst, quoted...), nil
		}
	}
	return append(append(append(dst, '"'), text...), '"'), nil
}

func (d *packedSourceDecoder) appendGraphContainer(dst []byte, f packedSourceField, depth int) ([]byte, error) {
	const listFields, mapFields = 2, 3
	open, closeByte, fields := byte('['), byte(']'), listFields
	if f.tag == packedMapTag {
		open, closeByte, fields = '{', '}', mapFields
	}
	before, start := *d, len(dst)
	n, err := d.children(f.data, depth, fields)
	if err != nil {
		return nil, err
	}
	dst = append(dst, open)
	wire := f.data
	var previous []byte
	for i := range n {
		// children validated every one-byte tag and length and reserved siblings.
		child, consumed := protowire.ConsumeBytes(wire[1:])
		wire = wire[1+consumed:]
		if i != 0 {
			dst = append(dst, ',')
		}
		if f.tag == packedMapTag {
			key, value, entryErr := d.entry(child)
			if entryErr != nil {
				return nil, entryErr
			}
			// ToProtoValue sorts keys in the same byte order as json.Marshal.
			// For noncanonical order let the checked map decoder sort and reject
			// even nonadjacent duplicates, spending this subtree's budget once.
			if i != 0 && bytes.Compare(previous, key) >= 0 {
				*d = before
				return d.appendOrderedObject(dst[:start], f.data, depth)
			}
			previous, child = key, value
			dst, err = appendGraphString(dst, key)
			if err != nil {
				return nil, err
			}
			dst = append(dst, ':')
		}
		dst, err = d.appendGraphJSON(dst, child, depth+1)
		if err != nil {
			return nil, err
		}
	}
	return append(dst, closeByte), nil
}

func (d *packedSourceDecoder) appendOrderedObject(dst, wire []byte, depth int) ([]byte, error) {
	value, err := d.object(wire, depth, nil)
	if err != nil {
		return nil, err
	}
	native, err := resourcev2.NativeFromValue(value)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(native)
	if err != nil {
		return nil, err
	}
	return append(dst, encoded...), nil
}

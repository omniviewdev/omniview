package viewdata

import (
	"encoding/json"
	"encoding/json/jsontext"
	"maps"
	"math"
	"slices"
	"strconv"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The kinds of [resourcev2.Value] that this file tells apart.
const (
	valueNull      = "null"
	valueBool      = "bool"
	valueString    = "string"
	valueInt64     = "int64"
	valueUint64    = "uint64"
	valueDouble    = "double"
	valueTimestamp = "timestamp"
	valueList      = "list"
	valueMap       = "map"
)

// maxExactInteger is the largest whole number up to which a JavaScript number holds every whole number.
const maxExactInteger = 1<<53 - 1

const doubleBits = 64

// PlainRecord is a record of a resource as a window is told it. It is a [resourcev2.Record] whose body is the JSON that the body is, and not the tagged tree of a [resourcev2.Value],
// which names the kind of each value and is more than twice as long.
//
// JSON says less than a Value does: it has one kind of number, and no timestamps. BodyKinds says what the body's JSON does not, so the two together are the exact body, and the runtime's
// exactBody gives the Value back. It has the shape of the body, with the members that lead to such a value and no others, a member of a list under its index; and in the place of the value
// it has the name of its kind. A body whose values are all what their JSON says has none, and most have none. These are told:
//
//   - a whole number that a JavaScript number cannot hold. Its JSON is a string of its digits, so that nothing reads a rounded number;
//   - a whole number of the kind uint64, which is an int64 otherwise;
//   - a double that is a whole number;
//   - a timestamp, whose JSON is its text.
type PlainRecord struct {
	Reference      resourcev2.ResourceReference `json:"reference"`
	Body           json.RawMessage              `json:"body"`
	BodyKinds      json.RawMessage              `json:"bodyKinds,omitempty"`
	Representation resourcev2.Representation    `json:"representation"`
	Coverage       resourcev2.Coverage          `json:"coverage"`
	SourceRevision *string                      `json:"sourceRevision,omitempty"`
}

// NewPlainRecord is the record as a window is told it. The facts the plugin derived are not told with it.
func NewPlainRecord(record resourcev2.Record) (PlainRecord, error) {
	body, kinds, err := appendPlain(nil, nil, record.Body, 0)
	if err != nil {
		return PlainRecord{}, err
	}
	return PlainRecord{
		Reference: record.Reference, Body: body, BodyKinds: kinds, Representation: record.Representation,
		Coverage: record.Coverage, SourceRevision: record.SourceRevision,
	}, nil
}

// appendPlain appends the JSON of the value to the body, and what that JSON does not say of the value to the kinds: nothing, when it says all.
func appendPlain(body, kinds []byte, value resourcev2.Value, depth int) ([]byte, []byte, error) {
	if depth > resourcev2.MaxValueDepth {
		return nil, nil, resourcev2.NewError("RESOURCE_LIMIT", "Resource value exceeds the depth limit.")
	}
	switch value.Kind {
	case valueNull:
		return append(body, "null"...), kinds, nil
	case valueBool:
		return strconv.AppendBool(body, value.Bool), kinds, nil
	case valueString:
		return appendText(body, value.String), kinds, nil
	case valueTimestamp:
		return appendText(body, value.Timestamp), appendText(kinds, valueTimestamp), nil
	case valueInt64:
		return appendInteger(body, value.Int), appendWide(kinds, value.Int, valueInt64), nil
	case valueUint64:
		return appendInteger(body, value.Uint), appendText(kinds, valueUint64), nil
	case valueDouble:
		if math.IsInf(value.Double, 0) || math.IsNaN(value.Double) {
			return nil, nil, invalidValue()
		}
		if math.Trunc(value.Double) == value.Double {
			kinds = appendText(kinds, valueDouble)
		}
		return strconv.AppendFloat(body, value.Double, 'g', -1, doubleBits), kinds, nil
	case valueList:
		return appendMembers(body, kinds, "[]", len(value.List), depth, func(i int) (string, resourcev2.Value) {
			return strconv.Itoa(i), value.List[i]
		})
	case valueMap:
		names := slices.Sorted(maps.Keys(value.Map))
		return appendMembers(body, kinds, "{}", len(names), depth, func(i int) (string, resourcev2.Value) {
			return names[i], value.Map[names[i]]
		})
	default:
		return nil, nil, invalidValue()
	}
}

func appendMembers(body, kinds []byte, brackets string, count, depth int, member func(int) (string, resourcev2.Value)) ([]byte, []byte, error) {
	start, empty := len(kinds), true
	body, kinds = append(body, brackets[0]), append(kinds, '{')
	for i := range count {
		name, value := member(i)
		if i > 0 {
			body = append(body, ',')
		}
		if brackets == "{}" {
			body = append(appendText(body, name), ':')
		}
		before := len(kinds)
		if !empty {
			kinds = append(kinds, ',')
		}
		kinds = append(appendText(kinds, name), ':')
		told := len(kinds)
		var err error
		if body, kinds, err = appendPlain(body, kinds, value, depth+1); err != nil {
			return nil, nil, err
		}
		if len(kinds) == told {
			kinds = kinds[:before]
		} else {
			empty = false
		}
	}
	if empty {
		return append(body, brackets[1]), kinds[:start], nil
	}
	return append(body, brackets[1]), append(kinds, '}'), nil
}

func exactInteger(digits string) bool {
	n, err := strconv.ParseInt(digits, 10, 64)
	return err == nil && n >= -maxExactInteger && n <= maxExactInteger
}

func appendInteger(body []byte, digits string) []byte {
	if exactInteger(digits) {
		return append(body, digits...)
	}
	return appendText(body, digits)
}

func appendWide(kinds []byte, digits, kind string) []byte {
	if exactInteger(digits) {
		return kinds
	}
	return appendText(kinds, kind)
}

// appendText appends a string as JSON. The host admits no value whose text is not UTF-8; such a byte would be replaced.
func appendText(dst []byte, text string) []byte {
	quoted, _ := jsontext.AppendQuote(dst, text)
	return quoted
}

func invalidValue() error {
	return resourcev2.NewError("INVALID_REQUEST", "Invalid resource value.")
}

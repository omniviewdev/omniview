package resource

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protowire"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// These tags describe resource/v2/domain.proto, not the SourceFrame transport.
const (
	packedNullTag      = 1<<3 | uint64(protowire.BytesType)
	packedBoolTag      = 2<<3 | uint64(protowire.VarintType)
	packedStringTag    = 3<<3 | uint64(protowire.BytesType)
	packedIntTag       = 4<<3 | uint64(protowire.VarintType)
	packedUintTag      = 5<<3 | uint64(protowire.VarintType)
	packedDoubleTag    = 6<<3 | uint64(protowire.Fixed64Type)
	packedTimestampTag = 7<<3 | uint64(protowire.BytesType)
	packedListTag      = 8<<3 | uint64(protowire.BytesType)
	packedMapTag       = 9<<3 | uint64(protowire.BytesType)

	packedChildTag   = 1<<3 | uint64(protowire.BytesType) // ListValue.values or MapValue.entries.
	packedKeyTag     = 1<<3 | uint64(protowire.BytesType) // ValueEntry.key.
	packedEntryTag   = 2<<3 | uint64(protowire.BytesType) // ValueEntry.value.
	packedSecondsTag = 1<<3 | uint64(protowire.VarintType)
	packedNanosTag   = 2<<3 | uint64(protowire.VarintType)
)

const (
	packedSourceStringKind = "string"
	packedSourceMapKind    = "map"
	packedSourceListKind   = "list"
	packedSourceNullKind   = "null"
)

// decodeSourceBody reads only the immutable bytes makeSourceMember produced
// with ToProtoValue and proto.Marshal. Provider ingress keeps its checked SDK
// path. Retained reads allocate only the owned Value, not a protobuf tree.
// Only what the mask takes is decoded: the rest is stepped over in the wire.
func decodeSourceBody(member sourceMember, mask sourceFieldMask) (resourcev2.Value, error) {
	if len(member.body) > resourcev2.MaxDocumentBytes {
		return resourcev2.Value{}, packedSourceLimit()
	}
	if !mask.within(member.body) {
		// The reader names members, and the body is no map or list.
		var none resourcev2.Value
		none.Kind, none.Map = packedSourceMapKind, map[string]resourcev2.Value{}
		return none, nil
	}
	// The root consumes one semantic node and one oneof field.
	d := packedSourceDecoder{nodes: resourcev2.MaxValueNodes - 1, fields: resourcev2.MaxWireFields - 1}
	return d.value(member.body, 0, mask)
}

func invalidPackedSource() error {
	return resourcev2.NewError("INVALID_REQUEST", "Invalid packed source value.")
}

func unsupportedPackedSource() error {
	return resourcev2.NewError("UNSUPPORTED", "Unknown packed source value field.")
}

func unexpectedPackedSource(tag, lastTag uint64) error {
	number, _ := protowire.DecodeTag(tag)
	last, _ := protowire.DecodeTag(lastTag)
	if number > last {
		return unsupportedPackedSource()
	}
	return invalidPackedSource()
}

func packedSourceLimit() error {
	return resourcev2.NewError("RESOURCE_LIMIT", "Packed source value exceeds shape limits.")
}

type packedSourceDecoder struct {
	nodes, fields int // Remaining after reserving children, including unvisited siblings.
}

type packedSourceField struct {
	data []byte
	bits uint64
	tag  uint64
}

func takePackedSourceField(wire []byte) (packedSourceField, []byte, error) {
	number, kind, width := protowire.ConsumeTag(wire)
	if width < 0 || !number.IsValid() || width != protowire.SizeTag(number) {
		return packedSourceField{}, nil, invalidPackedSource()
	}
	wire = wire[width:]
	var field packedSourceField
	field.tag = protowire.EncodeTag(number, kind)
	var n, size int
	switch kind {
	case protowire.BytesType:
		field.data, n = protowire.ConsumeBytes(wire)
		size = protowire.SizeBytes(len(field.data))
	case protowire.VarintType:
		field.bits, n = protowire.ConsumeVarint(wire)
		size = protowire.SizeVarint(field.bits)
	case protowire.Fixed64Type:
		field.bits, n = protowire.ConsumeFixed64(wire)
		size = protowire.SizeFixed64()
	case protowire.Fixed32Type, protowire.StartGroupType, protowire.EndGroupType:
		fallthrough // These types are outside the packed Value schema.
	default:
		return packedSourceField{}, nil, invalidPackedSource()
	}
	if n != size {
		return packedSourceField{}, nil, invalidPackedSource()
	}
	return field, wire[n:], nil
}

// Both retained readers require exactly one selection and the same scalar checks.
func packedSelection(wire []byte) (packedSourceField, error) {
	f, rest, err := takePackedSourceField(wire)
	if err != nil {
		return packedSourceField{}, err
	}
	if len(rest) != 0 {
		return packedSourceField{}, invalidPackedSource()
	}
	switch f.tag {
	case packedNullTag:
		if len(f.data) != 0 {
			return packedSourceField{}, unsupportedPackedSource()
		}
	case packedBoolTag:
		if f.bits > 1 {
			return packedSourceField{}, invalidPackedSource()
		}
	case packedStringTag:
		if !utf8.Valid(f.data) {
			return packedSourceField{}, invalidPackedSource()
		}
	case packedDoubleTag:
		x := math.Float64frombits(f.bits)
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return packedSourceField{}, invalidPackedSource()
		}
	}
	return f, nil
}

func (d *packedSourceDecoder) value(wire []byte, depth int, mask sourceFieldMask) (resourcev2.Value, error) {
	f, err := packedSelection(wire)
	if err != nil {
		return resourcev2.Value{}, err
	}
	var v resourcev2.Value
	switch f.tag {
	case packedNullTag:
		v.Kind = packedSourceNullKind
	case packedBoolTag:
		v.Kind, v.Bool = "bool", f.bits == 1
	case packedStringTag:
		v.Kind, v.String = packedSourceStringKind, string(f.data)
	case packedIntTag:
		v.Kind, v.Int = "int64", strconv.FormatInt(protowire.DecodeZigZag(f.bits), 10)
	case packedUintTag:
		v.Kind, v.Uint = "uint64", strconv.FormatUint(f.bits, 10)
	case packedDoubleTag:
		v.Kind, v.Double = "double", math.Float64frombits(f.bits)
	case packedTimestampTag:
		return d.timestamp(f.data)
	case packedListTag:
		return d.list(f.data, depth, mask)
	case packedMapTag:
		return d.object(f.data, depth, mask)
	default:
		return resourcev2.Value{}, unexpectedPackedSource(f.tag, packedMapTag)
	}
	return v, nil
}

func (d *packedSourceDecoder) timestamp(wire []byte) (resourcev2.Value, error) {
	var seconds, nanos uint64
	var seenSeconds, seenNanos bool
	for len(wire) != 0 {
		f, rest, err := takePackedSourceField(wire)
		if err != nil {
			return resourcev2.Value{}, err
		}
		if d.fields == 0 {
			return resourcev2.Value{}, packedSourceLimit()
		}
		d.fields--
		switch {
		case f.tag == packedSecondsTag && !seenSeconds:
			seconds, seenSeconds = f.bits, true
		case f.tag == packedNanosTag && !seenNanos:
			nanos, seenNanos = f.bits, true
		default:
			return resourcev2.Value{}, unexpectedPackedSource(f.tag, packedNanosTag)
		}
		wire = rest
	}
	const minSeconds, maxSeconds, maxNanos = -62135596800, 253402300799, 999999999
	s := protowire.DecodeZigZag(seconds)
	if s < minSeconds || s > maxSeconds || nanos > maxNanos {
		return resourcev2.Value{}, invalidPackedSource()
	}
	return resourcev2.TimestampValue(time.Unix(s, int64(nanos))), nil
}

// Count actual children before sizing containers. Reserve siblings up front so
// deep children cannot each spend the same budget. Every child needs its repeated
// field and a Value selection; map entries also require the ValueEntry.value field.
func (d *packedSourceDecoder) children(wire []byte, depth, fieldsPerChild int) (int, error) {
	if depth == resourcev2.MaxValueDepth && len(wire) != 0 {
		return 0, packedSourceLimit()
	}
	maxCount := min(d.nodes, d.fields/fieldsPerChild)
	var count int
	for len(wire) != 0 {
		f, rest, err := takePackedSourceField(wire)
		if err != nil {
			return 0, err
		}
		if f.tag != packedChildTag || len(f.data) == 0 {
			return 0, unexpectedPackedSource(f.tag, packedChildTag)
		}
		count++
		if count > maxCount {
			return 0, packedSourceLimit()
		}
		wire = rest
	}
	d.nodes -= count
	d.fields -= count * fieldsPerChild
	return count, nil
}

func (d *packedSourceDecoder) list(wire []byte, depth int, mask sourceFieldMask) (resourcev2.Value, error) {
	const fieldsPerChild = 2
	n, err := d.children(wire, depth, fieldsPerChild)
	if err != nil {
		return resourcev2.Value{}, err
	}
	var v resourcev2.Value
	v.Kind, v.List = packedSourceListKind, make([]resourcev2.Value, n)
	end := 0
	for i := range v.List {
		// children checked the one-byte tag and payload lengths.
		data, consumed := protowire.ConsumeBytes(wire[1:])
		wire = wire[1+consumed:]
		next, selected := mask.element(i)
		if !selected || !next.within(data) {
			v.List[i].Kind = packedSourceNullKind // The indexes of the elements that the reader named stay.
			continue
		}
		v.List[i], err = d.value(data, depth+1, next)
		if err != nil {
			return resourcev2.Value{}, err
		}
		end = i + 1
	}
	v.List = v.List[:end]
	return v, nil
}

func (d *packedSourceDecoder) object(wire []byte, depth int, mask sourceFieldMask) (resourcev2.Value, error) {
	const fieldsPerChild = 3
	n, err := d.children(wire, depth, fieldsPerChild)
	if err != nil {
		return resourcev2.Value{}, err
	}
	var v resourcev2.Value
	if mask != nil {
		n = min(n, len(mask))
	}
	v.Kind, v.Map = packedSourceMapKind, make(map[string]resourcev2.Value, n)
	for len(wire) != 0 {
		raw, consumed := protowire.ConsumeBytes(wire[1:])
		name, data, entryErr := d.entry(raw)
		if entryErr != nil {
			return resourcev2.Value{}, entryErr
		}
		wire = wire[1+consumed:]
		next, selected := mask.member(name)
		if !selected || !next.within(data) {
			continue
		}
		key := string(name)
		if _, exists := v.Map[key]; exists {
			return resourcev2.Value{}, invalidPackedSource()
		}
		value, valueErr := d.value(data, depth+1, next)
		if valueErr != nil {
			return resourcev2.Value{}, valueErr
		}
		v.Map[key] = value
	}
	return v, nil
}

func (d *packedSourceDecoder) entry(wire []byte) ([]byte, []byte, error) {
	var key, value []byte
	for len(wire) != 0 {
		f, rest, err := takePackedSourceField(wire)
		if err != nil {
			return nil, nil, err
		}
		switch {
		case f.tag == packedKeyTag && key == nil && utf8.Valid(f.data):
			if d.fields == 0 {
				return nil, nil, packedSourceLimit()
			}
			d.fields--
			key = f.data
		case f.tag == packedEntryTag && value == nil:
			value = f.data
		default:
			return nil, nil, unexpectedPackedSource(f.tag, packedEntryTag)
		}
		wire = rest
	}
	if len(value) == 0 {
		return nil, nil, invalidPackedSource()
	}
	return key, value, nil // An absent key is the protobuf default, an empty string.
}

// member is the mask of a member of a map, and whether the mask takes any of it.
func (mask sourceFieldMask) member(name []byte) (sourceFieldMask, bool) {
	if mask == nil {
		return nil, true
	}
	next, selected := mask[string(name)]
	return next, selected
}

// element is the mask of an element of a list, and whether the mask takes any of it: what is named of the element by its index, and of every element. Only here is it known that `*` stands in a list.
func (mask sourceFieldMask) element(i int) (sourceFieldMask, bool) {
	if mask == nil {
		return nil, true
	}
	every, all := mask[anyElement]
	next, selected := mask[strconv.Itoa(i)]
	switch {
	case all && selected:
		return next.and(every), true
	case selected:
		return next, true
	default:
		return every, all
	}
}

// within says whether the value can hold what the mask names: a pointer below a scalar names nothing.
func (mask sourceFieldMask) within(wire []byte) bool {
	return mask == nil || len(wire) != 0 && (uint64(wire[0]) == packedMapTag || uint64(wire[0]) == packedListTag)
}

// Include the wrapper, separator and longest timestamp or numeric payload. JSON strings and map keys
// can expand to six bytes per input byte, as in sourceViewSize.
const (
	projectedNodeBytes = 64
	jsonByteExpansion  = 6
)

// jsonNameBytes bounds a member's name in JSON, with its quotes, colon and comma. A body can be mostly names, so only a byte that may be escaped counts as an escape.
func jsonNameBytes(name []byte) int {
	size := len(`"":,`)
	for _, b := range name {
		if b < ' ' || b >= utf8.RuneSelf || strings.IndexByte(`"\<>&`, b) >= 0 {
			size += jsonByteExpansion
		} else {
			size++
		}
	}
	return size
}

// projectedBound bounds the JSON of a body and of its kinds, whole without a mask. Walk only selected branches of
// the immutable, already checked wire tree. No body is decoded under the session lock. The worker charges
// the window for the actual event after it prunes the tree, not for this reservation.
func (mask sourceFieldMask) projectedBound(wire []byte, depth int) (int, bool) {
	value, _, err := takePackedSourceField(wire)
	if err != nil || depth > resourcev2.MaxValueDepth {
		return 0, false
	}
	if value.tag == packedMapTag || value.tag == packedListTag {
		return mask.projectedContainerBound(value, depth)
	}
	if mask != nil {
		return 0, true // A pointer below a scalar selects nothing.
	}
	return projectedNodeBytes + jsonByteExpansion*len(value.data), true
}

func (mask sourceFieldMask) projectedContainerBound(value packedSourceField, depth int) (int, bool) {
	d := packedSourceDecoder{nodes: 0, fields: resourcev2.MaxWireFields}
	size, last := projectedNodeBytes, 0
	for i, children := 0, value.data; len(children) != 0; i++ {
		child, rest, err := takePackedSourceField(children)
		if err != nil {
			return 0, false
		}
		children = rest
		var next sourceFieldMask
		data, extra := child.data, 0
		var selected bool
		if value.tag == packedMapTag {
			key, entry, entryErr := d.entry(data)
			if entryErr != nil {
				return 0, false
			}
			name := jsonNameBytes(key)
			data, extra = entry, name+name // The kinds can name the member too.
			next, selected = mask.member(key)
		} else {
			next, selected = mask.element(i)
		}
		if !selected {
			continue
		}
		n, ok := next.projectedBound(data, depth+1)
		if !ok {
			return 0, false
		}
		if n == 0 {
			continue
		}
		if value.tag == packedListTag {
			// keep fills gaps before the last selected index with nulls and truncates the tail.
			extra = (i - last) * len(`null,`)
			last = i + 1
		}
		size += n + extra
	}
	return size, true
}

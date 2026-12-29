package resource

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourcepb "github.com/omniviewdev/plugin-sdk/proto/resource/v2"
)

func checkedPackedSourceBody(wire []byte) (resourcev2.Value, error) {
	var value resourcepb.Value
	if err := proto.Unmarshal(wire, &value); err != nil {
		return resourcev2.Value{}, err
	}
	return resourcev2.FromProtoValue(&value)
}

func packSourceTestValue(t testing.TB, v resourcev2.Value) (*resourcepb.Value, []byte) {
	t.Helper()
	p, err := resourcev2.ToProtoValue(v)
	require.NoError(t, err)
	wire, err := proto.Marshal(p)
	require.NoError(t, err)
	return p, wire
}

func requirePackedSourceBody(t *testing.T, body []byte) resourcev2.Value {
	t.Helper()
	want, err := checkedPackedSourceBody(body)
	require.NoError(t, err)
	got, err := decodeSourceBody(sourceMember{body: body}, nil)
	require.NoError(t, err)
	require.Equal(t, want, got)
	return got
}

func TestSourcePackedDecodeMatchesSDKSelections(t *testing.T) {
	variants := map[protoreflect.Name][]resourcev2.Value{
		"null_value":   {{Kind: "null"}},
		"bool_value":   {{Kind: "bool"}, {Kind: "bool", Bool: true}},
		"string_value": {{Kind: "string"}, {Kind: "string", String: "a\x00é子"}},
		"int64_value": {
			{Kind: "int64", Int: "0"},
			{Kind: "int64", Int: "-9223372036854775808"},
			{Kind: "int64", Int: "9223372036854775807"},
		},
		"uint64_value": {{Kind: "uint64", Uint: "0"}, {Kind: "uint64", Uint: "18446744073709551615"}},
		"double_value": {
			{Kind: "double"},
			{Kind: "double", Double: math.Copysign(0, -1)},
			{Kind: "double", Double: -math.MaxFloat64},
			{Kind: "double", Double: math.SmallestNonzeroFloat64},
		},
		"timestamp_value": {
			{Kind: "timestamp", Timestamp: "0001-01-01T00:00:00Z"},
			{Kind: "timestamp", Timestamp: "9999-12-31T23:59:59.999999999Z"},
			{Kind: "timestamp", Timestamp: "1970-01-01T00:00:00Z"},
			{Kind: "timestamp", Timestamp: "1970-01-01T00:00:00.000000001Z"},
			{Kind: "timestamp", Timestamp: "2000-02-29T23:59:59.0012000-03:30"},
		},
		"list_value": {{Kind: "list"}, {Kind: "list", List: []resourcev2.Value{{Kind: "bool"}, {Kind: "null"}}}},
		"map_value": {
			{Kind: "map"},
			{Kind: "map", Map: map[string]resourcev2.Value{
				"": {Kind: "string"}, "é": {Kind: "map"}, "子": {Kind: "list"},
			}},
		},
	}
	selection := (&resourcepb.Value{}).ProtoReflect().Descriptor().Oneofs().ByName("selection")
	require.NotNil(t, selection)
	fields := selection.Fields()
	require.Len(t, variants, fields.Len(), "cover every SDK Value selection")
	for i := range fields.Len() {
		field := fields.Get(i)
		t.Run(string(field.Name()), func(t *testing.T) {
			values := variants[field.Name()]
			require.NotEmpty(t, values)
			for _, value := range values {
				p, wire := packSourceTestValue(t, value)
				require.Equal(t, field.Name(), p.ProtoReflect().WhichOneof(selection).Name())
				got := requirePackedSourceBody(t, wire)
				native, err := resourcev2.NativeFromValue(got)
				require.NoError(t, err)
				wantJSON, err := json.Marshal(native)
				require.NoError(t, err)
				body, err := new(controller).ingestBody(sourceMember{body: wire})
				require.NoError(t, err)
				require.Equal(t, wantJSON, body) //nolint:testifylint // Exact bytes matter: JSONEq rounds integers and loses negative zero.
				require.Equal(t, math.Float64bits(value.Double), math.Float64bits(got.Double), "preserve signed zero")
			}
		})
	}
}

func testPackedField(number protowire.Number, payload []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, number, protowire.BytesType), payload)
}

func TestSourcePackedDecodeRejectsMalformedSDKValues(t *testing.T) {
	const unsupported = "UNSUPPORTED"
	const invalid = "INVALID_REQUEST"
	const rawError = "INTERNAL"
	const accepted = "accepted"
	varint := func(number protowire.Number, value uint64) []byte {
		return protowire.AppendVarint(protowire.AppendTag(nil, number, protowire.VarintType), value)
	}
	fixed64 := func(value float64) []byte {
		return protowire.AppendFixed64(protowire.AppendTag(nil, 6, protowire.Fixed64Type), math.Float64bits(value))
	}
	mapWithEntry := func(entry []byte) []byte { return testPackedField(9, testPackedField(1, entry)) }
	mapValue := testPackedField(2, []byte{0x0a, 0})
	defaultKeyEntry := testPackedField(1, mapValue)
	for _, tc := range []struct {
		name      string
		wire      []byte
		code      string
		reference string // Override where generated unmarshalling rejects or erases raw fields.
	}{
		{name: "missing selection", code: invalid},
		{name: "unknown selection", wire: testPackedField(10, nil), code: unsupported},
		{name: "unknown null field", wire: testPackedField(1, varint(1, 1)), code: unsupported},
		{name: "truncated tag", wire: []byte{0x80}, code: invalid, reference: rawError},
		{name: "truncated length", wire: []byte{0x1a, 2, 'x'}, code: invalid, reference: rawError},
		{name: "overflow length", wire: protowire.AppendVarint([]byte{0x1a}, math.MaxUint64), code: invalid, reference: rawError},
		{name: "truncated double", wire: []byte{0x31, 0}, code: invalid, reference: rawError},
		{name: "infinite double", wire: fixed64(math.Inf(1)), code: invalid},
		{name: "NaN double", wire: fixed64(math.NaN()), code: invalid},
		{name: "invalid string", wire: testPackedField(3, []byte{0xff}), code: invalid, reference: rawError},
		{name: "wrong selection type", wire: testPackedField(2, nil), code: invalid, reference: unsupported},
		{name: "noncanonical bool", wire: varint(2, 2), code: invalid, reference: accepted},
		{name: "overlong integer", wire: []byte{0x28, 0x80, 0}, code: invalid, reference: accepted},
		{name: "multiple selections", wire: []byte{0x0a, 0, 0x10, 0}, code: invalid, reference: accepted},
		{name: "timestamp before year one", wire: testPackedField(7, varint(1, protowire.EncodeZigZag(-62135596801))), code: invalid},
		{name: "timestamp after year 9999", wire: testPackedField(7, varint(1, protowire.EncodeZigZag(253402300800))), code: invalid},
		{name: "invalid nanos", wire: testPackedField(7, varint(2, 1_000_000_000)), code: invalid},
		{name: "overflow nanos", wire: testPackedField(7, varint(2, math.MaxUint32+1)), code: invalid, reference: accepted},
		{name: "duplicate nanos", wire: testPackedField(7, []byte{0x10, 1, 0x10, 2}), code: invalid, reference: accepted},
		{name: "unknown timestamp field", wire: testPackedField(7, varint(3, 1)), code: unsupported},
		{name: "list child without selection", wire: testPackedField(8, testPackedField(1, nil)), code: invalid},
		{name: "unknown list field", wire: testPackedField(8, varint(2, 1)), code: unsupported},
		{name: "invalid map key", wire: mapWithEntry(append(testPackedField(1, []byte{0xff}), mapValue...)), code: invalid, reference: rawError},
		{name: "duplicate map keys", wire: testPackedField(9, append(defaultKeyEntry, defaultKeyEntry...)), code: invalid},
		{name: "duplicate key fields", wire: mapWithEntry(append([]byte{0x0a, 0, 0x0a, 1, 'x'}, mapValue...)), code: invalid, reference: accepted},
		{name: "empty map entry", wire: mapWithEntry(nil), code: invalid},
		{name: "map entry missing value selection", wire: mapWithEntry(testPackedField(2, nil)), code: invalid},
		{name: "unknown map entry field", wire: mapWithEntry(append(varint(3, 1), mapValue...)), code: unsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, checkedErr := checkedPackedSourceBody(tc.wire)
			switch tc.reference {
			case accepted:
				require.NoError(t, checkedErr)
			case "":
				require.Equal(t, tc.code, resourcev2.ErrorCode(checkedErr))
			default:
				require.Equal(t, tc.reference, resourcev2.ErrorCode(checkedErr))
			}
			body, bodyErr := new(controller).ingestBody(sourceMember{body: tc.wire})
			require.Equal(t, tc.code, resourcev2.ErrorCode(bodyErr))
			require.Nil(t, body)
			got, err := decodeSourceBody(sourceMember{body: tc.wire}, nil)
			require.Equal(t, tc.code, resourcev2.ErrorCode(err))
			require.Zero(t, got)
		})
	}
}

func TestSourcePackedDecodeBounds(t *testing.T) {
	t.Run("semantic depth", func(t *testing.T) {
		v := resourcev2.Value{Kind: "map"}
		for range resourcev2.MaxValueDepth {
			v = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"": v}}
		}
		_, atLimit := packSourceTestValue(t, v)
		requirePackedSourceBody(t, atLimit)
		overLimit := testPackedField(8, testPackedField(1, atLimit))
		_, checkedErr := checkedPackedSourceBody(overLimit)
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(checkedErr))
		body, bodyErr := new(controller).ingestBody(sourceMember{body: overLimit})
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(bodyErr))
		require.Nil(t, body)
		got, err := decodeSourceBody(sourceMember{body: overLimit}, nil)
		require.Equal(t, resourcev2.ErrorCode(checkedErr), resourcev2.ErrorCode(err))
		require.Zero(t, got)
	})
	t.Run("shared node and field budgets", func(t *testing.T) {
		_, wire := packSourceTestValue(t, resourcev2.Value{Kind: "list", List: []resourcev2.Value{
			{Kind: "list", List: []resourcev2.Value{{Kind: "null"}, {Kind: "bool"}}},
			{Kind: "map", Map: map[string]resourcev2.Value{"k": {Kind: "timestamp", Timestamp: "1970-01-01T00:00:01.1Z"}}},
		}})
		want, err := checkedPackedSourceBody(wire)
		require.NoError(t, err)
		// Model an enclosing decoder's remaining budget. This needs five child
		// nodes and fourteen fields after reserving its root, including key and timestamp.
		const nodes, fields = 5, 14
		atLimit := packedSourceDecoder{nodes: nodes, fields: fields}
		got, err := atLimit.value(wire, 0, nil)
		require.NoError(t, err)
		require.Equal(t, want, got)
		for _, budget := range []packedSourceDecoder{{nodes: nodes - 1, fields: fields}, {nodes: nodes, fields: fields - 1}} {
			graph := budget
			body, bodyErr := graph.appendGraphJSON(nil, wire, 0)
			require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(bodyErr))
			require.Nil(t, body)
			partial, budgetErr := budget.value(wire, 0, nil)
			require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(budgetErr))
			require.Zero(t, partial)
		}
	})
}

// What a reader's pointers take of a body. `*` stands for each element of a list, and the list and the maps on the way to a named field stay when the field is missing, so that a reader can
// tell an object without a status from one whose status has no count.
func TestSourceBodyIsCutToWhatTheReaderNames(t *testing.T) {
	word := func(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }
	mapOf := func(m map[string]resourcev2.Value) resourcev2.Value {
		return resourcev2.Value{Kind: "map", Map: m}
	}
	list := func(elements ...resourcev2.Value) resourcev2.Value {
		return resourcev2.Value{Kind: "list", List: elements}
	}
	_, body := packSourceTestValue(t, mapOf(map[string]resourcev2.Value{
		"name": word("web"),
		"spec": mapOf(map[string]resourcev2.Value{
			"containers": list(mapOf(map[string]resourcev2.Value{"name": word("api"), "image": word("a")}), mapOf(map[string]resourcev2.Value{"image": word("b")}), mapOf(map[string]resourcev2.Value{"name": word("log"), "image": word("c")})),
			"args":       list(word("x"), word("y")),
			"*":          mapOf(map[string]resourcev2.Value{"star": word("s"), "other": word("o")}),
			"0":          mapOf(map[string]resourcev2.Value{"safe": word("shown"), "password": word("hidden")}),
		}),
		"status": mapOf(map[string]resourcev2.Value{"phase": word("Running")}),
	}))
	for _, tc := range []struct {
		fields []string
		want   string
	}{
		{[]string{"/spec/containers/*/name"}, `{"spec":{"containers":[{"name":"api"},{},{"name":"log"}]}}`},
		{[]string{"/spec/containers/1/image"}, `{"spec":{"containers":[null,{"image":"b"}]}}`},
		{[]string{"/spec/containers/*/name", "/spec/containers/0/image"}, `{"spec":{"containers":[{"image":"a","name":"api"},{},{"name":"log"}]}}`},
		{[]string{"/spec/containers/0/image", "/spec/containers/*"}, `{"spec":{"containers":[{"image":"a","name":"api"},{"image":"b"},{"image":"c","name":"log"}]}}`},
		{[]string{"/spec/containers/9"}, `{"spec":{"containers":[]}}`},
		{[]string{"/spec/args/*"}, `{"spec":{"args":["x","y"]}}`},
		{[]string{"/spec/args/*/below"}, `{"spec":{"args":[]}}`},
		{[]string{"/spec/*/star"}, `{"spec":{"*":{"star":"s"}}}`},
		// In a map a number is a name like any other: `*` gives it nothing.
		{[]string{"/spec/*/password", "/spec/0/safe"}, `{"spec":{"*":{},"0":{"safe":"shown"}}}`},
		{[]string{"/status/ready", "/gone/count", "/name/below"}, `{"status":{}}`},
		{[]string{"/status", "/status/phase"}, `{"status":{"phase":"Running"}}`},
	} {
		cut, err := decodeSourceBody(sourceMember{body: body}, sourceFields(viewdata.Projection{Fields: tc.fields}))
		require.NoError(t, err)
		plain, err := viewdata.NewPlainRecord(resourcev2.Record{Body: cut})
		require.NoError(t, err)
		require.Equal(t, tc.want, string(plain.Body), tc.fields)
		whole, err := decodeSourceBody(sourceMember{body: body}, nil)
		require.NoError(t, err)
		sourceFields(viewdata.Projection{Fields: tc.fields}).cut(&whole)
		require.Equal(t, cut, whole, "a record that is judged whole is cut alike: %v", tc.fields)
	}
	_, scalar := packSourceTestValue(t, word("whole"))
	for _, projection := range []viewdata.Projection{{NoBody: true}, {Fields: []string{"/name"}}} {
		cut, err := decodeSourceBody(sourceMember{body: scalar}, sourceFields(projection))
		require.NoError(t, err)
		require.Equal(t, members(map[string]resourcev2.Value{}), cut, "a body that has no members gives a reader of members none of it")
	}
}

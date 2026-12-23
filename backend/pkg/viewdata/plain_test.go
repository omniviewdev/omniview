package viewdata_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata/viewdatatest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The runtime's value.test.ts reads the same bodies and kinds, so that the two sides of the wire agree.
func TestAPlainRecordIsItsJSONAndTheKindsThatJSONDoesNotSay(t *testing.T) {
	t.Parallel()
	object := func(name string, value resourcev2.Value) resourcev2.Value {
		return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{name: value}}
	}
	for _, test := range []struct {
		name  string
		value resourcev2.Value
		body  string
		kinds string
	}{
		{"null", resourcev2.Value{Kind: "null"}, `null`, ``},
		{"a boolean", resourcev2.Value{Kind: "bool", Bool: true}, `true`, ``},
		{"text", resourcev2.Value{Kind: "string", String: "api \"0\"\\\n\u2028é"}, `"api \"0\"\\\n\u2028é"`, ``},
		{"text that reads as a number", resourcev2.Value{Kind: "string", String: "7"}, `"7"`, ``},
		{"a whole number", resourcev2.Value{Kind: "int64", Int: "-7"}, `-7`, ``},
		{"the largest number JavaScript holds", resourcev2.Value{Kind: "int64", Int: "9007199254740991"}, `9007199254740991`, ``},
		{"one more", resourcev2.Value{Kind: "int64", Int: "9007199254740992"}, `"9007199254740992"`, `"int64"`},
		{"the smallest int64", resourcev2.Value{Kind: "int64", Int: "-9223372036854775808"}, `"-9223372036854775808"`, `"int64"`},
		{"an unsigned number", resourcev2.Value{Kind: "uint64", Uint: "7"}, `7`, `"uint64"`},
		{"the largest uint64", resourcev2.Value{Kind: "uint64", Uint: "18446744073709551615"}, `"18446744073709551615"`, `"uint64"`},
		{"a fraction", resourcev2.Value{Kind: "double", Double: 1.25}, `1.25`, ``},
		{"a small fraction", resourcev2.Value{Kind: "double", Double: 5e-324}, `5e-324`, ``},
		{"a whole double", resourcev2.Value{Kind: "double", Double: 3}, `3`, `"double"`},
		{"a large double", resourcev2.Value{Kind: "double", Double: 1e300}, `1e+300`, `"double"`},
		{"negative zero", resourcev2.Value{Kind: "double", Double: math.Copysign(0, -1)}, `-0`, `"double"`},
		{"a timestamp", resourcev2.Value{Kind: "timestamp", Timestamp: "2026-12-23T01:02:03.000000004Z"}, `"2026-12-23T01:02:03.000000004Z"`, `"timestamp"`},
		{"an empty list", resourcev2.Value{Kind: "list", List: []resourcev2.Value{}}, `[]`, ``},
		{"an empty object", resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}, `{}`, ``},
		{
			"the kinds of some members", resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
				"":     {Kind: "uint64", Uint: "1"},
				"a/b~": object("deep", resourcev2.Value{Kind: "double", Double: 0}),
				"list": {Kind: "list", List: []resourcev2.Value{{Kind: "int64", Int: "1"}, {Kind: "uint64", Uint: "2"}, {Kind: "null"}, {Kind: "timestamp", Timestamp: "2026-12-23T01:02:03Z"}}},
				"name": {Kind: "string", String: "web"},
				"spec": object("replicas", resourcev2.Value{Kind: "int64", Int: "3"}),
			}},
			`{"":1,"a/b~":{"deep":0},"list":[1,2,null,"2026-12-23T01:02:03Z"],"name":"web","spec":{"replicas":3}}`,
			`{"":"uint64","a/b~":{"deep":"double"},"list":{"1":"uint64","3":"timestamp"}}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			told, err := viewdata.NewPlainRecord(resourcev2.Record{Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "p", Authority: "a", Type: "widgets", ID: "a"}}, Body: test.value})
			require.NoError(t, err)
			require.JSONEq(t, test.body, string(told.Body))
			require.Equal(t, test.kinds, string(told.BodyKinds))

			wire, err := json.Marshal(told)
			require.NoError(t, err)
			require.Equal(t, test.kinds != "", strings.Contains(string(wire), "bodyKinds"))
			var read viewdata.PlainRecord
			require.NoError(t, json.Unmarshal(wire, &read))
			exact := viewdatatest.Exact(read)
			require.Equal(t, test.value, exact)
			require.Equal(t, math.Signbit(test.value.Double), math.Signbit(exact.Double))
		})
	}
}

func TestAPlainRecordTakesNoValueThatJSONHasNoWordFor(t *testing.T) {
	t.Parallel()
	deep := resourcev2.Value{Kind: "null"}
	for range resourcev2.MaxValueDepth + 1 {
		deep = resourcev2.Value{Kind: "list", List: []resourcev2.Value{deep}}
	}
	for name, value := range map[string]resourcev2.Value{
		"no kind":  {},
		"infinity": {Kind: "double", Double: math.Inf(1)},
		"no number": {Kind: "list", List: []resourcev2.Value{
			{Kind: "double", Double: math.NaN()},
		}},
		"too deep": deep,
	} {
		_, err := viewdata.NewPlainRecord(resourcev2.Record{Body: value})
		require.Error(t, err, name)
	}
}

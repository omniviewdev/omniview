package resource

import (
	"encoding/json"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The scans of the ingest and of the live walk do not validate the body they are given (see [graphextract.Reader.ScanValid]): it is what the host encoded from the checked value of a member, and never the bytes of a
// plugin. These hold ingestBody to that: whatever a member holds, what comes out is JSON and text, or an error.
func TestIngestBodyIsJSONThatTheHostEncodedWhateverTheMemberHolds(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	nasty := "a\x00\"\\</>&\u2028\u2029é子\U0001F600\x7f"
	for name, value := range map[string]resourcev2.Value{
		"text that JSON must escape": {Kind: "string", String: nasty},
		"keys that JSON must escape": {Kind: "map", Map: map[string]resourcev2.Value{nasty: {Kind: "string", String: nasty}, "": {Kind: "null"}}},
		"every scalar": {Kind: "list", List: []resourcev2.Value{
			{Kind: "int64", Int: "-9223372036854775808"}, {Kind: "uint64", Uint: "18446744073709551615"}, {Kind: "double", Double: 1.5}, {Kind: "bool", Bool: true},
			{Kind: "timestamp", Timestamp: "2000-02-29T23:59:59.0012000-03:30"}, {Kind: "null"},
		}},
	} {
		_, wire := packSourceTestValue(t, value)

		body, err := ctrl.ingestBody(sourceMember{body: wire})

		require.NoError(t, err, name)
		assert.True(t, json.Valid(body), name)
		assert.True(t, utf8.Valid(body), name)
		decoded := requirePackedSourceBody(t, wire)
		native, err := resourcev2.NativeFromValue(decoded)
		require.NoError(t, err)
		want, err := json.Marshal(native)
		require.NoError(t, err)
		require.Equal(t, want, body, name)
	}

	notUTF8 := protowire.AppendBytes(protowire.AppendTag(nil, 3, protowire.BytesType), []byte{'o', 'k', 0xff, 0xfe})
	body, err := ctrl.ingestBody(sourceMember{body: notUTF8})
	require.Error(t, err, "text that is not UTF-8 is no value of the SDK, and no JSON is made of it")
	assert.Empty(t, body)
}

func TestIngestBodyOrdersNestedKeysAndRejectsDuplicates(t *testing.T) {
	entry := func(key string) []byte {
		item := append(testPackedField(1, []byte(key)), testPackedField(2, testPackedField(1, nil))...)
		return testPackedField(1, item)
	}
	nested := func(keys ...string) sourceMember {
		var entries []byte
		for _, key := range keys {
			entries = append(entries, entry(key)...)
		}
		return sourceMember{body: testPackedField(8, testPackedField(1, testPackedField(9, entries)))}
	}
	ctrl := new(controller)
	body, err := ctrl.ingestBody(nested("b", "a"))
	require.NoError(t, err)
	require.Equal(t, `[{"a":null,"b":null}]`, string(body))
	body, err = ctrl.ingestBody(nested("a", "b", "a"))
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
	require.Nil(t, body)
}

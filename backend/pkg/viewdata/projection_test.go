package viewdata

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAProjectionDecodesToTheFieldsAndFactsItNames(t *testing.T) {
	p, err := DecodeProjection([]byte(`{"fields":["/metadata/name","/spec/a~1b","/spec/c~0d","/items/0"],"facts":["ready","phase.reason"],"displayName":true}`))
	require.NoError(t, err)
	require.Equal(t, Projection{
		Fields:      []string{"/metadata/name", "/spec/a~1b", "/spec/c~0d", "/items/0"},
		Facts:       []string{"ready", "phase.reason"},
		DisplayName: true,
	}, p)
	require.False(t, p.Empty())
	require.NoError(t, p.Validate())

	// Every member is optional, and a projection that names nothing is empty: its reader takes whole records.
	for _, text := range []string{`{}`, `{"fields":[]}`, `{"facts":[],"displayName":false}`} {
		empty, emptyErr := DecodeProjection([]byte(text))
		require.NoError(t, emptyErr, text)
		require.True(t, empty.Empty(), text)
	}

	// A projection writes itself as it is read.
	written, err := json.Marshal(p)
	require.NoError(t, err)
	again, err := DecodeProjection(written)
	require.NoError(t, err)
	require.Equal(t, p, again)
}

func TestEveryRefusalOfAProjectionNamesItsFieldAndRepeatsNoValue(t *testing.T) {
	names := func(n int, prefix string) string {
		entries := make([]string, n)
		for i := range entries {
			entries[i] = `"` + prefix + strconv.Itoa(i) + `"`
		}
		return "[" + strings.Join(entries, ",") + "]"
	}
	factNames := func(n int) string {
		entries := make([]string, n)
		for i := range entries {
			entries[i] = `"f` + strings.Repeat("a", i/26) + string(rune('a'+i%26)) + `"`
		}
		return "[" + strings.Join(entries, ",") + "]"
	}
	cases := []struct {
		name, text, message string
	}{
		{"not json", `{`, `Projection field "projection" is not one JSON value.`},
		{"a list", `[]`, `Projection field "projection" is not a JSON object.`},
		{"null", `null`, `Projection field "projection" is not a JSON object.`},
		{"a member twice", `{"fields":[],"fields":[]}`, `Projection field "projection" is not one JSON value.`},
		{"over its cap", `{"fields":[]}` + strings.Repeat(" ", MaxProjectionBytes), `Projection field "projection" is over its cap of 16384 bytes.`},
		{"a member it lacks", `{"colour":"SENTINEL"}`, `Projection field "colour" is not defined for a projection.`},
		{"a member of a binding", `{"plugin":"SENTINEL"}`, `Projection field "plugin" is not defined for a projection.`},
		{"first member left over, in order", `{"zeta":1,"alpha":2}`, `Projection field "alpha" is not defined for a projection.`},
		{"fields that is null", `{"fields":null}`, `Projection field "fields" must not be null.`},
		{"fields that is a string", `{"fields":"/SENTINEL"}`, `Projection field "fields" is not valid.`},
		{"a field that is a number", `{"fields":[5]}`, `Projection field "fields" is not valid.`},
		{"a field that is null", `{"fields":[null]}`, `Projection field "fields" is not valid.`},
		{"a field that is not a pointer", `{"fields":["metadata/SENTINEL"]}`, `Projection field "fields" is not valid.`},
		{"a field that is the whole body", `{"fields":[""]}`, `Projection field "fields" is not valid.`},
		{"a field with a bad escape", `{"fields":["/a~2"]}`, `Projection field "fields" is not valid.`},
		{"a field that ends in a tilde", `{"fields":["/a~"]}`, `Projection field "fields" is not valid.`},
		{"a field with a control character", `{"fields":["/a\u0001"]}`, `Projection field "fields" is not valid.`},
		{"a field that is too long", `{"fields":["/` + strings.Repeat("a", maxPointerBytes) + `"]}`, `Projection field "fields" is not valid.`},
		{"a field with too many steps", `{"fields":["` + strings.Repeat("/a", maxPointerTokens+1) + `"]}`, `Projection field "fields" is not valid.`},
		{"a field twice", `{"fields":["/a","/b","/a"]}`, `Projection field "fields" names an entry twice.`},
		{"65 fields", `{"fields":` + names(MaxProjectionFields+1, "/f") + `}`, `Projection field "fields" is over its cap of 64 entries.`},
		{"a fact that begins with a capital", `{"facts":["Ready"]}`, `Projection field "facts" is not valid.`},
		{"a fact that begins with a digit", `{"facts":["1ready"]}`, `Projection field "facts" is not valid.`},
		{"a fact with an underscore", `{"facts":["ready_now"]}`, `Projection field "facts" is not valid.`},
		{"a fact that is empty", `{"facts":[""]}`, `Projection field "facts" is not valid.`},
		{"a fact over 64 bytes", `{"facts":["a` + strings.Repeat("b", 64) + `"]}`, `Projection field "facts" is not valid.`},
		{"a fact twice", `{"facts":["ready","ready"]}`, `Projection field "facts" names an entry twice.`},
		{"65 facts", `{"facts":` + factNames(MaxProjectionFacts+1) + `}`, `Projection field "facts" is over its cap of 64 entries.`},
		{"displayName that is a string", `{"displayName":"SENTINEL"}`, `Projection field "displayName" is not valid.`},
		{"displayName that is null", `{"displayName":null}`, `Projection field "displayName" must not be null.`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := DecodeProjection([]byte(c.text))
			code, message := refusal(t, err)
			require.Equal(t, codeInvalid, code)
			require.Equal(t, c.message, message)
			require.NotContains(t, message, "SENTINEL")
		})
	}
	// The cap is the limit: 64 distinct entries are read.
	_, err := DecodeProjection([]byte(`{"fields":` + names(MaxProjectionFields, "/f") + `,"facts":` + factNames(MaxProjectionFacts) + `}`))
	require.NoError(t, err)
}

func TestAProjectionBuiltInGoIsHeldToTheSameRules(t *testing.T) {
	for _, p := range []Projection{
		{Fields: []string{"metadata"}},
		{Fields: []string{"/a", "/a"}},
		{Facts: []string{"Ready"}},
		{Facts: []string{"ready", "ready"}},
	} {
		require.Error(t, p.Validate(), "%v", p)
	}
	require.NoError(t, Projection{}.Validate())
}

// Covering is of the fields a reader names: asked for without any, the whole body would go out as it is.
func TestAProjectionThatCoversNoFieldIsRefused(t *testing.T) {
	require.Error(t, Projection{Conceal: true}.Validate())
	require.NoError(t, Projection{Fields: []string{"/a"}, Conceal: true}.Validate())
}

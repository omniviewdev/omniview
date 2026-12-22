package extmanifest_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest/manifestcases"
)

// The window's decoder is held to the same cases (ui-next/plugins/host/extensionManifestShape.test.ts).
func TestTheCasesOfTheShapeAreDecided(t *testing.T) {
	for _, c := range manifestcases.Load(t) {
		decoded, err := extmanifest.Decode(c.Manifest)
		if c.Accept {
			require.NoError(t, err, c.Name)
			require.NotNil(t, decoded, c.Name)
		} else {
			require.Error(t, err, c.Name)
			require.Nil(t, decoded, c.Name)
		}
	}
}

func TestBytesThatAreNotUTF8AreRefused(t *testing.T) {
	_, err := extmanifest.Decode([]byte("{\"id\":\"a\xff\"}"))
	require.Error(t, err)
}

func TestARefusalNamesTheMemberByItsPath(t *testing.T) {
	for manifest, message := range map[string]string{
		`{"offers":[{},{"label":5}]}`:                   "extensions.v1.json offers[1].label: expected a string of at most 256 UTF-16 units",
		`{"points":[{"fields":{"secret":1}}]}`:          "extensions.v1.json points[0].fields: expected a string of at most 32 UTF-16 units",
		`{"bindings":[{"when":[{"secret":1}]}]}`:        "extensions.v1.json bindings[0].when[0]: expected no other member",
		`{"offers":[{"order":[[[1]]]}]}`:                "extensions.v1.json offers[0].order[0][0]: expected at most 5 nested containers",
		`{"offers":[{"action":{"confirm":[]}}]}`:        "extensions.v1.json offers[0].action.confirm: expected an object",
		`{"points":[],"points":[]}`:                     "extensions.v1.json root: expected JSON with no member written twice",
		`{"schemaVersion":2}`:                           "extensions.v1.json schemaVersion: expected 1",
		`{"points":[{"read":{"row":{"__proto__":1}}}]}`: "extensions.v1.json points[0].read.row: expected a safe member name",
	} {
		_, err := extmanifest.Decode([]byte(manifest))
		require.EqualError(t, err, message, manifest)
	}
}

// A refusal is for a log: nothing a plugin wrote is in it, wherever in the manifest the refused text stands.
func TestARefusalHoldsNothingOfTheManifest(t *testing.T) {
	const canary = "CANARY"
	var whole []byte
	for _, c := range manifestcases.Load(t) {
		if c.Name == "every kind of declaration" {
			whole = c.Manifest
		}
	}
	require.NotEmpty(t, whole)

	var document any
	require.NoError(t, json.Unmarshal(whole, &document))
	refused := 0
	decode := func() {
		data, err := json.Marshal(document)
		require.NoError(t, err)
		if _, refusal := extmanifest.Decode(data); refusal != nil {
			refused++
			require.NotContains(t, refusal.Error(), canary)
		}
	}
	// Every member and item in turn holds a canary of another type or over every bound, and every object a member named by one.
	var spoil func(any)
	spoil = func(value any) {
		switch held := value.(type) {
		case map[string]any:
			held[canary] = canary
			decode()
			delete(held, canary)
			for name, member := range held {
				for _, bad := range []any{strings.Repeat(canary, 300), []any{canary}, map[string]any{canary: []any{canary}}} {
					held[name] = bad
					decode()
				}
				held[name] = member
				spoil(member)
			}
		case []any:
			for i, item := range held {
				held[i] = strings.Repeat(canary, 300)
				decode()
				held[i] = item
				spoil(item)
			}
		}
	}
	spoil(document)
	require.Greater(t, refused, 100, "the canaries reach no refusal")

	// The text a parser would quote: a repeated name, a bad escape, a syntax error.
	for _, text := range []string{
		`{"CANARY":1,"CANARY":2}`, `{"id":"CANARY\q"}`, `{"id":CANARY}`, `{"id":"CANARY"} CANARY`, `{"points":[{"fields":{"CANARY":"a","CANARY":"b"}}]}`, `{"schemaVersion":CANARY}`,
		// The parser's own error names where it stood by the text's names, a map's keys among them.
		`{"points":[{"fields":{"CANARY":x}}]}`,
	} {
		_, err := extmanifest.Decode([]byte(text))
		require.Error(t, err, text)
		require.NotContains(t, err.Error(), canary, text)
	}
}

func FuzzDecode(f *testing.F) {
	for _, c := range manifestcases.Load(f) {
		f.Add(c.Manifest)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		decoded, err := extmanifest.Decode(data)
		require.Equal(t, err == nil, decoded != nil)
	})
}

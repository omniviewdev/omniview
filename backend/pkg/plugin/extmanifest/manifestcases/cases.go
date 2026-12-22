// Package manifestcases reads the cases of extensions.v1.json that the Go and TypeScript decoders are both held to
// (packages/omniviewdev-runtime/src/ui/extensions/manifest.cases.json). Only tests import it.
package manifestcases

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// repeatedPiece is the length of a piece that repeats: its text and how often.
const repeatedPiece = 2

// Case is one manifest text and whether it has the shape of the schema.
type Case struct {
	Name     string
	Accept   bool
	Manifest []byte
}

// Load reads every case. A manifest is written as its text, or as pieces to join: a text, or a text and how often it repeats, with `#` as the number of the repetition.
func Load(t testing.TB) []Case {
	t.Helper()
	_, here, _, ok := runtime.Caller(0)
	require.True(t, ok)
	data, err := os.ReadFile(filepath.Join(filepath.Dir(here), "../../../../..", "packages/omniviewdev-runtime/src/ui/extensions/manifest.cases.json"))
	require.NoError(t, err)
	var written []struct {
		Name     string          `json:"name"`
		Shape    string          `json:"shape"`
		Manifest json.RawMessage `json:"manifest"`
	}
	require.NoError(t, json.Unmarshal(data, &written))
	require.NotEmpty(t, written)
	cases := make([]Case, len(written))
	for i, c := range written {
		require.Contains(t, []string{"accept", "reject"}, c.Shape, c.Name)
		cases[i] = Case{Name: c.Name, Accept: c.Shape == "accept", Manifest: join(t, c.Manifest)}
	}
	return cases
}

func join(t testing.TB, raw json.RawMessage) []byte {
	t.Helper()
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []byte(text)
	}
	var pieces []json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &pieces))
	var joined strings.Builder
	for _, piece := range pieces {
		if json.Unmarshal(piece, &text) == nil {
			joined.WriteString(text)
			continue
		}
		var repeated []any
		require.NoError(t, json.Unmarshal(piece, &repeated))
		require.Len(t, repeated, repeatedPiece)
		part, isText := repeated[0].(string)
		times, isNumber := repeated[1].(float64)
		require.True(t, isText && isNumber)
		for i := range int(times) {
			joined.WriteString(strings.ReplaceAll(part, "#", strconv.Itoa(i)))
		}
	}
	return []byte(joined.String())
}

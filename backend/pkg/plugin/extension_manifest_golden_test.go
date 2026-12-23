package plugin

import (
	jsonv2 "encoding/json/v2"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest/manifestcases"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extplace"
)

var updateManifestGolden = flag.Bool("update-manifest-golden", false, "rewrite testdata/extension_manifest_readers.golden.json") //nolint:gochecknoglobals // a test flag

// What the host reads of every manifest of the shared corpus that has its shape: the places it leaves out, or the refusal of the whole, and what a command's question can be asked from.
type readerAnswers struct {
	Refused string   `json:"refused"`
	Unread  []string `json:"unread"`
	// Questions is nil when no command can be asked from the manifest, and else holds the question of each offer that has one.
	Questions map[string]string `json:"questions"`
}

func answersOf(manifest []byte) readerAnswers {
	answers := readerAnswers{Refused: "", Unread: []string{}, Questions: nil}
	_, unread, err := extplace.Read(manifest)
	if err != nil {
		answers.Refused = err.Error()
	}
	for _, left := range unread {
		answers.Unread = append(answers.Unread, left.Place)
	}
	if decoded, ok := commandManifest(manifest, "acme"); ok {
		answers.Questions = map[string]string{}
		for i := range decoded.Offers {
			if question := commandQuestion(decoded.Offers[i].Action); question != nil {
				answers.Questions[decoded.Offers[i].ID] = question.Title + " | " + question.Body + " | " + question.Verb
			}
		}
	}
	return answers
}

func TestWhatTheHostReadsOfAManifestThatHasItsShape(t *testing.T) {
	got := map[string]readerAnswers{}
	for _, c := range manifestcases.Load(t) {
		if c.Accept {
			got[c.Name] = answersOf(c.Manifest)
		}
	}
	require.NotEmpty(t, got)
	golden := filepath.Join("testdata", "extension_manifest_readers.golden.json")
	// An unavailable answer is nil and an empty one is not: the golden keeps the two apart.
	written, err := jsonv2.Marshal(got, jsonv2.Deterministic(true), jsonv2.FormatNilMapAsNull(true))
	require.NoError(t, err)
	if *updateManifestGolden {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(golden, append(written, '\n'), 0o644))
		return
	}
	held, err := os.ReadFile(golden)
	require.NoError(t, err)
	require.JSONEq(t, string(held), string(written))
}

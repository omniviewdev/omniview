package plugin

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extplace"
)

var updateManifestGolden = flag.Bool("update-manifest-golden", false, "rewrite testdata/extension_manifest_readers.golden.json")

// What the host's three readers of a manifest answer for every manifest of the shared corpus that has its shape: the reads an owner declares, the refusal of a host binding, and what a command's question can be asked from.
type readerAnswers struct {
	Reads       map[string]declaredRead `json:"reads"`
	HostBinding string                  `json:"hostBinding"`
	// Questions is nil when no command can be asked from the manifest, and else holds the question of each offer that has one.
	Questions map[string]string `json:"questions"`
}

// corpusManifest is the text of a case of manifest.cases.json: a string, or pieces to join, each repeated, with `#` as the number of the repetition.
func corpusManifest(t *testing.T, raw json.RawMessage) []byte {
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
		part, times := repeated[0].(string), int(repeated[1].(float64))
		for i := range times {
			joined.WriteString(strings.ReplaceAll(part, "#", strconv.Itoa(i)))
		}
	}
	return []byte(joined.String())
}

type corpusCase struct {
	Name     string          `json:"name"`
	Shape    string          `json:"shape"`
	Manifest json.RawMessage `json:"manifest"`
}

func manifestCorpus(t *testing.T) []corpusCase {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "packages", "omniviewdev-runtime", "src", "ui", "extensions", "manifest.cases.json"))
	require.NoError(t, err)
	var cases []corpusCase
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)
	return cases
}

func answersOf(manifest []byte) readerAnswers {
	answers := readerAnswers{Reads: nil, HostBinding: "", Questions: nil}
	if reads, err := declaredReads(manifest); err == nil {
		answers.Reads = reads
	}
	if err := extplace.CheckHostBindings(manifest); err != nil {
		answers.HostBinding = err.Error()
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
	for _, c := range manifestCorpus(t) {
		if c.Shape == "accept" {
			got[c.Name] = answersOf(corpusManifest(t, c.Manifest))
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
	var want map[string]readerAnswers
	require.NoError(t, json.Unmarshal(held, &want))
	for name, answers := range got {
		require.Equal(t, want[name], answers, name)
	}
	require.Len(t, got, len(want))
}

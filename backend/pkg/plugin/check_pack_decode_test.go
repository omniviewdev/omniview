package plugin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

func withCheckLine(line string) string {
	return strings.Replace(readerPackYAML, "    when:", "    "+line+"\n    when:", 1)
}

// A declaration the format has and the engine cannot compute reads, and the engine refuses its check by the kind of
// the binding. It never runs without the input it declares.
func TestCheckPackBindingsAreRefusedAtLoad(t *testing.T) {
	for kind, declaration := range map[string]string{
		"related":  "{related: {follow: [{rel: owns, dir: in}]}}",
		"history":  "{history: {of: self, field: a, window: 1h, kind: count}}",
		"metric":   "{metric: {signal: cpu.usage}}",
		"events":   "{events: {window: 15m}}",
		"findings": "{findings: {of: self, checks: [policy/other]}}",
		"detector": "{detector: {name: private-value}}",
	} {
		t.Run(kind, func(t *testing.T) {
			pack, err := parseCheckPack("policy", readerPackBundle(t, withCheckLine("bind: {private: "+declaration+"}")), readerPackPath)
			require.NoError(t, err)
			engine, _ := readerPackEngine(t)
			problems := engine.LoadPacks("policy", []check.Pack{pack})
			require.Len(t, problems, 1)
			require.Equal(t, "bind", problems[0].Field)
			require.Equal(t, "unsupported binding kind "+kind, problems[0].Message)
		})
	}
}

// The SDK's decoder holds every member to the shape of the format, which the typed YAML decoder did not.
func TestCheckPackRefusesWhatIsNotTheShapeOfTheFormat(t *testing.T) {
	for _, tc := range []struct{ name, text, field string }{
		{"a param that is null", strings.Replace(readerPackYAML, "state:\n        schema: {type: string}\n        default: failed", "state: ~", 1), "checks[0].params.*"},
		{"a binding of no kind", withCheckLine("bind: {private: ~}"), "checks[0].bind.*"},
		{"a count with a fraction", withCheckLine("bind: {private: {related: {follow: [{rel: owns, dir: in}], max: 3.0}}}"), "checks[0].bind.*.related.max"},
		{"an empty document", "---\n", "a check pack is a mapping"},
		{"a null document", "~\n", "a check pack is a mapping"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseCheckPack("policy", readerPackBundle(t, tc.text), readerPackPath)
			require.ErrorContains(t, err, tc.field)
			require.NotContains(t, err.Error(), "private")
		})
	}
}

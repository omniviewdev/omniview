package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// Every text that an agent reads is made canonical, then redacted, and only then quoted or measured: a control before a key, or inside it, does not hide it from the redaction, and the
// text that is quoted has nothing left for the quote to clean.
func TestTheTextOfAProviderAndTheInstructionsIsRedactedAsItIsShown(t *testing.T) {
	const key = "AKIAIOSFODNN7EXAMPLE"
	for name, spelling := range map[string]string{
		"before":  "x\u202e" + key,
		"inside":  key[:7] + "\u202e" + key[7:],
		"escaped": key[:7] + "\x1b[31m" + key[7:],
	} {
		for kind, shownText := range map[string]string{
			"label":        label("name " + spelling),
			"description":  describe("about " + spelling),
			"host reply":   shown("", "text", "line "+spelling),
			"plugin reply": shown("fixture-plugin", "text", "line "+spelling),
			"instruction":  instructionField("text " + spelling),
		} {
			require.NotContains(t, shownText, key, "%s %s", name, kind)
			require.Equal(t, agentout.Canonical(shownText), shownText, "%s %s: nothing is left for the quote to clean", name, kind)
		}
		require.False(t, offerable(spelling), name)
	}
}

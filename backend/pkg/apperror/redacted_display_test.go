package apperror

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestARedactedDisplayTextFindsWhatCleaningWouldJoin(t *testing.T) {
	const token = "s3cr3tvalue0123"
	for name, text := range map[string]string{
		"a value on the next line":      "password:\n" + token,
		"a control with its parameters": "Bea\u009b31mrer " + token,
		"a character of private use":    "Bea\ue000rer " + token,
		"a control for the space":       "Bearer\x01" + token,
		"a colour of a terminal in it":  "Bea\x1b[31mrer " + token,
		"a line break after the word":   "Bearer\r\n" + token,
	} {
		out := RedactedDisplayText(text)
		require.NotContains(t, out, token, "%s: %q", name, out)
		require.NotContains(t, out, "\n", "%s: %q", name, out)
	}
	require.Equal(t, "two lines", RedactedDisplayText("two\nlines"))
}

package agentout_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/devdiag"
)

// The token of every spelling is made of two halves, so that what is left of it is told whatever stands between them.
const head, tail = "s3cr3tHEAD", "valueTAIL"

// A credential that is spelled so that a person reads it and the patterns do not is found by every redaction of the host, and by
// the gate of what a person is shown.
func TestAHostileSpellingOfABearerTokenIsRedacted(t *testing.T) {
	const token = head + tail
	for name, text := range map[string]string{
		"as it is written":                 "Bearer " + token,
		"mixed case":                       "bEaReR " + token,
		"a null in the word":               "Bea\x00rer " + token,
		"a bell in the word":               "B\x07earer " + token,
		"a delete in the word":             "Beare\x7fr " + token,
		"a C1 control in the word":         "Bea\u0090rer " + token,
		"a zero-width space in the word":   "Bea\u200brer " + token,
		"a zero-width joiner in the word":  "Bea\u200drer " + token,
		"a byte order mark in the word":    "Be\ufeffarer " + token,
		"a soft hyphen in the word":        "Bea\u00adrer " + token,
		"a right-to-left mark in the word": "Bea\u200frer " + token,
		"a variation selector in the word": "Bea\ufe0frer " + token,
		"a grapheme joiner in the word":    "Bea\u034frer " + token,
		"a tag character in the word":      "Bea\U000E0041rer " + token,
		"a colour of a terminal in it":     "Bea\x1b[31mrer " + token,
		"a control for the space":          "Bearer\x01" + token,
		"a zero-width space for the space": "Bearer\u200b" + token,
		"a control before the word":        "x\x01Bearer " + token,
		"a control for both":               "Bea\x00rer\x01" + token,
		"an invisible word of its own":     "Bearer \u200b " + token,
		"a no-break space":                 "Bearer\u00a0" + token,
		"an ideographic space":             "Bearer\u3000" + token,
		"a vertical tab":                   "Bearer\v" + token,
		"a control in the token":           "Bearer " + head + "\x00" + tail,
		"a zero-width space in the token":  "Bearer " + head + "\u200b" + tail,
		"a no-break space in the token":    "Bearer " + head + "\u00ad" + tail,
		"an override in the token":         "Bearer " + head + "\u202e" + tail,
		"a colour before the token":        "Bearer \x1b[0m" + token,
		"a line break":                     "Bearer\n" + token,
		"a line break of Windows":          "Bearer\r\n" + token,
		"a line separator":                 "Bearer\u2028" + token,
		"a line that ends in the word":     "Authorization: Bearer\n  " + token,
		"a header over two lines":          "Authorization: Bea\u200brer\n\n" + token,
		"a key with a zero-width space":    "pass\u200bword=" + token,
		"a token shape parted":             "ghp_0123456789\u200babcdefghij",
	} {
		t.Run(name, func(t *testing.T) {
			secrets := []string{head, tail}
			if strings.HasPrefix(text, "ghp_") {
				secrets = []string{"0123456789", "abcdefghij"}
			}
			document, err := json.Marshal(map[string]string{"note": text})
			require.NoError(t, err)
			shown := map[string]string{
				"devdiag.Redact":      devdiag.Redact(text),
				"devdiag.RedactLines": devdiag.RedactLines(text),
				"Redact":              agentout.Redact(text),
				"RedactShown":         agentout.RedactShown(text),
				"RedactText":          agentout.RedactText(text),
				"RedactJSON":          string(agentout.RedactJSON(document)),
				"Clean":               agentout.Clean(text, agentout.TextBytes),
				"Inline":              agentout.Inline(text, agentout.TextBytes),
				"Label":               agentout.Label(text),
			}
			if public, ok := apperror.PublicText(text, 200); ok {
				shown["PublicText"] = public
			}
			for by, out := range shown {
				for _, secret := range secrets {
					require.NotContains(t, out, secret, "%s: %q", by, out)
				}
			}
		})
	}
}

// What holds no credential stays as it was written, whatever is in it that is not seen.
func TestATextWithoutACredentialKeepsWhatIsNotSeen(t *testing.T) {
	for _, text := range []string{
		"Prix\u00a0: 3\u202f000", "a \x1b[32mgreen\x1b[0m line", "warn \u26a0\ufe0f: disk", "a be\u00adginning", "\u05e9\u05dc\u05d5\u05dd\u200f.",
	} {
		require.Equal(t, text, devdiag.Redact(text))
		require.Equal(t, text, devdiag.RedactLines(text))
	}
}

// A name that is written with what is not seen still names a credential.
func TestAHiddenSpellingOfAKeyNamesACredential(t *testing.T) {
	for _, name := range []string{"pass\u200bword", "to\u00adken", "author\x00ization"} {
		require.True(t, agentout.SecretKey(name), "%q", name)
		require.True(t, devdiag.MayCarryCredential(name), "%q", name)
		out := string(agentout.RedactJSON([]byte(`{` + quoted(t, name) + `:"` + head + `"}`)))
		require.NotContains(t, out, head, "%q", name)
	}
}

func quoted(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	require.NoError(t, err)
	return string(b)
}

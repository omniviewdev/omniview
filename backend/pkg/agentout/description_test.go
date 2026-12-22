package agentout

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// An identifier is shown as it is unless normalising it would change it. What it reads like changes nothing: it is not a
// credential.
func TestShownAsIsRefusesOnlyWhatNormalisingWouldChange(t *testing.T) {
	for _, id := range []string{"secret:read", "token", "password", "token=a", "Bearer abc", "vault::secret::kv", "a b.c/d_é中", "https://u:p@host/x?q=1"} {
		require.True(t, ShownAsIs(id, IdentifierBytes), id)
	}
	for _, id := range []string{
		"a\u200bb", "a\u202eb", "a\nb", "a\tb", "a\rb", "a\x00b", "a\u2028b", "a\U000E0041b", "<omniview-data>", "a\xffb", strings.Repeat("a", IdentifierBytes+1),
	} {
		require.False(t, ShownAsIs(id, IdentifierBytes), "%q", id)
	}
}

// A character that hides in a key does not hide its value: the text is read as it will be shown, as a document when it is one.
func TestACredentialKeyThatAHiddenCharacterSplitsStillHidesItsValue(t *testing.T) {
	for name, text := range map[string]string{
		"zero width":          "{\"to\u200bken\":[\"opaque\"]}",
		"direction":           "{\"to\u202eken\":[\"opaque\"]}",
		"control":             "{\"to\x00ken\":[\"opaque\"]}",
		"escaped in the JSON": `{"to\u200bken":["opaque"]}`,
		"nested":              "{\"a\":{\"pass\u2060word\":{\"value\":\"opaque\"}}}",
		// A document that is longer than what is read of it cannot be judged by its keys, so none of it is shown.
		"a document too long to read whole": `{"token":["opaque"],"pad":"` + strings.Repeat("p", 4*DescriptionBytes) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			require.NotContains(t, Description(text), "opaque")
			require.NotContains(t, Clean(text, DescriptionBytes), "opaque")
		})
	}
}

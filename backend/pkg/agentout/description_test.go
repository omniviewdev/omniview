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

// The part of a long text that is read ends at a space, so that no credential in it is cut away from the part that names it:
// userinfo cut before its "@" looks like a host and a port.
func TestTheCutDoesNotSplitACredentialFromWhatNamesIt(t *testing.T) {
	const reach = 4 * DescriptionBytes
	for name, kept := range map[string]string{
		"userinfo": "https://user:hunter",
		// What is left out of what is shown ends no token, and neither does a space that no pattern takes for one.
		"userinfo that a control is in":         "https://user:hun\vter",
		"userinfo that a no-break space is in":  "https://user:hun\u00a0ter",
		"userinfo that a carriage return is in": "https://user:hun\rter",
	} {
		t.Run(name, func(t *testing.T) {
			// The control characters are read and not shown, so what stands at the cut would be shown right after "see".
			text := "see " + strings.Repeat("\x00", reach-len("see ")-1-len(kept)) + " " + kept + "2secret@example.test/path"
			require.Equal(t, kept, text[reach-len(kept):reach])
			require.Equal(t, "see", Description(text))
			require.Equal(t, "see ", Clean(text, DescriptionBytes))
			require.Equal(t, "see ", Inline(text, DescriptionBytes))
		})
	}
	require.Empty(t, Description(strings.Repeat("x", reach+1)), "one token that does not end in what is read")
}

// A key of a document is shown as its text is, so a credential in one is removed as in any text.
func TestACredentialInAKeyOfADocumentIsRemoved(t *testing.T) {
	for name, text := range map[string]string{
		"bearer":   `{"Bearer abcdef0123456789":"x"}`,
		"nested":   `{"a":[{"Bearer abcdef0123456789":1}]}`,
		"url":      `{"https://user:abcdef0123456789@example.test":true}`,
		"token":    `{"ghp_abcdef0123456789abcdef0123456789":null}`,
		"key=":     `{"password=abcdef0123456789":2}`,
		"indented": "{\n  \"Bearer abcdef0123456789\": \"x\"\n}",
		"split":    "{\"Bear\u200ber abcdef0123456789\":\"x\"}",
	} {
		t.Run(name, func(t *testing.T) {
			require.NotContains(t, Description(text), "abcdef0123456789")
			require.NotContains(t, Clean(text, DescriptionBytes), "abcdef0123456789")
			require.NotContains(t, Inline(text, DescriptionBytes), "abcdef0123456789")
		})
	}
}

// Words with no credential in them are unchanged byte for byte, a document among them, and a long text keeps the same
// start.
func TestANormalTextIsUnchanged(t *testing.T) {
	const paragraph = "Restart every widget.\n\tSee https://example.test/docs/page and the \"widgets\" list: é 中 ✓."
	const document = "{\n  \"kind\": \"Widget\",\n  \"replicas\": 3\n}"
	for _, text := range []string{paragraph, document} {
		require.Equal(t, text, Description(text))
		require.Equal(t, text, Clean(text, DescriptionBytes))
	}
	require.Equal(t, "Restart every widget.", Inline("Restart every widget.", LabelBytes))
	long := strings.Repeat("word ", 4*DescriptionBytes)
	require.Equal(t, long[:DescriptionBytes], Clean(long, DescriptionBytes))
	require.Equal(t, long[:LabelBytes], Inline(long, LabelBytes))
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

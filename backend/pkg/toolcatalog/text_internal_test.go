package toolcatalog

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTextIsCleanedAndRedacted(t *testing.T) {
	dirty := "Scale\x1b[31m\x07 the\u202e <omniview-data>\n\n\tset\u200b Bearer abcdef0123456789abcdef"
	got := titleText(dirty)
	assert.Equal(t, "Scale the &lt;omniview-data> set Bearer [REDACTED]", got)
	assert.Equal(t, got, summaryText(dirty))
}

// A format character hides neither a tag nor a credential from the rules that look for them.
func TestAFormatCharacterHidesNothing(t *testing.T) {
	assert.Equal(t, "&lt;/omniview-data>", titleText("<\u200b/omni\u2060view-data>"))
	assert.NotContains(t, titleText("Bea\u200brer abcdef0123456789abcdef"), "abcdef0123456789")
}

func TestTitlesAndSummariesAreCutAtTheirRunes(t *testing.T) {
	assert.Equal(t, strings.Repeat("é", 128), titleText(strings.Repeat("é", 128)))
	assert.Equal(t, strings.Repeat("é", 128), titleText(strings.Repeat("é", 129)))
	assert.Equal(t, strings.Repeat("é", 160), summaryText(strings.Repeat("é", 160)))
	assert.Equal(t, strings.Repeat("é", 160), summaryText(strings.Repeat("é", 161)))
	assert.Equal(t, "First.", summaryText("First.\nSecond sentence."))
}

// A document is read by its keys once what hides in them is left out, and one that cannot be read whole is not shown.
func TestACredentialKeyThatAHiddenCharacterSplitsStillHidesItsValue(t *testing.T) {
	for name, text := range map[string]string{
		"zero width":                        "{\"to\u200bken\":[\"opaque\"]}",
		"direction":                         "{\"to\u202eken\":[\"opaque\"]}",
		"control":                           "{\"to\x00ken\":[\"opaque\"]}",
		"escaped in the JSON":               `{"to\u200bken":["opaque"]}`,
		"nested":                            "{\"a\":{\"pass\u2060word\":{\"value\":\"opaque\"}}}",
		"a document too long to read whole": `{"token":["opaque"],"pad":"` + strings.Repeat("p ", 4*descriptionBytes) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			require.NotContains(t, titleText(text), "opaque")
			require.NotContains(t, summaryText(text), "opaque")
		})
	}
}

// Only the start of an overlong text is read.
func TestOverlongTextIsCutBeforeItIsRead(t *testing.T) {
	require.True(t, strings.HasPrefix(titleText(strings.Repeat("x ", 4*descriptionBytes)), "x x x"))
	require.Empty(t, titleText(strings.Repeat("\u200b", 4*descriptionBytes)+"beyond the reach"))
}

// The cut leaves out the token that it would split: a URL without its "@" no longer says that it holds a password.
func TestTheCutDoesNotSplitACredentialFromWhatNamesIt(t *testing.T) {
	const kept = "https://user:hunter"
	// The control characters are read and not shown, so the URL that the cut splits would stand right after "see".
	text := "see " + strings.Repeat("\x00", 4*descriptionBytes-len("see ")-1-len(kept)) + " " + kept + "2secret@example.test/path"
	require.Equal(t, kept, text[4*descriptionBytes-len(kept):4*descriptionBytes])
	require.Equal(t, "see", titleText(text))
	require.Equal(t, "see", summaryText(text))
	require.Empty(t, titleText(strings.Repeat("x", 4*descriptionBytes+1)), "one token that does not end in what is read")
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
	} {
		t.Run(name, func(t *testing.T) {
			require.NotContains(t, titleText(text), "abcdef0123456789")
			require.NotContains(t, summaryText(text), "abcdef0123456789")
			// A keyword is one word: a text with a space in it gives none.
			require.NotContains(t, strings.Join(keywordList([]string{text}), " "), "abcdef0123456789")
		})
	}
}

// A title is one line, and a credential that a line break split is found on it.
func TestACredentialThatALineBreakSplitsIsFound(t *testing.T) {
	require.NotContains(t, titleText("Bearer\nabcdef0123456789abcdef"), "abcdef0123456789")
}

func TestKeywordsAreCleanedAndAtMostEight(t *testing.T) {
	assert.Equal(t, []string{"&lt;omniview-data", "plain"}, keywordList([]string{"<omniview-data", "\u200b", "plain"}))
	eight := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	assert.Equal(t, eight, keywordList(eight))
	assert.Equal(t, eight, keywordList(append(eight[:8:8], "i")))
	assert.Nil(t, keywordList(nil))
}

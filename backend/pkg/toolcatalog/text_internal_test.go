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
	padded := strings.Repeat(" ", 4*descriptionBytes) + "https://user:hunter2secret@example.test/path"
	require.NotContains(t, titleText(padded), "hunter2")
	require.Equal(t, strings.Repeat("x", 128), titleText(strings.Repeat("x", 4*descriptionBytes+1)))
	require.Empty(t, titleText(strings.Repeat("\u200b", 4*descriptionBytes)+"beyond the reach"))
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

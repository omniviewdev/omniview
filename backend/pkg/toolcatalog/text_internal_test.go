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

// Text over the input bound is cut before it is read, and never inside a token, so that no credential loses the part that
// names it.
func TestOverlongTextIsNotCutInsideAToken(t *testing.T) {
	padded := strings.Repeat(" ", maxInputBytes-10) + "https://user:hunter2secret@example.test/path"
	require.NotContains(t, titleText(padded), "hunter2")
	require.Empty(t, titleText(strings.Repeat("x", maxInputBytes+1)))
	require.Equal(t, strings.Repeat("é", 128), titleText(strings.Repeat("é", maxInputBytes)))
}

func TestKeywordsAreCleanedAndAtMostEight(t *testing.T) {
	assert.Equal(t, []string{"&lt;omniview-data", "plain"}, keywordList([]string{"<omniview-data", "\u200b", "plain"}))
	eight := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	assert.Equal(t, eight, keywordList(eight))
	assert.Equal(t, eight, keywordList(append(eight[:8:8], "i")))
	assert.Nil(t, keywordList(nil))
}

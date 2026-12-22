package toolcatalog

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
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

// An overlong text is read whole and cut last: what hides the start of a text does not hide what follows it.
func TestOverlongTextIsCutAfterItIsRead(t *testing.T) {
	long := strings.Repeat("x", 100*descriptionBytes)
	require.Equal(t, long[:128], titleText(long))
	require.Equal(t, "beyond the padding", titleText(strings.Repeat("\u200b", 4*descriptionBytes)+"beyond the padding"))
}

// Nothing is cut before the whole text is redacted, so no cut parts a credential from what names it, whatever stands
// between them: what cleaning leaves out, what it rewrites and what it keeps.
func TestNoCutPartsACredentialFromWhatNamesIt(t *testing.T) {
	for name, separator := range map[string]string{
		"vertical tab":         "\v",
		"form feed":            "\f",
		"next line":            "\u0085",
		"line separator":       "\u2028",
		"no-break space":       "\u00a0",
		"ideographic space":    "\u3000",
		"a space in an escape": "\x1b[1 q",
		"a space in a title":   "\x1b]0; t\x07",
	} {
		t.Run(name, func(t *testing.T) {
			// The URL stands at the start of a text that is far longer than what is shown, with no space after it.
			text := "see https://user:hunter2secret" + separator + "@example.test/" + strings.Repeat("p", 8*descriptionBytes)
			require.NotContains(t, titleText(text), "hunter2")
			require.NotContains(t, summaryText(text), "hunter2")
			// And where a cut at a fixed length would fall right after the separator.
			padded := "see " + strings.Repeat("\x00", 4*descriptionBytes-64) + " https://user:hunter2secret" + separator +
				"@example.test/" + strings.Repeat("p", descriptionBytes)
			require.NotContains(t, titleText(padded), "hunter2")
		})
	}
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

// A document with no credential in a key is shown as agentout.Clean wrote it: the flat read of a line would take a number
// under a key such as max_token for a secret, and break the document.
func TestADocumentIsNotMangled(t *testing.T) {
	for text, want := range map[string]string{
		`{"max_token": 4096}`:                    `{"max_token": 4096}`,
		`{"limits":{"max_token":4096,"a":null}}`: `{"limits":{"max_token":4096,"a":null}}`,
		`{"token":["a"]}`:                        `{"token":["[REDACTED]"]}`,
		"{\n  \"max_token\": 4096\n}":            `{ "max_token": 4096 }`,
		`{"example":"{\"max_token\": 4096}"}`:    `{"example":"{\"max_token\": 4096}"}`,
	} {
		assert.Equal(t, want, titleText(text), text)
		assert.Equal(t, want, summaryText(text), text)
	}
	assert.NotContains(t, titleText(`{"a":"{\"Bearer abcdef0123456789\":1}"}`), "abcdef0123456789", "a key of a nested document")
	assert.NotContains(t, titleText("{\"a\":\"Bearer\nabcdef0123456789\"}"), "abcdef0123456789",
		"what is a document only once its lines are joined is read as the flat text it was")
}

// A title that is too long to be read is no title, so that the name stands for it; a summary says so.
func TestATitleTooLongToReadIsNone(t *testing.T) {
	long := strings.Repeat("a", agentout.TextBytes+1)
	assert.Empty(t, titleText(long))
	assert.Equal(t, agentout.TooLong, summaryText(long))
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

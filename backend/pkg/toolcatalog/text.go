package toolcatalog

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The words of an entry come from a plugin or a cluster, and are cleaned, redacted and cut before they are kept.
const (
	// descriptionBytes is the most of a text that is kept before an entry's own cut, and descriptionReach how much of it is
	// read at all, to find the credentials in the part that is kept.
	descriptionBytes = agentout.DescriptionBytes
	descriptionReach = 4 * descriptionBytes
	maxTitleRunes    = 128
	maxKeywords      = 8
	maxKeywordRunes  = 64
)

func titleText(s string) string { return cutRunes(cleanText(s), maxTitleRunes) }

func summaryText(s string) string {
	return cutRunes(sdkaction.FirstSentence(cleanText(s)), sdkaction.MaxFirstSentenceRunes)
}

func keywordList(words []string) []string {
	if len(words) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(words), maxKeywords))
	for _, word := range words {
		if len(out) == maxKeywords {
			break
		}
		word = cutRunes(cleanText(word), maxKeywordRunes)
		if word != "" && !strings.ContainsFunc(word, unicode.IsSpace) {
			out = append(out, word)
		}
	}
	return out
}

// cleanText is s as one line that hides nothing and holds no credential that the host can find. The line is read once more
// as flat text, for a credential that a line break split.
func cleanText(s string) string {
	return agentout.Redact(strings.Join(strings.Fields(describe(s)), " "))
}

// describe is agentout.Clean, the cleaning of a plugin's description, with two stricter rules for the index: an overlong
// text is read up to a space, so that no credential loses the part that names it, and what is kept is read once more as
// flat text, before it is cut, so that a credential in a key of a document goes too.
func describe(text string) string {
	text = strings.TrimSpace(text)
	if len(text) > descriptionReach {
		// A document that is cut could not hide its values by its keys: none of it is shown.
		if opensDocument(text) {
			return ""
		}
		text = wholeTokens(text, descriptionReach)
	}
	shown := agentout.Redact(agentout.Clean(text, descriptionReach))
	return strings.TrimSpace(cutBytes(shown, descriptionBytes))
}

// wholeTokens is the start of text within n bytes up to its last space: the token that the cut would split is left out, so
// that no credential loses the part that names it.
func wholeTokens(text string, n int) string {
	head := cutBytes(text, n)
	return head[:max(strings.LastIndexFunc(head, unicode.IsSpace), 0)]
}

// opensDocument says whether text begins as a JSON object or array does.
func opensDocument(text string) bool {
	text = strings.TrimLeftFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
	return text != "" && (text[0] == '{' || text[0] == '[')
}

// cutBytes is the first n bytes of text, fewer when n is inside a character.
func cutBytes(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}

// cutRunes is s cut to at most n runes.
func cutRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return strings.TrimRight(s[:i], " ")
		}
		n--
	}
	return s
}

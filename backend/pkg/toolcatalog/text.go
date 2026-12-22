package toolcatalog

import (
	"encoding/json"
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
	descriptionBytes = 2 << 10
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

// describe is agentout.Description of TC2 PR 6 (#1576), with its order, until that is on main: what hides or moves text is
// left out before the text is read for credentials, as the document that it then is, and only the start of an overlong text
// is read. A document that cannot be read whole is not shown. Two rules are stricter than there: the start that is read ends
// at a space, and the text of a document is read as flat text too, so that a credential in one of its keys goes.
func describe(text string) string {
	text = strings.TrimSpace(text)
	if len(text) > descriptionReach {
		if opensDocument(text) {
			return ""
		}
		text = wholeTokens(text, descriptionReach)
	}
	normal := normalise(text)
	// The text is redacted as it was given too, which finds a credential that a control character delimits. Not when it would
	// be read as flat text and is a document once normalised: a flat pattern can break the document, and its keys.
	if isDocument(text) || !isDocument(normal) {
		normal = normalise(agentout.RedactText(text))
	}
	// agentout on main reads a key with a format character in it as another word when the character is written as an escape.
	if isDocument(normal) && strings.Contains(normal, `\u`) {
		return ""
	}
	shown := agentout.Redact(agentout.RedactText(normal))
	return strings.TrimSpace(cutBytes(agentout.Plain(shown), descriptionBytes))
}

// wholeTokens is the start of text within n bytes up to its last space: the token that the cut would split is left out, so
// that no credential loses the part that names it.
func wholeTokens(text string, n int) string {
	head := cutBytes(text, n)
	return head[:max(strings.LastIndexFunc(head, unicode.IsSpace), 0)]
}

// normalise is text without its control and format characters.
func normalise(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, agentout.Canonical(text))
}

// opensDocument says whether text begins as a JSON object or array does.
func opensDocument(text string) bool {
	text = strings.TrimLeftFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
	return text != "" && (text[0] == '{' || text[0] == '[')
}

// isDocument says whether text is a JSON object or array.
func isDocument(text string) bool {
	trimmed := strings.TrimSpace(text)
	return trimmed != "" && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid([]byte(trimmed))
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

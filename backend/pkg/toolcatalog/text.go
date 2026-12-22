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
	// maxInputBytes is how much of a text is read at all.
	maxInputBytes   = 8 << 10
	maxTitleRunes   = 128
	maxKeywords     = 8
	maxKeywordRunes = 64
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

// cleanText is s as one line that hides nothing and holds no credential that the host can find. Characters that hide or move
// text go before redaction and the defusing of tags, so that none of them splits a credential or a tag from the rule that
// looks for it. The first redaction reads the text as given, which finds what a control delimits, and the second reads it as
// it is kept.
func cleanText(s string) string {
	s = agentout.Canonical(agentout.RedactText(bounded(s)))
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	return agentout.Plain(agentout.RedactText(strings.Join(strings.Fields(s), " ")))
}

// bounded is the start of s within maxInputBytes. It is cut after white space or a letter that is not ASCII, never inside an
// ASCII token, so that no credential loses the part that names it.
func bounded(s string) string {
	if len(s) <= maxInputBytes {
		return s
	}
	for end := maxInputBytes; end > 0; end-- {
		if !utf8.RuneStart(s[end]) {
			continue
		}
		r, _ := utf8.DecodeLastRuneInString(s[:end])
		if unicode.IsSpace(r) || (r >= utf8.RuneSelf && unicode.IsLetter(r)) {
			return s[:end]
		}
	}
	return ""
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

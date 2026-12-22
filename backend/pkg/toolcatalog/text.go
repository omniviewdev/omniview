package toolcatalog

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The words of an entry come from a plugin or a cluster, and are cleaned, redacted and then cut before they are kept:
// agentout reads the whole of a text before anything is cut, so no cut parts a credential from what names it.
const (
	// descriptionBytes is the most of a text that is kept before an entry's own cut.
	descriptionBytes = agentout.DescriptionBytes
	maxTitleRunes    = 128
	maxKeywords      = 8
	maxKeywordRunes  = 64
)

// titleText is s as a title, or nothing when it is too long to be read, so that what stands for a missing title stands
// for it.
func titleText(s string) string {
	return cutRunes(oneLine(agentout.Inline(s, agentout.TextBytes)), maxTitleRunes)
}

// summaryText is the first sentence of a description, which says so when it is too long to be read.
func summaryText(s string) string {
	line := oneLine(agentout.Clean(s, agentout.TextBytes))
	return cutRunes(sdkaction.FirstSentence(line), sdkaction.MaxFirstSentenceRunes)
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
		word = cutRunes(titleText(word), maxKeywordRunes)
		if word != "" && !strings.ContainsFunc(word, unicode.IsSpace) {
			out = append(out, word)
		}
	}
	return out
}

// oneLine is cleaned text as one line with one space between each two words, at most [descriptionBytes] of it.
func oneLine(cleaned string) string {
	return strings.TrimSpace(cutBytes(strings.Join(strings.Fields(cleaned), " "), descriptionBytes))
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

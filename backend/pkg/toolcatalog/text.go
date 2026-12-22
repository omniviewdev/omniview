package toolcatalog

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The words of an entry come from a plugin or a cluster, and are cleaned, redacted and then cut before they are kept. What
// is read is bounded by the caps on a descriptor's document, which [Admit] holds every one to.
const (
	// descriptionBytes is the most of a text that is kept before an entry's own cut.
	descriptionBytes = agentout.DescriptionBytes
	maxTitleRunes    = 128
	maxKeywords      = 8
	maxKeywordRunes  = 64
	// readWhole is a limit of [agentout.Clean] that no text reaches, so that it cuts nothing before it redacts.
	readWhole = math.MaxInt / 16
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

// cleanText is s as one line that hides nothing and holds no credential that the host can find. It is cleaned as
// agentout.Clean cleans a plugin's description, then read once more as the flat line it is kept as, so that a credential in
// a key of a document, or one that a line break split, goes too. The cut is last: no cut parts a credential from what names
// it, whatever stands between them.
func cleanText(s string) string {
	line := strings.Join(strings.Fields(agentout.Clean(s, readWhole)), " ")
	return strings.TrimSpace(cutBytes(agentout.Redact(line), descriptionBytes))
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

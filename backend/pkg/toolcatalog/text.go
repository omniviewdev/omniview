package toolcatalog

import (
	"encoding/json"
	"math"
	"slices"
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
// agentout.Clean cleans a plugin's description, then read once more for what that leaves: a credential that a line break
// split, in a text that is read as flat text, and one in a key of a document, which is then not shown. The cut is last: no
// cut parts a credential from what names it, whatever stands between them.
//
// Both second reads go when agentout.Clean reads keys and split lines itself (#1599).
func cleanText(s string) string {
	cleaned := agentout.Clean(s, readWhole)
	line := strings.Join(strings.Fields(cleaned), " ")
	// A flat read would take a number under a key such as max_token for a secret, and break the document.
	if document, ok := decodeDocument(cleaned); !ok {
		line = agentout.Redact(line)
	} else if credentialInKey(document) {
		return ""
	}
	return strings.TrimSpace(cutBytes(line, descriptionBytes))
}

// decodeDocument is the value of text that is a JSON object or array, as agentout.RedactText takes one.
func decodeDocument(text string) (any, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') || !json.Valid([]byte(trimmed)) {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.UseNumber()
	var value any
	return value, decoder.Decode(&value) == nil
}

// credentialInKey says whether a key in value, or in a document that one of its strings holds, has a credential in it.
func credentialInKey(value any) bool {
	switch value := value.(type) {
	case map[string]any:
		for key, child := range value {
			if agentout.Redact(key) != key || credentialInKey(child) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(value, credentialInKey)
	case string:
		document, ok := decodeDocument(value)
		return ok && credentialInKey(document)
	}
	return false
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

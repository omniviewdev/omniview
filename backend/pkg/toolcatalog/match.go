package toolcatalog

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

// The scores of a match: the level of a field times its weight, as the palette of the window has them.
const (
	titleWeight   = 6
	keywordWeight = 3
	wholeAlias    = levelExact * titleWeight
	aliasPrefix   = levelPrefix * titleWeight
	typoScore     = 40 * keywordWeight
	phraseBonus   = 120
	// A word shorter than this has no typo: one edit of it names too much.
	minTypoRunes = 5
)

// isKind says that word names a resource of the folded kind: the kind itself or a plural of it. It is the one rule of
// plural forms.
func isKind(word, kind string) bool {
	if kind == "" {
		return false
	}
	if rest, found := strings.CutPrefix(word, kind); found && (rest == "" || rest == "s" || rest == "es") {
		return true
	}
	stem, found := strings.CutSuffix(kind, "y")
	rest, stemmed := strings.CutPrefix(word, stem)
	return found && stemmed && rest == "ies"
}

// aliasScoreOf is what word is to the other names of a type, and whether it is the whole of one.
func aliasScoreOf(word string, w *entryWords) (int, bool) {
	if w.aliases.text == "" {
		return 0, false
	}
	if isKind(word, w.kind) {
		return wholeAlias, true
	}
	prefix := false
	for alias := range strings.FieldsSeq(w.aliases.text) {
		switch {
		case alias == word:
			return wholeAlias, true
		case strings.HasPrefix(alias, word):
			prefix = true
		}
	}
	if prefix {
		return aliasPrefix, false
	}
	return w.aliases.level(word) * keywordWeight, false
}

// wordScore is the best a word is to any field of an entry; 0 is no match.
func wordScore(word string, w *entryWords) (int, bool) {
	best, named := aliasScoreOf(word, w)
	best = max(best, w.title.level(word)*titleWeight, w.name.level(word)*titleWeight,
		w.keywords.level(word)*keywordWeight, w.context.level(word))
	if best > 0 || utf8.RuneCountInString(word) < minTypoRunes || !strings.ContainsFunc(word, unicode.IsLetter) {
		return best, named
	}
	for _, term := range w.terms {
		// One edit changes the length by one rune at most.
		if d := len(term) - len(word); d <= utf8.UTFMax && d >= -utf8.UTFMax && textfold.OneEdit(term, word) {
			return typoScore, false
		}
	}
	return 0, false
}

// scoreWords is the score of an entry for the words of a query, how many of them match, and whether one of them is a whole
// kind, plural or short name. phrase is the words joined by spaces.
func scoreWords(words []string, phrase string, w *entryWords) (int, int, bool) {
	var score, matched int
	var named bool
	for _, word := range words {
		best, whole := wordScore(word, w)
		if best > 0 {
			score, matched, named = score+best, matched+1, named || whole
		}
	}
	if len(words) > 1 {
		switch {
		case w.title.text == phrase:
			return wholeAlias*len(words) + phraseBonus, len(words), named
		case strings.Contains(w.title.text, phrase):
			score += phraseBonus
		}
	}
	return score, matched, named
}

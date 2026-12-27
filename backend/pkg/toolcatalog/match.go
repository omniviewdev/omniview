package toolcatalog

import (
	"math/bits"
	"slices"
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
	samePercent   = 75
	// A word shorter than this has no typo: one edit of it names too much.
	minTypoRunes = 5
	// A shorter word than this matches only where it stands whole, or as the start of a name of the type.
	minPartRunes = 3
	// A shorter word than this is not matched inside a part.
	minInsideRunes = 4
	// The most one-edit comparisons the typos of one query make, over all of its words and entries.
	maxTypoComparisons = 1 << 16
)

// pluralsOf are the plurals of a folded kind, those it has none of empty. With isKind it is the one rule of plural forms.
func pluralsOf(kind string) [3]string {
	out := [3]string{kind + "s", kind + "es", ""}
	if stem, found := strings.CutSuffix(kind, "y"); found {
		out[2] = stem + "ies"
	}
	return out
}

// isKind says that word names a resource of the folded kind: the kind itself or a plural of it.
func isKind(word, kind string) bool {
	if kind == "" || word == "" {
		return false
	}
	plurals := pluralsOf(kind)
	return word == kind || slices.Contains(plurals[:], word)
}

// aliasScoreOf is what word is to the names of a type, and whether it is the whole of one: its kind, a plural or a short
// name.
func aliasScoreOf(word string, w *entryWords) (int, bool) {
	prefix, level := false, 0
	for i := range w.aliases {
		alias := &w.aliases[i]
		switch {
		case alias.text == word:
			return wholeAlias, true
		case strings.HasPrefix(alias.text, word):
			prefix = true
		default:
			level = max(level, alias.level(word))
		}
	}
	if prefix {
		return aliasPrefix, false
	}
	return level * keywordWeight, false
}

// nameScore is what word is to the name: a part or an inside of it weighs as a keyword, so that a long id does not outrank
// the action that the word names.
func nameScore(word string, name field) int {
	level := name.level(word)
	if level >= levelPrefix {
		return level * titleWeight
	}
	return level * keywordWeight
}

// literalScore is the best a word is to any field of an entry as it is written; 0 is no match.
func literalScore(word string, w *entryWords) (int, bool) {
	if !strings.Contains(w.all, word) {
		return 0, false
	}
	alias, named := aliasScoreOf(word, w)
	// A short word is one of the entry's own terms, or starts a name of its type: a summary alone holds it by chance.
	if utf8.RuneCountInString(word) < minPartRunes && alias < aliasPrefix {
		if _, whole := slices.BinarySearch(w.terms, word); !whole {
			return 0, false
		}
	}
	return max(alias, w.title.level(word)*titleWeight, nameScore(word, w.name),
		w.keywords.level(word)*keywordWeight, w.context.level(word)), named
}

// queryWord is one word of a query with what a typo of it is looked for by: its runes, or nothing where it has none.
type queryWord struct {
	text    string
	letters uint64
	// also are the words that say the same ([sameAs]).
	also []string
}

func newQueryWord(text string) queryWord {
	if utf8.RuneCountInString(text) < minTypoRunes || !strings.ContainsFunc(text, unicode.IsLetter) {
		return queryWord{text: text, letters: 0, also: sameAs(text)}
	}
	return queryWord{text: text, letters: letters(text), also: sameAs(text)}
}

// near says that the runes of two words leave one edit between them possible: one edit brings at most one rune that the
// other has not.
func near(a, b uint64) bool {
	return bits.OnesCount64(a&^b) <= 1 && bits.OnesCount64(b&^a) <= 1
}

// typo says that word is one edit from a term of the entry. left is how many comparisons the query may still make; it is
// negative once the query needs more than that, and nothing further is compared.
func typo(word queryWord, w *entryWords, left *int) bool {
	// A word with two runes that no term has is near none of them.
	if *left < 0 || word.letters == 0 || bits.OnesCount64(word.letters&^w.letters) > 1 {
		return false
	}
	for i, term := range w.terms {
		// One edit changes the length by one rune at most.
		d := len(term) - len(word.text)
		if d > utf8.UTFMax || d < -utf8.UTFMax || !near(word.letters, w.each[i]) {
			continue
		}
		*left--
		if *left < 0 {
			return false
		}
		if textfold.OneEdit(term, word.text) {
			return true
		}
	}
	return false
}

// matches is what the words of a query are to one entry.
type matches struct {
	score int
	// words has a bit for each word that matches.
	words uint16
	// named says that one of them is a whole kind, plural or short name.
	named bool
	// borrowed says that an entry that destroys something matches a word only by one that says the same.
	borrowed bool
}

func (m *matches) add(at, score int, named bool) {
	if score > 0 {
		m.score, m.words, m.named = m.score+score, m.words|1<<at, m.named || named
	}
}

// inPhrase adds what a title that holds the words in their order is worth.
func (m *matches) inPhrase(words int, phrase string, w *entryWords) {
	// One word is no phrase.
	if words <= 1 {
		return
	}
	switch {
	case w.title.text == phrase:
		m.score, m.words = wholeAlias*words+phraseBonus, 1<<words-1
	case strings.Contains(w.title.text, phrase):
		m.score += phraseBonus
	}
}

// scoreWords is what an entry is to the words of a query, with its typos and without them. phrase is the words joined by
// spaces.
//
// A word that says the same as another ([sameAs]) counts for an entry that destroys something only where the entry matches
// every word of the query, by itself or by such a word, and its hit is behind those that match as many words by their own:
// "remove a label from a deployment" and "kill the process in a pod" ask for no deletion.
func scoreWords(words []queryWord, phrase string, w *entryWords, left *int) (matches, matches) {
	var loose, strict matches
	var own, same [maxQueryWords]int
	var named [maxQueryWords]bool
	lends := true
	for i, word := range words {
		own[i], named[i] = literalScore(word.text, w)
		// A word that says the same counts for less than the word itself, and names no kind.
		for _, other := range word.also {
			score, _ := literalScore(other, w)
			same[i] = max(same[i], score*samePercent/percent)
		}
		lends = lends && (!w.destructive || own[i] > 0 || same[i] > 0)
	}
	for i, word := range words {
		best := own[i]
		borrows := false
		switch {
		case !w.destructive:
			best = max(best, same[i])
		case lends && best == 0 && same[i] > 0:
			best, borrows = same[i], true
		}
		strict.add(i, best, named[i])
		if best == 0 && typo(word, w, left) {
			best = typoScore
		}
		loose.add(i, best, named[i])
		loose.borrowed, strict.borrowed = loose.borrowed || borrows, strict.borrowed || borrows
	}
	loose.inPhrase(len(words), phrase, w)
	strict.inPhrase(len(words), phrase, w)
	return loose, strict
}

package toolcatalog

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

// The bounds of the words of a query.
const (
	maxQueryWords     = 8
	maxQueryWordRunes = 64
)

// The levels of a match of a word in a text, as the palette of the window has them.
const (
	levelExact  = 100
	levelPrefix = 88
	levelPart   = 76
	levelInside = 58
	// Most texts have no more parts than this.
	partsHint = 8
)

// entryWords are the words of an entry as a search matches them, made when the entry object is made.
type entryWords struct {
	title, name field
	// kind is the folded kind of the resource type, and aliases the kind and the short names apart by spaces.
	kind    string
	aliases field
	// keywords is one text of all of them, and context the summary, the categories and the plugin id: its name changes with
	// no new entry.
	keywords, context field
	// terms are the words of the title, the name, the kind, the short names and the keywords, which a typo is told against.
	terms []string
}

// field is a folded text and where its parts start: the first byte, one after a separator, or a capital after a small
// letter.
type field struct {
	text   string
	starts []int32
}

func separator(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("-_./:\u00b7\u203a()[]", r)
}

// newField folds s part by part, so that the start of each is known in the folded text.
func newField(s string) field {
	if s == "" {
		return field{text: "", starts: nil}
	}
	var text strings.Builder
	text.Grow(len(s))
	starts := make([]int32, 0, partsHint)
	from := -1
	var previous rune
	flush := func(to int) {
		if from >= 0 {
			starts = append(starts, int32(text.Len())) //nolint:gosec // the texts of an entry are bounded far below it
			text.WriteString(textfold.Fold(s[from:to]))
			from = -1
		}
	}
	for at, r := range s {
		switch {
		case separator(r):
			flush(at)
			text.WriteString(s[at : at+utf8.RuneLen(r)])
		case from < 0:
			from = at
		case unicode.IsUpper(r) && unicode.IsLower(previous):
			flush(at)
			from = at
		}
		previous = r
	}
	flush(len(s))
	return field{text: text.String(), starts: starts}
}

// level is what word is to the text: the whole of it, a prefix, the start of a part or inside it, else 0.
func (f field) level(word string) int {
	at := strings.Index(f.text, word)
	switch {
	case at < 0:
		return 0
	case len(word) == len(f.text):
		return levelExact
	case at == 0:
		return levelPrefix
	}
	for at >= 0 {
		if _, starts := slices.BinarySearch(f.starts, int32(at)); starts { //nolint:gosec // bounded as the starts are
			return levelPart
		}
		next := strings.Index(f.text[at+1:], word)
		if next < 0 {
			break
		}
		at += 1 + next
	}
	return levelInside
}

func wordsOfEntry(e *Entry) entryWords {
	var kind string
	var short, categories []string
	if r := e.Resource; r != nil {
		kind, short, categories = r.Kind, r.ShortNames, r.Categories
	}
	keywords := strings.Join(e.Keywords, " ")
	aliases := strings.TrimSpace(kind + " " + strings.Join(short, " "))
	context := e.Summary
	if len(categories) > 0 {
		context += " " + strings.Join(categories, " ")
	}
	context += " " + e.Plugin
	var terms []string
	for _, text := range [...]string{e.Title, e.Name, aliases, keywords} {
		textfold.VisitTerms(text, func(term string) { terms = append(terms, term) })
	}
	slices.Sort(terms)
	return entryWords{
		title: newField(e.Title), name: newField(e.Name), kind: textfold.Fold(kind), aliases: newField(aliases),
		keywords: newField(keywords), context: newField(context), terms: slices.Clip(slices.Compact(terms)),
	}
}

// stopWords are the words of a sentence that name nothing.
func stopWord(word string) bool {
	switch word {
	case "the", "a", "an", "to", "of", "in", "on", "for", "my", "all", "and", "with", "from", "this", "that":
		return true
	}
	return false
}

// addWords adds the words of one free atom of a query: folded, split at white space unless it was quoted, without the
// stop words, each cut to its bound, until there are as many as a query may have.
func addWords(words []string, value string, quoted bool) []string {
	add := func(word string) {
		word = textfold.Fold(word)
		if quoted {
			word = strings.Join(strings.Fields(word), " ")
		}
		if word == "" || !quoted && stopWord(word) || len(words) == maxQueryWords {
			return
		}
		runes := 0
		for at := range word {
			if runes == maxQueryWordRunes {
				word = word[:at]
				break
			}
			runes++
		}
		words = append(words, word)
	}
	if quoted {
		add(value)
		return words
	}
	for word := range strings.FieldsSeq(value) {
		if len(words) == maxQueryWords {
			break
		}
		add(word)
	}
	return words
}

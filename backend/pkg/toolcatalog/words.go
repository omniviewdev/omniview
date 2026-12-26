package toolcatalog

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The bounds of the words of a query.
const (
	maxQueryWords     = 8
	maxQueryWordRunes = 64
	maxQueryRunes     = 256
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
	// plugin, kindType and categories are the plugin id, the type id and the categories folded, as a filter is.
	plugin, kindType string
	categories       []string
	// unlistable says that the ids of the entry alone are past the budget of a row.
	unlistable bool
	// destructive says that the entry destroys something, which a word that only says the same as another never finds alone
	// ([scoreWords]).
	destructive bool
	// aliases are the kind, each short name and each plural of the kind, one name each.
	aliases []field
	// keywords is one text of all of them, and context the summary, the categories, the plugin id and the type id: the
	// plugin's name changes with no new entry.
	keywords, context field
	// all is every text above, a line each: a word that it does not hold matches no field.
	all string
	// terms are the words of the title, the name, the kind, the short names, the keywords and the type id, which a short
	// word is the whole of and a typo is told against. letters is the runes of them all, and each the runes of one.
	terms   []string
	each    []uint64
	letters uint64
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

// fieldWriter writes the folded texts of one entry into one string, so that each field is a part of it.
type fieldWriter struct {
	text strings.Builder
	// spans are the fields written so far, each with the starts of its parts counted from its own first byte.
	spans []fieldSpan
}

type fieldSpan struct {
	from, to int
	starts   []int32
}

// add folds s part by part, so that the start of each is known in the folded text.
func (w *fieldWriter) add(s string) {
	// A letter and its mark are one before the case is looked at.
	s = textfold.Compose(s)
	if w.text.Len() > 0 {
		w.text.WriteByte('\n')
	}
	span := fieldSpan{from: w.text.Len(), to: 0, starts: nil}
	if s != "" {
		span.starts = make([]int32, 0, partsHint)
	}
	start := func() {
		span.starts = append(span.starts, int32(w.text.Len()-span.from)) //nolint:gosec // an entry's texts are bounded far below it
	}
	from := -1
	var previous rune
	flush := func(to int) {
		if from >= 0 {
			start()
			w.text.WriteString(textfold.Fold(s[from:to]))
			from = -1
		}
	}
	for at, r := range s {
		switch {
		case separator(r):
			flush(at)
			// A separator that follows another starts a part too.
			if at > 0 && separator(previous) {
				start()
			}
			w.text.WriteString(s[at : at+utf8.RuneLen(r)])
		case from < 0:
			from = at
		case unicode.IsUpper(r) && unicode.IsLower(previous):
			flush(at)
			from = at
		}
		previous = r
	}
	flush(len(s))
	span.to = w.text.Len()
	w.spans = append(w.spans, span)
}

// fields are the texts that were added, in their order, and the whole of them.
func (w *fieldWriter) fields() ([]field, string) {
	all := strings.Clone(w.text.String())
	out := make([]field, len(w.spans))
	for i, span := range w.spans {
		out[i] = field{text: all[span.from:span.to], starts: span.starts}
	}
	return out, all
}

// newField is the one field of s.
func newField(s string) field {
	var w fieldWriter
	w.add(s)
	fields, _ := w.fields()
	return fields[0]
}

// level is what word is to the text: the whole of it, a prefix, the start of a part or inside it, else 0. A short word
// counts only where it stands whole, and a word under four runes not inside a part: so little spells another word by
// chance.
func (f field) level(word string) int {
	runes := utf8.RuneCountInString(word)
	for from := 0; ; {
		at := strings.Index(f.text[from:], word)
		if at < 0 {
			break
		}
		at += from
		from = at + 1
		if runes < minPartRunes && !f.ends(at+len(word)) {
			continue
		}
		switch {
		case at == 0 && len(word) == len(f.text):
			return levelExact
		case at == 0:
			return levelPrefix
		case f.startsAt(at):
			return levelPart
		}
	}
	if runes >= minInsideRunes && strings.Contains(f.text, word) {
		return levelInside
	}
	return 0
}

func (f field) startsAt(at int) bool {
	_, found := slices.BinarySearch(f.starts, int32(at)) //nolint:gosec // bounded as the starts are
	return found
}

// ends says that a part of the text ends at this byte: the text does, a separator stands here or another part starts.
func (f field) ends(at int) bool {
	if at == len(f.text) || f.startsAt(at) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(f.text[at:])
	return separator(next)
}

// letters marks the runes of s: a bit for each small ASCII letter and digit, and the rest share the others.
func letters(s string) uint64 {
	const (
		alphabet = 'z' - 'a' + 1
		digits   = 10
		others   = 64 - alphabet - digits
	)
	var set uint64
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			set |= 1 << (r - 'a')
		case r >= '0' && r <= '9':
			set |= 1 << (alphabet + r - '0')
		default:
			set |= 1 << (alphabet + digits + r%others)
		}
	}
	return set
}

// rightSized is terms sorted, each once, in storage of their own size.
func rightSized(terms []string) []string {
	slices.Sort(terms)
	return slices.Clone(slices.Compact(terms))
}

func wordsOfEntry(e *Entry) entryWords {
	var kind, typ string
	var short, categories []string
	if r := e.Resource; r != nil {
		kind, typ, short, categories = r.Kind, r.Type, r.ShortNames, r.Categories
	}
	keywords := strings.Join(e.Keywords, " ")
	context := e.Summary
	if len(categories) > 0 {
		context += " " + strings.Join(categories, " ")
	}
	context += " " + e.Plugin
	if typ != "" {
		context += " " + typ
	}
	var terms []string
	collect := func(text string) {
		textfold.VisitTerms(text, func(term string) { terms = append(terms, term) })
	}
	for _, text := range [...]string{e.Title, e.Name, kind, keywords, typ} {
		collect(text)
	}
	var w fieldWriter
	for _, text := range [...]string{e.Title, e.Name, keywords, context} {
		w.add(text)
	}
	const named = 4
	if kind != "" {
		w.add(kind)
	}
	for _, name := range short {
		w.add(name)
		collect(name)
	}
	if kind != "" {
		for _, plural := range pluralsOf(textfold.Fold(kind)) {
			if plural != "" {
				w.add(plural)
			}
		}
	}
	fields, all := w.fields()
	terms = rightSized(terms)
	out := entryWords{
		destructive: e.Effect == sdkaction.EffectDestructive,
		title:       fields[0], name: fields[1], keywords: fields[2], context: fields[3], aliases: slices.Clone(fields[named:]),
		all: all, terms: terms, each: make([]uint64, len(terms)), letters: 0,
		plugin: textfold.Fold(e.Plugin), kindType: "", categories: nil, unlistable: neverFits(e),
	}
	if r := e.Resource; r != nil {
		out.kindType = textfold.Fold(r.Type)
		for _, category := range r.Categories {
			out.categories = append(out.categories, textfold.Fold(category))
		}
	}
	for i, term := range terms {
		out.each[i] = letters(term)
		out.letters |= out.each[i]
	}
	return out
}

// stopWords are the words of a sentence that name nothing.
func stopWord(word string) bool {
	switch word {
	case "the", "a", "an", "to", "of", "in", "on", "for", "my", "all", "and", "with", "from", "this", "that",
		"what", "why", "did", "does":
		return true
	}
	return false
}

// cutRunesOf is the part of s that holds at most limit runes. It allocates nothing.
func cutRunesOf(s string, limit int) string {
	runes := 0
	for at := range s {
		if runes == limit {
			return s[:at]
		}
		runes++
	}
	return s
}

// sentenceEnds are the marks that end a sentence or a part of it, which no free word ends with.
const sentenceEnds = ".,?!"

// addWords adds the words of one free atom of a query: folded, split at white space unless it was quoted, without the
// stop words, each cut to its bound, until there are as many as a query may have. The atom is cut to the bound of a query
// before any of it is folded.
func addWords(words []string, value string, quoted bool) []string {
	value = cutRunesOf(value, maxQueryRunes)
	add := func(word string) {
		if !quoted {
			word = strings.TrimRight(word, sentenceEnds)
		}
		// The word is folded before it is counted: a letter and its mark are one rune, and folding can make two of one.
		word = cutRunesOf(textfold.Fold(word), maxQueryWordRunes)
		if quoted {
			word = strings.Join(strings.Fields(word), " ")
		}
		if word == "" || !quoted && stopWord(word) || len(words) == maxQueryWords {
			return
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

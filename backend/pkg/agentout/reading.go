package agentout

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/internal/devdiag"
)

// The bounds of one reading of a text, for all of its ways of reading it together. Past any of them the text is not shown:
// what was not read cannot be called free of credentials.
const (
	maxDepth     = 3              // decodings, one within another
	maxDocuments = 64             // documents that stand within a text and hold a string
	maxRead      = 16 * TextBytes // bytes looked through
)

// view is a text as one way of reading it has it, with where each of its bytes stands in the text that a plugin wrote.
type view struct {
	text string
	at   []int // at[i] is where text[i] stands, and at[len(text)] where the view ends; nil when text[i] stands at base+i
	base int
}

func (v view) off(i int) int {
	if v.at == nil {
		return v.base + i
	}
	return v.at[i]
}

// index is the first byte of v that stands at off or after it.
func (v view) index(off int) int {
	if v.at == nil {
		return min(max(off-v.base, 0), len(v.text))
	}
	i, _ := slices.BinarySearch(v.at[:len(v.text)], off)
	return i
}

func (v view) slice(i, j int) view {
	if v.at == nil {
		return view{text: v.text[i:j], at: nil, base: v.base + i}
	}
	return view{text: v.text[i:j], at: v.at[i : j+1], base: 0}
}

// between is the part of v that stands from one offset up to another.
func (v view) between(from, to int) view { return v.slice(v.index(from), v.index(to)) }

// rewrite is a view that is being written from another.
type rewrite struct {
	text []byte
	at   []int
}

func newRewrite(size int) *rewrite {
	return &rewrite{text: make([]byte, 0, size), at: make([]int, 0, size+1)}
}

// write puts r, which stands at off, at the end.
func (w *rewrite) write(r rune, off int) {
	before := len(w.text)
	w.text = utf8.AppendRune(w.text, r)
	for range len(w.text) - before {
		w.at = append(w.at, off)
	}
}

// view is what was written, as a view that ends at end.
func (w *rewrite) view(end int) view {
	return view{text: string(w.text), at: append(w.at, end), base: 0}
}

// canonical is v as it is shown: without what hides or moves other text, as [Canonical] says and with no format character,
// and with every break of a line as a line feed. spaced is another reading of it, in which a space stands for each thing
// that is left out, and for every space of Unicode: what is invisible can part a word from its credential.
func (v view) canonical(spaced bool) view {
	rest := afterPlain(v.text)
	same := utf8.ValidString(rest) && strings.IndexFunc(rest, func(r rune) bool { return shownAs(r, spaced) != r }) < 0
	if same {
		return v
	}
	w := newRewrite(len(v.text))
	for i := 0; i < len(v.text); {
		r, size := utf8.DecodeRuneInString(v.text[i:])
		switch {
		case r == esc:
			size, r = devdiag.EscapeEnd(v.text, i)-i, shownAs(r, spaced)
		case r == '\r' && strings.HasPrefix(v.text[i+size:], "\n"):
			r = -1
		case r == utf8.RuneError && size == 1:
			size = skipInvalid(v.text, i+1) - i
		default:
			r = shownAs(r, spaced)
		}
		if r >= 0 {
			w.write(r, v.off(i))
		}
		i += size
	}
	return w.view(v.off(len(v.text)))
}

// afterPlain is text from its first byte that is not printable ASCII, a tab or a line feed, which every reading shows as
// they are. Most of what a plugin writes is nothing else, and is told so byte by byte, not character by character.
func afterPlain(text string) string {
	for i := range len(text) {
		if c := text[i]; c >= utf8.RuneSelf || !keptASCII(c) {
			return text[i:]
		}
	}
	return ""
}

// shownAs is what stands for r when it is shown, or -1 when nothing does.
func shownAs(r rune, spaced bool) rune {
	const nextLine = '\u0085'
	switch {
	case r == ' ' || r == '\n' || r == '\t':
		return r
	case r == '\r' || r == nextLine || r == lineSeparator || r == paragraphSeparator:
		return '\n'
	case droppedRune(r) || unicode.Is(unicode.Cf, r):
		if spaced {
			return ' '
		}
		return -1
	case spaced && unicode.IsSpace(r):
		return ' '
	}
	return r
}

// unescaped is v with the escapes of JSON written out, wherever they stand.
func (v view) unescaped() view {
	if strings.IndexByte(v.text, '\\') < 0 {
		return v
	}
	w := newRewrite(len(v.text))
	for i := 0; i < len(v.text); {
		r, n := jsonEscape(v.text[i:])
		if n == 0 {
			w.text, w.at = append(w.text, v.text[i]), append(w.at, v.off(i))
			i++
			continue
		}
		w.write(r, v.off(i))
		i += n
	}
	return w.view(v.off(len(v.text)))
}

// jsonEscape is the character that the escape of JSON at the start of text writes, and the bytes of the escape, or no bytes
// when text does not start with one.
func jsonEscape(text string) (rune, int) {
	const short = 2 // \n
	if len(text) < short || text[0] != '\\' {
		return 0, 0
	}
	if i := strings.IndexByte(`"\/bfnrt`, text[1]); i >= 0 {
		return rune("\"\\/\b\f\n\r\t"[i]), short
	}
	code, n := codeEscape(text)
	if n == 0 || !utf16.IsSurrogate(code) {
		return code, n
	}
	low, m := codeEscape(text[n:])
	if pair := utf16.DecodeRune(code, low); m > 0 && pair != utf8.RuneError {
		return pair, n + m
	}
	return utf8.RuneError, n
}

// codeEscape is jsonEscape for an escape of a code unit, \u0020.
func codeEscape(text string) (rune, int) {
	const long = 6
	if len(text) < long || text[0] != '\\' || text[1] != 'u' {
		return 0, 0
	}
	code, err := strconv.ParseUint(text[2:long], 16, 16)
	if err != nil {
		return 0, 0
	}
	return rune(code), long
}

// span is a part of the text that a plugin wrote.
type span struct{ from, to int }

// reading is one reading of a text: what is to be hidden where it stands, what other ways of reading it found, and what
// is spent of the bounds.
type reading struct {
	read, documents int
	closed          bool // the text is not shown
	edits           []span
	found           []span // each has to lie within what is hidden
}

// redacted is text as it may be shown, but for its layout. A credential that the text holds as it is shown is replaced
// where it stands. Every other way of reading it only checks that: where one finds a credential that is not hidden, and
// where a bound is reached before the reading is complete, none of the text is shown. What an earlier replacement left is
// never read.
func (r *reading) redacted(text string) string {
	whole := view{text: text, at: nil, base: 0}
	r.examine(whole, 0, true)
	if r.closed {
		return Redacted
	}
	return r.apply(whole.canonical(false))
}

// examine reads v, which stands depth decodings below the text. With hide, what v holds as it is shown is hidden there;
// without it, it only has to lie within what is hidden. A document of JSON is read by its keys and string by string, never
// as flat text, which would take what it says for credentials; anything else is read as flat text.
func (r *reading) examine(v view, depth int, hide bool) {
	if r.closed || !r.spend(len(v.text)) {
		return
	}
	if depth > maxDepth {
		r.closed = true
		return
	}
	if isValue(v.text) {
		r.document(v, v, depth, hide)
		return
	}
	shown := v.canonical(false)
	// With its lines joined by spaces, at the same offsets: a line break within a string leaves no document, and ends a
	// value that a quote opened for the patterns, though not for whom the text is given to.
	joined := view{text: strings.ReplaceAll(shown.text, "\n", " "), at: shown.at, base: shown.base}
	if isValue(joined.text) {
		r.document(v, joined, depth, hide)
		return
	}
	// As it is shown; then joined, as it is written, and with a space for what is invisible. A reading line by line finds
	// nothing that these do not: a match that reaches across a line break, which a shorter one could hide behind, hides
	// nothing and closes the text, and matches that begin within one another are all found.
	r.match(shown, hide)
	if joined.text != shown.text {
		r.match(joined, false)
	}
	if v.text != shown.text {
		r.match(v, false)
		r.fragments(v, depth)
	}
	if spaced := v.canonical(true); spaced.text != shown.text {
		r.match(spaced, false)
	}
	r.decoded(v, depth, false)
	if v.text != shown.text {
		r.decoded(shown, depth, false)
	}
	r.fragments(shown, depth)
}

// decoded examines what the escapes of v write, when it has any.
func (r *reading) decoded(v view, depth int, hide bool) {
	if written := v.unescaped(); written.text != v.text {
		r.examine(written, depth+1, hide)
	}
}

// match finds the credentials of v by the patterns that the host's logs are redacted by. One that reaches across a line
// break is not replaced where it stands: it takes a name on the next line for a value.
func (r *reading) match(v view, hide bool) {
	spans, again, complete := devdiag.Spans(v.text, maxRead-r.read)
	if !r.spend(again) || !complete {
		r.closed = true
		return
	}
	for _, m := range spans {
		if hide && strings.ContainsRune(v.text[m.From:m.To], '\n') {
			r.closed = true
			return
		}
		r.credential(span{from: v.off(m.Secret), to: v.off(m.To)}, hide)
	}
}

// credential is a part of the text that holds a credential. With hide it is replaced, and an empty one is marked as
// Redact marks it.
func (r *reading) credential(at span, hide bool) {
	switch {
	case hide:
		r.edits = append(r.edits, at)
	case at.from < at.to:
		r.found = append(r.found, at)
	}
}

// document examines the keys and strings of walked, a value of JSON, which is v or v as it is shown.
func (r *reading) document(v, walked view, depth int, hide bool) {
	doc := []byte(walked.text)
	spanEnd := 0                 // the strings before this index are under a key that names a credential
	lastKey, lastValue := "", -1 // the last key that was read, and where its value starts
	for i := 0; i < len(doc) && !r.closed; {
		if doc[i] != '"' {
			i++
			continue
		}
		end, text := readString(doc, i)
		content := span{from: walked.off(i + 1), to: walked.off(end - 1)}
		start, isKey := valueStart(doc, end)
		if isKey {
			lastKey, lastValue = view{text: text, at: nil, base: 0}.canonical(false).text, start
			if i >= spanEnd && SecretKey(lastKey) && start < len(doc) {
				spanEnd = valueEnd(doc, start)
			}
		}
		isTag := lastKey == "kind" && i == lastValue && isValueTag(text)
		if !isKey && i < spanEnd && !isTag {
			r.credential(content, hide)
		} else {
			// The string as it was written, and as it is shown where that reads its escapes differently.
			written := v.between(content.from, content.to)
			r.examine(written.unescaped(), depth+1, hide)
			if shown := walked.between(content.from, content.to); shown.text != written.text && strings.ContainsRune(shown.text, '\\') {
				r.examine(shown.unescaped(), depth+1, hide)
			}
		}
		i = end
	}
}

// fragments reads each document of JSON that stands within a text, as an example in prose does, by its keys and strings.
// Nothing is replaced for what is found: what the text holds as flat text has to hide it.
func (r *reading) fragments(v view, depth int) {
	if !strings.ContainsAny(v.text, "{[") {
		return
	}
	doc := []byte(v.text)
	for i := 0; i < len(doc) && !r.closed; i++ {
		if doc[i] != '{' && doc[i] != '[' {
			continue
		}
		end := valueEnd(doc, i)
		if !r.spend(end-i) || !json.Valid(doc[i:end]) {
			continue
		}
		// One with no string holds no name and no value.
		if bytes.IndexByte(doc[i:end], '"') >= 0 {
			if r.documents++; r.documents > maxDocuments {
				r.closed = true
				return
			}
			fragment := v.slice(i, end)
			r.document(fragment, fragment, depth, false)
		}
		i = end - 1
	}
}

// spend counts n bytes as looked through, and closes the text past the bound.
func (r *reading) spend(n int) bool {
	r.read += n
	r.closed = r.closed || r.read > maxRead
	return !r.closed
}

// apply is shown with what is to be hidden replaced, each stretch of it once, or nothing of it when something that was
// found lies outside.
func (r *reading) apply(shown view) string {
	edits := make([]span, 0, len(r.edits))
	for _, e := range r.edits {
		edits = append(edits, span{from: shown.index(e.from), to: shown.index(e.to)})
	}
	edits = merged(edits)
	for _, f := range r.found {
		from, to := shown.index(f.from), shown.index(f.to)
		if from == to {
			continue
		}
		i, _ := slices.BinarySearchFunc(edits, to, func(e span, to int) int { return cmp.Compare(e.to, to) })
		if i == len(edits) || edits[i].from > from {
			return Redacted
		}
	}
	if len(edits) == 0 {
		return shown.text
	}
	var b strings.Builder
	last := 0
	for _, e := range edits {
		b.WriteString(shown.text[last:e.from])
		b.WriteString(Redacted)
		last = e.to
	}
	b.WriteString(shown.text[last:])
	return b.String()
}

// merged is spans in the order in which they stand, those that overlap or touch as one.
func merged(spans []span) []span {
	slices.SortFunc(spans, func(a, b span) int { return cmp.Compare(a.from, b.from) })
	out := spans[:0]
	for _, s := range spans {
		if n := len(out); n > 0 && s.from <= out[n-1].to {
			out[n-1].to = max(out[n-1].to, s.to)
			continue
		}
		out = append(out, s)
	}
	return out
}

// isValue says whether text is a value of JSON that can hold a string: an object, an array or a string.
func isValue(text string) bool {
	trimmed := strings.TrimSpace(text)
	return trimmed != "" && (trimmed[0] == '{' || trimmed[0] == '[' || trimmed[0] == '"') && json.Valid([]byte(trimmed))
}

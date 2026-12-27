package devdiag

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// A control character, a character of no width or a mark of direction is not seen where a text is shown, and a space of
// Unicode reads as a space. The patterns read bytes: one such character inside the word "Bearer", inside a token or in the
// place of the space between them hides a credential from them, and so does the escape that JSON or Go's %q writes for it,
// as in the lines of a plugin's log. A text that holds one is therefore read twice, as it is written and as it is shown,
// with each written escape as the character it stands for, and what either reading finds is replaced.
//
// Not found: a credential written with letters that only look alike, with combining marks or with bytes that are not UTF-8,
// escaped as a URL or as HTML, in base64, or broken by a line break.

// unseen says whether r is not seen where a text is shown, or moves other text.
func unseen(r rune) bool {
	switch r {
	case ' ', '\n', '\t', '\r':
		return false
	}
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// escapeLetters are what, after a backslash, writes a control or a character in JSON or in Go's %q, and shortEscapes what
// the ones that stand alone write.
const (
	escapeLetters = shortLetters + "uxU"
	shortLetters  = `nrtbfva"`
	shortEscapes  = "\n\r\t\b\f\v\a\""
)

// misread says whether the patterns can read text otherwise than a person does.
func misread(text string) bool { return holdsUnseen(text) || holdsEscape(text) }

// holdsUnseen says whether text holds what is not seen, or a space that is not the plain one.
func holdsUnseen(text string) bool {
	for i := 0; i < len(text); i++ {
		c := text[i]
		// Printable ASCII first, told by one comparison: it is nearly all of every log line.
		if c-' ' < 0x7f-' ' || c == '\n' || c == '\t' || c == '\r' {
			continue
		}
		if c < utf8.RuneSelf {
			return true
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if unseen(r) || unicode.IsSpace(r) {
			return true
		}
		i += size - 1
	}
	return false
}

// holdsEscape says whether text holds a backslash and one of escapeLetters.
func holdsEscape(text string) bool {
	for {
		i := strings.IndexByte(text, '\\')
		if i < 0 || i+1 == len(text) {
			return false
		}
		if strings.IndexByte(escapeLetters, text[i+1]) >= 0 {
			return true
		}
		text = text[i+1:]
	}
}

// writtenEscape is the character that the escape at the start of text writes and the bytes of the escape, or no bytes
// where text starts with none. A run of backslashes counts as one: text that was written as JSON twice reads the same.
func writtenEscape(text string) (rune, int) {
	i := 0
	for i < len(text) && text[i] == '\\' {
		i++
	}
	if i == 0 || i == len(text) {
		return 0, 0
	}
	if at := strings.IndexByte(shortLetters, text[i]); at >= 0 {
		return rune(shortEscapes[at]), i + 1
	}
	code, n := hexEscape(text[i:])
	if n == 0 {
		return 0, 0
	}
	// Two escapes of a surrogate pair are one character, as JSON writes a tag character; written as JSON more than once, the
	// second has the backslashes of the first.
	if rest := text[i+n:]; utf16.IsSurrogate(code) && strings.HasPrefix(rest, text[:i]) {
		low, m := hexEscape(rest[i:])
		if pair := utf16.DecodeRune(code, low); m > 0 && pair != utf8.RuneError {
			return pair, i + n + i + m
		}
	}
	return code, i + n
}

// hexEscape is writtenEscape for what stands after the backslash of an escape of a number: u0020, x20 or U00000020.
func hexEscape(text string) (rune, int) {
	if text == "" {
		return 0, 0
	}
	var digits int
	switch text[0] {
	case 'x':
		digits = 2
	case 'u':
		digits = 4
	case 'U':
		digits = 8
	default:
		return 0, 0
	}
	if len(text) <= digits {
		return 0, 0
	}
	code, err := strconv.ParseUint(text[1:1+digits], 16, 32)
	if err != nil || code > unicode.MaxRune {
		return 0, 0
	}
	return rune(code), 1 + digits
}

const bearerWord = "bearer"

// besideBearer says whether the word "bearer" ends what is shown so far or begins what follows.
func besideBearer(before, after string) bool {
	return hasPrefixFold(after, bearerWord) ||
		len(before) >= len(bearerWord) && strings.EqualFold(before[len(before)-len(bearerWord):], bearerWord)
}

// view is a shown text that is being written: with offsets, at and ends say where the character that each of its bytes is
// of begins and ends in the text as written.
type view struct {
	out      strings.Builder
	at, ends []int
	offsets  bool
	// dropped is where the first thing that was left out since the last byte that was written stands, or -1.
	dropped int
}

// write puts the character r, which stands in text[from:to], as a person reads it: left out, a space or itself. rest is
// the text from from on.
func (v *view) write(r rune, from, to int, rest string) {
	// A vertical tab, a form feed and U+0085 are controls: they are left out like any other, not read as a space.
	space := r != '\n' && r != '\t' && r != '\r' && unicode.IsSpace(r) && !unicode.IsControl(r)
	if !space && unseen(r) {
		if v.dropped < 0 {
			v.dropped = from
		}
		return
	}
	if v.dropped >= 0 && besideBearer(v.out.String(), rest) {
		v.put(' ', v.dropped, from)
	}
	v.dropped = -1
	if space {
		r = ' '
	}
	var encoded [utf8.UTFMax]byte
	n := utf8.EncodeRune(encoded[:], r)
	for _, c := range encoded[:n] {
		v.put(c, from, to)
	}
}

func (v *view) put(c byte, from, to int) {
	v.out.WriteByte(c)
	if v.offsets {
		v.at, v.ends = append(v.at, from), append(v.ends, to)
	}
}

// characterAt is the character that stands at i in text and the bytes of text that it takes: a written escape is what it
// stands for, and the sequence of a terminal that an ESC begins goes with the ESC.
func characterAt(text string, i int) (rune, int) {
	r, size := utf8.DecodeRuneInString(text[i:])
	switch r {
	case esc:
		return r, EscapeEnd(text, i) - i
	case '\\':
		escaped, n := writtenEscape(text[i:])
		if n == 0 {
			return r, size
		}
		// Unless another escape follows: its backslash would be read as the end of the sequence. EscapeEnd reads only what
		// is behind the place of the ESC that it is given.
		if after := i + n; escaped == esc && (after == len(text) || text[after] != '\\') {
			n = EscapeEnd(text, after-1) - i
		}
		return escaped, n
	}
	return r, size
}

// shownText is text as a person reads it: without what is not seen, with every space as a space and every written escape as
// its character. What is not seen beside the word "bearer" parts it from what stands there, and is a space. With offsets
// the view says where its bytes stand in text, and at ends with len(text): they are sixteen bytes for each, so only a text
// that holds something is asked.
func shownText(text string, offsets bool) *view {
	v := &view{out: strings.Builder{}, at: nil, ends: nil, offsets: offsets, dropped: -1}
	v.out.Grow(len(text))
	if offsets {
		v.at, v.ends = make([]int, 0, len(text)+1), make([]int, 0, len(text))
	}
	for i := 0; i < len(text); {
		// Printable ASCII that no escape begins is written as it is: it is nearly all of every text.
		if c := text[i]; c-' ' < 0x7f-' ' && c != '\\' && v.dropped < 0 {
			v.put(c, i, i+1)
			i++
			continue
		}
		r, size := characterAt(text, i)
		if r == utf8.RuneError && size == 1 {
			// Bytes that are not UTF-8 are read as they are.
			v.dropped = -1
			v.put(text[i], i, i+1)
		} else {
			v.write(r, i, i+size, text[i:])
		}
		i += size
	}
	if offsets {
		v.at = append(v.at, len(text))
	}
	return v
}

// written is where text[from:to] of the shown text, a span of it, stands in the text as written.
func (v *view) written(from, to int) (int, int) {
	start := v.at[from]
	if to <= from {
		return start, start
	}
	return start, v.ends[to-1]
}

// shownSpans is what the patterns find in text as it is shown, at the places where it stands in text.
func shownSpans(text string, limit int) ([]Span, int, bool) {
	spans, again, complete := patternSpans(shownText(text, false).out.String(), limit)
	if len(spans) == 0 {
		return nil, again, complete
	}
	shown := shownText(text, true)
	for i, s := range spans {
		secret, to := shown.written(s.Secret, s.To)
		spans[i] = Span{From: shown.at[s.From], Secret: secret, To: to}
	}
	return spans, again, complete
}

// rounds is how often a redaction is read again: a text that keeps holding more was made to do so, and none of it is kept.
const rounds = 4

// readLimit is how many bytes of text are read a second time for what begins within a match. Past it the text was made to be
// expensive, and none of it is kept.
func readLimit(text string) int {
	const perByte, atLeast = 16, 4096
	return perByte*len(text) + atLeast
}

// redactMisread is [Redact] for a text that the patterns can read otherwise than a person does: what either reading finds
// is replaced. What a replacement leaves can read as more once what is not seen is left out, so the result is read again
// until it holds nothing more: redacting twice changes nothing.
func redactMisread(text string) string {
	for range rounds {
		next := hideFound(text)
		if next == text {
			return text
		}
		if !misread(next) {
			return redactWritten(next)
		}
		text = next
	}
	return redacted
}

// hideFound is one round of [redactMisread].
func hideFound(text string) string {
	spans, _, complete := Spans(text, readLimit(text))
	switch {
	case !complete:
		return redacted
	case len(spans) == 0:
		return text
	}
	return hideSpans(text, spans)
}

// hideSpans is text with the credential of every span replaced, those that overlap as one.
func hideSpans(text string, spans []Span) string {
	slices.SortFunc(spans, func(a, b Span) int { return cmp.Compare(a.Secret, b.Secret) })
	var b strings.Builder
	done := 0
	for i := 0; i < len(spans); {
		from, to := spans[i].Secret, spans[i].To
		for i++; i < len(spans) && spans[i].Secret <= to; i++ {
			to = max(to, spans[i].To)
		}
		b.WriteString(text[done:from])
		b.WriteString(redacted)
		done = to
	}
	b.WriteString(text[done:])
	return b.String()
}

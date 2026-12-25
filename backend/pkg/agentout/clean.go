package agentout

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	esc = 0x1b // begins an escape sequence of a terminal
	bel = 0x07 // ends an operating system command, as a string terminator does
	del = 0x7f

	// The bytes of an escape sequence (ECMA-48): after its introducer it holds parameter
	// bytes, intermediate bytes and a final byte, in that order.
	paramFirst, paramLast = 0x30, 0x3f
	interFirst, interLast = 0x20, 0x2f
	finalFirst, finalLast = 0x40, 0x7e

	// pair is the length of an ESC and the byte after it, which is how long an introducer
	// is and how long the terminator of a string is (ESC and a backslash).
	pair = 2

	// maxStringSequence is how far a string sequence is looked for the end of. A stray
	// introducer must not take the rest of a long text with it.
	maxStringSequence = 4096

	lineSeparator      = '\u2028'
	paragraphSeparator = '\u2029'

	// The tag characters of Unicode, which are invisible and which text can be written in.
	tagCharsFirst, tagCharsLast = 0xE0000, 0xE007F
)

// clean returns text without what no text of data needs and what hides or moves other
// text, as [Quote] describes. It returns text itself, uncopied, when there is nothing to
// remove.
func clean(text string) string {
	first := firstUnclean(text)
	if first < 0 {
		return text
	}
	return cleanFrom(text, first)
}

// firstUnclean returns the index of the first byte of text that clean changes, or -1.
func firstUnclean(text string) int {
	for i := 0; i < len(text); {
		c := text[i]
		if c < utf8.RuneSelf {
			if !keptASCII(c) {
				return i
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == utf8.RuneError && size == 1 || r == lineSeparator || r == paragraphSeparator || droppedRune(r) {
			return i
		}
		i += size
	}
	return -1
}

// cleanFrom is clean for a text whose bytes before first are known to stay as they are.
func cleanFrom(text string, first int) string {
	var b strings.Builder
	b.Grow(len(text))
	b.WriteString(text[:first])
	for i := first; i < len(text); {
		i = cleanStep(&b, text, i)
	}
	return b.String()
}

// cleanStep writes what text[i:] begins with and returns the index after it.
func cleanStep(b *strings.Builder, text string, i int) int {
	c := text[i]
	switch {
	case c == esc:
		return escapeEnd(text, i)
	case c == '\r':
		// A line ending is one line break, and a carriage return alone is the end of a
		// line that the next one overwrites on a terminal.
		if i+1 < len(text) && text[i+1] == '\n' {
			return i + 1
		}
		b.WriteByte('\n')
		return i + 1
	case c < utf8.RuneSelf:
		if keptASCII(c) {
			b.WriteByte(c)
		}
		return i + 1
	}
	r, size := utf8.DecodeRuneInString(text[i:])
	switch {
	case r == utf8.RuneError && size == 1:
		b.WriteRune(utf8.RuneError)
		return skipInvalid(text, i+1)
	case r == lineSeparator || r == paragraphSeparator:
		b.WriteByte('\n')
	case !droppedRune(r):
		b.WriteString(text[i : i+size])
	}
	return i + size
}

// skipInvalid returns the index of the first byte of text at or after i that begins a
// character. The bytes before it, which are not UTF-8, are written as one U+FFFD together
// with the byte before i.
func skipInvalid(text string, i int) int {
	for i < len(text) {
		if r, size := utf8.DecodeRuneInString(text[i:]); r != utf8.RuneError || size != 1 {
			break
		}
		i++
	}
	return i
}

// keptASCII reports whether the ASCII byte c is text: a printable character, a line break
// or a tab.
func keptASCII(c byte) bool {
	return c >= ' ' && c != del || c == '\n' || c == '\t'
}

// droppedRune reports whether r is a character that is left out of the text: a control
// character, a directional control or a tag character.
func droppedRune(r rune) bool {
	// Printable ASCII is none of these, and is told so without a table.
	if r >= ' ' && r < del {
		return false
	}
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || tagCharsFirst <= r && r <= tagCharsLast
}

// escapeEnd returns the index after the escape sequence that begins at text[i], which is
// an ESC. When what follows is not a whole sequence it returns i+1, so that the ESC goes
// and the rest stays as text.
func escapeEnd(text string, i int) int {
	if i+1 >= len(text) {
		return i + 1
	}
	next := text[i+1]
	switch {
	case next == '[':
		return controlSequenceEnd(text, i)
	case next == ']' || next == 'P' || next == 'X' || next == '^' || next == '_':
		return stringSequenceEnd(text, i)
	case interFirst <= next && next <= interLast:
		return intermediateSequenceEnd(text, i)
	case paramFirst <= next && next <= finalLast:
		return i + pair // a sequence of two bytes
	}
	return i + 1
}

// controlSequenceEnd returns the index after the control sequence ESC [ that begins at
// text[i]: parameters, intermediates and a final byte.
func controlSequenceEnd(text string, i int) int {
	j := skipBytes(text, i+pair, paramFirst, paramLast)
	j = skipBytes(text, j, interFirst, interLast)
	if j < len(text) && finalFirst <= text[j] && text[j] <= finalLast {
		return j + 1
	}
	return i + 1
}

// intermediateSequenceEnd returns the index after a sequence of ESC, intermediate bytes
// and a final byte, which selects a character set, at text[i].
func intermediateSequenceEnd(text string, i int) int {
	j := skipBytes(text, i+1, interFirst, interLast)
	if j < len(text) && paramFirst <= text[j] && text[j] <= finalLast {
		return j + 1
	}
	return i + 1
}

// stringSequenceEnd returns the index after the sequence that begins at text[i] with ESC and
// an introducer of a string (a command of the operating system, a device control string),
// which ends with a BEL or with ESC and a backslash. A string that does not end within
// maxStringSequence bytes, or that is cut by another ESC, is not one.
func stringSequenceEnd(text string, i int) int {
	end := min(len(text), i+pair+maxStringSequence)
	for j := i + pair; j < end; j++ {
		switch text[j] {
		case bel:
			return j + 1
		case esc:
			if j+1 < len(text) && text[j+1] == '\\' {
				return j + pair
			}
			return i + 1
		}
	}
	return i + 1
}

// skipBytes returns the index of the first byte of text at or after i that is not between
// first and last.
func skipBytes(text string, i int, first, last byte) int {
	for i < len(text) && first <= text[i] && text[i] <= last {
		i++
	}
	return i
}

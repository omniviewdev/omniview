package agentout

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/internal/devdiag"
)

const (
	esc = 0x1b // begins an escape sequence of a terminal
	del = 0x7f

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
		return devdiag.EscapeEnd(text, i)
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

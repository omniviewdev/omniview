package apperror

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// RedactedDisplayText is [CleanDisplayText] for a text that may hold a credential. It is redacted as it was given, which
// finds what a control parts from its name, then cleaned, and redacted again, which finds what stood on two lines or was
// split by what cleaning drops. A caller that cuts the text cuts what this answers. No caller takes these steps itself.
func RedactedDisplayText(value string) string {
	return agentout.Redact(CleanDisplayText(agentout.Redact(value)))
}

// Spelled writes as its code what a display would drop or fold, so that two texts that differ read as two: every
// character that is not printed or has no ink of its own, and a space that stands at an end or beside another. What is
// seen stays as it is, an emoji of several runes among it ([partOfEmoji]).
func Spelled(value string) string {
	var out strings.Builder
	runes := []rune(value)
	for i, r := range runes {
		folded := r == ' ' && (i == 0 || i == len(runes)-1 || runes[i-1] == ' ')
		// Printable to Go, and drawn as nothing: joiners, fillers and the selectors of a variant.
		inkless := unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
		switch {
		case partOfEmoji(runes, i), !folded && !inkless && unicode.IsPrint(r):
			out.WriteRune(r)
		case r > '\uffff':
			// As JSON writes it, in the two halves of its pair.
			high, low := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.String()
}

// SpelledName is [Spelled] of a name, in which a backslash is doubled: a name that holds what reads as a code is not
// one that holds the character. A value that is JSON has doubled its own.
func SpelledName(value string) string { return Spelled(strings.ReplaceAll(value, `\`, `\\`)) }

// SpelledDisplayText is [RedactedDisplayText] of a name that a person is asked about, [SpelledName]. Where a credential was
// found, what is said of it stays.
func SpelledDisplayText(value string) string {
	shown := RedactedDisplayText(value)
	if shown != CleanDisplayText(value) {
		return shown
	}
	return CleanSpelled(SpelledName(value))
}

// joiner makes one emoji of those on its two sides, and emojiSelector draws the rune before it as an emoji.
const (
	joiner        = '\u200d'
	emojiSelector = '\ufe0f'
)

// partOfEmoji says that the rune at i is one that an emoji is drawn with: a selector after the rune that takes it, or a
// joiner between two emoji.
func partOfEmoji(runes []rune, i int) bool {
	if i == 0 {
		return false
	}
	before, after := runes[i-1], rune(0)
	if i+1 < len(runes) {
		after = runes[i+1]
	}
	switch runes[i] {
	case emojiSelector:
		// The key of a number is the digit, the selector and the key drawn around them.
		return pictograph(before) || after == '\u20e3' && strings.ContainsRune("#*0123456789", before)
	case joiner:
		if before == emojiSelector && i > 1 {
			before = runes[i-2]
		}
		return pictograph(before) && pictograph(after)
	}
	return false
}

// pictograph says that an emoji is drawn of r. Go has no table of them: these are the blocks that hold them, and the few
// that stand outside.
func pictograph(r rune) bool {
	return unicode.Is(pictographs, r)
}

//nolint:gochecknoglobals,exhaustruct,mnd // Code points, in a table that is never changed.
var pictographs = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x00a9, Hi: 0x00ae, Stride: 5},
		{Lo: 0x203c, Hi: 0x2049, Stride: 13},
		{Lo: 0x2122, Hi: 0x2139, Stride: 23},
		{Lo: 0x2194, Hi: 0x21aa, Stride: 1},
		{Lo: 0x2300, Hi: 0x23ff, Stride: 1},
		{Lo: 0x24c2, Hi: 0x24c2, Stride: 1},
		{Lo: 0x25a0, Hi: 0x27bf, Stride: 1},
		{Lo: 0x2934, Hi: 0x2935, Stride: 1},
		{Lo: 0x2b00, Hi: 0x2bff, Stride: 1},
		{Lo: 0x3030, Hi: 0x303d, Stride: 13},
		{Lo: 0x3297, Hi: 0x3299, Stride: 2},
	},
	R32: []unicode.Range32{{Lo: 0x1f000, Hi: 0x1faff, Stride: 1}},
}

// CleanSpelled is [CleanDisplayText] of a [Spelled] text, which keeps the joiners that Spelled left in it.
func CleanSpelled(spelled string) string {
	parts := strings.Split(spelled, string(joiner))
	for i := range parts {
		parts[i] = CleanDisplayText(parts[i])
	}
	return strings.Join(parts, string(joiner))
}

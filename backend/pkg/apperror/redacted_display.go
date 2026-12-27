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
// seen stays as it is. No emoji is an exception: a joiner or a selector is not seen, whatever it makes of its neighbours.
func Spelled(value string) string {
	var out strings.Builder
	runes := []rune(value)
	for i, r := range runes {
		folded := r == ' ' && (i == 0 || i == len(runes)-1 || runes[i-1] == ' ')
		switch {
		case !folded && !inkless(r) && unicode.IsPrint(r):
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

// inkless says that r is printable to Go and drawn as nothing: joiners, fillers, the selectors of a variant and the
// Braille pattern of no dots.
func inkless(r rune) bool {
	return r == '\u2800' || unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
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
	return CleanDisplayText(SpelledName(value))
}

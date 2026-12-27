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
// character that is not seen, and a space that stands at an end or beside another. What is seen stays as it is.
func Spelled(value string) string {
	var out strings.Builder
	for i, r := range value {
		folded := r == ' ' && (i == 0 || i == len(value)-1 || value[i-1] == ' ')
		switch {
		case !folded && unicode.IsPrint(r):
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

// SpelledDisplayText is [RedactedDisplayText] of a name that a person is asked about, [Spelled]. Where a credential was
// found, what is said of it stays.
func SpelledDisplayText(value string) string {
	shown := RedactedDisplayText(value)
	if shown != CleanDisplayText(value) {
		return shown
	}
	return CleanDisplayText(Spelled(value))
}

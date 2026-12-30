// Package textfold holds the rules that fold a name, cut it into terms and tell a typo of one edit.
package textfold

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Fold is the form that names are stored and compared in: trimmed, composed (NFC) and case folded.
func Fold(s string) string {
	s = strings.TrimSpace(s)
	if IsASCII(s) {
		return strings.ToLower(s)
	}
	return norm.NFC.String(cases.Fold().String(norm.NFC.String(s)))
}

// Compose is s in the composed form (NFC), in which a letter and its mark are one rune: what Fold does before it folds, for
// a caller that looks at case first.
func Compose(s string) string {
	if IsASCII(s) {
		return s
	}
	return norm.NFC.String(s)
}

// IsASCII says that s has no byte past the ASCII range.
func IsASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

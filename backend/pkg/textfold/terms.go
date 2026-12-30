package textfold

import (
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// VisitTerms gives visit each folded term of s: its runs of letters and numbers, cut also where the case turns.
func VisitTerms(s string, visit func(string)) {
	s = norm.NFC.String(s)
	start := -1
	var previous rune
	for at, r := range s {
		if unicode.IsMark(r) && start >= 0 {
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			if start >= 0 {
				visit(Fold(s[start:at]))
				start = -1
			}
			continue
		}
		if start < 0 {
			start = at
		} else if unicode.IsUpper(r) {
			next, _ := utf8.DecodeRuneInString(s[at+utf8.RuneLen(r):])
			if unicode.IsLower(previous) || unicode.IsNumber(previous) ||
				unicode.IsUpper(previous) && unicode.IsLower(next) {
				visit(Fold(s[start:at]))
				start = at
			}
		}
		previous = r
	}
	if start >= 0 {
		visit(Fold(s[start:]))
	}
}

package textfold

import "unicode/utf8"

// OneEdit says that a and b differ by one inserted, deleted or changed rune, or by two swapped neighbours.
//
// After removing the common prefix, one edit must touch the first rune. Comparing suffix slices verifies the edit without
// allocating rune arrays.
func OneEdit(a, b string) bool {
	for a != "" && b != "" {
		ar, aw := utf8.DecodeRuneInString(a)
		br, bw := utf8.DecodeRuneInString(b)
		if ar == br {
			a, b = a[aw:], b[bw:]
			continue
		}
		at, bt := a[aw:], b[bw:]
		if at == bt || at == b || a == bt {
			return true
		}
		an, anw := utf8.DecodeRuneInString(at)
		bn, bnw := utf8.DecodeRuneInString(bt)
		return anw != 0 && bnw != 0 && an == br && bn == ar && at[anw:] == bt[bnw:]
	}
	rest := a
	if rest == "" {
		rest = b
	}
	_, width := utf8.DecodeRuneInString(rest)
	return width != 0 && width == len(rest)
}

// Package textcut shortens UTF-8 text without breaking it.
package textcut

import "unicode/utf8"

// Bytes gives the longest start of text of at most n bytes that ends at a rune boundary. It adds no ellipsis.
func Bytes(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}

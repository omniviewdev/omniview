package graphtools

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// agentStatement checks the agent-only restrictions before admission. The history still parses the original text.
func agentStatement(text string) bool {
	if !agentCharacters(text) {
		return false
	}
	started, ended := false, false
	for len(text) > 0 {
		r, width := utf8.DecodeRuneInString(text)
		switch {
		case unicode.IsSpace(r):
			text = text[width:]
		case ended, strings.HasPrefix(text, "//"), strings.HasPrefix(text, "/*"):
			return false
		case r == ';':
			if !started {
				return false
			}
			ended, text = true, text[width:]
		default:
			n := agentToken(text, r, width, !started)
			if n == 0 {
				return false
			}
			started, text = true, text[n:]
		}
	}
	return started
}

// Providers can disagree on where a line ends. Check the whole text, including quoted and escaped characters.
func agentCharacters(text string) bool {
	for i, r := range text {
		switch r {
		case '\t', '\n':
			continue
		case '\r':
			if !strings.HasPrefix(text[i:], "\r\n") {
				return false
			}
		case '\u0085', '\u2028', '\u2029':
			return false
		default:
			if r < ' ' {
				return false
			}
		}
	}
	return true
}

// agentToken returns the width of a permitted token, or zero for a refusal.
func agentToken(text string, first rune, width int, prefix bool) int {
	if first == '\'' || first == '"' || first == '`' {
		return quotedWidth(text)
	}
	if !wordRune(first) {
		return width
	}
	n := width
	for _, r := range text[width:] {
		if !wordRune(r) {
			break
		}
		n += utf8.RuneLen(r)
	}
	word := text[:n]
	if prefix && (strings.EqualFold(word, "PROFILE") || strings.EqualFold(word, "EXPLAIN")) {
		return 0
	}
	for _, forbidden := range [...]string{"CALL", "CREATE", "MERGE", "DELETE", "DETACH", "SET", "REMOVE", "DROP", "LOAD", "FOREACH"} {
		if strings.EqualFold(word, forbidden) {
			return 0
		}
	}
	return n
}

func wordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// Backslashes escape a character in strings, not in names. Doubled delimiters are two adjacent quoted spans.
func quotedWidth(text string) int {
	for i := 1; i < len(text); i++ {
		if text[i] == text[0] {
			return i + 1
		}
		if text[i] == '\\' && text[0] != '`' {
			i++
		}
	}
	return 0
}

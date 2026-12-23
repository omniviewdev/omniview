// Package querylex reads the atoms of a search query: free words, key:value, quoted text and negation. Each owner of a query
// keeps its own keys and what they mean.
package querylex

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Atom is one word of a query.
type Atom struct {
	// Key is "" for a free word, else the label as it was written.
	Key, Value string
	// Quoted says that Value was written between quotes, and Negated that a "-" stood before the atom.
	Quoted, Negated bool
}

// Next reads the first atom of text, past any white space, and answers what stands after it. known says which labels are
// keys: any other "a:b" stays one word. A key ends at the first ":". A value that starts with a quote ends at the closing
// one, which white space or the end must follow, and `\"` and `\\` in it stand for the second character. With negation,
// a "-" before anything else negates the atom. The last result is false where text holds no atom, or its
// quote is not closed so.
//
// The value of an atom with no escape in it is a part of text. Next does not bound text: the caller does.
func Next(text string, known func(label string) bool, negation bool) (Atom, string, bool) {
	atom := Atom{Key: "", Value: "", Quoted: false, Negated: false}
	text = strings.TrimLeftFunc(text, unicode.IsSpace)
	if text == "" {
		return atom, "", false
	}
	word, rest := cutWord(text)
	if negation && len(word) > 1 && word[0] == '-' {
		atom.Negated, word, text = true, word[1:], text[1:]
	}
	atom.Value = word
	if label, value, found := strings.Cut(word, ":"); found && known(label) {
		atom.Key, atom.Value, text = label, value, text[len(label)+1:]
	}
	if !strings.HasPrefix(atom.Value, `"`) {
		return atom, rest, true
	}
	atom.Quoted = true
	value, rest, ok := quoted(text)
	if !ok {
		return Atom{Key: "", Value: "", Quoted: false, Negated: false}, "", false
	}
	atom.Value = value
	return atom, rest, true
}

func cutWord(s string) (string, string) {
	if n := strings.IndexFunc(s, unicode.IsSpace); n >= 0 {
		return s[:n], s[n:]
	}
	return s, ""
}

// quoted reads the text that starts with a quote.
func quoted(s string) (string, string, bool) {
	var decoded strings.Builder
	start := 1
	for at := 1; at < len(s); at++ {
		switch s[at] {
		case '\\':
			if at+1 < len(s) && (s[at+1] == '"' || s[at+1] == '\\') {
				decoded.WriteString(s[start:at])
				at++
				decoded.WriteByte(s[at])
				start = at + 1
			}
		case '"':
			trailing := s[at+1:]
			if r, _ := utf8.DecodeRuneInString(trailing); trailing != "" && !unicode.IsSpace(r) {
				return "", "", false
			}
			if start == 1 {
				return s[1:at], trailing, true
			}
			decoded.WriteString(s[start:at])
			return decoded.String(), trailing, true
		}
	}
	return "", "", false
}

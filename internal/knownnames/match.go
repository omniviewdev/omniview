package knownnames

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// whereOrWho are the words of a key that says where a connection goes or as whom, besides the keys that the plugins
// themselves have for what their connections hold.
var whereOrWho = []string{ //nolint:gochecknoglobals // A fixed list that nothing writes.
	"connection", "user", "server", "host", "endpoint", "address", "account", "profile", "role", "config",
}

// ordinary are words that the application and its logs say of themselves, whatever anything is called: levels, fixed
// values, and the words every system has. What a plugin says of its own things is ordinary too.
var ordinary = []string{ //nolint:gochecknoglobals // A fixed list that nothing writes.
	"trace", "debug", "info", "warn", "warning", "error", "fatal", "panic", "default", "true", "false", "none", "null",
	"unknown", "redacted", "admin", "administrator", "root", "user", "users", "guest", "system", "service", "local",
	"localhost", "internal", "public", "private", "connection", "server", "host", "client", "api", "app", "web", "main",
	"master", "dev", "test", "stage", "staging", "prod", "production", "new", "the", "and", "not",
}

// Matcher hides names in texts. One rule says where:
//
//	A name is hidden wherever it stands as a word of its own, in any letter case. An ordinary word, one of ordinary or of
//	what the installed plugins call themselves and their things, is hidden only where it stands as the value of a
//	connection: after a key of whereOrWho or of what the connections hold, as in user=admin, "account": "default" or
//	/users/default.
//
// Its cost for a text is that of the text, however many names there are.
type Matcher struct {
	root  node
	keys  map[string]bool
	first [256]bool // the first bytes of the names that are hidden everywhere
}

type node struct {
	next        map[rune]*node
	name, plain bool
}

// NewMatcher is the matcher of the names, nil with none. words are the plugins' own, and keys what their connections
// hold (see [Known]).
func NewMatcher(names, words, keys []string) *Matcher {
	m := &Matcher{root: node{next: nil, name: false, plain: false}, keys: map[string]bool{}, first: [256]bool{}}
	for _, key := range slices.Concat(whereOrWho, keys) {
		m.keys[strings.ToLower(key)] = true
	}
	plain := map[string]bool{}
	for _, word := range slices.Concat(ordinary, words, keys) {
		// In the singular and in the plural.
		word = strings.ToLower(word)
		for _, form := range [5]string{word, word + "s", word + "es", strings.TrimSuffix(word, "s"), strings.TrimSuffix(word, "es")} {
			plain[form] = true
		}
	}
	for _, name := range names {
		if name = strings.TrimSpace(name); len(name) >= minName {
			m.insert(name, plain)
		}
	}
	if m.root.next == nil {
		return nil
	}
	return m
}

func (m *Matcher) insert(name string, plain map[string]bool) {
	at := &m.root
	var lower strings.Builder
	for _, r := range name {
		r = unicode.ToLower(r)
		lower.WriteRune(r)
		next := at.next[r]
		if next == nil {
			if at.next == nil {
				at.next = map[rune]*node{}
			}
			next = &node{next: nil, name: false, plain: false}
			at.next[r] = next
		}
		at = next
	}
	word := lower.String()
	at.name, at.plain = true, plain[word]
	if !at.plain {
		m.first[word[0]] = true
	}
}

// Hide is s with every name replaced where the rule says.
func (m *Matcher) Hide(s, with string) string {
	var out strings.Builder
	done := 0
	for i := 0; i < len(s); {
		if i > 0 && alnum(s[i-1]) {
			i += max(1, runeLen(s[i:]))
			continue
		}
		end := m.longest(s, i)
		if end == 0 {
			i += max(1, runeLen(s[i:]))
			continue
		}
		out.WriteString(s[done:i])
		out.WriteString(with)
		done, i = end, end
	}
	if done == 0 {
		return s
	}
	out.WriteString(s[done:])
	return out.String()
}

// longest is where the longest name that begins at s[i] and ends a word there ends, or 0.
func (m *Matcher) longest(s string, i int) int {
	at, end := &m.root, 0
	for j := i; j < len(s) && at.next != nil; {
		r, size := utf8.DecodeRuneInString(s[j:])
		if at = at.next[unicode.ToLower(r)]; at == nil {
			break
		}
		j += size
		if at.name && (j == len(s) || !alnum(s[j])) && (!at.plain || m.afterKey(s, i)) {
			end = j
		}
	}
	return end
}

// Value says whether the whole of value, which stands under key, is a name.
func (m *Matcher) Value(key, value string) bool {
	at := &m.root
	for _, r := range value {
		if at = at.next[unicode.ToLower(r)]; at == nil {
			return false
		}
	}
	return at.name && (!at.plain || m.isKey(key))
}

// shortInside is the shortest name that says something where it stands within a longer word of a binary file.
const shortInside = 6

// In says whether data, which cannot be rewritten, holds a name that is hidden everywhere: as a word of its own, or
// within a longer one when it is long enough not to stand there by chance.
func (m *Matcher) In(data []byte) bool {
	for i := range data {
		if !m.first[lowerByte(data[i])] {
			continue
		}
		at := &m.root
		for j := i; j < len(data); {
			r, size := utf8.DecodeRune(data[j:])
			if at = at.next[unicode.ToLower(r)]; at == nil {
				break
			}
			j += size
			if at.name && !at.plain && (j-i >= shortInside || (i == 0 || !alnum(data[i-1])) && (j == len(data) || !alnum(data[j]))) {
				return true
			}
		}
	}
	return false
}

// afterKey says whether what begins at s[i] is written as the value of a connection: a key stands before it, with what
// parts a key from its value between them.
func (m *Matcher) afterKey(s string, i int) bool {
	end := i
	for end > 0 && strings.IndexByte(" \t\"'=:\\/[(", s[end-1]) >= 0 {
		end--
	}
	if end == i {
		return false
	}
	start := end
	for start > 0 && (alnum(s[start-1]) || strings.IndexByte("_.-", s[start-1]) >= 0) {
		start--
	}
	return m.isKey(s[start:end])
}

// isKey says whether key is one of the keys of a connection: also in the plural, with "id" or "name" after it, and as
// the last part of a dotted key.
func (m *Matcher) isKey(key string) bool {
	if at := strings.LastIndexByte(key, '.'); at >= 0 {
		key = key[at+1:]
	}
	key = strings.ToLower(key)
	for _, form := range [2]string{key, strings.TrimSuffix(key, "s")} {
		for _, suffix := range [3]string{"", "id", "name"} {
			if word, ok := strings.CutSuffix(form, suffix); ok && m.keys[strings.TrimRight(word, "_-")] {
				return true
			}
		}
	}
	return false
}

// saysWhereOrWho says whether the key of a label names where a connection goes or as whom: by a word of whereOrWho, or
// because it ends in the name of something that the connection holds.
func saysWhereOrWho(key string, held map[string]any) bool {
	key = strings.ToLower(key)
	if slices.ContainsFunc(whereOrWho, func(word string) bool { return strings.Contains(key, word) }) {
		return true
	}
	last := key[strings.LastIndexByte(key, '.')+1:]
	for name := range held {
		if strings.EqualFold(name, last) {
			return true
		}
	}
	return false
}

// alnum says whether c is part of a word: an underscore joins a name to others, as in kubeconfig_name.
func alnum(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

func lowerByte(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func runeLen(s string) int {
	_, size := utf8.DecodeRuneInString(s)
	return size
}

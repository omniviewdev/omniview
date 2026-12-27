package knownnames

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// whereOrWho are the words of a key that says where a connection goes or as whom.
var whereOrWho = []string{ //nolint:gochecknoglobals // A fixed list that nothing writes.
	"connection", "context", "cluster", "namespace", "user", "server", "host", "endpoint", "address", "account", "profile", "role", "config",
}

// ordinary are words that the application and its logs say of themselves, whatever anything is called: levels, fixed
// values, and the words every system has.
var ordinary = map[string]bool{ //nolint:gochecknoglobals // A fixed set that nothing writes.
	"trace": true, "debug": true, "info": true, "warn": true, "warning": true, "error": true, "fatal": true, "panic": true,
	"default": true, "true": true, "false": true, "none": true, "null": true, "unknown": true, "redacted": true,
	"admin": true, "administrator": true, "root": true, "user": true, "users": true, "guest": true, "system": true,
	"service": true, "local": true, "localhost": true, "internal": true, "public": true, "private": true,
	"kubernetes": true, "cluster": true, "context": true, "namespace": true, "pod": true, "node": true,
	"connection": true, "server": true, "host": true, "client": true, "api": true, "app": true, "web": true,
	"main": true, "master": true, "dev": true, "test": true, "stage": true, "staging": true, "prod": true,
	"production": true, "new": true, "the": true, "and": true, "not": true,
}

// Matcher hides names in texts. One rule says where:
//
//	A name is hidden wherever it stands as a word of its own, in any letter case. An ordinary word, or the id of an
//	installed plugin, is hidden only where it stands as the value of a connection: after a key of whereOrWho, as in
//	cluster=admin, "namespace": "default" or /namespaces/default.
//
// Its cost for a text is that of the text, however many names there are.
type Matcher struct {
	root  node
	first [256]bool // the first bytes of the names that are hidden everywhere
}

type node struct {
	next        map[rune]*node
	name, plain bool
}

// NewMatcher is the matcher of the names, nil with none.
func NewMatcher(names, pluginIDs []string) *Matcher {
	m := &Matcher{root: node{next: nil, name: false, plain: false}, first: [256]bool{}}
	ids := make(map[string]bool, len(pluginIDs))
	for _, id := range pluginIDs {
		ids[strings.ToLower(id)] = true
	}
	for _, name := range names {
		if name = strings.TrimSpace(name); len(name) < minName {
			continue
		}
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
		at.name, at.plain = true, ordinary[word] || ids[word]
		if !at.plain {
			m.first[word[0]] = true
		}
	}
	if m.root.next == nil {
		return nil
	}
	return m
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
		if at.name && (j == len(s) || !alnum(s[j])) && (!at.plain || afterKey(s, i)) {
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
	return at.name && (!at.plain || isKey(key))
}

// In says whether data, which cannot be rewritten, holds a name that is hidden everywhere, also within a longer word.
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
			if at.name && !at.plain {
				return true
			}
		}
	}
	return false
}

// afterKey says whether what begins at s[i] is written as the value of a connection: a key stands before it, with what
// parts a key from its value between them.
func afterKey(s string, i int) bool {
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
	return isKey(s[start:end])
}

// isKey says whether key is a word of whereOrWho: also in the plural, with "id" or "name" after it, and as the last part
// of a dotted key.
func isKey(key string) bool {
	if at := strings.LastIndexByte(key, '.'); at >= 0 {
		key = key[at+1:]
	}
	key = strings.ToLower(key)
	for _, form := range [2]string{key, strings.TrimSuffix(key, "s")} {
		for _, suffix := range [3]string{"", "id", "name"} {
			if word, ok := strings.CutSuffix(form, suffix); ok && slices.Contains(whereOrWho, strings.TrimRight(word, "_-")) {
				return true
			}
		}
	}
	return false
}

// saysWhereOrWho says whether a key of what a plugin says of a connection names where it goes or as whom.
func saysWhereOrWho(key string) bool {
	key = strings.ToLower(key)
	return slices.ContainsFunc(whereOrWho, func(word string) bool { return strings.Contains(key, word) })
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

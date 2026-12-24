package namesearch

import (
	"bytes"
	"encoding/binary"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
)

func (s *diskRanker) typo(lane *diskLane, n *needle, implied string) {
	var terms [maxTerms]string
	for at, term := range n.terms {
		terms[at] = diskTextKey(diskTermGroup, term)
	}
	for edited, term := range n.terms {
		if s.stopped || n.editable&(1<<edited) == 0 {
			continue
		}
		s.typoTerm(lane, terms[:len(n.terms)], edited, term, implied)
	}
	if !s.stopped && len(n.terms) == 1 && n.literal == n.terms[0] {
		// The one-token query can match a whole name that tokenizes differently.
		var literal diskLiteral
		s.edits(lane.posts, n.literal, true, func(text string) {
			groups := [...]string{diskNameKey(text, utf8.RuneCountInString(text))}
			s.visit(lane, groups[:], literal, implied)
		})
	}
}

func (s *diskRanker) typoTerm(lane *diskLane, terms []string, edited int, term, implied string) {
	var keys [maxTerms]string
	groups := keys[:1]
	for at, group := range terms {
		if at != edited {
			groups = appendDiskGroup(groups, group)
		}
	}
	if !s.hasGroups(lane.posts, groups[1:]) {
		return
	}
	var literal diskLiteral
	// A rare unchanged term can cheaply cover the edited position too.
	if last := len(groups) - 1; last > 0 && s.smallTypoPosting(lane.posts, groups[last]) {
		groups[1], groups[last] = groups[last], groups[1]
		s.visit(lane, groups[1:], literal, implied)
		return
	}
	s.edits(lane.posts, term, false, func(text string) {
		groups[0] = diskTextKey(diskTermGroup, text)
		s.visit(lane, groups, literal, implied)
	})
}

func (s *diskRanker) smallTypoPosting(posts *bolt.Bucket, group string) bool {
	const small = 16
	c := posts.Cursor()
	prefix := []byte(group)
	if !s.step() {
		return false
	}
	count := 0
	for key, _ := c.Seek(prefix); bytes.HasPrefix(key, prefix); key, _ = c.Next() {
		count++
		if count > small || !s.step() {
			return false
		}
	}
	return true
}

// Deletions and transpositions have a known spelling. For insertion and
// substitution, seek over distinct next runes in the dictionary. This finds
// all one-edit spellings without materializing a deletion index or scoring
// thousands of false positives that merely share a common gram.
func (s *diskRanker) edits(posts *bolt.Bucket, text string, names bool, visit func(string)) {
	var dict diskEditDictionary
	dict.c, dict.names = posts.Cursor(), names
	length := utf8.RuneCountInString(text)
	var previous rune
	for at, current := range text {
		if s.stopped {
			return
		}
		end := at + utf8.RuneLen(current)
		head, tail := text[:at], text[end:]
		if at == 0 || previous != current {
			visit(head + tail)
		}
		if tail != "" {
			next, width := utf8.DecodeRuneInString(tail)
			if next != current {
				visit(head + tail[:width] + text[at:end] + tail[width:])
			}
		}
		dict.followEdits(s, text, at, end, length, current, previous, visit)
		previous = current
	}
	dict.follow(s, text, length+1, func(r rune) {
		if r != previous {
			visit(text + string(r))
		}
	})
}

type diskEditDictionary struct {
	c     *bolt.Cursor
	key   []byte
	names bool
}

func (d *diskEditDictionary) followEdits(s *diskRanker, text string, at, end, length int, current, previous rune, visit func(string)) {
	head, tail := text[:at], text[end:]
	d.follow(s, head, length, func(r rune) {
		if r != current {
			visit(head + string(r) + tail)
		}
		if !d.names && (at == 0 || r != previous) {
			visit(head + string(r) + text[at:])
		}
	})
	if d.names {
		d.follow(s, head, length+1, func(r rune) {
			if at == 0 || r != previous {
				visit(head + string(r) + text[at:])
			}
		})
	}
}

func (d *diskEditDictionary) follow(s *diskRanker, head string, length int, visit func(rune)) {
	if d.names {
		d.key = binary.BigEndian.AppendUint16(append(d.key[:0], diskNameGroup), diskLength(length))
	} else {
		d.key = append(d.key[:0], diskTermGroup)
	}
	d.key = appendDiskText(d.key, head)
	prefix := d.key
	for s.step() {
		key, _ := d.c.Seek(d.key)
		if !bytes.HasPrefix(key, prefix) {
			return
		}
		rest := key[len(prefix):]
		r, width := utf8.DecodeRune(rest)
		if r != 0 {
			visit(r)
		} else {
			width = 2
			if rest[1] == diskFieldEscape {
				visit(0)
			}
		}
		// The next seek lands after every key starting with this rune (or
		// terminator), including rank suffixes and longer common prefixes.
		d.key = append(d.key[:len(prefix)], rest[:width]...)
		for len(d.key) > len(prefix) && d.key[len(d.key)-1] == diskFieldEscape {
			d.key = d.key[:len(d.key)-1]
		}
		if len(d.key) == len(prefix) {
			return
		}
		d.key[len(d.key)-1]++
	}
}

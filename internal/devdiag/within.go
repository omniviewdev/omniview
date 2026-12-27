package devdiag

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strings"
)

// A pattern knows a credential by the word before it, on the same line. In a document of JSON the word can stand further off:
// as the name of the list or object that holds it, or as the value of a member "name" or "key" beside the member "value".
// Such a document can be all of a text, part of it, or written as a string of another one.

// hideWithin is text with those replaced in every document that stands within it.
func hideWithin(text string) string {
	if strings.IndexByte(text, '{') < 0 || !MayCarryCredential(text) {
		return text
	}
	var cuts []cut
	for i := 0; i < len(text); {
		switch text[i] {
		case '{':
			end := closing(text, i)
			if clean := hideNamed(text[i:end]); clean != text[i:end] {
				cuts = append(cuts, cut{from: i, to: end, with: clean})
			}
			i = end
		case '"':
			// A quote of a sentence opens no string: only one that holds a document is read as one.
			written := partAt(text, i)
			if with, ok := hideInString(text, written); ok {
				cuts = append(cuts, cut{from: i, to: written.end, with: with})
				i = written.end
				continue
			}
			i++
		default:
			i++
		}
	}
	return applyCuts(text, cuts)
}

// hideInString is the string of the part, quotes and all, with what [hideWithin] replaces in what it says. It reports
// false where the string holds no document or there is nothing to replace.
func hideInString(text string, p part) (string, bool) {
	if p.to >= len(text) {
		return "", false
	}
	if content := text[p.from:p.to]; !strings.Contains(content, "{") || !strings.Contains(content, `\"`) {
		return "", false
	}
	var said string
	if json.Unmarshal([]byte(text[p.from-1:p.end]), &said) != nil {
		return "", false
	}
	clean := hideWithin(said)
	if clean == said {
		return "", false
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(clean) != nil {
		return redactedValue, true
	}
	return strings.TrimSuffix(out.String(), "\n"), true
}

// cut is a piece of a text, text[from:to], and what takes its place.
type cut struct {
	from, to int
	with     string
}

// applyCuts is text with the cuts made; one that begins within another is part of it.
func applyCuts(text string, cuts []cut) string {
	if len(cuts) == 0 {
		return text
	}
	slices.SortFunc(cuts, func(a, b cut) int { return cmp.Compare(a.from, b.from) })
	var out strings.Builder
	done := 0
	for _, c := range cuts {
		if c.from < done {
			continue
		}
		out.WriteString(text[done:c.from])
		out.WriteString(c.with)
		done = c.to
	}
	out.WriteString(text[done:])
	return out.String()
}

// object is what [hideNamed] knows of an object that it is within: whether its name is that of a credential, and where its
// value stands.
type object struct {
	named    bool
	from, to int
}

// hideNamed is the document with each value that only the structure tells to be a credential replaced: no pattern knows
// them. An empty list or object holds nothing and stays. The document can be cut short.
func hideNamed(text string) string {
	var (
		cuts []cut
		open []object
	)
	for i := 0; i < len(text); {
		switch text[i] {
		case '{':
			open = append(open, object{named: false, from: 0, to: 0})
		case '}':
			if len(open) > 0 {
				cuts = open[len(open)-1].closed(cuts)
				open = open[:len(open)-1]
			}
		}
		written := partAt(text, i)
		i = written.end
		if !written.isString {
			continue
		}
		var within *object
		if len(open) > 0 {
			within = &open[len(open)-1]
		}
		cuts, i = hideString(text, written, within, cuts)
	}
	// What a cut document left open.
	for _, o := range open {
		cuts = o.closed(cuts)
	}
	return applyCuts(text, cuts)
}

// hideString reads one string of a document, the name of a member of within or a value, adds what it tells to hide to the
// cuts, and returns them with the place to read on from.
func hideString(text string, written part, within *object, cuts []cut) ([]cut, int) {
	colon := skipSpace(text, written.end)
	if colon >= len(text) || text[colon] != ':' {
		if with, ok := hideInString(text, written); ok {
			cuts = append(cuts, cut{from: written.from - 1, to: written.end, with: with})
		}
		return cuts, written.end
	}
	value := skipSpace(text, colon+1)
	if value >= len(text) {
		return cuts, value
	}
	name := text[written.from:written.to]
	if (text[value] == '{' || text[value] == '[') && SensitiveKey(name) {
		if end := closing(text, value); skipSpace(text, value+1) != end-1 {
			return append(cuts, cut{from: value, to: end, with: redactedValue}), end
		}
	}
	if within != nil {
		within.member(text, name, value)
	}
	return cuts, written.end
}

// member reads one member of the object, whose value begins at text[value].
func (o *object) member(text, name string, value int) {
	switch {
	case strings.EqualFold(name, "name") || strings.EqualFold(name, "key"):
		if said := partAt(text, value); said.isString && SensitiveKey(text[said.from:min(said.to, len(text))]) {
			o.named = true
		}
	case strings.EqualFold(name, "value"):
		var end int
		if text[value] == '{' || text[value] == '[' {
			end = closing(text, value)
		} else {
			end = min(partAt(text, value).end, len(text))
		}
		if said := text[value:end]; said != `""` && said != "null" {
			o.from, o.to = value, end
		}
	}
}

// closed adds what an object that ends holds to hide to the cuts.
func (o *object) closed(cuts []cut) []cut {
	if o.named && o.to > o.from {
		cuts = append(cuts, cut{from: o.from, to: o.to, with: redactedValue})
	}
	return cuts
}

package devdiag

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

// A line of a log is often a document of JSON, and stays one: what the patterns find is replaced within its strings, never
// across the end of one, and a value that is no string is replaced by a string.

// redactedValue is what stands for a value of a document that is no string, and for a document that is not kept.
const redactedValue = `"` + redacted + `"`

// isDocument says whether text is an object or a list of JSON.
func isDocument(text string) bool {
	for i := range len(text) {
		switch text[i] {
		case ' ', '\t', '\r', '\n':
			continue
		case '{', '[':
			return json.Valid([]byte(text))
		}
		return false
	}
	return false
}

// redactDocument is [Redact] for a document. It reads the result again until it holds nothing more, as [redactMisread] does.
func redactDocument(text string) string {
	text = hideNamed(text)
	for range rounds {
		spans, _, complete := Spans(text, readLimit(text))
		if !complete {
			return redactedValue
		}
		next := hideInDocument(text, spans)
		if next == text {
			return text
		}
		text = next
	}
	return redactedValue
}

// hideNamed is the document with each list and object under the name of a credential replaced: no pattern knows what is in
// them. An empty one holds nothing and stays.
func hideNamed(text string) string {
	var out strings.Builder
	done := 0
	for i := 0; i < len(text); {
		key := partAt(text, i)
		i = key.end
		if !key.isString {
			continue
		}
		colon := skipSpace(text, i)
		if colon == len(text) || text[colon] != ':' {
			continue
		}
		value := skipSpace(text, colon+1)
		if value == len(text) || text[value] != '{' && text[value] != '[' || !SensitiveKey(text[key.from:key.to]) {
			continue
		}
		if i = closing(text, value); skipSpace(text, value+1) == i-1 {
			continue
		}
		out.WriteString(text[done:value])
		out.WriteString(redactedValue)
		done = i
	}
	if done == 0 {
		return text
	}
	out.WriteString(text[done:])
	return out.String()
}

// closing is where the list or the object of the document that opens at i ends.
func closing(text string, i int) int {
	depth := 0
	for i < len(text) {
		switch text[i] {
		case '{', '[':
			depth++
		case '}', ']':
			if depth--; depth == 0 {
				return i + 1
			}
		}
		i = partAt(text, i).end
	}
	return len(text)
}

// skipSpace is the first byte of text at or after i that is not white space of JSON.
func skipSpace(text string, i int) int {
	for i < len(text) && strings.IndexByte(" \t\r\n", text[i]) >= 0 {
		i++
	}
	return i
}

// hideInDocument is the document text with what the spans cover replaced, as far as it is within a string or a value.
func hideInDocument(text string, spans []Span) string {
	if len(spans) == 0 {
		return text
	}
	spans = joined(spans)
	var out strings.Builder
	done, next := 0, 0
	for i := 0; i < len(text) && next < len(spans); {
		part := partAt(text, i)
		i = part.end
		for next < len(spans) && spans[next].To < part.from {
			next++
		}
		for k := next; k < len(spans) && spans[k].Secret <= part.to; k++ {
			begin, end, with := part.hides(text, spans[k])
			if with != "" && begin >= done {
				out.WriteString(text[done:begin])
				out.WriteString(with)
				done = end
			}
		}
	}
	if done == 0 {
		return text
	}
	out.WriteString(text[done:])
	return out.String()
}

// joined is the spans in their order with those that overlap or touch as one.
func joined(spans []Span) []Span {
	slices.SortFunc(spans, func(a, b Span) int { return cmp.Compare(a.Secret, b.Secret) })
	out := spans[:1]
	for _, s := range spans[1:] {
		if last := &out[len(out)-1]; s.Secret <= last.To {
			last.To = max(last.To, s.To)
			continue
		}
		out = append(out, s)
	}
	return out
}

// part is a piece of a document: the content of a string, a value that is no string, or a mark of the document, which is
// empty. It stands in text[from:to], and end is where the next part begins.
type part struct {
	from, to, end int
	isString      bool
}

// partAt is the part of the document text that begins at i.
func partAt(text string, i int) part {
	const marks = " \t\r\n{}[]:,"
	switch {
	case text[i] == '"':
		to := i + 1
		for to < len(text) && text[to] != '"' {
			to += characterSize(text[to:])
		}
		return part{from: i + 1, to: to, end: to + 1, isString: true}
	case strings.IndexByte(marks, text[i]) >= 0:
		return part{from: i + 1, to: i + 1, end: i + 1, isString: false}
	}
	to := i
	for to < len(text) && text[to] != '"' && strings.IndexByte(marks, text[to]) < 0 {
		to++
	}
	return part{from: i, to: to, end: to, isString: false}
}

// hides is what of the part a span has replaced, and with what, which is "" for nothing.
func (p part) hides(text string, s Span) (int, int, string) {
	begin, end := max(s.Secret, p.from), min(s.To, p.to)
	switch {
	// An empty span marks a value that is empty, as Redact marks it.
	case p.isString && (begin < end || s.Secret == s.To && begin == end):
		// No character and no escape is parted: what is left of the string is one still.
		begin = unitStart(text, p.from, begin)
		if start := unitStart(text, p.from, end); start < end {
			end = start + characterSize(text[start:])
		}
		return begin, min(end, p.to), redacted
	case !p.isString && begin < end:
		return p.from, p.to, redactedValue
	}
	return 0, 0, ""
}

// characterSize is how many bytes of a string the character or the escape at the start of text takes.
func characterSize(text string) int {
	const short, long = 2, 6 // \n and \u0020
	switch {
	case strings.HasPrefix(text, `\u`):
		return min(long, len(text))
	case text[0] == '\\':
		return min(short, len(text))
	}
	_, size := utf8.DecodeRuneInString(text)
	return size
}

// unitStart is where the character or the escape that holds text[at] begins, in the string whose content begins at from.
func unitStart(text string, from, at int) int {
	for at > from && at < len(text) && !utf8.RuneStart(text[at]) {
		at--
	}
	const before = 5 // the longest escape is six bytes
	for i := at - 1; i >= from && i >= at-before; i-- {
		if text[i] != '\\' {
			continue
		}
		// A backslash begins an escape where an even number of backslashes stands before it.
		n := 0
		for i-n > from && text[i-n-1] == '\\' {
			n++
		}
		if n%2 == 0 {
			if i+characterSize(text[i:]) > at {
				return i
			}
			return at
		}
	}
	return at
}

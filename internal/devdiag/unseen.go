package devdiag

import (
	"bytes"
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A control character, a character of no width or a mark of direction is not seen where a text is shown, and a space of
// Unicode reads as a space. The patterns read bytes: one such character inside the word "Bearer", inside a token or in the
// place of the space between them hides a credential from them. A text that holds one is therefore read twice, as it is
// written and as it is shown, and what either reading finds is replaced.

// unseen says whether r is not seen where a text is shown, or moves other text.
func unseen(r rune) bool {
	switch r {
	case ' ', '\n', '\t', '\r':
		return false
	}
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point)
}

// misread says whether the patterns can read text otherwise than a person does.
func misread(text string) bool {
	for i := 0; i < len(text); i++ {
		c := text[i]
		// Printable ASCII first, told by one comparison: it is nearly all of every log line.
		if c-' ' < 0x7f-' ' || c == '\n' || c == '\t' || c == '\r' {
			continue
		}
		if c < utf8.RuneSelf {
			return true
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if unseen(r) || unicode.IsSpace(r) {
			return true
		}
		i += size - 1
	}
	return false
}

const bearerWord = "bearer"

// besideBearer says whether the word "bearer" ends what is shown so far or begins what follows.
func besideBearer(before []byte, after string) bool {
	return hasPrefixFold(after, bearerWord) ||
		len(before) >= len(bearerWord) && bytes.EqualFold(before[len(before)-len(bearerWord):], []byte(bearerWord))
}

// shownText is text as a person reads it: without what is not seen and with every space as a space, and where each of its
// bytes stands in text, with len(text) for its end. What is not seen beside the word "bearer" parts it from what stands
// there, and is a space.
func shownText(text string) (string, []int) {
	out := make([]byte, 0, len(text))
	at := make([]int, 0, len(text)+1)
	dropped := -1 // where the first thing that was left out since the last byte of out stands
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		space := r != '\n' && r != '\t' && r != '\r' && unicode.IsSpace(r)
		if !space && unseen(r) {
			if r == esc {
				size = EscapeEnd(text, i) - i
			}
			if dropped < 0 {
				dropped = i
			}
			i += size
			continue
		}
		if dropped >= 0 && besideBearer(out, text[i:]) {
			out, at = append(out, ' '), append(at, dropped)
		}
		dropped = -1
		if space {
			out, at = append(out, ' '), append(at, i)
		} else {
			for j := range size {
				out, at = append(out, text[i+j]), append(at, i+j)
			}
		}
		i += size
	}
	return string(out), append(at, len(text))
}

// shownSpans is what the patterns find in text as it is shown, at the places where it stands in text.
func shownSpans(text string, limit int) ([]Span, int, bool) {
	shown, at := shownText(text)
	spans, again, complete := patternSpans(shown, limit)
	for i, s := range spans {
		from, secret, to := at[s.From], at[s.Secret], at[s.Secret]
		if s.To > s.Secret {
			// The last byte of what matched, not the first after it: what was left out behind it is not part of it.
			to = at[s.To-1] + 1
		}
		spans[i] = Span{From: from, Secret: secret, To: to}
	}
	return spans, again, complete
}

// redactMisread is [Redact] for a text that the patterns can read otherwise than a person does. It is what [Redact] makes
// of any text, unless the text as it is shown holds more.
func redactMisread(text string) string {
	// Past this many bytes read a second time the text was made to be expensive, and none of it is kept.
	const perByte, atLeast = 16, 4096
	limit := perByte*len(text) + atLeast
	shown, again, complete := shownSpans(text, limit)
	if !complete {
		return redacted
	}
	written, _, complete := patternSpans(text, limit-again)
	if !complete {
		return redacted
	}
	covered := func(s Span) bool {
		return slices.ContainsFunc(written, func(w Span) bool { return w.Secret <= s.Secret && s.To <= w.To })
	}
	if !slices.ContainsFunc(shown, func(s Span) bool { return !covered(s) }) {
		return redactWritten(text)
	}
	return hideSpans(text, append(written, shown...))
}

// hideSpans is text with the credential of every span replaced, those that overlap as one.
func hideSpans(text string, spans []Span) string {
	slices.SortFunc(spans, func(a, b Span) int { return cmp.Compare(a.Secret, b.Secret) })
	var b strings.Builder
	done := 0
	for i := 0; i < len(spans); {
		from, to := spans[i].Secret, spans[i].To
		for i++; i < len(spans) && spans[i].Secret <= to; i++ {
			to = max(to, spans[i].To)
		}
		b.WriteString(text[done:from])
		b.WriteString(redacted)
		done = to
	}
	b.WriteString(text[done:])
	return b.String()
}

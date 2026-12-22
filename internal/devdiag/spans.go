package devdiag

import "regexp"

// Span is a credential that a pattern of [Redact] finds in a text: what matched begins at From, and the credential stands
// from Secret up to To.
type Span struct{ From, Secret, To int }

// Spans returns what the patterns of [Redact] find in text, each pattern over the text as it is given and not as another
// left it, with the matches of one pattern that begin within one another: "Bearer token: x" holds two credentials, and
// replacing the first leaves nothing that names the second. A caller replaces the union of what is found.
//
// It also returns how many bytes were looked at a second time to find matches that begin within others. Past limit of them
// it stops, and the last result is false: what is returned is not all there is.
func Spans(text string, limit int) ([]Span, int, bool) {
	if !couldCarryCredential(text) {
		return nil, 0, true
	}
	// The patterns of redactPatterns; after is how many bytes of a match follow the credential.
	patterns := [...]struct {
		pattern *regexp.Regexp
		after   int
	}{
		{urlUserinfo, len("@")}, {urlQuery, 0}, {bearer, 0}, {keyQuotedDouble, 0}, {keyQuotedSingle, 0}, {keyValue, 0}, {tokenShape, 0},
	}
	var spans []Span
	rescanned := 0
	for _, p := range patterns {
		for at := 0; at < len(text); {
			loc := p.pattern.FindStringSubmatchIndex(text[at:])
			if loc == nil {
				break
			}
			span := Span{From: at + loc[0], Secret: at + loc[0], To: at + loc[1] - p.after}
			if p.pattern.NumSubexp() > 0 {
				span.Secret = at + loc[3] // after the group that is kept
			}
			spans = append(spans, span)
			next := lastName(text, span.Secret, span.To)
			if next <= span.From {
				next = max(span.To, span.From+1)
			}
			rescanned += max(0, at+loc[1]-next)
			if rescanned > limit {
				return spans, rescanned, false
			}
			at = next
		}
	}
	return spans, rescanned, true
}

// lastName is where the last word of text[from:to] that could name a credential begins, or from when there is none. A
// match that begins within a credential and reaches past it names itself by that word, so nothing before it is looked at
// again.
func lastName(text string, from, to int) int {
	for to > from && !inName(text[to-1]) {
		to--
	}
	for to > from && inName(text[to-1]) {
		to--
	}
	return to
}

// inName says whether c can stand in the name of a key.
func inName(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_' || c == '.' || c == '-'
}

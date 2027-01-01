package devdiag

import "regexp"

// Span is a credential that a pattern of [Redact] finds in a text: what matched begins at From, and the credential stands
// from Secret up to To.
type Span struct{ From, Secret, To int }

// rule is a pattern of [Redact]: what it writes for a match, how many bytes of a match follow the credential, and
// whether what follows the name can be a sentence about it.
type rule struct {
	// needs is what a text has to hold for the pattern to match: see traitsOf.
	needs   traits
	pattern *regexp.Regexp
	with    string
	after   int
	// sentences: see isSentence.
	sentences bool
}

// rules are the patterns that Redact applies, in this order, and Spans looks for. A pattern with a group keeps what the
// group matched, which precedes the credential.
func rules() [26]rule {
	const kept = "${1}" + redacted
	return [...]rule{
		{needs: hasPrivateKey, pattern: keyBlock, with: redacted, after: 0, sentences: false},
		{needs: hasUserinfo, pattern: urlUserinfo, with: kept + "@", after: len("@"), sentences: false},
		{needs: hasQuery, pattern: urlQuery, with: kept, after: 0, sentences: false},
		{needs: hasBearer, pattern: bearer, with: kept, after: 0, sentences: false},
		{needs: hasCredentialWord | hasSeparator | hasDoubleQuote, pattern: keyQuotedDouble, with: kept, after: 0, sentences: false},
		{needs: hasCredentialWord | hasSeparator | hasSingleQuote, pattern: keyQuotedSingle, with: kept, after: 0, sentences: false},
		{needs: hasCredentialWord | hasColon | hasEscapedQuote, pattern: keyEscaped, with: kept, after: 0, sentences: false},
		{needs: hasCredentialWord | hasFlag | hasDoubleQuote, pattern: flagQuoted, with: kept, after: 0, sentences: false},
		{needs: hasCredentialWord | hasValueWord, pattern: refusedValue, with: kept, after: 0, sentences: false},
		{needs: hasCookie | hasColon | hasEquals, pattern: cookies, with: kept, after: 0, sentences: false},
		{needs: hasLogin, pattern: loginPassword, with: kept, after: 0, sentences: false},
		{needs: hasLogin, pattern: basicLogin, with: kept, after: 0, sentences: false},
		{needs: hasLogin, pattern: withPassword, with: kept, after: 0, sentences: true},
		{needs: hasCurl, pattern: curlUser, with: kept, after: 0, sentences: false},
		{needs: hasCurl, pattern: curlProxy, with: kept, after: 0, sentences: false},
		{needs: hasCLI, pattern: redisPassword, with: kept, after: 0, sentences: true},
		{needs: hasCredentialWord | hasFlag, pattern: flagValue, with: kept, after: 0, sentences: true},
		{needs: hasCredentialWord | hasSeparator, pattern: keyValue, with: kept, after: 0, sentences: true},
		{needs: hasCredentialWord | hasColon, pattern: keyFor, with: kept, after: 0, sentences: true},
		{needs: hasTokenPrefix, pattern: tokenShape, with: redacted, after: 0, sentences: false},
		{needs: hasEndWordText | hasSeparator | hasDoubleQuote, pattern: endQuotedDouble, with: kept, after: 0, sentences: false},
		{needs: hasEndWordText | hasSeparator | hasSingleQuote, pattern: endQuotedSingle, with: kept, after: 0, sentences: false},
		{needs: hasEndWordText | hasColon | hasEscapedQuote, pattern: endEscaped, with: kept, after: 0, sentences: false},
		{needs: hasEndWordText | hasFlag | hasDoubleQuote, pattern: endFlagQuoted, with: kept, after: 0, sentences: false},
		{needs: hasEndWordText | hasFlag, pattern: endFlag, with: kept, after: 0, sentences: true},
		{needs: hasEndWordText | hasSeparator, pattern: endValue, with: kept, after: 0, sentences: true},
	}
}

// canMatch says whether a text with these traits can hold a match.
func (r *rule) canMatch(has traits) bool { return r.needs&^has == 0 }

// Spans returns what the patterns of [Redact] find in text, each pattern over the text as it is given and not as another
// left it, with the matches of one pattern that begin within one another: "Bearer token: x" holds two credentials, and
// replacing the first leaves nothing that names the second. A caller replaces the union of what is found.
//
// A text that holds what is not seen where it is shown is read as it is shown as well (see unseen.go), and what that finds
// stands among the spans at its place in text.
//
// It also returns how many bytes were looked at a second time to find matches that begin within others. Past limit of them
// it stops, and the last result is false: what is returned is not all there is.
func Spans(text string, limit int) ([]Span, int, bool) {
	spans, rescanned, complete := patternSpans(text, limit)
	if !complete || !misread(text) {
		return spans, rescanned, complete
	}
	shown, again, complete := shownSpans(text, limit-rescanned)
	return append(spans, shown...), rescanned + again, complete
}

// patternSpans is [Spans] of text as it is written.
func patternSpans(text string, limit int) ([]Span, int, bool) {
	has := traitsOf(text)
	if has == 0 {
		return nil, 0, true
	}
	var spans []Span
	rescanned := 0
	for _, p := range rules() {
		if !p.canMatch(has) {
			continue
		}
		var complete bool
		spans, rescanned, complete = p.spans(text, spans, rescanned, limit)
		if !complete {
			return spans, rescanned, false
		}
	}
	return spans, rescanned, true
}

// spans adds what one pattern finds in text to spans (see [Spans]).
func (r *rule) spans(text string, spans []Span, rescanned, limit int) ([]Span, int, bool) {
	for at := 0; at < len(text); {
		loc := r.pattern.FindStringSubmatchIndex(text[at:])
		if loc == nil {
			break
		}
		span := Span{From: at + loc[0], Secret: at + loc[0], To: at + loc[1] - r.after}
		if r.pattern.NumSubexp() > 0 {
			span.Secret = at + loc[3] // after the group that is kept
		}
		if r.sentences && isSentence(text[at+loc[2]:span.Secret], text[span.Secret:span.To]) {
			at = span.To
			continue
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

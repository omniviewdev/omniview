package namesearch

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	maxQueryBytes = 1024
	maxTerms      = 32
	defaultLimit  = 20
	maxLimit      = 100
)

func fold(s string) string {
	s = strings.TrimSpace(s)
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return norm.NFC.String(cases.Fold().String(norm.NFC.String(s)))
		}
	}
	return strings.ToLower(s)
}

// Tokenization uses letter/number boundaries and case transitions, but does
// not change the punctuation-preserving text used for literal matching.
func tokenize(s string) []string {
	var terms []string
	start := -1
	var previous rune
	for at, r := range s {
		if unicode.IsMark(r) && start >= 0 {
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			if start >= 0 {
				terms = append(terms, fold(s[start:at]))
				start = -1
			}
			continue
		}
		if start < 0 {
			start = at
		} else if unicode.IsUpper(r) {
			next, _ := utf8.DecodeRuneInString(s[at+utf8.RuneLen(r):])
			if unicode.IsLower(previous) || unicode.IsNumber(previous) ||
				unicode.IsUpper(previous) && unicode.IsLower(next) {
				terms = append(terms, fold(s[start:at]))
				start = at
			}
		}
		previous = r
	}
	if start >= 0 {
		terms = append(terms, fold(s[start:]))
	}
	return terms
}

type needle struct {
	literal  string
	terms    []string
	editable uint32
}

func makeNeedle(text string) (needle, bool) {
	var n needle
	n.literal, n.terms = fold(text), tokenize(text)
	if len(n.terms) > maxTerms {
		n.terms = nil
		return n, true
	}
	for at, term := range n.terms {
		if utf8.RuneCountInString(term) >= minTypoRunes && strings.ContainsFunc(term, unicode.IsLetter) {
			n.editable |= 1 << at
		}
	}
	return n, false
}

type queryPlan struct {
	primary   needle
	alternate needle
	implied   string
	filters   []facetKey
	context   facets
	allow     func(string) bool
	limit     int
	nameWords int
	valid     bool
	limited   bool
}

func compileQuery(q Query) queryPlan {
	var p queryPlan
	if len(q.Text) > maxQueryBytes {
		p.limited = true
		return p
	}
	parsed, ok := parseText(q.Text)
	if !ok || !p.setFilters(q.Filter, parsed.inline) {
		var invalid queryPlan
		return invalid
	}
	p.nameWords = parsed.nameWords

	p.allow, p.context, p.limit = q.Allow, foldContext(q.Context), defaultLimit
	if q.Limit > 0 {
		p.limit = min(q.Limit, maxLimit)
	}
	p.primary, p.limited = makeNeedle(parsed.text)
	p.valid = p.primary.literal != "" || len(p.filters) != 0 || p.allow != nil
	if len(parsed.free) > 1 && !parsed.firstQuoted {
		// A leading word can name a facet instead of being part of the name.
		var limited bool
		p.alternate, limited = makeNeedle(strings.Join(parsed.free[1:], " "))
		if p.alternate.literal != "" {
			p.implied = fold(parsed.free[0])
		}
		p.limited = p.limited || limited
	}
	return p
}

func (p *queryPlan) setFilters(filter Context, inline facets) bool {
	for f, value := range contextFields(filter) {
		if value == "" {
			continue
		}
		v := foldFacet(value)
		if v == "" {
			return false
		}
		p.filters = append(p.filters, facetKey{field(f), v})
	}
	for f, value := range inline {
		key := facetKey{field(f), value}
		if value != "" && !slices.Contains(p.filters, key) {
			p.filters = append(p.filters, key)
		}
	}
	return true
}

type parsedText struct {
	text        string
	free        []string
	inline      facets
	firstQuoted bool
	nameWords   int
}

// NameWordCount counts whitespace-separated words in the explicit name text.
// Qualifiers are excluded; punctuation inside a name does not split a word.
func NameWordCount(text string) int {
	parsed, ok := parseText(text)
	if !ok {
		return 0
	}
	return parsed.nameWords
}

func parseText(text string) (parsedText, bool) {
	var parsed parsedText
	if len(text) > maxQueryBytes || !utf8.ValidString(text) {
		return parsed, false
	}
	text = strings.TrimSpace(text)
	var extracted bool
	for rest := text; rest != ""; {
		atom, trailing := cutWord(rest)
		label, value, hasColon := strings.Cut(atom, ":")
		f, known := qualifier(label)
		switch {
		case hasColon && known:
			if strings.HasPrefix(value, `"`) {
				var ok bool
				value, trailing, ok = quoted(rest[len(label)+1:])
				if !ok {
					return parsed, false
				}
			}
			if !parsed.setFacet(f, fold(value)) {
				return parsed, false
			}
			extracted = true
		case strings.HasPrefix(atom, `"`):
			var ok bool
			trailing, ok = parsed.takeQuotedName(rest)
			if !ok {
				return parsed, false
			}
			extracted = true
		default:
			parsed.free = append(parsed.free, atom)
			parsed.nameWords++
		}
		rest = strings.TrimLeftFunc(trailing, unicode.IsSpace)
	}
	if extracted {
		text = strings.Join(parsed.free, " ")
	}
	parsed.text = text
	return parsed, true
}

func (p *parsedText) takeQuotedName(text string) (string, bool) {
	name, rest, ok := quoted(text)
	if !ok {
		return "", false
	}
	if len(p.free) == 0 {
		p.firstQuoted = true
	}
	p.free = append(p.free, name)
	for range strings.FieldsSeq(name) {
		p.nameWords++
	}
	return rest, true
}

func (p *parsedText) setFacet(f field, value string) bool {
	if value == "" || p.inline[f] != "" && p.inline[f] != value {
		return false
	}
	p.inline[f] = value
	return true
}

func cutWord(s string) (string, string) {
	if n := strings.IndexFunc(s, unicode.IsSpace); n >= 0 {
		return s[:n], s[n:]
	}
	return s, ""
}

func quoted(s string) (string, string, bool) {
	end := strings.IndexByte(s[1:], '"') + 1
	if end == 0 {
		return "", "", false
	}
	trailing := s[end+1:]
	if r, _ := utf8.DecodeRuneInString(trailing); trailing != "" && !unicode.IsSpace(r) {
		return "", "", false
	}
	return s[1:end], trailing, true
}

func qualifier(label string) (field, bool) {
	switch strings.ToLower(label) {
	case "plugin":
		return pluginField, true
	case "connection", "conn":
		return connectionField, true
	case "kind":
		return kindField, true
	case "scope", "namespace", "ns":
		return namespaceField, true
	default:
		return 0, false
	}
}

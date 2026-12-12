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
	if isASCII(s) {
		return strings.ToLower(s)
	}
	return norm.NFC.String(cases.Fold().String(norm.NFC.String(s)))
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// Tokenization uses letter/number boundaries and case transitions, but does
// not change the punctuation-preserving text used for literal matching.
func tokenize(s string) []string {
	var terms []string
	visitTerms(s, func(term string) { terms = append(terms, term) })
	return terms
}

func visitTerms(s string, visit func(string)) {
	s = norm.NFC.String(s)
	start := -1
	var previous rune
	for at, r := range s {
		if unicode.IsMark(r) && start >= 0 {
			continue
		}
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			if start >= 0 {
				visit(fold(s[start:at]))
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
				visit(fold(s[start:at]))
				start = at
			}
		}
		previous = r
	}
	if start >= 0 {
		visit(fold(s[start:]))
	}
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
	primary        needle
	alternate      needle
	implied        string
	filters        []facetKey
	context        facets
	profile        Profile
	host           HostContext
	plugin         string
	activeKind     string
	kindPriorities map[string]KindPriority
	allow          func(string) bool
	limit          int
	nameWords      int
	valid          bool
	limited        bool
}

func compileQuery(q Query) queryPlan {
	return compileQueryScoped(q, false)
}

func compileQueryScoped(q Query, scoped bool) queryPlan {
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

	p.allow, p.profile, p.limit = q.Allow, q.Profile, defaultLimit
	p.plugin = q.ExactPlugin
	if q.Profile == HostContextProfile {
		if q.HostContext.hasRoute() {
			p.host, p.activeKind = q.HostContext, q.ActiveKind
		}
		if (p.plugin != "" || p.host.hasRoute()) && len(q.KindPriorities) <= MaxKindPriorities {
			p.kindPriorities = q.KindPriorities
		}
	} else {
		p.context = foldContext(q.Context)
	}
	if q.Limit > 0 {
		p.limit = min(q.Limit, maxLimit)
	}
	p.primary, p.limited = makeNeedle(parsed.text)
	p.valid = p.primary.literal != "" || len(p.filters) != 0 || p.plugin != "" || p.allow != nil || scoped
	if parsed.leading != "" && len(parsed.leading) < len(parsed.text) {
		// A leading word can name a facet instead of being part of the name.
		var limited bool
		p.alternate, limited = makeNeedle(parsed.text[len(parsed.leading):])
		if p.alternate.literal != "" {
			p.implied = fold(parsed.leading)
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
		p.filters = append(p.filters, facetKey{field(f), foldedSpelling, v})
	}
	for f, value := range inline {
		key := facetKey{field(f), foldedSpelling, value}
		if value != "" && !slices.Contains(p.filters, key) {
			p.filters = append(p.filters, key)
		}
	}
	return true
}

type parsedText struct {
	text      string
	leading   string
	inline    facets
	nameWords int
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
	var name nameText
	for rest := text; rest != ""; {
		atom, trailing, ok := cutQueryAtom(rest)
		if !ok {
			return parsed, false
		}
		if atom.filter {
			if !parsed.setFacet(atom.field, fold(atom.value)) {
				return parsed, false
			}
			name.afterFilter = true
		} else {
			parsed.countName(atom, name.end == 0)
			name.append(text, len(text)-len(rest), len(text)-len(trailing), atom)
		}
		rest = strings.TrimLeftFunc(trailing, unicode.IsSpace)
	}
	parsed.text = name.finish(text)
	return parsed, true
}

func (p *parsedText) countName(atom queryAtom, first bool) {
	if atom.quoted {
		for range strings.FieldsSeq(atom.value) {
			p.nameWords++
		}
		return
	}
	if first {
		p.leading = atom.value
	}
	p.nameWords++
}

// nameText uses source spans for adjacent unquoted words. It builds a string
// only when the name spans more than one run or quoted value.
type nameText struct {
	prefix      strings.Builder
	start, end  int
	quoted      string
	afterFilter bool
}

func (n *nameText) append(text string, start, end int, atom queryAtom) {
	if !atom.quoted && !n.afterFilter && n.start != n.end {
		n.end = end
		return
	}
	if n.end != 0 {
		n.prefix.WriteString(n.tail(text))
		if n.afterFilter {
			n.prefix.WriteByte(' ')
		} else {
			n.prefix.WriteString(text[n.end:start])
		}
	}
	n.start, n.end = start, end
	n.afterFilter = false
	if atom.quoted {
		n.start = end
		n.quoted = atom.value
	}
}

func (n *nameText) tail(text string) string {
	if n.start == n.end {
		return n.quoted
	}
	return text[n.start:n.end]
}

func (n *nameText) finish(text string) string {
	tail := n.tail(text)
	if n.prefix.Len() == 0 {
		return tail
	}
	n.prefix.WriteString(tail)
	return n.prefix.String()
}

type queryAtom struct {
	value  string
	field  field
	filter bool
	quoted bool
}

func cutQueryAtom(text string) (queryAtom, string, bool) {
	word, trailing := cutWord(text)
	var atom queryAtom
	atom.value = word
	if label, value, hasColon := strings.Cut(word, ":"); hasColon {
		if f, known := qualifier(label); known {
			atom.value, atom.field, atom.filter = value, f, true
			text = text[len(label)+1:]
		}
	}
	atom.quoted = strings.HasPrefix(atom.value, `"`)
	if !atom.quoted {
		return atom, trailing, true
	}
	var ok bool
	atom.value, trailing, ok = quoted(text)
	return atom, trailing, ok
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

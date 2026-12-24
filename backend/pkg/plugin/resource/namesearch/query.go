package namesearch

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/querylex"
	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

const (
	maxQueryBytes = 1024
	maxTerms      = 32
	defaultLimit  = 20
	maxLimit      = 100
)

// Tokenization uses letter/number boundaries and case transitions, but does
// not change the punctuation-preserving text used for literal matching.
func tokenize(s string) []string {
	var terms []string
	textfold.VisitTerms(s, func(term string) { terms = append(terms, term) })
	return terms
}

type needle struct {
	literal  string
	terms    []string
	editable uint32
}

func makeNeedle(text string) (needle, bool) {
	var n needle
	n.literal, n.terms = textfold.Fold(text), tokenize(text)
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
			p.implied = textfold.Fold(parsed.leading)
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
	// keyedField is the field of the last key that was accepted, so that a label is resolved once.
	var keyedField field
	keyed := func(label string) bool {
		var ok bool
		keyedField, ok = qualifier(label)
		return ok
	}
	for rest := text; rest != ""; {
		atom, trailing, ok := querylex.Next(rest, keyed, false)
		if !ok {
			return parsed, false
		}
		if atom.Key != "" {
			if !parsed.setFacet(keyedField, textfold.Fold(atom.Value)) {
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

func (p *parsedText) countName(atom querylex.Atom, first bool) {
	if atom.Quoted {
		for range strings.FieldsSeq(atom.Value) {
			p.nameWords++
		}
		return
	}
	if first {
		p.leading = atom.Value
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

func (n *nameText) append(text string, start, end int, atom querylex.Atom) {
	if !atom.Quoted && !n.afterFilter && n.start != n.end {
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
	if atom.Quoted {
		n.start = end
		n.quoted = atom.Value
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

func (p *parsedText) setFacet(f field, value string) bool {
	if value == "" || p.inline[f] != "" && p.inline[f] != value {
		return false
	}
	p.inline[f] = value
	return true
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

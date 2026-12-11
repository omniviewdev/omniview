package namesearch

// CandidateDocument projects the text and facets used by candidate retrieval.
// An empty Literal means the input is not an indexable document.
type CandidateDocument struct {
	Literal string
	Terms   []string
	Context Context
	Aliases Context

	id             string
	stableKey      string
	signals        Signals
	length         int
	rawRoute       *HostContext
	navigationKind string
}

// CandidateFilter is a normalized hard filter. Field is plugin, connection,
// kind, or namespace. The document can satisfy it via a facet or its alias.
type CandidateFilter struct {
	Field string
	Value string
}

// CandidateQuery describes the primary and implicit-context interpretations
// for alternate candidate engines. Bit n in Editable or AlternateEditable
// marks term n as eligible for a single edit. Use Select to verify and rank
// candidates, not approximate analyzer scores.
type CandidateQuery struct {
	Literal           string
	Implied           string
	Alternate         string
	Terms             []string
	AlternateTerms    []string
	Editable          uint32
	AlternateEditable uint32
	Filters           []CandidateFilter
	Valid             bool
	Limited           bool
}

func AnalyzeDocument(d Document) CandidateDocument {
	e, _ := prepare(d, nil)
	candidate := CandidateDocument{
		Literal:        e.name,
		Terms:          e.terms,
		Context:        publicContext(e.primary),
		Aliases:        publicContext(e.aliases),
		id:             e.id,
		stableKey:      e.stableKey,
		signals:        e.signals,
		length:         e.length,
		rawRoute:       nil,
		navigationKind: e.navigationKind,
	}
	if raw := documentHostContext(&d); e.id != "" && raw != e.foldedHostContext() {
		candidate.rawRoute = &raw
	}
	return candidate
}

func publicContext(f facets) Context {
	return Context{
		Plugin:     f[pluginField],
		Connection: f[connectionField],
		Kind:       f[kindField],
		Namespace:  f[namespaceField],
	}
}

func (d *CandidateDocument) entry() entry {
	var e entry
	e.id, e.stableKey, e.signals, e.length = d.id, d.stableKey, d.signals, d.length
	e.name, e.terms = d.Literal, d.Terms
	e.primary, e.aliases = contextFields(d.Context), contextFields(d.Aliases)
	e.navigationKind = d.navigationKind
	return e
}

func (d *CandidateDocument) hostContext(e *entry) HostContext {
	if d.rawRoute != nil {
		return *d.rawRoute
	}
	return e.foldedHostContext()
}

func AnalyzeQuery(q Query) CandidateQuery {
	p := compileQuery(q)
	names := [fieldCount]string{"plugin", "connection", "kind", "namespace"}
	var filters []CandidateFilter
	if len(p.filters) != 0 {
		filters = make([]CandidateFilter, len(p.filters))
		for i, filter := range p.filters {
			filters[i] = CandidateFilter{Field: names[filter.field], Value: filter.value}
		}
	}
	return CandidateQuery{
		Literal:           p.primary.literal,
		Implied:           p.implied,
		Alternate:         p.alternate.literal,
		Terms:             p.primary.terms,
		AlternateTerms:    p.alternate.terms,
		Editable:          p.primary.editable,
		AlternateEditable: p.alternate.editable,
		Filters:           filters,
		Valid:             p.valid,
		Limited:           p.limited,
	}
}

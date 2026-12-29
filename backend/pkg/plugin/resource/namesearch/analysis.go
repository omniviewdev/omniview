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

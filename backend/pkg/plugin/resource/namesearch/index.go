// Package namesearch searches observed resource names. Callers own retention,
// identity, and access control; the index does not contain resource bodies.
package namesearch

import (
	"context"
	"math"
	"slices"
	"sync"
	"unicode/utf8"
)

// Context contains optional name-search facets. Values are matched exactly
// after case folding. Empty values carry no preference or filter.
type Context struct {
	Plugin     string
	Connection string
	Kind       string
	Namespace  string
}

// Signals break ties within a text-match tier. UpdatedAt is a caller-supplied
// timestamp using one consistent unit; larger values are more recent.
type Signals struct {
	Usage     uint32
	UpdatedAt int64
}

// Document contains only data safe to search. ID is an opaque caller-owned
// identifier, not a display name or proof that the resource can be opened.
// StableKey orders otherwise equivalent hits independently of a transient ID.
// It is opaque and is never matched as text. It defaults to ID.
type Document struct {
	ID         string
	StableKey  string
	Name       string
	Plugin     string
	Connection string
	Kind       string
	Namespace  string
	Aliases    Context
	Signals    Signals
}

// Query applies inline qualifiers, then orders matches. Context is a ranking
// preference. Filter is an additional hard filter. Allow can enforce caller
// policy on opaque IDs; it must not reenter the index during a search.
type Query struct {
	Text    string
	Limit   int
	Context Context
	Filter  Context
	Allow   func(id string) bool
}

// Tier identifies the strongest textual evidence for a hit.
type Tier string

const (
	Exact       Tier = "exact"
	NamePrefix  Tier = "prefix"
	TokenPhrase Tier = "phrase"
	AllTokens   Tier = "tokens"
	Substring   Tier = "substring"
	Typo        Tier = "typo"
	ContextOnly Tier = "context"
)

// Hit identifies an indexed document. Compare preserves the index's order
// when combining hits from independent partitions.
type Hit struct {
	ID   string
	Tier Tier
	rank ranking
}

// Result holds ordered hits and the number of eligible documents scored.
// Limited means a work bound or cancellation prevented a complete search;
// the ordinary top-K result limit is not a work bound.
// NameWordCount counts explicit name words, excluding structured qualifiers.
type Result struct {
	Hits          []Hit
	Limited       bool
	Examined      int
	NameWordCount int
}

func emptyResult(limited bool, nameWords int) Result {
	return Result{Hits: nil, Limited: limited, Examined: 0, NameWordCount: nameWords}
}

const maxNameBytes = 1024

type field uint8

const (
	pluginField field = iota
	connectionField
	kindField
	namespaceField
	fieldCount
)

type facets [fieldCount]string

func foldContext(c Context) facets {
	f := contextFields(c)
	for at, value := range f {
		f[at] = foldFacet(value)
	}
	return f
}

func contextFields(c Context) facets {
	return facets{c.Plugin, c.Connection, c.Kind, c.Namespace}
}

func foldFacet(s string) string {
	if len(s) > maxNameBytes || !utf8.ValidString(s) {
		return ""
	}
	return fold(s)
}

type facetKey struct {
	field field
	value string
}

type entry struct {
	id         string
	stableKey  string
	sourceName string
	name       string
	terms      []string
	primary    facets
	aliases    facets
	signals    Signals
	length     int
}

func prepare(d Document, previous *entry) (entry, bool) {
	var invalid entry
	if d.ID == "" || len(d.Name) > maxNameBytes {
		return invalid, false
	}
	var name string
	var terms []string
	var length int
	if previous != nil && previous.sourceName == d.Name {
		name, terms, length = previous.name, previous.terms, previous.length
	} else {
		if !utf8.ValidString(d.Name) {
			return invalid, false
		}
		name = fold(d.Name)
		if name == "" || len(name) > maxNameBytes {
			return invalid, false
		}
		terms = tokenize(d.Name)
		length = utf8.RuneCountInString(name)
	}

	e := entry{
		id:         d.ID,
		stableKey:  d.StableKey,
		sourceName: d.Name,
		name:       name,
		terms:      terms,
		length:     length,
		primary:    foldContext(Context{d.Plugin, d.Connection, d.Kind, d.Namespace}),
		aliases:    foldContext(d.Aliases),
		signals:    d.Signals,
	}
	if e.stableKey == "" {
		e.stableKey = d.ID
	}
	for f := range e.aliases {
		if e.aliases[f] == e.primary[f] {
			e.aliases[f] = ""
		}
	}
	return e, true
}

func (e *entry) has(f field, value string) bool {
	return e.primary[f] == value || e.aliases[f] == value
}

func (e *entry) hasFacet(value string) bool {
	return slices.Contains(e.primary[:], value) || slices.Contains(e.aliases[:], value)
}

// Index is a concurrency-safe, in-memory search index. Create it with New.
type Index struct {
	mu      sync.RWMutex
	byID    map[string]uint32
	entries []entry
	ranks   []rankBlock
	free    []uint32
	names   radix
	terms   radix
	grams   map[uint64]*posting
	facets  map[facetKey]*posting
}

func New() *Index {
	i := new(Index)
	i.byID = make(map[string]uint32)
	i.grams = make(map[uint64]*posting)
	i.facets = make(map[facetKey]*posting)
	return i
}

// Upsert inserts or replaces the document under its ID. It returns false for
// an empty ID, an unindexable name or a full index. A rejected replacement
// removes old text for that ID rather than leaving a stale match.
func (i *Index) Upsert(d Document) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	n, exists := i.byID[d.ID]
	var old *entry
	if exists {
		old = &i.entries[n]
	}
	e, ok := prepare(d, old)
	if !ok {
		if exists {
			i.remove(n)
		}
		return false
	}
	if exists {
		i.replace(n, old, &e)
		return true
	}
	return i.insert(&e)
}

func (i *Index) replace(n uint32, old, e *entry) {
	if old.name != e.name {
		i.changeName(n, old.name, false)
		i.changeName(n, e.name, true)
	}
	if !slices.Equal(old.terms, e.terms) {
		i.changeTerms(n, old.terms, false)
		i.changeTerms(n, e.terms, true)
	} else {
		e.terms = old.terms
	}
	if old.primary != e.primary || old.aliases != e.aliases {
		i.changeFacets(n, old, false)
		i.changeFacets(n, e, true)
	}
	if compareEntries(old, e) == 0 {
		*old = *e
		return
	}
	i.removeRank(n)
	*old = *e
	i.addRank(n)
}

func (i *Index) insert(e *entry) bool {
	var n uint32
	if last := len(i.free) - 1; last >= 0 {
		n = i.free[last]
		i.free = i.free[:last]
		i.entries[n] = *e
	} else {
		next := uint64(len(i.entries))
		if next > math.MaxUint32 {
			return false
		}
		n = uint32(next)
		i.entries = append(i.entries, *e)
	}
	i.byID[e.id] = n
	i.addRank(n)
	i.changeName(n, e.name, true)
	i.changeTerms(n, e.terms, true)
	i.changeFacets(n, e, true)
	return true
}

// Remove deletes one observed document, if present.
func (i *Index) Remove(id string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	n, ok := i.byID[id]
	if !ok {
		return
	}
	i.remove(n)
}

func (i *Index) remove(n uint32) {
	e := &i.entries[n]
	i.changeName(n, e.name, false)
	i.changeTerms(n, e.terms, false)
	i.changeFacets(n, e, false)
	delete(i.byID, e.id)
	i.removeRank(n)
	clear(i.entries[n : n+1])
	i.free = append(i.free, n)
}

func (i *Index) changeName(id uint32, name string, add bool) {
	i.names.change(name, id, add)
	for g := range grams(name, 1, trigramWidth) {
		changePosting(i.grams, g, id, add)
	}
}

func (i *Index) changeTerms(id uint32, terms []string, add bool) {
	// Withdraw all old terms before inserting any replacements. A slot can
	// appear under several terms in the same prefix's union.
	for _, t := range terms {
		i.terms.change(t, id, add)
	}
}

func (i *Index) changeFacets(id uint32, e *entry, add bool) {
	for f := range e.primary {
		if v := e.primary[f]; v != "" {
			changePosting(i.facets, facetKey{field(f), v}, id, add)
		}
		if v := e.aliases[f]; v != "" {
			changePosting(i.facets, facetKey{field(f), v}, id, add)
		}
	}
}

func changePosting[K comparable](m map[K]*posting, key K, id uint32, add bool) {
	p := m[key]
	if add {
		if p == nil {
			p = new(posting)
			m[key] = p
		}
		p.add(id)
	} else if p != nil {
		p.remove(id)
		if p.size() == 0 {
			delete(m, key)
		}
	}
}

func (i *Index) Search(q Query) Result {
	return i.SearchContext(context.Background(), q)
}

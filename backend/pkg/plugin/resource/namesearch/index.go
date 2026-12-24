// Package namesearch searches observed resource names. Callers own retention,
// identity, and access control; the index does not contain resource bodies.
package namesearch

import (
	"context"
	"math"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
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
	ID             string
	StableKey      string
	Name           string
	Plugin         string
	Connection     string
	Kind           string
	Namespace      string
	Aliases        Context
	Signals        Signals
	NavigationKind string // Opaque native type identity, never matched as text or by alias.
}

// KindPriority breaks ties between resource kinds, never between text tiers.
// The zero value is neutral.
type KindPriority int8

const (
	LowKindPriority  KindPriority = -1
	HighKindPriority KindPriority = 1

	MaxKindPriorities = 64
)

// Profile selects the tie-breaking rules after text-match quality.
type Profile uint8

const (
	// BaselineProfile uses the folded Context and document Signals.
	BaselineProfile Profile = iota
	// HostContextProfile uses exact route, scope and kind hints, without Signals.
	HostContextProfile
)

// HostContext is an optional, byte-exact ranking preference. Plugin and
// Connection must both be set to prefer their route. Scope matches a
// document's Namespace only within that route. Aliases never match.
type HostContext struct {
	Plugin     string
	Connection string
	Scope      string
}

// Query applies inline qualifiers and Filter as hard filters, then ranks
// matches by Profile. Only the selected profile's preference is used.
// Allow can enforce caller policy; it must not reenter the index.
type Query struct {
	Text        string
	Limit       int
	Context     Context
	Filter      Context
	Allow       func(id string) bool
	Profile     Profile
	HostContext HostContext
	// ExactPlugin is a byte-exact hard filter. It also scopes kind priorities
	// when set. Without it, priorities apply only on the exact HostContext route.
	ExactPlugin    string
	ActiveKind     string // NavigationKind on the exact HostContext route.
	KindPriorities map[string]KindPriority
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
	return textfold.Fold(s)
}

func foldDocumentFacets(d *Document) (facets, facets) {
	primary := foldContext(Context{d.Plugin, d.Connection, d.Kind, d.Namespace})
	aliases := foldContext(d.Aliases)
	for f := range aliases {
		if aliases[f] == primary[f] {
			aliases[f] = ""
		}
	}
	return primary, aliases
}

type facetSpelling uint8

const (
	foldedSpelling facetSpelling = iota
	exactSpelling
	otherSpelling
)

type facetKey struct {
	field    field
	spelling facetSpelling
	value    string
}

type entry struct {
	id             string
	stableKey      string
	sourceName     string
	name           string
	terms          []string
	primary        facets
	aliases        facets
	signals        Signals
	length         int
	navigationKind string
}

// CanIndexName reports whether the engine can retain this display name.
func CanIndexName(name string) bool {
	_, ok := normalizedName(name)
	return ok
}

func normalizedName(name string) (string, bool) {
	if len(name) > maxNameBytes || !utf8.ValidString(name) {
		return "", false
	}
	name = textfold.Fold(name)
	return name, name != "" && len(name) <= maxNameBytes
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
		var ok bool
		name, ok = normalizedName(d.Name)
		if !ok {
			return invalid, false
		}
		terms = tokenize(d.Name)
		length = utf8.RuneCountInString(name)
	}

	primary, aliases := foldDocumentFacets(&d)
	e := entry{
		id:             d.ID,
		stableKey:      d.StableKey,
		sourceName:     d.Name,
		name:           name,
		terms:          terms,
		length:         length,
		primary:        primary,
		aliases:        aliases,
		signals:        d.Signals,
		navigationKind: d.NavigationKind,
	}
	if e.stableKey == "" {
		e.stableKey = d.ID
	}
	return e, true
}

func documentHostContext(d *Document) HostContext {
	return HostContext{Plugin: d.Plugin, Connection: d.Connection, Scope: d.Namespace}
}

func (e *entry) foldedHostContext() HostContext {
	return HostContext{Plugin: e.primary[pluginField], Connection: e.primary[connectionField], Scope: e.primary[namespaceField]}
}

func (e *entry) has(f field, value string) bool {
	return e.primary[f] == value || e.aliases[f] == value
}

func (e *entry) hasFacet(value string) bool {
	return slices.Contains(e.primary[:], value) || slices.Contains(e.aliases[:], value)
}

// Index is a concurrency-safe, in-memory search index. Create it with New.
type Index struct {
	mu              sync.RWMutex
	byID            map[string]uint32
	entries         []entry
	ranks           []rankBlock
	free            []uint32
	names           radix
	terms           radix
	grams           map[uint64]*posting
	facets          map[facetKey]*posting
	navigationKinds map[string]*posting
	// Canonical primary values already store the exact spelling. Keep the
	// original route values only for slots where folding changed them.
	routeSpellings map[uint32]HostContext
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
	route := documentHostContext(&d)
	if exists {
		i.replace(n, old, &e, route)
		return true
	}
	return i.insert(&e, route)
}

func (i *Index) replace(n uint32, old, e *entry, route HostContext) {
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
	if previousRoute := i.hostContext(n, old); old.primary != e.primary || old.aliases != e.aliases || previousRoute != route {
		i.changeFacets(n, old, previousRoute, false)
		i.changeFacets(n, e, route, true)
	}
	if old.navigationKind != e.navigationKind {
		i.changeNavigationKind(n, old.navigationKind, false)
		i.changeNavigationKind(n, e.navigationKind, true)
	}
	if compareEntries(old, e, BaselineProfile) == 0 {
		*old = *e
		return
	}
	i.removeRank(n)
	*old = *e
	i.addRank(n)
}

func (i *Index) insert(e *entry, route HostContext) bool {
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
	i.changeFacets(n, e, route, true)
	i.changeNavigationKind(n, e.navigationKind, true)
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
	i.changeFacets(n, e, i.hostContext(n, e), false)
	i.changeNavigationKind(n, e.navigationKind, false)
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

func (i *Index) changeFacets(id uint32, e *entry, raw HostContext, add bool) {
	for f := range e.primary {
		if v := e.primary[f]; v != "" {
			changePosting(i.facets, facetKey{field(f), foldedSpelling, v}, id, add)
		}
		if v := e.aliases[f]; v != "" {
			changePosting(i.facets, facetKey{field(f), foldedSpelling, v}, id, add)
		}
	}
	i.changeHostFacets(id, e, raw, add)
}

func (i *Index) changeNavigationKind(id uint32, kind string, add bool) {
	if kind == "" {
		return
	}
	if i.navigationKinds == nil {
		i.navigationKinds = make(map[string]*posting)
	}
	changePosting(i.navigationKinds, kind, id, add)
}

func (i *Index) hostContext(id uint32, e *entry) HostContext {
	if raw, ok := i.routeSpellings[id]; ok {
		return raw
	}
	return e.foldedHostContext()
}

// Exact affinity reuses the folded posting for canonical primary values.
// Exclude aliases and different spellings from that posting, and index
// noncanonical spellings separately so a query can still prefer them.
func (i *Index) changeHostFacets(id uint32, e *entry, raw HostContext, add bool) {
	values := [...]string{raw.Plugin, raw.Connection, raw.Scope}
	var changedSpelling bool
	for n, f := range [...]field{pluginField, connectionField, namespaceField} {
		if value, folded := values[n], e.primary[f]; value != folded {
			changedSpelling = true
			changePosting(i.facets, facetKey{f, exactSpelling, value}, id, add)
			if folded != "" {
				changePosting(i.facets, facetKey{f, otherSpelling, folded}, id, add)
			}
		}
		if alias := e.aliases[f]; alias != "" {
			changePosting(i.facets, facetKey{f, otherSpelling, alias}, id, add)
		}
	}
	if !changedSpelling {
		return
	}
	if !add {
		delete(i.routeSpellings, id)
		return
	}
	if i.routeSpellings == nil {
		i.routeSpellings = make(map[uint32]HostContext)
	}
	i.routeSpellings[id] = raw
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

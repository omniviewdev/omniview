package access

import (
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Reason says why a connection reads nothing in a [Reach].
type Reason string

const (
	// Reads is no reason at all: the connection reads.
	Reads Reason = ""
	// NotConnected says that the host does not have the connection open.
	NotConnected Reason = "notConnected"
	// NotObserved says that the connection is open and the history of what was asked is not being read just now, which a
	// page may ask about again: a listing is not taken yet, it is tried again, it was refused or it is in part.
	NotObserved Reason = "notObserved"
	// NeverRecorded says that nothing was recorded of what the call asked for.
	NeverRecorded Reason = "neverRecorded"
	// NotPermitted says that the rules refuse the caller the connection.
	NotPermitted Reason = "notPermitted"
	// Capped says that the call passed a bound before it came to the connection, or with it: the call read no more.
	Capped Reason = "capped"
	// Unlisted says that the connection observes the type of a resource and did not list its scope, so that it cannot name it.
	// It is the answer of [Reach.Ref] alone: no connection is listed with it.
	Unlisted Reason = "unlisted"
)

// Connection is a connection a [Reach] asked about or expanded, and why it reads nothing when it reads nothing.
type Connection struct {
	Key
	Reason Reason
	// Unobserved lists the types of the connection's plan that it does not observe now, each with why, when the host was asked
	// about the connection: a connection that reads some of its types and not others lists the others. It must not be changed.
	Unobserved []Unobserved
}

// Location names a recorded resource in the host's terms: the plugin, the route and the address of the connection that
// names it.
type Location struct {
	PluginID  string
	Route     resourcev2.AccessRoute
	Reference resourcev2.ResourceReference
}

// Reach is what one call may read: the populations of every connection that reads, the connections the call asked about
// or expanded, and the means to name a recorded resource in the host's terms. It is made by [Policy.Reach], is not changed
// once it is returned, never asks the host again and may be used by many goroutines. A Reach of no value reads nothing.
type Reach struct {
	allow       []graphhistory.Population
	connections []Connection
	readers     []reader
	retryAt     time.Time
	// anchor is the one resource of another plugin that the call named and the rules admitted as its root, with what the host observes of it. It is nil for a call that named none, and for
	// one whose caller may not name one. It is never part of the populations that the call reads: see [Reach.Anchor].
	anchor *anchored
	// bound holds plugin handles and agent-supplied references to the provider and authority of the current observation.
	bound bool
}

// RetryAt is the first time to try a connection omitted for a timed-out observation again.
// It is zero when there is no such failure. Ordinary unobserved connections wait for a source change.
func (r Reach) RetryAt() time.Time { return r.retryAt }

// reader is a connection that reads, with what it observed.
type reader struct {
	key      Key
	provider string
	types    []Observed
	byType   map[string]*Observed
}

// A whole-population grant locates every type. Keep small readers allocation
// free, but avoid scanning a wide catalog once per population and result node.
func newReader(key Key, provider string, types []Observed) reader {
	const linearLimit = 32
	r := reader{key: key, provider: provider, types: types, byType: nil}
	if len(types) > linearLimit {
		r.byType = make(map[string]*Observed, len(types))
		// Preserve the first match of the linear lookup without reordering
		// the source's slice or changing the order of the allow list.
		for i := len(types) - 1; i >= 0; i-- {
			r.byType[types[i].Type] = &types[i]
		}
	}
	return r
}

// Allow is the populations the history may be asked for: the union over every connection that reads, in the order of the
// targets, without repeats. It is empty when none reads, and the history refuses an empty list, so a call that reads
// nothing is answered from [Reach.Connections]. The population of an anchor is not in it: see [Reach.Anchor]. The list must not be changed.
func (r Reach) Allow() []graphhistory.Population { return r.allow }

// Narrow returns the reach with its populations cut to the scopes that keep follows. keep is asked about each scope, as the history keys it, of each type that a connection of the
// reach reads. Keep the connection report, but narrow the readers too: two connections may name the
// same population, and neither a later narrowing nor a lookup may restore an excluded reader.
func (r Reach) Narrow(keep func(key Key, typ, scope string) bool) Reach {
	if len(r.allow) == 0 {
		return r
	}
	readers := make([]reader, 0, len(r.readers))
	allow := make([]graphhistory.Population, 0, len(r.allow))
	held := make(map[graphhistory.Population]struct{}, len(r.allow))
	for _, from := range r.readers {
		types := make([]Observed, 0, len(from.types))
		for _, observed := range from.types {
			observed.Scopes = observed.narrowedScopes(from.key, keep)
			if len(observed.Scopes) == 0 {
				continue
			}
			types = append(types, observed)
			for _, scope := range observed.Scopes {
				population := graphhistory.Population{Environment: observed.Environment, Type: observed.Type, Scope: scope}
				if _, repeated := held[population]; !repeated {
					held[population] = struct{}{}
					allow = append(allow, population)
				}
			}
		}
		if len(types) > 0 {
			readers = append(readers, newReader(from.key, from.provider, types))
		}
	}
	r.allow, r.readers = allow, readers
	return r
}

// Share the immutable scope list until the first exclusion.
func (o *Observed) narrowedScopes(key Key, keep func(key Key, typ, scope string) bool) []string {
	scopes := o.Scopes
	for i, scope := range o.Scopes {
		if !keep(key, o.Type, scope) {
			if len(scopes) == len(o.Scopes) {
				scopes = make([]string, i, len(o.Scopes)-1)
				copy(scopes, o.Scopes[:i])
			}
		} else if len(scopes) < len(o.Scopes) {
			scopes = append(scopes, scope)
		}
	}
	return scopes
}

// Observes reports whether at least one population of this connection and type remains in the reach.
func (r Reach) Observes(key Key, typ string) bool {
	for i := range r.readers {
		if from := &r.readers[i]; from.key == key {
			if observed := from.observed(typ); observed != nil && len(observed.Scopes) > 0 {
				return true
			}
		}
	}
	return false
}

// Connections lists every connection the call asked about, or expanded when it named none, in order, each with why it
// reads nothing when it reads nothing. The list must not be changed.
func (r Reach) Connections() []Connection { return r.connections }

// Ref names a resource in the history's terms, as the connection of the route observes its type: the environment the
// history recorded it in, the type, the scope key and the ID of the address. The authority and the provider belong to the
// connection and the history never sees them. It answers [Reads] with the name, and otherwise says why it cannot name a
// resource outside what the connection reads: the reason of a connection that does not read, [NotPermitted] for one the call
// did not ask about, [NotObserved] for a type of the connection's plan that it does not observe now, [NeverRecorded] for any
// other type it does not observe, and [Unlisted] for a scope it did not list. In the connection of an anchor it names the anchor and no other resource,
// and every other is [NotPermitted].
func (r Reach) Ref(
	plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference,
) (graphhistory.Ref, Reason) {
	var none graphhistory.Ref
	key := Key{Plugin: plugin, Connection: route.Connection}
	if r.anchor != nil && r.anchor.key == key {
		return r.refOfAnchor(plugin, route, reference)
	}
	asked := r.asked(key)
	if asked == nil {
		return none, NotPermitted
	}
	address := reference.Address
	if asked.Reason != Reads {
		if asked.Reason == NeverRecorded && asked.plans(address.Type) {
			return none, NotObserved
		}
		return none, asked.Reason
	}
	for i := range r.readers {
		reader := &r.readers[i]
		if reader.key != key {
			continue
		}
		observed := reader.observed(address.Type)
		if observed == nil {
			continue
		}
		if r.bound && (reader.provider != address.Provider || observed.Authority != address.Authority) {
			return none, Unlisted
		}
		scope := ScopeKey(address.Scope)
		if !observed.covers(scope) {
			return none, Unlisted
		}
		return graphhistory.Ref{Environment: observed.Environment, Type: address.Type, Scope: scope, Name: address.ID}, Reads
	}
	if asked.plans(address.Type) {
		return none, NotObserved
	}
	return none, NeverRecorded
}

// asked returns the connection of the call that has the key, the first of them when the call named it more than once, and nil
// for one the call did not ask about.
func (r Reach) asked(key Key) *Connection {
	for i := range r.connections {
		if r.connections[i].Key == key {
			return &r.connections[i]
		}
	}
	return nil
}

// plans says whether the connection's plan holds a type that it does not observe now.
func (c *Connection) plans(typ string) bool {
	return slices.ContainsFunc(c.Unobserved, func(unobserved Unobserved) bool { return unobserved.Type == typ })
}

// Locate names a recorded resource in the host's terms through the first connection, in the order of the targets, that
// observes its population, and reports false for a resource it cannot name: one of another environment, of a type or a
// scope that no connection that reads observes, or whose scope key is not one the history writes. It names nothing a
// connection that reads nothing could name, and of the connection of an anchor only the anchor and the population that holds it.
func (r Reach) Locate(ref graphhistory.Ref) (Location, bool) {
	return r.locate(ref, nil)
}

// Locator returns [Reach.Locate] for a sequence of lookups in one read.
// Each lookup checks the observation and returns its own address. Use the
// returned function from one goroutine; the reach itself stays immutable.
func (r Reach) Locator() func(graphhistory.Ref) (Location, bool) {
	var scopes scopeLookup
	return func(ref graphhistory.Ref) (Location, bool) {
		return r.locate(ref, &scopes)
	}
}

type scopeLookup struct {
	observed *Observed
	next     int
	// A population or an entire answer can name just one scope.
	first   string
	entries []graphhistory.ScopeEntry
	decoded map[string][]graphhistory.ScopeEntry
	free    []resourcev2.ScopeEntry
	batch   int
}

// A whole-population check visits scopes in the order of the observation.
// Test that scope first, not the whole prefix again. Disjoint readers, shared
// populations and resources in any other order still use the full check.
func (s *scopeLookup) covers(observed *Observed, key string) bool {
	if s != nil && len(observed.Scopes) > 1 {
		if s.observed != observed {
			s.observed, s.next = observed, 0
		}
		if s.next < len(observed.Scopes) && observed.Scopes[s.next] == key {
			s.next++
			return true
		}
	}
	return observed.covers(key)
}

func (s *scopeLookup) parse(key string) ([]graphhistory.ScopeEntry, error) {
	if s == nil {
		return graphhistory.ParseScopeKey(key)
	}
	if key == s.first {
		return s.entries, nil
	}
	if entries, ok := s.decoded[key]; ok {
		return entries, nil
	}
	entries, err := graphhistory.ParseScopeKey(key)
	if err != nil {
		return nil, err
	}
	// An observation of every scope can return arbitrarily many distinct keys.
	if s.first == "" {
		s.first, s.entries = key, entries
	} else if len(s.decoded) < graphhistory.MaxAllow-1 {
		if s.decoded == nil {
			s.decoded = make(map[string][]graphhistory.ScopeEntry)
		}
		s.decoded[key] = entries
	}
	return entries, nil
}

// Each address owns its entries, including when a caller appends to the
// slice. Allocate small batches for a sequence of lookups, not one heap
// object per scoped population and resource.
func (s *scopeLookup) reserve(n int) []resourcev2.ScopeEntry {
	if s == nil || n == 0 {
		return make([]resourcev2.ScopeEntry, n)
	}
	// Start with exactly one address. Only a sequence needs larger batches.
	const maxBatch = 32
	if len(s.free) < n {
		s.batch = min(maxBatch, max(n, s.batch+s.batch))
		s.free = make([]resourcev2.ScopeEntry, max(s.batch, n))
	}
	scope := s.free[:n:n]
	s.free = s.free[n:]
	return scope
}

func (r *Reach) locate(ref graphhistory.Ref, scopes *scopeLookup) (Location, bool) {
	var none Location
	// The root stays the foreign resource of the page even when the caller also observes its population.
	if r.anchor != nil && r.anchor.reads && ref == r.anchor.root {
		return r.anchor.locate(ref)
	}
	for i := range r.readers {
		reader := &r.readers[i]
		// Adjacent scopes of a type use the same observation. Only reuse it
		// with a single reader: another reader may cover an earlier match.
		var observed *Observed
		if len(r.readers) == 1 && scopes != nil && scopes.observed != nil && scopes.observed.Type == ref.Type {
			observed = scopes.observed
		} else {
			observed = reader.observed(ref.Type)
		}
		if observed == nil || observed.Environment != ref.Environment || !scopes.covers(observed, ref.Scope) {
			continue
		}
		if ref.Scope == "" {
			return reader.location(observed.Authority, ref, []resourcev2.ScopeEntry{}), true
		}
		entries, err := scopes.parse(ref.Scope)
		if err != nil {
			return none, false
		}
		return reader.locate(observed.Authority, ref, entries, scopes), true
	}
	if r.anchor != nil {
		return r.anchor.locate(ref)
	}
	return none, false
}

// observed returns what the connection observes of a type.
func (r *reader) observed(typ string) *Observed {
	if r.byType != nil {
		return r.byType[typ]
	}
	for i := range r.types {
		if r.types[i].Type == typ {
			return &r.types[i]
		}
	}
	return nil
}

// locate names a resource of the connection in the host's terms.
func (r *reader) locate(authority string, ref graphhistory.Ref, entries []graphhistory.ScopeEntry, scopes *scopeLookup) Location {
	scope := scopes.reserve(len(entries))
	for i, entry := range entries {
		scope[i] = resourcev2.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	return r.location(authority, ref, scope)
}

func (r *reader) location(authority string, ref graphhistory.Ref, scope []resourcev2.ScopeEntry) Location {
	address := resourcev2.ResourceAddress{Provider: r.provider, Authority: authority, Type: ref.Type, Scope: scope, ID: ref.Name}
	return Location{
		PluginID:  r.key.Plugin,
		Route:     resourcev2.AccessRoute{Connection: r.key.Connection},
		Reference: resourcev2.ResourceReference{Address: address, Incarnation: nil},
	}
}

// covers says whether the connection listed the scope of the type, or every scope of it.
func (o *Observed) covers(scope string) bool {
	for _, listed := range o.Scopes {
		if listed == "" || listed == scope {
			return true
		}
	}
	return false
}

// ScopeKey is the canonical text of the identity dimensions of an address, which is how the history keys a scope.
func ScopeKey(scope []resourcev2.ScopeEntry) string {
	return graphhistory.ScopeKey(scopeEntries(scope))
}

func scopeEntries(scope []resourcev2.ScopeEntry) []graphhistory.ScopeEntry {
	entries := make([]graphhistory.ScopeEntry, len(scope))
	for i, entry := range scope {
		entries[i] = graphhistory.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	return entries
}

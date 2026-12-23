package access

import (
	"net/url"
	"slices"
	"strings"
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
	// The strictly increasing prefix is already an index. A short unordered
	// remainder can be searched directly without indexing the whole catalog.
	ordered int
	byType  map[string]*Observed
}

func newReader(key Key, provider string, types []Observed) reader {
	const linearLimit = 32
	r := reader{key: key, provider: provider, types: types, ordered: 0, byType: nil}
	if len(types) <= linearLimit {
		return r
	}
	r.ordered = 1
	for r.ordered < len(types) && types[r.ordered-1].Type < types[r.ordered].Type {
		r.ordered++
	}
	if len(types)-r.ordered > linearLimit {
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

// admittedTypes uses a locator for this reader alone. A second reader of the same population must never inherit the first one's permission.
func admittedTypes(key Key, provider string, types []Observed, keep func(Location) bool) []Observed {
	var single Reach
	single.readers = []reader{newReader(key, provider, types)}
	locate := single.Locator()
	out := types
	for i, observed := range types {
		scopes := observed.narrowedScopes(key, func(_ Key, typ, scope string) bool {
			location, ok := locate(graphhistory.Ref{Environment: observed.Environment, Type: typ, Scope: scope, Name: ""})
			return ok && keep(location)
		})
		if len(scopes) != len(observed.Scopes) && len(out) == len(types) {
			out = make([]Observed, i, len(types))
			copy(out, types[:i])
		}
		if len(out) < len(types) && len(scopes) != 0 {
			observed.Scopes = scopes
			out = append(out, observed)
		}
	}
	return out
}

// EveryPopulation checks the location of every retained reader, including aliases of the same environment.
func (r Reach) EveryPopulation(keep func(Location) bool) bool {
	for i := range r.readers {
		from := &r.readers[i]
		var single Reach
		single.readers = r.readers[i : i+1]
		locate := single.Locator()
		for _, observed := range from.types {
			for _, scope := range observed.Scopes {
				location, ok := locate(graphhistory.Ref{Environment: observed.Environment, Type: observed.Type, Scope: scope, Name: ""})
				if !ok || !keep(location) {
					return false
				}
			}
		}
	}
	return true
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

// ObservesWhole reports whether the connection of the key reads every scope of a type that it observes.
func (r Reach) ObservesWhole(key Key, typ string) bool {
	for i := range r.readers {
		if from := &r.readers[i]; from.key == key {
			if observed := from.observed(typ); observed != nil && slices.Contains(observed.Scopes, "") {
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
	return r.Locator()(ref)
}

// Locator returns [Reach.Locate] for a sequence of lookups in one read.
// Each lookup checks the observation and returns its own address. Use the
// returned function from one goroutine; the reach itself stays immutable.
func (r Reach) Locator() func(graphhistory.Ref) (Location, bool) {
	var scopes scopeLookup
	var single *reader
	if len(r.readers) == 1 && r.anchor == nil {
		single = &r.readers[0]
	}
	return func(ref graphhistory.Ref) (Location, bool) {
		from := single
		var observed *Observed
		if from == nil {
			from, observed = scopes.match(r.readers, r.anchor, ref)
		} else {
			observed = scopes.single(from, ref.Type)
			if observed == nil {
				observed = from.observed(ref.Type)
			}
			if !scopes.covers(observed, ref.Environment, ref.Scope) {
				observed = nil
			}
		}
		if observed == nil {
			var none Location
			return none, false
		}
		scope := []resourcev2.ScopeEntry{}
		if ref.Scope != "" {
			entries, err := scopes.parse(ref.Scope)
			if err != nil {
				var none Location
				return none, false
			}
			scope = scopes.addressScope(entries)
		}
		return Location{
			PluginID: from.key.Plugin,
			Route:    resourcev2.AccessRoute{Connection: from.key.Connection},
			Reference: resourcev2.ResourceReference{
				Address:     resourcev2.ResourceAddress{Provider: from.provider, Authority: observed.Authority, Type: ref.Type, Scope: scope, ID: ref.Name},
				Incarnation: nil,
			},
		}, true
	}
}

type scopeLookup struct {
	nextType int
	observed *Observed
	next     int
	// Adjacent resources often name the same scope. Start the dictionary
	// only when a second distinct key displaces the first.
	recent  string
	entries []graphhistory.ScopeEntry
	decoded map[string][]graphhistory.ScopeEntry
	free    []resourcev2.ScopeEntry
	batch   int
}

func (s *scopeLookup) match(readers []reader, a *anchored, ref graphhistory.Ref) (*reader, *Observed) {
	// The root stays the foreign resource even when the caller also
	// observes its population. The population itself prefers a reader.
	if a != nil && a.reads && ref == a.root {
		return &a.reader, &a.reader.types[0]
	}
	for i := range readers {
		from := &readers[i]
		observed := from.observed(ref.Type)
		if s.covers(observed, ref.Environment, ref.Scope) {
			return from, observed
		}
	}
	if a != nil && a.holdsPopulation(&ref) {
		return &a.reader, &a.reader.types[0]
	}
	return nil, nil
}

// With just one reader, the allow list follows its types in order. Only
// predict the next type in the strictly increasing prefix: no earlier
// observation can shadow it. Other orders use the normal lookup.
func (s *scopeLookup) single(from *reader, typ string) *Observed {
	if s.observed != nil && s.observed.Type == typ {
		return s.observed
	}
	if s.nextType < from.ordered && from.types[s.nextType].Type == typ {
		observed := &from.types[s.nextType]
		s.nextType++
		return observed
	}
	return nil
}

// A whole-population check visits scopes in the order of the observation.
// Test that scope first, not the whole prefix again. Disjoint readers, shared
// populations and resources in any other order still use the full check.
func (s *scopeLookup) covers(observed *Observed, environment graphhistory.Environment, key string) bool {
	if observed == nil || observed.Environment != environment {
		return false
	}
	if len(observed.Scopes) > 1 {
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

// A single unescaped dimension is canonical exactly when neither half
// changes under the history's query escaping. Leave all other keys,
// including escaped text and multiple dimensions, to the history parser.
func parseScope(key string) ([]graphhistory.ScopeEntry, error) {
	dimension, value, ok := strings.Cut(key, "=")
	if ok && dimension != "" && url.QueryEscape(dimension) == dimension && url.QueryEscape(value) == value {
		return []graphhistory.ScopeEntry{{Dimension: dimension, Value: value}}, nil
	}
	return graphhistory.ParseScopeKey(key)
}

func (s *scopeLookup) parse(key string) ([]graphhistory.ScopeEntry, error) {
	if key == s.recent {
		return s.entries, nil
	}
	if entries, ok := s.decoded[key]; ok {
		return entries, nil
	}
	entries, err := parseScope(key)
	if err != nil {
		return nil, err
	}
	// An observation of every scope can return arbitrarily many distinct keys.
	if s.recent != "" && len(s.decoded) < graphhistory.MaxAllow-1 {
		if s.decoded == nil {
			var hint int
			if s.observed != nil {
				hint = min(len(s.observed.Scopes), graphhistory.MaxAllow) - 1
			}
			s.decoded = make(map[string][]graphhistory.ScopeEntry, hint)
		}
		s.decoded[s.recent] = s.entries
	}
	s.recent, s.entries = key, entries
	return entries, nil
}

// Each address owns its entries, including when a caller appends to the
// slice. Allocate small batches for a sequence of lookups, not one heap
// object per scoped population and resource.
func (s *scopeLookup) reserve(n int) []resourcev2.ScopeEntry {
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

func (s *scopeLookup) addressScope(entries []graphhistory.ScopeEntry) []resourcev2.ScopeEntry {
	scope := s.reserve(len(entries))
	for i, entry := range entries {
		scope[i] = resourcev2.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	return scope
}

// observed returns what the connection observes of a type.
func (r *reader) observed(typ string) *Observed {
	if r.byType != nil {
		return r.byType[typ]
	}
	if r.ordered != 0 && r.types[0].Type <= typ && typ <= r.types[r.ordered-1].Type {
		i, found := slices.BinarySearchFunc(r.types[:r.ordered], typ, func(o Observed, t string) int {
			return strings.Compare(o.Type, t)
		})
		if found {
			return &r.types[i]
		}
	}
	for i := r.ordered; i < len(r.types); i++ {
		if r.types[i].Type == typ {
			return &r.types[i]
		}
	}
	return nil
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

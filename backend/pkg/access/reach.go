package access

import (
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
)

// Connection is a connection a [Reach] asked about or expanded, and why it reads nothing when it reads nothing.
type Connection struct {
	Key
	Reason Reason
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
}

// reader is a connection that reads, with what it observed.
type reader struct {
	key      Key
	provider string
	types    []Observed
}

// Allow is the populations the history may be asked for: the union over every connection that reads, in the order of the
// targets, without repeats. It is empty when none reads, and the history refuses an empty list, so a call that reads
// nothing is answered from [Reach.Connections]. The list must not be changed.
func (r Reach) Allow() []graphhistory.Population { return r.allow }

// Connections lists every connection the call asked about, or expanded when it named none, in order, each with why it
// reads nothing when it reads nothing. The list must not be changed.
func (r Reach) Connections() []Connection { return r.connections }

// Ref names a resource in the history's terms, as the connection of the route observes its type: the environment the
// history recorded it in, the type, the scope key and the ID of the address. The authority and the provider belong to the
// connection and the history never sees them. It reports false for a resource outside what the connection reads: a
// connection that does not read, a type it does not observe, or a scope it did not list.
func (r Reach) Ref(
	plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference,
) (graphhistory.Ref, bool) {
	var none graphhistory.Ref
	address := reference.Address
	var scope string
	scoped := false
	for i := range r.readers {
		reader := &r.readers[i]
		if reader.key.Plugin != plugin || reader.key.Connection != route.Connection {
			continue
		}
		observed := reader.observed(address.Type)
		if observed == nil {
			continue
		}
		if !scoped {
			scope, scoped = graphhistory.ScopeKey(scopeEntries(address.Scope)), true
		}
		if observed.covers(scope) {
			return graphhistory.Ref{Environment: observed.Environment, Type: address.Type, Scope: scope, Name: address.ID}, true
		}
	}
	return none, false
}

// Locate names a recorded resource in the host's terms through the first connection, in the order of the targets, that
// observes its population, and reports false for a resource it cannot name: one of another environment, of a type or a
// scope that no connection that reads observes, or whose scope key is not one the history writes. It names nothing a
// connection that reads nothing could name.
func (r Reach) Locate(ref graphhistory.Ref) (Location, bool) {
	var none Location
	for i := range r.readers {
		reader := &r.readers[i]
		observed := reader.observed(ref.Type)
		if observed == nil || observed.Environment != ref.Environment || !observed.covers(ref.Scope) {
			continue
		}
		entries, err := graphhistory.ParseScopeKey(ref.Scope)
		if err != nil {
			return none, false
		}
		return reader.locate(observed.Authority, ref, entries), true
	}
	return none, false
}

// observed returns what the connection observes of a type.
func (r *reader) observed(typ string) *Observed {
	for i := range r.types {
		if r.types[i].Type == typ {
			return &r.types[i]
		}
	}
	return nil
}

// locate names a resource of the connection in the host's terms.
func (r *reader) locate(authority string, ref graphhistory.Ref, entries []graphhistory.ScopeEntry) Location {
	scope := make([]resourcev2.ScopeEntry, len(entries))
	for i, entry := range entries {
		scope[i] = resourcev2.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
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

func scopeEntries(scope []resourcev2.ScopeEntry) []graphhistory.ScopeEntry {
	entries := make([]graphhistory.ScopeEntry, len(scope))
	for i, entry := range scope {
		entries[i] = graphhistory.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	return entries
}

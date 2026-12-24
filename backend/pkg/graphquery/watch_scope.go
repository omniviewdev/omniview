package graphquery

import (
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The scope of a watched connection (WatchConnection.Scope) says which populations of the connection a watch follows. The registry already holds an entry by the populations of its reach,
// and a commit marks the entries whose reach holds the population it names: narrowing the reach to the scope is all it takes to keep a change elsewhere in the connection from marking
// an entry, from waking its watches and from being read as part of its delta. The reach is narrowed where it is computed (watchReach), at registration, at every refresh and at every read,
// so that the three agree.

// validateWatchScope refuses a scope that a read target would refuse, as a read target's scope is checked: an unknown match, a duplicate dimension, an empty value where a dimension allows
// none, and a scope that is over the bounds of the SDK's admission. A scope that names a dimension of no type is no error here: the catalog of the connection is not asked, and a scope
// that no population of a type has follows nothing of it.
func validateWatchScope(scope resourcev2.QueryScope) error {
	if err := resourcev2.ValidateScope(scope); err != nil {
		return Invalid("A watch scope is a valid query scope.")
	}
	for _, constraint := range scope {
		if !ValidText(constraint.Dimension) || constraint.Values != nil && slices.ContainsFunc(*constraint.Values, func(value string) bool { return !ValidText(value) }) {
			return Invalid("A watch scope is made of valid text.")
		}
	}
	return nil
}

// keeper says which scopes of which types of which connection the changes follow, for [access.Reach.Narrow]. It is nil when no connection of the changes names a scope, so that a watch
// that does not narrow does not pay for it.
//
// Multiple selections form a union. A whole-type population cannot implement oneOf, even
// an empty one. Refuse that narrowing unless another selection asks for the whole type.
func (c *WatchChanges) keeper(unsupported *bool) func(key access.Key, typ, scope string) bool {
	if !slices.ContainsFunc(c.Connections, func(connection WatchConnection) bool { return len(connection.Scope) > 0 }) {
		return nil
	}
	return func(key access.Key, typ, scope string) bool {
		named := false
		for i := range c.Connections {
			connection := &c.Connections[i]
			if connection.PluginID != key.Plugin || connection.Connection != key.Connection ||
				len(connection.Types) > 0 && !slices.Contains(connection.Types, typ) {
				continue
			}
			named = true
			if len(connection.Scope) == 0 || scopeWithin(connection.Scope, scope) {
				return true
			}
		}
		if named && scope == "" {
			*unsupported = true
		}
		return !named
	}
}

// scopeWithin says whether the population of a scope key is inside the scope that a watch names: every dimension the scope selects by value is a dimension of the key and has one of
// the values. A dimension that the scope leaves out, or selects with any, is not asked about. A key that is not one the history writes is within every scope: a change is never missed
// for a key that cannot be read.
func scopeWithin(scope resourcev2.QueryScope, key string) bool {
	if key == "" {
		return !slices.ContainsFunc(scope, func(c resourcev2.ScopeConstraint) bool { return c.Match == resourcev2.ScopeOneOf })
	}
	entries, err := graphhistory.ParseScopeKey(key)
	if err != nil {
		return true
	}
	for _, constraint := range scope {
		if constraint.Match == resourcev2.ScopeAny {
			continue
		}
		i := slices.IndexFunc(entries, func(entry graphhistory.ScopeEntry) bool { return entry.Dimension == constraint.Dimension })
		if i < 0 || constraint.Values == nil || !slices.Contains(*constraint.Values, entries[i].Value) {
			return false
		}
	}
	return true
}

// recordedScope checks a single selection, not the union of all selections used by
// the wake index. A named tuple must have a listing on this connection, even when
// another connection reads the same environment. An empty type asks for any type.
func recordedScope(reach access.Reach, key access.Key, typ string, scope resourcev2.QueryScope) bool {
	if typ != "" && len(scope) == 0 {
		return reach.Observes(key, typ)
	}
	listed := reach.Narrow(func(from access.Key, kind, _ string) bool {
		return from == key && (typ == "" || typ == kind)
	}).Allow()
	if len(listed) == 0 {
		return false
	}
	if len(scope) == 0 || slices.ContainsFunc(listed, func(p graphhistory.Population) bool { return p.Scope == "" }) {
		return true
	}
	// Count the requested combinations without expanding a Cartesian product.
	// At most len(listed) distinct tuples could have been recorded.
	count := 1
	for _, c := range scope {
		if c.Match == resourcev2.ScopeOneOf {
			if len(*c.Values) == 0 || len(*c.Values) > len(listed)/count {
				return false
			}
			count *= len(*c.Values)
		}
	}
	if count == 1 {
		return slices.ContainsFunc(listed, func(p graphhistory.Population) bool { return scopeWithin(scope, p.Scope) })
	}
	seen := make([]bool, count)
	for _, p := range listed {
		if index, ok := scopeTuple(scope, p.Scope); ok {
			seen[index] = true
		}
	}
	return !slices.Contains(seen, false)
}

// scopeTuple numbers combinations of the dimensions selected by value. Additional
// dimensions cannot make two listings of the same combination count twice.
func scopeTuple(scope resourcev2.QueryScope, key string) (int, bool) {
	entries, err := graphhistory.ParseScopeKey(key)
	if err != nil {
		return 0, false
	}
	index := 0
	for _, c := range scope {
		if c.Match == resourcev2.ScopeAny {
			continue
		}
		i := slices.IndexFunc(entries, func(e graphhistory.ScopeEntry) bool { return e.Dimension == c.Dimension })
		if i < 0 {
			return 0, false
		}
		value := slices.Index(*c.Values, entries[i].Value)
		if value < 0 {
			return 0, false
		}
		index = index*len(*c.Values) + value
	}
	return index, true
}

// narrowed gives the reach of a watch of the changes: the reach, narrowed to the scopes that the changes follow.
func (c *WatchChanges) narrowed(reach access.Reach) (access.Reach, error) {
	var unsupported bool
	if keep := c.keeper(&unsupported); keep != nil {
		reach = reach.Narrow(keep)
		if unsupported {
			return access.Reach{}, graphhistory.ErrInvalid
		}
	}
	return reach, nil
}

// writeWatchScope writes the scope of a connection as the key of an entry does, whatever the order of its dimensions and of their values: two watches that name the same scope share an entry.
func writeWatchScope(write func(...string), count func(int), scope resourcev2.QueryScope) {
	count(len(scope))
	if len(scope) == 0 {
		return
	}
	dimensions := slices.Clone(scope)
	slices.SortFunc(dimensions, func(a, b resourcev2.ScopeConstraint) int { return strings.Compare(a.Dimension, b.Dimension) })
	for _, constraint := range dimensions {
		write(constraint.Dimension, string(constraint.Match))
		if constraint.Values == nil {
			count(-1)
			continue
		}
		values := slices.Clone(*constraint.Values)
		slices.Sort(values)
		count(len(values))
		write(values...)
	}
}

// cloneWatchScope copies a scope, with the values of each dimension, so that the entry that keeps it shares nothing with the request that made it.
func cloneWatchScope(scope resourcev2.QueryScope) resourcev2.QueryScope {
	if scope == nil {
		return nil
	}
	clone := make(resourcev2.QueryScope, len(scope))
	for i, constraint := range scope {
		clone[i] = constraint
		if constraint.Values != nil {
			values := slices.Clone(*constraint.Values)
			clone[i].Values = &values
		}
	}
	return clone
}

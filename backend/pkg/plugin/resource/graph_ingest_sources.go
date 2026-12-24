package resource

import (
	"cmp"
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The ingest says to the access policy what the host has open and what the history reads of each connection, and to the hub which of its types can hold what.
var (
	_ access.Sources     = (*GraphIngest)(nil)
	_ graphquery.Holders = (*GraphIngest)(nil)
)

// Connected lists the connections the host has open that the ingest was told of, sorted by plugin and then by connection.
func (g *GraphIngest) Connected() []access.Key {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	keys := make([]access.Key, 0, len(g.connections))
	for key := range g.connections {
		keys = append(keys, access.Key{Plugin: key.pluginID, Connection: key.connection})
	}
	g.mu.Unlock()
	slices.SortFunc(keys, func(a, b access.Key) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection))
	})
	return keys
}

// The selection is only a hint to avoid a catalog callback, never a grant.
// The hub still narrows the reach to the requested types and scopes itself.
type pluginSelectionKey struct{}

func selectedObservation(ctx context.Context, connection string, observed []ingestReached) bool {
	selection, _ := ctx.Value(pluginSelectionKey{}).(*graphquery.WatchChanges)
	if selection == nil || selection.Root == nil && len(selection.Connections) == 0 {
		return true
	}
	for _, current := range observed {
		if root := selection.Root; root != nil && root.Target.Route.Connection == connection && root.Target.Reference.Address.Type == current.typ {
			return true
		}
		for i := range selection.Connections {
			entry := &selection.Connections[i]
			if entry.Connection == connection && (len(entry.Types) == 0 || slices.Contains(entry.Types, current.typ)) {
				return true
			}
		}
	}
	return false
}

// Observe says what the history reads of a connection now. A connection reads from the history only what it is itself
// observing now (see [GraphIngest.observedBy]): the types whose listing one of its own sources holds that the history took,
// with the environment the history named for each, the scopes it listed, and the authority its route's binding gives the
// type; the binding is the one the plugin was asked for when something changed, and it is not asked again for each call.
// The types of its plan that it does not observe now are told apart from the types that were never recorded, so that a read
// about one can be asked again. A connection that is not open is [access.ErrNotConnected]. A host that records nothing, one
// with no ingest, has no connection and no history to observe.
func (g *GraphIngest) Observe(ctx context.Context, pluginID, connection string) (access.Observation, error) {
	var none access.Observation
	if g == nil || g.ctrl == nil {
		return none, nil
	}
	held := g.connection(pluginID, connection)
	if held == nil {
		return none, access.ErrNotConnected
	}
	plan, _, sources := held.decided()
	observed := g.observedBy(held, sources)
	unobserved := unobservedTypes(plan, observed, sources)
	if len(observed) == 0 || !selectedObservation(ctx, connection, observed) {
		return access.Observation{Provider: "", Types: nil, Unobserved: unobserved}, nil
	}
	binding, err := g.ctrl.bindingOf(ctx, pluginID, resourcev2.AccessRoute{Connection: connection})
	if err != nil {
		return none, err
	}
	return access.Observation{Provider: binding.provider, Types: boundTypes(binding, observed), Unobserved: unobserved}, nil
}

// Holders says which types of the plan of a connection hold edges of the relationships (any when none is named) that point at the resources of a type: the types with a
// recorded declaration that points at it, and the types that may carry a link of one of the relationships, which any recorded type may be the target of. It is the table the
// hub reads a neighbourhood's missing types from: a type of it that the connection does not observe is a type whose members' edges the answer lacks.
func (g *GraphIngest) Holders(plugin, connection, resourceType string, relationships []string) []string {
	if g == nil {
		return nil
	}
	held := g.connection(plugin, connection)
	if held == nil {
		return nil
	}
	plan, _, _ := held.decided()
	wanted := func(relationship string) bool {
		return len(relationships) == 0 || slices.Contains(relationships, relationship)
	}
	var holders []string
	for i := range plan.types {
		reader := &plan.types[i].reader
		_, linkable := reader.Links.Targets[resourceType]
		points := slices.ContainsFunc(reader.Rules, func(rule graphextract.Rule) bool {
			return rule.Target == resourceType && wanted(string(rule.Descriptor.Type))
		}) || (linkable && slices.ContainsFunc(reader.Links.Relations, wanted))
		if points && plan.types[i].typ != resourceType {
			holders = append(holders, plan.types[i].typ)
		}
	}
	return holders
}

// unobservedTypes lists the types of a plan that the connection does not observe now, each with why, from the last end of the source that follows it: a type
// whose source the plugin refused is refused, and any other is pending.
func unobservedTypes(plan ingestPlan, observed []ingestReached, sources map[string]*ingestSource) []access.Unobserved {
	var unobserved []access.Unobserved
	// The plan and the observed types are both sorted by type. Walk them together,
	// without copying each planned type's reader or scanning the whole reach again.
	for i := range plan.types {
		typ := plan.types[i].typ
		for len(observed) != 0 && observed[0].typ < typ {
			observed = observed[1:]
		}
		if len(observed) != 0 && observed[0].typ == typ {
			continue
		}
		reason := access.Pending
		if source := sources[typ]; source != nil && source.refused.Load() {
			reason = access.Refused
		}
		unobserved = append(unobserved, access.Unobserved{Type: typ, Reason: reason})
	}
	return unobserved
}

// boundTypes names what a connection observes with the authority its binding gives each type. A type the binding does not
// hold is left out: nothing can name its resources.
func boundTypes(binding *routeBinding, observed []ingestReached) []access.Observed {
	types := make([]access.Observed, 0, len(observed))
	for _, reached := range observed {
		bound, bindable := binding.types[reached.typ]
		if !bindable {
			continue
		}
		types = append(types, access.Observed{Type: reached.typ, Authority: bound.authority, Environment: reached.environment, Scopes: reached.units})
	}
	return types
}

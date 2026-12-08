package resource

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// graphHistoryReachOperation names the check that admits the types of a connection a read may reach.
const graphHistoryReachOperation = "graphhistory.Reach"

func noGraphHistoryError() error {
	return resourcev2.NewError("NOT_FOUND", "No history is recorded for this connection.")
}

// connection returns the work of a connection that is connected, or nil.
func (g *GraphIngest) connection(pluginID, connection string) *ingestConnection {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.connections[ingestConnectionKey{pluginID: pluginID, connection: connection}]
}

// decided returns what the connection decided last, and the sources that follow its types.
func (c *ingestConnection) decided() (ingestPlan, map[string]graphhistory.Environment, map[string]*ingestSource) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.plan, c.handles, maps.Clone(c.sources)
}

// reach says what a read of one connection may reach: the environment the history named for it, the populations the
// caller may read now, and how to name a recorded resource in the host's terms. A read reaches only what a connection that
// is connected records: the populations of its recorded types, and for a type written scope by scope only the scopes it has
// written. A connection the host cannot read the history of gets no environment and no population, and the read is told so.
func (g *GraphIngest) reach(ctx context.Context, boundary *invocation.Boundary, target GraphHistoryTarget) (graphHistoryReach, error) {
	var none graphHistoryReach
	if g == nil || g.ctrl == nil {
		return none, noGraphHistoryError()
	}
	held := g.connection(target.PluginID, target.Route.Connection)
	if held == nil {
		return none, resourcev2.NewError("UNAVAILABLE", "The connection is not connected.")
	}
	plan, handles, sources := held.decided()
	environment, found := reachEnvironment(plan, handles, target)
	if !found {
		return none, noGraphHistoryError()
	}
	admission, catalog, err := g.ctrl.routeCatalog(ctx, target.PluginID, target.Route)
	if err != nil {
		return none, err
	}
	authorities := make(map[string]string, len(plan.types))
	var allow []graphhistory.Population
	for _, t := range plan.types {
		if handles[t.typ] != environment {
			continue
		}
		units := ingestAllowedUnits(t, sources[t.typ])
		if len(units) == 0 {
			continue
		}
		if _, admitErr := boundary.Admit(ctx, graphHistoryReachOperation, invocation.Target{Provider: target.PluginID, Connection: target.Route.Connection, ResourceType: t.typ, Object: "", Action: "", Scope: nil}); admitErr != nil {
			continue
		}
		authority, authorityErr := g.ctrl.resolveAuthority(ctx, target.PluginID, target.Route, catalog, admission, t.typ)
		if authorityErr != nil {
			continue
		}
		authorities[t.typ] = authority.Authority
		for _, unit := range units {
			allow = append(allow, graphhistory.Population{Environment: environment, Type: t.typ, Scope: unit})
		}
	}
	if len(allow) == 0 {
		return none, noGraphHistoryError()
	}
	return graphHistoryReach{Environment: environment, Allow: allow, Locate: graphHistoryLocator(target, catalog.Provider, environment, authorities)}, nil
}

// reachEnvironment chooses the environment a read is about: the one of the type of the resource it names, and for a read
// that names none the one of the first type the connection records.
func reachEnvironment(plan ingestPlan, handles map[string]graphhistory.Environment, target GraphHistoryTarget) (graphhistory.Environment, bool) {
	if target.Reference != nil {
		environment := handles[target.Reference.Address.Type]
		return environment, environment != ""
	}
	for _, t := range plan.types {
		if environment := handles[t.typ]; environment != "" {
			return environment, true
		}
	}
	return "", false
}

// ingestAllowedUnits lists the scopes of a type a read may reach: every scope when the type is recorded as one population
// or as a finite list of them, and the scopes the source has written when the members name them.
func ingestAllowedUnits(t ingestType, source *ingestSource) []string {
	switch t.scopes.mode {
	case ingestScopeWhole:
		return []string{""}
	case ingestScopeFinite:
		return t.scopes.keys
	case ingestScopeMember:
		if source == nil {
			return nil
		}
		return source.unitKeys()
	}
	return nil
}

// graphHistoryLocator names a recorded resource in the host's terms: the plugin, the route and the address of the
// connection the call is about. It names nothing of another environment, and nothing of a type that was not reached.
func graphHistoryLocator(target GraphHistoryTarget, provider string, environment graphhistory.Environment, authorities map[string]string) func(graphhistory.Ref) (graphHistoryLocation, bool) {
	return func(ref graphhistory.Ref) (graphHistoryLocation, bool) {
		var none graphHistoryLocation
		authority, reached := authorities[ref.Type]
		if !reached || ref.Environment != environment {
			return none, false
		}
		entries, err := graphhistory.ParseScopeKey(ref.Scope)
		if err != nil {
			return none, false
		}
		scope := make([]resourcev2.ScopeEntry, 0, len(entries))
		for _, entry := range entries {
			scope = append(scope, resourcev2.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value})
		}
		address := resourcev2.ResourceAddress{Provider: provider, Authority: authority, Type: ref.Type, Scope: scope, ID: ref.Name}
		return graphHistoryLocation{PluginID: target.PluginID, Route: target.Route, Reference: resourcev2.ResourceReference{Address: address, Incarnation: nil}}, true
	}
}

// recording says what the host records of a connection whose recording is on, for Info. It reads what the connection
// decided last and what its sources are doing, and starts nothing.
func (g *GraphIngest) recording(pluginID, connection string) *GraphHistoryRecording {
	recording := &GraphHistoryRecording{Connected: false, Environment: false, Types: []GraphHistoryRecordedType{}, UnrecordedRelationships: []string{}}
	if g == nil {
		return recording
	}
	held := g.connection(pluginID, connection)
	if held == nil {
		return recording
	}
	plan, handles, sources := held.decided()
	recording.Connected = true
	recording.Environment = len(handles) > 0
	for _, t := range plan.types {
		state := GraphHistoryTypeStarting
		if source := sources[t.typ]; source != nil {
			state = source.status()
		}
		recording.Types = append(recording.Types, GraphHistoryRecordedType{
			Type: t.typ, State: state, Partial: t.scopes.mode == ingestScopeMember, Details: t.details, OlderDetails: g.details.olderOf(pluginID, connection, t.typ),
		})
	}
	for _, skipped := range plan.skipped {
		recording.Types = append(recording.Types, GraphHistoryRecordedType{
			Type: skipped.typ, State: skipped.state, Partial: false, Details: "", OlderDetails: g.details.olderOf(pluginID, connection, skipped.typ),
		})
	}
	slices.SortFunc(recording.Types, func(a, b GraphHistoryRecordedType) int { return cmp.Compare(a.Type, b.Type) })
	recording.UnrecordedRelationships = append(recording.UnrecordedRelationships, plan.unrecorded...)
	return recording
}

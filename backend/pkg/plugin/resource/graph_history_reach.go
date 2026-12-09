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
// caller may read now, and how to name a recorded resource in the host's terms.
//
// A connection reads from the history only what that connection is itself observing now. A population, a type and a scope, is
// in its reach only while one of its own sources holds a listing of exactly that population which the history took, that was
// whole when it was taken and has stayed whole, and follows it: not starting, not interrupted, not stopped, not refused by the
// plugin, not listed in part, not waiting for the history to be listed again, and planned from the catalog as it is. A type that is
// written scope by scope as its members name them is reached only in the scopes it listed. Inside what it observes a connection
// reads everything the history holds, whichever connection recorded it and however long ago; outside it, however much of it
// another connection recorded, it reads nothing. A connection that observes nothing gets no environment and no population; a
// read about a kind of its plan that it does not observe now is told as one to ask again, and any other as one about a type that
// was never recorded. The provider of the route and the authority of a type are those of its binding (see [routeBinding]), which
// the plugin is asked for when it has changed and not at every call; what a connection observes is read from its sources at every call.
func (g *GraphIngest) reach(ctx context.Context, boundary *invocation.Boundary, target GraphHistoryTarget) (graphHistoryReach, error) {
	var none graphHistoryReach
	if g == nil || g.ctrl == nil {
		return none, noGraphHistoryError()
	}
	held := g.connection(target.PluginID, target.Route.Connection)
	if held == nil {
		return none, resourcev2.NewError("UNAVAILABLE", "The connection is not connected.")
	}
	plan, _, sources := held.decided()
	observed := g.observedBy(held, sources)
	environment, found := reachEnvironment(observed, target)
	if !found {
		return none, notObservedError(plan, target)
	}
	binding, err := g.ctrl.bindingOf(ctx, target.PluginID, target.Route)
	if err != nil {
		return none, err
	}
	authorities := make(map[string]string, len(observed))
	var allow []graphhistory.Population
	for _, reached := range observed {
		if reached.environment != environment {
			continue
		}
		if _, admitErr := boundary.Admit(ctx, graphHistoryReachOperation, invocation.Target{Provider: target.PluginID, Connection: target.Route.Connection, ResourceType: reached.typ, Object: "", Action: "", Scope: nil}); admitErr != nil {
			continue
		}
		bound, bindable := binding.types[reached.typ]
		if !bindable {
			continue
		}
		authorities[reached.typ] = bound.authority
		for _, unit := range reached.units {
			allow = append(allow, graphhistory.Population{Environment: environment, Type: reached.typ, Scope: unit})
		}
	}
	if len(allow) == 0 {
		return none, noGraphHistoryError()
	}
	return graphHistoryReach{Environment: environment, Allow: allow, Locate: graphHistoryLocator(target, binding.provider, environment, authorities)}, nil
}

// ValidateReference checks a reference that a read of the graph history is about, or is about to return, against the binding of
// its route: the provider, the type, the authority the host assigns the type and the dimensions of its identity. The service
// takes it in place of the controller's function of the same name, which asks the plugin for the catalog of the route each time
// it is called, and a read names a route for every resource it returns. The plugin is asked once, when something has changed
// (see [routeBinding]).
func (g *GraphIngest) ValidateReference(ctx context.Context, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) error {
	if g == nil || g.ctrl == nil {
		return noGraphHistoryError()
	}
	return g.ctrl.validateBoundReference(ctx, pluginID, route, reference)
}

// ingestReached is a type of a connection that one of its sources observes now, and the scopes it listed.
type ingestReached struct {
	typ         string
	environment graphhistory.Environment
	units       []string
}

// observedTypes lists the types that the sources of a connection observe now, sorted by type. A source that does not follow its type
// from a complete listing is not among them, whatever it recorded before.
func observedTypes(sources map[string]*ingestSource) []ingestReached {
	observed := make([]ingestReached, 0, len(sources))
	for _, typ := range slices.Sorted(maps.Keys(sources)) {
		if units, following := sources[typ].observing(); following {
			observed = append(observed, ingestReached{typ: typ, environment: sources[typ].env, units: units})
		}
	}
	return observed
}

// observedBy lists what a connection observes now from the sources it decided on, and leaves out what its plan and the clearings of histories
// close: nothing is observed while a catalog of another revision was read and no plan from it has taken the place of the one the sources were
// made from, because what they observe is not known to be what the catalog says, and nothing of a history that is being cleared.
func (g *GraphIngest) observedBy(held *ingestConnection, sources map[string]*ingestSource) []ingestReached {
	if held.planOutdated() {
		sources = nil
	}
	return g.openHistories(observedTypes(sources))
}

// observedOf says what a connection observes now: what a read of it may reach before the boundary and the authority of the call are asked.
func (g *GraphIngest) observedOf(held *ingestConnection) []ingestReached {
	_, _, sources := held.decided()
	return g.observedBy(held, sources)
}

// openHistories leaves out the types whose history is being cleared. A connection reads nothing from a history while a clearing of it
// runs, whatever its sources still hold: the choice to clear is what closes the history to every read, and not the moment its sources end.
func (g *GraphIngest) openHistories(observed []ingestReached) []ingestReached {
	return slices.DeleteFunc(observed, func(reached ingestReached) bool { return g.clearing(reached.environment) })
}

// openEnvironment reports whether the connection has the history of a type that is not being cleared: a history that is being cleared is
// none that the host has named for it yet.
func (g *GraphIngest) openEnvironment(handles map[string]graphhistory.Environment) bool {
	for _, environment := range handles {
		if !g.clearing(environment) {
			return true
		}
	}
	return false
}

// clearedIn is the instant a person last chose to clear one of the histories the connection records into, empty when none was chosen.
func (g *GraphIngest) clearedIn(handles map[string]graphhistory.Environment) graphhistory.Instant {
	environments := make([]graphhistory.Environment, 0, len(handles))
	for _, environment := range handles {
		environments = append(environments, environment)
	}
	return g.details.clearedIn(environments)
}

// reachEnvironment chooses the environment a read is about: the one of the type of the resource it names when the connection
// observes that type, and for a read that names none the one of the first type the connection observes.
func reachEnvironment(observed []ingestReached, target GraphHistoryTarget) (graphhistory.Environment, bool) {
	for _, reached := range observed {
		if target.Reference == nil || reached.typ == target.Reference.Address.Type {
			return reached.environment, true
		}
	}
	return "", false
}

// graphHistoryAllowed reports whether a population of the list holds a resource: the environment, the type, and a scope that is
// the population's or one within it.
func graphHistoryAllowed(allow []graphhistory.Population, ref graphhistory.Ref) bool {
	return slices.ContainsFunc(allow, func(population graphhistory.Population) bool { return population.Covers(ref) })
}

// graphHistoryLocator names a recorded resource in the host's terms: the plugin, the route and the address of the
// connection the call is about. It names nothing of another environment and nothing of a type that was not reached. What the
// populations the call may read hold is checked before it is asked: see [GraphHistoryService.resourceOf].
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
	recording := &GraphHistoryRecording{Connected: false, Environment: false, Cleared: "", Clearing: false, Types: []GraphHistoryRecordedType{}, UnrecordedRelationships: []string{}}
	if g == nil {
		return recording
	}
	held := g.connection(pluginID, connection)
	if held == nil {
		return recording
	}
	plan, handles, sources := held.decided()
	outdated := held.planOutdated()
	recording.Connected = true
	recording.Environment, recording.Cleared = g.openEnvironment(handles), g.clearedIn(handles)
	// A connection that has a history that is open reads it, whatever is done to another history it has: it is not one whose history is being cleared.
	recording.Clearing = !recording.Environment && g.clearingAny(handles)
	for _, t := range plan.types {
		state := GraphHistoryTypeStarting
		var older *GraphHistoryOlderDetails
		// A type whose history is being cleared is not recorded and not read, whatever its source still does.
		if source := sources[t.typ]; source != nil && !g.clearing(handles[t.typ]) {
			state = source.status()
			// What the history holds of a type that other connections recorded is told only to a connection that observes the type
			// itself: the older details are of the history, and a connection that cannot read the type learns nothing of them.
			if _, observed := source.observing(); observed && !outdated {
				older = g.details.olderOf(pluginID, connection, t.typ)
			}
		}
		recording.Types = append(recording.Types, GraphHistoryRecordedType{
			Type: t.typ, State: state, Partial: t.scopes.mode == ingestScopeMember, Details: t.details, OlderDetails: older,
		})
	}
	for _, skipped := range plan.skipped {
		recording.Types = append(recording.Types, GraphHistoryRecordedType{
			Type: skipped.typ, State: skipped.state, Partial: false, Details: "", OlderDetails: nil,
		})
	}
	slices.SortFunc(recording.Types, func(a, b GraphHistoryRecordedType) int { return cmp.Compare(a.Type, b.Type) })
	recording.UnrecordedRelationships = append(recording.UnrecordedRelationships, plan.unrecorded...)
	return recording
}

// notObservedError answers a read that reaches nothing. A read about a resource of a kind that is in the connection's plan, and that
// the connection does not observe now (its listing is not taken yet, it is tried again, it was refused or it is listed in part), is
// told as one that cannot be read just now, which a page may ask again; that says no more than Info says of the kinds of the
// connection itself. Any other read is answered as one about what was never recorded.
func notObservedError(plan ingestPlan, target GraphHistoryTarget) error {
	if target.Reference != nil && slices.ContainsFunc(plan.types, func(t ingestType) bool { return t.typ == target.Reference.Address.Type }) {
		return resourcev2.NewError("UNAVAILABLE", "The history of this kind is not being read just now.")
	}
	return noGraphHistoryError()
}

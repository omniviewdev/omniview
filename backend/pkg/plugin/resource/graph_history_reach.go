package resource

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func noGraphHistoryError() error {
	return resourcev2.NewError("NOT_FOUND", "No history is recorded for this connection.")
}

// connection returns the work of a connection that is connected, or nil.
func (g *GraphIngest) connection(pluginID, connection string) *ingestConnection {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.connections[ingestConnectionKey{pluginID: pluginID, connection: connection}]
}

// currentPlan returns the plan that the connection decided last, and whether it was made from the catalog in force: the two are read together, so that a plan that is outdated is not taken
// for the current one.
func (c *ingestConnection) currentPlan() (ingestPlan, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.plan, c.plan.revision != "" && !c.outdated
}

// decided returns what the connection decided last, and the sources that follow its types.
func (c *ingestConnection) decided() (ingestPlan, map[string]graphhistory.Environment, map[string]*ingestSource) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.plan, c.handles, maps.Clone(c.sources)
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
	if principalOf(ctx).Kind() == invocation.KindPlugin {
		// A plugin reads only observed resources. Let the hub refuse the
		// absent population (or keep a watch quiet) without a catalog RPC.
		held := g.connection(pluginID, route.Connection)
		if held == nil || !g.observesType(held, reference.Address.Type) {
			return nil
		}
	}
	return g.ctrl.validateBoundReference(ctx, pluginID, route, reference)
}

// observesType is the single-source counterpart of observedBy. Looking up a
// reference must not clone and sort every source of its connection.
func (g *GraphIngest) observesType(held *ingestConnection, typ string) bool {
	held.mu.Lock()
	source, outdated := held.sources[typ], held.outdated
	held.mu.Unlock()
	if source == nil || outdated || g.clearing(source.env) {
		return false
	}
	_, observing := source.observing()
	return observing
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
	recording.Environment, recording.Cleared = g.openEnvironment(handles), graphquery.Instant(g.clearedIn(handles))
	// A connection that has a history that is open reads it, whatever is done to another history it has: it is not one whose history is being cleared.
	recording.Clearing = !recording.Environment && g.clearingAny(handles)
	for _, t := range plan.types {
		state := GraphHistoryTypeStarting
		var older *GraphHistoryOlderDetails
		// A type whose history is being cleared is not recorded and not read, whatever its source still does. A source that was told to end says nothing of its type: the next
		// decision starts another.
		if source := sources[t.typ]; source != nil && source.ctx.Err() == nil && !g.clearing(handles[t.typ]) {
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
	recording.UnrecordedRelationships = append(recording.UnrecordedRelationships, unrecordedNow(&plan, sources)...)
	return recording
}

// unrecordedNow lists, sorted, the relationships of which the host records no edge now: the ones its plan records none of, and the ones
// it records only by selectors that are not answered yet. A selector is answered when the source of the type it selects follows the
// type from a listing of the whole of it, which is when the type is recorded (see [ingestSource.status]); until then the history keeps
// the edges the selector made, and gets none that it would make now.
func unrecordedNow(plan *ingestPlan, sources map[string]*ingestSource) []string {
	unrecorded := slices.Clone(plan.unrecorded)
	answered, waiting := make(map[string]bool), make(map[string]bool)
	for i := range plan.types {
		reader := &plan.types[i].reader
		for _, relation := range reader.Links.Relations {
			answered[relation] = true
		}
		for j := range reader.Rules {
			rule := &reader.Rules[j]
			if source := sources[rule.Target]; rule.Selecting() && (source == nil || source.status() != GraphHistoryTypeRecording) {
				waiting[string(rule.Descriptor.Type)] = true
			} else {
				answered[string(rule.Descriptor.Type)] = true
			}
		}
	}
	for relationship := range waiting {
		if !answered[relationship] {
			unrecorded = append(unrecorded, relationship)
		}
	}
	slices.Sort(unrecorded)
	return unrecorded
}

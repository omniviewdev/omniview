package resource

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The ingest records what the host observes of the connections whose history a person turned on, and it also records what the host knows of itself: the populations of
// the host environment, each written by one writer (package hostgraph). They follow what the ingest follows: the person's switch of the history, the clearing of an
// environment, the requests of the history to list again, the end of the host. They are written from one goroutine of their own, which the ingest starts with itself.

// The ingest says to the access policy what the host records of itself, as it says what it records of each connection.
var _ access.HostSource = (*GraphIngest)(nil)

// graphHostGate is what the ingest says of the history to the writers of the host environment: the switches it follows itself.
type graphHostGate struct{ ingest *GraphIngest }

func (g graphHostGate) Active() bool { return g.ingest.settings.Active() }

func (g graphHostGate) Clearing(environment graphhistory.Environment) bool {
	return g.ingest.clearing(environment)
}

func (g graphHostGate) Capped(ctx context.Context, environment graphhistory.Environment) error {
	return g.ingest.capEnvironment(ctx, environment)
}

func (g graphHostGate) After(delay time.Duration) <-chan time.Time {
	return g.ingest.clock.After(delay)
}

func (g graphHostGate) Failed(err error) { g.ingest.fail(err) }

// attachHost makes the writers of the host environment and starts them with the ingest: they end with it, and Shutdown waits for them. It is called once, by the
// constructor of the ingest the host uses.
func (g *GraphIngest) attachHost() error {
	host, err := hostgraph.New(g.sink, graphHostGate{ingest: g}, g.log, hostgraph.NewConnectionWriter(g.hostConnections))
	if err != nil {
		return err
	}
	g.host.Store(host)
	g.work.Add(1)
	go func() {
		defer g.work.Done()
		host.Run(g.ctx)
	}()
	return nil
}

// hostChanged says that what the writers of the host environment list may have changed. It never waits, and tells nobody when the host has none.
func (g *GraphIngest) hostChanged() {
	if g == nil {
		return
	}
	if host := g.host.Load(); host != nil {
		host.Wake()
	}
}

// connectionsListed says that the host knows the connections of a plugin: the plugin listed them, now or again. The host records only the connections of a plugin whose list
// it knows, so that a plugin that has not listed yet, and a host that has just started, are no claim that a connection is gone.
func (g *GraphIngest) connectionsListed(pluginID string) {
	if g == nil {
		return
	}
	g.connectionListsMu.Lock()
	g.connectionLists[pluginID] = struct{}{}
	g.connectionListsMu.Unlock()
	g.hostChanged()
}

// connectionsForgotten says that the host no longer knows the connections of a plugin: it is gone. What was recorded of them stays as it was last seen.
func (g *GraphIngest) connectionsForgotten(pluginID string) {
	g.connectionListsMu.Lock()
	delete(g.connectionLists, pluginID)
	g.connectionListsMu.Unlock()
	g.hostChanged()
}

// hostConnections lists the connections of the host that the host environment records, for the plugins whose connections it knows: every connection of such a plugin that
// the person records. A connection that the person does not record leaves no trace in the history, its name and what it reaches included. The name is the one a person sees,
// and the keys are what the connection's plugin declared of what it reaches when the connection was last planned, which is while it is connected.
func (g *GraphIngest) hostConnections() []hostgraph.PluginConnections {
	if g.ctrl == nil {
		return nil
	}
	g.connectionListsMu.Lock()
	plugins := slices.Sorted(maps.Keys(g.connectionLists))
	g.connectionListsMu.Unlock()
	listed := make([]hostgraph.PluginConnections, 0, len(plugins))
	for _, pluginID := range plugins {
		var connections []hostgraph.Connection
		for _, known := range g.ctrl.connectionsOf(pluginID) {
			if !g.settings.Enabled(pluginID, known.id) {
				continue
			}
			connections = append(connections, hostgraph.Connection{ID: known.id, Name: g.ctrl.displayedName(pluginID, known.id, known.name), Keys: g.identityOf(pluginID, known.id)})
		}
		listed = append(listed, hostgraph.PluginConnections{Plugin: pluginID, Connections: connections})
	}
	return listed
}

// identityOf returns the keys that identify what a connection reaches, as its plugin declared them in the catalog the connection was last planned from: none for a
// connection that is not connected, which has no plan.
func (g *GraphIngest) identityOf(pluginID, connection string) []graphhistory.Key {
	held := g.connection(pluginID, connection)
	if held == nil {
		return nil
	}
	plan, _, _ := held.decided()
	return plan.connectionKeys
}

// knownConnection is a connection of the controller's list, as much of it as the host environment records.
type knownConnection struct{ id, name string }

// connectionsOf lists the connections the host holds for a plugin: what a window lists, before the names a person gave.
func (c *controller) connectionsOf(pluginID string) []knownConnection {
	c.connsMu.RLock()
	defer c.connsMu.RUnlock()
	known := make([]knownConnection, 0, len(c.connections[pluginID]))
	for _, connection := range c.connections[pluginID] {
		known = append(known, knownConnection{id: connection.ID, name: connection.Name})
	}
	return known
}

// connectionKeysOf reads the keys that identify what a connection reaches from the catalog of its plugin, each written as its kind writes it. The declarations are held to
// the rules of the SDK (see [link.Validate]); a connection whose declarations break one has no key, and the error says so by its class.
func connectionKeysOf(pluginID string, catalog resourcev2.Catalog) ([]graphhistory.Key, error) {
	if len(catalog.ConnectionKeys) == 0 {
		return nil, nil
	}
	declarations := link.Declarations{Owner: pluginID, Kinds: catalog.KeyKinds, Types: nil, Connection: catalog.ConnectionKeys}
	if err := link.Validate(declarations); err != nil {
		return nil, err
	}
	table, err := declarations.Table()
	if err != nil {
		return nil, err
	}
	keys := make([]graphhistory.Key, 0, len(catalog.ConnectionKeys))
	for _, declared := range catalog.ConnectionKeys {
		kind, _ := table.Lookup(declared.Kind)
		// The declarations were validated: the kind is one of the table and accepts the value.
		value, _ := kind.Normalize(declared.Value)
		keys = append(keys, graphhistory.Key{Kind: kind.Name, Value: value, Relationship: ""})
	}
	return keys, nil
}

// ObserveHost says what the history reads of the host's own populations now: the types the writers have listed, in the environment the history named for the host, and the
// scopes of each they listed. A host with no writers, a history that is off and one that is being cleared read nothing of them.
func (g *GraphIngest) ObserveHost(context.Context) (access.Observation, error) {
	var none access.Observation
	if g == nil {
		return none, access.ErrNotConnected
	}
	host := g.host.Load()
	if host == nil {
		return none, access.ErrNotConnected
	}
	environment, observed := host.Observed()
	if len(observed) == 0 || !g.settings.Active() || g.clearing(environment) {
		return access.Observation{Provider: access.HostPlugin, Types: nil, Unobserved: nil}, nil
	}
	types := make([]access.Observed, len(observed))
	for i, each := range observed {
		types[i] = access.Observed{Type: each.Type, Authority: access.HostAuthority, Environment: environment, Scopes: each.Scopes}
	}
	return access.Observation{Provider: access.HostPlugin, Types: types, Unobserved: nil}, nil
}

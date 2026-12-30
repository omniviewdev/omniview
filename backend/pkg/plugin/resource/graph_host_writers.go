package resource

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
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

func (g graphHostGate) Now() time.Time { return g.ingest.clock.Now() }

func (g graphHostGate) After(delay time.Duration) <-chan time.Time {
	return g.ingest.clock.After(delay)
}

func (g graphHostGate) Live(ctx context.Context, environment graphhistory.Environment, typ string) ([]string, error) {
	return g.ingest.liveScopes(ctx, environment, typ)
}

func (g graphHostGate) Holds(ctx context.Context, population graphhistory.Population, fence graphhistory.Instant) (bool, bool, error) {
	return g.ingest.holdsPopulation(ctx, population, fence)
}

func (g graphHostGate) Observing() { g.ingest.watchHostReach() }

// KeysChanged tells the watches that follow links, as a change of the live key index does: a resource that no history holds is joined with the host's nodes when it is read, and no commit says so.
func (g graphHostGate) KeysChanged() {
	g.ingest.watchLinksChanged(access.HostPlugin, access.HostConnection, nil, true)
}

func (g graphHostGate) Failed(err error) { g.ingest.fail(err) }

// attachHost makes the writers of the host environment and starts them with the ingest: they end with it, and Shutdown waits for them. It is called once, by the
// constructor of the ingest the host uses.
func (g *GraphIngest) attachHost() error {
	host, err := hostgraph.New(g.sink, graphHostGate{ingest: g}, g.log, hostgraph.NewConnectionWriter(g.hostConnections, g.installedPlugins),
		hostgraph.NewCredentialWriter(g.readHostCredentials), hostgraph.NewIssuerWriter(g.readHostCredentials, g.installedPlugins))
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

// hostChanged says that what the writers of the host environment list may have changed, in a way that names no plugin: the switches of the person, a clearing, a history that
// went on after a stop. It never waits, and tells nobody when the host has none.
func (g *GraphIngest) hostChanged() {
	if g == nil {
		return
	}
	if host := g.host.Load(); host != nil {
		host.Wake()
		// What a caller may read of the host environment follows the switches and the clearing too, before the writers list again.
		g.watchHostReach()
	}
}

// hostRelisted says that the history may not hold what the host listed of itself, as when it stopped for want of room and went on: the host forgets what it was last given and lists every
// population again, written before or not.
func (g *GraphIngest) hostRelisted() {
	g.hostChanged()
	if host := g.host.Load(); host != nil {
		for _, typ := range []string{hostgraph.ConnectionType, hostgraph.CredentialType, hostgraph.IssuerType} {
			host.Relist(graphhistory.Population{Environment: host.Environment(), Type: typ, Scope: ""})
		}
	}
}

// watchHostReach tells the registry of watches that what a caller may read of the host environment changed: the populations the host observes, or what decides which of them a caller
// may read. The watches that name the host, and the watches of every connection that a caller that reads it may read, compute their reach again and are told if it is another.
func (g *GraphIngest) watchHostReach() {
	g.stateChangedOf(ingestConnectionKey{pluginID: access.HostPlugin, connection: access.HostConnection})
}

// liveScopes lists the scopes of a type of an environment of which the history holds a live resource, through the history's own read, a page at a time: what a run of the host left in
// the host environment, which nothing but the host's own writers can close.
func (g *GraphIngest) liveScopes(ctx context.Context, environment graphhistory.Environment, typ string) ([]string, error) {
	query := graphhistory.FindQuery{
		Environment: environment, Type: typ, Scope: "", Prefix: "", Name: "", Labels: nil, Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""}, At: "",
		Limit: graphhistory.MaxFindResults, Cursor: "", Allow: []graphhistory.Population{{Environment: environment, Type: typ, Scope: ""}}, IncludeRemoved: false,
	}
	var scopes []string
	for {
		result, err := g.sink.Find(ctx, query)
		if errors.Is(err, graphhistory.ErrNotFound) {
			return scopes, nil
		}
		if err != nil {
			return nil, err
		}
		for _, match := range result.Matches {
			scopes = append(scopes, match.Ref.Scope)
		}
		if result.Next == "" {
			return scopes, nil
		}
		query.Cursor = result.Next
	}
}

// holdsPopulation is [hostgraph.Gate.Holds] over the history's own read, of the one population.
func (g *GraphIngest) holdsPopulation(ctx context.Context, population graphhistory.Population, fence graphhistory.Instant) (bool, bool, error) {
	result, err := g.sink.Find(ctx, graphhistory.FindQuery{
		Environment: population.Environment, Type: population.Type, Scope: population.Scope, Prefix: "", Name: "", Labels: nil,
		Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""}, At: "", Attributes: nil, Limit: 1, Cursor: "", Allow: []graphhistory.Population{population},
		IncludeRemoved: false,
	})
	if errors.Is(err, graphhistory.ErrNotFound) {
		return true, false, nil
	}
	if err != nil {
		return false, false, err
	}
	answered, err := completeUpTo(result.Settled, fence)
	return answered, len(result.Matches) > 0, err
}

// completeUpTo says whether an answer complete up to settled is complete up to fence.
func completeUpTo(settled, fence graphhistory.Instant) (bool, error) {
	to, err := settled.Micros()
	if err != nil {
		return false, err
	}
	at, err := fence.Micros()
	if err != nil {
		return false, err
	}
	return to >= at, nil
}

// PluginsInstalled tells the host environment which plugins are installed, once the plugin system has initialized them. Until it has, the host cannot say that a plugin that does not
// run is gone, and closes nothing of one; when it has, what an earlier run recorded of the connections of a plugin that is not among them is closed.
func (g *GraphIngest) PluginsInstalled(ids []string) {
	if g == nil {
		return
	}
	installed := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		installed[id] = struct{}{}
	}
	g.connectionListsMu.Lock()
	g.installed = installed
	g.connectionListsMu.Unlock()
	g.hostChanged()
}

// pluginInstalled adds a plugin that was loaded after the plugin system said which plugins are installed, as one that was
// installed or installed again while the app runs: left out, it would be taken for uninstalled whenever it does not run.
func (g *GraphIngest) pluginInstalled(pluginID string) {
	if g == nil {
		return
	}
	g.connectionListsMu.Lock()
	defer g.connectionListsMu.Unlock()
	if g.installed != nil {
		g.installed[pluginID] = struct{}{}
	}
}

// installedPlugins says which plugins are installed, and whether the plugin system has said so yet.
func (g *GraphIngest) installedPlugins() (map[string]struct{}, bool) {
	g.connectionListsMu.Lock()
	defer g.connectionListsMu.Unlock()
	return maps.Clone(g.installed), g.installed != nil
}

// hostChangedFor says that what the writers list of one plugin's connections may have changed: only that plugin is listed again.
func (g *GraphIngest) hostChangedFor(pluginID string) {
	if g == nil {
		return
	}
	if host := g.host.Load(); host != nil {
		host.WakeTopic(pluginID)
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
	g.hostChangedFor(pluginID)
}

// connectionsForgotten says that the host no longer knows the connections of a plugin: it stopped. What was recorded of them stays as it was last seen, and is read by nobody
// until the plugin lists again.
func (g *GraphIngest) connectionsForgotten(pluginID string) {
	g.connectionListsMu.Lock()
	delete(g.connectionLists, pluginID)
	g.connectionListsMu.Unlock()
	g.hostChangedFor(pluginID)
}

// connectionsRemoved says that a plugin is gone for good, as when it was uninstalled or renamed: its connections no longer exist, and the host environment closes their nodes,
// which a plugin that only stops does not. It is held until the writer takes it, and a plugin that comes back and lists before that does not cancel it: what the plugin held
// before is closed, and what it lists now is new.
func (g *GraphIngest) connectionsRemoved(pluginID string) {
	if g == nil {
		return
	}
	g.connectionListsMu.Lock()
	delete(g.connectionLists, pluginID)
	delete(g.installed, pluginID)
	g.removedPlugins[pluginID] = struct{}{}
	g.connectionListsMu.Unlock()
	g.hostChangedFor(pluginID)
}

// hostConnections says what the host knows of the connections of its plugins, for the host environment: for each plugin that runs and whose connections it knows, the
// connections that the person records, at most limit of them, the first by identifier, and the count of all; and for each plugin that is gone for good, that it is, before the
// plugin is listed when it is back. A connection that the person does not record leaves no trace in the history, its name and what it reaches included. The name is the one a
// person sees, and the keys are what the connection's plugin lists with it from its own configuration, which it does whether or not the connection is connected, and what the plugin
// declared of what it reaches in the catalog the connection was last planned from, which is while it is connected. A topic names the one plugin to ask about. The person's switches
// are read once for the call, and a plugin gone for good is told once: the writer holds it until the history has it.
//
// The same reading tells the key catalog what the connections it lists hold from their plugins' own configuration (see [GraphIngest.followConfiguredKeys]), so that the rules that join
// keys follow what is recorded: the plugin lists, stops or is removed, the person turns a connection's switch, and the list the host holds changes without the plugin listing, each wake the
// writers to list again, and so reach the rules by the listing that reaches the history.
func (g *GraphIngest) hostConnections(topic string, limit int) []hostgraph.PluginConnections {
	if g.ctrl == nil {
		return nil
	}
	known, gone := g.connectionPlugins(topic)
	listed := make([]hostgraph.PluginConnections, 0, len(known)+len(gone))
	for _, pluginID := range gone {
		listed = append(listed, hostgraph.PluginConnections{Plugin: pluginID, Total: 0, Connections: nil, Removed: true})
	}
	recording := g.settings.Recording()
	prepare := g.onceKeyHasher()
	for _, pluginID := range known {
		// A plugin that is not running is not vouched for, whatever list the host still holds of it.
		if _, err := g.ctrl.getProvider(pluginID); err != nil {
			continue
		}
		total, recorded := g.recordedConnections(pluginID, limit, recording, prepare)
		g.bindConnections(pluginID, recorded)
		listed = append(listed, hostgraph.PluginConnections{Plugin: pluginID, Total: total, Connections: recorded, Removed: false})
	}
	// Listing may have waited for the key custody and the credential store: the switches are read again, and what was turned off meanwhile is listed to no writer.
	recording = g.settings.Recording()
	for i := range listed {
		before := len(listed[i].Connections)
		listed[i].Connections = slices.DeleteFunc(listed[i].Connections, func(connection hostgraph.Connection) bool {
			return !recording(listed[i].Plugin, connection.ID)
		})
		listed[i].Total -= before - len(listed[i].Connections)
	}
	g.followConfiguredKeys(topic, recording)
	if !g.settings.Active() {
		// Nothing is listed while the history is off. A plugin that is gone is told once, so it is told all the same.
		return listed[:len(gone)]
	}
	return listed
}

// bindConnections puts on each connection of a plugin what the host knows of the credentials bound to its slots. While the
// facts are not known a connection is listed as it last was, so that a store that cannot be read for a moment writes no
// connection, and uses up none of the updates that the next binding needs. Nothing is put on them before the first read that
// was answered.
func (g *GraphIngest) bindConnections(pluginID string, connections []hostgraph.Connection) {
	read := g.lastKnownFacts(g.ctx)
	if read == nil {
		return
	}
	for i := range connections {
		id := connections[i].ID
		connections[i].Bindings = read.bindings[boundConnection{plugin: pluginID, connection: id}]
		connections[i].BindingsKnown = true
		connections[i].DamagedBinding = read.damaged != nil && read.damaged(pluginID, id)
	}
}

// connectionPlugins returns the plugins whose connections the host knows, and the plugins that are gone for good, that the topic names: all of them when it is empty. The
// plugins that are gone for good are taken: the writer is told of each once, and the host owes the history their closing from then on.
func (g *GraphIngest) connectionPlugins(topic string) ([]string, []string) {
	g.connectionListsMu.Lock()
	defer g.connectionListsMu.Unlock()
	known := g.listedPluginsLocked(topic)
	var gone []string
	for pluginID := range g.removedPlugins {
		if topic == "" || topic == pluginID {
			gone = append(gone, pluginID)
			delete(g.removedPlugins, pluginID)
		}
	}
	return known, gone
}

// listedPlugins returns the plugins whose connections the host knows that the topic names: all of them when it is empty. It takes nothing, as [GraphIngest.connectionPlugins] does.
func (g *GraphIngest) listedPlugins(topic string) []string {
	g.connectionListsMu.Lock()
	defer g.connectionListsMu.Unlock()
	return g.listedPluginsLocked(topic)
}

// listedPluginsLocked is listedPlugins with connectionListsMu held.
func (g *GraphIngest) listedPluginsLocked(topic string) []string {
	var known []string
	for pluginID := range g.connectionLists {
		if topic == "" || topic == pluginID {
			known = append(known, pluginID)
		}
	}
	return known
}

// chooseRecorded returns how many of the connections of a plugin the person records according to the switches, and the positions of the first limit of them by identifier, in that order, whatever
// order the plugin lists them in: it counts the rest and keeps nothing of them, so that a plugin with a great many connections costs no more than the bound. A connection that the person does not
// record is none of them, and the bound is decided after the reach, never before.
func chooseRecorded(pluginID string, connections []types.Connection, limit int, recording func(pluginID, connection string) bool) (int, []int) {
	chosen := make([]int, 0, min(limit, len(connections)))
	total := 0
	for i := range connections {
		id := connections[i].ID
		if id == "" || !recording(pluginID, id) {
			continue
		}
		total++
		at, _ := slices.BinarySearchFunc(chosen, id, func(held int, id string) int { return cmp.Compare(connections[held].ID, id) })
		if at >= limit {
			continue
		}
		if len(chosen) == limit {
			chosen = chosen[:limit-1]
		}
		chosen = slices.Insert(chosen, at, i)
	}
	return total, chosen
}

// recordedConnections returns how many connections of a plugin the person records according to the switches, and the first limit of them by identifier, whatever order the plugin lists them in
// (see [chooseRecorded]): it builds nothing for the rest, their keys included, so that a plugin with a great many connections costs no more than the bound, and a connection that the person does not
// record is no part of what it returns, counts or builds. A connection holds its configured keys always and the keys of its catalog while it is connected, the configured ones first, once each; prepare
// asks the key custody for its key, when a value of a sensitive kind is hashed.
func (g *GraphIngest) recordedConnections(
	pluginID string, limit int, recording func(pluginID, connection string) bool, prepare func() graphextract.KeyHasher,
) (int, []hostgraph.Connection) {
	connections := g.ctrl.getConnections(pluginID)
	total, chosen := chooseRecorded(pluginID, connections, limit, recording)
	policy := g.keyPolicy()
	recorded := make([]hostgraph.Connection, 0, len(chosen))
	for _, i := range chosen {
		id := connections[i].ID
		own, left, refused := configuredKeysOf(connections[i], policy, prepare)
		refers, leftReferences, refusedReferences := configuredReferencesOf(connections[i], policy, prepare)
		declared, withheld := g.identityOf(pluginID, id)
		recorded = append(recorded, hostgraph.Connection{
			ID: id, Name: g.ctrl.displayedName(pluginID, id, connections[i].Name), Keys: slices.Concat(own, declared), References: refers,
			Withheld: left + leftReferences + withheld, Refused: refused + refusedReferences,
		})
	}
	return total, recorded
}

// identityOf returns the keys that identify what a connection reaches, as its plugin declared them in the catalog the connection was last planned from, and how many of them
// were left out as sensitive: none for a connection that is not connected, which has no plan. These are the keys that exist while the connection is connected, and the history closes them when it
// is not; the keys that the plugin lists with the connection from its own configuration are known always, and are [configuredKeysOf].
func (g *GraphIngest) identityOf(pluginID, connection string) ([]graphhistory.Key, int) {
	held := g.connection(pluginID, connection)
	if held == nil {
		return nil, 0
	}
	held.mu.Lock()
	defer held.mu.Unlock()
	return held.plan.connectionKeys, held.plan.keysWithheld
}

// connectionKeysOf reads the keys that identify what a connection reaches from the catalog of its plugin, each written as its kind writes it. The declarations are held to
// the rules of the SDK (see [link.Validate]); a connection whose declarations break one has no key, and the error says so by its class. policy says which kinds are stored as a hash, and prepare what stores them
// (see [connectionKeysIn]).
func connectionKeysOf(pluginID string, catalog resourcev2.Catalog, policy *GraphKeyPolicy, prepare func() graphextract.KeyHasher) ([]graphhistory.Key, int, error) {
	if len(catalog.ConnectionKeys) == 0 {
		return nil, 0, nil
	}
	declarations := link.Declarations{Owner: pluginID, Kinds: catalog.KeyKinds, Types: nil, Connection: catalog.ConnectionKeys}
	if err := link.Validate(declarations); err != nil {
		return nil, 0, err
	}
	table, err := declarations.Table()
	if err != nil {
		return nil, 0, err
	}
	keys, withheld := connectionKeysIn(table, catalog.ConnectionKeys, policy, prepare)
	return keys, withheld, nil
}

// connectionKeysIn returns the keys a connection holds, each written as its kind of the table writes it, and how many it left out because the host could not store them. A value of a
// sensitive kind is stored as the keyed hash that the hasher makes of it, the one that the keys of the resources of the connection are stored with, so that the two compare as any two values of one kind. Whether a
// kind is sensitive is the policy's to say, as it is for the keys of the resources of the connection and of the members a walk reads. prepare makes ready what hashes, and is asked once, for the first value of a
// sensitive kind and for no other: a connection that holds none never touches the key custody. A value is left out, and counted, when there is no hasher or it has no key to hash with (the key custody of the host is
// not available): the plain value goes nowhere.
func connectionKeysIn(table *link.Table, declared []link.ConnectionKey, policy *GraphKeyPolicy, prepare func() graphextract.KeyHasher) ([]graphhistory.Key, int) {
	keys := make([]graphhistory.Key, 0, len(declared))
	withheld := 0
	hasher := preparingHasher{prepare: prepare, hasher: nil, asked: false}
	for _, key := range declared {
		kind, known := table.Lookup(key.Kind)
		if !known {
			continue
		}
		value, accepted := kind.Normalize(key.Value)
		if !accepted {
			continue
		}
		if policy.sensitive(kind) {
			hashed, hashes := hasher.Hash(kind.Name, value)
			if !hashes {
				withheld++
				continue
			}
			value = hashed
		}
		keys = append(keys, graphhistory.Key{Kind: kind.Name, Value: value, Relationship: ""})
	}
	return keys, withheld
}

// HostMarks counts what the host leaves out of what it records of itself, by why, for the status to show: the connections beyond the bounds of the writer, the keys of a
// sensitive kind that no node holds, the keys that a plugin listed from its own configuration and the core kinds refuse, and the members the history could not hold. It counts what the
// person records and the writer lists, and nothing of a connection that the person does not record. It tells no name and no value.
func (g *GraphIngest) HostMarks() hostgraph.Marks {
	var none hostgraph.Marks
	if g == nil {
		return none
	}
	if host := g.host.Load(); host != nil {
		return host.Marks()
	}
	return none
}

// ObserveHost says what the history reads of the host's own populations now: the types the writers have listed, in the environment the history named for the host, and the
// scopes of each they listed that a caller may read now. The host reads a connection's node only while the person records the connection, and that is asked here, at each
// call, of one reading of the switches for all the scopes: a switch that is turned off ends the reading at once, whatever the host has listed or not yet, and what the history
// holds of the node is read by nobody. A host with no writers, a history that is off and one that is being cleared read nothing of them.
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
	types := make([]access.Observed, 0, len(observed))
	recording := g.settings.Recording()
	for _, each := range observed {
		scopes := slices.DeleteFunc(each.Scopes, func(scope string) bool { return !hostReadable(recording, each.Type, scope) })
		if len(scopes) > 0 {
			types = append(types, access.Observed{Type: each.Type, Authority: access.HostAuthority, Environment: environment, Scopes: scopes})
		}
	}
	return access.Observation{Provider: access.HostPlugin, Types: types, Unobserved: nil}, nil
}

// hostReadable says whether a caller may read a population of the host environment, by the switches of the person as they were read. The node of a connection is read while
// the person records the connection.
func hostReadable(recording func(pluginID, connection string) bool, typ, scope string) bool {
	if typ != hostgraph.ConnectionType {
		return true
	}
	plugin, connection, ok := hostgraph.ConnectionOf(scope)
	return ok && recording(plugin, connection)
}

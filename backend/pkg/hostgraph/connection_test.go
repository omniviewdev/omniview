package hostgraph_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// connections is a source of connections the test fills. It answers as the host does: for the topic it is asked, at most the limit it is given of each plugin, and it says
// what it was asked.
type connections struct {
	mu      sync.Mutex
	plugins []hostgraph.PluginConnections
	topics  []string
	limits  []int
}

func (c *connections) set(plugins ...hostgraph.PluginConnections) {
	c.mu.Lock()
	c.plugins = plugins
	c.mu.Unlock()
}

func (c *connections) list(topic string, limit int) []hostgraph.PluginConnections {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.topics, c.limits = append(c.topics, topic), append(c.limits, limit)
	var listed []hostgraph.PluginConnections
	for _, plugin := range c.plugins {
		if topic != "" && topic != plugin.Plugin {
			continue
		}
		if plugin.Total == 0 {
			plugin.Total = len(plugin.Connections)
		}
		plugin.Connections = slices.Clone(plugin.Connections[:min(len(plugin.Connections), limit)])
		listed = append(listed, plugin)
	}
	return listed
}

func (c *connections) asked() ([]string, []int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.topics), slices.Clone(c.limits)
}

// plugins is the installed plugins of the test, which are not known until the test says so, as the plugin system has not initialized until the host is told.
type plugins struct {
	mu    sync.Mutex
	ids   map[string]struct{}
	known bool
}

func (p *plugins) set(ids ...string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ids, p.known = make(map[string]struct{}, len(ids)), true
	for _, id := range ids {
		p.ids[id] = struct{}{}
	}
}

func (p *plugins) installed() (map[string]struct{}, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.ids), p.known
}

// connectionRig is a host with the connection writer over the reference history, running.
type connectionRig struct {
	*rig
	source    *connections
	installed *plugins
}

func newConnectionRig(t *testing.T) *connectionRig {
	t.Helper()
	return newConnectionRigOver(t, newRecordingSink())
}

// newConnectionRigOver is a host over a history that an earlier run recorded into: it reads back what that run left.
func newConnectionRigOver(t *testing.T, sink *recordingSink) *connectionRig {
	t.Helper()
	gate, source, installed := newGate(), &connections{}, &plugins{}
	gate.history = sink
	host, err := hostgraph.New(sink, gate, logging.NewNop(), hostgraph.NewConnectionWriter(source.list, installed.installed))
	require.NoError(t, err)
	return &connectionRig{
		rig:    &rig{sink: sink, gate: gate, host: host, writer: nil, cancel: func() {}, done: make(chan struct{})},
		source: source, installed: installed,
	}
}

// waitEvents waits for the next n frames that end a listing or an observation, and returns them.
func (r *connectionRig) waitEvents(t *testing.T, n int) []call {
	t.Helper()
	events := make([]call, n)
	for i := range events {
		events[i] = r.sink.next(t)
	}
	return events
}

func (r *connectionRig) read(t *testing.T, query graphhistory.FindQuery) []graphhistory.Match {
	t.Helper()
	environment := r.host.Environment()
	require.NotEmpty(t, environment)
	query.Environment, query.Type = environment, hostgraph.ConnectionType
	query.Allow = []graphhistory.Population{{Environment: environment, Type: hostgraph.ConnectionType, Scope: ""}}
	result, err := r.sink.Find(context.Background(), query)
	require.NoError(t, err)
	return result.Matches
}

// live lists the connections that are live in the history, as "scope name", in the order the history lists them.
func (r *connectionRig) live(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, match := range r.read(t, graphhistory.FindQuery{}) {
		names = append(names, match.Ref.Scope+" "+match.Ref.Name)
	}
	return names
}

// removed lists the names of the connections whose nodes the history says were closed.
func (r *connectionRig) removed(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, match := range r.read(t, graphhistory.FindQuery{IncludeRemoved: true}) {
		if match.Removed {
			names = append(names, match.Ref.Name)
		}
	}
	return names
}

// scopes lists the scopes the host observes of the connections, sorted.
func (r *connectionRig) scopes() []string {
	_, observed := r.host.Observed()
	if len(observed) == 0 {
		return nil
	}
	return observed[0].Scopes
}

func sorted(values ...string) []string {
	slices.Sort(values)
	return values
}

func scope(plugin, connection string) string { return hostgraph.ConnectionScope(plugin, connection) }

// manyOf is a plugin that lists n connections, "c000" and on.
func manyOf(plugin string, n int) hostgraph.PluginConnections {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("c%03d", i)
	}
	return pluginOf(plugin, ids...)
}

func pluginOf(name string, ids ...string) hostgraph.PluginConnections {
	listed := make([]hostgraph.Connection, len(ids))
	for i, id := range ids {
		listed[i] = hostgraph.Connection{ID: id, Name: strings.ToUpper(id[:1]) + id[1:], Keys: nil, Withheld: 0}
	}
	return hostgraph.PluginConnections{Plugin: name, Total: 0, Connections: listed, Removed: false}
}

func TestConnectionScopeNamesThePluginAndTheConnectionAndNoOtherScopeDoes(t *testing.T) {
	for _, pair := range [][2]string{{"acme", "east"}, {"ac&me", "we=st x"}, {"acme", "é/ü?#"}, {"a", "plugin=b"}} {
		plugin, connection, ok := hostgraph.ConnectionOf(scope(pair[0], pair[1]))

		require.True(t, ok)
		assert.Equal(t, [2]string{plugin, connection}, pair)
	}
	for _, other := range []string{"", "plugin=acme", "connection=east", "connection=east&plugin=acme&zone=a", "plugin=acme&connection=east", "not a scope"} {
		_, _, ok := hostgraph.ConnectionOf(other)
		assert.False(t, ok, other)
	}
}

func TestConnectionWriterRecordsOneNodeInAPopulationOfItsOwnForEachConnection(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(
		hostgraph.PluginConnections{Plugin: "acme", Total: 0, Removed: false, Connections: []hostgraph.Connection{{ID: "east", Name: "East"}, {ID: "west", Name: "West"}}},
		hostgraph.PluginConnections{Plugin: "widgets", Total: 0, Removed: false, Connections: []hostgraph.Connection{{ID: "east", Name: "Also east"}}},
	)
	r.start(t)
	r.waitEvents(t, 3)
	r.settle()

	want := sorted(scope("acme", "east"), scope("acme", "west"), scope("widgets", "east"))
	assert.Equal(t, want, r.scopes(), "each connection is a population: what a caller may read of the host is decided for each")
	assert.Equal(t, []string{scope("acme", "east") + " acme/east", scope("widgets", "east") + " widgets/east", scope("acme", "west") + " acme/west"}, r.live(t),
		"one node for each connection, named by its plugin and its identifier")
	named := r.read(t, graphhistory.FindQuery{Labels: map[string]string{"name": "West"}})
	require.Len(t, named, 1)
	assert.Equal(t, "acme/west", named[0].Ref.Name, "the name a person sees is a label")
	bySource := r.read(t, graphhistory.FindQuery{Labels: map[string]string{"plugin": "widgets"}})
	require.Len(t, bySource, 1)
	assert.Equal(t, "widgets/east", bySource[0].Ref.Name, "and so is its plugin")
}

func TestConnectionWriterRecordsAConnectionThatIsAddedAndEndsOneThePluginNoLongerLists(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(pluginOf("acme", "east"))
	r.start(t)
	r.waitEvents(t, 1)
	r.settle()
	assert.Equal(t, []string{scope("acme", "east")}, r.scopes())

	r.source.set(pluginOf("acme", "east", "west"))
	r.host.WakeTopic("acme")
	r.waitEvents(t, 1)
	r.settle()
	assert.Equal(t, sorted(scope("acme", "east"), scope("acme", "west")), r.scopes(), "a connection that is added is recorded, and the one that did not change is not written again")

	// The plugin no longer lists east, or the person no longer records it: the writer ends its scope.
	r.source.set(pluginOf("acme", "west"))
	r.host.WakeTopic("acme")
	events := r.waitEvents(t, 2)
	r.settle()
	assert.Equal(t, []string{scope("acme", "east") + " acme/east"}, []string{events[0].population.Scope + " acme/east"}, "the population that ends is east's, and it is first")
	assert.Equal(t, call{kind: "end", population: events[0].population, complete: true}, events[0], "a complete listing of nothing closes its node")
	assert.Equal(t, call{kind: "reset", population: events[0].population, reason: graphhistory.ResetStopped}, events[1], "and nobody observes the population any more")
	assert.Equal(t, []string{scope("acme", "west") + " acme/west"}, r.live(t), "the node of a connection that ended is no longer live")
	assert.Equal(t, []string{"acme/east"}, r.removed(t), "and the history says it existed and was closed")
	assert.Equal(t, []string{scope("acme", "west")}, r.scopes())
	assert.Len(t, r.sink.of("ensure"), 1)
}

func TestConnectionWriterListsOnlyThePluginATopicNames(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(pluginOf("acme", "east"), pluginOf("widgets", "east"))
	r.start(t)
	r.waitEvents(t, 2)
	r.settle()
	ends := len(r.sink.of("end"))

	renamed := hostgraph.PluginConnections{Plugin: "widgets", Total: 0, Removed: false, Connections: []hostgraph.Connection{{ID: "east", Name: "Renamed", Keys: nil, Withheld: 0}}}
	r.source.set(pluginOf("acme", "east"), renamed)
	r.host.WakeTopic("widgets")
	r.waitEvents(t, 1)
	r.settle()

	assert.Len(t, r.sink.of("end"), ends+1, "one population was listed again: the plugin's that changed")
	topics, limits := r.source.asked()
	assert.Equal(t, []string{"", "widgets"}, topics, "the source was asked for the whole, and then for the plugin")
	assert.Equal(t, []int{hostgraph.MaxPerPlugin, hostgraph.MaxPerPlugin}, limits, "and never for more of a plugin than the writer records")
}

func TestConnectionWriterDoesNotVouchForAPluginTheSourceDoesNotName(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(pluginOf("acme", "east"), pluginOf("widgets", "east"))
	r.start(t)
	r.waitEvents(t, 2)

	// The plugin of acme is not running: nothing is said of what it holds.
	r.source.set(pluginOf("widgets", "east"))
	r.host.Wake()
	events := r.waitEvents(t, 1)
	r.settle()

	assert.Equal(t, call{
		kind: "reset", population: graphhistory.Population{Environment: r.host.Environment(), Type: hostgraph.ConnectionType, Scope: scope("acme", "east")}, reason: graphhistory.ResetStopped,
	}, events[0], "the writer does not vouch for the plugin: the host stops observing it and writes nothing of what it holds")
	assert.Equal(t, []string{scope("widgets", "east")}, r.scopes(), "what the host records of a plugin that does not run is read by nobody")
	assert.Equal(t, sorted(scope("acme", "east")+" acme/east", scope("widgets", "east")+" widgets/east"), sorted(r.live(t)...), "and stays as it was last seen: no node was closed")
	assert.Empty(t, r.removed(t))

	r.source.set(pluginOf("acme", "east"), pluginOf("widgets", "east"))
	r.host.WakeTopic("acme")
	r.waitEvents(t, 1)
	r.settle()
	assert.Equal(t, sorted(scope("acme", "east"), scope("widgets", "east")), r.scopes(), "the plugin lists again, and is read again")
}

func TestConnectionWriterEndsEveryConnectionOfAPluginThatIsGoneForGood(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(pluginOf("acme", "east", "west"), pluginOf("widgets", "east"))
	r.start(t)
	r.waitEvents(t, 3)

	gone := pluginOf("acme")
	gone.Removed = true
	r.source.set(gone, pluginOf("widgets", "east"))
	r.host.Wake()
	r.waitEvents(t, 4)
	r.settle()

	assert.Equal(t, []string{scope("widgets", "east") + " widgets/east"}, r.live(t), "no node of the plugin that was uninstalled stays live")
	assert.ElementsMatch(t, []string{"acme/east", "acme/west"}, r.removed(t))
	assert.Equal(t, []string{scope("widgets", "east")}, r.scopes())

	// The source goes on saying so until the plugin lists again: nothing more is written for it, and the plugin that stays is written again when it changed.
	ends := len(r.sink.of("end"))
	renamed := hostgraph.PluginConnections{Plugin: "widgets", Total: 0, Removed: false, Connections: []hostgraph.Connection{{ID: "east", Name: "Renamed", Keys: nil, Withheld: 0}}}
	r.source.set(gone, renamed)
	r.host.Wake()
	r.waitEvents(t, 1)
	r.settle()
	assert.Len(t, r.sink.of("end"), ends+1, "only the connection of the plugin that stays is listed again")
}

func TestConnectionWriterBoundsWhatItRecordsAndCountsWhatItLeavesOut(t *testing.T) {
	r := newConnectionRig(t)
	first := manyOf("a", hostgraph.MaxPerPlugin+5)
	first.Total = hostgraph.MaxPerPlugin + 5
	r.source.set(first, manyOf("b", hostgraph.MaxPerPlugin), manyOf("c", 10))
	r.start(t)
	r.waitEvents(t, hostgraph.MaxRecorded)
	r.settle()

	assert.Len(t, r.scopes(), hostgraph.MaxRecorded, "no more than the writer records in all: the first plugins keep their connections")
	begins, parts, ends := r.sink.of("begin"), r.sink.of("part"), r.sink.of("end")
	assert.Len(t, begins, hostgraph.MaxRecorded, "a connection beyond a bound has no population at all: no truncated listing is recorded")
	assert.Len(t, parts, hostgraph.MaxRecorded)
	for i, part := range parts {
		assert.Len(t, part.upserts, 1, "each population holds its one node")
		assert.True(t, ends[i].complete, "and each listing is complete: what a bound cuts is never claimed to be nothing")
	}
	assert.Equal(t, hostgraph.Marks{OverCap: 5 + 10, Withheld: 0, Invalid: 0}, r.host.Marks(), "what was left out is counted, and never named")
}

// Who is inside the bound is decided by the plugin and the connection, as a person reads them, and never by who was heard first: the plugin that lists last takes the place the
// plugin after it loses, and what a plugin frees goes to the one that was cut. What is left out is counted as it stands.
func TestConnectionWriterDecidesWhoIsInsideTheBoundByPluginAndConnectionAndRefillsWhatIsFreed(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(manyOf("b", hostgraph.MaxPerPlugin), manyOf("c", hostgraph.MaxPerPlugin))
	r.start(t)
	r.waitEvents(t, hostgraph.MaxRecorded)
	r.settle()
	require.Len(t, r.scopes(), hostgraph.MaxRecorded)
	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 0, Invalid: 0}, r.host.Marks())

	// A plugin that comes first in order lists last: it is inside, and the last connection of the plugin after the ones before it is not.
	r.source.set(manyOf("a", 1), manyOf("b", hostgraph.MaxPerPlugin), manyOf("c", hostgraph.MaxPerPlugin))
	r.host.WakeTopic("a")
	events := r.waitEvents(t, 3)
	r.settle()
	displaced := scope("c", fmt.Sprintf("c%03d", hostgraph.MaxPerPlugin-1))
	assert.Equal(t, call{kind: "end", population: events[0].population, complete: true}, events[0])
	assert.Equal(t, displaced, events[0].population.Scope, "the connection that falls outside the bound is closed first")
	assert.Equal(t, call{kind: "reset", population: events[0].population, reason: graphhistory.ResetStopped}, events[1])
	assert.Equal(t, call{kind: "end", population: events[2].population, complete: true}, events[2])
	assert.Equal(t, scope("a", "c000"), events[2].population.Scope, "and the one that takes its place is listed after it")
	assert.Len(t, r.scopes(), hostgraph.MaxRecorded)
	assert.NotContains(t, r.scopes(), displaced)
	displacedNode := r.read(t, graphhistory.FindQuery{IncludeRemoved: true, Name: "c/c127"})
	require.Len(t, displacedNode, 1)
	assert.True(t, displacedNode[0].Removed, "the history says that the node of the connection that fell outside was closed")
	assert.Equal(t, hostgraph.Marks{OverCap: 1, Withheld: 0, Invalid: 0}, r.host.Marks(), "what is left out is counted: the one connection")

	// The same connections are inside whatever the order the plugins were heard in.
	fresh := newConnectionRig(t)
	fresh.source.set(manyOf("a", 1), manyOf("b", hostgraph.MaxPerPlugin), manyOf("c", hostgraph.MaxPerPlugin))
	fresh.start(t)
	fresh.waitEvents(t, hostgraph.MaxRecorded)
	fresh.settle()
	assert.Equal(t, fresh.scopes(), r.scopes())

	// A plugin that lists none frees its place, and the plugin that was cut is given it, though the topic was not that plugin's.
	r.source.set(manyOf("a", 0), manyOf("b", hostgraph.MaxPerPlugin), manyOf("c", hostgraph.MaxPerPlugin))
	r.host.WakeTopic("a")
	events = r.waitEvents(t, 3)
	r.settle()
	assert.Equal(t, scope("a", "c000"), events[0].population.Scope, "the connection the plugin no longer lists is closed first")
	assert.Equal(t, displaced, events[2].population.Scope, "and the freed place is given to the connection that was cut")
	freedNode := r.read(t, graphhistory.FindQuery{IncludeRemoved: true, Name: "a/c000"})
	require.Len(t, freedNode, 1)
	assert.True(t, freedNode[0].Removed, "the connection the plugin no longer lists is closed")
	recorded := r.read(t, graphhistory.FindQuery{IncludeRemoved: true, Name: "c/c127"})
	require.Len(t, recorded, 1)
	assert.False(t, recorded[0].Removed, "and the connection that was cut is recorded again")
	assert.Len(t, r.scopes(), hostgraph.MaxRecorded)
	assert.Contains(t, r.scopes(), displaced)
	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 0, Invalid: 0}, r.host.Marks(), "and nothing is left out any more")
}

// The history keeps live state for good, and a run of the host forgets what it listed. The next run reads back what the history holds from the runs before, and ends what no plugin
// that is installed lists any more: a connection that was deleted, one the person no longer records, and every connection of a plugin that was uninstalled while the host was not
// running.
func TestConnectionWriterEndsWhatAnEarlierRunLeftThatNoInstalledPluginListsAnyMore(t *testing.T) {
	first := newConnectionRig(t)
	first.source.set(pluginOf("acme", "east", "west"), pluginOf("widgets", "east"), pluginOf("gadgets", "north"))
	first.start(t)
	first.waitEvents(t, 4)
	first.settle()
	first.stop()
	first.waitEvents(t, 4)
	require.Len(t, first.live(t), 4, "the run ended and every node it recorded is still live")

	second := newConnectionRigOver(t, first.sink)
	second.installed.set("acme", "gadgets")
	second.source.set(pluginOf("acme", "east"), pluginOf("gadgets"))
	second.start(t)
	second.waitEvents(t, 7)
	second.settle()

	assert.Equal(t, []string{scope("acme", "east") + " acme/east"}, second.live(t), "only what a plugin that is installed lists is live")
	assert.ElementsMatch(t, []string{"acme/west", "widgets/east", "gadgets/north"}, second.removed(t),
		"a connection that was deleted, a plugin that was uninstalled and a connection that is no longer recorded are closed")
}

// A plugin that has not started is no plugin that is gone: until the plugin system has said which plugins are installed, nothing of a plugin that does not run is closed, and
// when it has, what is not installed is.
func TestConnectionWriterClosesNothingOfAPluginThatDoesNotRunUntilThePluginSystemHasInitialized(t *testing.T) {
	first := newConnectionRig(t)
	first.source.set(pluginOf("acme", "east"), pluginOf("widgets", "east"))
	first.start(t)
	first.waitEvents(t, 2)
	first.settle()
	first.stop()
	first.waitEvents(t, 2)

	second := newConnectionRigOver(t, first.sink)
	second.source.set(pluginOf("acme", "east"))
	second.start(t)
	second.waitEvents(t, 1)
	second.settle()
	assert.Len(t, second.live(t), 2, "the plugin of widgets has not started: what was recorded of it stays")
	assert.Empty(t, second.removed(t))

	second.installed.set("acme")
	second.host.Wake()
	second.waitEvents(t, 2)
	second.settle()

	assert.Equal(t, []string{scope("acme", "east") + " acme/east"}, second.live(t), "and when the plugin system says it is not installed, it is closed")
	assert.Equal(t, []string{"widgets/east"}, second.removed(t))
}

// A listing that the history refuses while the host closes what a plugin that was uninstalled held is not lost: the host owes the history that closing until it has taken it.
func TestConnectionWriterKeepsTheClosingOfAPluginUntilTheHistoryHasTakenIt(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(pluginOf("acme", "east", "west"), pluginOf("widgets", "east"))
	r.start(t)
	r.waitEvents(t, 3)
	r.settle()
	var once sync.Once
	r.sink.fail = func(kind string) error {
		var err error
		if kind == "begin" {
			once.Do(func() { err = graphhistory.ErrRelist })
		}
		return err
	}

	gone := pluginOf("acme")
	gone.Removed = true
	r.source.set(gone, pluginOf("widgets", "east"))
	r.host.WakeTopic("acme")
	for _, lost := range r.waitEvents(t, 3) {
		assert.Equal(t, call{kind: "reset", population: lost.population, reason: graphhistory.ResetContinuityLost}, lost, "the host says it lost its place")
	}
	r.gate.waitStarted(t)
	assert.Len(t, r.live(t), 3, "nothing was closed yet: the history refused the first closing")

	r.gate.fire()
	r.waitEvents(t, 5)
	r.settle()

	assert.Equal(t, []string{scope("widgets", "east") + " widgets/east"}, r.live(t), "the closing that was refused is tried again: no node of the plugin stays live")
	assert.ElementsMatch(t, []string{"acme/east", "acme/west"}, r.removed(t))
}

func TestConnectionWriterRecordsTheKeysOfWhatAConnectionReachesAsKeysItHolds(t *testing.T) {
	r := newConnectionRig(t)
	cluster := graphhistory.Key{Kind: "acme.cluster", Value: "cluster-1", Relationship: ""}
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Total: 0, Removed: false, Connections: []hostgraph.Connection{
		{ID: "east", Name: "East", Withheld: 0, Keys: []graphhistory.Key{
			cluster,
			cluster,
			{Kind: "acme.account", Value: "9000", Relationship: ""},
			{Kind: "acme.cluster", Value: "cluster-2", Relationship: "uses"},
			{Kind: "@acme.cluster", Value: "reserved", Relationship: ""},
			{Kind: "acme.cluster", Value: "", Relationship: ""},
		}},
		{ID: "west", Name: "West", Keys: nil, Withheld: 0},
	}})
	r.start(t)
	r.waitEvents(t, 2)

	byName := map[string]graphhistory.Upsert{}
	for _, part := range r.sink.of("part") {
		for _, member := range part.upserts {
			byName[member.Name] = member
		}
	}
	assert.Equal(t, []graphhistory.Key{cluster, {Kind: "acme.account", Value: "9000", Relationship: ""}}, byName["acme/east"].Keys,
		"the connection holds each key once; a reference, a reserved kind and an empty value are left out")
	assert.Empty(t, byName["acme/west"].Keys)
	holders := r.read(t, graphhistory.FindQuery{Key: cluster})
	require.Len(t, holders, 1)
	assert.Equal(t, "acme/east", holders[0].Ref.Name, "a key of a connection finds the connection, and what else holds it")
}

// The host answers with the keys that it listed last, and says when they are others, whatever the history was given of them: a listing past the updates of an interval waits, and the answer does not.
func TestTheHostSaysWhenTheConnectionsItListsHoldOtherKeys(t *testing.T) {
	r := newConnectionRig(t)
	list := func(name, cluster string) {
		r.source.set(hostgraph.PluginConnections{Plugin: "acme", Connections: []hostgraph.Connection{
			{ID: "east", Name: name, Keys: []graphhistory.Key{{Kind: "acme.cluster", Value: cluster}}}, {ID: "west", Name: "West"},
		}})
		r.host.WakeTopic("acme")
		r.settle()
	}
	keyed := func(cluster string) []hostgraph.Node {
		return []hostgraph.Node{{Type: hostgraph.ConnectionType, Scope: scope("acme", "east"), Name: "acme/east", Keys: []graphhistory.Key{{Kind: "acme.cluster", Value: cluster}}}}
	}
	r.source.set(pluginOf("acme", "west"))
	r.start(t)
	r.settle()
	assert.Zero(t, r.gate.keysChanged.Load(), "no connection carries a key")

	list("East", "cluster-1")
	assert.Equal(t, keyed("cluster-1"), r.host.Keyed())
	assert.EqualValues(t, 1, r.gate.keysChanged.Load())
	list("East", "cluster-1")
	list("The east", "cluster-1")
	assert.EqualValues(t, 1, r.gate.keysChanged.Load(), "another name is no other key")
	for i := range hostgraph.ChangesPerInterval {
		list("East "+strconv.Itoa(i), "cluster-1")
	}
	parts := len(r.sink.of("part"))
	list("East", "cluster-2")
	assert.Len(t, r.sink.of("part"), parts, "the listing waits for the interval")
	assert.Equal(t, keyed("cluster-2"), r.host.Keyed())
	assert.EqualValues(t, 2, r.gate.keysChanged.Load())
	list("East", "cluster-1")
	assert.EqualValues(t, 3, r.gate.keysChanged.Load(), "and what is taken back is said too")

	r.source.set(pluginOf("acme", "west"))
	r.host.WakeTopic("acme")
	r.settle()
	assert.Empty(t, r.host.Keyed(), "a connection that ended is not joined")
	assert.EqualValues(t, 4, r.gate.keysChanged.Load())
}

func TestConnectionWriterCountsTheKeysTheSourceWithheldAndRecordsNoValueOfThem(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Total: 0, Removed: false, Connections: []hostgraph.Connection{
		{ID: "east", Name: "East", Keys: nil, Withheld: 2}, {ID: "west", Name: "West", Keys: nil, Withheld: 1},
	}})
	r.start(t)
	r.waitEvents(t, 2)
	r.settle()

	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 3, Invalid: 0}, r.host.Marks(), "the keys that were left out are counted")
	for _, part := range r.sink.of("part") {
		for _, member := range part.upserts {
			assert.Empty(t, member.Keys, "and no node holds one")
		}
	}
}

func TestConnectionWriterRecordsNoConnectionWithoutAnIdentifierAndNoPluginWithoutAName(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(
		hostgraph.PluginConnections{Plugin: "acme", Total: 0, Removed: false, Connections: []hostgraph.Connection{
			{ID: "", Name: "Nameless", Keys: nil, Withheld: 0}, {ID: "east", Name: "East", Keys: nil, Withheld: 0}, {ID: "east", Name: "East again", Keys: nil, Withheld: 0},
		}},
		hostgraph.PluginConnections{Plugin: "", Total: 0, Removed: false, Connections: []hostgraph.Connection{{ID: "orphan", Name: "Orphan", Keys: nil, Withheld: 0}}},
	)
	r.start(t)
	r.waitEvents(t, 1)
	r.settle()

	assert.Equal(t, []string{scope("acme", "east") + " acme/east"}, r.live(t), "a connection that is named twice is one node")
	assert.Len(t, r.sink.of("end"), 1, "and a plugin with no name is no population")
}

func TestConnectionWriterWithholdsTheNameThatHoldsAControlCharacterAndCutsALongOne(t *testing.T) {
	r := newConnectionRig(t)
	long := strings.Repeat("é", graphhistory.MaxNameBytes)
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Total: 0, Removed: false, Connections: []hostgraph.Connection{
		{ID: "controlled", Name: "East\x1b[31m", Keys: nil, Withheld: 0}, {ID: "long", Name: long, Keys: nil, Withheld: 0}, {ID: "plain", Name: "Plain", Keys: nil, Withheld: 0},
	}})
	r.start(t)
	r.waitEvents(t, 3)

	byName := map[string]graphhistory.Upsert{}
	for _, part := range r.sink.of("part") {
		for _, member := range part.upserts {
			byName[member.Name] = member
		}
	}
	require.Len(t, byName, 3)
	controlled := byName["acme/controlled"]
	assert.NotContains(t, controlled.Labels, "name", "a name with a control character is not text a person reads in a history")
	assert.Equal(t, []string{"name"}, controlled.WithheldLabels, "its key is kept, so that a name that is withheld is told from none")
	assert.Equal(t, "acme", controlled.Labels["plugin"])
	assert.Len(t, byName["acme/long"].Labels["name"], graphhistory.MaxNameBytes, "a long name is cut at a character, and recorded")
	assert.True(t, strings.HasPrefix(long, byName["acme/long"].Labels["name"]))
	assert.Equal(t, "Plain", byName["acme/plain"].Labels["name"])
}

func TestConnectionWriterRecordsNothingThatAConnectionIsMadeOfBeyondItsPluginItsNameAndItsKeys(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Total: 0, Removed: false, Connections: []hostgraph.Connection{
		{ID: "east", Name: "East", Keys: []graphhistory.Key{{Kind: "acme.cluster", Value: "cluster-1", Relationship: ""}}, Withheld: 0},
	}})
	r.start(t)
	r.waitEvents(t, 1)

	member := r.sink.of("part")[0].upserts[0]
	assert.Equal(t, map[string]string{"plugin": "acme", "name": "East"}, member.Labels)
	assert.Empty(t, member.Attributes, "no fact, and so no credential and no path")
	assert.Empty(t, member.Edges)
	assert.Empty(t, member.Incarnation)
	assert.Empty(t, member.SourceRevision)
}

// A connection holds the keys its plugin lists from its own configuration and the keys its catalog declares: the source gives the configured ones first, a key that both give is one, and a
// node holds at most as many keys as a resource carries, so that what the bound cuts is the catalog's keys, which exist only while the connection is connected.
func TestConnectionWriterHoldsAKeyOnceThatBothSourcesGiveAndKeepsTheConfiguredKeysInsideTheBound(t *testing.T) {
	r := newConnectionRig(t)
	configured := []graphhistory.Key{{Kind: "acme.origin", Value: "https://east.acme.test", Relationship: ""}, {Kind: "acme.authority", Value: "a1", Relationship: ""}}
	catalog := []graphhistory.Key{configured[0], {Kind: "acme.cluster", Value: "cluster-1", Relationship: ""}}
	var many []graphhistory.Key
	for i := range graphhistory.MaxKeys {
		many = append(many, graphhistory.Key{Kind: "acme.serial", Value: fmt.Sprintf("configured-%02d", i), Relationship: ""})
	}
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Total: 0, Removed: false, Connections: []hostgraph.Connection{
		{ID: "east", Name: "East", Keys: slices.Concat(configured, catalog), Withheld: 0, Refused: 0},
		{ID: "west", Name: "West", Keys: slices.Concat(many, []graphhistory.Key{{Kind: "acme.cluster", Value: "cluster-3", Relationship: ""}}), Withheld: 0, Refused: 0},
	}})
	r.start(t)
	r.waitEvents(t, 2)

	byName := map[string]graphhistory.Upsert{}
	for _, part := range r.sink.of("part") {
		for _, member := range part.upserts {
			byName[member.Name] = member
		}
	}
	assert.Equal(t, []graphhistory.Key{configured[0], configured[1], catalog[1]}, byName["acme/east"].Keys, "the configured keys come first, and the key that the catalog gives again is not held twice")
	assert.Len(t, byName["acme/west"].Keys, graphhistory.MaxKeys, "a node holds at most as many keys as a resource carries")
	assert.Equal(t, many, byName["acme/west"].Keys, "and what the bound leaves out is what comes last: the keys of the catalog")
}

// What the source left out of a connection because the core kinds refuse it is counted for the connections that are listed and for no other, and the count carries no name and no value.
func TestConnectionWriterCountsTheConfiguredKeysTheSourceRefusedForTheConnectionsItListsOnly(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Total: 0, Removed: false, Connections: []hostgraph.Connection{
		{ID: "east", Name: "East", Keys: nil, Withheld: 1, Refused: 2}, {ID: "west", Name: "West", Keys: nil, Withheld: 0, Refused: 1},
	}})
	r.start(t)
	r.waitEvents(t, 2)
	r.settle()

	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 1, Invalid: 0, KeysRefused: 3}, r.host.Marks(), "the keys that were refused are counted, apart from the keys that were withheld")

	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Total: 0, Removed: false, Connections: []hostgraph.Connection{{ID: "east", Name: "East", Keys: nil, Withheld: 1, Refused: 2}}})
	r.host.WakeTopic("acme")
	r.waitEvents(t, 2)
	r.settle()

	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 1, Invalid: 0, KeysRefused: 2}, r.host.Marks(), "a connection that the source no longer lists is no part of the count")
}

// A node holds as many keys as a resource: those that the connection holds come first, so that what it refers to never takes
// their place. A value that is listed to refer to and names no relationship is no key that the connection holds.
func TestConnectionWriterKeepsTheHeldKeysBeforeTheReferencesAtTheBound(t *testing.T) {
	r := newConnectionRig(t)
	key := func(value, relationship string) graphhistory.Key {
		return graphhistory.Key{Kind: "acme.serial", Value: value, Relationship: relationship}
	}
	var held []graphhistory.Key
	for i := range graphhistory.MaxKeys - 1 {
		held = append(held, key(fmt.Sprintf("held-%02d", i), ""))
	}
	first, second := key("first", "authenticates_with"), key("second", "authenticates_with")
	unnamed := key("unnamed", "")
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Total: 0, Removed: false, Connections: []hostgraph.Connection{
		{ID: "east", Name: "East", Keys: held, References: []graphhistory.Key{unnamed, first, second}},
	}})
	r.installed.set("acme")
	r.start(t)
	r.waitEvents(t, 1)
	r.settle()

	for _, kept := range []graphhistory.Key{held[0], held[len(held)-1], first} {
		assert.Len(t, r.read(t, graphhistory.FindQuery{Key: kept}), 1, kept.Value)
	}
	for _, left := range []graphhistory.Key{second, unnamed} {
		assert.Empty(t, r.read(t, graphhistory.FindQuery{Key: left}), left.Value)
	}
}

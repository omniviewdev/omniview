package hostgraph_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// connections is a source of connections the test fills.
type connections struct {
	mu      sync.Mutex
	plugins []hostgraph.PluginConnections
}

func (c *connections) set(plugins ...hostgraph.PluginConnections) {
	c.mu.Lock()
	c.plugins = plugins
	c.mu.Unlock()
}

func (c *connections) list() []hostgraph.PluginConnections {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]hostgraph.PluginConnections(nil), c.plugins...)
}

// connectionRig is a host with the connection writer over the reference history, running.
type connectionRig struct {
	*rig
	source *connections
}

func newConnectionRig(t *testing.T) *connectionRig {
	t.Helper()
	sink, gate, source := newRecordingSink(), newGate(), &connections{}
	host, err := hostgraph.New(sink, gate, logging.NewNop(), hostgraph.NewConnectionWriter(source.list))
	require.NoError(t, err)
	return &connectionRig{
		rig:    &rig{sink: sink, gate: gate, host: host, writer: nil, cancel: func() {}, done: make(chan struct{})},
		source: source,
	}
}

func (r *connectionRig) read(t *testing.T, query graphhistory.FindQuery) []graphhistory.Match {
	t.Helper()
	environment := r.host.Environment()
	require.NotEmpty(t, environment)
	query.Allow = []graphhistory.Population{{Environment: environment, Type: hostgraph.ConnectionType, Scope: ""}}
	result, err := r.sink.Find(context.Background(), query)
	require.NoError(t, err)
	return result.Matches
}

func (r *connectionRig) live(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, match := range r.read(t, graphhistory.FindQuery{Environment: r.host.Environment(), Type: hostgraph.ConnectionType, Scope: ""}) {
		names = append(names, match.Ref.Scope+" "+match.Ref.Name)
	}
	return names
}

func TestConnectionWriterRecordsOneNodeForEachConnectionOfEachPlugin(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(
		hostgraph.PluginConnections{Plugin: "acme", Connections: []hostgraph.Connection{{ID: "east", Name: "East"}, {ID: "west", Name: "West"}}},
		hostgraph.PluginConnections{Plugin: "widgets", Connections: []hostgraph.Connection{{ID: "east", Name: "Also east"}}},
	)
	r.start(t)
	r.sink.next(t)
	r.sink.next(t)

	assert.Equal(t, []string{scopeOf("acme") + " acme/east", scopeOf("acme") + " acme/west", scopeOf("widgets") + " widgets/east"}, r.live(t),
		"one node for each connection, named by its plugin and its identifier, in the scope of its plugin")
	named := r.read(t, graphhistory.FindQuery{Environment: r.host.Environment(), Type: hostgraph.ConnectionType, Labels: map[string]string{"name": "West"}})
	require.Len(t, named, 1)
	assert.Equal(t, "acme/west", named[0].Ref.Name, "the name a person sees is a label")
	bySource := r.read(t, graphhistory.FindQuery{Environment: r.host.Environment(), Type: hostgraph.ConnectionType, Labels: map[string]string{"plugin": "widgets"}})
	require.Len(t, bySource, 1)
	assert.Equal(t, "widgets/east", bySource[0].Ref.Name, "and so is its plugin")
}

func TestConnectionWriterRecordsAConnectionThatIsAddedAndClosesOneThatIsRemoved(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Connections: []hostgraph.Connection{{ID: "east", Name: "East"}}})
	r.start(t)
	r.sink.next(t)
	assert.Equal(t, []string{scopeOf("acme") + " acme/east"}, r.live(t))

	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Connections: []hostgraph.Connection{{ID: "east", Name: "East"}, {ID: "west", Name: "West"}}})
	r.host.Wake()
	r.sink.next(t)
	assert.Equal(t, []string{scopeOf("acme") + " acme/east", scopeOf("acme") + " acme/west"}, r.live(t), "a connection that is added is recorded")

	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Connections: []hostgraph.Connection{{ID: "west", Name: "West"}}})
	r.host.Wake()
	r.sink.next(t)
	assert.Equal(t, []string{scopeOf("acme") + " acme/west"}, r.live(t), "a connection that is removed is no longer live")
	removed := r.read(t, graphhistory.FindQuery{Environment: r.host.Environment(), Type: hostgraph.ConnectionType, IncludeRemoved: true})
	require.Len(t, removed, 2)
	assert.True(t, removed[0].Removed, "but the history says it existed: acme/east is the removed one")
	assert.Equal(t, "acme/east", removed[0].Ref.Name)
	assert.Len(t, r.sink.of("ensure"), 1)
}

func TestConnectionWriterRecordsTheKeysOfWhatAConnectionReachesAsKeysItHolds(t *testing.T) {
	r := newConnectionRig(t)
	cluster := graphhistory.Key{Kind: "acme.cluster", Value: "cluster-1"}
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Connections: []hostgraph.Connection{
		{ID: "east", Name: "East", Keys: []graphhistory.Key{
			cluster,
			cluster,
			{Kind: "acme.account", Value: "9000"},
			{Kind: "acme.cluster", Value: "cluster-2", Relationship: "uses"},
			{Kind: "@acme.cluster", Value: "reserved"},
			{Kind: "acme.cluster", Value: ""},
		}},
		{ID: "west", Name: "West"},
	}})
	r.start(t)
	r.sink.next(t)

	told := r.sink.of("part")
	require.Len(t, told, 1)
	byName := map[string]graphhistory.Upsert{}
	for _, member := range told[0].upserts {
		byName[member.Name] = member
	}
	assert.Equal(t, []graphhistory.Key{cluster, {Kind: "acme.account", Value: "9000"}}, byName["acme/east"].Keys,
		"the connection holds each key once; a reference, a reserved kind and an empty value are left out")
	assert.Empty(t, byName["acme/west"].Keys)
	holders := r.read(t, graphhistory.FindQuery{Key: cluster})
	require.Len(t, holders, 1)
	assert.Equal(t, "acme/east", holders[0].Ref.Name, "a key of a connection finds the connection, and what else holds it")
}

func TestConnectionWriterRecordsNoConnectionWithoutAnIdentifierAndNoPluginWithoutAName(t *testing.T) {
	r := newConnectionRig(t)
	r.source.set(
		hostgraph.PluginConnections{Plugin: "acme", Connections: []hostgraph.Connection{{ID: "", Name: "Nameless"}, {ID: "east", Name: "East"}}},
		hostgraph.PluginConnections{Plugin: "", Connections: []hostgraph.Connection{{ID: "orphan", Name: "Orphan"}}},
	)
	r.start(t)
	r.sink.next(t)

	assert.Equal(t, []string{scopeOf("acme") + " acme/east"}, r.live(t))
	assert.Len(t, r.sink.of("end"), 1, "and a plugin with no name is no population")
}

func TestConnectionWriterWithholdsTheNameThatHoldsAControlCharacterAndCutsALongOne(t *testing.T) {
	r := newConnectionRig(t)
	long := strings.Repeat("é", graphhistory.MaxNameBytes)
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Connections: []hostgraph.Connection{
		{ID: "controlled", Name: "East\x1b[31m"}, {ID: "long", Name: long}, {ID: "plain", Name: "Plain"},
	}})
	r.start(t)
	r.sink.next(t)

	told := r.sink.of("part")
	require.Len(t, told, 1)
	byName := map[string]graphhistory.Upsert{}
	for _, member := range told[0].upserts {
		byName[member.Name] = member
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
	r.source.set(hostgraph.PluginConnections{Plugin: "acme", Connections: []hostgraph.Connection{{ID: "east", Name: "East", Keys: []graphhistory.Key{{Kind: "acme.cluster", Value: "cluster-1"}}}}})
	r.start(t)
	r.sink.next(t)

	member := r.sink.of("part")[0].upserts[0]
	assert.Equal(t, map[string]string{"plugin": "acme", "name": "East"}, member.Labels)
	assert.Empty(t, member.Attributes, "no fact, and so no credential and no path")
	assert.Empty(t, member.Edges)
	assert.Empty(t, member.Incarnation)
	assert.Empty(t, member.SourceRevision)
}

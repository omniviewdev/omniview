package graphquery

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdklink "github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/link/linktest"
)

// The connections of the estate, through the hub: a connection to the cluster is the cluster of the cloud, a second context on that cluster is one target with the first, and the cluster is under the connection of
// its account. The connections and the links that they must make are the estate's (graphhistorytest), the nodes are what the host's connection writer lists of them, and the keys of each side are captured from
// the plugin that states them: those of a kubeconfig from the golden of the plugin that reads it (the connection proof's capture), those of the connection of the account and of the cluster from the captures of
// this test's package. No key is written here, and no plugin is named.

// The captures of the connection proof: the keys that the plugin of the kubeconfig lists with the connection of the estate's kubeconfig, by the name of its context, and the connections that the plugin of the
// account lists, with their keys.
const (
	clusterConnectionKeysFile = "../plugin/resource/testdata/connection-proof/cluster-connection-keys.json"
	cloudConnectionsFile      = "../plugin/resource/testdata/connection-proof/cloud-connections.json"
)

const hostEnvironment = "host-environment"

// connectedClusterUID stands for the identity of the cluster that a connected connection's catalog adds: nothing else of the estate holds it.
const connectedClusterUID = "0a1b2c3d-4e5f-4071-8293-a4b5c6d7e8f9"

// connectionProof is the estate proof with what its connections hold: the keys a plugin lists with a connection from its configuration, and those its catalog adds while the connection is connected.
type connectionProof struct {
	*estateProof
	configured, catalog map[string][]sdklink.ConnectionKey
}

func loadConnectionProof(t *testing.T) connectionProof {
	t.Helper()
	proof := connectionProof{estateProof: loadEstateProof(t), configured: map[string][]sdklink.ConnectionKey{}, catalog: map[string][]sdklink.ConnectionKey{}}
	estate := proof.estate

	raw, err := os.ReadFile(clusterConnectionKeysFile)
	require.NoError(t, err)
	var golden struct {
		Contexts map[string][]sdklink.ConnectionKey `json:"contexts"`
	}
	require.NoError(t, json.Unmarshal(raw, &golden))
	fromKubeconfig := golden.Contexts[estate.Connection.ID]
	require.NotEmpty(t, fromKubeconfig, "the capture holds the keys of the estate's connection")
	// The second context names the very cluster entry of the first (the estate's own test holds them equal), and the keys are read from that entry alone.
	proof.configured[estate.Connection.ResourceID()] = fromKubeconfig
	proof.configured[estate.SecondConnection.ResourceID()] = fromKubeconfig
	for _, connection := range []graphhistorytest.EstateConnection{estate.Connection, estate.SecondConnection} {
		proof.catalog[connection.ResourceID()] = []sdklink.ConnectionKey{{Kind: sdklink.KindK8sCluster, Value: connectedClusterUID}}
	}

	// The connection of the account lists no account from its configuration: it holds its account only from its catalog.
	raw, err = os.ReadFile(cloudConnectionsFile)
	require.NoError(t, err)
	var listed []struct {
		ID   string                  `json:"id"`
		Keys []sdklink.ConnectionKey `json:"keys"`
	}
	require.NoError(t, json.Unmarshal(raw, &listed))
	found := false
	for _, one := range listed {
		if one.ID == estate.CloudConnection.ID {
			proof.configured[estate.CloudConnection.ResourceID()], found = one.Keys, true
		}
	}
	require.True(t, found, "the plugin lists the connection of the estate")

	var manifest struct {
		Plugins map[string]estatePlugin `json:"plugins"`
	}
	readEstateFile(t, "manifest.json", &manifest)
	var declared struct {
		ConnectionKeys []sdklink.ConnectionKey `json:"connectionKeys"`
	}
	readEstateFile(t, manifest.Plugins[estate.CloudConnection.Plugin].Declarations, &declared)
	require.NotEmpty(t, declared.ConnectionKeys)
	proof.catalog[estate.CloudConnection.ResourceID()] = declared.ConnectionKeys
	return proof
}

// connectionState says which connections are connected.
type connectionState struct{ clusterConnected, cloudConnected bool }

func (p connectionProof) keysIn(state connectionState) map[string][]sdklink.ConnectionKey {
	held := make(map[string][]sdklink.ConnectionKey)
	for _, connection := range p.estate.Connections() {
		id := connection.ResourceID()
		held[id] = slices.Clone(p.configured[id])
		connected := state.clusterConnected
		if connection.Plugin == p.estate.CloudConnection.Plugin {
			connected = state.cloudConnected
		}
		if connected {
			held[id] = append(held[id], p.catalog[id]...)
		}
	}
	return held
}

// nodes are the nodes of the connections of the recorded plugins, as the host's connection writer lists them with the keys they hold.
func (p connectionProof) nodes(t *testing.T, recorded []string, keys map[string][]sdklink.ConnectionKey) []linktest.Resource {
	t.Helper()
	byPlugin := make(map[string]*hostgraph.PluginConnections)
	installed := make(map[string]struct{})
	ids := make(map[string]bool)
	for _, connection := range p.estate.Connections() {
		if !slices.Contains(recorded, connection.Plugin) {
			continue
		}
		held := make([]graphhistory.Key, 0, len(keys[connection.ResourceID()]))
		for _, key := range keys[connection.ResourceID()] {
			kind, known := sdklink.Core().Lookup(key.Kind)
			require.True(t, known, key.Kind)
			value, accepted := kind.Normalize(key.Value)
			require.True(t, accepted, key.Kind)
			held = append(held, graphhistory.Key{Kind: kind.Name, Value: value, Relationship: ""})
		}
		plugin := byPlugin[connection.Plugin]
		if plugin == nil {
			plugin = &hostgraph.PluginConnections{Plugin: connection.Plugin, Total: 0, Connections: nil, Removed: false}
			byPlugin[connection.Plugin] = plugin
			installed[connection.Plugin] = struct{}{}
		}
		plugin.Total++
		plugin.Connections = append(plugin.Connections, hostgraph.Connection{ID: connection.ID, Name: connection.Name, Keys: held})
		ids[connection.ResourceID()] = true
	}
	writer := hostgraph.NewConnectionWriter(func(string, int) []hostgraph.PluginConnections {
		var out []hostgraph.PluginConnections
		for _, plugin := range byPlugin {
			out = append(out, *plugin)
		}
		return out
	}, func() (map[string]struct{}, bool) { return installed, true })
	listings, err := writer.Lists(t.Context(), "")
	require.NoError(t, err)

	var nodes []linktest.Resource
	for _, listing := range listings {
		require.Equal(t, hostgraph.Listed, listing.Fate)
		for _, member := range listing.Members {
			node := linktest.Resource{
				ID: access.HostPlugin + "/" + hostgraph.ConnectionType + "/" + member.Name, Plugin: access.HostPlugin, Environment: hostEnvironment,
				Type: hostgraph.ConnectionType, Name: member.Name,
			}
			require.True(t, ids[node.ID], "the writer names %s as the estate does", node.ID)
			for _, key := range member.Keys {
				node.Keys = append(node.Keys, linktest.Key{Key: sdklink.Key{Kind: key.Kind, Value: key.Value, Relationship: key.Relationship}})
			}
			nodes = append(nodes, node)
		}
	}
	require.Len(t, nodes, len(ids), "every recorded connection has its node")
	return nodes
}

// isConnection says that an end of a link is the node of a connection.
func isConnection(id string) bool {
	return strings.HasPrefix(id, access.HostPlugin+"/"+hostgraph.ConnectionType+"/")
}

// rows are the links that the estate says the connections make and the hub joins today, among the resources of a world, while the connection of the account is or is not connected.
func (p connectionProof) rows(world []linktest.Resource, cloudConnected bool) []graphhistorytest.EstateLink {
	held := make(map[string]bool, len(world))
	for i := range world {
		held[world[i].ID] = true
	}
	var rows []graphhistorytest.EstateLink
	for _, row := range p.estate.Links {
		if row.Phase != "L5" || !held[row.From] || !held[row.To] {
			continue
		}
		if !cloudConnected && slices.Contains(row.Via, sdklink.KindAWSAccount) {
			continue
		}
		rows = append(rows, row)
	}
	return rows
}

// written writes the rows of the estate as the links of an answer, each made by the rule that the host derives for its kinds.
func (p connectionProof) written(t *testing.T, rows []graphhistorytest.EstateLink) []string {
	t.Helper()
	var links []string
	for _, row := range rows {
		at := slices.IndexFunc(p.rules, func(rule linktest.Rule) bool {
			if len(row.Via) == 2 {
				return rule.Kind == row.Via[0] && rule.With == row.Via[1]
			}
			return rule.With == "" && rule.Kind == row.Via[0] && rule.Relationship == row.Relationship
		})
		require.GreaterOrEqual(t, at, 0, "the host derives no rule of %v", row.Via)
		rule := p.rules[at]
		links = append(links, ordered(observedLink{
			from: row.From, to: row.To, kind: rule.Kind, rule: rule.Name, relationship: row.Relationship, sense: string(rule.Sense), strength: row.Strength,
		}).String())
	}
	slices.Sort(links)
	return links
}

// connectionLinks are the links of every answer of the world that have a connection at an end.
func connectionLinks(t *testing.T, w *hubWorld) []string {
	t.Helper()
	result, _ := readEveryResource(t, w, w.resources, LinksStrong)
	result.Links = slices.DeleteFunc(result.Links, func(link linktest.Link) bool {
		return !isConnection(link.From) && !isConnection(link.To)
	})
	return observedLinks(result)
}

// relationshipsWithConnections are the links between a resource and the connections, in the answer of a read of that resource at depth one.
func relationshipsWithConnections(t *testing.T, w *hubWorld, id string, at Instant) []string {
	t.Helper()
	hood, err := w.read(invocation.NewScope(invocation.KindWindow), id, NeighbourhoodRequest{At: at, Up: 1, Down: 1, Links: LinksStrong})
	require.NoError(t, err, id)
	result := linktest.Result{BeyondLinks: map[string][]linktest.BeyondLink{}}
	w.collect(&result, &hood, &linktest.Case{}, make(map[string]bool))
	result.Links = slices.DeleteFunc(result.Links, func(link linktest.Link) bool {
		return link.From != id && link.To != id || !isConnection(link.From) && !isConnection(link.To)
	})
	return observedLinks(result)
}

func touching(rows []graphhistorytest.EstateLink, id string) []graphhistorytest.EstateLink {
	return slices.DeleteFunc(slices.Clone(rows), func(row graphhistorytest.EstateLink) bool { return row.From != id && row.To != id })
}

func reaches(t *testing.T, w *hubWorld, from string, depth int) []string {
	t.Helper()
	hood, err := w.read(invocation.NewScope(invocation.KindWindow), from, NeighbourhoodRequest{Up: depth, Down: depth, Links: LinksStrong})
	require.NoError(t, err, from)
	return nodeIDs(w, hood)
}

// clusterOf is the resource of the estate that the connection is the same resource as.
func (p connectionProof) clusterOf(t *testing.T) string {
	t.Helper()
	at := slices.IndexFunc(p.estate.Links, func(row graphhistorytest.EstateLink) bool {
		return row.Phase == "L5" && row.From == p.estate.Connection.ResourceID() && !isConnection(row.To)
	})
	require.GreaterOrEqual(t, at, 0)
	return p.estate.Links[at].To
}

// The connections make the links that the estate says, and no other, with the cluster's connections connected or closed. The account is held only by a connected connection of the account, and only where that
// connection is recorded: where it is not, a live read of the cluster counts its account reference as one that nothing holds.
func TestTheConnectionsOfTheEstateMakeTheLinksOfTheirKeys(t *testing.T) {
	proof := loadConnectionProof(t)
	states := map[string]connectionState{
		"all connected":                      {clusterConnected: true, cloudConnected: true},
		"the cluster's connections closed":   {clusterConnected: false, cloudConnected: true},
		"the account's connection closed":    {clusterConnected: true, cloudConnected: false},
		"every connection of both is closed": {clusterConnected: false, cloudConnected: false},
	}
	require.NotEmpty(t, proof.estate.Relationships.Modes)
	for _, mode := range proof.estate.Relationships.Modes {
		for name, state := range states {
			t.Run(mode.Name+"/"+name, func(t *testing.T) { proof.requireLinksIn(t, mode, state) })
		}
	}
}

// requireLinksIn holds the world of one mode of recording and one state of the connections to the links of the estate.
func (p connectionProof) requireLinksIn(t *testing.T, mode graphhistorytest.EstateMode, state connectionState) {
	t.Helper()
	resources := append(p.inMode(t, mode.Name), p.nodes(t, mode.Recorded, p.keysIn(state))...)
	w := newHubWorld(t, p.rules, nil, resources, 1)
	rows := p.rows(resources, state.cloudConnected)
	accountRecorded := slices.Contains(mode.Recorded, p.estate.CloudConnection.Plugin)
	joined := accountRecorded && state.cloudConnected
	// The two connections are one target and each is the cluster, recorded or live only; the cluster is under its account where the account's connection holds it.
	want := 3
	if joined {
		want = 4
	}
	require.Len(t, rows, want)

	cluster, connection := p.clusterOf(t), p.estate.Connection.ResourceID()
	assert.Equal(t, p.written(t, rows), connectionLinks(t, w), "every link of a connection, over every resource of the estate")
	for _, end := range []string{cluster, connection} {
		assert.Equal(t, p.written(t, touching(rows, end)), relationshipsWithConnections(t, w, end, ""), "%s shows the other ends", end)
	}
	account := p.estate.CloudConnection.ResourceID()
	assert.NotContains(t, reaches(t, w, connection, 1), account, "the account is two links from the cluster's connection")
	if joined {
		assert.Contains(t, reaches(t, w, connection, 2), account)
	} else {
		assert.NotContains(t, reaches(t, w, connection, 2), account)
	}
	if !accountRecorded {
		assert.Equal(t, 1, danglingAccounts(t, w, cluster), "the reference to the account is counted as one that nothing holds")
	}
}

// danglingAccounts is how many references to an account a read of a resource counts as ones that nothing holds.
func danglingAccounts(t *testing.T, w *hubWorld, id string) int {
	t.Helper()
	hood, err := w.read(invocation.NewScope(invocation.KindWindow), id, NeighbourhoodRequest{Links: LinksStrong})
	require.NoError(t, err)
	counted := 0
	for _, dangling := range hood.Coverage.Dangling {
		if dangling.Rule == "member_of "+sdklink.KindAWSAccount {
			counted += dangling.Count
		}
	}
	return counted
}

// A disconnect takes away what the catalog added and nothing else: the links of the configured keys hold now as they did before it, and the account's link holds at the earlier instant and no longer now.
func TestADisconnectKeepsTheLinksOfTheConfiguredKeys(t *testing.T) {
	proof := loadConnectionProof(t)
	cluster := proof.clusterOf(t)
	mode := proof.estate.Relationships.Modes[slices.IndexFunc(proof.estate.Relationships.Modes, func(mode graphhistorytest.EstateMode) bool {
		return slices.Contains(mode.Recorded, proof.estate.CloudConnection.Plugin)
	})]
	connected := proof.nodes(t, mode.Recorded, proof.keysIn(connectionState{clusterConnected: true, cloudConnected: true}))
	resources := append(proof.inMode(t, mode.Name), connected...)
	w := newHubWorld(t, proof.rules, nil, resources, 1)
	before := proof.written(t, touching(proof.rows(resources, true), cluster))
	require.Equal(t, before, relationshipsWithConnections(t, w, cluster, ""))
	earlier := Instant(w.ref.Clock())

	closed := proof.nodes(t, mode.Recorded, proof.keysIn(connectionState{clusterConnected: false, cloudConnected: false}))
	members := make([]graphhistory.Upsert, len(closed))
	for i := range closed {
		members[i] = graphhistory.Upsert{Scope: "", Name: closed[i].Name, Keys: w.keysOf(&closed[i])}
	}
	population := graphhistory.Population{Environment: w.envs[hostEnvironment], Type: hostgraph.ConnectionType, Scope: ""}
	require.NoError(t, w.ref.BeginSnapshot(population))
	require.NoError(t, w.ref.SnapshotPart(population, members))
	require.NoError(t, w.ref.EndSnapshot(population, true))

	assert.Equal(t, proof.written(t, touching(proof.rows(resources, false), cluster)), relationshipsWithConnections(t, w, cluster, ""), "now: the pair links stay, the account's is gone")
	assert.Equal(t, before, relationshipsWithConnections(t, w, cluster, earlier), "before the disconnect: all of them")
}

// Each key of a link is needed, on each side of it: with one value changed at one end, the links that rest on that value of that end are gone, and the others stay.
func TestALinkOfAConnectionIsGoneWhenOneOfItsKeysChangesAtOneEnd(t *testing.T) {
	proof := loadConnectionProof(t)
	cluster := proof.clusterOf(t)
	connection, account := proof.estate.Connection.ResourceID(), proof.estate.CloudConnection.ResourceID()
	other := map[string]string{
		sdklink.KindX509SPKI:   strings.Repeat("0", 64),
		sdklink.KindHTTPOrigin: "https://other.example.test",
		sdklink.KindAWSAccount: "999999999999",
	}
	changes := []struct{ end, kind string }{
		{connection, sdklink.KindX509SPKI}, {connection, sdklink.KindHTTPOrigin},
		{cluster, sdklink.KindX509SPKI}, {cluster, sdklink.KindHTTPOrigin},
		{cluster, sdklink.KindAWSAccount}, {account, sdklink.KindAWSAccount},
	}
	for _, mode := range proof.estate.Relationships.Modes {
		accountRecorded := slices.Contains(mode.Recorded, proof.estate.CloudConnection.Plugin)
		for _, change := range changes {
			// The connection of an account that is not recorded has no node: no link rests on the account.
			if !accountRecorded && change.kind == sdklink.KindAWSAccount {
				continue
			}
			t.Run(mode.Name+"/"+change.kind+" of "+change.end, func(t *testing.T) {
				proof.requireOnlyTheOtherLinks(t, mode, change.end, change.kind, other[change.kind])
			})
		}
	}
}

// requireOnlyTheOtherLinks writes another value of one kind at one end, and holds the world to the links of the estate that do not rest on that value of that end.
func (p connectionProof) requireOnlyTheOtherLinks(t *testing.T, mode graphhistorytest.EstateMode, end, kind, value string) {
	t.Helper()
	keys := p.keysIn(connectionState{clusterConnected: true, cloudConnected: true})
	for i := range keys[end] {
		if keys[end][i].Kind == kind {
			keys[end][i].Value = value
		}
	}
	resources := append(p.inMode(t, mode.Name), p.nodes(t, mode.Recorded, keys)...)
	// The keys of a connection are changed above, before its node is written; those of any other resource are changed here.
	if at := slices.IndexFunc(resources, func(r linktest.Resource) bool { return r.ID == end && !isConnection(r.ID) }); at >= 0 {
		resources[at].Keys = slices.Clone(resources[at].Keys)
		for i := range resources[at].Keys {
			if resources[at].Keys[i].Kind == kind {
				resources[at].Keys[i].Value = value
			}
		}
	}
	w := newHubWorld(t, p.rules, nil, resources, 1)
	rows := p.rows(resources, true)
	left := slices.DeleteFunc(slices.Clone(rows), func(row graphhistorytest.EstateLink) bool {
		return (row.From == end || row.To == end) && slices.Contains(row.Via, kind)
	})
	require.Less(t, len(left), len(rows), "the change is of a key that a link of the estate rests on")

	assert.Equal(t, p.written(t, left), connectionLinks(t, w))
}

// The host lists its nodes to the hub whoever asks, so the hub decides: a node that the caller does not read is no link and no stub, and nothing says that it was left out.
func TestANodeOfTheHostIsJoinedToALiveResourceOnlyForACallerThatReadsIt(t *testing.T) {
	proof := loadConnectionProof(t)
	mode := proof.estate.Relationships.Modes[slices.IndexFunc(proof.estate.Relationships.Modes, func(mode graphhistorytest.EstateMode) bool {
		return !slices.Contains(mode.Recorded, proof.estate.CloudConnection.Plugin)
	})]
	cluster, connection := proof.clusterOf(t), proof.estate.Connection.ResourceID()
	world := func(t *testing.T, change func(node *linktest.Resource)) *hubWorld {
		t.Helper()
		nodes := proof.nodes(t, mode.Recorded, proof.keysIn(connectionState{}))
		for i := range nodes {
			change(&nodes[i])
		}
		return newHubWorld(t, proof.rules, nil, append(proof.inMode(t, mode.Name), nodes...), 1)
	}
	kept := func(*linktest.Resource) {}
	read := func(t *testing.T, w *hubWorld, at Instant) Neighbourhood {
		t.Helper()
		hood, err := w.read(invocation.NewScope(invocation.KindWindow), cluster, NeighbourhoodRequest{At: at, Up: 1, Down: 1, Links: LinksAll}, WithStubs())
		require.NoError(t, err)
		return hood
	}
	require.Contains(t, nodeIDs(world(t, kept), read(t, world(t, kept), "")), connection)
	without := world(t, kept)
	without.src.hosted = nil
	want := jsonOf(t, read(t, without, ""))

	t.Run("the admission of the host refuses it", func(t *testing.T) {
		w := world(t, func(node *linktest.Resource) { node.Outside = true })
		assert.Equal(t, want, jsonOf(t, read(t, w, "")))
	})
	t.Run("the reach does not hold its type", func(t *testing.T) {
		w := world(t, kept)
		for i := range w.src.hosted {
			w.src.hosted[i].Type = hostgraph.Prefix + "unread"
		}
		assert.Equal(t, want, jsonOf(t, read(t, w, "")))
	})
	t.Run("the reach holds another connection alone", func(t *testing.T) {
		scoped := func(hosted bool) *hubWorld {
			w := world(t, kept)
			for i := range w.src.hosted {
				w.src.hosted[i].Scope = hostgraph.ConnectionScope("kubernetes", w.src.hosted[i].Name)
			}
			if !hosted {
				w.src.hosted = nil
			}
			w.hub.policy = linkPolicy(accesstest.NewSources(w.sources...), access.WithHost(oneConnection{environment: w.hostEnv}))
			return w
		}
		assert.Equal(t, jsonOf(t, read(t, scoped(false), "")), jsonOf(t, read(t, scoped(true), "")))
	})
}

// oneConnection is the host's own source of a person that records one connection, and none of the estate.
type oneConnection struct{ environment graphhistory.Environment }

func (h oneConnection) ObserveHost(context.Context) (access.Observation, error) {
	return access.Observation{Provider: access.HostPlugin, Types: []access.Observed{{
		Type: hostgraph.ConnectionType, Authority: access.HostAuthority, Environment: h.environment, Scopes: []string{hostgraph.ConnectionScope("kubernetes", "another")},
	}}, Unobserved: nil}, nil
}

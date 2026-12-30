package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The tests of who reads what the host environment records of a connection's own keys, and of what a connection that the person does not record leaves behind. They are the reach tests of the
// change that records the keys a plugin lists with a connection and keeps the rules that join them in force while connections are closed, and they run alone with
//
//	go test -race -count=1 ./backend/pkg/plugin/resource/ -run 'ConfiguredKeysReach'
//
// What they hold to:
//   - a key of a connection is found by the host and by the windows the host created, and by no other caller: not a plugin, not an agent, not a page of a browser;
//   - the person's switch of a connection ends the reading of the keys it holds at once, and a connection that is not recorded and one that does not exist answer alike;
//   - a connection that the person does not record leaves no trace: no node, no key, no count, no rule, no work and no touch of the key custody, and its keys change nothing that anyone
//     can read of a connection that is recorded;
//   - the reach is decided before any bound or count: the connections beyond the bound of a plugin have none of their keys read, hashed or counted.

// A key of a connection that its plugin lists from its own configuration is found as the node that holds it is found: by the host and by the windows it created, and by no other caller.
func TestConnectionWriterConfiguredKeysReachOnlyTheHostAndTheWindowsItCreated(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north", "acme/south")
	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, northAuthority)...), acmeConnection("south", serverKeys(southOrigin, southAuthority)...))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 2)
	rig.settle()
	windows, _, created := hostWindow(t)
	policy := access.New(
		accesstest.NewSources(accesstest.Observing("widgets", "z", "env-of-widgets", "gadgets")),
		access.WithHost(rig.ingest), access.WithAgents(allowEveryConnection{}), access.WithHostWindows(windows),
	)
	keysFoundBy := func(caller invocation.Principal, key graphhistory.Key) []string {
		reach, err := policy.Reach(context.Background(), caller, append(hostTarget(), invocation.Target{Provider: "widgets", Connection: "z"}))
		require.NoError(t, err)
		if len(reach.Allow()) == 0 {
			return nil
		}
		found, err := rig.sink.Find(context.Background(), graphhistory.FindQuery{Environment: rig.environment(t), Type: hostgraph.ConnectionType, Key: key, IncludeRemoved: true, Allow: reach.Allow()})
		if errors.Is(err, graphhistory.ErrNotFound) {
			// The environment of the host is not among what the caller may read: the history knows nothing of it for that caller.
			return nil
		}
		require.NoError(t, err)
		var names []string
		for _, match := range found.Matches {
			names = append(names, match.Ref.Name)
		}
		return names
	}
	origin, authority := heldKey(link.KindHTTPOrigin, northOrigin), heldKey(link.KindX509SPKI, southAuthority)

	for name, caller := range map[string]invocation.Principal{
		"host":                      invocation.NewScope(invocation.KindHost).Principal(),
		"a window the host created": created,
	} {
		assert.Equal(t, []string{"acme/north"}, keysFoundBy(caller, origin), "%s finds the connection that holds the origin", name)
		assert.Equal(t, []string{"acme/south"}, keysFoundBy(caller, authority), "%s finds the connection that holds the authority", name)
	}
	for name, caller := range map[string]invocation.Principal{
		"plugin-ui":                         invocation.ForPluginUI("widgets", invocation.ForWindow(nil, "", nil).Principal()).Principal(),
		"plugin":                            invocation.ForPlugin("widgets").Principal(),
		"agent":                             invocation.ForAgent("session-1").Principal(),
		"a page of a browser or an auditor": invocation.ForWindow(nil, "", nil).Principal(),
	} {
		assert.Empty(t, keysFoundBy(caller, origin), "%s finds no connection by the origin it holds", name)
		assert.Empty(t, keysFoundBy(caller, authority), "%s finds no connection by the authority it holds", name)
	}
}

// The person's switch ends the reading of a connection's keys at once: the writers have not listed again, and the very next call finds nothing by them, and reads no history of the node. A
// connection that the person does not record and a connection that does not exist answer alike, so that a caller cannot tell which of the two it asked about.
func TestConnectionWriterConfiguredKeysReachNoCallerOnceThePersonStopsRecordingTheConnectionAndAnAbsentConnectionAnswersAlike(t *testing.T) {
	rig := startKeysRig(t, "acme")
	windows, _, window := hostWindow(t)
	rig.settings.set(true, "acme/north", "acme/south")
	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, northAuthority)...), acmeConnection("south", serverKeys(southOrigin, southAuthority)...))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 2)
	rig.settle()
	policy := access.New(rig.ingest, access.WithHost(rig.ingest), access.WithHostWindows(windows))
	southOrigins := graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, southOrigin), IncludeRemoved: true}
	read := func(connection string) (int, any) {
		reach, err := policy.Reach(context.Background(), window, hostTarget())
		require.NoError(t, err)
		query := southOrigins
		query.Environment, query.Type, query.Allow = rig.environment(t), hostgraph.ConnectionType, reach.Allow()
		found, err := rig.sink.Find(context.Background(), query)
		require.NoError(t, err)
		_, why := reach.Ref(access.HostPlugin, resourcev2.AccessRoute{Connection: access.HostConnection}, hostReference("acme", connection))
		return len(found.Matches), why
	}
	matches, _ := read("south")
	require.Equal(t, 1, matches, "while the person records the connection, its keys find it")

	rig.settings.set(true, "acme/north")
	matches, unrecorded := read("south")
	_, absent := read("east")

	assert.Zero(t, matches, "the writers have not listed again, and the connection is read by no call from now on: not by its keys")
	assert.Equal(t, access.Unlisted, unrecorded, "nor by its address, which would give its history")
	assert.Equal(t, absent, unrecorded, "a connection that the person does not record and one that does not exist answer alike")
}

// A connection that the person does not record leaves no trace of its keys, whatever they are: they are not built, not hashed, not counted as refused or withheld and not recorded, and the key
// custody is not asked for its key on their account, so that nothing a caller can read, count or time tells that the connection exists or what it holds. When the person records it, it is as if it
// had always been there.
func TestConnectionWriterConfiguredKeysReachNothingOfAConnectionThePersonDoesNotRecord(t *testing.T) {
	hasher := &countingKeyHasher{}
	rig := startKeysRig(t, "acme")
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(hasher, func(kind string) bool { return kind == link.KindAWSAccount }))
	rig.settings.set(true, "acme/north")
	rig.connections("acme",
		acmeConnection("north", serverKeys(northOrigin, northAuthority)...),
		acmeConnection("south", configuredKey(link.KindAWSAccount, acmeAccount), configuredKey(link.KindX509SPKI, "not a hash"), configuredKey("acme.serial", "SERIAL-7")),
	)

	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()

	prepares, hashes := hasher.counts()
	assert.Zero(t, prepares, "the key custody is not asked for its key for a connection that is not recorded")
	assert.Zero(t, hashes, "and no value of such a connection is hashed")
	assert.Equal(t, hostgraph.Marks{}, rig.ingest.HostMarks(), "a key that is refused or withheld of a connection that is not recorded is no part of any count")
	assert.Equal(t, []string{"acme/north"}, rig.nodes(t), "it has no node")
	assert.Empty(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindAWSAccount, "h:aws.account:12"), IncludeRemoved: true}), "and no node holds a key of it")
	assert.Equal(t, []string{pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()), "no rule is made of what it holds")

	rig.settings.set(true, "acme/north", "acme/south")
	rig.ingest.SettingsChanged()
	rig.waitEvents(t, 1)
	rig.settle()

	prepares, hashes = hasher.counts()
	assert.Equal(t, 1, prepares, "once it is recorded, the custody is asked once for the listing")
	assert.Equal(t, 1, hashes)
	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 0, Invalid: 0, KeysRefused: 2}, rig.ingest.HostMarks(), "and the keys that the core kinds refuse are counted")
	assert.Len(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindAWSAccount, "h:aws.account:12")}), 1, "the node holds the hash of the account")
	assert.Empty(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindAWSAccount, acmeAccount), IncludeRemoved: true}), "and no node holds the plain value")
}

// What a caller can read of the rules, and so of every link that keys make, is the same whether or not a connection that the person does not record holds keys: every set of rules that the history
// is given is the same rule for rule (its kinds, what its holders are compared on, its sense and its strength), and so are the nodes that it holds, and a change of what such a connection holds
// sends no set. The connections that the test hides are ones that would change the rules if they were recorded: one that holds a kind that no recorded connection holds, one that holds an exclusive
// kind next to one that a recorded connection holds, which a rule of holders compares on, and a pair of another server.
func TestKeyRulesConfiguredKeysReachAreTheSameWhetherOrNotAConnectionThePersonDoesNotRecordHoldsKeys(t *testing.T) {
	north := func() types.Connection {
		keys := append(serverKeys(northOrigin, northAuthority), configuredKey(link.KindAWSAccount, acmeAccount), configuredKey(link.KindK8sCluster, acmeCluster))
		return acmeConnection("north", keys...)
	}
	hidden := func() []types.Connection {
		return []types.Connection{
			acmeConnection("south", configuredKey(link.KindAWSAccount, acmeAccount), configuredKey(link.KindAWSARN, acmeARN)),
			acmeConnection("east", append(serverKeys(southOrigin, southAuthority), configuredKey(link.KindK8sCluster, otherCluster))...),
			acmeConnection("west", configuredKey(link.KindX509SPKI, "not a hash")),
		}
	}
	run := func(recorded []string, others ...types.Connection) ([][]graphhistory.KeyLinkRule, []string) {
		rig := startKeysRig(t, "acme")
		rig.settings.set(true, recorded...)
		rig.connections("acme", append([]types.Connection{north()}, others...)...)
		rig.ctrl.emitConnectionSync("acme")
		rig.waitEvents(t, len(recorded))
		rig.settle()
		return rig.sink.ruleCalls(), rig.nodes(t)
	}
	same := func(a, b [][]graphhistory.KeyLinkRule) bool {
		return len(a) == len(b) && func() bool {
			for i := range a {
				if !graphhistory.EqualKeyLinkRules(a[i], b[i]) {
					return false
				}
			}
			return true
		}()
	}
	alone, aloneNodes := run([]string{"acme/north"})
	with, withNodes := run([]string{"acme/north"}, hidden()...)
	everyone, _ := run([]string{"acme/north", "acme/south", "acme/east", "acme/west"}, hidden()...)

	require.Len(t, alone, 1)
	assert.Equal(t, []string{"same aws.account", "same k8s.cluster", pairRuleName}, ruleNames(alone[0]))
	assert.True(t, same(alone, with), "the rules, whole, are those of what the person records")
	assert.Equal(t, aloneNodes, withNodes, "and so are the nodes")
	assert.False(t, same(alone, everyone), "the connections that the test hides are ones that would change the rules, were they recorded")

	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north")
	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, northAuthority)...), acmeConnection("south", configuredKey(link.KindAWSAccount, acmeAccount)))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	// The connection that is recorded is renamed in the same listing, so that the pass has a frame to wait for: the rules are decided before it is written.
	renamed := acmeConnection("north", serverKeys(northOrigin, northAuthority)...)
	renamed.Name = "North again"
	rig.connections("acme", renamed, acmeConnection("south", serverKeys(southOrigin, southAuthority)...))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Len(t, rig.sink.ruleCalls(), 1, "a connection that is not recorded changes what it holds, and the rules are not sent again")
}

// The reach is decided before the bound and before any count: of the connections the person records, the first by identifier are inside the bound of a plugin, and only those have their keys read,
// hashed and counted; the connections beyond it, and those the person does not record, cost nothing.
func TestHostConnectionsConfiguredKeysReachDecidesBeforeTheBoundAndBuildsNothingBeyondIt(t *testing.T) {
	hasher := &countingKeyHasher{}
	rig := buildHostRigOver(t, newHostSink(), true, true, "acme")
	rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(hasher, func(kind string) bool { return kind == link.KindHTTPOrigin }))
	var listed []types.Connection
	var recorded []string
	for i := range 20 {
		id := fmt.Sprintf("c%02d", i)
		listed = append(listed, acmeConnection(id, configuredKey(link.KindHTTPOrigin, fmt.Sprintf("https://%s.acme.test", id)), configuredKey(link.KindX509SPKI, "not a hash")))
		if i >= 5 {
			recorded = append(recorded, "acme/"+id)
		}
	}
	rig.settings.set(true, recorded...)
	rig.connections("acme", listed...)
	rig.ingest.connectionsListed("acme")

	plugins := rig.ingest.hostConnections("acme", 3)

	require.Len(t, plugins, 1)
	assert.Equal(t, 15, plugins[0].Total, "the connections the person records are counted, and those it does not record are not")
	require.Len(t, plugins[0].Connections, 3)
	assert.Equal(t, []string{"c05", "c06", "c07"}, []string{plugins[0].Connections[0].ID, plugins[0].Connections[1].ID, plugins[0].Connections[2].ID},
		"the first by identifier of what the person records are inside the bound")
	prepares, hashes := hasher.counts()
	assert.Equal(t, 1, prepares, "the custody is asked once for the call")
	assert.Equal(t, 3, hashes, "and only the values of the connections inside the bound are hashed")
	for _, connection := range plugins[0].Connections {
		assert.Equal(t, 1, connection.Refused, "and each refused key of those is counted: the others are not read")
	}
}

// A plugin that the host does not know adds nothing to the rules, and a plugin that is gone for good does not come back by being named: the state is kept by the name of the plugin and fails
// closed when the plugin is absent.
func TestKeyRulesConfiguredKeysReachNothingForAPluginThatIsAbsent(t *testing.T) {
	catalog := newGraphKeyCatalog(newIngestSink(), logging.NewNop())
	held := map[ingestConnectionKey]configuredKinds{{pluginID: "acme", connection: "north"}: holding(link.KindHTTPOrigin, link.KindX509SPKI)}
	catalog.replaceConfigured("acme", held)
	require.Equal(t, []string{pairRuleName}, ruleNames(catalog.rules()))

	catalog.replaceConfigured("widgets", held)
	assert.Equal(t, []string{pairRuleName}, ruleNames(catalog.rules()), "a listing of one plugin sets what the connections of that plugin hold and of no other")
	catalog.replaceConfigured("acme", map[ingestConnectionKey]configuredKinds{{pluginID: "widgets", connection: "gear"}: holding(link.KindHTTPOrigin, link.KindX509SPKI)})
	assert.Empty(t, catalog.rules(), "and a connection that the listing does not name holds nothing, so that what a name does not say is not in force")
}

// The test cluster that holds the pair that a connection of the host holds too, and the other values that the tests above and below name.
const (
	acmeARN      = "arn:aws:eks:eu-west-1:123456789012:cluster/acme"
	otherCluster = "0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9"
)

// connectionNodeWorld is the host environment with the node of a connection, and the history with a resource of another plugin that holds the pair of keys that the node holds: the history joins them,
// and the question is who is told of the node, which is a record of the host's own, when they read the resource.
type connectionNodeWorld struct {
	hub    *graphquery.Hub
	target graphquery.Target
}

func newConnectionNodeWorld(t *testing.T, connectionKeys []link.ConnectionKey) *connectionNodeWorld {
	t.Helper()
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north", "widgets/z")
	rig.connections("acme", acmeConnection("north", connectionKeys...))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	environment, err := rig.sink.Reference.EnsureEnvironment(context.Background(), graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: "widgets-env", Strong: true, Exclusive: false}}, DisplayName: "widgets-env",
	})
	require.NoError(t, err)
	acmeEnvironment, err := rig.sink.Reference.EnsureEnvironment(context.Background(), graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: "acme-env", Strong: true, Exclusive: false}}, DisplayName: "acme-env",
	})
	require.NoError(t, err)
	population := graphhistory.Population{Environment: environment, Type: "clusters", Scope: ""}
	pair := []graphhistory.Key{heldKey(link.KindHTTPOrigin, northOrigin), heldKey(link.KindX509SPKI, northAuthority)}
	require.NoError(t, rig.sink.Reference.BeginSnapshot(population))
	require.NoError(t, rig.sink.SnapshotPart(population, []graphhistory.Upsert{{Scope: "", Name: "edge-cluster", Keys: pair}}))
	require.NoError(t, rig.sink.Reference.EndSnapshot(population, true))

	windows, _, _ := hostWindow(t)
	policy := access.New(
		accesstest.NewSources(accesstest.Observing("widgets", "z", environment, "clusters"), accesstest.Observing("acme", "north", acmeEnvironment, "nodes")),
		access.WithHost(rig.ingest), access.WithAgents(allowEveryConnection{}), access.WithHostWindows(windows),
	)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	admission := NewGraphHistoryAdmission(
		func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }, windows.WindowRealm, boundary, rig.settings, rig.ingest, logging.NewNop(),
	)
	address := resourcev2.ResourceAddress{Provider: "widgets", Authority: "authority-of-z", Type: "clusters", Scope: nil, ID: "edge-cluster"}
	index := links.New(links.DefaultLimits())
	t.Cleanup(index.Close)
	rig.ingest.SetLinks(index)
	return &connectionNodeWorld{
		hub:    NewGraphHub(rig.sink, admission, policy, nil),
		target: graphquery.Target{PluginID: "widgets", Route: resourcev2.AccessRoute{Connection: "z"}, Reference: &resourcev2.ResourceReference{Address: address, Incarnation: nil}},
	}
}

// read asks for the neighbourhood of the resource, following every link, as a caller of a scope, and asking for stubs and for what a person is told.
func (w *connectionNodeWorld) read(t *testing.T, scope *invocation.Scope) graphquery.Neighbourhood {
	t.Helper()
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(scope.Context(context.Background()), graphquery.OperationNeighbourhood, invocation.Target{Provider: "widgets", Connection: "z"})
	require.NoError(t, err)
	hood, err := w.hub.Neighbourhood(ctx, scope.Principal(), graphquery.NeighbourhoodRequest{Target: w.target, Up: 1, Down: 1, Links: graphquery.LinksAll}, graphquery.WithPerson(), graphquery.WithStubs())
	require.NoError(t, err)
	return hood
}

// withoutInstants is the answer as text, without the instants that it says of itself: the one it is complete up to belongs to one answer, and the instant the history starts at is the clock of
// the history, which moved when the rules were sent in one of the two worlds and not in the other. It is without the handles of a plugin's resources too: each is sealed anew for the answer it is in.
func withoutInstants(t *testing.T, hood graphquery.Neighbourhood) string {
	t.Helper()
	encoded, err := json.Marshal(hood)
	require.NoError(t, err)
	var value any
	require.NoError(t, json.Unmarshal(encoded, &value))
	var strip func(any)
	strip = func(node any) {
		switch typed := node.(type) {
		case map[string]any:
			delete(typed, "settled")
			delete(typed, "as_of")
			delete(typed, "historyStart")
			delete(typed, "handle")
			for _, child := range typed {
				strip(child)
			}
		case []any:
			for _, child := range typed {
				strip(child)
			}
		}
	}
	strip(value)
	stripped, err := json.Marshal(value)
	require.NoError(t, err)
	return string(stripped)
}

// A resource of a plugin holds the pair that the node of a connection of the host holds, so the history joins the two. The host reads the link and the node; no other caller is told of either: not a
// page of a browser, not a plugin's own window, not the plugin, not an agent, though each may read the resource, and each is shown the answer it would be shown if the connection held no keys at all:
// no link, no node, no stub of the node, no count of links, no mark, and no word of the host or of the connection. The stub is for a far end of another plugin, and the host's record is not one.
func TestConnectionWriterConfiguredKeysReachNoLinkCountOrStubOfAConnectionNodeForACallerThatMayNotReadIt(t *testing.T) {
	joined, apart := newConnectionNodeWorld(t, serverKeys(northOrigin, northAuthority)), newConnectionNodeWorld(t, nil)
	host := joined.read(t, invocation.NewScope(invocation.KindHost))
	require.Len(t, host.Nodes, 2, "the host reads the resource and the node of the connection that holds its pair")
	keyLinks := 0
	for i := range host.Edges {
		if host.Edges[i].Origin == graphquery.OriginKeys {
			keyLinks++
		}
	}
	require.Equal(t, 1, keyLinks, "joined by the pair")
	require.Len(t, apart.read(t, invocation.NewScope(invocation.KindHost)).Nodes, 1, "and reads no node, when the connection holds no keys")

	for name, scope := range map[string]func() *invocation.Scope{
		"a page of a browser": func() *invocation.Scope { return invocation.NewScope(invocation.KindWindow) },
		"a plugin's own window": func() *invocation.Scope {
			return invocation.ForPluginUI("widgets", invocation.ForWindow(nil, "", nil).Principal())
		},
		"the plugin":            func() *invocation.Scope { return invocation.ForPlugin("widgets") },
		"an agent of a session": func() *invocation.Scope { return invocation.ForAgent("session-1") },
	} {
		seen, unseen := joined.read(t, scope()), apart.read(t, scope())
		assert.Len(t, seen.Nodes, 1, "%s: the resource, and no node and no stub", name)
		for i := range seen.Nodes {
			assert.Nil(t, seen.Nodes[i].Stub, "%s: no stub of the node of the connection", name)
		}
		for i := range seen.Edges {
			assert.NotEqual(t, graphquery.OriginKeys, seen.Edges[i].Origin, "%s: no link", name)
		}
		assert.Empty(t, seen.LinkCuts, "%s: no count of links", name)
		assert.Equal(t, withoutInstants(t, unseen), withoutInstants(t, seen), "%s: the answer is the one it is given when the connection holds no keys", name)
		for _, word := range []string{"acme/north", hostgraph.ConnectionType} {
			assert.NotContains(t, withoutInstants(t, seen), word, "%s: nothing of the host or of the connection is said", name)
		}
	}
}

// kinds asks for the catalog as a caller of a scope, and returns the names of the kinds of keys that it is told of.
func (w *connectionNodeWorld) kinds(t *testing.T, scope *invocation.Scope) []string {
	t.Helper()
	allowAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(allowAll).Admit(scope.Context(context.Background()), graphquery.OperationCatalog, invocation.Target{})
	require.NoError(t, err)
	catalog, err := w.hub.Catalog(ctx, scope.Principal(), graphquery.CatalogRequest{})
	require.NoError(t, err)
	names := make([]string, 0, len(catalog.KeyKinds))
	for _, kind := range catalog.KeyKinds {
		names = append(names, kind.Name)
	}
	return names
}

// The hub tells the host, which may read the host environment, the kinds that the keys of the connection of its reach hold from its plugin's own configuration, and tells a page of a browser, which may not,
// none that only those keys hold.
func TestConnectionWriterConfiguredKeysAreToldAsKindsToTheHostAndNotToAWindowThatMayNotReadTheHostEnvironment(t *testing.T) {
	world := newConnectionNodeWorld(t, append(serverKeys(northOrigin, northAuthority), configuredKey(link.KindAWSAccount, acmeAccount)))

	assert.Equal(t, []string{link.KindAWSAccount, link.KindHTTPOrigin, link.KindX509SPKI}, world.kinds(t, invocation.NewScope(invocation.KindHost)),
		"the host is told the kinds that the keys of the connection of its reach hold")
	assert.Empty(t, world.kinds(t, invocation.NewScope(invocation.KindWindow)), "a page of a browser is told no kind that only those keys hold")
}

// What a caller is told of the kinds of keys is merged over the connections of its reach (see [graphKeyCatalog.kinds]). The keys that a connection holds from its plugin's own configuration are in a node of the
// host's own, and no catalog declares them: a caller is told the kinds that they hold for the connections of its reach, when its reach includes the host's own source, and for no other connection; a caller
// that may not read the host environment is told no kind that only they hold. The rules that join keys are the ones of every connection, whoever asks.
func TestKeyKindsToldToACallerCountConfiguredKeysOnlyForTheConnectionsOfItsReachAndOnlyWhenItMayReadTheHostEnvironment(t *testing.T) {
	north, south := ingestConnectionKey{pluginID: "acme", connection: "north"}, ingestConnectionKey{pluginID: "acme", connection: "south"}
	northKey, southKey, host := access.Key{Plugin: "acme", Connection: "north"}, access.Key{Plugin: "acme", Connection: "south"}, access.HostKey()
	named := func(kinds []graphquery.KeyKind) []string {
		names := make([]string, 0, len(kinds))
		for _, kind := range kinds {
			names = append(names, kind.Name)
		}
		return names
	}
	catalog := newGraphKeyCatalog(newIngestSink(), logging.NewNop())
	catalog.replaceConfigured("", map[ingestConnectionKey]configuredKinds{north: holding(link.KindHTTPOrigin, link.KindX509SPKI), south: holding(link.KindAWSAccount)})

	assert.Equal(t, []string{link.KindHTTPOrigin, link.KindX509SPKI}, named(catalog.kinds([]access.Key{host, northKey})), "the host is told the kinds that the keys of a connection of its reach hold")
	assert.Equal(t, []string{link.KindAWSAccount, link.KindHTTPOrigin, link.KindX509SPKI}, named(catalog.kinds([]access.Key{host, northKey, southKey})), "and merges them over the connections of its reach")
	assert.Empty(t, catalog.kinds([]access.Key{host}), "and none for a connection that is not in the reach")
	assert.Empty(t, catalog.kinds([]access.Key{northKey, southKey}), "a caller that may not read the host environment is told no kind that only the keys of a connection hold")
	assert.Equal(t, []string{"same aws.account", pairRuleName}, ruleNames(catalog.rules()), "while the rules that join keys are the ones of every connection, whoever asks")

	declared := contributionOf(t, "acme", keysCatalog("acme", nil, serverKeys(northOrigin, northAuthority)...))
	catalog.set(north, &declared)
	assert.Equal(t, []string{link.KindHTTPOrigin, link.KindX509SPKI}, named(catalog.kinds([]access.Key{northKey, southKey})),
		"what a catalog declares is told to whoever reads its connection, and the account that only a configured key holds is not")
}

// The kinds that a caller is told of follow the connections that the person records: a connection that it does not record holds nothing that is told to anyone, and one that it records from now on does.
func TestKeyKindsToldFollowTheConnectionsThePersonRecordsAndNotThoseItDoesNot(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north")
	rig.connections("acme",
		acmeConnection("north", append(serverKeys(northOrigin, northAuthority), configuredKey(link.KindAWSAccount, acmeAccount))...),
		acmeConnection("south", configuredKey(link.KindAWSAccount, acmeAccount)))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	source := graphLinkSource{ingest: rig.ingest}
	kinds := func(keys ...access.Key) []string {
		names := make([]string, 0, 3)
		for _, kind := range source.Kinds(keys) {
			names = append(names, kind.Name)
		}
		return names
	}
	northKey, southKey, host := access.Key{Plugin: "acme", Connection: "north"}, access.Key{Plugin: "acme", Connection: "south"}, access.HostKey()

	assert.Equal(t, []string{link.KindAWSAccount, link.KindHTTPOrigin, link.KindX509SPKI}, kinds(host, northKey))
	assert.Empty(t, kinds(host, southKey), "a connection that the person does not record is told of to no one")
	assert.Empty(t, kinds(northKey), "and nothing is told to a caller that may not read the host environment")

	rig.settings.set(true, "acme/north", "acme/south")
	rig.ingest.SettingsChanged()
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Equal(t, []string{link.KindAWSAccount}, kinds(host, southKey), "and it is told once the person records the connection")
}

package resource

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// What a plugin lists with a connection from its own configuration is recorded with the connection whether or not it is connected, and the rules that join those keys stay in force while the
// connections that hold them are closed. The tests that say who may read what is recorded, and what a connection the person does not record leaves behind, are in
// graph_host_connection_keys_reach_test.go.

// The values of two test clusters, as the configuration of a connection spells them and as the kinds write them.
const (
	northOriginSpelled    = "HTTPS://North.Acme.Test:443/"
	northOrigin           = "https://north.acme.test"
	northAuthoritySpelled = "0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF"
	northAuthority        = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	southOrigin           = "https://south.acme.test"
	southAuthority        = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	acmeAccount           = "123456789012"
	acmeCluster           = "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10"
)

// pairRuleName is the rule that the SDK names for the origin of a server and the public key of its authority.
const pairRuleName = "same " + link.KindX509SPKI + " with " + link.KindHTTPOrigin

// configuredKey is a key that a plugin lists with a connection.
func configuredKey(kind, value string) link.ConnectionKey {
	return link.ConnectionKey{Kind: kind, Value: value}
}

// heldKey is a key as a node holds it.
func heldKey(kind, value string) graphhistory.Key {
	return graphhistory.Key{Kind: kind, Value: value, Relationship: ""}
}

// serverKeys are the keys that a connection to a cluster lists from its configuration: where the API server is, and the public key of the authority that signs its certificate.
func serverKeys(origin, authority string) []link.ConnectionKey {
	return []link.ConnectionKey{configuredKey(link.KindHTTPOrigin, origin), configuredKey(link.KindX509SPKI, authority)}
}

// holding is what a connection that holds keys of the kinds, and refers to nothing, adds to the rules.
func holding(kinds ...string) configuredKinds { return configuredKinds{held: kinds, referred: nil} }

// acmeConnection is a connection as its plugin lists it.
func acmeConnection(id string, keys ...link.ConnectionKey) types.Connection {
	return types.Connection{ID: id, Name: "Connection " + id, Keys: keys}
}

// startKeysRig is the writers of the host environment over the plugins the test names, with the history on and idle.
func startKeysRig(t *testing.T, plugins ...string) *hostRig {
	t.Helper()
	rig := buildHostRigOver(t, newHostSink(), true, true, plugins...)
	require.NoError(t, rig.ingest.attachHost(), "the writers of the host environment can be written together")
	rig.settle()
	return rig
}

// connect makes a connection connected, as far as the host environment sees it: the plan of the connection holds the keys that the catalog of its plugin declares.
func (r *hostRig) connect(t *testing.T, plugin, connection string, catalog ...graphhistory.Key) {
	t.Helper()
	connected := r.ingest.newConnection(ingestConnectionKey{pluginID: plugin, connection: connection})
	connected.plan.connectionKeys = catalog
	r.ingest.mu.Lock()
	r.ingest.connections[connected.key] = connected
	r.ingest.mu.Unlock()
	t.Cleanup(connected.cancel)
	r.ingest.hostChangedFor(plugin)
}

// keyChanges reads every key that began or ended in the host environment, in order of time.
func (r *hostRig) keyChanges(t *testing.T) []graphhistory.KeyChange {
	t.Helper()
	query := graphhistory.KeyChangesQuery{Allow: []graphhistory.Population{{Environment: r.environment(t), Type: hostgraph.ConnectionType, Scope: ""}}}
	var changes []graphhistory.KeyChange
	for {
		page, err := r.sink.KeyChanges(context.Background(), query)
		require.NoError(t, err)
		changes = append(changes, page.Keys...)
		if page.Next == "" {
			return changes
		}
		query.Cursor = page.Next
	}
}

// sequenceOf says how a key began and ended, in order.
func sequenceOf(changes []graphhistory.KeyChange, key graphhistory.Key) []graphhistory.ChangeKind {
	var sequence []graphhistory.ChangeKind
	for _, change := range changes {
		if change.Key == key {
			sequence = append(sequence, change.Kind)
		}
	}
	return sequence
}

// SetKeyLinkRules tells what the ingest gave the history, as the real one would take it.
func (s *hostSink) SetKeyLinkRules(ctx context.Context, rules []graphhistory.KeyLinkRule) error {
	s.mu.Lock()
	s.ruleSets = append(s.ruleSets, append([]graphhistory.KeyLinkRule(nil), rules...))
	s.mu.Unlock()
	return s.Reference.SetKeyLinkRules(ctx, rules)
}

// ruleCalls lists the sets of rules the ingest gave the history, in order.
func (s *hostSink) ruleCalls() [][]graphhistory.KeyLinkRule {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]graphhistory.KeyLinkRule(nil), s.ruleSets...)
}

func TestConnectionWriterRecordsTheKeysAConnectionListsFromItsConfigurationWhileItIsClosed(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north")
	rig.connections("acme", acmeConnection("north", serverKeys(northOriginSpelled, northAuthoritySpelled)...))

	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()

	require.Empty(t, rig.ingest.held(), "no connection is connected: there is no plan, and no catalog")
	for _, key := range []graphhistory.Key{heldKey(link.KindHTTPOrigin, northOrigin), heldKey(link.KindX509SPKI, northAuthority)} {
		holders := rig.find(t, graphhistory.FindQuery{Key: key})
		require.Len(t, holders, 1, key.Kind)
		assert.Equal(t, "acme/north", holders[0].Ref.Name, "a connection that is closed holds the keys its plugin lists from its configuration: %s", key.Kind)
	}
	assert.Empty(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, northOriginSpelled)}), "each is held as its kind writes it, and a spelling that the kind does not write is no key")
	assert.Zero(t, rig.ingest.HostMarks().KeysRefused)
}

// A disconnect closed every key of a connection, so that a link that a connection had lasted as long as a session did. The keys that the connection holds from its configuration are
// there while it is closed, and stay open across a connect and a disconnect; the keys that its plugin declares in its catalog exist while it is connected, and the history closes them at a
// disconnect and opens them again at the next connect.
func TestConnectionWriterKeepsTheConfiguredKeysOpenAcrossAConnectAndADisconnectAndClosesAndReopensTheKeysOfTheCatalog(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north")
	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, northAuthority)...))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	cluster := heldKey(link.KindK8sCluster, acmeCluster)

	rig.connect(t, "acme", "north", cluster)
	rig.waitEvents(t, 1)
	rig.ingest.connectionStopped("acme", "north")
	rig.waitEvents(t, 1)
	rig.connect(t, "acme", "north", cluster)
	rig.waitEvents(t, 1)
	rig.settle()

	changes := rig.keyChanges(t)
	opened := []graphhistory.ChangeKind{graphhistory.ChangeAdded}
	assert.Equal(t, opened, sequenceOf(changes, heldKey(link.KindHTTPOrigin, northOrigin)), "the origin is opened once, and is open still after a connect, a disconnect and a connect")
	assert.Equal(t, opened, sequenceOf(changes, heldKey(link.KindX509SPKI, northAuthority)), "and so is the authority")
	assert.Equal(t, []graphhistory.ChangeKind{graphhistory.ChangeAdded, graphhistory.ChangeRemoved, graphhistory.ChangeAdded}, sequenceOf(changes, cluster),
		"the key of the catalog is opened when the connection connects, closed when it disconnects, and opened again at the next connect")
}

// The keys of a connection that its plugin lists are held to the core table again: a key it refuses is left out and counted, and it is in no node and no count by name or value.
func TestConnectionWriterLeavesOutTheConfiguredKeysTheCoreKindsRefuseAndCountsThemWithoutTheirValues(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north")
	withUser := "https://operator@north.acme.test"
	rig.connections("acme", acmeConnection("north",
		configuredKey(link.KindHTTPOrigin, northOrigin), configuredKey(link.KindX509SPKI, "not a hash"), configuredKey(link.KindHTTPOrigin, withUser), configuredKey("acme.serial", "SERIAL-7")))

	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()

	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 0, Invalid: 0, KeysRefused: 3}, rig.ingest.HostMarks(),
		"a key whose kind is not a core kind, a value that its kind does not accept and an origin with a user in it are each counted")
	assert.Len(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, northOrigin)}), 1, "the key that the core kinds accept is recorded all the same")
	for _, refused := range []graphhistory.Key{heldKey(link.KindHTTPOrigin, withUser), heldKey(link.KindX509SPKI, "not a hash"), heldKey("acme.serial", "SERIAL-7")} {
		assert.Empty(t, rig.find(t, graphhistory.FindQuery{Key: refused}), "no node holds %s", refused.Kind)
	}
}

// A value of a kind that the host stores as a hash is stored as the keyed hash for a configured key as for a key of a catalog: the node holds the hash and the plain value goes nowhere, and with no
// key to hash with the key is left out and counted as withheld, which is not the count of the keys that the core kinds refuse.
func TestConnectionWriterStoresAConfiguredKeyOfASensitiveKindAsTheHashAndLeavesItOutAndCountsItWhenNoKeyHashesIt(t *testing.T) {
	sensitive := func(kind string) bool { return kind == link.KindAWSAccount }
	for name, hasher := range map[string]GraphKeyHasher{"a custody with a key": &countingKeyHasher{}, "a custody with none": &fakeKeyHasher{ready: false}} {
		rig := startKeysRig(t, "acme")
		rig.ingest.SetKeyPolicy(NewGraphKeyPolicy(hasher, sensitive))
		rig.settings.set(true, "acme/north")
		rig.connections("acme", acmeConnection("north", configuredKey(link.KindAWSAccount, acmeAccount), configuredKey(link.KindHTTPOrigin, northOrigin)))

		rig.ctrl.emitConnectionSync("acme")
		rig.waitEvents(t, 1)
		rig.settle()

		assert.Empty(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindAWSAccount, acmeAccount)}), "%s: no node holds the plain value", name)
		assert.Len(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindHTTPOrigin, northOrigin)}), 1, "%s: the other key is recorded", name)
		if _, hashes := hasher.(*countingKeyHasher); hashes {
			assert.Len(t, rig.find(t, graphhistory.FindQuery{Key: heldKey(link.KindAWSAccount, "h:aws.account:12")}), 1, "%s: the node holds the hash", name)
			assert.Equal(t, hostgraph.Marks{}, rig.ingest.HostMarks(), name)
			continue
		}
		assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 1, Invalid: 0, KeysRefused: 0}, rig.ingest.HostMarks(), "%s: the key is withheld, and none is refused", name)
	}
}

func TestHostConnectionsListTheConfiguredKeysFirstAndThenTheKeysOfTheCatalogWhileTheConnectionIsConnected(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north")
	rig.connections("acme", acmeConnection("north", serverKeys(northOriginSpelled, northAuthoritySpelled)...))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	origin, authority, cluster := heldKey(link.KindHTTPOrigin, northOrigin), heldKey(link.KindX509SPKI, northAuthority), heldKey(link.KindK8sCluster, acmeCluster)
	keysOf := func() []graphhistory.Key {
		plugins := rig.ingest.hostConnections("acme", 10)
		require.Len(t, plugins, 1)
		require.Len(t, plugins[0].Connections, 1)
		return plugins[0].Connections[0].Keys
	}

	assert.Equal(t, []graphhistory.Key{origin, authority}, keysOf(), "a connection that is closed holds the keys of its configuration")

	rig.connect(t, "acme", "north", cluster)
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Equal(t, []graphhistory.Key{origin, authority, cluster}, keysOf(), "while it is connected it holds the keys of its catalog besides, and the configured ones come first")

	rig.ingest.connectionStopped("acme", "north")
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Equal(t, []graphhistory.Key{origin, authority}, keysOf(), "and only those again once it is closed")
}

func TestConfiguredKeysContributionIsTheKindsTheConnectionsHoldOnceForEachSetOfKinds(t *testing.T) {
	account := heldKey(link.KindAWSAccount, acmeAccount)
	server := []string{link.KindHTTPOrigin, link.KindX509SPKI}
	assert.Equal(t, holding(server...), configuredKindsOf(acmeConnection("north", configuredKey(link.KindX509SPKI, northAuthoritySpelled), configuredKey(link.KindHTTPOrigin, northOriginSpelled), configuredKey(link.KindX509SPKI, southAuthority))),
		"the kinds a connection holds are sorted, once each")
	assert.Equal(t, holding(link.KindHTTPOrigin), configuredKindsOf(acmeConnection("north", configuredKey(link.KindHTTPOrigin, northOrigin), configuredKey(link.KindX509SPKI, "not a hash"), configuredKey("acme.serial", "x"))),
		"and a key that the core table refuses holds no kind")

	contribution := configuredKeyContribution("acme", []configuredKinds{holding(server...), holding(server...), holding(link.KindAWSAccount), {}})

	require.NotNil(t, contribution)
	assert.Equal(t, []keyHolder{
		{name: "acme/", connection: true, kinds: []string{link.KindAWSAccount}},
		{name: "acme/", connection: true, kinds: []string{link.KindHTTPOrigin, link.KindX509SPKI}},
	}, contribution.holders, "connections that hold the same kinds are one holder, and each holder is a connection")
	assert.Equal(t, []keyKind{
		{name: link.KindAWSAccount, cardinality: link.Exclusive, strength: link.Strong},
		{name: link.KindHTTPOrigin, cardinality: link.Shared, strength: link.Strong},
		{name: link.KindX509SPKI, cardinality: link.Shared, strength: link.Strong},
	}, contribution.kinds, "the kinds are those of the core table")
	assert.Empty(t, contribution.references, "a configured key is held, and none refers to a value")
	assert.Nil(t, configuredKeyContribution("acme", []configuredKinds{{}, {}}), "no connection holds a key: nothing is added to the rules")
	keys, withheld, refused := configuredKeysOf(types.Connection{Keys: []link.ConnectionKey{configuredKey(link.KindAWSAccount, acmeAccount), configuredKey("acme.serial", "x")}}, nil, nil)
	assert.Equal(t, []graphhistory.Key{account}, keys)
	assert.Zero(t, withheld)
	assert.Equal(t, 1, refused, "each key that a connection lists is held, withheld or refused")
}

// The origin and the public key of the authority of a server say that two resources are one cluster only together, so a connection must hold both for the pair to be in force. The rules are
// what the connections that the plugin lists hold, closed or not: the pair is in force while every connection that holds it is closed.
func TestKeyRulesKeepThePairInForceWhileEveryConnectionThatHoldsItIsClosedAndSendTheSetOnce(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north", "acme/south")
	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, northAuthority)...), acmeConnection("south", serverKeys(southOrigin, southAuthority)...))

	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 2)
	rig.settle()

	require.Empty(t, rig.ingest.held(), "every connection is closed")
	assert.Equal(t, []string{pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()), "the hub joins the live ends of a pair with the rules in force")
	calls := rig.sink.ruleCalls()
	require.Len(t, calls, 1, "the history is given the set once, for two connections that hold the same kinds")
	assert.Equal(t, []string{pairRuleName}, ruleNames(calls[0]))
	require.NoError(t, graphhistory.ValidateKeyLinkRules(calls[0]))

	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, southAuthority)...), acmeConnection("south", serverKeys(southOrigin, northAuthority)...))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 2)
	rig.settle()
	assert.Len(t, rig.sink.ruleCalls(), 1, "connections that hold other values of the same kinds change no rule, and tell no one")
}

func TestKeyRulesMakeNoPairWhenNoConnectionHoldsBothKinds(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north", "acme/south")
	rig.connections("acme", acmeConnection("north", configuredKey(link.KindHTTPOrigin, northOrigin)), acmeConnection("south", configuredKey(link.KindX509SPKI, southAuthority)))

	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 2)
	rig.settle()

	assert.Empty(t, rig.ingest.ruleSet.rules(), "one connection holds the origin and another the authority: no plugin can ask for a pair that none of its connections holds")
	assert.Empty(t, rig.sink.ruleCalls(), "and a history that has no rule to hold is not told of one")
}

// The rules follow the connections that the person records: a connection that holds another kind makes a rule while it is recorded, and none when the person turns its switch off.
func TestKeyRulesFollowTheConnectionsThePersonRecordsAndTheKindsTheyHold(t *testing.T) {
	rig := startKeysRig(t, "acme")
	rig.settings.set(true, "acme/north")
	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, northAuthority)...), acmeConnection("south", configuredKey(link.KindAWSAccount, acmeAccount)))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	require.Equal(t, []string{pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()), "a connection that is not recorded holds nothing that makes a rule")

	rig.settings.set(true, "acme/north", "acme/south")
	rig.ingest.SettingsChanged()
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Equal(t, []string{"same aws.account", pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()), "an account that two connections may hold is joined once the connection that holds it is recorded")
	require.Len(t, rig.sink.ruleCalls(), 2)

	rig.settings.set(true, "acme/north")
	rig.ingest.SettingsChanged()
	rig.waitEvents(t, 2)
	rig.settle()
	assert.Equal(t, []string{pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()), "and it takes its rule with it when the person stops recording it")
	require.Len(t, rig.sink.ruleCalls(), 3)
	assert.Equal(t, []string{pairRuleName}, ruleNames(rig.sink.ruleCalls()[2]))
}

// A plugin that stops, or is uninstalled, adds nothing to the rules: what its connections held goes with it, and comes back when the plugin lists again.
func TestKeyRulesTakeBackWhatThePluginsConnectionsHeldWhenItStopsOrIsRemovedAndKeepWhatOtherPluginsHold(t *testing.T) {
	rig := startKeysRig(t, "acme", "widgets")
	rig.settings.set(true, "acme/north", "widgets/gear")
	rig.connections("acme", acmeConnection("north", serverKeys(northOrigin, northAuthority)...))
	rig.connections("widgets", acmeConnection("gear", configuredKey(link.KindAWSAccount, acmeAccount)))
	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.ctrl.emitConnectionSync("widgets")
	rig.waitEvents(t, 1)
	rig.settle()
	require.Equal(t, []string{"same aws.account", pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()))

	rig.ingest.pluginStopped("acme")
	assert.Equal(t, "reset", rig.waitEvents(t, 1)[0].kind)
	rig.settle()
	assert.Equal(t, []string{"same aws.account"}, ruleNames(rig.ingest.ruleSet.rules()), "a plugin that stopped adds nothing, and another plugin's connections still hold what they hold")

	rig.ctrl.emitConnectionSync("acme")
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Equal(t, []string{"same aws.account", pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()), "and it adds what its connections hold when it lists again")

	_ = rig.ctrl.OnPluginUninstalled("acme")
	rig.waitEvents(t, 2)
	rig.settle()
	assert.Equal(t, []string{"same aws.account"}, ruleNames(rig.ingest.ruleSet.rules()), "a plugin that is gone for good adds nothing")
	last := rig.sink.ruleCalls()
	assert.Equal(t, []string{"same aws.account"}, ruleNames(last[len(last)-1]), "and the history is given the set it makes")
}

// Opening and closing a connection whose catalog holds the kinds that its plugin's connections already hold from their configuration changes no rule: a set that is sent is a set that
// every read of every instant joins keys with, and one that is not new is told to no one.
func TestKeyRulesAreSentOnceWhileConnectionsOpenAndCloseAndTheKindsThePluginsConnectionsHoldAreTheSame(t *testing.T) {
	sink := newIngestSink()
	catalog := newGraphKeyCatalog(sink, logging.NewNop())
	ctx := context.Background()
	server := holding(link.KindHTTPOrigin, link.KindX509SPKI)
	north, south := ingestConnectionKey{pluginID: "acme", connection: "north"}, ingestConnectionKey{pluginID: "acme", connection: "south"}
	held := map[ingestConnectionKey]configuredKinds{north: server}

	catalog.replaceConfigured("", held)
	catalog.send(ctx)
	require.Len(t, sink.ruleCalls(), 1)
	assert.Equal(t, []string{pairRuleName}, ruleNames(sink.ruleCalls()[0]))

	declared := contributionOf(t, "acme", keysCatalog("acme", nil, serverKeys(northOrigin, northAuthority)...))
	catalog.set(north, &declared)
	catalog.send(ctx)
	assert.Len(t, sink.ruleCalls(), 1, "a connection that connects with the same kinds in its catalog changes nothing")
	catalog.drop(north)
	catalog.send(ctx)
	assert.Len(t, sink.ruleCalls(), 1, "and one that disconnects leaves the rules of its configuration in force")
	catalog.replaceConfigured("acme", held)
	catalog.replaceConfigured("widgets", nil)
	catalog.send(ctx)
	assert.Len(t, sink.ruleCalls(), 1, "a listing of the same kinds is no change, and a plugin that adds nothing and is told to add nothing is none")

	catalog.replaceConfigured("acme", map[ingestConnectionKey]configuredKinds{north: server, south: holding(link.KindAWSAccount)})
	catalog.send(ctx)
	require.Len(t, sink.ruleCalls(), 2, "a connection that holds another kind changes the set, and the set is sent")
	assert.Equal(t, []string{"same aws.account", pairRuleName}, ruleNames(sink.ruleCalls()[1]))

	catalog.replaceConfigured("acme", nil)
	catalog.send(ctx)
	require.Len(t, sink.ruleCalls(), 3)
	assert.Empty(t, sink.ruleCalls()[2])
}

// The hazard of a pair that leaves with a session, through a real connection: the rules that the keys of its configuration need are in force before it connects, stay while it is connected, and are in
// force after it disconnects, and the history is given one set throughout.
func TestKeyRulesOfAConnectionsConfigurationOutliveItsSession(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	pair := serverKeys(northOrigin, northAuthority)
	rig.provider.declareKeys("r1", nil, nil, pair)
	rig.ctrl.connsMu.Lock()
	rig.ctrl.connections["p1"] = []types.Connection{{ID: "conn-1", Name: "North", Keys: pair}}
	rig.ctrl.connsMu.Unlock()
	require.NoError(t, rig.ingest.attachHost())
	rig.ingest.connectionsListed("p1")
	rig.waitFrames(t, "the rules of the configuration", func(sink *ingestSink) bool { return len(sink.ruleCalls()) == 1 })
	assert.Equal(t, []string{pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()), "the pair is in force before the connection connects")

	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted)
	rig.waitFrames(t, "listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })
	assert.Equal(t, []string{pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()), "and while it is connected")

	stopped := rig.ingest.connectionStopped("p1", "conn-1")
	require.NotNil(t, stopped)
	require.Eventually(t, func() bool {
		rig.ingest.mu.Lock()
		defer rig.ingest.mu.Unlock()
		_, ending := rig.ingest.ending[stopped]
		return !ending
	}, hostGuard, time.Millisecond, "the session of the connection ended, and with it the rules of its catalog")
	assert.Equal(t, []string{pairRuleName}, ruleNames(rig.ingest.ruleSet.rules()), "the pair is in force after the disconnect: the links of a connection that is closed are no less than they were")
	assert.Len(t, rig.sink.ruleCalls(), 1, "and the history was given one set, whether the connection was open or closed")
}

// countingKeyHasher is a key custody that says how many times it was asked for its key and for the hash of a value.
type countingKeyHasher struct {
	mu       sync.Mutex
	prepares int
	hashes   int
}

func (h *countingKeyHasher) Prepare(context.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prepares++
	return true
}

func (h *countingKeyHasher) Hash(kind, value string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.hashes++
	return fmt.Sprintf("h:%s:%d", kind, len(value)), true
}

// counts says how many times the custody was asked for its key, and how many values it hashed.
func (h *countingKeyHasher) counts() (int, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.prepares, h.hashes
}

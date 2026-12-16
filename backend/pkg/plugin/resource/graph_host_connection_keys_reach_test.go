package resource

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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

// What a caller can read of the rules, and so of every link that keys make, is the same whether or not a connection that the person does not record holds keys: the sets of rules that the history
// is given, and the nodes that it holds, are the same, and a change of what such a connection holds sends no set.
func TestKeyRulesConfiguredKeysReachAreTheSameWhetherOrNotAConnectionThePersonDoesNotRecordHoldsKeys(t *testing.T) {
	run := func(hidden ...types.Connection) ([][]string, []string) {
		rig := startKeysRig(t, "acme")
		rig.settings.set(true, "acme/north")
		rig.connections("acme", append([]types.Connection{acmeConnection("north", serverKeys(northOrigin, northAuthority)...)}, hidden...)...)
		rig.ctrl.emitConnectionSync("acme")
		rig.waitEvents(t, 1)
		rig.settle()
		var sets [][]string
		for _, set := range rig.sink.ruleCalls() {
			sets = append(sets, ruleNames(set))
		}
		return sets, rig.nodes(t)
	}
	alone, aloneNodes := run()
	with, withNodes := run(
		acmeConnection("south", configuredKey(link.KindAWSAccount, acmeAccount)),
		acmeConnection("east", serverKeys(southOrigin, southAuthority)...),
		acmeConnection("west", configuredKey(link.KindX509SPKI, "not a hash")),
	)

	assert.Equal(t, [][]string{{pairRuleName}}, alone)
	assert.Equal(t, alone, with, "the rules are those of what the person records")
	assert.Equal(t, aloneNodes, withNodes, "and so are the nodes")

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
	held := configuredKeyContribution("acme", [][]graphhistory.Key{{heldKey(link.KindHTTPOrigin, northOrigin), heldKey(link.KindX509SPKI, northAuthority)}})
	require.NotNil(t, held)
	require.True(t, catalog.replaceConfigured("acme", map[string]keyContribution{"acme": *held}))
	require.Equal(t, []string{pairRuleName}, ruleNames(catalog.rules()))

	assert.False(t, catalog.replaceConfigured("widgets", map[string]keyContribution{"acme": *held}), "a listing of one plugin sets the contribution of that plugin and of no other")
	assert.True(t, catalog.replaceConfigured("acme", map[string]keyContribution{"widgets": *held}), "and a plugin that the listing does not name adds nothing")
	assert.Empty(t, catalog.rules(), "so that what a name does not say is not in force")
}

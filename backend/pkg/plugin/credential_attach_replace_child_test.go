package plugin

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A connection whose credential sources are replaced, dropped or kept while its client runs, with a real plugin process, a real
// resource controller and the manager's own hook (credential_attach_child_test.go). The plugin's client takes its source when
// it is made and is asked, by the check of the connection, what that source serves: "ok", the revision and a digest of the
// material, or "err:" and the class. Whenever the host says that a connection is connected, the client that runs must be able
// to say "ok": a client on a source that the plugin retired is a connection that is told to be connected and is not.

const (
	// credentialChildLoadFailsEnv names the file whose existence makes the discovery of the child fail
	// (credential_registry_child_test.go).
	credentialChildLoadFailsEnv = "OMNIVIEW_CREDENTIAL_TEST_LOAD_FAILS_FILE"
	// credentialChildWatchEnv, when it is set, gives the child a connection watch: it tells the host whenever its connections
	// changed (credentialBrowser).
	credentialChildWatchEnv = "OMNIVIEW_CREDENTIAL_TEST_WATCH"
)

// newAttachChainWithWatch is the chain of newAttachChain, whose plugin tells the host when its connections change.
func newAttachChainWithWatch(t *testing.T) *attachChain {
	t.Helper()
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	t.Setenv(credentialChildWatchEnv, "1")
	c.load()
	c.adopt()
	return c
}

// newAttachChainWithFailingDiscovery is the chain of newAttachChain, whose plugin fails the discovery of its connections while
// the file this returns exists.
func newAttachChainWithFailingDiscovery(t *testing.T) (*attachChain, string) {
	t.Helper()
	c := newUnloadedAttachChain(t, credential.PluginID, "resource")
	fails := filepath.Join(t.TempDir(), "discovery-fails")
	t.Setenv(credentialChildLoadFailsEnv, fails)
	c.load()
	c.adopt()
	return c, fails
}

// loadConnections asks the controller for the connections of the plugin, as a window and the plugin's start do.
func (c *attachChain) loadConnections() error {
	_, err := c.ctrl.LoadConnections(c.hostContext(), credentialPluginID)
	return err
}

// listed is how many connections the controller lists for the plugin.
func (c *attachChain) listed() int {
	c.t.Helper()
	connections, err := c.ctrl.ListConnections(c.hostContext(), credentialPluginID)
	require.NoError(c.t, err)
	return len(connections)
}

// failDiscovery makes the plugin's discovery fail from now on, and mend makes it answer again.
func failDiscovery(t *testing.T, file string) {
	t.Helper()
	require.NoError(t, os.WriteFile(file, nil, 0o600))
}

func mendDiscovery(t *testing.T, file string) {
	t.Helper()
	require.NoError(t, os.Remove(file))
}

// readiness is the plugin's own account of its client of the connection: whether it registers one.
func (c *attachChain) readiness(connection string) sdktypes.ConnectionStatusCode {
	c.t.Helper()
	readiness, ok := c.provider().(resourcev2.ConnectionReadinessProvider)
	require.True(c.t, ok, "the plugin reports the readiness of its connections")
	status, err := readiness.GetConnectionStatus(c.hostContext(), connection)
	require.NoError(c.t, err)
	return status.Status
}

// readinessAtAttach records what the plugin says of its client of the connection each time an attach reaches it: a client that
// runs when a set is replaced is a client whose sources the replacement ends.
func (c *attachChain) readinessAtAttach() *[]sdktypes.ConnectionStatusCode {
	seen := &[]sdktypes.ConnectionStatusCode{}
	c.observer.arrange(func(_ context.Context, connection string, _ uint64, _ []credential.SourceRef, forward func() error) error {
		*seen = append(*seen, c.readiness(connection))
		return forward()
	})
	return seen
}

// changeProfileInsidePlugin is what a plugin does when it changes the configuration of a connection itself, as it does when the
// file it discovers it from changes: its client is stopped, its sources are retired and nobody tells the host.
func (c *attachChain) changeProfileInsidePlugin(connection, endpoint string) {
	c.t.Helper()
	overlay, ok := c.provider().(resourcev2.ConnectionOverlayProvider)
	require.True(c.t, ok, "the plugin takes a connection overlay")
	require.NoError(c.t, overlay.ApplyConnectionOverlay(c.hostContext(), resourcev2.ConnectionOverlay{
		Upserts:     []sdktypes.Connection{{ID: connection, Data: map[string]any{"endpoint": endpoint}}},
		DisabledIDs: nil,
	}))
}

// A binding that changes while the client of the connection runs is applied by stopping that client first. The SDK does not
// redirect a running client to the new set: it ends the client's sources, and a start that found the client running joined it
// and answered connected, with the client on a source that was gone. The plugin says that it has no client when the new set
// reaches it, the references of the old set are dead, and the client that runs afterwards serves the new revision.
func TestABindingThatChangesUnderARunningClientStopsItBeforeTheNewSetIsAttachedAndStartsAnother(t *testing.T) {
	c := newAttachChain(t)
	c.bind("conn-1", onAPI("cred-1"))
	atAttach := c.readinessAtAttach()
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"))
	require.Equal(t, sdktypes.ConnectionStatusConnected, c.readiness("conn-1"), "the client runs")

	c.bind("conn-1", onAPI("cred-2"))
	require.NoError(t, c.start("conn-1"))

	attached := c.observer.attaches()
	require.Len(t, attached, 2)
	require.EqualValues(t, 2, attached[1].revision)
	require.Equal(t, []sdktypes.ConnectionStatusCode{sdktypes.ConnectionStatusDisconnected, sdktypes.ConnectionStatusDisconnected}, *atAttach,
		"the plugin had no client when each set reached it: the client of the old set was stopped first")
	require.False(t, c.served(first.refs[0]), "the references of the old set are dead")
	require.True(t, c.served(attached[1].refs[0]))
	require.Equal(t, "ok:1:"+digestOf("material-2"), c.check("conn-1"), "the client that runs serves the new revision, not a retired source")
	require.Equal(t, []string{"conn-1=ok", "conn-1=ok"}, c.plugin(), "the plugin made a second client: the start did not join the first")
}

// What a stop that the provider failed leaves is a connection whose epoch moved and whose client the plugin still runs, on the
// set the host serves. The next start does not attach over it: it stops the client first, and the client that runs afterwards
// is made from the set that was attached. The plugin is made to run such a client here by starting it behind the controller
// after a stop that went through.
func TestAStartUnderAMovedEpochFindsTheClientAFailedStopLeftAndStopsItBeforeItAttaches(t *testing.T) {
	c := newAttachChain(t)
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]
	require.NoError(t, c.stop("conn-1"))
	_, err := c.provider().StartConnection(c.hostContext(), "conn-1")
	require.NoError(t, err, "a client that runs although the host stopped the connection")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "on the set the host still serves")
	atAttach := c.readinessAtAttach()

	require.NoError(t, c.start("conn-1"))

	attached := c.observer.attaches()
	require.Len(t, attached, 2)
	require.Equal(t, []sdktypes.ConnectionStatusCode{sdktypes.ConnectionStatusDisconnected}, *atAttach,
		"the client that ran was stopped before the attach reached the plugin")
	require.False(t, c.served(first.refs[0]))
	require.True(t, c.served(attached[1].refs[0]))
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "the client that runs is made from the set that was attached")
	require.Equal(t, []string{"conn-1=ok", "conn-1=ok", "conn-1=ok"}, c.plugin(), "and it is a client of its own")
}

// A plugin that changes the configuration of a connection itself retires the sources of the connection, and the host is not
// told. The host takes the set for current and the start fails as unauthorized: the first start after the change is that
// failure, and what the user sees is a connection that failed with "unauthorized". The failure drops the sources the host
// served, so that the next start attaches a set again and goes through; before, every start failed the same way, with the old
// references served all the while, until the connection was stopped.
func TestAPluginThatRetiresTheSourcesOfAConnectionItselfFailsOneStartAndTheNextAttachesAgain(t *testing.T) {
	c := newAttachChain(t)
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]
	c.changeProfileInsidePlugin("conn-1", "https://moved")
	require.True(t, c.served(first.refs[0]), "the host was not told: it still serves the old reference")

	requireCode(t, "UNAUTHORIZED", c.start("conn-1"))

	require.Len(t, c.observer.attaches(), 1, "the set was taken for current: nothing was attached")
	require.False(t, c.served(first.refs[0]), "and the failure dropped it")
	require.Equal(t, []string{"conn-1=ok", "conn-1=err:credential-required"}, c.plugin())
	state := c.stateOf("conn-1")
	require.Equal(t, sdktypes.ConnectionStatusFailed, state.Readiness, "the connection reads as failed, with the reason every unauthorized start has")
	require.NotNil(t, state.ReadinessError)
	require.Equal(t, "UNAUTHORIZED", state.ReadinessError.Code)

	require.NoError(t, c.start("conn-1"))

	attached := c.observer.attaches()
	require.Len(t, attached, 2)
	require.EqualValues(t, 2, attached[1].revision, "a set again, under a greater revision")
	require.True(t, c.served(attached[1].refs[0]))
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"))
	require.Equal(t, []string{"conn-1=ok", "conn-1=err:credential-required", "conn-1=ok"}, c.plugin())
	require.NoError(t, c.start("conn-1"), "and a start of the running connection is as it always was")
	require.Len(t, c.observer.attaches(), 2)
}

// A plugin that tells the host, through its connection watch, that it changed the configuration of a connection itself has the
// host's refresh revoke the sources the host attached for it, and retire its routes, as for a change the host made. The first
// start after the change attaches a set and goes through: it does not fail as unauthorized on a set the plugin dropped.
func TestAWatchRefreshThatSeesThePluginRetireTheSourcesOfAConnectionRevokesThemAndTheNextStartGoesThrough(t *testing.T) {
	c := newAttachChainWithWatch(t)
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]
	revoked := make(chan []string, 4)
	c.hook.mu.Lock()
	c.hook.after = func(connections []string) { revoked <- connections }
	c.hook.mu.Unlock()

	c.changeProfileInsidePlugin("conn-1", "https://moved")

	require.Equal(t, []string{"conn-1"}, receive(t, revoked, "the host's refresh to revoke what the plugin changed"))
	require.False(t, c.served(first.refs[0]), "the old reference is dead before the host is asked to start anything")
	require.NoError(t, c.start("conn-1"), "the first start after the change goes through")
	attached := c.observer.attaches()
	require.Len(t, attached, 2)
	require.EqualValues(t, 2, attached[1].revision)
	require.True(t, c.served(attached[1].refs[0]))
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"))
	require.Equal(t, []string{"conn-1=ok", "conn-1=ok"}, c.plugin())
}

// A start of a connection that the controller does not list goes on to the plugin with the set the plugin holds, unless the host
// holds sources for it or binds some to it: here the host holds a set, the list was emptied by a discovery that failed, and the
// binding changed meanwhile. The start attaches the set of the new binding, and the old references are dead.
func TestAStartOfAConnectionTheListLostAppliesTheBindingThatChangedMeanwhile(t *testing.T) {
	c, fails := newAttachChainWithFailingDiscovery(t)
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]
	require.NoError(t, c.stop("conn-1"))
	failDiscovery(t, fails)
	require.Error(t, c.loadConnections(), "the discovery fails")
	require.Zero(t, c.listed(), "and the controller lists nothing")
	c.bind("conn-1", onAPI("cred-2"))

	require.NoError(t, c.start("conn-1"))

	attached := c.observer.attaches()
	require.Len(t, attached, 2, "the start attached a set though the controller did not list the connection")
	require.EqualValues(t, 2, attached[1].revision)
	require.False(t, c.served(first.refs[0]), "the old reference is no longer served")
	require.Equal(t, "ok:1:"+digestOf("material-2"), c.check("conn-1"), "and the client that runs is made from the new binding")

	requireCode(t, "NOT_FOUND", c.start("ghost"))
	require.Len(t, c.observer.attaches(), 2, "a connection nobody lists, bound to nothing and held nothing for, is left to the plugin")
}

// A load that succeeds after a failed one does not take the sources of a client that ran through both: the failed load emptied
// the list, and the load that followed found every connection new. The references are served as before, the client serves what
// it did, and a start of the connection after the two loads finds its set current: it attaches nothing and stops nothing.
func TestALoadThatSucceedsAfterAFailedOneLeavesTheClientThatRanThroughBothAndItsSources(t *testing.T) {
	c, fails := newAttachChainWithFailingDiscovery(t)
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"))
	failDiscovery(t, fails)
	require.Error(t, c.loadConnections())
	require.Zero(t, c.listed())
	mendDiscovery(t, fails)

	require.NoError(t, c.loadConnections())

	require.Equal(t, 3, c.listed(), "the list is whole again")
	require.True(t, c.served(first.refs[0]), "the sources of the client that ran through both loads were not revoked")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "and it serves what it served")
	atAttach := c.readinessAtAttach()
	require.NoError(t, c.start("conn-1"))
	require.Len(t, c.observer.attaches(), 1, "a start of the connection attaches nothing")
	require.Empty(t, *atAttach)
	require.Equal(t, []string{"conn-1=ok"}, c.plugin(), "and starts no second client")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"))
}

// What the plugin changed while the list was lost is retired all the same: the host compares what the plugin lists with what the
// sources were attached under, and the configuration of the connection moved.
func TestALoadThatSucceedsAfterAFailedOneRetiresAConnectionThePluginChangedMeanwhile(t *testing.T) {
	c, fails := newAttachChainWithFailingDiscovery(t)
	c.bind("conn-1", onAPI("cred-1"))
	require.NoError(t, c.start("conn-1"))
	first := c.observer.attaches()[0]
	failDiscovery(t, fails)
	require.Error(t, c.loadConnections())
	c.changeProfileInsidePlugin("conn-1", "https://moved")
	mendDiscovery(t, fails)

	require.NoError(t, c.loadConnections())

	require.False(t, c.served(first.refs[0]), "the plugin changed the connection: its sources are revoked")
	require.NoError(t, c.start("conn-1"))
	require.Len(t, c.observer.attaches(), 2, "and the next start attaches a set again")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"))
}

// stateOf is what the controller says of the connection in its list of states.
func (c *attachChain) stateOf(connection string) resource.ConnectionState {
	c.t.Helper()
	states, err := c.ctrl.GetAllConnectionStates(c.hostContext())
	require.NoError(c.t, err)
	for _, state := range states[credentialPluginID] {
		if state.Connection.ID == connection {
			return state
		}
	}
	require.FailNow(c.t, "the connection is not listed")
	return resource.ConnectionState{}
}

// A plugin that is ahead of the host's list (it changed the connection itself while the host's first attach of it was on its
// way) takes the set under the configuration it has, and its client is made from it. The host records what the plugin answered
// the start with, so the refresh that the plugin's change sets off, which runs after the start, finds nothing changed: the set
// that the client runs on stays served, and the client can say so while the host says that the connection is connected. The
// refresh that a later change of another connection sets off revokes only that connection's set.
func TestAPluginAheadOfTheHostsListKeepsTheSetOfItsClientThroughTheRefreshItsChangeSetsOff(t *testing.T) {
	c := newAttachChainWithWatch(t)
	c.bind("conn-1", onAPI("cred-1"))
	c.bind("conn-2", onAPI("cred-1"))
	require.NoError(t, c.start("conn-2"))
	revoked := make(chan []string, 8)
	c.hook.mu.Lock()
	c.hook.after = func(connections []string) { revoked <- connections }
	c.hook.mu.Unlock()
	onItsWay, hold := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	t.Cleanup(release)
	c.observer.arrange(func(_ context.Context, connection string, _ uint64, _ []credential.SourceRef, forward func() error) error {
		if connection == "conn-1" {
			close(onItsWay)
			<-hold
		}
		return forward()
	})
	started := make(chan error, 1)
	go func() { started <- c.start("conn-1") }()
	receive(t, onItsWay, "the first attach of conn-1 to be on its way")

	c.changeProfileInsidePlugin("conn-1", "https://moved")
	release()

	require.NoError(t, receive(t, started, "the start of conn-1"))
	// One overlay is the whole of what the plugin changes of its connections: it keeps conn-1 as it is and moves conn-2.
	overlay, ok := c.provider().(resourcev2.ConnectionOverlayProvider)
	require.True(t, ok, "the plugin takes a connection overlay")
	require.NoError(t, overlay.ApplyConnectionOverlay(c.hostContext(), resourcev2.ConnectionOverlay{Upserts: []sdktypes.Connection{
		{ID: "conn-1", Data: map[string]any{"endpoint": "https://moved"}},
		{ID: "conn-2", Data: map[string]any{"endpoint": "https://moved"}},
	}}))
	var revokedByThen []string
	for done := false; !done; {
		for _, connection := range receive(t, revoked, "the refresh to revoke the set of conn-2, which the plugin changed after its start") {
			revokedByThen = append(revokedByThen, connection)
			done = done || connection == "conn-2"
		}
	}
	require.Equal(t, []string{"conn-2"}, revokedByThen, "the plugin changed conn-1 before its start, not after it")
	var attached credentialAttached
	for _, seen := range c.observer.attaches() {
		if seen.connection == "conn-1" {
			attached = seen
		}
	}
	require.True(t, c.served(attached.refs[0]), "the set that the client of conn-1 runs on is still served")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "and the client can say so")
	require.Equal(t, sdktypes.ConnectionStatusConnected, c.readiness("conn-1"))
}

// A start whose caller gave up as soon as the plugin had acknowledged the set leaves the set attached and no answer to record;
// the retry finds the set current and does not attach, and it records what the plugin answers. The load that follows a failed one
// then finds the connection as the set was attached and does not take the set from the client that runs on it.
func TestAStartThatFailedAfterItsAttachAndWasRetriedKeepsItsSetThroughAFailedLoadAndAGoodOne(t *testing.T) {
	c, fails := newAttachChainWithFailingDiscovery(t)
	c.bind("conn-1", onAPI("cred-1"))
	ctx, giveUp := context.WithCancel(c.hostContext())
	t.Cleanup(giveUp)
	c.observer.arrange(func(_ context.Context, _ string, _ uint64, _ []credential.SourceRef, forward func() error) error {
		err := forward()
		giveUp()
		return err
	})

	_, err := c.ctrl.StartConnection(ctx, credentialPluginID, "conn-1")

	require.Error(t, err, "the start that attached ended without an answer")
	require.Len(t, c.observer.attaches(), 1)
	first := c.observer.attaches()[0]
	require.True(t, c.served(first.refs[0]), "the plugin holds the set and the host serves it")
	require.NoError(t, c.start("conn-1"), "the retry finds the set current")
	require.Len(t, c.observer.attaches(), 1, "and does not attach")
	failDiscovery(t, fails)
	require.Error(t, c.loadConnections())
	mendDiscovery(t, fails)
	require.NoError(t, c.loadConnections())

	require.True(t, c.served(first.refs[0]), "the set that the client runs on is still served")
	require.Equal(t, "ok:1:"+digestOf("material-1"), c.check("conn-1"), "and the client can say so")
}

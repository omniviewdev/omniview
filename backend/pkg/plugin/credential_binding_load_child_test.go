package plugin

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The bindings of a connection and the start of it, with the real controller and a real plugin process (credential_binding_child_test.go):
// what the host reads before it answers the question of a start, what a start does when the host cannot, and what a stop or a start of
// anything else does while a change of a binding is waiting in the store.

// probed puts the registration probe on the chain, before anything is called: the question and the attach of a start and the
// table's part of a change are the parts of the controller's registration that the manager is in.
func (c *bindingChain) probed() *registrationProbe {
	probe := &registrationProbe{}
	c.mu.Lock()
	c.probe = probe
	c.mu.Unlock()
	c.questions.probe = probe
	c.pm.credentialBinds.changes = &probedChanges{connectionCredentialChanges: c.pm.credentialBinds.changes, probe: probe}
	return probe
}

// stoppingAfterTheChange is the controller's ordering of a change, with a stop of the user's made once, after the table was changed
// and before the connection is started again: the stop of a user that is in the gap between the two registrations.
type stoppingAfterTheChange struct {
	connectionCredentialChanges
	after func()
}

func (s *stoppingAfterTheChange) ChangeConnectionCredentials(
	ctx context.Context, pluginID, connectionID string, change func(context.Context) error,
) (bool, error) {
	running, err := s.connectionCredentialChanges.ChangeConnectionCredentials(ctx, pluginID, connectionID, change)
	if after := s.after; after != nil {
		s.after = nil
		after()
	}
	return running, err
}

// The first start of a run is of a connection that is bound, and nothing of the binding API was called before it (a window that
// starts it from a saved view, a connection that a plugin starts itself): the host reads the plugin's bindings for the question that
// the controller asks, so the connection is attached its set as any other start would be. A load of the plugin's connections that
// fails and then succeeds, as discovery does, takes nothing from it.
func TestTheFirstStartOfARunBeingOfABoundConnectionIsAttachedItsSetAndKeepsItThroughALoadThatFails(t *testing.T) {
	fails := filepath.Join(t.TempDir(), "discovery-fails")
	t.Setenv(credentialChildLoadFailsEnv, fails)
	c := newBindingChain(t)
	id := c.enter("secret-1")
	c.set("conn-1", id)
	next := c.restart()

	require.NoError(t, next.start("conn-1"))

	require.Equal(t, []resource.CredentialAttachment{resource.CredentialAttachmentReplaced}, next.questions.asked(),
		"the question was answered from what the records hold, for the first start of the run")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), next.check("conn-1"))
	require.Equal(t, []string{"conn-1=ok"}, next.plugin())

	failDiscovery(t, fails)
	require.Error(t, next.loadConnections(), "the plugin's discovery fails, and the controller has no list")
	mendDiscovery(t, fails)
	require.NoError(t, next.loadConnections())

	require.Equal(t, "ok:1:"+digestOf("secret-1"), next.check("conn-1"), "the client that runs is still on its source")
	require.Equal(t, []string{"conn-1=ok"}, next.plugin(), "and no other client was made")
}

// A connection that the host does not list is started all the same (a start of one that a window remembers, after a discovery that
// failed), and is attached what it is bound to: a start is never attached the empty set for want of a list.
func TestAStartOfABoundConnectionThatTheHostDoesNotListIsAttachedItsSetAllTheSame(t *testing.T) {
	fails := filepath.Join(t.TempDir(), "discovery-fails")
	t.Setenv(credentialChildLoadFailsEnv, fails)
	c := newBindingChain(t)
	id := c.enter("secret-1")
	c.set("conn-1", id)
	next := c.restart()
	failDiscovery(t, fails)
	require.Error(t, next.loadConnections())
	require.Zero(t, next.listed())

	require.NoError(t, next.start("conn-1"))

	require.Len(t, next.observer.attaches(), 1)
	require.Equal(t, "ok:1:"+digestOf("secret-1"), next.check("conn-1"))
	require.Equal(t, []string{"conn-1=ok"}, next.plugin())
}

// The plugin that goes on without a source (it falls back to what it finds itself) is connected, whatever the host attached or did
// not. For such a plugin the user's binding is protected only by the host never starting its connection because it could not find out
// what it is bound to: not with a store file that cannot be read for another reason than its key (a key that is not available is told by
// the clear index of the file, which lists the connection that is bound and not the others: credential_binding_index_child_test.go), not
// with an owed list that cannot, and not with the record of the connection itself that cannot, which refuses that connection and no other.
func TestAConnectionOfAPluginThatFallsBackIsNeverStartedBecauseTheHostCouldNotFindOutWhatItIsBoundTo(t *testing.T) {
	c := newLoadedBindingChain(t, true)
	id := c.enter("secret-1")
	c.set("conn-1", id)
	var created []string // The clients that the plugin made, which each host wrote down after the others.
	refused := func(host *bindingChain, row string, keyIsGone bool) {
		t.Helper()
		requireCode(t, "CREDENTIAL_STORE_UNREADABLE", host.start("conn-1"))
		if keyIsGone {
			require.NoError(t, host.start("conn-3"), "%s: the connection that the file has no record of bindings for is started", row)
			created = append(created, "conn-3=ambient")
			require.Len(t, host.observer.attaches(), 1, "%s: and is attached a set, which is the empty one", row)
			require.Empty(t, host.observer.attaches()[0].slots, "%s", row)
		} else {
			requireCode(t, "CREDENTIAL_STORE_UNREADABLE", host.start("conn-3"))
			require.Empty(t, host.observer.attaches(), "%s: and was attached nothing", row)
		}
		require.Equal(t, created, host.plugin(), "%s: the plugin made no client for the connection that is bound", row)
	}

	host := c
	for _, row := range unreadableStoreRows() {
		custody, restore := row.damage(t, c.cf)
		host = host.restartWith(custody)
		refused(host, row.name, keyIsUnavailable(row.want))
		restore()
	}
	list := filepath.Join(c.cf.svc.Root(), owedFile)
	require.NoError(t, os.WriteFile(list, []byte("this is not a list"), 0o600))
	host = host.restart()
	refused(host, "the list of owed erasures cannot be read", false)
	require.NoError(t, os.Remove(list))

	view, err := host.records.OwnerView(t.Context(), credentialPluginID)
	require.NoError(t, err)
	foreign := credentialstore.Record{
		ID: bindingRecordID(credentialPluginID, "conn-2"), Kind: credentialstore.KindBinding, Meta: map[string]string{"format": "3"},
	}.WithSecret(encodeBindingSecret("conn-2", map[string]credentialhost.CredentialID{api: id}, nil))
	require.NoError(t, view.Put(t.Context(), foreign))
	healthy := host.restart()

	requireCode(t, "UNAUTHORIZED", healthy.start("conn-2"))
	require.NoError(t, healthy.start("conn-1"))
	require.NoError(t, healthy.start("conn-3"))
	require.Equal(t, "ok:1:"+digestOf("secret-1"), healthy.check("conn-1"), "the connection whose record can be read runs on its source")
	require.Equal(t, "ambient", healthy.check("conn-3"), "a connection that is bound to nothing runs as it always did")
	require.Equal(t, append(created, "conn-1=ok", "conn-3=ambient"), healthy.plugin(), "and the one whose record cannot be read has no client")
}

// Where the host has no store file at all, which is every host that has not stored a credential and so every host today, nothing can
// be bound and nothing is refused: the connection of a plugin that falls back is started and connected as it was, with the custody
// of the development build and with none.
func TestAConnectionOfAPluginThatFallsBackIsStartedAsItWasWhereThereIsNoStoreFile(t *testing.T) {
	for name, custody := range map[string]keycustody.Custody{
		"the development custody": nil,
		"no custody":              keycustody.Unavailable{},
	} {
		t.Run(name, func(t *testing.T) {
			c := newUnloadedBindingChainWith(t, true, custody)
			c.load()
			c.adopt()

			require.NoError(t, c.start("conn-1"))

			require.Equal(t, []resource.CredentialAttachment{resource.CredentialAttachmentNone}, c.questions.asked())
			require.Equal(t, "ambient", c.check("conn-1"))
			require.Equal(t, []string{"conn-1=ambient"}, c.plugin())
			attached := c.observer.attaches()
			require.Len(t, attached, 1, "the start attaches the set of a connection that is bound to nothing")
			require.Empty(t, attached[0].slots, "which is the empty one, as it always did")
		})
	}
}

// A change that waits in the store holds nothing that a start, a stop or a load of the plugin's connections waits for: the
// connection's registration is asked for after the write. The change itself is applied when it is let go: the connection runs again
// on the new set.
func TestAChangeThatWaitsInTheStoreStallsNothingElseOfThePluginAndIsAppliedWhenItIsLetGo(t *testing.T) {
	c := newLoadedBindingChain(t, true)
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))
	entered, release := parkBindingWrites(c.hooks())
	t.Cleanup(release)
	type changed struct {
		outcome BindingOutcome
		err     error
	}
	answered := make(chan changed, 1)
	go func() {
		outcome, err := c.pm.SetCredentialBinding(c.hostContext(), credentialPluginID, "conn-1", api, two, BindingApplyNow)
		answered <- changed{outcome, err}
	}()
	receive(t, entered, "the change to reach the store")

	require.NoError(t, c.start("conn-2"))
	require.NoError(t, c.stop("conn-2"))
	require.NoError(t, c.loadConnections())
	require.NoError(t, c.start("conn-1"), "a start of the connection of the change joins the client that runs")
	require.Equal(t, 3, c.listed())
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"), "which is on its old set")
	select {
	case <-answered:
		require.FailNow(t, "the change was applied before the store let it go")
	default:
	}

	release()
	got := receive(t, answered, "the change")
	require.NoError(t, got.err)
	require.Equal(t, BindingRestarted, got.outcome.Applied)
	require.NoError(t, got.outcome.Restart)
	require.Equal(t, "ok:1:"+digestOf("secret-2"), c.check("conn-1"), "the connection runs on the new set")
}

// A plugin that is unloaded while a change waits in the store does not stall on it either: the change is saved, and is told so.
func TestAPluginIsUnloadedWhileAChangeWaitsInTheStore(t *testing.T) {
	c := newLoadedBindingChain(t, true)
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))
	entered, release := parkBindingWrites(c.hooks())
	t.Cleanup(release)
	type changed struct {
		outcome BindingOutcome
		err     error
	}
	answered := make(chan changed, 1)
	go func() {
		outcome, err := c.pm.SetCredentialBinding(c.hostContext(), credentialPluginID, "conn-1", api, two, BindingApplyNow)
		answered <- changed{outcome, err}
	}()
	receive(t, entered, "the change to reach the store")

	require.NoError(t, c.pm.UnloadPlugin(credentialPluginID))

	release()
	got := receive(t, answered, "the change")
	require.NoError(t, got.err)
	require.Equal(t, BindingSavedForNextStart, got.outcome.Applied)
	require.NoError(t, got.outcome.Restart)
}

// A user's stop that comes while a change that applies now waits in the store is not undone by the restart that follows the change:
// the connection is stopped, the change is saved, and the connection takes it when the user starts it.
func TestAStopOfTheUserWhileAChangeThatAppliesNowWaitsInTheStoreIsNotUndoneByTheChange(t *testing.T) {
	c := newBindingChain(t)
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))
	entered, release := parkBindingWrites(c.hooks())
	t.Cleanup(release)
	type changed struct {
		outcome BindingOutcome
		err     error
	}
	answered := make(chan changed, 1)
	go func() {
		outcome, err := c.pm.SetCredentialBinding(c.hostContext(), credentialPluginID, "conn-1", api, two, BindingApplyNow)
		answered <- changed{outcome, err}
	}()
	receive(t, entered, "the change to reach the store")

	require.NoError(t, c.stop("conn-1"))
	release()

	got := receive(t, answered, "the change")
	require.NoError(t, got.err)
	require.Equal(t, BindingSavedForNextStart, got.outcome.Applied, "the change is saved and was not applied")
	require.NoError(t, got.outcome.Restart)
	require.NotEqual(t, sdktypes.ConnectionStatusConnected, c.stateOf("conn-1").Readiness, "the connection stays stopped")
	require.Equal(t, []string{"conn-1=ok"}, c.plugin(), "and no client was made after the stop")

	require.NoError(t, c.start("conn-1"))
	require.Equal(t, "ok:1:"+digestOf("secret-2"), c.check("conn-1"), "the next start takes the change")
}

// A user's stop in the gap between the change and the restart that follows it wins as well: the connection is not started again.
func TestAStopOfTheUserBetweenAChangeAndItsRestartIsNotUndoneByTheRestart(t *testing.T) {
	c := newBindingChain(t)
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	require.NoError(t, c.start("conn-1"))
	c.pm.credentialBinds.changes = &stoppingAfterTheChange{
		connectionCredentialChanges: c.pm.credentialBinds.changes,
		after:                       func() { require.NoError(t, c.stop("conn-1")) },
	}

	outcome, err := c.pm.SetCredentialBinding(c.hostContext(), credentialPluginID, "conn-1", api, two, BindingApplyNow)

	require.NoError(t, err)
	require.Equal(t, BindingSavedForNextStart, outcome.Applied, "the change is saved and was not applied")
	require.NoError(t, outcome.Restart)
	require.NotEqual(t, sdktypes.ConnectionStatusConnected, c.stateOf("conn-1").Readiness)
	require.Equal(t, []string{"conn-1=ok"}, c.plugin(), "no client was made after the stop")
	require.NoError(t, c.start("conn-1"))
	require.Equal(t, "ok:1:"+digestOf("secret-2"), c.check("conn-1"))
}

// A plugin that drops the set of a connection between the attach that the host made and the start of its client (it changed the
// connection's configuration itself, as a plugin does when the file it discovers it from changes) fails that start as
// unauthorized. The host cannot tell it from a credential that the plugin's service rejected, so it does not revoke what it
// attached, but it does not take the set to be attached either: the next start attaches it again, and the connection is connected
// at the second start and not the third.
func TestAPluginThatLosesItsSetBetweenTheAttachAndTheStartCostsOneRetryAndNotTwo(t *testing.T) {
	c := newBindingChain(t)
	id := c.enter("secret-1")
	c.set("conn-1", id)
	var once sync.Once
	c.observer.arrange(func(_ context.Context, connection string, _ uint64, _ []credential.SourceRef, forward func() error) error {
		err := forward()
		if err == nil {
			once.Do(func() { c.changeProfileInsidePlugin(connection, "https://moved") })
		}
		return err
	})

	requireCode(t, "UNAUTHORIZED", c.start("conn-1"))
	require.NoError(t, c.start("conn-1"), "the second start is the retry, and it is the last")

	require.Equal(t, []string{"conn-1=err:credential-required", "conn-1=ok"}, c.plugin())
	require.Len(t, c.observer.attaches(), 2, "the set was attached again")
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check("conn-1"))
}

// No call of the store is made under the registration of a connection, whatever the controller does with it: the real controller
// takes the registration for a start and for the table's part of a change, and the probe stands in the manager where it is held.
func TestNoCallOfTheStoreIsMadeUnderTheRegistrationOfAConnectionWhateverTheControllerDoes(t *testing.T) {
	c := newLoadedBindingChain(t, true)
	one, two := c.enter("secret-1"), c.enter("secret-2")
	c.set("conn-1", one)
	probe := c.probed()

	require.NoError(t, c.start("conn-1"))
	outcome, err := c.pm.SetCredentialBinding(c.hostContext(), credentialPluginID, "conn-1", api, two, BindingApplyNow)
	require.NoError(t, err)
	require.Equal(t, BindingRestarted, outcome.Applied)
	require.NoError(t, c.stop("conn-1"))
	outcome, err = c.pm.ClearCredentialBinding(c.hostContext(), credentialPluginID, "conn-1", api, BindingApplyNow)
	require.NoError(t, err)
	require.Equal(t, BindingSavedForNextStart, outcome.Applied)
	require.NoError(t, c.start("conn-1"))
	require.NoError(t, c.loadConnections())
	require.NoError(t, c.stop("conn-1"))
	c.pm.ForgetCredentialBindings(c.hostContext(), credentialPluginID, "conn-1")

	require.NotZero(t, probe.calls.Load(), "the probe saw the store calls of the changes, the loads and the removal")
	require.Zero(t, probe.under.Load(), "and none was made while a registration was held")
}

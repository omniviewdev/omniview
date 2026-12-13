package plugin

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The lease of a recipe ends with the last binding that reads it, over a manager whose credential records are over a real store, whose
// processes of consumers are fakes of the SDK's client, and whose issuer is scripted: a connection is bound, attached a set, and reads its
// lease through the reference of the set, as a plugin does. The controller is a fake that says which connections run. What the cache does
// with the clock (no renewal after the lease ends, the retirement of the lease at the issuer's backend, an attempt that is under way) is
// tested in the cache's own package, on its fake clock.

// runningConnections is the controller as the manager sees it: it orders nothing, and says which connections the host takes to be running.
type runningConnections struct {
	mu      sync.Mutex
	running map[string]bool
	// refusals is how many of the next changes the controller refuses before it runs them: the change is finished later.
	refusals int
}

func (r *runningConnections) set(plugin, connection string, running bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.running[connectionKey(plugin, connection)] = running
}

func (r *runningConnections) ConnectionStarted(plugin, connection string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running[connectionKey(plugin, connection)]
}

func (r *runningConnections) ChangeConnectionCredentials(
	ctx context.Context, plugin, connection string, change func(context.Context) error,
) (bool, error) {
	r.mu.Lock()
	refused := r.refusals > 0
	if refused {
		r.refusals--
	}
	r.mu.Unlock()
	if refused {
		return false, errors.New("the controller refused the call")
	}
	if err := change(ctx); err != nil {
		return false, err
	}
	return r.ConnectionStarted(plugin, connection), nil
}

func (*runningConnections) RestartRunningConnection(context.Context, string, string) (bool, error) {
	return false, nil
}

type leaseEndHost struct {
	*issuedHost
	controller *runningConnections
	epochs     map[string]uint64
}

func newLeaseEndHost(t *testing.T) *leaseEndHost {
	t.Helper()
	f := newIssuedHost(t)
	controller := &runningConnections{running: make(map[string]bool)}
	f.pm.credentialBinds.changes = controller
	return &leaseEndHost{issuedHost: f, controller: controller, epochs: make(map[string]uint64)}
}

// start attaches the connection the set of what it is bound to, as a start does, and says that it runs. It returns the reference of the
// source of the latest set that the plugin was attached for the connection, which the plugin reads its lease through, and none when that
// set is empty (which a connection bound to nothing is attached).
func (f *leaseEndHost) start(plugin, connection string) []byte {
	f.t.Helper()
	key := connectionKey(plugin, connection)
	f.epochs[key]++
	fake := f.fakes[plugin]
	fake.mu.Lock()
	before := len(fake.attached)
	fake.mu.Unlock()
	require.NoError(f.t, f.pm.AttachCredentialSources(f.t.Context(), plugin, connection, f.epochs[key]))
	f.controller.set(plugin, connection, true)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	bound := len(f.pm.credentialBinds.boundTo(plugin, connection)) > 0
	if len(fake.attached) == before {
		require.False(f.t, bound, "a connection that is bound is attached a set")
		return nil
	}
	latest := fake.attached[len(fake.attached)-1]
	require.Equal(f.t, connection, latest.connection)
	if !bound {
		require.Empty(f.t, latest.refs, "a connection that is bound to nothing is attached the empty set")
		return nil
	}
	require.NotEmpty(f.t, latest.refs, "the latest set holds the source")
	return latest.refs[0]
}

// stop is what a plain stop does: the connection does not run, and nothing is revoked.
func (f *leaseEndHost) stop(plugin, connection string) { f.controller.set(plugin, connection, false) }

// read is a read of the lease through the reference, as the plugin makes it, and says what it was served.
func (f *leaseEndHost) read(plugin string, ref []byte) (string, error) {
	process := requireBoundCredential(f.t, f.pm, plugin)
	lease, err := process.credentials.Get(f.t.Context(), ref, nil)
	if err != nil {
		return "", err
	}
	defer f.pm.credentialBinds.source.Release(lease)
	return string(lease.Material["token"]), nil
}

// readBy is the plugins that the page lists the recipe as read by, and how the recipe stands as a whole.
func (f *leaseEndHost) readBy(id credentialhost.CredentialID) ([]string, IssuedLeaseState) {
	f.t.Helper()
	listed, err := f.svc.ListCredentials(f.t.Context())
	require.NoError(f.t, err)
	for _, info := range listed {
		if info.ID == id {
			require.NotNil(f.t, info.Issued)
			plugins := []string{}
			for _, lease := range info.Issued.Leases {
				plugins = append(plugins, lease.Plugin)
			}
			return plugins, info.Issued.Lease.State
		}
	}
	require.FailNow(f.t, "the recipe is not listed")
	return nil, ""
}

// issues is how many leases the issuer was asked for, in all.
func (f *leaseEndHost) issues() int { return len(f.client.asked()) }

func (f *leaseEndHost) installSecondConsumer() {
	f.t.Helper()
	f.install(bindingPluginB, bindingInventory(bindingPluginB))
}

// Clearing the last binding of a connection that does not run ends its lease: the plugin is no longer read by, the page reads the recipe as
// idle, and nothing is asked of the issuer for it. Binding it again, and starting the connection, has the issuer make another.
func TestClearingTheLastBindingOfAStoppedConnectionEndsTheLeaseAndABindingMadeAgainIssuesAfresh(t *testing.T) {
	f := newLeaseEndHost(t)
	id := f.recipe()
	f.set(bindingPluginA, "conn-1", api, id)
	ref := f.start(bindingPluginA, "conn-1")
	first, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)
	require.Equal(t, "tok", first)
	readers, standing := f.readBy(id)
	require.Equal(t, []string{bindingPluginA}, readers)
	require.Equal(t, IssuedLeaseActive, standing)
	f.stop(bindingPluginA, "conn-1")

	f.clear(bindingPluginA, "conn-1", api)

	readers, standing = f.readBy(id)
	require.Empty(t, readers, "no plugin reads the recipe")
	require.Equal(t, IssuedLeaseIdle, standing, "and the page reads it as idle")
	require.False(t, f.cache().State(bindingPluginA, id).Entry, "the cache keeps nothing of it for the plugin")
	require.Equal(t, 1, f.issues())

	f.set(bindingPluginA, "conn-1", api, id)
	again := f.start(bindingPluginA, "conn-1")
	_, err = f.read(bindingPluginA, again)
	require.NoError(t, err)
	require.Equal(t, 2, f.issues(), "the issuer made a lease afresh")
	readers, standing = f.readBy(id)
	require.Equal(t, []string{bindingPluginA}, readers)
	require.Equal(t, IssuedLeaseActive, standing)
}

// A connection that runs holds what it was started on, whatever is bound for its next start: clearing the binding leaves its lease as it
// was, and the lease ends when the connection starts again on a set that does not hold the recipe.
func TestClearingTheLastBindingOfARunningConnectionLeavesTheLeaseUntilItsNextStartAttachesASetWithoutIt(t *testing.T) {
	f := newLeaseEndHost(t)
	id := f.recipe()
	f.set(bindingPluginA, "conn-1", api, id)
	ref := f.start(bindingPluginA, "conn-1")
	_, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)

	outcome := f.clear(bindingPluginA, "conn-1", api)

	require.Equal(t, BindingSavedForNextStart, outcome.Applied)
	readers, standing := f.readBy(id)
	require.Equal(t, []string{bindingPluginA}, readers, "the running connection still reads the recipe")
	require.Equal(t, IssuedLeaseActive, standing)
	_, err = f.read(bindingPluginA, ref)
	require.NoError(t, err, "and is served")
	require.Equal(t, 1, f.issues(), "by the lease that it had")

	f.stop(bindingPluginA, "conn-1")
	require.Nil(t, f.start(bindingPluginA, "conn-1"), "the restart attaches the empty set: the old one is revoked")

	readers, standing = f.readBy(id)
	require.Empty(t, readers, "once the connection runs on the set that does not hold it, no plugin reads the recipe")
	require.Equal(t, IssuedLeaseIdle, standing)
	require.False(t, f.cache().State(bindingPluginA, id).Entry)
	_, err = f.read(bindingPluginA, ref)
	require.Error(t, err, "and the reference of the old set serves nothing")
	require.Equal(t, 1, f.issues(), "nor was the issuer asked for it again")
}

// The stop of a running connection whose binding was cleared for its next start is when its set stops holding the recipe. A connection of
// the plugin that still runs on a set that holds it keeps the lease.
func TestTheStopOfARunningConnectionEndsTheLeaseOnlyItsSetHeldAndNotOneThatAnotherRunningConnectionHolds(t *testing.T) {
	f := newLeaseEndHost(t)
	id := f.recipe()
	f.set(bindingPluginA, "conn-1", api, id)
	f.set(bindingPluginA, "conn-2", api, id)
	ref := f.start(bindingPluginA, "conn-1")
	f.start(bindingPluginA, "conn-2")
	_, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)
	f.clear(bindingPluginA, "conn-1", api)
	f.clear(bindingPluginA, "conn-2", api)
	readers, _ := f.readBy(id)
	require.Equal(t, []string{bindingPluginA}, readers, "both connections run on the set that holds it")

	f.stop(bindingPluginA, "conn-1")
	f.pm.ConnectionStopped(bindingPluginA, "conn-1")

	readers, _ = f.readBy(id)
	require.Equal(t, []string{bindingPluginA}, readers, "the other connection still runs on it")

	f.stop(bindingPluginA, "conn-2")
	f.pm.ConnectionStopped(bindingPluginA, "conn-2")

	readers, standing := f.readBy(id)
	require.Empty(t, readers)
	require.Equal(t, IssuedLeaseIdle, standing)
	require.Equal(t, 1, f.issues())
}

// A recipe that the plugin still has a binding to keeps its lease, whichever connection's binding is cleared: the lease ends with the last
// binding of the plugin, not with the first.
func TestClearingOneOfTwoBindingsOfAPluginToARecipeKeepsTheLeaseAndClearingTheLastEndsIt(t *testing.T) {
	f := newLeaseEndHost(t)
	id := f.recipe()
	f.set(bindingPluginA, "conn-1", api, id)
	f.set(bindingPluginA, "conn-2", api, id)
	ref := f.start(bindingPluginA, "conn-1")
	f.start(bindingPluginA, "conn-2")
	_, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)
	f.stop(bindingPluginA, "conn-1")
	f.stop(bindingPluginA, "conn-2")

	f.clear(bindingPluginA, "conn-1", api)

	readers, _ := f.readBy(id)
	require.Equal(t, []string{bindingPluginA}, readers, "the other connection is still bound to it")
	require.True(t, f.cache().State(bindingPluginA, id).Served)

	f.clear(bindingPluginA, "conn-2", api)

	readers, standing := f.readBy(id)
	require.Empty(t, readers)
	require.Equal(t, IssuedLeaseIdle, standing)
	require.Equal(t, 1, f.issues())
}

// A binding that moves to another recipe ends the lease of the first, which nothing reads any more, and leaves the second's.
func TestBindingAConnectionToAnotherRecipeEndsTheLeaseOfTheOneItLeft(t *testing.T) {
	f := newLeaseEndHost(t)
	left, next := f.recipe(), f.recipe()
	f.set(bindingPluginA, "conn-1", api, left)
	ref := f.start(bindingPluginA, "conn-1")
	_, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)
	f.stop(bindingPluginA, "conn-1")

	f.set(bindingPluginA, "conn-1", api, next)

	readers, standing := f.readBy(left)
	require.Empty(t, readers)
	require.Equal(t, IssuedLeaseIdle, standing)
	require.False(t, f.cache().State(bindingPluginA, left).Entry)
}

// The lease is the plugin's: clearing a binding of one plugin leaves the lease that another plugin has of the same recipe as it was, served
// and read by it.
func TestClearingTheLastBindingOfOnePluginLeavesTheLeaseOfAnotherPluginToTheRecipe(t *testing.T) {
	f := newLeaseEndHost(t)
	f.installSecondConsumer()
	id := f.recipe()
	f.set(bindingPluginA, "conn-1", api, id)
	f.set(bindingPluginB, "conn-1", api, id)
	refA := f.start(bindingPluginA, "conn-1")
	refB := f.start(bindingPluginB, "conn-1")
	_, err := f.read(bindingPluginA, refA)
	require.NoError(t, err)
	_, err = f.read(bindingPluginB, refB)
	require.NoError(t, err)
	require.Equal(t, 2, f.issues(), "each plugin has a lease of its own")
	f.stop(bindingPluginA, "conn-1")

	f.clear(bindingPluginA, "conn-1", api)

	readers, standing := f.readBy(id)
	require.Equal(t, []string{bindingPluginB}, readers, "only the plugin that cleared its binding is no longer read by")
	require.Equal(t, IssuedLeaseActive, standing)
	require.False(t, f.cache().State(bindingPluginA, id).Entry)
	require.True(t, f.cache().State(bindingPluginB, id).Served, "the other plugin's lease is served")
	_, err = f.read(bindingPluginB, refB)
	require.NoError(t, err)
	require.Equal(t, 2, f.issues(), "and the issuer was asked for nothing")
}

// A start that is waiting for its lease when the binding is cleared is not served: the issuer's answer is retired when it comes, nothing
// is kept for the plugin, and the recipe stays idle.
func TestClearingTheLastBindingWhileTheLeaseIsBeingIssuedLeavesNoLeaseForThePlugin(t *testing.T) {
	f := newLeaseEndHost(t)
	id := f.recipe()
	entered, release := make(chan struct{}, 1), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	f.client.mu.Lock()
	f.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		entered <- struct{}{}
		<-release
		return credential.Issued(credential.Material{"token": []byte("tok")}, credential.Until(time.Now().Add(time.Hour))), nil
	}
	f.client.mu.Unlock()
	f.set(bindingPluginA, "conn-1", api, id)
	ref := f.start(bindingPluginA, "conn-1")
	f.stop(bindingPluginA, "conn-1") // the plugin waits for its lease after the connection has ended
	answered := make(chan error, 1)
	go func() {
		_, err := f.read(bindingPluginA, ref)
		answered <- err
	}()
	receive(t, entered, "the issuer is asked")

	f.clear(bindingPluginA, "conn-1", api)

	require.Error(t, receive(t, answered, "the read that waited"), "the read is not served")
	close(release)
	require.Eventually(t, func() bool { return !f.cache().State(bindingPluginA, id).Entry }, 30*time.Second, time.Millisecond,
		"no entry is made again for the plugin")
	readers, standing := f.readBy(id)
	require.Empty(t, readers)
	require.Equal(t, IssuedLeaseIdle, standing)
	require.Equal(t, 1, f.issues(), "and the issuer was asked once")
}

// The removal of a connection takes its bindings out of the table, and a lease that only they read ends with them.
func TestRemovingAConnectionEndsTheLeaseThatOnlyItsBindingsRead(t *testing.T) {
	f := newLeaseEndHost(t)
	id := f.recipe()
	f.set(bindingPluginA, "conn-1", api, id)
	ref := f.start(bindingPluginA, "conn-1")
	_, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)
	f.stop(bindingPluginA, "conn-1")

	f.pm.ForgetCredentialBindings(t.Context(), bindingPluginA, "conn-1")

	readers, standing := f.readBy(id)
	require.Empty(t, readers)
	require.Equal(t, IssuedLeaseIdle, standing)
}

// Revoking the sources of a connection (its profile was replaced or removed) ends a lease that only that set held, once the table does not
// bind the recipe either.
func TestRevokingTheSourcesOfARunningConnectionEndsTheLeaseOnlyItsSetHeld(t *testing.T) {
	f := newLeaseEndHost(t)
	id := f.recipe()
	f.set(bindingPluginA, "conn-1", api, id)
	ref := f.start(bindingPluginA, "conn-1")
	_, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)
	f.clear(bindingPluginA, "conn-1", api) // saved for the next start: the running connection holds the lease
	readers, _ := f.readBy(id)
	require.Equal(t, []string{bindingPluginA}, readers)

	f.pm.RevokeCredentialSources(bindingPluginA, []string{"conn-1"})

	readers, standing := f.readBy(id)
	require.Empty(t, readers)
	require.Equal(t, IssuedLeaseIdle, standing)
}

// What a stopped connection's plugin can still call through the references of its set must not bring a withdrawn lease back, whichever of
// the clear and the stop came first: the references are revoked, the read is refused, and the issuer is not asked.
func TestAReadThroughTheOldReferenceOfAStoppedConnectionAfterTheLeaseEndsIsRefusedAndMakesNoLease(t *testing.T) {
	for name, order := range map[string]func(f *leaseEndHost){
		"cleared while it runs, then stopped": func(f *leaseEndHost) {
			f.clear(bindingPluginA, "conn-1", api)
			f.stop(bindingPluginA, "conn-1")
			f.pm.ConnectionStopped(bindingPluginA, "conn-1")
		},
		"stopped, then cleared": func(f *leaseEndHost) {
			f.stop(bindingPluginA, "conn-1")
			f.pm.ConnectionStopped(bindingPluginA, "conn-1")
			f.clear(bindingPluginA, "conn-1", api)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newLeaseEndHost(t)
			id := f.recipe()
			f.set(bindingPluginA, "conn-1", api, id)
			ref := f.start(bindingPluginA, "conn-1")
			_, err := f.read(bindingPluginA, ref)
			require.NoError(t, err)

			order(f)

			_, err = f.read(bindingPluginA, ref)
			require.Error(t, err, "the reference of the old set serves nothing")
			require.Equal(t, 1, f.issues(), "and the issuer was not asked again")
			readers, standing := f.readBy(id)
			require.Empty(t, readers, "no lease was made for the plugin")
			require.Equal(t, IssuedLeaseIdle, standing)
		})
	}
}

// A credential that a person entered is taken back the same way: once its binding is cleared and the connection has stopped, the references
// of the connection's old set do not serve its material, and while the connection runs for its next start it is still served.
func TestAStoredCredentialIsNotServedThroughAStoppedConnectionsReferencesOnceItsBindingIsCleared(t *testing.T) {
	f := newLeaseEndHost(t)
	stored := f.createToken(bindingPluginA, "entered-secret")
	f.set(bindingPluginA, "conn-1", api, stored)
	ref := f.start(bindingPluginA, "conn-1")
	served, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)
	require.Equal(t, "entered-secret", served)

	f.clear(bindingPluginA, "conn-1", api)

	served, err = f.read(bindingPluginA, ref)
	require.NoError(t, err, "a connection that runs for its next start is still served what it was started on")
	require.Equal(t, "entered-secret", served)

	f.stop(bindingPluginA, "conn-1")
	f.pm.ConnectionStopped(bindingPluginA, "conn-1")

	_, err = f.read(bindingPluginA, ref)
	require.Error(t, err, "the stopped connection's references serve nothing of it")
}

// A connection that is stopped and still bound as it was keeps its set: a plain stop revokes nothing.
func TestTheStopOfAConnectionThatIsStillBoundRevokesNothing(t *testing.T) {
	f := newLeaseEndHost(t)
	stored := f.createToken(bindingPluginA, "entered-secret")
	f.set(bindingPluginA, "conn-1", api, stored)
	ref := f.start(bindingPluginA, "conn-1")
	f.stop(bindingPluginA, "conn-1")

	f.pm.ConnectionStopped(bindingPluginA, "conn-1")

	_, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)
}

// A table that the host did not read, or that holds a record it could not read, does not say that nothing is bound: no lease is ended on
// that guess, and it is ended once the table says so.
func TestNoLeaseEndsWhileTheTableOfThePluginIsUnreadOrHoldsARecordThatCannotBeRead(t *testing.T) {
	f := newLeaseEndHost(t)
	id := f.recipe()
	f.set(bindingPluginA, "conn-1", api, id)
	ref := f.start(bindingPluginA, "conn-1")
	_, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)
	f.stop(bindingPluginA, "conn-1")
	b := &f.pm.credentialBinds
	b.mu.Lock()
	delete(b.desired, bindingPluginA) // the table binds nothing
	read := b.read[bindingPluginA]
	delete(b.read, bindingPluginA) // but says it was not read
	b.mu.Unlock()

	f.pm.endLeases(bindingPluginA, id)
	require.True(t, f.cache().State(bindingPluginA, id).Entry, "an unread table ends nothing")

	b.mu.Lock()
	b.read[bindingPluginA] = map[string]bindingRecord{bindingRecordID(bindingPluginA, "other"): bindingRecordUnreadable}
	b.mu.Unlock()
	f.pm.endLeases(bindingPluginA, id)
	require.True(t, f.cache().State(bindingPluginA, id).Entry, "nor does a table with a record that cannot be read")

	b.mu.Lock()
	b.read[bindingPluginA] = read
	b.mu.Unlock()
	f.pm.endLeases(bindingPluginA, id)
	require.False(t, f.cache().State(bindingPluginA, id).Entry, "a table that says nothing is bound ends it")
}

// A change that the controller refused to run when it was asked is finished by a goroutine of its own, and the lease that it left unread
// ends with it all the same.
func TestAChangeThatIsFinishedLaterEndsTheLeaseItLeftUnread(t *testing.T) {
	f := newLeaseEndHost(t)
	id := f.recipe()
	f.set(bindingPluginA, "conn-1", api, id)
	ref := f.start(bindingPluginA, "conn-1")
	_, err := f.read(bindingPluginA, ref)
	require.NoError(t, err)
	f.stop(bindingPluginA, "conn-1")
	f.controller.mu.Lock()
	f.controller.refusals = 1
	f.controller.mu.Unlock()

	_, err = f.pm.ClearCredentialBinding(t.Context(), bindingPluginA, "conn-1", api, BindingApplyAtNextStart)
	require.Error(t, err, "the caller is told that the controller could not be reached")
	f.pm.credentialBinds.landing.Wait()

	readers, standing := f.readBy(id)
	require.Empty(t, readers)
	require.Equal(t, IssuedLeaseIdle, standing)
}

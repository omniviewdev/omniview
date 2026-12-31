package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// What the controller does for the host's bindings of credentials to connections (connection_life_credentials.go): a change of them is made
// under the registration of the connection, so that it is ordered with the starts, stops and profile transactions of the
// connection; a connection that the controller does not list is attached when the host binds credentials to it; the bindings of
// a connection that was removed are let go; and the three places where a start or a refresh could leave the controller's records
// or a plugin's generation as no one had asked for.

// binderHook is the bound hook that is also a CredentialBinder, as the plugin manager is.
type binderHook struct {
	*bindingHook
	mu    sync.Mutex
	binds map[string]bool
	// forgotten is the connections whose bindings the controller let go, with whether the context it gave never ends and whether
	// the profile lock was free when it did.
	forgotten []string
	neverEnds []bool
	unlocked  []bool
	probe     func() bool
	// load answers LoadCredentialBindings when it is set.
	load func(ctx context.Context, plugin, connection string) error
}

func newBinderHook(h *bindingHarness) *binderHook {
	binder := &binderHook{bindingHook: h.binds, binds: make(map[string]bool)}
	binder.probe = func() bool {
		if !h.ctrl.profileLocks.plugin("p1").TryLock() {
			return false
		}
		h.ctrl.profileLocks.plugin("p1").Unlock()
		return true
	}
	h.ctrl.SetCredentialSources(binder)
	return binder
}

func (b *binderHook) BindsCredentialSources(_, connection string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.binds[connection]
}

func (b *binderHook) ForgetCredentialBindings(ctx context.Context, _, connection string) {
	unlocked := b.probe()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.forgotten = append(b.forgotten, connection)
	b.neverEnds = append(b.neverEnds, ctx.Done() == nil)
	b.unlocked = append(b.unlocked, unlocked)
}

func (b *binderHook) LoadCredentialBindings(ctx context.Context, plugin, connection string) error {
	b.log.add("load " + connection)
	b.mu.Lock()
	load := b.load
	b.mu.Unlock()
	if load == nil {
		return nil
	}
	return load(ctx, plugin, connection)
}

func (b *binderHook) forgot() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.forgotten)
}

// changeOf makes a change of the credentials of the connection on a goroutine of its own, which runs made inside the change.
func changeOf(h *bindingHarness, scope *callScope, connection string, made func(ctx context.Context)) <-chan error {
	return scope.goCall(func() error {
		_, err := h.ctrl.ChangeConnectionCredentials(testInvocationContext(), failurePlugin, connection, func(ctx context.Context) error {
			h.log.add("change " + connection)
			if made != nil {
				made(ctx)
			}
			return nil
		})
		return err
	})
}

// A change of the credentials of a connection waits for the start of that connection that is in flight and is made before the
// starts that come after it; the connections of the same plugin that it does not name are not held for it, or it for them.
func TestAChangeOfTheCredentialsOfAConnectionIsMadeAfterTheStartInFlightAndBeforeTheOnesBehindIt(t *testing.T) {
	listed := []types.Connection{listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two")}
	t.Run("a start in flight", func(t *testing.T) {
		h := newBindingHarness(t, listed...)
		scope := newCallScope(t)
		h.binds.bind("c1", "cred-1")
		hold := scope.hold("attach")
		h.hook.attach = func(ctx context.Context, _, _ string, _ uint64) error { hold.wait(ctx); return nil }
		started := scope.goCall(func() error { return h.startErr("c1") })
		awaitSignal(t, hold.entered, "the start to reach the hook")

		changed := changeOf(h, scope, "c1", nil)

		requireStillWaiting(t, changed, "a change of the connection that is being started")
		require.NoError(t, awaitDone(t, changeOf(h, scope, "c2", nil), "a change of another connection of the plugin"))
		hold.releaseRPC()
		require.NoError(t, awaitDone(t, started, "the start"))
		require.NoError(t, awaitDone(t, changed, "the change that waited"))
		log := h.takeLog()
		require.Less(t, slices.Index(log, "change c2"), slices.Index(log, "attached c1"), "the other connection was changed while the start waited")
		require.Less(t, slices.Index(log, "start c1"), slices.Index(log, "change c1"), "the change was made after the start was over")
	})
	t.Run("a change in flight", func(t *testing.T) {
		h := newBindingHarness(t, listed...)
		scope := newCallScope(t)
		hold := scope.hold("change")
		changing := changeOf(h, scope, "c1", func(ctx context.Context) { hold.wait(ctx) })
		awaitSignal(t, hold.entered, "the change to begin")

		started := scope.goCall(func() error { return h.startErr("c1") })

		requireStillWaiting(t, started, "a start of the connection that is being changed")
		require.NoError(t, awaitDone(t, scope.goCall(func() error { return h.startErr("c2") }), "a start of another connection of the plugin"))
		hold.releaseRPC()
		require.NoError(t, awaitDone(t, changing, "the change"))
		require.NoError(t, awaitDone(t, started, "the start behind the change"))
		log := h.takeLog()
		require.Less(t, slices.Index(log, "change c1"), slices.Index(log, "attach c1"), "the start saw what the change made")
	})
}

// The host takes a connection to be running when a start of it was answered connected and nothing has retired it since: a stop,
// a start that failed, and a plugin loaded again are not running. A change that fails releases the connection and says so.
func TestAChangeOfTheCredentialsOfAConnectionSaysWhetherTheHostTakesItToRunAndReleasesItWhenItFails(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	ctx := testInvocationContext()
	running := func() bool {
		t.Helper()
		started, err := h.ctrl.ChangeConnectionCredentials(ctx, failurePlugin, "c1", func(context.Context) error { return nil })
		require.NoError(t, err)
		return started
	}
	require.False(t, running(), "nothing was started")
	require.NoError(t, h.startErr("c1"))
	require.True(t, running(), "a start that was answered connected")
	require.NoError(t, h.stopErr("c1"))
	require.False(t, running(), "a stop")
	h.failsAs(unauthorized())
	require.Error(t, h.startErr("c1"))
	require.False(t, running(), "a start that failed")
	h.restoresStart()
	require.NoError(t, h.startErr("c1"))
	require.True(t, running())
	h.register()
	require.False(t, running(), "a plugin that was loaded again has started nothing")

	refused := errors.New("the change was not made")
	started, err := h.ctrl.ChangeConnectionCredentials(ctx, failurePlugin, "c1", func(context.Context) error { return refused })
	require.ErrorIs(t, err, refused)
	require.False(t, started)
	require.NoError(t, h.startErr("c1"), "a change that failed released the connection")
}

// A start of a connection that the controller does not list goes to the provider as it always did, unless the hook binds
// credentials to it: then it is attached, and a refusal fails it before the provider is asked, as for a connection that is
// listed. A hook that cannot be asked (the fake of every other test) is not asked.
func TestAStartOfAConnectionNobodyListsIsAttachedWhenTheHookBindsCredentialsToItAndItsRefusalFailsTheStart(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	binder := newBinderHook(h)
	h.setListErr(errors.New("the plugin did not answer"))
	state := h.ctrl.plugins[failurePlugin]
	browser, ok := state.provider.(resourcev2.ConnectionBrowser)
	require.True(t, ok)
	// A start that the provider answers lists the connection again, so the list is lost again before each start.
	loseTheList := func() {
		t.Helper()
		_, err := h.ctrl.refreshWatchedConnections(testInvocationContext(), failurePlugin, browser, state)
		require.Error(t, err)
		require.Empty(t, h.ctrl.getConnections(failurePlugin), "the failed refresh emptied the list")
	}
	loseTheList()
	binder.mu.Lock()
	binder.binds["c1"] = true
	binder.mu.Unlock()
	h.hook.attach = func(context.Context, string, string, uint64) error { return ErrCredentialRequired }

	err := h.startErr("c1")

	require.Equal(t, "UNAUTHORIZED", requireAppError(t, err).Code)
	require.Len(t, h.hook.attaches(), 1, "the start was attached though the controller does not list the connection")
	require.Zero(t, h.startCalls.Load(), "and the provider was not asked to start a connection whose binding the hook refused")

	loseTheList()
	binder.mu.Lock()
	binder.binds["c1"] = false
	binder.mu.Unlock()

	require.NoError(t, h.startErr("c1"))
	require.Len(t, h.hook.attaches(), 1, "a connection nobody lists and the hook binds nothing to is the provider's, as it was")
	require.EqualValues(t, 1, h.startCalls.Load())
}

// The removal of a connection lets the hook go of what it bound to it, once the removal is made and the profile lock is free, with
// a context that does not end with the caller's. A removal that failed, and a change of the profile that removes nothing, do not.
func TestTheRemovalOfAConnectionTellsTheHookOnceItIsMadeAndOnlyThen(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two"))
	binder := newBinderHook(h)
	ctx, cancel := context.WithCancel(testInvocationContext())
	defer cancel()
	applied := h.base.ApplyConnectionOverlayFunc

	require.NoError(t, h.ctrl.RemoveConnection(ctx, failurePlugin, "c1"))

	require.Equal(t, []string{"c1"}, binder.forgot())
	require.Equal(t, []bool{true}, binder.neverEnds, "the context the hook was given does not end with the caller's")
	require.Equal(t, []bool{true}, binder.unlocked, "and the profile lock was let go")

	h.base.ApplyConnectionOverlayFunc = func(context.Context, resourcev2.ConnectionOverlay) error {
		return errors.New("the plugin refused the removal")
	}
	require.Error(t, h.ctrl.RemoveConnection(ctx, failurePlugin, "c2"))
	h.base.ApplyConnectionOverlayFunc = applied
	_, _ = h.ctrl.ResetConnectionProfile(ctx, failurePlugin, "c2")
	require.Equal(t, []string{"c1"}, binder.forgot(), "a removal that failed, and a reset, let go of nothing")
}

// A watch refresh that sees the plugin change the configuration of a connection it holds sources for revokes them and retires the
// connection's routes. When the routes cannot be retired the refresh fails, and what the sources were attached under is kept: the
// next refresh owes the retirement, and makes it. Forgetting it first would leave a connection whose sources were revoked and
// whose routes the host never retired.
func TestAWatchRefreshThatCannotRetireTheRoutesOfAChangedConnectionRetiresThemAtTheNextOne(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	epoch := h.lifecycleEpoch("c1")
	h.setList(listedConnection("c1", "One", "https://moved"))
	state := h.ctrl.plugins[failurePlugin]
	browser, ok := state.provider.(resourcev2.ConnectionBrowser)
	require.True(t, ok)
	fill := func(present bool) {
		h.ctrl.pluginsMu.Lock()
		defer h.ctrl.pluginsMu.Unlock()
		if state.sourceEpoch == nil {
			state.sourceEpoch = make(map[string]uint64)
		}
		for i := range maxAuthorityBindings {
			if present {
				state.sourceEpoch[fmt.Sprintf("filler-%d", i)] = 1
			} else {
				delete(state.sourceEpoch, fmt.Sprintf("filler-%d", i))
			}
		}
	}

	fill(true)
	_, err := h.ctrl.refreshWatchedConnections(testInvocationContext(), failurePlugin, browser, state)

	require.Error(t, err, "a plugin whose routes are at their limit cannot have another retired")
	require.Len(t, h.hook.revocations(), 1)
	_, recorded := h.recordedConfig("c1")
	require.True(t, recorded, "what the sources were attached under is kept")
	require.Equal(t, epoch, h.lifecycleEpoch("c1"))

	fill(false)
	_, err = h.ctrl.refreshWatchedConnections(testInvocationContext(), failurePlugin, browser, state)

	require.NoError(t, err)
	require.Len(t, h.hook.revocations(), 2, "the next refresh revoked again")
	require.Equal(t, epoch+1, h.lifecycleEpoch("c1"), "and retired the connection's route")
	_, recorded = h.recordedConfig("c1")
	require.False(t, recorded)
}

// A start whose plugin was loaded again while it asked the plugin for its client stops nothing of the generation that replaced
// its own: it fails as RESET_REQUIRED, the new generation's routes and epochs are as they were, and the start that follows goes
// through under the new generation.
func TestAStartWhosePluginWasLoadedAgainBeforeItStoppedTheClientStopsNothingOfTheNewGeneration(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	h.setReadiness(types.ConnectionStatusConnected)
	h.binds.bind("c1", "cred-2")
	h.takeLog()
	var loaded atomic.Bool
	h.provider.statusFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		h.log.add("readiness c1")
		if !loaded.Swap(true) {
			h.register()
		}
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
	}

	err := h.startErr("c1")

	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	require.NotContains(t, h.takeLog(), "stop c1", "the generation that replaced the start's was not stopped")
	require.Zero(t, h.sourceEpoch("c1"), "and its routes were not retired")
	require.Zero(t, h.lifecycleEpoch("c1"), "and its epoch did not move")

	require.NoError(t, h.startErr("c1"), "one retry goes through under the generation that is there")
}

// A start loads the host's bindings of its connection before its call is registered, with no lock held, so that what the credential
// records take to answer stalls that start and nothing else: another connection of the plugin starts and stops, the plugin loads and
// refreshes its connections, and the connection that is waiting is not registered, while the records are called.
func TestAStartLoadsTheHostsBindingsOfItsConnectionBeforeItIsRegisteredAndNothingElseWaitsForIt(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two"))
	scope := newCallScope(t)
	binder := newBinderHook(h)
	hold := scope.hold("load")
	binder.load = func(ctx context.Context, _, connection string) error {
		if connection == "c1" {
			hold.wait(ctx)
		}
		return nil
	}
	started := scope.goCall(func() error { return h.startErr("c1") })
	awaitSignal(t, hold.entered, "the start to ask for the bindings of its connection")

	require.False(t, h.ctrl.connectionCalls.registered(connectionCallKey{plugin: failurePlugin, connection: "c1"}),
		"the start is not registered while the host's records are called")
	require.True(t, binder.probe(), "and the profile lock is not held either")
	require.NoError(t, awaitDone(t, scope.goCall(func() error { return h.startErr("c2") }), "a start of another connection"))
	require.NoError(t, awaitDone(t, scope.goCall(func() error { return h.stopErr("c2") }), "a stop of another connection"))
	require.NoError(t, awaitDone(t, scope.goCall(func() error {
		_, err := h.ctrl.LoadConnections(testInvocationContext(), failurePlugin)
		return err
	}), "a load of the plugin's connections"))
	require.NoError(t, awaitDone(t, scope.goCall(refreshCall(h)), "a refresh of the plugin's connections"))
	require.EqualValues(t, 1, h.startCalls.Load(), "the provider was not asked to start the connection that waits")

	hold.releaseRPC()
	require.NoError(t, awaitDone(t, started, "the start that waited for the records"))
	require.EqualValues(t, 2, h.startCalls.Load())
	log := h.takeLog()
	require.Less(t, slices.Index(log, "load c1"), slices.Index(log, "attach c1"), "the bindings were loaded before the hook was asked")
}

// recordedLoad is the hook of a start with a note, in the hook's own log, of when it is asked to load the bindings of a connection;
// it lets everything else through to the hook it wraps.
type recordedLoad struct {
	CredentialSources
	log *callLog
}

func (*recordedLoad) BindsCredentialSources(string, string) bool               { return false }
func (*recordedLoad) ForgetCredentialBindings(context.Context, string, string) {}
func (r *recordedLoad) LoadCredentialBindings(_ context.Context, _, connection string) error {
	r.log.add("load " + connection)
	return nil
}

// recordLoads puts a recordedLoad in front of the fake hook that the controller has.
func recordLoads(ctrl *controller) {
	installed, _ := ctrl.nativeHooks.installed()
	fake, ok := installed.(*fakeCredentialSources)
	if !ok {
		panic("the controller's hook is the test's fake")
	}
	ctrl.SetCredentialSources(&recordedLoad{CredentialSources: installed, log: fake.log})
}

// Every way a start begins loads the host's bindings of its connection, once, before the hook is asked anything: the window (its
// service wrapper), the agents' relay and the three places that connect by themselves are all one StartConnection.
func TestEveryWayAStartBeginsLoadsTheHostsBindingsOfItsConnectionBeforeTheHookIsAsked(t *testing.T) {
	auto := func(trigger types.ConnectionAutoConnectTrigger, begin func(t *testing.T, ctrl *controller, provider *mockProvider, backend plugintypes.PluginBackend)) func(*testing.T, *callScope, *providerHold) *startRun {
		return autoStart(trigger, func(t *testing.T, ctrl *controller, provider *mockProvider, backend plugintypes.PluginBackend) {
			recordLoads(ctrl)
			begin(t, ctrl, provider, backend)
		})
	}
	for _, entry := range []struct {
		name string
		make func(t *testing.T, scope *callScope, hold *providerHold) *startRun
	}{
		{"a start the controller is asked for", manualStart(func(h *hookHarness) error { recordLoads(h.ctrl); return h.startErr("c1") })},
		{"a start through the window's service", manualStart(func(h *hookHarness) error {
			recordLoads(h.ctrl)
			_, err := (&ServiceWrapper{Ctrl: h.ctrl}).StartConnection(testInvocationContext(), failurePlugin, "c1")
			return err
		})},
		{"a start through the service the agents' relay holds", manualStart(func(h *hookHarness) error {
			recordLoads(h.ctrl)
			var relay Service = h.ctrl
			_, err := relay.StartConnection(testInvocationContext(), failurePlugin, "c1")
			return err
		})},
		{"an automatic start when the plugin starts", auto(types.ConnectionAutoConnectTriggerPluginStart,
			func(t *testing.T, ctrl *controller, _ *mockProvider, backend plugintypes.PluginBackend) {
				require.NoError(t, ctrl.OnPluginStart("auto-plugin", defaultMeta(), backend))
				t.Cleanup(func() { _ = ctrl.OnPluginStop("auto-plugin", defaultMeta()) })
			})},
		{"an automatic start when a dependency owner is promoted", auto(types.ConnectionAutoConnectTriggerPluginStart,
			func(t *testing.T, ctrl *controller, _ *mockProvider, backend plugintypes.PluginBackend) {
				require.NoError(t, ctrl.OnPluginStartWithoutAutoConnect("auto-plugin", defaultMeta(), backend))
				t.Cleanup(func() { _ = ctrl.OnPluginStop("auto-plugin", defaultMeta()) })
				ctrl.PromoteDependencyStart("auto-plugin")
			})},
		{"an automatic start when the connection is discovered", auto(types.ConnectionAutoConnectTriggerConnectionDiscovered,
			func(t *testing.T, ctrl *controller, provider *mockProvider, _ plugintypes.PluginBackend) {
				registerMockPlugin(ctrl, "auto-plugin", provider)
				_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "auto-plugin", provider, ctrl.plugins["auto-plugin"])
				require.NoError(t, err)
			})},
	} {
		t.Run(entry.name, func(t *testing.T) {
			scope := newCallScope(t)
			hold := scope.hold("attach")
			run := entry.make(t, scope, hold)

			run.kick()
			awaitSignal(t, hold.entered, "the start to reach the hook")
			hold.releaseRPC()
			awaitSignal(t, run.started, "the provider to be asked to start the connection")
			run.settle(t)

			var order []string
			for _, call := range run.log.snapshot() {
				if verb, _, _ := strings.Cut(call, " "); verb != "revoke" {
					order = append(order, verb)
				}
			}
			require.Equal(t, []string{"load", "attach", "attached", "start"}, order, "the bindings were loaded once, before the hook was asked")
		})
	}
}

// A start whose connection's bindings cannot be loaded fails with the class of the refusal, and is refused before anything is asked
// of the hook or the plugin: it stops nothing, attaches nothing and does not ask the provider to start the connection, so that a
// client that runs keeps running as it was. The failure is kept and announced as the failure of any refused attach is.
func TestAStartWhoseBindingsTheHostCannotLoadIsRefusedBeforeAnythingIsStoppedAttachedOrStarted(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refusal error
		code    string
	}{
		{"credential required", ErrCredentialRequired, "UNAUTHORIZED"},
		{"credential denied", ErrCredentialDenied, "FORBIDDEN"},
		{"an error that is no refusal", errors.New("the records did not answer"), "UNAUTHORIZED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
			binder := newBinderHook(h)
			h.binds.bind("c1", "cred-1")
			require.NoError(t, h.startErr("c1"))
			h.setReadiness(types.ConnectionStatusConnected)
			h.binds.bind("c1", "cred-2")
			h.takeLog()
			attaches := len(h.hook.attaches())
			binder.load = func(context.Context, string, string) error { return tc.refusal }

			err := h.startErr("c1")

			require.Equal(t, tc.code, requireAppError(t, err).Code)
			require.Equal(t, []string{"load c1"}, h.takeLog(), "nothing was asked of the plugin: no readiness, no stop, no attach and no start")
			require.Len(t, h.hook.attaches(), attaches)
			kept := h.keptFailure("c1")
			require.NotNil(t, kept, "the failure is kept for the list")
			require.Equal(t, tc.code, kept.Code)
			events := h.statusEvents()
			require.Equal(t, string(types.ConnectionStatusFailed), events[len(events)-1].Status, "and announced")

			binder.load = nil
			require.NoError(t, h.startErr("c1"), "a start that the records let through afterwards is a start like any other")
			require.Equal(t, []string{"load c1", "readiness c1", "stop c1", "attach c1", "attached c1", "start c1"}, h.takeLog())
		})
	}
}

// A restart that a change of a connection's bindings asks for is made only while the host takes the connection to be running: one
// that was never started, or was stopped since the change was applied, is left alone (a user's stop wins) and the caller is told so.
func TestARestartOfAConnectionIsMadeOnlyWhileTheHostStillTakesItToRun(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	ctx := testInvocationContext()
	h.binds.bind("c1", "cred-1")

	declined, err := h.ctrl.RestartRunningConnection(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	require.True(t, declined, "a connection that was never started is not started by a restart")
	require.Empty(t, h.takeLog(), "and nothing was asked of the hook or the provider")
	require.Zero(t, h.startCalls.Load())

	require.NoError(t, h.startErr("c1"))
	h.setReadiness(types.ConnectionStatusConnected)
	h.takeLog()
	running, err := h.ctrl.ChangeConnectionCredentials(ctx, failurePlugin, "c1", func(context.Context) error {
		h.binds.bind("c1", "cred-2")
		return nil
	})
	require.NoError(t, err)
	require.True(t, running)

	declined, err = h.ctrl.RestartRunningConnection(ctx, failurePlugin, "c1")
	require.NoError(t, err)
	require.False(t, declined)
	require.Equal(t, []string{"readiness c1", "stop c1", "attach c1", "attached c1", "start c1"}, h.takeLog(),
		"a connection that runs is stopped, attached the new set and started")

	// A user's stop comes between the change and the restart that it asked for.
	running, err = h.ctrl.ChangeConnectionCredentials(ctx, failurePlugin, "c1", func(context.Context) error {
		h.binds.bind("c1", "cred-3")
		return nil
	})
	require.NoError(t, err)
	require.True(t, running)
	require.NoError(t, h.stopErr("c1"))
	h.takeLog()
	starts := h.startCalls.Load()

	declined, err = h.ctrl.RestartRunningConnection(ctx, failurePlugin, "c1")

	require.NoError(t, err)
	require.True(t, declined, "the connection was stopped since the change was applied: the stop wins")
	require.Empty(t, h.takeLog(), "nothing was attached and nothing was started")
	require.Equal(t, starts, h.startCalls.Load())
}

// A plugin that fails a start as unauthorized right after the attach of that very start was acknowledged may have lost the set it
// was given (it changed the configuration of the connection inside the start, which retires the connection's sources), and the host
// cannot tell that from credentials that the target rejected. It does not revoke the set, and it moves the connection's epoch: the
// next start attaches a set again and goes through when the plugin had lost it. One failed start, and one retry.
func TestAStartThePluginFailsAsUnauthorizedRightAfterItsOwnAttachAttachesAgainAtTheNextStart(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fails func(h *bindingHarness)
	}{
		{"the provider returns the error", func(h *bindingHarness) { h.failsAs(unauthorized()) }},
		{"the provider answers the status", func(h *bindingHarness) { h.answersAs(types.ConnectionStatusUnauthorized) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
			h.binds.bind("c1", "cred-1")
			epoch := h.lifecycleEpoch("c1")
			tc.fails(h)

			err := h.startErr("c1")

			if err != nil {
				require.Equal(t, "UNAUTHORIZED", requireAppError(t, err).Code)
			}
			require.Len(t, h.hook.attaches(), 1)
			require.Empty(t, h.hook.revocations(), "the plugin was acknowledged a set: nothing is revoked")
			require.Equal(t, epoch+1, h.lifecycleEpoch("c1"), "the epoch moved, so that the next start attaches again")
			require.NotNil(t, h.keptFailure("c1"), "and the failure of the start is kept as every failed start's is")

			h.restoresStart()
			require.NoError(t, h.startErr("c1"))
			require.Len(t, h.hook.attaches(), 2, "the next start attached a set again, under a greater revision")
			requireNoStartFailures(t, h.ctrl, "after the start that went through")
			require.NoError(t, h.startErr("c1"))
			require.Equal(t, epoch+1, h.lifecycleEpoch("c1"), "and a start that goes through moves nothing")
			require.Empty(t, h.hook.revocations())
		})
	}
	t.Run("a connection that is bound to nothing", func(t *testing.T) {
		h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
		epoch := h.lifecycleEpoch("c1")
		h.failsAs(unauthorized())

		require.Error(t, h.startErr("c1"))

		require.Equal(t, epoch, h.lifecycleEpoch("c1"), "a connection that needs a credential and has none fails as it always did")
	})
}

// The check that a start makes before it stops the client that its attach replaces, and the compare that the stop's fence makes, each
// refuse a start that the plugin's reload overtook, and each is pinned by a test of its own.
func TestAStartWhoseConnectionWasRetiredBeforeItStoppedTheClientStopsNothing(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.binds.bind("c1", "cred-1")
	require.NoError(t, h.startErr("c1"))
	h.binds.bind("c1", "cred-2")
	h.takeLog()
	var retired atomic.Bool
	h.provider.statusFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		h.log.add("readiness c1")
		if !retired.Swap(true) {
			h.retireRoute("c1") // The route of the connection is retired after the start captured its epoch, in the same generation.
		}
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
	}

	err := h.startErr("c1")

	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
	require.NotContains(t, h.takeLog(), "stop c1", "the client was not stopped for a start that its connection's epoch overtook")
}

// The stop that a start makes (stopFromStart) fences the route of the generation the start was admitted under and of no other: a
// start that the plugin's reload replaced stops nothing and fences nothing of the generation that replaced it.
func TestTheStopOfAStartTakesNothingOfAGenerationThatReplacedTheOneTheStartWasAdmittedUnder(t *testing.T) {
	h := newBindingHarness(t, listedConnection("c1", "One", "https://one"))
	h.ctrl.pluginsMu.RLock()
	admitted := h.ctrl.plugins[failurePlugin]
	h.ctrl.pluginsMu.RUnlock()
	h.register()
	source, lifecycle := h.sourceEpoch("c1"), h.lifecycleEpoch("c1")
	h.takeLog()

	err := h.ctrl.stopFromStart(t.Context(), admitted, h.provider, failurePlugin, "c1")

	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	require.NotContains(t, h.takeLog(), "stop c1", "the client of the generation that replaced it was not stopped")
	require.Equal(t, source, h.sourceEpoch("c1"), "and nothing of that generation was retired")
	require.Equal(t, lifecycle, h.lifecycleEpoch("c1"))

	h.ctrl.pluginsMu.RLock()
	current := h.ctrl.plugins[failurePlugin]
	h.ctrl.pluginsMu.RUnlock()
	require.NoError(t, h.ctrl.stopFromStart(t.Context(), current, h.provider, failurePlugin, "c1"), "the stop under the generation the plugin has is made")
	require.Contains(t, h.takeLog(), "stop c1")
	require.Equal(t, lifecycle+1, h.lifecycleEpoch("c1"))
}

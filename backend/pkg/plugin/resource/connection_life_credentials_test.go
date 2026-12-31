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
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The credential hook (connection_life_credentials.go): no start of a connection reaches the provider before the hook has made the
// connection's credential sources current, and no profile change reaches it before the hook has revoked the sources of
// what the change retires. The hook is the plugin manager's, which these tests do not have: theirs is a fake that
// records what it was asked in the order of the provider's own calls.

// credentialCall is one call of the fake hook.
type credentialCall struct {
	plugin      string
	connections []string
	epoch       uint64
}

type fakeCredentialSources struct {
	log *callLog
	mu  sync.Mutex
	// attach and revoke answer the call of their name when set. A start is attached when attach returns nil.
	attach func(ctx context.Context, plugin, connection string, epoch uint64) error
	revoke func(plugin string, connections []string)
	// attached and revoked are the calls made, in order. running and peak count, for each connection, the attaches that
	// have begun and not returned, and the most there were at once.
	attached, revoked []credentialCall
	running, peak     map[string]int
	// holds answers HoldsCredentialSources when set; a plugin holds sources otherwise. asked is the plugins it was asked about.
	holds func(plugin string) bool
	asked []string
}

func newFakeCredentialSources(log *callLog) *fakeCredentialSources {
	return &fakeCredentialSources{log: log, running: make(map[string]int), peak: make(map[string]int)}
}

func (f *fakeCredentialSources) AttachCredentialSources(ctx context.Context, plugin, connection string, epoch uint64) error {
	f.log.add("attach " + connection)
	f.mu.Lock()
	f.attached = append(f.attached, credentialCall{plugin: plugin, connections: []string{connection}, epoch: epoch})
	f.running[connection]++
	f.peak[connection] = max(f.peak[connection], f.running[connection])
	attach := f.attach
	f.mu.Unlock()
	var err error
	if attach != nil {
		err = attach(ctx, plugin, connection, epoch)
	}
	f.mu.Lock()
	f.running[connection]--
	f.mu.Unlock()
	f.log.add("attached " + connection)
	return err
}

func (f *fakeCredentialSources) HoldsCredentialSources(plugin string) bool {
	f.mu.Lock()
	f.asked = append(f.asked, plugin)
	holds := f.holds
	f.mu.Unlock()
	return holds == nil || holds(plugin)
}

// askedAbout is the plugins the hook was asked whether it holds sources for, in order.
func (f *fakeCredentialSources) askedAbout() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
}

func (f *fakeCredentialSources) RevokeCredentialSources(plugin string, connections []string) {
	f.log.add("revoke " + strings.Join(connections, ","))
	f.mu.Lock()
	f.revoked = append(f.revoked, credentialCall{plugin: plugin, connections: append([]string(nil), connections...)})
	revoke := f.revoke
	f.mu.Unlock()
	if revoke != nil {
		revoke(plugin, connections)
	}
}

func (f *fakeCredentialSources) attaches() []credentialCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]credentialCall(nil), f.attached...)
}

func (f *fakeCredentialSources) revocations() []credentialCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]credentialCall(nil), f.revoked...)
}

func (f *fakeCredentialSources) peakOf(connection string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.peak[connection]
}

// hookHarness is the failure harness (plugin "p1", whose provider starts any connection it is asked to) with a fake hook
// installed, and one log for the hook's calls and the provider's.
type hookHarness struct {
	*failureHarness
	log  *callLog
	hook *fakeCredentialSources
}

func newHookHarness(t *testing.T, listed ...types.Connection) *hookHarness {
	t.Helper()
	h := &hookHarness{failureHarness: newFailureHarness(t, listed...), log: &callLog{}}
	h.hook = newFakeCredentialSources(h.log)
	h.setStart(func(_ context.Context, id string) (types.ConnectionStatus, error) {
		h.log.add("start " + id)
		return h.connected(id), nil
	})
	h.base.ApplyConnectionOverlayFunc = func(ctx context.Context, overlay resourcev2.ConnectionOverlay) error {
		h.log.add("apply overlay")
		return h.base.applyConnectionOverlay(ctx, overlay)
	}
	h.ctrl.SetCredentialSources(h.hook)
	return h
}

func autoConnecting(id string, triggers ...types.ConnectionAutoConnectTrigger) types.Connection {
	connection := profileTestConnection(id, "endpoint")
	connection.Lifecycle.AutoConnect = &types.ConnectionAutoConnect{
		Enabled: true, Triggers: triggers, Retry: types.ConnectionAutoConnectRetryNone,
	}
	return connection
}

// startRun is a start that a test makes through one of the places a start begins, with what it needs to see of it.
type startRun struct {
	log  *callLog
	hook *fakeCredentialSources
	// kick begins the start and returns without waiting for it.
	kick func()
	// asked says whether the provider has been asked to start the connection.
	asked func() bool
	// started closes when the provider is asked to start the connection, and settle waits for the whole start to be over.
	started <-chan struct{}
	settle  func(t *testing.T)
}

// manualStart is a start that a caller makes itself, as the window and the relay do.
func manualStart(call func(h *hookHarness) error) func(t *testing.T, scope *callScope, hold *providerHold) *startRun {
	return func(t *testing.T, scope *callScope, hold *providerHold) *startRun {
		h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
		h.hook.attach = func(ctx context.Context, _, _ string, _ uint64) error { hold.wait(ctx); return nil }
		started := make(chan struct{})
		var once sync.Once
		h.setStart(func(_ context.Context, id string) (types.ConnectionStatus, error) {
			h.log.add("start " + id)
			once.Do(func() { close(started) })
			return h.connected(id), nil
		})
		var done <-chan error
		return &startRun{
			log: h.log, hook: h.hook, started: started,
			asked:  func() bool { return h.startCalls.Load() != 0 },
			kick:   func() { done = scope.goCall(func() error { return call(h) }) },
			settle: func(t *testing.T) { require.NoError(t, awaitDone(t, done, "the start")) },
		}
	}
}

// autoStart is a start that the host makes by itself when a trigger fires, which begin brings about.
func autoStart(
	trigger types.ConnectionAutoConnectTrigger,
	begin func(t *testing.T, ctrl *controller, provider *mockProvider, backend plugintypes.PluginBackend),
) func(t *testing.T, scope *callScope, hold *providerHold) *startRun {
	return func(t *testing.T, _ *callScope, hold *providerHold) *startRun {
		ctrl, emitter := newTestControllerWithEmitter(t)
		log := &callLog{}
		hook := newFakeCredentialSources(log)
		hook.attach = func(ctx context.Context, _, _ string, _ uint64) error { hold.wait(ctx); return nil }
		ctrl.SetCredentialSources(hook)
		provider := connectionOverlayTestProvider(autoConnecting("auto", trigger))
		var asked atomic.Bool
		started := make(chan struct{})
		var once sync.Once
		provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
			asked.Store(true)
			log.add("start " + id)
			once.Do(func() { close(started) })
			return lockScopeConnected(id), nil
		}
		backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
			Providers: map[string]interface{}{"resource": provider},
		})
		return &startRun{
			log: log, hook: hook, started: started, asked: asked.Load,
			kick: func() { begin(t, ctrl, provider, backend) },
			// The start is the host's own, on a goroutine of its own: it is over when its event is.
			settle: func(t *testing.T) { emitter.WaitForEvent(t, EventConnectionStatus, callTimeout) },
		}
	}
}

// Every way a start begins goes through StartConnection, and its one call of the provider is after the hook: the window
// (its service wrapper), the agents' relay (the service it holds is the controller) and the three places that connect by
// themselves (a plugin that starts, a dependency owner that is promoted, a connection that is discovered). The hook is
// parked, so that the provider is asked to start while it is parked only if the order is wrong.
func TestNoStartReachesTheProviderBeforeTheCredentialHookHasAnswered(t *testing.T) {
	for _, entry := range []struct {
		name string
		make func(t *testing.T, scope *callScope, hold *providerHold) *startRun
	}{
		{"a start the controller is asked for", manualStart(func(h *hookHarness) error { return h.startErr("c1") })},
		{"a start through the window's service", manualStart(func(h *hookHarness) error {
			_, err := (&ServiceWrapper{Ctrl: h.ctrl}).StartConnection(testInvocationContext(), failurePlugin, "c1")
			return err
		})},
		{"a start through the service the agents' relay holds", manualStart(func(h *hookHarness) error {
			var relay Service = h.ctrl
			_, err := relay.StartConnection(testInvocationContext(), failurePlugin, "c1")
			return err
		})},
		{"an automatic start when the plugin starts", autoStart(types.ConnectionAutoConnectTriggerPluginStart,
			func(t *testing.T, ctrl *controller, _ *mockProvider, backend plugintypes.PluginBackend) {
				require.NoError(t, ctrl.OnPluginStart("auto-plugin", defaultMeta(), backend))
				t.Cleanup(func() { _ = ctrl.OnPluginStop("auto-plugin", defaultMeta()) })
			})},
		{"an automatic start when a dependency owner is promoted", autoStart(types.ConnectionAutoConnectTriggerPluginStart,
			func(t *testing.T, ctrl *controller, _ *mockProvider, backend plugintypes.PluginBackend) {
				require.NoError(t, ctrl.OnPluginStartWithoutAutoConnect("auto-plugin", defaultMeta(), backend))
				t.Cleanup(func() { _ = ctrl.OnPluginStop("auto-plugin", defaultMeta()) })
				ctrl.PromoteDependencyStart("auto-plugin")
			})},
		{"an automatic start when the connection is discovered", autoStart(types.ConnectionAutoConnectTriggerConnectionDiscovered,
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
			require.False(t, run.asked(), "the provider was asked to start the connection while the hook had not answered")
			hold.releaseRPC()
			awaitSignal(t, run.started, "the provider to be asked to start the connection")
			run.settle(t)

			// A plugin that starts has the routes of the connections it lists revoked as new ones, before anything else.
			var order []string
			for _, call := range run.log.snapshot() {
				if verb, _, _ := strings.Cut(call, " "); verb != "revoke" {
					order = append(order, verb)
				}
			}
			require.Equal(t, []string{"attach", "attached", "start"}, order, "the hook answered before the provider was asked")
			require.Len(t, run.hook.attaches(), 1, "one start, one attach")
		})
	}
}

// A hook that refuses fails the start before the provider is asked. The start fails as the class of the refusal says, with
// the text of that class and nothing the hook wrote; it is published and kept as every failed start is; and a start the
// hook lets through afterwards is a start like any other.
func TestARefusalOfTheCredentialHookFailsTheStartBeforeTheProviderIsAsked(t *testing.T) {
	const canary = "the-hook-wrote-this-sentence"
	for _, tc := range []struct {
		name string
		hook error
		code string
	}{
		{"credential required", ErrCredentialRequired, "UNAUTHORIZED"},
		{"credential denied", ErrCredentialDenied, "FORBIDDEN"},
		{"a refusal that was wrapped", fmt.Errorf("%w: %s", ErrCredentialDenied, canary), "FORBIDDEN"},
		{"an error that is no refusal", errors.New(canary), "UNAUTHORIZED"},
		{"the class the SDK gives a bind that is gone, which no longer says anything of the plugin", status.Error(codes.Unauthenticated, canary), "UNAUTHORIZED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHookHarness(t, listedConnection("c1", "Prod cluster", "https://prod"))
			h.hook.attach = func(context.Context, string, string, uint64) error { return tc.hook }

			err := h.startErr("c1")

			app := requireAppError(t, err)
			class := apperror.ForResource(resourcev2.NewError(tc.code, ""), "")
			require.Equal(t, tc.code, app.Code)
			require.Equal(t, class.Title, app.Title, "the text is the class's own")
			require.Equal(t, class.Detail, app.Detail)
			require.NotContains(t, marshalled(t, app), canary)
			require.NotContains(t, err.Error(), canary)
			require.Zero(t, h.startCalls.Load(), "the provider was not asked to start the connection")
			events := h.statusEvents()
			require.Len(t, events, 1, "the failure is published once")
			require.Equal(t, string(types.ConnectionStatusFailed), events[0].Status)
			require.NotNil(t, events[0].Error)
			require.Equal(t, tc.code, events[0].Error.Code)
			require.NoError(t, events[0].Error.Err, "the public form only")
			require.NotContains(t, marshalled(t, events), canary)
			kept := h.keptFailure("c1")
			require.NotNil(t, kept, "the failure is kept for the list")
			require.Equal(t, tc.code, kept.Code)
			state := h.state("c1")
			require.Equal(t, types.ConnectionStatusFailed, state.Readiness)
			require.NotNil(t, state.ReadinessError)
			require.Equal(t, tc.code, state.ReadinessError.Code)

			h.hook.attach = nil
			require.NoError(t, h.startErr("c1"))
			require.EqualValues(t, 1, h.startCalls.Load())
			requireNoStartFailures(t, h.ctrl, "after a start that the hook let through")
		})
	}
}

// A refusal fails the start and does nothing else. The plugin is not retired as one whose source transport failed is, whatever
// the class of the refusal: the SDK answers the same class (unauthenticated) for a bind the plugin lost, for a process that
// died and for a bind the host retired itself, so the controller has no ground to retire the plugin for any of them, and a
// crash that is being handled would be called off by it. The provider stays registered and the next start is a start like any
// other.
func TestARefusedStartLeavesThePluginItsProviderAndItsRecovery(t *testing.T) {
	h := newHookHarness(t, listedConnection("c1", "Prod cluster", "https://prod"))
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]interface{}{"resource": h.provider},
	})
	h.ctrl.pluginsMu.Lock()
	h.ctrl.plugins[failurePlugin].backend = backend
	h.ctrl.pluginsMu.Unlock()
	var retired atomic.Int32
	h.ctrl.SetFatalTransportCallback(func(string, plugintypes.PluginBackend, func(func()) bool) { retired.Add(1) })
	before, err := h.ctrl.getProvider(failurePlugin)
	require.NoError(t, err)

	for _, refusal := range []error{
		ErrCredentialRequired, ErrCredentialDenied, status.Error(codes.Unauthenticated, ""), errors.New("the plugin's own sentence"),
	} {
		h.hook.attach = func(context.Context, string, string, uint64) error { return refusal }
		require.Error(t, h.startErr("c1"))
	}

	h.hook.attach = nil
	require.NoError(t, h.startErr("c1"), "the start after the refusals is a start like any other")
	after, err := h.ctrl.getProvider(failurePlugin)
	require.NoError(t, err, "the provider of the plugin is registered")
	require.Same(t, before, after)
	require.Zero(t, retired.Load(), "the manager was not handed the backend as one whose source transport failed")
	require.EqualValues(t, 1, h.startCalls.Load(), "and the provider was asked once, by the start that was not refused")
}

// A start of a connection that the controller does not list is the provider's to answer, as it was before the hook existed:
// the hook is asked nothing about the connection, so a plugin that is asked to start connections that are not its own,
// whoever asks and however many times, costs the manager nothing (the registry of a bind remembers a connection for good).
func TestAStartOfAConnectionNobodyListedIsLeftToTheProviderAndAttachesNothing(t *testing.T) {
	scenario := func(t *testing.T, hooked bool) (*apperror.AppError, []string) {
		t.Helper()
		h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
		h.setStart(func(_ context.Context, id string) (types.ConnectionStatus, error) {
			h.log.add("start " + id)
			if id != "c1" {
				return types.ConnectionStatus{}, resourcev2.NewError("NOT_FOUND", "Connection was not loaded.")
			}
			return h.connected(id), nil
		})
		if !hooked {
			h.ctrl.SetCredentialSources(nil)
		}
		app := requireAppError(t, h.startErr("ghost"))
		if hooked {
			require.Empty(t, h.hook.attaches(), "no attach for a connection nobody listed")
			require.Empty(t, h.hook.revocations())
			require.NoError(t, h.startErr("c1"), "and a connection that is listed is attached all the same")
			require.Len(t, h.hook.attaches(), 1)
		}
		return app, h.log.snapshot()
	}

	bare, bareCalls := scenario(t, false)
	hooked, hookedCalls := scenario(t, true)

	require.Equal(t, "NOT_FOUND", bare.Code)
	require.Equal(t, bare.Code, hooked.Code)
	require.Equal(t, bare.Title, hooked.Title)
	require.Equal(t, bare.Detail, hooked.Detail)
	require.Equal(t, []string{"start ghost"}, bareCalls)
	require.Equal(t, bareCalls, hookedCalls[:1], "the provider was asked, first and alone, as it was with no hook")
}

// A connection that a profile created is listed like one that the plugin discovered, and its first start is attached.
func TestAConnectionAProfileCreatedIsAttachedAtItsFirstStart(t *testing.T) {
	h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
	_, err := h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, listedConnection("owned", "Owned", "https://owned"), nil)
	require.NoError(t, err)
	before := len(h.log.snapshot())

	require.NoError(t, h.startErr("owned"))

	require.Equal(t, []string{"attach owned", "attached owned", "start owned"}, h.log.snapshot()[before:])
}

// A plugin that holds no credential sources is asked about once for a start, and attached nothing: the controller makes no
// other step for it (it does not even look for the connection in its list).
func TestAPluginThatHoldsNoCredentialSourcesIsOnlyAskedWhetherItDoes(t *testing.T) {
	h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
	h.hook.holds = func(string) bool { return false }

	require.NoError(t, h.startErr("c1"))

	require.Equal(t, []string{failurePlugin}, h.hook.askedAbout())
	require.Empty(t, h.hook.attaches())
	require.Equal(t, []string{"start c1"}, h.log.snapshot())
}

// The hook runs under the registration of its start and with no lock of the controller held.
func TestTheCredentialHookRunsUnderTheRegistrationOfItsStartAndWithNoLockOfTheControllerHeld(t *testing.T) {
	h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
	var held []string
	var registered bool
	h.hook.attach = func(_ context.Context, plugin, connection string, _ uint64) error {
		for _, lock := range []struct {
			name   string
			try    func() bool
			unlock func()
		}{
			{"profiles", h.ctrl.profileLocks.plugin("p1").TryLock, h.ctrl.profileLocks.plugin("p1").Unlock},
			{"lifecycleMu", h.ctrl.lifecycleMu.TryLock, h.ctrl.lifecycleMu.Unlock},
			{"pluginsMu", h.ctrl.pluginsMu.TryLock, h.ctrl.pluginsMu.Unlock},
			{"connsMu", h.ctrl.connsMu.TryLock, h.ctrl.connsMu.Unlock},
			{"autoConnectMu", h.ctrl.autoConnectMu.TryLock, h.ctrl.autoConnectMu.Unlock},
			{"syncMu", h.ctrl.syncMu.TryLock, h.ctrl.syncMu.Unlock},
		} {
			if lock.try() {
				lock.unlock()
			} else {
				held = append(held, lock.name)
			}
		}
		registered = h.ctrl.connectionCalls.registered(connectionCallKey{plugin: plugin, connection: connection})
		return nil
	}

	require.NoError(t, h.startErr("c1"))

	require.Empty(t, held, "these locks of the controller were held while the hook ran")
	require.True(t, registered, "the start was not registered for its connection while the hook ran")
}

// A hook that is parked holds up what waits for its start, and nothing else: another start of the connection and a profile
// change of the plugin wait (so that no two attaches of one connection run, and none runs under a profile change), a start
// of another connection does not.
func TestAParkedCredentialHookHoldsUpOnlyWhatWaitsForItsStart(t *testing.T) {
	h := newHookHarness(t, listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two"))
	scope := newCallScope(t)
	hold := scope.hold("attach c1")
	h.hook.attach = func(ctx context.Context, _, connection string, _ uint64) error {
		if connection == "c1" {
			hold.wait(ctx)
		}
		return nil
	}
	first := scope.goCall(startCall(h.ctrl, failurePlugin, "c1"))
	awaitSignal(t, hold.entered, "the first start to reach the hook")

	require.NoError(t, awaitDone(t, scope.goCall(startCall(h.ctrl, failurePlugin, "c2")), "a start of another connection"))
	second := scope.goCall(startCall(h.ctrl, failurePlugin, "c1"))
	save := scope.goCall(saveCall(h.ctrl, failurePlugin, listedConnection("c2", "Two", "https://moved")))
	requireStillWaiting(t, second, "a second start of the connection whose hook is parked")
	requireStillWaiting(t, save, "a profile change of the plugin whose start is parked in its hook")
	require.Equal(t, 1, h.hook.peakOf("c1"))

	hold.releaseRPC()
	require.NoError(t, awaitDone(t, first, "the first start"))
	require.NoError(t, awaitDone(t, save, "the profile change"))
	require.NoError(t, awaitDone(t, second, "the second start"))

	log := h.log.snapshot()
	var ofC1 []string
	for _, call := range log {
		if strings.HasSuffix(call, " c1") {
			ofC1 = append(ofC1, call)
		}
	}
	require.Equal(t, []string{"attach c1", "attached c1", "start c1"}, ofC1[:3], "the first start was whole, hook then provider")
	require.Less(t, slices.Index(log, "start c1"), slices.Index(log, "revoke c2"), "and ran before the profile change that waited for it")
	require.Equal(t, 1, h.hook.peakOf("c1"), "never two attaches of one connection at once")
}

// A profile change that retires a connection during its start still ends the start with RESET_REQUIRED, at the check that
// closes it, as without a hook: the hook that lets the start through changes nothing of that, and one that refuses leaves
// the host's own refusal unpublished, as a provider that fails does.
func TestAProfileChangeDuringTheAttachStillEndsTheStartResetRequired(t *testing.T) {
	t.Run("the hook lets the start through", func(t *testing.T) {
		h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
		h.hook.attach = func(context.Context, string, string, uint64) error { h.retireRoute("c1"); return nil }

		err := h.startErr("c1")

		require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
		require.EqualValues(t, 1, h.startCalls.Load(), "the provider was asked, and its answer was refused at the closing check")
		require.Empty(t, h.statusEvents())
		requireNoStartFailures(t, h.ctrl, "after the refusal")
	})
	t.Run("the hook refuses", func(t *testing.T) {
		h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
		h.hook.attach = func(context.Context, string, string, uint64) error { h.retireRoute("c1"); return ErrCredentialRequired }

		err := h.startErr("c1")

		require.Equal(t, "UNAUTHORIZED", requireAppError(t, err).Code)
		require.Zero(t, h.startCalls.Load())
		require.Empty(t, h.statusEvents(), "a start that the host no longer admits publishes nothing")
		requireNoStartFailures(t, h.ctrl, "after the refusal")
	})
	t.Run("the caller gives up in the hook", func(t *testing.T) {
		h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
		gaveUp, giveUp := context.WithCancel(testInvocationContext())
		defer giveUp()
		h.hook.attach = func(context.Context, string, string, uint64) error { giveUp(); return ErrCredentialRequired }

		_, err := h.ctrl.StartConnection(gaveUp, failurePlugin, "c1")

		require.Equal(t, "CANCELLED", requireAppError(t, err).Code, "the caller is told of its own cancellation")
		require.Zero(t, h.startCalls.Load())
		require.Empty(t, h.statusEvents())
	})
}

// The hook is told the lifecycle epoch of the connection, which a stop moves and a start does not: a start of a running
// connection finds its sources current, and the first start after a stop does not. A plain stop revokes nothing.
func TestTheCredentialHookIsToldTheLifecycleEpochOfTheConnectionAndAStopMovesIt(t *testing.T) {
	h := newHookHarness(t, listedConnection("c1", "One", "https://one"))

	require.NoError(t, h.startErr("c1"))
	require.NoError(t, h.startErr("c1"))
	require.NoError(t, h.stopErr("c1"))
	require.NoError(t, h.startErr("c1"))
	require.NoError(t, h.startErr("c1"))

	var epochs []uint64
	for _, call := range h.hook.attaches() {
		epochs = append(epochs, call.epoch)
	}
	require.Len(t, epochs, 4)
	require.Equal(t, epochs[0], epochs[1], "a start does not move the epoch")
	require.Greater(t, epochs[2], epochs[1], "a stop does")
	require.Equal(t, epochs[2], epochs[3])
	require.Empty(t, h.hook.revocations(), "a plain stop revokes nothing")
}

// The hook is told to revoke the sources of what a profile change retires, before the provider sees the change, and of
// nothing else.
func TestTheCredentialSourcesOfARetiredConnectionAreRevokedBeforeTheProviderSeesTheChange(t *testing.T) {
	retired := func(t *testing.T, h *hookHarness, connections ...string) {
		t.Helper()
		revoked := h.hook.revocations()
		require.Len(t, revoked, 1, "the hook is told once")
		require.Equal(t, credentialCall{plugin: failurePlugin, connections: connections}, revoked[0])
		log := h.log.snapshot()
		require.Contains(t, log, "apply overlay")
		require.Less(t, slices.Index(log, "revoke "+strings.Join(connections, ",")), slices.Index(log, "apply overlay"),
			"the plugin was shown the change before its sources were revoked: %v", log)
	}
	moved := listedConnection("c1", "One", "https://moved")
	for _, tc := range []struct {
		name string
		do   func(t *testing.T, h *hookHarness)
		// revoked is what the hook is told, and nothing when the change retires nothing.
		revoked []string
	}{
		{"a save that moves the connection", func(t *testing.T, h *hookHarness) {
			_, err := h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, moved, nil)
			require.NoError(t, err)
		}, []string{"c1"}},
		{"a removal", func(t *testing.T, h *hookHarness) {
			require.NoError(t, h.ctrl.RemoveConnection(testInvocationContext(), failurePlugin, "c1"))
		}, []string{"c1"}},
		{"a reset to the native configuration", func(t *testing.T, h *hookHarness) {
			_, err := h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, moved, nil)
			require.NoError(t, err)
			h.hook.mu.Lock()
			h.hook.revoked = nil
			h.hook.mu.Unlock()
			h.log.mu.Lock()
			h.log.entries = nil
			h.log.mu.Unlock()
			_, err = h.ctrl.ResetConnectionProfile(testInvocationContext(), failurePlugin, "c1")
			require.NoError(t, err)
		}, []string{"c1"}},
		{"a native change a load finds", func(_ *testing.T, h *hookHarness) {
			h.setList(moved)
			h.load()
		}, []string{"c1"}},
		{"a display-only edit", func(t *testing.T, h *hookHarness) {
			_, err := h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, listedConnection("c1", "Renamed", "https://one"), nil)
			require.NoError(t, err)
		}, nil},
		{"a save of the configuration the connection has", func(t *testing.T, h *hookHarness) {
			_, err := h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, listedConnection("c1", "One", "https://one"), nil)
			require.NoError(t, err)
		}, nil},
		{"a load that finds nothing changed", func(_ *testing.T, h *hookHarness) { h.load() }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHookHarness(t, listedConnection("c1", "One", "https://one"))

			tc.do(t, h)

			if tc.revoked == nil {
				require.Empty(t, h.hook.revocations(), "nothing was retired, so nothing is revoked")
				return
			}
			retired(t, h, tc.revoked...)
		})
	}
}

// A profile that the host replays when a plugin is loaded again, against a plugin that holds the native configuration, is a
// replacement the plugin is shown: its sources are revoked before the overlay is applied, by the replay itself and by the
// load that runs it.
func TestTheCredentialSourcesAreRevokedBeforeTheOverlayOfAReplayIsApplied(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(h *hookHarness) error
		// revocations is how often the hook is told: a load revokes what it finds changed too, before it replays.
		revocations int
	}{
		{"the replay of a plugin's profiles", func(h *hookHarness) error {
			_, err := h.ctrl.replayConnectionProfiles(testInvocationContext(), failurePlugin, []types.Connection{listedConnection("c1", "One", "https://one")})
			return err
		}, 1},
		{"a load", func(h *hookHarness) error {
			_, err := h.ctrl.LoadConnections(testInvocationContext(), failurePlugin)
			return err
		}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
			_, err := h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, listedConnection("c1", "One", "https://moved"), nil)
			require.NoError(t, err)
			// The plugin starts again with the native configuration, and the host replays the profile it kept.
			fresh := connectionOverlayTestProvider(listedConnection("c1", "One", "https://one"))
			fresh.ApplyConnectionOverlayFunc = h.base.ApplyConnectionOverlayFunc
			registerMockPlugin(h.ctrl, failurePlugin, fresh)
			h.log.mu.Lock()
			h.log.entries = nil
			h.log.mu.Unlock()
			h.hook.mu.Lock()
			h.hook.revoked = nil
			h.hook.mu.Unlock()

			require.NoError(t, tc.run(h))

			log := h.log.snapshot()
			require.Len(t, h.hook.revocations(), tc.revocations)
			require.Equal(t, []string{"revoke c1", "apply overlay"}, log[len(log)-2:], "the last thing before the overlay is the revoke: %v", log)
		})
	}
}

// The revoke runs under the profile lock, as the transaction that calls it does, and not under pluginsMu: it is the manager's own
// registry that it touches, which is a leaf.
func TestTheCredentialRevokeRunsUnderProfilesMuAndNotUnderPluginsMu(t *testing.T) {
	h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
	var profilesHeld, pluginsFree bool
	h.hook.revoke = func(string, []string) {
		if h.ctrl.profileLocks.plugin("p1").TryLock() {
			h.ctrl.profileLocks.plugin("p1").Unlock()
		} else {
			profilesHeld = true
		}
		if h.ctrl.pluginsMu.TryLock() {
			h.ctrl.pluginsMu.Unlock()
			pluginsFree = true
		}
	}

	_, err := h.ctrl.SaveConnectionProfile(testInvocationContext(), failurePlugin, listedConnection("c1", "One", "https://moved"), nil)

	require.NoError(t, err)
	require.True(t, profilesHeld, "the transaction holds the profile lock while it revokes")
	require.True(t, pluginsFree, "and pluginsMu is free")
}

// With no hook the controller does what it always did, and a hook that answers nil and revokes nothing makes no difference
// to what the provider is asked, in what order, or to what a window is told.
func TestWithNoCredentialHookTheProviderIsAskedWhatItAlwaysWas(t *testing.T) {
	scenario := func(t *testing.T, hooked bool) ([]string, []string) {
		t.Helper()
		var provider, events []string
		h := newHookHarness(t, listedConnection("c1", "One", "https://one"), listedConnection("c2", "Two", "https://two"))
		if !hooked {
			h.ctrl.SetCredentialSources(nil)
		}
		ctx := testInvocationContext()
		for _, step := range []func() error{
			func() error { return h.startErr("c1") },
			func() error { return h.startErr("c1") },
			func() error { return h.startErr("c2") },
			func() error { return h.stopErr("c1") },
			func() error { return h.startErr("c1") },
			func() error {
				_, err := h.ctrl.SaveConnectionProfile(ctx, failurePlugin, listedConnection("c1", "One", "https://moved"), nil)
				return err
			},
			func() error { return h.startErr("c1") },
			func() error { return h.ctrl.RemoveConnection(ctx, failurePlugin, "c2") },
			func() error {
				_, err := h.ctrl.ResetConnectionProfile(ctx, failurePlugin, "c2")
				return err
			},
			func() error { return h.startErr("c2") },
			func() error { _, err := h.ctrl.LoadConnections(ctx, failurePlugin); return err },
		} {
			require.NoError(t, step())
		}
		for _, call := range h.log.snapshot() {
			if verb, _, _ := strings.Cut(call, " "); verb != "attach" && verb != "attached" && verb != "revoke" {
				provider = append(provider, call)
			}
		}
		for _, event := range h.statusEvents() {
			events = append(events, event.ConnectionID+" "+event.Status)
		}
		return provider, events
	}

	bare, bareEvents := scenario(t, false)
	hooked, hookedEvents := scenario(t, true)

	require.NotEmpty(t, bare)
	require.Equal(t, bare, hooked)
	require.Equal(t, bareEvents, hookedEvents)
}

// refusingSources is a hook that has refused, for the start that is under way, a use of the connection's credential for the target that
// its plugin reported (CredentialRefusals), and says why once.
type refusingSources struct {
	*fakeCredentialSources
	why TargetRefusal
}

func (r *refusingSources) TakeTargetRefusal(string, string) TargetRefusal {
	why := r.why
	r.why = TargetNotRefused
	return why
}

func (r *refusingSources) TakeUnusableCredential(string, string) bool { return false }

// unusableSources is a hook that could not serve a credential of the connection at a use of it, for the start that is under way
// (CredentialRefusals), and says so once.
type unusableSources struct {
	*fakeCredentialSources
	unusable bool
}

func (u *unusableSources) TakeTargetRefusal(string, string) TargetRefusal { return TargetNotRefused }

func (u *unusableSources) TakeUnusableCredential(string, string) bool {
	unusable := u.unusable
	u.unusable = false
	return unusable
}

// Only a start that the plugin failed as unauthorized or forbidden is told as a credential that cannot be served: a start that fails for
// any other reason, whatever was noted, is what the plugin said, as an error and as a status.
func TestAStartThatFailsForAnotherReasonIsNotToldAsACredentialThatCannotBeServedWhateverWasNoted(t *testing.T) {
	for how, arrange := range map[string]func(*hookHarness){
		"an error": func(h *hookHarness) { h.failWith(resourcev2.NewError("UNAVAILABLE", "")) },
		"a status": func(h *hookHarness) {
			h.setStart(func(context.Context, string) (types.ConnectionStatus, error) {
				return types.ConnectionStatus{Status: types.ConnectionStatusFailed}, nil
			})
		},
	} {
		t.Run(how, func(t *testing.T) {
			h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
			h.ctrl.SetCredentialSources(&unusableSources{fakeCredentialSources: h.hook, unusable: true})
			arrange(h)

			_, err := h.ctrl.StartConnection(testInvocationContext(), failurePlugin, "c1")

			if how == "an error" {
				var failure *resourcev2.ResourceOperationError
				require.ErrorAs(t, err, &failure)
				require.Equal(t, "UNAVAILABLE", failure.Code)
			} else {
				var failure *resourcev2.ResourceOperationError
				if errors.As(err, &failure) {
					require.NotEqual(t, apperror.CodeCredentialUnusable, failure.Code)
				}
			}
		})
	}
}

// A start that the plugin failed as unauthorized or forbidden, because the host could not serve a credential of the connection, is told in
// the host's own class, which sends the person to the credential, whether the plugin failed it with an error or answered a status. A start
// that fails the same way with nothing noted, a real 401 of the provider, stays the provider's own, as an error and as a status.
func TestAStartThatTheHostCouldNotServeACredentialForFailsAsAnErrorOfTheHostsOwnClassAndARealUnauthorizedStaysUnauthorized(t *testing.T) {
	for _, class := range []struct {
		code   string
		status types.ConnectionStatusCode
	}{
		{"UNAUTHORIZED", types.ConnectionStatusUnauthorized},
		{"FORBIDDEN", types.ConnectionStatusForbidden},
	} {
		for how, arrange := range map[string]func(*hookHarness){
			"an error": func(h *hookHarness) { h.failWith(resourcev2.NewError(class.code, "")) },
			"a status": func(h *hookHarness) {
				h.setStart(func(context.Context, string) (types.ConnectionStatus, error) {
					return types.ConnectionStatus{Status: class.status}, nil
				})
			},
		} {
			t.Run(class.code+" through "+how, func(t *testing.T) {
				h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
				sources := &unusableSources{fakeCredentialSources: h.hook, unusable: true}
				h.ctrl.SetCredentialSources(sources)
				arrange(h)

				status, err := h.ctrl.StartConnection(testInvocationContext(), failurePlugin, "c1")

				var failure *resourcev2.ResourceOperationError
				require.ErrorAs(t, err, &failure)
				require.Equal(t, apperror.CodeCredentialUnusable, failure.Code)
				require.Equal(t, types.ConnectionStatus{}, status, "the caller is given the error and no status")
				require.False(t, sources.unusable, "and it is said once")

				_, err = h.ctrl.StartConnection(testInvocationContext(), failurePlugin, "c1")
				if how == "an error" {
					require.ErrorAs(t, err, &failure)
					require.Equal(t, class.code, failure.Code, "a start with nothing noted is the provider's own")
				} else {
					require.NoError(t, err)
				}
			})
		}
	}
}

// A start that the plugin failed as forbidden, because the host refused its credential for the server that the connection points at, is
// told in the host's own words, with the class that says why: as the access that is denied would not be. The plugin may fail the start with
// an error or answer a status, and both fail the start as an error of the host's class; a start that was forbidden for any other reason, with
// no refusal of the host's to tell, is the provider's own, as an error and as a status.
func TestAStartThatTheHostRefusedForItsTargetFailsAsAnErrorOfTheHostsOwnClassWhateverHowThePluginFailedIt(t *testing.T) {
	forbiddenStatus := func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{Status: types.ConnectionStatusForbidden}, nil
	}
	for name, tc := range map[string]struct {
		why  TargetRefusal
		code string
	}{
		"a pin":       {why: TargetRefusedByPin, code: apperror.CodeCredentialTargetMismatch},
		"an audience": {why: TargetRefusedByAudience, code: apperror.CodeCredentialAudienceMismatch},
	} {
		for how, arrange := range map[string]func(*hookHarness){
			"an error": func(h *hookHarness) { h.failWith(resourcev2.NewError("FORBIDDEN", "")) },
			"a status": func(h *hookHarness) { h.setStart(forbiddenStatus) },
		} {
			t.Run(name+" through "+how, func(t *testing.T) {
				h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
				h.ctrl.SetCredentialSources(&refusingSources{fakeCredentialSources: h.hook, why: tc.why})
				arrange(h)

				status, err := h.ctrl.StartConnection(testInvocationContext(), failurePlugin, "c1")

				var failure *resourcev2.ResourceOperationError
				require.ErrorAs(t, err, &failure)
				require.Equal(t, tc.code, failure.Code)
				require.Equal(t, types.ConnectionStatus{}, status, "the caller is given the error and no status")
			})
		}
	}

	t.Run("a start that was forbidden for another reason", func(t *testing.T) {
		h := newHookHarness(t, listedConnection("c1", "One", "https://one"))
		h.ctrl.SetCredentialSources(&refusingSources{fakeCredentialSources: h.hook, why: TargetNotRefused})
		h.setStart(forbiddenStatus)

		status, err := h.ctrl.StartConnection(testInvocationContext(), failurePlugin, "c1")

		require.NoError(t, err, "the status of a provider is returned as it always was")
		require.Equal(t, types.ConnectionStatusForbidden, status.Status)
		h.failWith(resourcev2.NewError("FORBIDDEN", ""))
		_, err = h.ctrl.StartConnection(testInvocationContext(), failurePlugin, "c1")
		var failure *resourcev2.ResourceOperationError
		require.ErrorAs(t, err, &failure)
		require.Equal(t, "FORBIDDEN", failure.Code, "and so is its error")
	})
}

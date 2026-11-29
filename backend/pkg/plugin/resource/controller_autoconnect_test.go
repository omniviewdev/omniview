package resource

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestScheduleAutoConnect_StartsEligibleConnection(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)

	var starts atomic.Int32
	registerMockPlugin(ctrl, "p1", &mockProvider{
		StartConnectionFunc: func(_ context.Context, _ string) (types.ConnectionStatus, error) {
			starts.Add(1)
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
		},
	})

	conn := types.Connection{
		ID: "conn-1",
		Lifecycle: types.ConnectionLifecycle{
			AutoConnect: &types.ConnectionAutoConnect{
				Enabled: true,
				Triggers: []types.ConnectionAutoConnectTrigger{
					types.ConnectionAutoConnectTriggerPluginStart,
				},
				Retry: types.ConnectionAutoConnectRetryNone,
			},
		},
	}

	ctrl.scheduleAutoConnect("p1", []types.Connection{conn}, types.ConnectionAutoConnectTriggerPluginStart)

	require.Eventually(t, func() bool { return starts.Load() == 1 }, time.Second, 10*time.Millisecond)
}

func TestDependencyOwnerSuppressesAutomaticConnections(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var starts atomic.Int32
	registerMockPlugin(ctrl, "owner", &mockProvider{
		StartConnectionFunc: func(context.Context, string) (types.ConnectionStatus, error) {
			starts.Add(1)
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
		},
	})
	ctrl.pluginsMu.Lock()
	ctrl.plugins["owner"].suppressAutoConnect = true
	ctrl.pluginsMu.Unlock()
	conn := types.Connection{ID: "configured", Lifecycle: types.ConnectionLifecycle{
		AutoConnect: &types.ConnectionAutoConnect{Enabled: true, Triggers: []types.ConnectionAutoConnectTrigger{
			types.ConnectionAutoConnectTriggerPluginStart, types.ConnectionAutoConnectTriggerConnectionDiscovered,
		}},
	}}
	ctrl.scheduleAutoConnect("owner", []types.Connection{conn}, types.ConnectionAutoConnectTriggerPluginStart)
	ctrl.scheduleAutoConnect("owner", []types.Connection{conn}, types.ConnectionAutoConnectTriggerConnectionDiscovered)
	require.Zero(t, starts.Load())
}

func TestScheduleAutoConnect_SkipsOnTriggerMismatch(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)

	var starts atomic.Int32
	registerMockPlugin(ctrl, "p1", &mockProvider{
		StartConnectionFunc: func(_ context.Context, _ string) (types.ConnectionStatus, error) {
			starts.Add(1)
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
		},
	})

	conn := types.Connection{
		ID: "conn-1",
		Lifecycle: types.ConnectionLifecycle{
			AutoConnect: &types.ConnectionAutoConnect{
				Enabled: true,
				Triggers: []types.ConnectionAutoConnectTrigger{
					types.ConnectionAutoConnectTriggerPluginStart,
				},
				Retry: types.ConnectionAutoConnectRetryNone,
			},
		},
	}

	ctrl.scheduleAutoConnect("p1", []types.Connection{conn}, types.ConnectionAutoConnectTriggerConnectionDiscovered)
	time.Sleep(50 * time.Millisecond)
	require.EqualValues(t, 0, starts.Load())
}

func TestScheduleAutoConnect_RetryNoneAttemptsOnce(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)

	var starts atomic.Int32
	registerMockPlugin(ctrl, "p1", &mockProvider{
		StartConnectionFunc: func(_ context.Context, _ string) (types.ConnectionStatus, error) {
			starts.Add(1)
			return types.ConnectionStatus{Status: types.ConnectionStatusError, Error: "failed"}, nil
		},
	})

	conn := types.Connection{
		ID: "conn-1",
		Lifecycle: types.ConnectionLifecycle{
			AutoConnect: &types.ConnectionAutoConnect{
				Enabled: true,
				Triggers: []types.ConnectionAutoConnectTrigger{
					types.ConnectionAutoConnectTriggerPluginStart,
				},
				Retry: types.ConnectionAutoConnectRetryNone,
			},
		},
	}

	ctrl.scheduleAutoConnect("p1", []types.Connection{conn}, types.ConnectionAutoConnectTriggerPluginStart)
	require.Eventually(t, func() bool { return starts.Load() == 1 }, time.Second, 10*time.Millisecond)

	ctrl.scheduleAutoConnect("p1", []types.Connection{conn}, types.ConnectionAutoConnectTriggerPluginStart)
	time.Sleep(50 * time.Millisecond)
	require.EqualValues(t, 1, starts.Load())
}

func TestScheduleAutoConnect_RetryOnChangeAttemptsOnSignatureChange(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)

	var starts atomic.Int32
	registerMockPlugin(ctrl, "p1", &mockProvider{
		StartConnectionFunc: func(_ context.Context, _ string) (types.ConnectionStatus, error) {
			starts.Add(1)
			return types.ConnectionStatus{Status: types.ConnectionStatusError, Error: "failed"}, nil
		},
	})

	conn := types.Connection{
		ID:   "conn-1",
		Data: map[string]any{"docker_host": "unix:///var/run/docker.sock"},
		Lifecycle: types.ConnectionLifecycle{
			AutoConnect: &types.ConnectionAutoConnect{
				Enabled: true,
				Triggers: []types.ConnectionAutoConnectTrigger{
					types.ConnectionAutoConnectTriggerPluginStart,
				},
				Retry: types.ConnectionAutoConnectRetryOnChange,
			},
		},
	}

	ctrl.scheduleAutoConnect("p1", []types.Connection{conn}, types.ConnectionAutoConnectTriggerPluginStart)
	require.Eventually(t, func() bool { return starts.Load() == 1 }, time.Second, 10*time.Millisecond)

	ctrl.scheduleAutoConnect("p1", []types.Connection{conn}, types.ConnectionAutoConnectTriggerPluginStart)
	time.Sleep(50 * time.Millisecond)
	require.EqualValues(t, 1, starts.Load())

	conn.Data["docker_host"] = "unix:///tmp/docker.sock"
	ctrl.scheduleAutoConnect("p1", []types.Connection{conn}, types.ConnectionAutoConnectTriggerPluginStart)
	require.Eventually(t, func() bool { return starts.Load() == 2 }, time.Second, 10*time.Millisecond)
}

type registeredClientCase struct {
	name          string
	initialFails  bool
	manualStarts  []string
	failureStands bool
}

func TestAutoConnectDisplaySaveKeepsRegisteredClient(t *testing.T) {
	for _, tc := range []registeredClientCase{
		{"lost reply", false, []string{"transport"}, true},
		{"answered forbidden", false, []string{"forbidden"}, true},
		{"catalog after failure", false, []string{"transport", "catalog"}, true},
		{"registration after failed creation", true, []string{"catalog"}, true},
		{"catalog without earlier failure", false, []string{"catalog"}, false},
		{"fully recovered", false, []string{"transport", "connected"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) { synctest.Test(t, tc.run) })
	}
}

func (tc registeredClientCase) run(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	conn := profileTestConnection("route", "A")
	conn.Name = "original"
	conn.Lifecycle.AutoConnect = &types.ConnectionAutoConnect{Enabled: true, Retry: types.ConnectionAutoConnectRetryOnChange,
		Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerPluginStart}}
	p := connectionOverlayTestProvider(conn)
	failCreation := tc.initialFails
	var created, destroyed int
	native, err := resourcev2.NewController(resourcev2.Config[int]{Catalog: p.CatalogFunc, Lifecycle: &resourcev2.Lifecycle[int]{
		LoadConnections: p.NativeConnectionsFunc,
		CreateClient: func(context.Context, types.Connection) (*int, error) {
			if failCreation {
				failCreation = false
				return nil, errors.New("creation failed")
			}
			created++
			return new(int), nil
		},
		DestroyClient: func(context.Context, *int) error { destroyed++; return nil },
	}})
	require.NoError(t, err)
	defer func() { require.NoError(t, native.Close()) }()
	p.LoadConnectionsFunc = native.LoadConnections
	p.ListConnectionsFunc = native.ListConnections
	p.ApplyConnectionOverlayFunc = native.ApplyConnectionOverlay
	fault := ""
	catalog := p.CatalogFunc
	p.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		if fault == "catalog" && req.Route.Connection == conn.ID {
			return resourcev2.Catalog{}, errors.New("catalog unavailable")
		}
		return catalog(ctx, req)
	}
	var names []string
	p.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		current, lookupErr := native.GetConnection(ctx, id)
		if lookupErr != nil {
			return types.ConnectionStatus{}, lookupErr
		}
		names = append(names, current.Name)
		if fault == "forbidden" {
			return types.ConnectionStatus{Connection: &current, Status: types.ConnectionStatusForbidden}, nil
		}
		status, startErr := native.StartConnection(ctx, id)
		if startErr == nil && fault == "transport" {
			return types.ConnectionStatus{}, errors.New("start reply lost")
		}
		return status, startErr
	}
	provider := &readinessTestProvider{mockProvider: p, statusFunc: native.GetConnectionStatus}
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
	require.NoError(t, ctrl.OnPluginStart("plugin", defaultMeta(), backend))
	synctest.Wait()
	ctx := testInvocationContext()
	for _, fault = range tc.manualStarts {
		status, startErr := ctrl.StartConnection(ctx, "plugin", conn.ID)
		switch fault {
		case "connected":
			require.NoError(t, startErr)
			require.Equal(t, types.ConnectionStatusConnected, status.Status)
		case "forbidden":
			require.NoError(t, startErr)
			require.Equal(t, types.ConnectionStatusForbidden, status.Status)
		default:
			require.Error(t, startErr)
		}
	}
	synctest.Wait() // Settle the successful start's asynchronous readiness work before changing admission.
	fault = ""
	require.Len(t, names, 1+len(tc.manualStarts))
	require.Equal(t, tc.failureStands, ctrl.startFailures["plugin"][conn.ID] != nil)
	require.Equal(t, !tc.initialFails, ctrl.BorrowableConnections("plugin")[0].Started)
	states, err := ctrl.GetAllConnectionStates(ctx)
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, states["plugin"][0].Readiness)

	// Hold any retry at admission until a healthy subscriber can attach after the save.
	resume := make(chan struct{})
	var tickets int
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, _ invocation.Target) error {
		if op == "resource.StartConnection" {
			tickets++
			<-resume
		}
		return nil
	}))
	conn.Name = "renamed"
	require.NoError(t, saveCall(ctrl, "plugin", conn)())
	var begins, releases int
	ctrl.SetConnectionChangeHook(func(string, string) func() { begins++; return func() { releases++ } })
	close(resume)
	synctest.Wait()
	status, err := native.GetConnectionStatus(ctx, conn.ID)
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, status.Status)
	require.Equal(t, 1, created)
	require.Zero(t, destroyed)
	require.Len(t, names, 1+len(tc.manualStarts), "the rename must not start the live client")
	require.Zero(t, tickets, "a display-only save must not even offer a start")
	require.Zero(t, begins)
	require.Zero(t, releases)
}

func TestAutoConnectRetryAfterProfileSave(t *testing.T) {
	onChange := types.ConnectionAutoConnect{
		Enabled:  true,
		Retry:    types.ConnectionAutoConnectRetryOnChange,
		Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerPluginStart},
	}
	discoveryOnly := onChange
	discoveryOnly.Triggers = []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerConnectionDiscovered}
	noRetry := onChange
	noRetry.Retry = types.ConnectionAutoConnectRetryNone
	unavailable := errors.New("endpoint unavailable")
	for _, tc := range []struct {
		name       string
		endpoint   string
		display    string
		policy     *types.ConnectionAutoConnect
		firstErr   error
		initial    int
		inFlight   bool
		manualFail bool
		want       int
	}{
		{name: "unchanged", endpoint: "first", display: "route", policy: &onChange, firstErr: unavailable, initial: 1, want: 1},
		{name: "changed endpoint", endpoint: "second", display: "route", policy: &onChange, firstErr: unavailable, initial: 1, want: 2},
		{name: "display only", endpoint: "first", display: "renamed", policy: &onChange, firstErr: unavailable, initial: 1, want: 1},
		{name: "save during start", endpoint: "second", display: "route", policy: &onChange, firstErr: unavailable, initial: 1, inFlight: true, want: 2},
		{name: "auto start succeeded", endpoint: "second", display: "route", policy: &onChange, initial: 1, want: 1},
		{name: "manual failure after auto success", endpoint: "second", display: "route", policy: &onChange, initial: 1, manualFail: true, want: 3},
		{name: "rename after manual failure following auto success", endpoint: "first", display: "renamed", policy: &onChange, initial: 1, manualFail: true, want: 2},
		{name: "only manual failure", endpoint: "second", display: "route", policy: &discoveryOnly, firstErr: unavailable, manualFail: true, want: 1},
		{name: "retry none", endpoint: "second", display: "route", policy: &noRetry, firstErr: unavailable, initial: 1, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				conn := profileTestConnection("route", "first")
				conn.Lifecycle.AutoConnect = tc.policy
				provider := connectionOverlayTestProvider(conn)
				release := make(chan struct{})
				var starts int
				provider.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
					starts++
					if tc.inFlight && starts == 1 {
						<-release
					}
					if starts == 1 {
						return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &conn}, tc.firstErr
					}
					return types.ConnectionStatus{}, unavailable
				}
				backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
				require.NoError(t, ctrl.OnPluginStart("plugin", defaultMeta(), backend))
				synctest.Wait()
				require.Equal(t, tc.initial, starts)
				if tc.manualFail {
					_, err := ctrl.StartConnection(testInvocationContext(), "plugin", conn.ID)
					require.Error(t, err)
				}

				edited := profileTestConnection("route", tc.endpoint)
				edited.Name = tc.display
				edited.Lifecycle = conn.Lifecycle
				saved := make(chan error, 1)
				go func() {
					_, err := ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", edited, nil)
					saved <- err
				}()
				if tc.inFlight {
					synctest.Wait()
					require.Equal(t, 1, starts, "the save must not start a second concurrent call")
					close(release)
				}
				require.NoError(t, <-saved)
				synctest.Wait()
				require.Equal(t, tc.want, starts)

				_, err := ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", edited, nil)
				require.NoError(t, err)
				synctest.Wait()
				require.Equal(t, tc.want, starts, "saving the same profile again is not a retry")
			})
		})
	}
}

func TestAutoConnectRetrySupersededByQueuedSave(t *testing.T) {
	const onChange = types.ConnectionAutoConnectRetryOnChange
	profile := func(name, endpoint string, enabled bool, policy types.ConnectionAutoConnectRetry) types.Connection {
		conn := profileTestConnection("route", endpoint)
		conn.Name = name
		conn.Lifecycle.AutoConnect = &types.ConnectionAutoConnect{
			Enabled: enabled, Retry: policy,
			Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerPluginStart},
		}
		return conn
	}
	original := profile("original", "A", true, onChange)
	labelEdit := original
	labelEdit.Labels = map[string]any{"environment": "test"}
	lifecycleEdit := profile("original", "A", true, onChange)
	lifecycleEdit.Lifecycle.AutoConnect.Triggers = []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerConnectionDiscovered}
	for _, tc := range []struct {
		name  string
		edits []types.Connection
	}{
		{"label only", []types.Connection{labelEdit}},
		{"lifecycle only", []types.Connection{lifecycleEdit}},
		{"two renames", []types.Connection{profile("middle", "A", true, onChange), profile("final", "A", true, onChange)}},
		{"return to first rename", []types.Connection{profile("B", "A", true, onChange), profile("C", "A", true, onChange), profile("B", "A", true, onChange)}},
		{"three renames", []types.Connection{profile("B", "A", true, onChange), profile("C", "A", true, onChange), profile("D", "A", true, onChange)}},
		{"retarget while enabled", []types.Connection{profile("B", "B", true, onChange), profile("C", "C", true, onChange)}},
		// The first retirement clears the failure. Later retirements invalidate its ticket without making another.
		{"return to first endpoint", []types.Connection{profile("B", "B", true, onChange), profile("C", "C", true, onChange), profile("B", "B", true, onChange)}},
		{"disable and retarget", []types.Connection{profile("middle", "B", true, onChange), profile("final", "C", false, onChange)}},
		{"select NONE and retarget", []types.Connection{profile("middle", "B", true, onChange), profile("final", "C", true, types.ConnectionAutoConnectRetryNone)}},
		{"rename after retarget", []types.Connection{profile("B", "B", true, onChange), profile("new name", "B", true, onChange)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				provider := connectionOverlayTestProvider(original)
				var started []string
				release := make(chan struct{})
				provider.StartConnectionFunc = func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
					active, err := provider.ListConnections(ctx)
					if err != nil {
						return types.ConnectionStatus{}, err
					}
					started = append(started, active[0].Name)
					if len(started) == 1 {
						<-release
					}
					return types.ConnectionStatus{}, errors.New("endpoint unavailable")
				}
				backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
				require.NoError(t, ctrl.OnPluginStart("plugin", defaultMeta(), backend))
				synctest.Wait()
				require.Equal(t, []string{"original"}, started)

				saved := make(chan error, len(tc.edits))
				for i, edit := range tc.edits {
					go func() { saved <- saveCall(ctrl, "plugin", edit)() }()
					synctest.Wait()
					require.Len(t, ctrl.calls.waiting["plugin"], i+1)
				}
				close(release)
				for range tc.edits {
					require.NoError(t, <-saved)
				}
				synctest.Wait()
				require.Equal(t, []string{"original"}, started)
			})
		})
	}
}

func TestAutoConnectSavedProfileQueuesOnlyForCurrentGeneration(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "plugin", connectionOverlayTestProvider())
	gen := ctrl.plugins["plugin"]
	conn := profileTestConnection("route", "A")
	conn.Lifecycle.AutoConnect = &types.ConnectionAutoConnect{
		Enabled: true, Retry: types.ConnectionAutoConnectRetryOnChange,
		Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerPluginStart},
	}
	original := autoConnectConnectionSignature(conn)
	require.True(t, ctrl.shouldAttemptAutoConnect("plugin", conn.ID, original, conn.Lifecycle.AutoConnect.Retry))
	require.Nil(t, ctrl.savedProfileRetry(gen, "plugin", &conn), "do not queue an already claimed signature")
	conn.Data["endpoint"] = "saved"

	replaced := &pluginState{ctx: context.Background()}
	require.Nil(t, ctrl.savedProfileRetry(replaced, "plugin", &conn))
	gen.suppressAutoConnect = true
	require.Nil(t, ctrl.savedProfileRetry(gen, "plugin", &conn))
	gen.suppressAutoConnect = false
	require.NotNil(t, ctrl.savedProfileRetry(gen, "plugin", &conn))
	require.Equal(t, original, ctrl.autoConnectAttempts["plugin::route"], "queueing work must not claim its signature")
	gen.cancel()
	conn.Name = "after cancellation"
	require.Nil(t, ctrl.savedProfileRetry(gen, "plugin", &conn))
}

func TestAutoConnectStartCounterCountsOnlyProviderCalls(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider()
	registerMockPlugin(ctrl, "plugin", provider)
	gen := ctrl.plugins["plugin"]
	var counts []uint64
	unavailable := errors.New("provider unavailable")
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		ctrl.pluginsMu.RLock()
		counts = append(counts, gen.startCalls[id])
		ctrl.pluginsMu.RUnlock()
		return types.ConnectionStatus{}, unavailable
	}
	ctx := testInvocationContext()
	for _, id := range []string{"route", "other", "route"} {
		_, err := ctrl.StartConnection(ctx, "plugin", id)
		require.ErrorIs(t, err, unavailable)
	}
	require.Equal(t, []uint64{1, 1, 2}, counts)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, _ invocation.Target) error {
		return errors.New("admission refused")
	}))
	_, err := ctrl.StartConnection(ctx, "plugin", "route")
	require.Error(t, err)
	require.Len(t, counts, 3)
	require.Equal(t, uint64(2), gen.startCalls["route"])
}

func TestAutoConnectPendingSaveAfterProviderRegistration(t *testing.T) {
	for _, fault := range []string{"catalog refused", "caller canceled"} {
		t.Run(fault, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testStartAfterEndpointSave(t, fault) })
		})
	}
}

func testStartAfterEndpointSave(t *testing.T, fault string) {
	ctrl, _ := newTestControllerWithEmitter(t)
	conn := profileTestConnection("route", "A")
	conn.Lifecycle.AutoConnect = &types.ConnectionAutoConnect{Enabled: true, Retry: types.ConnectionAutoConnectRetryOnChange,
		Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerPluginStart}}
	p := connectionOverlayTestProvider(conn)
	created := 0
	native, err := resourcev2.NewController(resourcev2.Config[int]{Catalog: p.CatalogFunc, Lifecycle: &resourcev2.Lifecycle[int]{
		LoadConnections: p.NativeConnectionsFunc,
		CreateClient: func(_ context.Context, current types.Connection) (*int, error) {
			if current.Data["endpoint"] == "A" {
				return nil, errors.New("A unavailable")
			}
			created++
			return new(int), nil
		},
		DestroyClient: func(context.Context, *int) error { return nil },
	}})
	require.NoError(t, err)
	defer func() { require.NoError(t, native.Close()) }()
	p.LoadConnectionsFunc = native.LoadConnections
	p.ListConnectionsFunc = native.ListConnections
	p.ApplyConnectionOverlayFunc = native.ApplyConnectionOverlay
	ctx := testInvocationContext()
	manual, cancel := context.WithCancel(ctx)
	defer cancel()
	var endpoints []string
	p.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		current, lookupErr := native.GetConnection(ctx, id)
		if lookupErr != nil {
			return types.ConnectionStatus{}, lookupErr
		}
		endpoints = append(endpoints, fmt.Sprint(current.Data["endpoint"]))
		status, startErr := native.StartConnection(ctx, id)
		if startErr == nil && fault == "caller canceled" {
			cancel() // The SDK has already registered B.
		}
		return status, startErr
	}
	catalog := p.CatalogFunc
	refuseCatalog := false
	p.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		if refuseCatalog && req.Route.Connection == conn.ID {
			return resourcev2.Catalog{}, errors.New("catalog unavailable")
		}
		return catalog(ctx, req)
	}
	provider := &readinessTestProvider{mockProvider: p, statusFunc: native.GetConnectionStatus}
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
	require.NoError(t, ctrl.OnPluginStart("plugin", defaultMeta(), backend))
	synctest.Wait()
	require.NotNil(t, ctrl.startFailures["plugin"][conn.ID])

	entered, resume := make(chan struct{}), make(chan struct{})
	var gated atomic.Bool
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, _ invocation.Target) error {
		if op == "resource.StartConnection" && !gated.Swap(true) {
			close(entered)
			<-resume
		}
		return nil
	}))
	edited := profileTestConnection(conn.ID, "B")
	edited.Lifecycle = conn.Lifecycle
	require.NoError(t, saveCall(ctrl, "plugin", edited)())
	<-entered
	refuseCatalog = fault == "catalog refused"
	_, err = ctrl.StartConnection(manual, "plugin", conn.ID)
	require.Error(t, err)
	refuseCatalog = false
	status, err := native.GetConnectionStatus(ctx, conn.ID)
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, status.Status)
	states, err := ctrl.GetAllConnectionStates(ctx)
	require.NoError(t, err)
	require.Equal(t, status.Status, states["plugin"][0].Readiness)
	require.False(t, ctrl.BorrowableConnections("plugin")[0].Started)
	require.Nil(t, ctrl.startFailures["plugin"][conn.ID])
	var begins, releases int
	ctrl.SetConnectionChangeHook(func(string, string) func() { begins++; return func() { releases++ } })
	close(resume)
	synctest.Wait()
	require.Equal(t, 1, created)
	require.Equal(t, []string{"A", "B"}, endpoints)
	require.Zero(t, begins)
	require.Zero(t, releases)
}

type pendingSaveCase struct {
	name string
	want []string
}

func TestAutoConnectPendingSaveYieldsToLifecycleAndDiscovery(t *testing.T) {
	for _, tc := range []pendingSaveCase{
		{"rediscover restored endpoint", []string{"start A", "start B"}},
		{"manual stop", []string{"start A", "stop B"}},
		{"manual start succeeds", []string{"start A", "start B"}},
		{"manual start fails", []string{"start A", "start B"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, tc.run)
		})
	}
}

func (tc pendingSaveCase) run(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	conn := profileTestConnection("route", "A")
	conn.Lifecycle.AutoConnect = &types.ConnectionAutoConnect{Enabled: true, Retry: types.ConnectionAutoConnectRetryOnChange,
		Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerPluginStart, types.ConnectionAutoConnectTriggerConnectionDiscovered}}
	provider := connectionOverlayTestProvider(conn)
	var events []string
	record := func(ctx context.Context, op string) (types.Connection, error) {
		listed, err := provider.ListConnections(ctx)
		if err != nil {
			return types.Connection{}, err
		}
		current := listed[0]
		events = append(events, fmt.Sprint(op, " ", current.Data["endpoint"]))
		return current, nil
	}
	provider.StartConnectionFunc = func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
		current, err := record(ctx, "start")
		if err != nil {
			return types.ConnectionStatus{}, err
		}
		if len(events) == 1 || (len(events) == 2 && tc.name == "manual start fails") {
			return types.ConnectionStatus{}, errors.New("endpoint unavailable")
		}
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &current}, nil
	}
	provider.StopConnectionFunc = func(ctx context.Context, _ string) (types.Connection, error) { return record(ctx, "stop") }
	notify := make(chan struct{})
	provider.WatchConnectionsFunc = func(ctx context.Context, stream chan<- []types.Connection) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-notify:
			stream <- nil
			<-ctx.Done()
			return ctx.Err()
		}
	}
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
	require.NoError(t, ctrl.OnPluginStart("plugin", defaultMeta(), backend))
	synctest.Wait()
	require.Equal(t, []string{"start A"}, events)

	entered, resume := make(chan struct{}), make(chan struct{})
	var gated atomic.Bool
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, _ invocation.Target) error {
		if op == "resource.StartConnection" && !gated.Swap(true) {
			close(entered)
			<-resume
		}
		return nil
	}))
	save := func(endpoint string) {
		edited := profileTestConnection(conn.ID, endpoint)
		edited.Lifecycle = conn.Lifecycle
		require.NoError(t, saveCall(ctrl, "plugin", edited)())
	}
	save("B")
	<-entered
	switch tc.name {
	case "manual stop":
		_, err := ctrl.StopConnection(testInvocationContext(), "plugin", conn.ID)
		require.NoError(t, err)
	case "manual start succeeds":
		_, err := ctrl.StartConnection(testInvocationContext(), "plugin", conn.ID)
		require.NoError(t, err)
	case "manual start fails":
		_, err := ctrl.StartConnection(testInvocationContext(), "plugin", conn.ID)
		require.Error(t, err)
	default:
		save("C")
	}
	// Observe only the pending retry, not the save or the user's lifecycle call.
	var metricBegin, metricRelease int
	ctrl.SetConnectionChangeHook(func(_, _ string) func() {
		metricBegin++
		return func() { metricRelease++ }
	})
	close(resume)
	synctest.Wait()
	require.Zero(t, metricBegin)
	require.Zero(t, metricRelease)
	if tc.name == "rediscover restored endpoint" {
		require.Equal(t, []string{"start A"}, events)
		save("B")
		synctest.Wait()
		require.Equal(t, []string{"start A"}, events)
		close(notify)
		synctest.Wait()
	}
	require.Equal(t, tc.want, events)
}

func TestListenForConnectionEvents_AutoConnectsOnDiscoveredTrigger(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)

	var starts atomic.Int32
	connection := types.Connection{ID: "conn-1", Lifecycle: types.ConnectionLifecycle{AutoConnect: &types.ConnectionAutoConnect{Enabled: true, Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerConnectionDiscovered}, Retry: types.ConnectionAutoConnectRetryNone}}}
	mock := &mockProvider{
		ListConnectionsFunc: func(context.Context) ([]types.Connection, error) { return []types.Connection{connection}, nil },
		StartConnectionFunc: func(_ context.Context, _ string) (types.ConnectionStatus, error) {
			starts.Add(1)
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
		},
		WatchConnectionsFunc: func(ctx context.Context, stream chan<- []types.Connection) error {
			stream <- []types.Connection{connection}
			<-ctx.Done()
			return nil
		},
	}
	registerMockPlugin(ctrl, "p1", mock)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		ctrl.listenForConnectionEvents(ctx, "p1", mock, ctrl.plugins["p1"])
		close(done)
	}()

	require.Eventually(t, func() bool { return starts.Load() == 1 }, time.Second, 10*time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("listener did not stop after cancel")
	}
}

func TestClearAutoConnectAttempts_AllowsRetryAfterRestart(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)

	first := ctrl.shouldAttemptAutoConnect("p1", "conn-1", "sig-1", types.ConnectionAutoConnectRetryNone)
	require.True(t, first)

	second := ctrl.shouldAttemptAutoConnect("p1", "conn-1", "sig-1", types.ConnectionAutoConnectRetryNone)
	require.False(t, second)

	ctrl.clearAutoConnectAttempts("p1")

	third := ctrl.shouldAttemptAutoConnect("p1", "conn-1", "sig-1", types.ConnectionAutoConnectRetryNone)
	require.True(t, third)
}

func TestShouldAttemptAutoConnect_EmptyRetryBehavesAsNone(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)

	first := ctrl.shouldAttemptAutoConnect("p1", "conn-1", "sig-1", "")
	require.True(t, first)

	second := ctrl.shouldAttemptAutoConnect("p1", "conn-1", "sig-2", "")
	require.False(t, second)
}

func TestScheduleAutoConnect_SkipsWhenAutoConnectNil(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)

	var starts atomic.Int32
	registerMockPlugin(ctrl, "p1", &mockProvider{
		StartConnectionFunc: func(_ context.Context, _ string) (types.ConnectionStatus, error) {
			starts.Add(1)
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
		},
	})

	conn := types.Connection{
		ID:        "conn-1",
		Lifecycle: types.ConnectionLifecycle{AutoConnect: nil},
	}

	ctrl.scheduleAutoConnect("p1", []types.Connection{conn}, types.ConnectionAutoConnectTriggerPluginStart)
	time.Sleep(50 * time.Millisecond)
	require.EqualValues(t, 0, starts.Load())
}

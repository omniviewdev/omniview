package resource

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func autoConnectList(count int) []types.Connection {
	conns := make([]types.Connection, count)
	for i := range conns {
		conns[i] = types.Connection{ID: strconv.Itoa(i), Lifecycle: types.ConnectionLifecycle{
			AutoConnect: &types.ConnectionAutoConnect{Enabled: true, Triggers: []types.ConnectionAutoConnectTrigger{
				types.ConnectionAutoConnectTriggerPluginStart, types.ConnectionAutoConnectTriggerConnectionDiscovered,
			}},
		}}
	}
	return conns
}

func blockingAutoConnectProvider(started chan<- string, release <-chan struct{}) *mockProvider {
	return &mockProvider{
		StartConnectionFunc: func(_ context.Context, id string) (types.ConnectionStatus, error) {
			started <- id
			<-release
			return types.ConnectionStatus{Status: types.ConnectionStatusPending}, nil
		},
	}
}

func TestScheduleAutoConnect_BoundedStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		conns := autoConnectList(10)
		started := make(chan string, len(conns))
		release := make(chan struct{})
		defer func() {
			close(release)
			synctest.Wait()
			require.Empty(t, started, "no extra starts after draining the batch")
		}()
		registerMockPlugin(ctrl, "p1", blockingAutoConnectProvider(started, release))
		ctrl.scheduleAutoConnect("p1", conns, types.ConnectionAutoConnectTriggerPluginStart)
		synctest.Wait()
		require.Len(t, started, 4)
		require.ElementsMatch(t, []string{"0", "1", "2", "3"}, []string{<-started, <-started, <-started, <-started})
		for _, conn := range conns[4:] {
			release <- struct{}{}
			synctest.Wait()
			require.Len(t, started, 1)
			require.Equal(t, conn.ID, <-started)
		}
	})
}

func TestScheduleAutoConnect_IndependentStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		conns := autoConnectList(10)
		started := make(chan string, len(conns)+1)
		other := make(chan string, 1)
		release := make(chan struct{})
		defer func() {
			close(release)
			synctest.Wait() // Let the manual call finish before the fixture retires its generation.
		}()
		registerMockPlugin(ctrl, "p1", blockingAutoConnectProvider(started, release))
		registerMockPlugin(ctrl, "p2", blockingAutoConnectProvider(other, release))
		ctrl.scheduleAutoConnect("p1", conns[:4], types.ConnectionAutoConnectTriggerPluginStart)
		synctest.Wait()
		require.Len(t, started, 4)
		for range 4 {
			<-started
		}

		ctrl.scheduleAutoConnect("p1", conns[4:], types.ConnectionAutoConnectTriggerConnectionDiscovered)
		ctrl.scheduleAutoConnect("p2", conns[:1], types.ConnectionAutoConnectTriggerPluginStart)
		go func() {
			_, err := ctrl.StartConnection(testInvocationContext(), "p1", "manual")
			if err != nil {
				t.Errorf("manual start: %v", err)
			}
		}()
		synctest.Wait()
		require.Len(t, started, 1)
		require.Equal(t, "manual", <-started)
		require.Len(t, other, 1)
		require.Equal(t, conns[0].ID, <-other)
	})
}

func TestScheduleAutoConnect_StopReleasesWaiters(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	conns := autoConnectList(10)
	started := make(chan string, len(conns))
	release := make(chan struct{})
	defer close(release)
	registerMockPlugin(ctrl, "p1", blockingAutoConnectProvider(started, release))
	ctrl.scheduleAutoConnect("p1", conns[:4], types.ConnectionAutoConnectTriggerPluginStart)
	for range 4 {
		<-started
	}

	// The bubble owns only the six waiting starts. It cannot return until all
	// its goroutines exit, and none of the four occupied slots is released.
	synctest.Test(t, func(t *testing.T) {
		ctrl.scheduleAutoConnect("p1", conns[4:], types.ConnectionAutoConnectTriggerConnectionDiscovered)
		require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta()))
	})
	require.Empty(t, started)
}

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

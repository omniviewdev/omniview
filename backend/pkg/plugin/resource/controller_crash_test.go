package resource

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// ======================== isConnectionError tests ======================== //

func TestIsConnectionError_NilError(t *testing.T) {
	// status.FromError(nil) returns (nil, true) and nil.Code() == codes.OK,
	// so isConnectionError should return false.
	assert.False(t, isConnectionError(nil))
}

func TestIsConnectionError_PlainErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "connection refused",
			err:  errors.New("dial tcp 127.0.0.1:5000: connection refused"),
			want: true,
		},
		{
			name: "EOF",
			err:  errors.New("unexpected EOF"),
			want: true,
		},
		{
			name: "unrelated error",
			err:  errors.New("not found"),
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isConnectionError(tt.err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestIsConnectionError_GRPCStatusErrors(t *testing.T) {
	tests := []struct {
		name string
		code codes.Code
		want bool
	}{
		{name: "Unavailable", code: codes.Unavailable, want: true},
		{name: "Internal", code: codes.Internal, want: true},
		{name: "NotFound", code: codes.NotFound, want: false},
		{name: "OK", code: codes.OK, want: false},
		{name: "InvalidArgument", code: codes.InvalidArgument, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := status.Error(tt.code, "test error")
			got := isConnectionError(err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// ======================== triggerCrashRecovery tests ======================== //

// newCrashTestController builds a minimal controller suitable for
// triggerCrashRecovery tests. It uses a recording emitter so we don't need Wails.
func newCrashTestController() *controller {
	ctrl := &controller{
		logger:  logging.NewNop(),
		emitter: NoopEmitter{},
		schemas: resourcecatalog.NewCatalog(resourcecatalog.DefaultPolicy()),
	}
	ctrl.generations = generations{
		logger:          ctrl.logger,
		boundary:        nil,
		failedCalls:     ctrl,
		onProcessLost:   func(pluginID string) { ctrl.PluginGone(pluginID, false) },
		onCrashCallback: nil,
		pluginsMu:       sync.RWMutex{},
		plugins:         make(map[string]*pluginState),
	}
	return ctrl
}

// addPluginState is a test helper that sets up a pluginState entry for crash tests.
func addPluginState(ctrl *controller, pluginID string) {
	_, cancel := context.WithCancel(context.Background())
	ctrl.plugins[pluginID] = &pluginState{
		cancel: cancel,
	}
}

func TestTriggerCrashRecovery_CallbackInvoked(t *testing.T) {
	ctrl := newCrashTestController()
	addPluginState(ctrl, "plugin-a")

	var called atomic.Int32
	ctrl.onCrashCallback = func(pluginID string, _ plugintypes.PluginBackend) {
		called.Add(1)
		assert.Equal(t, "plugin-a", pluginID)
	}

	ctrl.triggerCrashRecovery("plugin-a", ctrl.plugins["plugin-a"], errors.New("connection lost"), "watch")

	// The callback is invoked in a goroutine (go c.onCrashCallback(pluginID)),
	// so give it a moment to execute.
	assert.Eventually(t, func() bool {
		return called.Load() == 1
	}, 2*1e9, 10*1e6, "callback should have been invoked once")
}

func TestTriggerCrashRecovery_OnceSemantics(t *testing.T) {
	ctrl := newCrashTestController()
	addPluginState(ctrl, "plugin-a")

	var callCount atomic.Int32
	ctrl.onCrashCallback = func(string, plugintypes.PluginBackend) {
		callCount.Add(1)
	}

	// Trigger crash recovery three times for the same plugin.
	for range 3 {
		ctrl.triggerCrashRecovery("plugin-a", ctrl.plugins["plugin-a"], errors.New("crash"), "watch")
	}

	// Wait until the single allowed callback has a chance to run.
	assert.Eventually(t, func() bool {
		return callCount.Load() >= 1
	}, 2*1e9, 10*1e6, "callback should have been invoked at least once")

	// Verify it was invoked exactly once despite three triggers.
	assert.Equal(t, int32(1), callCount.Load(),
		"callback must be invoked exactly once per sync.Once")
}

// failingWatch is a provider whose watch of its connections fails at once.
type failingWatch struct{ resource.ConnectionBrowser }

func (failingWatch) WatchConnections(context.Context, chan<- []types.Connection) error {
	return errors.New("connection lost")
}

// A report is of the process whose stream failed, not of the one the plugin runs when the failure is seen.
func TestACrashReportNamesTheProcessThatFailed(t *testing.T) {
	ctrl := newCrashTestController()
	backend := func() plugintypes.PluginBackend {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{})
	}
	failed := &pluginState{backend: backend()}
	ctrl.plugins["plugin-a"] = &pluginState{backend: backend()}
	reported := make(chan plugintypes.PluginBackend, 1)
	ctrl.onCrashCallback = func(_ string, backend plugintypes.PluginBackend) { reported <- backend }

	ctrl.listenForConnectionEvents(context.Background(), "plugin-a", failingWatch{}, failed)

	assert.Same(t, failed.backend, <-reported)
}

// What ran on a process that is lost is noted before the loss is reported, and as no death: the manager tells the death itself.
func TestALostProcessIsNotedOnceBeforeItIsReported(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	running := func() *pluginState {
		ctx, cancel := context.WithCancel(t.Context())
		return &pluginState{ctx: ctx, cancel: cancel, provider: &mockProvider{}, borrowableStarts: map[string]uint64{"started": 0}}
	}
	old, current := running(), running()
	ctrl.plugins["plugin-a"] = current
	ctrl.connections["plugin-a"] = []types.Connection{{ID: "started"}, {ID: "stopped"}}
	reported := make(chan *comeback, 1)
	ctrl.SetCrashCallback(func(pluginID string, _ plugintypes.PluginBackend) {
		ctrl.comebacks.mu.Lock()
		defer ctrl.comebacks.mu.Unlock()
		reported <- ctrl.comebacks.plugins[pluginID]
	})

	ctrl.triggerCrashRecovery("plugin-a", old, errors.New("connection lost"), "watch")
	require.Nil(t, <-reported, "the process that runs now is not lost with an old one")

	ctrl.triggerCrashRecovery("plugin-a", current, errors.New("connection lost"), "watch")
	noted := <-reported
	require.NotNil(t, noted, "the loss is noted before it is reported")
	// Only the connection that was started is noted. false: no window reads it.
	assert.Equal(t, map[string]bool{"started": false}, noted.on)
	assert.Zero(t, noted.deaths, "the manager counts the death")

	delete(noted.on, "started")
	ctrl.triggerCrashRecovery("plugin-a", current, errors.New("connection lost"), "rpc")
	assert.Empty(t, noted.on, "a second listener that sees the same loss notes nothing")
}

func TestTriggerCrashRecovery_NilCallback_NoPanic(t *testing.T) {
	ctrl := newCrashTestController()
	addPluginState(ctrl, "plugin-a")
	ctrl.onCrashCallback = nil

	// Must not panic.
	assert.NotPanics(t, func() {
		ctrl.triggerCrashRecovery("plugin-a", ctrl.plugins["plugin-a"], errors.New("crash"), "watch")
	})
}

func TestTriggerCrashRecovery_MissingPluginState_NoPanic(t *testing.T) {
	ctrl := newCrashTestController()
	// No plugin state for "unknown-plugin".
	ctrl.onCrashCallback = func(string, plugintypes.PluginBackend) {
		t.Fatal("callback should not be invoked when there is no plugin state")
	}

	assert.NotPanics(t, func() {
		ctrl.triggerCrashRecovery("unknown-plugin", nil, errors.New("crash"), "watch")
	})
}

func TestTriggerCrashRecovery_IndependentPlugins(t *testing.T) {
	ctrl := newCrashTestController()
	addPluginState(ctrl, "plugin-a")
	addPluginState(ctrl, "plugin-b")

	var countA, countB atomic.Int32
	ctrl.onCrashCallback = func(pluginID string, _ plugintypes.PluginBackend) {
		switch pluginID {
		case "plugin-a":
			countA.Add(1)
		case "plugin-b":
			countB.Add(1)
		}
	}

	// Crash plugin A.
	ctrl.triggerCrashRecovery("plugin-a", ctrl.plugins["plugin-a"], errors.New("crash"), "watch")

	assert.Eventually(t, func() bool {
		return countA.Load() == 1
	}, 2*1e9, 10*1e6, "plugin-a callback should fire")

	// Crash plugin B -- it should still fire even though A already crashed.
	ctrl.triggerCrashRecovery("plugin-b", ctrl.plugins["plugin-b"], errors.New("crash"), "connection")

	assert.Eventually(t, func() bool {
		return countB.Load() == 1
	}, 2*1e9, 10*1e6, "plugin-b callback should fire independently")

	// Trigger A again -- should NOT fire a second time.
	ctrl.triggerCrashRecovery("plugin-a", ctrl.plugins["plugin-a"], errors.New("crash again"), "watch")

	// Small sleep-equivalent: use Eventually to confirm no extra call.
	assert.Never(t, func() bool {
		return countA.Load() > 1
	}, 200*1e6, 50*1e6, "plugin-a callback must not fire a second time")

	assert.Equal(t, int32(1), countA.Load())
	assert.Equal(t, int32(1), countB.Load())
}

func TestIsConnectionError_ResourceOperationError(t *testing.T) {
	// A ResourceOperationError means the plugin responded — not a crash.
	roe := &resource.ResourceOperationError{
		Code:        "CONNECTION_ERROR",
		Title:       "Connection error",
		Message:     "dial tcp 127.0.0.1:51501: connect: connection refused",
		Suggestions: []string{"Check that the cluster is running"},
	}
	assert.False(t, isConnectionError(roe),
		"ResourceOperationError should NOT be treated as a plugin crash")
}

func TestIsConnectionError_WrappedResourceOperationError(t *testing.T) {
	// Even when wrapped with fmt.Errorf, the guard should still work.
	roe := &resource.ResourceOperationError{
		Code:    "CONNECTION_ERROR",
		Title:   "Connection error",
		Message: "connection refused",
	}
	wrapped := errors.Join(errors.New("rpc failed"), roe)
	assert.False(t, isConnectionError(wrapped),
		"wrapped ResourceOperationError should NOT be treated as a plugin crash")
}

// ======================== SetCrashCallback test ======================== //

func TestSetCrashCallback(t *testing.T) {
	ctrl := newCrashTestController()

	assert.Nil(t, ctrl.onCrashCallback, "callback should initially be nil")

	var invoked bool
	ctrl.SetCrashCallback(func(string, plugintypes.PluginBackend) {
		invoked = true
	})

	assert.NotNil(t, ctrl.onCrashCallback, "callback should be set after SetCrashCallback")

	// Invoke to verify it's wired correctly.
	ctrl.onCrashCallback("test", nil)
	assert.True(t, invoked)
}

func TestFiniteRawTransportFailureTriggersCrashRecovery(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var crashes atomic.Int32
	ctrl.onCrashCallback = func(pluginID string, _ plugintypes.PluginBackend) {
		assert.Equal(t, "transport", pluginID)
		crashes.Add(1)
	}
	registerMockPlugin(ctrl, "transport", &mockProvider{
		CatalogFunc: lifecycleTestCatalog("native-object"),
		GetFunc: func(context.Context, resource.GetRequest) (resource.Record, error) {
			return resource.Record{}, status.Error(codes.Unavailable, "native transport disconnected")
		},
	})
	request := admittedGetRequest(t, ctrl, "transport", "explicit", "native-object", "opaque")
	_, err := ctrl.Get(testInvocationContext(), "transport", request)
	assert.Error(t, err)
	assert.Eventually(t, func() bool { return crashes.Load() == 1 }, 2*time.Second, time.Millisecond)
}

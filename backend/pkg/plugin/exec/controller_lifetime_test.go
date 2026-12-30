package exec

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdkexec "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
)

func TestDirectStopDrainsSDKExecWorkerWithoutApplicationCancellation(t *testing.T) {
	manager := sdkexec.NewManager(sdkexec.ManagerConfig{Logger: logging.NewNop()})
	backend, err := plugintypes.ComposeNativeBackend(plugintypes.NativeProviders{Exec: manager})
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewController(logging.NewNop(), nil, nil).(*controller)
	ctrl.ctx = context.Background()
	ctrl.OnPluginInit("native", config.PluginMeta{})
	if err := ctrl.OnPluginStart("native", config.PluginMeta{}, backend); err != nil {
		t.Fatal(err)
	}
	ctrl.mu.RLock()
	done := ctrl.streams["native"].done
	ctrl.mu.RUnlock()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = ctrl.OnPluginShutdown("native", config.PluginMeta{})
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("native exec worker survived provider shutdown")
	}
	select {
	case <-done:
	default:
		t.Fatal("native exec stop returned before forwarding worker drained")
	}
}

func TestNativeExecStopDrainsBlockedOutputForwarder(t *testing.T) {
	provider := &queuedExecProvider{output: make(chan sdkexec.StreamOutput)}
	backend, err := plugintypes.ComposeNativeBackend(plugintypes.NativeProviders{Exec: provider})
	require.NoError(t, err)
	ctrl := NewController(logging.NewNop(), nil, nil).(*controller)
	ctrl.ctx = context.Background()
	ctrl.OnPluginInit("native", config.PluginMeta{})
	require.NoError(t, ctrl.OnPluginStart("native", config.PluginMeta{}, backend))
	// No mux receiver exists. After this handoff the worker must either be
	// entering or blocked in its output send when stop cancels the stream.
	sendExecTestOutput(t, provider.output, sdkexec.StreamOutput{SessionID: "blocked", Data: []byte("pending")})
	ctrl.mu.RLock()
	done := ctrl.streams["native"].done
	ctrl.mu.RUnlock()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = ctrl.OnPluginStop("native", config.PluginMeta{})
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("native exec stop blocked on queued output")
	}
	select {
	case <-done:
	default:
		t.Fatal("native exec stop returned before forwarding worker drained")
	}
}

type queuedExecProvider struct {
	sdkexec.Provider
	output chan sdkexec.StreamOutput
}

func (*queuedExecProvider) GetSupportedResources(*sdktypes.PluginContext) []sdkexec.Handler {
	return nil
}

func (p *queuedExecProvider) Stream(context.Context, chan sdkexec.StreamInput) (chan sdkexec.StreamOutput, error) {
	return p.output, nil
}

func (*queuedExecProvider) Close() {}

func sendExecTestOutput(t *testing.T, output chan sdkexec.StreamOutput, frame sdkexec.StreamOutput) {
	t.Helper()
	select {
	case output <- frame:
	case <-time.After(5 * time.Second):
		t.Fatal("native output forwarder did not receive frame")
	}
}

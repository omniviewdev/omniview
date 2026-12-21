package types

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	goplugin "github.com/hashicorp/go-plugin"
	"github.com/omniviewdev/omniview/internal/devsession"
	grpccodes "google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	lc "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
	lifecyclepb "github.com/omniviewdev/plugin-sdk/proto/v1/lifecycle"
	settingspb "github.com/omniviewdev/plugin-sdk/proto/v1/settings"
)

// rpcTimeout bounds each lifecycle and probe RPC made to an external plugin.
const rpcTimeout = 5 * time.Second

// ExternalBackend wraps a go-plugin Client and ClientProtocol pair.
// All go-plugin concrete types are confined to this file.
type ExternalBackend struct {
	pluginClient    *goplugin.Client
	rpcClient       goplugin.ClientProtocol
	processCleanup  func()
	cleanupOnce     sync.Once
	observation     devsession.ProcessObservation
	observationErr  error
	healthSupported atomic.Bool
}

// NewExternalBackend creates a new ExternalBackend wrapping go-plugin types.
func NewExternalBackend(pluginClient *goplugin.Client, rpcClient goplugin.ClientProtocol) *ExternalBackend {
	backend := &ExternalBackend{
		pluginClient: pluginClient,
		rpcClient:    rpcClient,
	}
	backend.observationErr = fmt.Errorf("Plugin process identity unavailable")
	if pluginClient != nil {
		if config := pluginClient.ReattachConfig(); config != nil && config.Pid > 0 {
			backend.observation, backend.observationErr = devsession.ObserveProcess(config.Pid)
		}
	}
	return backend
}

// ProcessObservation returns the immutable post-handshake diagnostic identity.
// Observation failure never prevents the plugin from loading.
func (b *ExternalBackend) ProcessObservation() (devsession.ProcessObservation, error) {
	return b.observation, b.observationErr
}

// ProcessExited checks liveness without invoking lifecycle cleanup.
func (b *ExternalBackend) ProcessExited() bool {
	return b.pluginClient == nil || b.pluginClient.Exited()
}

// SetProcessCleanup transfers a verified executable snapshot to this process's
// lifecycle. Configure once before publishing the backend to other goroutines.
func (b *ExternalBackend) SetProcessCleanup(cleanup func()) {
	b.processCleanup = cleanup
}

func (b *ExternalBackend) cleanupProcess() {
	b.cleanupOnce.Do(func() {
		if b.processCleanup != nil {
			b.processCleanup()
		}
	})
}

// Dispense returns a capability client by name.
func (b *ExternalBackend) Dispense(name string) (interface{}, error) {
	return b.rpcClient.Dispense(name)
}

// Healthy reports the current probe result without advancing recovery policy.
func (b *ExternalBackend) Healthy() bool {
	healthy, _ := b.ProbeHealth()
	return healthy
}

// ProbeHealth distinguishes a failed RPC from an explicit non-serving response
// or process exit. Only legacy plugins without HealthCheck use process liveness.
func (b *ExternalBackend) ProbeHealth() (bool, error) {
	if b.ProcessExited() {
		return false, nil
	}
	raw, err := b.rpcClient.Dispense("lifecycle")
	client, ok := raw.(*lc.Client)
	if err != nil || !ok {
		if !b.healthSupported.Load() {
			return !b.ProcessExited(), nil
		}
		if err == nil {
			err = fmt.Errorf("unexpected lifecycle client %T", raw)
		}
		return false, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), rpcTimeout)
	defer cancel()
	resp, err := client.HealthCheck(ctx)
	if err != nil {
		if grpcstatus.Code(err) == grpccodes.Unimplemented && !b.healthSupported.Load() {
			return !b.ProcessExited(), nil
		}
		return false, err
	}
	b.healthSupported.Store(true)
	return resp.GetStatus() == lifecyclepb.ServingStatus_SERVING_STATUS_SERVING, nil
}

// Stop gracefully closes the RPC connection.
func (b *ExternalBackend) Stop() error {
	return b.rpcClient.Close()
}

// Kill forcefully terminates the plugin process.
func (b *ExternalBackend) Kill() {
	b.pluginClient.Kill()
	// go-plugin v1.7 Kill waits for the runner and client goroutines to exit;
	// an RPC Close alone does not prove Windows released the executable.
	b.cleanupProcess()
}

// Exited returns true if the plugin process has exited.
func (b *ExternalBackend) Exited() bool {
	exited := b.pluginClient.Exited()
	if exited {
		b.cleanupProcess()
	}
	return exited
}

// DetectCapabilities uses lifecycle discovery or probes the optional settings service.
func (b *ExternalBackend) DetectCapabilities() ([]string, error) {
	caps, err := b.detectViaLifecycle()
	if err == nil {
		return caps, nil
	}
	return b.probeSettings()
}

func (b *ExternalBackend) detectViaLifecycle() ([]string, error) {
	raw, err := b.rpcClient.Dispense("lifecycle")
	if err != nil {
		return nil, fmt.Errorf("failed to dispense lifecycle client: %w", err)
	}

	lcClient, ok := raw.(*lc.Client)
	if !ok {
		return nil, fmt.Errorf("dispensed lifecycle client has wrong type: %T", raw)
	}

	ctx, cancel := context.WithTimeout(context.Background(), rpcTimeout)
	defer cancel()

	resp, err := lcClient.GetCapabilities(ctx)
	if err != nil {
		return nil, fmt.Errorf("GetCapabilities RPC failed: %w", err)
	}

	return resp.GetCapabilities(), nil
}

func (b *ExternalBackend) probeSettings() ([]string, error) {
	grpcClient, ok := b.rpcClient.(*goplugin.GRPCClient)
	if !ok {
		return nil, fmt.Errorf("expected *plugin.GRPCClient for probing, got %T", b.rpcClient)
	}
	ctx, cancel := context.WithTimeout(context.Background(), rpcTimeout)
	defer cancel()
	err := grpcClient.Conn.Invoke(ctx, settingspb.SettingsPlugin_ListSettings_FullMethodName, &emptypb.Empty{}, &emptypb.Empty{})
	if grpcstatus.Code(err) == grpccodes.Unimplemented {
		return nil, nil
	}
	return []string{"settings"}, nil
}

// NegotiatedVersion returns the SDK protocol version negotiated via go-plugin.
func (b *ExternalBackend) NegotiatedVersion() int {
	return b.pluginClient.NegotiatedVersion()
}

// ReattachConfig exposes the plugin process PID for the PID tracker.
func (b *ExternalBackend) ReattachConfig() *goplugin.ReattachConfig {
	return b.pluginClient.ReattachConfig()
}

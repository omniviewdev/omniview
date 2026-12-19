package plugin

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	lc "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
	lifecyclepb "github.com/omniviewdev/plugin-sdk/proto/v1/lifecycle"
)

type diagnosticsRPCClient struct {
	lifecyclepb.PluginLifecycleClient
	reply *lifecyclepb.GetDiagnosticsResponse
	err   error
	max   uint32
}

func (c *diagnosticsRPCClient) GetDiagnostics(_ context.Context, in *lifecyclepb.GetDiagnosticsRequest, _ ...grpc.CallOption) (*lifecyclepb.GetDiagnosticsResponse, error) {
	c.max = in.GetMaxSchemaVersion()
	return c.reply, c.err
}

func TestDiagnosticsTargetsOnlyRunningBackendsAndPullThroughLifecycle(t *testing.T) {
	rpc := &diagnosticsRPCClient{reply: &lifecyclepb.GetDiagnosticsResponse{SchemaVersion: 1, PluginId: "ok"}}
	running := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"lifecycle": lc.NewClient(rpc)}})
	builtin := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{})
	pm := &pluginManager{records: map[string]*plugintypes.PluginRecord{
		"ok":      {ID: "ok", Phase: lifecycle.PhaseRunning, Backend: running},
		"loading": {ID: "loading", Phase: lifecycle.PhaseStarting, Backend: running},
		"builtin": {ID: "builtin", Phase: lifecycle.PhaseRunning, Backend: builtin},
		"none":    {ID: "none", Phase: lifecycle.PhaseRunning},
	}}
	targets := map[string]func(context.Context) (*lifecyclepb.GetDiagnosticsResponse, error){}
	for _, target := range pm.DiagnosticsTargets() {
		require.Same(t, pm.records[target.PluginID].Backend, target.Generation)
		targets[target.PluginID] = target.Fetch
	}
	require.Len(t, targets, 2)
	reply, err := targets["ok"](context.Background())
	require.NoError(t, err)
	require.Equal(t, "ok", reply.GetPluginId())
	require.EqualValues(t, 1, rpc.max)
	_, err = targets["builtin"](context.Background())
	require.Equal(t, codes.Unimplemented, status.Code(err))
}

type literalsRPCClient struct {
	lifecyclepb.PluginLifecycleClient
	values []string
	err    error
	block  bool
}

func (c *literalsRPCClient) GetSensitiveLiterals(ctx context.Context, _ *lifecyclepb.GetSensitiveLiteralsRequest, _ ...grpc.CallOption) (*lifecyclepb.GetSensitiveLiteralsResponse, error) {
	if c.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if c.err != nil {
		return nil, c.err
	}
	resp := &lifecyclepb.GetSensitiveLiteralsResponse{}
	for _, v := range c.values {
		resp.Literals = append(resp.Literals, &lifecyclepb.SensitiveLiteral{Kind: lifecyclepb.SensitiveLiteralKind_SENSITIVE_LITERAL_KIND_SERVER, Value: v})
	}
	return resp, nil
}

func literalsRecord(id string, rpc lifecyclepb.PluginLifecycleClient, phase lifecycle.PluginPhase) *plugintypes.PluginRecord {
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"lifecycle": lc.NewClient(rpc)}})
	return &plugintypes.PluginRecord{ID: id, Phase: phase, Backend: backend}
}

func TestSensitiveLiteralsMergesDedupsAndToleratesFailures(t *testing.T) {
	pm := &pluginManager{records: map[string]*plugintypes.PluginRecord{
		"a":       literalsRecord("a", &literalsRPCClient{values: []string{"prod-ctx", "10.0.0.7", ""}}, lifecycle.PhaseRunning),
		"b":       literalsRecord("b", &literalsRPCClient{values: []string{"10.0.0.7", "team-ns"}}, lifecycle.PhaseRunning),
		"old":     literalsRecord("old", &literalsRPCClient{err: status.Error(codes.Unimplemented, "no")}, lifecycle.PhaseRunning),
		"broken":  literalsRecord("broken", &literalsRPCClient{err: status.Error(codes.Internal, "boom")}, lifecycle.PhaseRunning),
		"slow":    literalsRecord("slow", &literalsRPCClient{block: true}, lifecycle.PhaseRunning),
		"loading": literalsRecord("loading", &literalsRPCClient{values: []string{"not-asked"}}, lifecycle.PhaseStarting),
		"none":    {ID: "none", Phase: lifecycle.PhaseRunning},
	}}
	start := time.Now()
	got := pm.SensitiveLiterals(context.Background())
	require.Equal(t, []string{"10.0.0.7", "prod-ctx", "team-ns"}, got)
	require.Less(t, time.Since(start), 3*time.Second)
}

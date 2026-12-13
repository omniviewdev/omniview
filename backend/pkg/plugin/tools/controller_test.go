package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
	toolspb "github.com/omniviewdev/plugin-sdk/proto/v1/tools"
)

type fakeProvider struct {
	descriptors []sdkaction.Descriptor
	listErr     error
	listStarted chan struct{}
	listRelease chan struct{}
	callHook    func(*sdktypes.PluginContext, sdktools.CallInput)
}

func (f *fakeProvider) ListTools(*sdktypes.PluginContext) ([]sdkaction.Descriptor, error) {
	if f.listStarted != nil {
		close(f.listStarted)
		<-f.listRelease
	}
	return f.descriptors, f.listErr
}

func (f *fakeProvider) CallTool(ctx *sdktypes.PluginContext, input sdktools.CallInput) (*sdktools.Result, error) {
	if f.callHook != nil {
		f.callHook(ctx, input)
	}
	return sdktools.TextResult("ok"), nil
}

type fakeBackend struct {
	provider Provider
	version  int
}

func (b *fakeBackend) Dispense(name string) (interface{}, error) {
	if name != "tools" {
		return nil, errors.New("unexpected capability " + name)
	}
	return b.provider, nil
}
func (b *fakeBackend) Healthy() bool          { return true }
func (b *fakeBackend) Stop() error            { return nil }
func (b *fakeBackend) Kill()                  {}
func (b *fakeBackend) Exited() bool           { return false }
func (b *fakeBackend) NegotiatedVersion() int { return b.version }

func TestControllerCachesToolsAndNotifies(t *testing.T) {
	ctrl := NewController(logging.NewNop(), nil)
	changes := 0
	ctrl.OnChange(func() { changes++ })

	provider := &fakeProvider{descriptors: []sdkaction.Descriptor{{
		ID: "ping", Label: "Ping", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
		ParamsSchema: sdkaction.Schema{AdditionalProperties: new(false)}.Ptr(),
	}}}
	meta := config.PluginMeta{ID: "alpha", Name: "Alpha"}
	require.NoError(t, ctrl.OnPluginStart("alpha", meta, &fakeBackend{provider: provider, version: 1}))

	all := ctrl.ListAll()
	require.Len(t, all, 1)
	require.Equal(t, "Alpha", all["alpha"].Meta.Name)
	require.Equal(t, "ping", all["alpha"].Tools[0].ID)
	require.True(t, ctrl.HasPlugin("alpha"))
	require.Equal(t, 1, changes)

	require.NoError(t, ctrl.OnPluginStop("alpha", meta))
	require.Empty(t, ctrl.ListAll())
	require.False(t, ctrl.HasPlugin("alpha"))
	require.Equal(t, 2, changes)

	// Stopping an unknown plugin does not notify.
	require.NoError(t, ctrl.OnPluginShutdown("alpha", meta))
	require.Equal(t, 2, changes)
}

func TestControllerRejectsInvalidToolCatalog(t *testing.T) {
	valid := sdkaction.Descriptor{
		ID: "ping", Label: "Ping", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
		ParamsSchema: sdkaction.Schema{AdditionalProperties: new(false)}.Ptr(),
	}
	missingEffect := valid
	missingEffect.Effect = ""
	missingSchema := valid
	missingSchema.ParamsSchema = nil
	for _, tc := range []struct {
		name        string
		descriptors []sdkaction.Descriptor
		wantLimit   bool
	}{
		{name: "missing effect", descriptors: []sdkaction.Descriptor{missingEffect}},
		{name: "missing tool schema", descriptors: []sdkaction.Descriptor{missingSchema}},
		{name: "duplicate ID", descriptors: []sdkaction.Descriptor{valid, valid}},
		// Report the count limit before inspecting the intentionally invalid entries.
		{name: "over count limit", descriptors: make([]sdkaction.Descriptor, toolspb.MaxCatalogDescriptors+1), wantLimit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := NewController(logging.NewNop(), nil)
			meta := config.PluginMeta{ID: "alpha"}
			backend := &fakeBackend{provider: &fakeProvider{descriptors: tc.descriptors}, version: 1}
			err := ctrl.OnPluginStart("alpha", meta, backend)
			require.Error(t, err)
			if tc.wantLimit {
				require.ErrorIs(t, err, sdkaction.ErrLimit)
			}
			require.Empty(t, ctrl.ListAll())
		})
	}
}

func TestControllerStartFailsOnListError(t *testing.T) {
	ctrl := NewController(logging.NewNop(), nil)
	provider := &fakeProvider{listErr: errors.New("boom")}
	err := ctrl.OnPluginStart("alpha", config.PluginMeta{ID: "alpha"}, &fakeBackend{provider: provider, version: 1})
	require.ErrorContains(t, err, "boom")
	require.False(t, ctrl.HasPlugin("alpha"))
}

func TestControllerDoesNotConfusePluginProtocolWithToolsContract(t *testing.T) {
	ctrl := NewController(logging.NewNop(), nil)
	require.NoError(t, ctrl.OnPluginStart("alpha", config.PluginMeta{ID: "alpha"}, &fakeBackend{provider: &fakeProvider{}, version: 2}))
}

func TestControllerRejectsUnknownPlugin(t *testing.T) {
	ctrl := NewController(logging.NewNop(), nil)
	_, err := ctrl.CallTool(context.Background(), "missing", nil, "ping", nil)
	require.ErrorContains(t, err, "missing")
}

func TestBorrowedToolUsesTokenAndIDOnlyConnection(t *testing.T) {
	ctrl := NewController(logging.NewNop(), nil)
	token := []byte("01234567890123456789012345678901")
	released := false
	ctrl.(interface {
		SetDelegator(func(context.Context, string, sdkaction.Descriptor, string) ([]byte, func(), error))
	}).SetDelegator(func(_ context.Context, consumer string, descriptor sdkaction.Descriptor, id string) ([]byte, func(), error) {
		require.Equal(t, "flux", consumer)
		require.Equal(t, "kubernetes", descriptor.ConnectionOwner)
		require.Equal(t, "cluster", id)
		return token, func() { released = true }, nil
	})
	descriptor := sdkaction.Descriptor{
		ID: "status", Label: "Status", Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead,
		ConnectionOwner: "kubernetes", ParamsSchema: sdkaction.Schema{AdditionalProperties: new(false)}.Ptr(),
	}
	digest, err := sdkaction.DescriptorDigest(descriptor)
	require.NoError(t, err)
	provider := &fakeProvider{descriptors: []sdkaction.Descriptor{descriptor}, callHook: func(ctx *sdktypes.PluginContext, input sdktools.CallInput) {
		require.Equal(t, digest, input.ExpectedDescriptorDigest)
		require.Equal(t, token, input.DelegationToken)
		require.Equal(t, "cluster", ctx.Connection.ID)
		require.Empty(t, ctx.Connection.Data)
		require.Empty(t, ctx.Connection.Name)
	}}
	meta := config.PluginMeta{ID: "flux", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{
		Plugin: "kubernetes", Operations: []string{"catalog"}, ResourceTypes: []string{"flux/*"},
	}}}}
	require.NoError(t, ctrl.OnPluginStart("flux", meta, &fakeBackend{provider: provider}))
	_, err = ctrl.CallTool(context.Background(), "flux", &sdktypes.Connection{
		ID: "cluster", Name: "private", Data: map[string]any{"credential": "sentinel"},
	}, "status", []byte(`{}`))
	require.NoError(t, err)
	require.True(t, released)
}

func TestControllerFencesCachedToolDescriptor(t *testing.T) {
	ctrl := NewController(logging.NewNop(), nil)
	descriptor := sdkaction.Descriptor{
		ID: "ping", Label: "Ping", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
		ParamsSchema: sdkaction.Schema{AdditionalProperties: new(false)}.Ptr(),
	}
	digest, err := sdkaction.DescriptorDigest(descriptor)
	require.NoError(t, err)
	previous := descriptor
	previous.Label = "Previous label"
	staleDigest, err := sdkaction.DescriptorDigest(previous)
	require.NoError(t, err)
	calls := 0
	provider := &fakeProvider{
		descriptors: []sdkaction.Descriptor{descriptor},
		callHook: func(_ *sdktypes.PluginContext, input sdktools.CallInput) {
			calls++
			require.Equal(t, digest, input.ExpectedDescriptorDigest)
		},
	}
	meta := config.PluginMeta{ID: "alpha"}
	require.NoError(t, ctrl.OnPluginStart("alpha", meta, &fakeBackend{provider: provider, version: 1}))

	// Neither the provider nor catalog consumers own the admitted schema.
	*provider.descriptors[0].ParamsSchema.AdditionalProperties = true
	*ctrl.ListAll()["alpha"].Tools[0].ParamsSchema.AdditionalProperties = true
	ctx := context.Background()
	reply, err := ctrl.CallTool(WithDescriptorDigest(ctx, staleDigest), "alpha", nil, "ping", []byte(`{}`))
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	require.False(t, reply.Dispatched)
	approved := WithDescriptorDigest(ctx, digest)
	reply, err = ctrl.CallTool(approved, "alpha", nil, "ping", []byte(`{"extra":"private argument"}`))
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
	require.NotContains(t, err.Error(), "private argument")
	require.False(t, reply.Dispatched)
	require.Zero(t, calls)

	reply, err = ctrl.CallTool(approved, "alpha", nil, "ping", []byte(`{}`))
	require.NoError(t, err)
	require.True(t, reply.Dispatched)
	require.Equal(t, 1, calls)
}

func TestControllerDoesNotDispatchToolExcludedFromAgents(t *testing.T) {
	ctrl := NewController(logging.NewNop(), nil)
	provider := &fakeProvider{descriptors: []sdkaction.Descriptor{{
		ID: "secret", Label: "Read secret", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
		ParamsSchema: sdkaction.Schema{AdditionalProperties: new(false)}.Ptr(),
		Presentation: &sdkaction.Presentation{Agent: new(false)},
	}}, callHook: func(*sdktypes.PluginContext, sdktools.CallInput) {
		t.Fatal("agent-excluded tool reached the provider")
	}}
	require.NoError(t, ctrl.OnPluginStart("alpha", config.PluginMeta{ID: "alpha"}, &fakeBackend{provider: provider, version: 1}))
	_, err := ctrl.CallTool(context.Background(), "alpha", nil, "secret", []byte(`{}`))
	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
}

func TestFailedReplacementRetiresOldTools(t *testing.T) {
	ctrl := NewController(logging.NewNop(), nil)
	meta := config.PluginMeta{ID: "alpha"}
	require.NoError(t, ctrl.OnPluginStart("alpha", meta, &fakeBackend{provider: &fakeProvider{}, version: 1}))
	old := ctrl.ListAll()["alpha"].Generation
	require.NotZero(t, old)
	require.Error(t, ctrl.OnPluginStart("alpha", meta, &fakeBackend{
		provider: &fakeProvider{listErr: errors.New("failed replacement")}, version: 1,
	}))
	require.Empty(t, ctrl.ListAll())
	_, err := ctrl.CallTool(WithGeneration(context.Background(), old), "alpha", nil, "ping", nil)
	require.Error(t, err)
}

func TestDispatchRejectsReplacedGeneration(t *testing.T) {
	ctrl := NewController(logging.NewNop(), nil)
	meta := config.PluginMeta{ID: "alpha"}
	backend := &fakeBackend{provider: &fakeProvider{}, version: 1}
	require.NoError(t, ctrl.OnPluginStart("alpha", meta, backend))
	old := ctrl.ListAll()["alpha"].Generation
	require.NoError(t, ctrl.OnPluginStart("alpha", meta, backend))
	require.NotEqual(t, old, ctrl.ListAll()["alpha"].Generation)
	reply, err := ctrl.CallTool(WithGeneration(context.Background(), old), "alpha", nil, "ping", nil)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, reply.Dispatched)
}

func TestCancellationReportsWhetherCustomToolReachedProvider(t *testing.T) {
	for _, phase := range []string{"before admission", "during admission", "after provider entry"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(invocation.HostContext(t.Context()))
			defer cancel()
			boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error {
				if phase == "during admission" {
					cancel()
				}
				return nil
			}))
			ctrl := NewController(logging.NewNop(), boundary)
			calls := 0
			provider := &fakeProvider{
				descriptors: []sdkaction.Descriptor{{
					ID: "change", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectWrite,
					ParamsSchema: sdkaction.Schema{AdditionalProperties: new(false)}.Ptr(),
				}},
				callHook: func(*sdktypes.PluginContext, sdktools.CallInput) {
					calls++
					cancel()
				},
			}
			require.NoError(t, ctrl.OnPluginStart("alpha", config.PluginMeta{}, &fakeBackend{provider: provider}))
			if phase == "before admission" {
				cancel()
			}

			reply, err := ctrl.CallTool(ctx, "alpha", nil, "change", []byte(`{}`))
			require.ErrorIs(t, err, context.Canceled)
			require.Nil(t, reply.Result, "the cancelled caller must not receive the late success")
			if phase == "after provider entry" {
				require.True(t, reply.Dispatched)
				require.Equal(t, 1, calls)
			} else {
				require.False(t, reply.Dispatched)
				require.Zero(t, calls)
			}
		})
	}
}

func TestToolExecutionUsesEarlierDeadline(t *testing.T) {
	for _, tc := range []struct {
		name     string
		declared uint32
		parent   time.Duration
		want     time.Duration
	}{
		{name: "declared deadline", declared: 1, parent: time.Minute, want: time.Second},
		{name: "default deadline", parent: 20 * time.Minute, want: 600 * time.Second},
		{name: "earlier caller deadline", declared: 5, parent: 500 * time.Millisecond, want: 500 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl := NewController(logging.NewNop(), nil)
				provider := &fakeProvider{
					descriptors: []sdkaction.Descriptor{{
						ID: "change", Label: "Change", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectWrite,
						ParamsSchema: sdkaction.Schema{AdditionalProperties: new(false)}.Ptr(), DeadlineSeconds: tc.declared,
					}},
					callHook: func(ctx *sdktypes.PluginContext, _ sdktools.CallInput) {
						<-ctx.Context.Done()
					},
				}
				require.NoError(t, ctrl.OnPluginStart("alpha", config.PluginMeta{}, &fakeBackend{provider: provider}))

				ctx, cancel := context.WithTimeout(t.Context(), tc.parent)
				defer cancel()
				started := time.Now()
				reply, err := ctrl.CallTool(ctx, "alpha", nil, "change", []byte(`{}`))
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.Equal(t, tc.want, time.Since(started))
				require.True(t, reply.Dispatched)
				require.Nil(t, reply.Result)
			})
		})
	}
}

type failingToolRPCServer struct {
	toolspb.UnimplementedToolsPluginServer

	startup, rediscovered *toolspb.ListToolsResponse
	discoveryErr          error
	lists, calls          atomic.Int32
}

func (s *failingToolRPCServer) ListTools(context.Context, *toolspb.ListToolsRequest) (*toolspb.ListToolsResponse, error) {
	if s.lists.Add(1) == 1 {
		return s.startup, nil
	}
	return s.rediscovered, s.discoveryErr
}

func (s *failingToolRPCServer) CallTool(context.Context, *toolspb.CallToolRequest) (*toolspb.CallToolResponse, error) {
	s.calls.Add(1)
	return nil, status.Error(codes.Unavailable, "Tool discovery failed.")
}

func TestControllerPreservesSDKToolDispatchEvidence(t *testing.T) {
	descriptor := sdkaction.Descriptor{
		ID: "change", Label: "Change", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectWrite,
		ParamsSchema: sdkaction.Schema{AdditionalProperties: new(false)}.Ptr(),
	}
	catalog := func(t *testing.T, d sdkaction.Descriptor) *toolspb.ListToolsResponse {
		t.Helper()
		raw, err := json.Marshal(d)
		require.NoError(t, err)
		return &toolspb.ListToolsResponse{ContractVersion: sdktools.ContractVersion, DescriptorsJson: [][]byte{raw}}
	}

	for _, tc := range []struct {
		name         string
		discoveryErr error
		drift        bool
		code         codes.Code
		calls        int32
	}{
		{name: "rediscovery failed", discoveryErr: status.Error(codes.Unavailable, "Tool discovery failed."), code: codes.Unavailable},
		{name: "descriptor changed", drift: true, code: codes.FailedPrecondition},
		{name: "execution reply lost", code: codes.Unavailable, calls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			latest := descriptor
			if tc.drift {
				latest.Label = "Replacement"
			}
			peer := &failingToolRPCServer{
				startup: catalog(t, descriptor), rediscovered: catalog(t, latest), discoveryErr: tc.discoveryErr,
			}
			listener := bufconn.Listen(1024 * 1024)
			server := grpc.NewServer()
			toolspb.RegisterToolsPluginServer(server, peer)
			go func() { _ = server.Serve(listener) }()
			t.Cleanup(server.Stop)
			conn, err := grpc.NewClient("passthrough:///tools-dispatch",
				grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
				grpc.WithTransportCredentials(insecure.NewCredentials()),
			)
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })
			client, err := (&sdktools.Plugin{}).GRPCClient(t.Context(), nil, conn)
			require.NoError(t, err)
			provider, ok := client.(Provider)
			require.True(t, ok)
			ctrl := NewController(logging.NewNop(), nil)
			require.NoError(t, ctrl.OnPluginStart("alpha", config.PluginMeta{}, &fakeBackend{provider: provider}))

			reply, err := ctrl.CallTool(t.Context(), "alpha", nil, "change", []byte(`{}`))
			require.Equal(t, tc.code, status.Code(err))
			require.Equal(t, tc.calls != 0, reply.Dispatched)
			require.Nil(t, reply.Result)
			require.Equal(t, tc.calls, peer.calls.Load())
		})
	}
}

func TestStopCancelsDiscoveryAndFencesLatePublication(t *testing.T) {
	ctrl := NewController(logging.NewNop(), nil)
	provider := &fakeProvider{listStarted: make(chan struct{}), listRelease: make(chan struct{})}
	defer close(provider.listRelease)
	started := make(chan error, 1)
	meta := config.PluginMeta{ID: "alpha"}
	go func() { started <- ctrl.OnPluginStart("alpha", meta, &fakeBackend{provider: provider, version: 1}) }()
	select {
	case <-provider.listStarted:
	case <-time.After(time.Second):
		t.Fatal("tool discovery did not start")
	}
	require.NoError(t, ctrl.OnPluginStop("alpha", meta))
	select {
	case err := <-started:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("stop did not cancel discovery")
	}
	require.Empty(t, ctrl.ListAll())
}

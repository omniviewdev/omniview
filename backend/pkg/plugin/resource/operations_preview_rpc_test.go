package resource

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const previewPlugin = "fixture-plugin"

type previewRPCProvider struct {
	*mockProvider
	previews atomic.Int64
	writes   atomic.Int64
	changed  atomic.Bool
}

func (p *previewRPCProvider) PreviewAction(context.Context, sdkresource.ActionRequest) (sdkaction.Preview, error) {
	p.previews.Add(1)
	return sdkaction.Preview{
		Changes: []sdkaction.Change{{Path: "/limit", Op: sdkaction.ChangeReplace, Before: "1", After: "2"}},
	}, nil
}

type previewRPCFixture struct {
	ctrl     *controller
	wire     *actionBaselineWire
	provider *previewRPCProvider
	request  sdkresource.ActionRequest
}

// Use the same counting interceptors and bufconn transport as BenchmarkInvokePrepared.
// Discovery warms this caller's observation before we count the cost of a preview.
func newPreviewRPCFixture(ctx context.Context, tb testing.TB, trait, declared bool) previewRPCFixture {
	tb.Helper()
	const typ = "fixture-type"
	catalog := canonicalTestCatalog(previewPlugin, typ)
	descriptor := actionBaselineDescriptor("adjust", false, sdkaction.EffectWrite)
	if declared {
		descriptor.Preview = sdkaction.PreviewDryRun
	}
	p := &previewRPCProvider{mockProvider: &mockProvider{}}
	p.CatalogFunc = func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) { return catalog, nil }
	p.GetActionsFunc = func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
		d := descriptor
		if p.changed.Load() {
			d.Label = "Changed after discovery"
		}
		return []sdkaction.Descriptor{d}, nil
	}
	p.ActionFunc = func(context.Context, sdkresource.ActionRequest) (sdkresource.Value, error) {
		p.writes.Add(1)
		return actionBaselineResult(), nil
	}
	var server sdkresource.Provider = p.mockProvider
	if trait {
		server = p
	}
	wire := &actionBaselineWire{}
	client := setupGRPCProviderWith(tb, server, grpc.UnaryInterceptor(wire.unary), grpc.StreamInterceptor(wire.stream))
	ctrl, _ := newTestControllerWithEmitter(tb)
	registerMockPlugin(ctrl, previewPlugin, client)
	route := sdkresource.AccessRoute{Connection: "fixture-connection"}
	target, err := ctrl.ResolveToolTarget(ctx, previewPlugin, route, typ)
	require.NoError(tb, err)
	list, err := ctrl.GetActions(ctx, previewPlugin, route, typ)
	require.NoError(tb, err)
	request := sdkresource.ActionRequest{
		Route: route, Action: descriptor.ID, ExpectedDescriptor: &list[0],
		Reference: sdkresource.ResourceReference{Address: sdkresource.ResourceAddress{
			Provider: target.Provider, Authority: target.Authority, Type: typ, ID: "one", Scope: []sdkresource.ScopeEntry{},
		}},
		Input: sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{"reason": {Kind: "string", String: actionBaselineReason}}},
	}
	return previewRPCFixture{ctrl, wire, p, request}
}

func TestPreviewRPCDispatch(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		trait, declared, changed bool
		code                     string
		calls                    uint64
	}{
		{"warm", true, true, false, "", 1},
		{"no trait", false, true, false, "UNSUPPORTED", 0},
		{"no declaration", true, false, false, "UNSUPPORTED", 0},
		{"changed on the wire", true, true, true, "RESET_REQUIRED", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := invocation.HostContext(t.Context())
			f := newPreviewRPCFixture(ctx, t, tc.trait, tc.declared)
			f.provider.changed.Store(tc.changed)
			mark := f.wire.since(actionBaselineCounts{})
			got, err := f.ctrl.Preview(ctx, previewPlugin, f.request)
			require.Equal(t, actionBaselineCounts{actionBaselineUnary: tc.calls}, f.wire.since(mark))
			require.Zero(t, f.provider.writes.Load())
			if tc.code == "" {
				require.NoError(t, err)
				require.EqualValues(t, 1, f.provider.previews.Load())
				require.Equal(t, []sdkaction.Change{{Path: "/limit", Op: sdkaction.ChangeReplace, Before: "1", After: "2"}}, got.Changes)
			} else {
				require.Equal(t, tc.code, requireAppError(t, err).Code)
				require.Zero(t, got)
				require.Zero(t, f.provider.previews.Load())
			}
			if tc.changed {
				// The rejected advertisement was retired, not replayed or reused.
				mark = f.wire.since(actionBaselineCounts{})
				_, err = f.ctrl.Preview(ctx, previewPlugin, f.request)
				require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
				require.Zero(t, f.wire.since(mark).dispatches())
			}
		})
	}
}

func BenchmarkPreview(b *testing.B) {
	ctx := invocation.HostContext(b.Context())
	f := newPreviewRPCFixture(ctx, b, true, true)
	mark := f.wire.since(actionBaselineCounts{})
	b.ReportAllocs()
	for b.Loop() {
		if _, err := f.ctrl.Preview(ctx, previewPlugin, f.request); err != nil {
			b.Fatal(err)
		}
	}
	f.wire.since(mark).report(b)
}

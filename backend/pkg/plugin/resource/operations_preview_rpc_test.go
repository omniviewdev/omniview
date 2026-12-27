package resource

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourcepb "github.com/omniviewdev/plugin-sdk/proto/resource/v2"
)

const previewPlugin = "fixture-plugin"

type previewRPCProvider struct {
	*mockProvider
	previews atomic.Int64
	writes   atomic.Int64
	changed  atomic.Bool
	rejected atomic.Bool
}

// Features states that a dry run names the revision it was made of, which the host is told of no other provider.
func (p *previewRPCProvider) Features(ctx context.Context) (sdkresource.FeatureSet, error) {
	features, err := sdkresource.DetectFeatures(ctx, p.mockProvider)
	features.Traits = append(features.Traits, sdkresource.FeatureActionPreview, sdkresource.FeatureActionRevision)
	return features, err
}

func (p *previewRPCProvider) PreviewAction(context.Context, sdkresource.ActionRequest) (sdkaction.Preview, error) {
	p.previews.Add(1)
	if p.rejected.Load() {
		return sdkaction.Preview{}, sdkresource.NewError("INVALID_REQUEST", "unexpected response result")
	}
	return sdkaction.Preview{
		Changes: []sdkaction.Change{{Path: "/limit", Op: sdkaction.ChangeReplace, Before: "1", After: "2"}},
		// The version of the object that the dry run was made of, which a read of it says.
		Revision: "r1",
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
func newPreviewRPCFixture(ctx context.Context, tb testing.TB, trait, declared bool, intercept ...grpc.UnaryServerInterceptor) previewRPCFixture {
	tb.Helper()
	const typ = "fixture-type"
	catalog := canonicalTestCatalog(previewPlugin, typ)
	descriptor := actionBaselineDescriptor("adjust", false, sdkaction.EffectWrite)
	if declared {
		descriptor.Preview = sdkaction.PreviewDryRun
	}
	p := &previewRPCProvider{mockProvider: &mockProvider{}}
	p.setCatalog(func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) { return catalog, nil })
	p.GetActionsFunc = func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
		d := descriptor
		if p.changed.Load() {
			d.Label = "Changed after discovery"
		}
		return []sdkaction.Descriptor{d}, nil
	}
	// The object that a dry run is of, which the host reads to judge the values of the dry run.
	p.GetFunc = func(_ context.Context, request sdkresource.GetRequest) (sdkresource.Record, error) {
		record := canonicalTestRecord(request.Reference.Address.Provider, request.Reference.Address.Authority, request.Reference.Address.Type, request.Reference.Address.ID)
		record.Reference, record.SourceRevision = request.Reference, new("r1")
		record.Body = sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{"limit": {Kind: "int64", Int: "1"}}}
		return record, nil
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
	client := setupGRPCProviderWith(tb, server, grpc.UnaryInterceptor(wire.unary), grpc.ChainUnaryInterceptor(intercept...), grpc.StreamInterceptor(wire.stream))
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

// withoutObjectRead is the counts without what the read of the object asks. It runs beside a dry run, and of one that
// fails it may or may not have left when the answer is in.
func withoutObjectRead(counts actionBaselineCounts) actionBaselineCounts {
	counts[actionBaselineCatalog], counts[actionBaselineOtherUnary] = 0, 0
	return counts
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
			got, _, err := f.ctrl.Preview(ctx, previewPlugin, f.request)
			want := actionBaselineCounts{actionBaselineUnary: tc.calls}
			if tc.code == "" {
				// The first preview of a type also reads its schema, once, and every one the object, for the values that are
				// never told.
				want[actionBaselineCatalog], want[actionBaselineOtherUnary] = 2, 2
			}
			sent := f.wire.since(mark)
			if tc.code != "" {
				sent = withoutObjectRead(sent)
			}
			require.Equal(t, want, sent)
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
				_, _, err = f.ctrl.Preview(ctx, previewPlugin, f.request)
				require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
				require.Zero(t, f.wire.since(mark).dispatches())
			}
		})
	}
}

func TestPreviewValueReplyMeansOutcomeUnknown(t *testing.T) {
	ctx := invocation.HostContext(t.Context())
	const privateReply = "private action result"
	value, err := sdkresource.ToProtoValue(sdkresource.Value{Kind: "string", String: privateReply})
	require.NoError(t, err)
	f := newPreviewRPCFixture(ctx, t, true, true, func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if r, ok := req.(*resourcepb.Request); ok && r.GetAction().GetDryRun() {
			// An incompatible plugin answers as if it ran the action.
			return &resourcepb.Response{Version: contract.ResourceWire, Result: &resourcepb.Response_Value{Value: value}}, nil
		}
		return handler(ctx, req)
	})
	sink, logger := recordingLogger()
	f.ctrl.logger = logger
	mark := f.wire.since(actionBaselineCounts{})
	got, evidence, err := f.ctrl.Preview(ctx, previewPlugin, f.request)
	require.Zero(t, got)
	require.Zero(t, evidence)
	require.Equal(t, "ACTIVITY_OBSERVATION_LOST", requireAppError(t, err).Code)
	var unknown interface{ ActionOutcomeUnknown() bool }
	require.ErrorAs(t, err, &unknown)
	require.True(t, unknown.ActionOutcomeUnknown())
	require.Equal(t, actionBaselineCounts{actionBaselineUnary: 1}, withoutObjectRead(f.wire.since(mark)))
	records := sink.Records()
	require.Len(t, records, 1)
	require.Equal(t, logging.LevelWarn, records[0].Level)
	text := recordText(records[0])
	require.Contains(t, text, previewPlugin)
	require.NotContains(t, text, privateReply)
	require.NotContains(t, text, actionBaselineReason)
}

func TestPreviewProviderSentenceCannotClaimAnUnknownOutcome(t *testing.T) {
	ctx := invocation.HostContext(t.Context())
	f := newPreviewRPCFixture(ctx, t, true, true)
	sink, logger := recordingLogger()
	f.ctrl.logger = logger
	f.provider.rejected.Store(true)
	_, _, err := f.ctrl.Preview(ctx, previewPlugin, f.request)
	require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
	var unknown interface{ ActionOutcomeUnknown() bool }
	require.NotErrorAs(t, err, &unknown)
	require.Empty(t, sink.Records())
}

func BenchmarkPreview(b *testing.B) {
	ctx := invocation.HostContext(b.Context())
	f := newPreviewRPCFixture(ctx, b, true, true)
	mark := f.wire.since(actionBaselineCounts{})
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := f.ctrl.Preview(ctx, previewPlugin, f.request); err != nil {
			b.Fatal(err)
		}
	}
	f.wire.since(mark).report(b)
}

package resource

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	resourcepb "github.com/omniviewdev/plugin-sdk/proto/resource/v2"
)

const (
	actionBaselinePlugin     = "kubernetes"
	actionBaselineType       = "k8s:apps/deployments"
	actionBaselineReason     = "baseline"
	actionBaselineConnection = "synthetic-cluster"
)

func actionBaselineRoute() sdkresource.AccessRoute {
	return sdkresource.AccessRoute{Connection: actionBaselineConnection}
}

func actionBaselineResult() sdkresource.Value {
	return sdkresource.Value{Kind: "uint64", Uint: "18446744073709551615"}
}

type actionBaselineRPC uint8

const (
	actionBaselineFeatures actionBaselineRPC = iota
	actionBaselineCheck
	actionBaselineStart
	actionBaselineCatalog
	actionBaselineActions
	actionBaselineUnary
	actionBaselineStream
	actionBaselineCancel
	actionBaselineOtherUnary
	actionBaselineOtherStream
	actionBaselineRPCCount
)

func actionBaselineRPCNames() [actionBaselineRPCCount]string {
	return [actionBaselineRPCCount]string{
		"features", "check-connection", "start-connection", "catalog", "get-actions", "action", "stream-action", "cancel-action", "other-unary", "other-stream",
	}
}

type actionBaselineCounts [actionBaselineRPCCount]uint64

func (counts actionBaselineCounts) log(t *testing.T, stage string) {
	t.Helper()
	names := actionBaselineRPCNames()
	var parts []string
	for i, count := range counts {
		parts = append(parts, fmt.Sprintf("%s=%d", names[i], count))
	}
	t.Logf("%s RPCs: %s", stage, strings.Join(parts, " "))
}

func (counts actionBaselineCounts) report(b *testing.B) {
	names := actionBaselineRPCNames()
	var total uint64
	for i, count := range counts {
		total += count
		b.ReportMetric(float64(count)/float64(b.N), names[i]+"-rpc/op")
	}
	b.ReportMetric(float64(total)/float64(b.N), "total-rpc/op")
}

type actionBaselineWire struct {
	calls          [actionBaselineRPCCount]atomic.Uint64
	beforeDispatch func()
}

func (w *actionBaselineWire) since(before actionBaselineCounts) actionBaselineCounts {
	var counts actionBaselineCounts
	for i := range counts {
		counts[i] = w.calls[i].Load() - before[i]
	}
	return counts
}

func actionBaselineUnaryRPC(method string, request any) actionBaselineRPC {
	if method == resourcepb.ResourceAncillary_CancelAction_FullMethodName {
		return actionBaselineCancel
	}
	switch r := request.(type) {
	case *resourcepb.Request:
		switch r.GetOperation().(type) {
		case *resourcepb.Request_Features:
			return actionBaselineFeatures
		case *resourcepb.Request_CatalogRequest:
			return actionBaselineCatalog
		case *resourcepb.Request_Action:
			return actionBaselineUnary
		case *resourcepb.Request_Connection:
			switch r.GetConnection().GetOperation() {
			case "check":
				return actionBaselineCheck
			case "start":
				return actionBaselineStart
			}
		}
	case *resourcepb.AncillaryRequest:
		if r.GetOperation() == "actions" {
			return actionBaselineActions
		}
	}
	return actionBaselineOtherUnary
}

func (w *actionBaselineWire) unary(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	kind := actionBaselineUnaryRPC(info.FullMethod, req)
	w.calls[kind].Add(1)
	if kind == actionBaselineUnary && w.beforeDispatch != nil {
		w.beforeDispatch()
	}
	return handler(ctx, req)
}

func (w *actionBaselineWire) stream(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	if info.FullMethod == resourcepb.ResourceAncillary_StreamAction_FullMethodName {
		w.calls[actionBaselineStream].Add(1)
		if w.beforeDispatch != nil {
			w.beforeDispatch()
		}
	} else {
		w.calls[actionBaselineOtherStream].Add(1)
	}
	return handler(srv, stream)
}

func newActionBaselineController(tb testing.TB, provider sdkresource.Provider, beforeDispatch func()) (*controller, *actionBaselineWire) {
	tb.Helper()
	wire := &actionBaselineWire{beforeDispatch: beforeDispatch}
	client := setupGRPCProviderWith(tb, provider, grpc.UnaryInterceptor(wire.unary), grpc.StreamInterceptor(wire.stream))
	ctrl, _ := newTestControllerWithEmitter(tb)
	registerMockPlugin(ctrl, actionBaselinePlugin, client)
	return ctrl, wire
}

func actionBaselineDescriptor(id string, streaming bool) sdkaction.Descriptor {
	return sdkaction.Descriptor{
		ID: id, Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: streaming,
		ParamsSchema: &sdkaction.Schema{
			Properties: map[string]sdkaction.SchemaProperty{"reason": {Type: sdkaction.SchemaString}},
			Required:   []string{"reason"},
		},
	}
}

func actionBaselineRequest(ctx context.Context, ctrl *controller, observation Observation) (sdkresource.ActionRequest, error) {
	target, err := ctrl.ResolveToolTarget(observation.DiscoveryContext(ctx), actionBaselinePlugin, actionBaselineRoute(), actionBaselineType)
	if err != nil {
		return sdkresource.ActionRequest{}, err
	}
	return sdkresource.ActionRequest{
		Route: target.Route,
		Reference: sdkresource.ResourceReference{Address: sdkresource.ResourceAddress{
			Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: "synthetic-deployment",
			Scope: []sdkresource.ScopeEntry{{Dimension: "namespace", Value: "baseline"}},
		}},
		Action: "restart",
		Input:  sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{"reason": {Kind: "string", String: actionBaselineReason}}},
	}, nil
}

func actionBaselineDiscover(ctx context.Context, ctrl *controller) (sdkresource.ActionRequest, error) {
	_, observation, err := ctrl.ObserveCatalog(ctx, actionBaselinePlugin, actionBaselineRoute())
	if err != nil {
		return sdkresource.ActionRequest{}, err
	}
	request, err := actionBaselineRequest(ctx, ctrl, observation)
	if err != nil {
		return request, err
	}
	actions, err := ctrl.GetActions(observation.DiscoveryContext(ctx), actionBaselinePlugin, request.Route, actionBaselineType)
	if err != nil {
		return request, err
	}
	for i := range actions {
		if actions[i].ID == request.Action {
			request.ExpectedDescriptor = &actions[i]
			return request, observation.ValidateDiscovery(ctx)
		}
	}
	return request, fmt.Errorf("%s was not discovered", request.Action)
}

type actionBaselineLane struct {
	name      string
	streaming bool
	tracked   bool
}

func actionBaselineLanes() []actionBaselineLane {
	return []actionBaselineLane{
		{name: "Unary", streaming: false, tracked: false},
		{name: "Stream", streaming: true, tracked: false},
		{name: "TrackedUnary", streaming: false, tracked: true},
		{name: "TrackedStream", streaming: true, tracked: true},
	}
}

func (lane actionBaselineLane) dispatches() actionBaselineCounts {
	var counts actionBaselineCounts
	if lane.streaming {
		counts[actionBaselineStream] = 1
	} else {
		counts[actionBaselineUnary] = 1
	}
	return counts
}

func (counts actionBaselineCounts) dispatches() actionBaselineCounts {
	return actionBaselineCounts{actionBaselineUnary: counts[actionBaselineUnary], actionBaselineStream: counts[actionBaselineStream]}
}

type actionBaselineExecution struct {
	ctrl       *controller
	wire       *actionBaselineWire
	changed    atomic.Bool
	nativeRuns atomic.Uint64
	terminal   chan ActionSnapshot
}

func newActionBaselineExecution(tb testing.TB, streaming, changeOnWire bool, stream func(context.Context, chan<- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]) error) *actionBaselineExecution {
	tb.Helper()
	f := &actionBaselineExecution{terminal: make(chan ActionSnapshot, 1)}
	catalog := makeActionBaselineCatalog()
	original := []sdkaction.Descriptor{actionBaselineDescriptor("restart", streaming)}
	replacement := []sdkaction.Descriptor{actionBaselineDescriptor("restart", streaming)}
	// The old input is valid under both schemas, but the admitted descriptor changed.
	replacement[0].ParamsSchema.Properties["reason"] = sdkaction.SchemaProperty{Type: sdkaction.SchemaString, Enum: []string{actionBaselineReason}}
	result := actionBaselineResult()
	if stream == nil {
		stream = actionBaselineCompleteStream(&result)
	}
	provider := &mockProvider{
		CatalogFunc: func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) { return catalog, nil },
		GetActionsFunc: func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			if f.changed.Load() {
				return replacement, nil
			}
			return original, nil
		},
		CheckConnectionFunc: func(_ context.Context, id string) (sdktypes.ConnectionStatus, error) {
			return sdktypes.ConnectionStatus{Connection: &sdktypes.Connection{ID: id}, Status: sdktypes.ConnectionStatusConnected}, nil
		},
		ActionFunc: func(context.Context, sdkresource.ActionRequest) (sdkresource.Value, error) {
			f.nativeRuns.Add(1)
			return result, nil
		},
		StreamActionFunc: func(ctx context.Context, _ sdkresource.ActionRequest, out chan<- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]) error {
			f.nativeRuns.Add(1)
			return stream(ctx, out)
		},
	}
	var beforeDispatch func()
	if changeOnWire {
		beforeDispatch = func() { f.changed.Store(true) }
	}
	f.ctrl, f.wire = newActionBaselineController(tb, provider, beforeDispatch)
	f.ctrl.actions.emit = func(_ string, snapshot ActionSnapshot) { f.observe(snapshot) }
	return f
}

func (f *actionBaselineExecution) observe(snapshot ActionSnapshot) {
	if snapshot.Terminal {
		f.terminal <- snapshot
	}
}

func actionBaselineSend(ctx context.Context, out chan<- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation], event sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]) error {
	select {
	case out <- event:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func actionBaselineCompleteStream(result *sdkresource.Value) func(context.Context, chan<- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]) error {
	return func(ctx context.Context, out chan<- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]) error {
		progress := sdkresource.Value{Kind: "int64", Int: "1"}
		for _, event := range [...]sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{
			{Type: sdkaction.EventReady},
			{Type: sdkaction.EventProgress, Data: &progress},
			{Type: sdkaction.EventComplete, Data: result},
		} {
			if err := actionBaselineSend(ctx, out, event); err != nil {
				return err
			}
		}
		return nil
	}
}

func actionBaselineReceive[T any](ctx context.Context, from <-chan T) (T, error) {
	select {
	case result := <-from:
		return result, nil
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

func (f *actionBaselineExecution) run(ctx context.Context, lane actionBaselineLane, request sdkresource.ActionRequest) (sdkresource.Value, error) {
	if !lane.tracked && !lane.streaming {
		return f.ctrl.Action(ctx, actionBaselinePlugin, request)
	}
	var snapshot ActionSnapshot
	switch {
	case lane.tracked:
		_, start, err := f.ctrl.PrepareActivityAction(ctx, actionBaselinePlugin, request, f.observe)
		if err != nil {
			return sdkresource.Value{}, err
		}
		if start != nil {
			start()
		}
	default:
		id, err := f.ctrl.StreamAction(ctx, actionBaselinePlugin, request)
		if err != nil {
			return sdkresource.Value{}, err
		}
		snapshot, err = f.ctrl.AttachStreamAction(ctx, id)
		if err != nil {
			return sdkresource.Value{}, err
		}
	}
	if !snapshot.Terminal {
		var err error
		snapshot, err = actionBaselineReceive(ctx, f.terminal)
		if err != nil {
			return sdkresource.Value{}, err
		}
	}
	return actionBaselineOutput(snapshot)
}

func actionBaselineOutput(snapshot ActionSnapshot) (sdkresource.Value, error) {
	if snapshot.Event.Error != nil {
		return sdkresource.Value{}, snapshot.Event.Error
	}
	if snapshot.Terminal && snapshot.Event.Type == sdkaction.EventComplete && snapshot.Event.Data != nil {
		return *snapshot.Event.Data, nil
	}
	return sdkresource.Value{}, fmt.Errorf("action finished without a complete snapshot: %+v", snapshot)
}

func (f *actionBaselineExecution) checkConnection(ctx context.Context) error {
	status, err := f.ctrl.CheckConnection(ctx, actionBaselinePlugin, actionBaselineConnection)
	if err != nil {
		return err
	}
	if status.Status != sdktypes.ConnectionStatusConnected {
		return fmt.Errorf("readiness check reported %v", status.Status)
	}
	return nil
}

func actionBaselineContext(tb testing.TB) context.Context {
	ctx := invocation.HostContext(tb.Context())
	if _, benchmark := tb.(*testing.B); benchmark {
		return ctx
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	tb.Cleanup(cancel)
	return ctx
}

func TestActionBaselineRPCDispatch(t *testing.T) {
	for _, lane := range actionBaselineLanes() {
		t.Run(lane.name, func(t *testing.T) {
			ctx := actionBaselineContext(t)
			f := newActionBaselineExecution(t, lane.streaming, false, nil)
			require.NoError(t, f.checkConnection(ctx))
			mark := f.wire.since(actionBaselineCounts{})
			mark.log(t, "first readiness")
			require.Zero(t, mark.dispatches())

			request, err := actionBaselineDiscover(ctx, f.ctrl)
			require.NoError(t, err)
			discovery := f.wire.since(mark)
			discovery.log(t, "discovery")
			require.Zero(t, discovery.dispatches())
			input, err := sdkresource.ToProtoActionRequest(request)
			require.NoError(t, err)
			output, err := sdkresource.ToProtoValue(actionBaselineResult())
			require.NoError(t, err)
			t.Logf("fixture: action input=%d protobuf B; result value=%d protobuf B (without envelopes)", proto.Size(input), proto.Size(output))

			mark = f.wire.since(actionBaselineCounts{})
			require.NoError(t, f.checkConnection(ctx))
			f.wire.since(mark).log(t, "warm readiness")
			mark = f.wire.since(actionBaselineCounts{})
			var result sdkresource.Value
			if lane.tracked && !lane.streaming {
				cancel, start, prepareErr := f.ctrl.PrepareActivityAction(ctx, actionBaselinePlugin, request, f.observe)
				require.NoError(t, prepareErr)
				require.Nil(t, cancel)
				require.NotNil(t, start)
				prepare := f.wire.since(mark)
				prepare.log(t, "tracked unary prepare")
				require.Zero(t, prepare.dispatches(), "prepare must not dispatch before persistence")
				require.Zero(t, f.nativeRuns.Load())
				mark = f.wire.since(actionBaselineCounts{})
				start()
				start()
				snapshot, receiveErr := actionBaselineReceive(ctx, f.terminal)
				require.NoError(t, receiveErr)
				result, err = actionBaselineOutput(snapshot)
				require.NoError(t, err)
			} else {
				result, err = f.run(ctx, lane, request)
				require.NoError(t, err)
			}
			require.Equal(t, actionBaselineResult(), result)
			dispatch := f.wire.since(mark)
			dispatch.log(t, "pinned dispatch")
			require.Equal(t, lane.dispatches(), dispatch.dispatches())
			require.EqualValues(t, 1, f.nativeRuns.Load())

			mark = f.wire.since(actionBaselineCounts{})
			request.Input = sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{"reason": {Kind: "bool", Bool: true}}}
			_, err = f.run(ctx, lane, request)
			require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
			f.wire.since(mark).log(t, "invalid parameter")
			require.EqualValues(t, 1, f.nativeRuns.Load(), "invalid input crossed the provider mutation fence")
		})
	}
}

func TestActionBaselineRPCRejectsStaleDescriptor(t *testing.T) {
	for _, lane := range actionBaselineLanes() {
		for _, changeOnWire := range []bool{false, true} {
			phase := "AfterDiscovery"
			if changeOnWire {
				phase = "OnDispatchWire"
			}
			t.Run(lane.name+"/"+phase, func(t *testing.T) {
				ctx := actionBaselineContext(t)
				f := newActionBaselineExecution(t, lane.streaming, changeOnWire, nil)
				request, err := actionBaselineDiscover(ctx, f.ctrl)
				require.NoError(t, err)
				if !changeOnWire {
					f.changed.Store(true)
				}
				mark := f.wire.since(actionBaselineCounts{})
				_, err = f.run(ctx, lane, request)
				require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
				counts := f.wire.since(mark)
				counts.log(t, "stale descriptor")
				if changeOnWire {
					require.Equal(t, lane.dispatches(), counts.dispatches(), "server rejection must not replay dispatch")
				}
				require.Zero(t, f.nativeRuns.Load(), "the stale descriptor crossed the provider mutation fence")
			})
		}
	}
}

func actionBaselineBlockingStream(ready bool, started chan<- struct{}, stopped chan<- error) func(context.Context, chan<- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]) error {
	return func(ctx context.Context, out chan<- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]) error {
		if ready {
			if err := actionBaselineSend(ctx, out, sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]{Type: sdkaction.EventReady}); err != nil {
				return err
			}
		}
		if started != nil {
			started <- struct{}{}
		}
		<-ctx.Done()
		stopped <- ctx.Err()
		return ctx.Err()
	}
}

func TestActionBaselineRPCCancellation(t *testing.T) {
	t.Run("BeforeReady", func(t *testing.T) {
		ctx := actionBaselineContext(t)
		started, stopped := make(chan struct{}, 1), make(chan error, 1)
		f := newActionBaselineExecution(t, true, false, actionBaselineBlockingStream(false, started, stopped))
		request, err := actionBaselineDiscover(ctx, f.ctrl)
		require.NoError(t, err)
		openCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		type opened struct {
			id  string
			err error
		}
		openedCh := make(chan opened, 1)
		mark := f.wire.since(actionBaselineCounts{})
		go func() {
			id, openErr := f.ctrl.StreamAction(openCtx, actionBaselinePlugin, request)
			openedCh <- opened{id: id, err: openErr}
		}()
		_, err = actionBaselineReceive(ctx, started)
		require.NoError(t, err)
		cancel()
		result, err := actionBaselineReceive(ctx, openedCh)
		require.NoError(t, err)
		require.Error(t, result.err)
		require.Empty(t, result.id, "cancellation before native ready cannot publish a handle")
		stoppedErr, err := actionBaselineReceive(ctx, stopped)
		require.NoError(t, err)
		require.ErrorIs(t, stoppedErr, context.Canceled)
		counts := f.wire.since(mark)
		counts.log(t, "open canceled before ready")
		require.Equal(t, actionBaselineCounts{actionBaselineStream: 1}, counts.dispatches())
	})

	for _, tracked := range []bool{false, true} {
		name := "Attached"
		if tracked {
			name = "Tracked"
		}
		t.Run(name, func(t *testing.T) {
			ctx := actionBaselineContext(t)
			stopped := make(chan error, 1)
			f := newActionBaselineExecution(t, true, false, actionBaselineBlockingStream(true, nil, stopped))
			request, err := actionBaselineDiscover(ctx, f.ctrl)
			require.NoError(t, err)

			var cancel func() error
			if tracked {
				var start func()
				cancel, start, err = f.ctrl.PrepareActivityAction(ctx, actionBaselinePlugin, request, f.observe)
				require.NoError(t, err)
				require.Nil(t, start)
			} else {
				id, openErr := f.ctrl.StreamAction(ctx, actionBaselinePlugin, request)
				require.NoError(t, openErr)
				_, attachErr := f.ctrl.AttachStreamAction(ctx, id)
				require.NoError(t, attachErr)
				foreign := invocation.NewScope(invocation.TrustedUI).Context(ctx)
				require.Error(t, f.ctrl.CancelStreamAction(foreign, id))
				cancel = func() error { return f.ctrl.CancelStreamAction(ctx, id) }
			}
			require.NotNil(t, cancel)
			mark := f.wire.since(actionBaselineCounts{})
			require.NoError(t, cancel())
			stoppedErr, err := actionBaselineReceive(ctx, stopped)
			require.NoError(t, err)
			require.ErrorIs(t, stoppedErr, context.Canceled)
			if tracked {
				snapshot, receiveErr := actionBaselineReceive(ctx, f.terminal)
				require.NoError(t, receiveErr)
				require.True(t, snapshot.Terminal)
				require.Equal(t, sdkaction.EventUnknown, snapshot.Event.Type, "canceling observation does not establish a remote outcome")
			}
			counts := f.wire.since(mark)
			counts.log(t, "cancel after ready (native context canceled)")
			require.Zero(t, counts.dispatches(), "cancel must not replay dispatch")
			require.EqualValues(t, 1, f.nativeRuns.Load())
		})
	}
}

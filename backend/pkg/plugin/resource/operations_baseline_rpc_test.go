package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	hostactions "github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	resourcepb "github.com/omniviewdev/plugin-sdk/proto/resource/v2"
)

const (
	actionBaselinePlugin              = "kubernetes"
	actionBaselineType                = "k8s:apps/deployments"
	actionBaselineReason              = "synthetic-private-reason"
	actionBaselineConnection          = "synthetic-cluster"
	actionBaselineWarmMenuResolutions = 100
	actionBaselineReadPages           = 50
	actionBaselineReadPageRows        = 8
	actionBaselineReadPagesEnv        = "OMNIVIEW_ACTION_RBAC_PAGES"
	actionBaselineRBACRole            = "k8s:rbac.authorization.k8s.io/roles"
	actionBaselineRBACPermissions     = "kubernetes.rbac-permissions.v1"
	actionBaselineAbortCursor         = "abort"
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

func newActionBaselineController(tb testing.TB, provider sdkresource.Provider) (*controller, *actionBaselineWire) {
	tb.Helper()
	wire := &actionBaselineWire{}
	client := setupGRPCProviderWith(tb, provider, grpc.UnaryInterceptor(wire.unary), grpc.StreamInterceptor(wire.stream))
	features, err := client.Features(tb.Context())
	require.NoError(tb, err)
	require.True(tb, features.Has(sdkresource.FeaturePreparedActions), "bufconn server must negotiate prepared dispatch")
	ctrl, _ := newTestControllerWithEmitter(tb)
	registerMockPlugin(ctrl, actionBaselinePlugin, client)
	return ctrl, wire
}

func actionBaselineDescriptor(id string, streaming bool, effect sdkaction.Effect) sdkaction.Descriptor {
	descriptor := sdkaction.Descriptor{
		ID: id, Label: id, Scope: sdkaction.ScopeInstance, Effect: effect, Streaming: streaming,
		ParamsSchema: &sdkaction.Schema{
			Properties: map[string]sdkaction.SchemaProperty{"reason": {Type: sdkaction.SchemaString}},
			Required:   []string{"reason"},
		},
	}
	if effect == sdkaction.EffectDestructive {
		descriptor.Confirmation = &sdkaction.Confirmation{Title: "Delete resource?", Message: "This cannot be undone.", Label: "Delete"}
	}
	return descriptor
}

func actionBaselineRequest(ctx context.Context, ctrl *controller, observation Observation, typ, id string) (sdkresource.ActionRequest, error) {
	target, err := ctrl.ResolveToolTarget(observation.DiscoveryContext(ctx), actionBaselinePlugin, actionBaselineRoute(), typ)
	if err != nil {
		return sdkresource.ActionRequest{}, err
	}
	return sdkresource.ActionRequest{
		Route: target.Route,
		Reference: sdkresource.ResourceReference{Address: sdkresource.ResourceAddress{
			Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: "synthetic-target",
			Scope: []sdkresource.ScopeEntry{{Dimension: "namespace", Value: "baseline"}},
		}},
		Action: id,
		Input:  sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{"reason": {Kind: "string", String: actionBaselineReason}}},
	}, nil
}

func actionBaselineDiscover(ctx context.Context, ctrl *controller, typ, id string) (sdkresource.ActionRequest, error) {
	_, observation, err := ctrl.ObserveCatalog(ctx, actionBaselinePlugin, actionBaselineRoute())
	if err != nil {
		return sdkresource.ActionRequest{}, err
	}
	request, err := actionBaselineRequest(ctx, ctrl, observation, typ, id)
	if err != nil {
		return request, err
	}
	actions, err := ctrl.GetActions(ctx, actionBaselinePlugin, request.Route, typ)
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
	effect    sdkaction.Effect
	streaming bool
	tracked   bool
}

func actionBaselineLanes() []actionBaselineLane {
	return []actionBaselineLane{
		{name: "Unary", effect: sdkaction.EffectRead},
		{name: "Stream", effect: sdkaction.EffectRead, streaming: true},
		{name: "TrackedUnary", effect: sdkaction.EffectWrite, tracked: true},
		{name: "TrackedStream", effect: sdkaction.EffectWrite, streaming: true, tracked: true},
	}
}

func (lane actionBaselineLane) descriptor() sdkaction.Descriptor {
	var id string
	switch lane.effect {
	case sdkaction.EffectRead:
		id = "inspect"
	case sdkaction.EffectWrite:
		id = "restart"
	case sdkaction.EffectDestructive:
		id = "delete"
	case sdkaction.EffectOpenUI:
		id = "open"
	}
	return actionBaselineDescriptor(id, lane.streaming, lane.effect)
}

func (lane actionBaselineLane) dispatches() actionBaselineCounts {
	if lane.streaming {
		return actionBaselineCounts{actionBaselineStream: 1}
	}
	return actionBaselineCounts{actionBaselineUnary: 1}
}

func (counts actionBaselineCounts) dispatches() actionBaselineCounts {
	return actionBaselineCounts{actionBaselineUnary: counts[actionBaselineUnary], actionBaselineStream: counts[actionBaselineStream]}
}

type actionBaselineExecution struct {
	ctrl       *controller
	wire       *actionBaselineWire
	descriptor sdkaction.Descriptor
	changed    atomic.Bool
	nativeRuns atomic.Uint64
	terminal   chan hostactions.ActionSnapshot
	recorded   chan sdkactivity.Record
	activities *hostactivity.Service
	store      *appstate.ScopedRoot
}

func newActionBaselineExecution(tb testing.TB, descriptor sdkaction.Descriptor, stream func(context.Context, chan<- sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]) error) *actionBaselineExecution {
	tb.Helper()
	f := &actionBaselineExecution{
		descriptor: descriptor,
		terminal:   make(chan hostactions.ActionSnapshot, 1),
		recorded:   make(chan sdkactivity.Record, 1),
		store:      appstate.NewTestService(tb).RootDir(),
	}
	catalog := makeActionBaselineCatalog()
	original := []sdkaction.Descriptor{descriptor}
	replacement := []sdkaction.Descriptor{descriptor.Clone()}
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
	f.ctrl, f.wire = newActionBaselineController(tb, provider)
	f.ctrl.Runs().SetEmitter(func(_ string, snapshot hostactions.ActionSnapshot) { f.observe(snapshot) })
	f.activities = installTestActionRecorder(tb, f.ctrl, f.store, func(_ string, change hostactivity.Change) {
		for _, record := range change.Records {
			if record.FinishedAt == "" {
				continue
			}
			select {
			case f.recorded <- record.Record:
			default:
				tb.Errorf("unexpected terminal activity %s", record.ID)
			}
		}
	})
	const owner = "action-baseline-test"
	sub, err := f.activities.Subscribe(owner)
	require.NoError(tb, err)
	_, err = f.activities.Attach(owner, sub.ID)
	require.NoError(tb, err)
	return f
}

func (f *actionBaselineExecution) discover(ctx context.Context) (sdkresource.ActionRequest, error) {
	return actionBaselineDiscover(ctx, f.ctrl, actionBaselineType, f.descriptor.ID)
}

func (f *actionBaselineExecution) observe(snapshot hostactions.ActionSnapshot) {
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

func (f *actionBaselineExecution) start(ctx context.Context, request sdkresource.ActionRequest) (sdkactivity.Record, error) {
	return f.ctrl.StartResourceAction(ctx, sdkactivity.StartResourceActionRequest{
		PluginID: actionBaselinePlugin, Request: request, Presentation: sdkresource.ActivityPresentation{Title: f.descriptor.Label},
	})
}

func (f *actionBaselineExecution) waitForRecord(ctx context.Context, id string) (sdkactivity.Record, error) {
	record, err := actionBaselineReceive(ctx, f.recorded)
	if err == nil && record.ID != id {
		return sdkactivity.Record{}, fmt.Errorf("activity %s finished; wanted %s", record.ID, id)
	}
	return record, err
}

type actionBaselineOutcome struct {
	value  sdkresource.Value
	record sdkactivity.Record
}

func (f *actionBaselineExecution) run(ctx context.Context, lane actionBaselineLane, request sdkresource.ActionRequest) (actionBaselineOutcome, error) {
	if lane.tracked {
		record, err := f.start(ctx, request)
		if err == nil {
			record, err = f.waitForRecord(ctx, record.ID)
		}
		return actionBaselineOutcome{record: record}, err
	}
	if !lane.streaming {
		value, err := f.ctrl.Action(ctx, actionBaselinePlugin, request)
		return actionBaselineOutcome{value: value}, err
	}
	id, err := f.ctrl.StreamAction(ctx, actionBaselinePlugin, request)
	if err != nil {
		return actionBaselineOutcome{}, err
	}
	snapshot, err := f.ctrl.AttachStreamAction(ctx, id)
	if err != nil {
		return actionBaselineOutcome{}, err
	}
	if !snapshot.Terminal {
		snapshot, err = actionBaselineReceive(ctx, f.terminal)
		if err != nil {
			return actionBaselineOutcome{}, err
		}
	}
	value, err := actionBaselineOutput(snapshot)
	return actionBaselineOutcome{value: value}, err
}

func actionBaselineOutput(snapshot hostactions.ActionSnapshot) (sdkresource.Value, error) {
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

type actionBaselineDiskRecord struct {
	Record sdkactivity.Record `json:"record"`
	Owner  string             `json:"owner"`
}

type actionBaselineDiskCapture struct {
	records map[string]actionBaselineDiskRecord
	data    []byte
	err     error
}

// Capture the persisted file at RPC entry, before the server can run the action.
func (f *actionBaselineExecution) captureDispatch() *atomic.Pointer[actionBaselineDiskCapture] {
	var captured atomic.Pointer[actionBaselineDiskCapture]
	f.wire.beforeDispatch = func() {
		data, err := f.store.ReadFile("activity-history.json")
		var file struct {
			Records map[string]actionBaselineDiskRecord `json:"records"`
		}
		if err == nil {
			err = json.Unmarshal(data, &file)
		}
		captured.CompareAndSwap(nil, &actionBaselineDiskCapture{records: file.Records, data: data, err: err})
	}
	return &captured
}

func TestActionBaselineRPCDispatch(t *testing.T) {
	lanes := append(actionBaselineLanes(),
		actionBaselineLane{name: "OneShotWrite", effect: sdkaction.EffectWrite},
		actionBaselineLane{name: "OneShotWriteStream", effect: sdkaction.EffectWrite, streaming: true},
		actionBaselineLane{name: "OneShotDestructive", effect: sdkaction.EffectDestructive},
		actionBaselineLane{name: "OneShotDestructiveStream", effect: sdkaction.EffectDestructive, streaming: true},
		actionBaselineLane{name: "TrackedDestructive", effect: sdkaction.EffectDestructive, tracked: true},
		actionBaselineLane{name: "TrackedDestructiveStream", effect: sdkaction.EffectDestructive, streaming: true, tracked: true},
	)
	for _, lane := range lanes {
		t.Run(lane.name, func(t *testing.T) {
			ctx := actionBaselineContext(t)
			f := newActionBaselineExecution(t, lane.descriptor(), nil)
			mark := f.wire.since(actionBaselineCounts{})
			mark.log(t, "feature negotiation")
			require.Equal(t, actionBaselineCounts{actionBaselineFeatures: 1}, mark)
			require.NoError(t, f.checkConnection(ctx))
			ready := f.wire.since(mark)
			ready.log(t, "initial readiness")
			require.Equal(t, actionBaselineCounts{actionBaselineCheck: 1}, ready)

			mark = f.wire.since(actionBaselineCounts{})
			request, err := f.discover(ctx)
			require.NoError(t, err)
			discovery := f.wire.since(mark)
			discovery.log(t, "cold discovery")
			require.Zero(t, discovery.dispatches())
			require.Positive(t, discovery[actionBaselineActions])
			input, err := sdkresource.ToProtoActionRequest(request)
			require.NoError(t, err)
			output, err := sdkresource.ToProtoValue(actionBaselineResult())
			require.NoError(t, err)
			t.Logf("fixture: action input=%d protobuf B; result value=%d protobuf B (without envelopes)", proto.Size(input), proto.Size(output))

			mark = f.wire.since(actionBaselineCounts{})
			require.NoError(t, f.checkConnection(ctx))
			ready = f.wire.since(mark)
			ready.log(t, "warm readiness")
			require.Equal(t, actionBaselineCounts{actionBaselineCheck: 1}, ready, "measure readiness apart from dispatch")

			mark = f.wire.since(actionBaselineCounts{})
			for range actionBaselineWarmMenuResolutions {
				menu, menuErr := f.ctrl.GetActions(ctx, actionBaselinePlugin, request.Route, actionBaselineType)
				require.NoError(t, menuErr)
				require.Equal(t, []sdkaction.Descriptor{*request.ExpectedDescriptor}, menu)
			}
			menuCalls := f.wire.since(mark)
			menuCalls.log(t, "warm menu")
			require.Zero(t, menuCalls, "warm menu discovery must not call the plugin")

			mark = f.wire.since(actionBaselineCounts{})
			capture := f.captureDispatch()
			outcome, err := f.run(ctx, lane, request)
			require.NoError(t, err)
			if !lane.tracked {
				require.Equal(t, actionBaselineResult(), outcome.value)
			}

			persisted := capture.Load()
			require.NotNil(t, persisted)
			require.NoError(t, persisted.err)
			if lane.effect == sdkaction.EffectRead {
				require.Empty(t, persisted.records)
				require.Empty(t, f.activities.Snapshot().Records)
			} else {
				require.Len(t, persisted.records, 1)
				require.NotContains(t, string(persisted.data), actionBaselineReason, "do not persist action arguments")
				for id, started := range persisted.records {
					require.NotEmpty(t, id)
					require.Equal(t, id, started.Record.ID)
					require.Equal(t, "native:"+actionBaselinePlugin, started.Owner)
					require.Equal(t, actionBaselinePlugin, started.Record.Source.PluginID)
					require.Equal(t, request.Route.Connection, started.Record.Source.ConnectionID)
					require.NotNil(t, started.Record.Task)
					require.Equal(t, "starting", started.Record.Task.State)
					record := outcome.record
					if !lane.tracked {
						record, err = f.waitForRecord(ctx, id)
						require.NoError(t, err)
					}
					require.Equal(t, id, record.ID)
					require.NotNil(t, record.Task)
					require.Equal(t, string(sdkaction.OutcomeSucceeded), record.Task.State)
				}
				require.Len(t, f.activities.Snapshot().Records, 1, "one mutation must create exactly one activity")
			}
			dispatch := f.wire.since(mark)
			dispatch.log(t, "warm dispatch")
			require.Equal(t, lane.dispatches(), dispatch, "count every RPC, including hidden discovery")
			require.EqualValues(t, 1, f.nativeRuns.Load())

			mark = f.wire.since(actionBaselineCounts{})
			before := f.activities.Snapshot().Revision
			request.Input = sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{"reason": {Kind: "bool", Bool: true}}}
			_, err = f.run(ctx, lane, request)
			require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
			require.Zero(t, f.wire.since(mark), "invalid input must not hit the wire")
			require.Equal(t, before, f.activities.Snapshot().Revision, "invalid input must not create an activity")
		})
	}
}

func TestActionBaselineRPCRejectsStaleDescriptor(t *testing.T) {
	for _, lane := range actionBaselineLanes() {
		lane.effect = sdkaction.EffectWrite
		for _, phase := range []struct {
			name   string
			onWire bool
		}{
			{name: "AfterInvalidation"},
			{name: "OnDispatchWire", onWire: true},
		} {
			t.Run(lane.name+"/"+phase.name, func(t *testing.T) {
				requireActionBaselineStaleRejection(t, lane, phase.onWire)
			})
		}
	}
}

func requireActionBaselineStaleRejection(t *testing.T, lane actionBaselineLane, changeOnWire bool) {
	t.Helper()
	ctx := actionBaselineContext(t)
	f := newActionBaselineExecution(t, lane.descriptor(), nil)
	request, err := f.discover(ctx)
	require.NoError(t, err)
	if changeOnWire {
		f.wire.beforeDispatch = func() { f.changed.Store(true) }
	} else {
		f.changed.Store(true)
		f.ctrl.Registry().Invalidate(actionBaselinePlugin, request.Route.Connection)
	}
	mark := f.wire.since(actionBaselineCounts{})
	outcome, err := f.run(ctx, lane, request)
	counts := f.wire.since(mark)
	counts.log(t, "stale descriptor")
	if changeOnWire {
		require.Equal(t, lane.dispatches(), counts, "server rejection must not rediscover or replay dispatch")
		if lane.tracked && !lane.streaming {
			require.NoError(t, err)
			require.NotNil(t, outcome.record.Task)
			require.Equal(t, string(sdkaction.OutcomeFailed), outcome.record.Task.State)
		} else {
			require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
		}

		// An explicit repeat of the stale request is now rejected before dispatch.
		mark = f.wire.since(actionBaselineCounts{})
		_, err = f.run(ctx, lane, request)
		require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
		require.Zero(t, f.wire.since(mark).dispatches())
	} else {
		require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
		require.Zero(t, counts.dispatches())
		require.Empty(t, f.activities.Snapshot().Records)
	}
	require.Zero(t, f.nativeRuns.Load(), "the stale descriptor crossed the provider mutation fence")
}

func TestActionBaselineWarmMenuPreservesEmptyCatalogs(t *testing.T) {
	for _, tc := range []struct {
		name        string
		descriptors []sdkaction.Descriptor
	}{
		{name: "Null"},
		{name: "Empty", descriptors: []sdkaction.Descriptor{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := actionBaselineContext(t)
			ctrl, wire := newActionBaselineController(t, &mockProvider{
				CatalogFunc: func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) {
					return makeActionBaselineCatalog(), nil
				},
				GetActionsFunc: func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
					return tc.descriptors, nil
				},
			})
			got, err := ctrl.GetActions(ctx, actionBaselinePlugin, actionBaselineRoute(), actionBaselineType)
			require.NoError(t, err)
			require.Equal(t, tc.descriptors, got)
			mark := wire.since(actionBaselineCounts{})
			for range actionBaselineWarmMenuResolutions {
				got, err = ctrl.GetActions(ctx, actionBaselinePlugin, actionBaselineRoute(), actionBaselineType)
				require.NoError(t, err)
				require.Equal(t, tc.descriptors, got)
			}
			require.Zero(t, wire.since(mark), "warm empty menus must not call the plugin")
		})
	}
}

type actionBaselineHistory struct {
	ingest   *GraphIngest
	bindings atomic.Uint64
}

func (h *actionBaselineHistory) BindActionRun(ctx context.Context, start hostactions.RunStart) hostactions.RunObserver {
	h.bindings.Add(1)
	return h.ingest.BindActionRun(ctx, start)
}

type actionBaselineRBACPage struct {
	Value         sdkresource.Value `json:"value"`
	ProviderNanos time.Duration     `json:"providerNanos"`
}

type actionBaselineRBACPageExport struct {
	Descriptor sdkaction.Descriptor     `json:"descriptor"`
	Input      sdkresource.Value        `json:"input"`
	Pages      []actionBaselineRBACPage `json:"pages"`
}

func decodeActionBaselineRBACPages(data []byte) (*actionBaselineRBACPageExport, error) {
	var fixture actionBaselineRBACPageExport
	if err := json.Unmarshal(data, &fixture); err != nil {
		return nil, err
	}
	if len(fixture.Pages) != actionBaselineReadPages {
		return nil, fmt.Errorf("got %d RBAC pages, want %d", len(fixture.Pages), actionBaselineReadPages)
	}
	if err := fixture.validateRequest(); err != nil {
		return nil, err
	}
	for i, page := range fixture.Pages {
		if page.ProviderNanos <= 0 {
			return nil, fmt.Errorf("page %d: missing positive provider duration", i+1)
		}
		rows := page.Value.Map["rows"]
		if page.Value.Kind != "map" || rows.Kind != "list" || len(rows.List) != actionBaselineReadPageRows {
			return nil, fmt.Errorf("page %d: got %d RBAC rows, want %d", i+1, len(rows.List), actionBaselineReadPageRows)
		}
		for _, row := range rows.List {
			resource := row.Map["resource"]
			if row.Kind != "map" || resource.Kind != "string" || resource.String == "" {
				return nil, fmt.Errorf("page %d: RBAC row is missing its resource", i+1)
			}
		}
		next := page.Value.Map["nextCursor"]
		if next.Kind != "string" || next.String == actionBaselineAbortCursor || (next.String == "") != (i == len(fixture.Pages)-1) {
			return nil, fmt.Errorf("page %d: invalid next cursor", i+1)
		}
	}
	return &fixture, nil
}

func (fixture *actionBaselineRBACPageExport) validateRequest() error {
	descriptor := fixture.Descriptor
	if descriptor.ID != actionBaselineRBACPermissions || descriptor.Scope != sdkaction.ScopeInstance ||
		descriptor.Effect != sdkaction.EffectRead || descriptor.Streaming {
		return errors.New("fixture must advertise the unary RBAC instance read")
	}
	if descriptor.ParamsSchema == nil || !slices.Contains(descriptor.ParamsSchema.Required, "resourceVersion") ||
		descriptor.OutputSchema == nil || !slices.Contains(descriptor.OutputSchema.Required, "rows") {
		return errors.New("fixture must include the RBAC input and output schemas")
	}
	if err := sdkresource.ValidateActionCatalogResponse(actionBaselineRoute(), actionBaselineRBACRole, []sdkaction.Descriptor{descriptor}); err != nil {
		return fmt.Errorf("RBAC fixture descriptor: %w", err)
	}
	if err := sdkresource.ValidateActionInput(descriptor, fixture.Input); err != nil {
		return fmt.Errorf("RBAC fixture input: %w", err)
	}
	version, size := fixture.Input.Map["resourceVersion"], fixture.Input.Map["pageSize"]
	if version.Kind != "string" || version.String == "" || size.Kind != "int64" || size.Int != strconv.Itoa(actionBaselineReadPageRows) {
		return fmt.Errorf("fixture input must include resourceVersion and pageSize=%d", actionBaselineReadPageRows)
	}
	return nil
}

func TestActionBaselineRBACFixtureRejectsUnpopulated(t *testing.T) {
	_, err := decodeActionBaselineRBACPages([]byte(`{"pages":[]}`))
	require.ErrorContains(t, err, "got 0 RBAC pages, want 50")

	fixture := actionBaselineQuietReadFixture()
	for i := range fixture.Pages {
		fixture.Pages[i].Value.Map["rows"] = sdkresource.Value{Kind: "list", List: []sdkresource.Value{}}
		fixture.Pages[i].ProviderNanos = time.Millisecond
	}
	data, err := json.Marshal(fixture)
	require.NoError(t, err)
	_, err = decodeActionBaselineRBACPages(data)
	require.ErrorContains(t, err, "page 1: got 0 RBAC rows, want 8")
}

func TestActionBaselineWarmPageP95(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: warm page wall timing runs only on demand")
	}
	path := os.Getenv(actionBaselineReadPagesEnv)
	if path == "" {
		t.Skipf("set %s to the Kubernetes RBAC page export", actionBaselineReadPagesEnv)
	}
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	fixture, err := decodeActionBaselineRBACPages(data)
	require.NoError(t, err)

	// The safety deadline includes setup and cancellation, with headroom
	// beyond the aggregate of the individual page budgets and outliers.
	ctx, cancel := context.WithTimeout(invocation.HostContext(t.Context()), 30*time.Second)
	defer cancel()
	var samples [actionBaselineReadPages]time.Duration
	runActionBaselinePagedReadIsQuiet(ctx, t, fixture, samples[:])
	requireActionBaselineP95(t, "warm RBAC page (host dispatch + provider)", samples[:], 200*time.Millisecond)
}

func actionBaselineQuietReadFixture() *actionBaselineRBACPageExport {
	pages := make([]actionBaselineRBACPage, actionBaselineReadPages)
	emptyRows := sdkresource.Value{Kind: "list", List: []sdkresource.Value{}}
	for i := range pages {
		next := ""
		if i+1 < len(pages) {
			next = fmt.Sprintf("page-%d", i+2)
		}
		pages[i].Value = sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{
			"rows":       emptyRows,
			"nextCursor": {Kind: "string", String: next},
			"urlRows":    emptyRows,
		}}
	}
	pages[0].Value.Map["rows"] = sdkresource.Value{Kind: "list", List: []sdkresource.Value{{Kind: "string", String: "get pods"}}}
	pages[0].Value.Map["urlRows"] = sdkresource.Value{Kind: "null"}
	return &actionBaselineRBACPageExport{
		Descriptor: sdkaction.Descriptor{
			ID: actionBaselineRBACPermissions, Label: "Inspect permissions", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead,
			ParamsSchema: &sdkaction.Schema{
				Properties: map[string]sdkaction.SchemaProperty{
					"resourceVersion": {Type: sdkaction.SchemaString},
					"pageSize":        {Type: sdkaction.SchemaInteger},
					"cursor":          {Type: sdkaction.SchemaString},
				},
				Required: []string{"resourceVersion"},
			},
			OutputSchema: &sdkaction.Schema{
				Properties: map[string]sdkaction.SchemaProperty{"rows": {Type: sdkaction.SchemaArray}},
				Required:   []string{"rows"},
			},
		},
		Input: sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{
			"resourceVersion": {Kind: "string", String: "42"},
			"pageSize":        {Kind: "int64", Int: strconv.Itoa(actionBaselineReadPageRows)},
		}},
		Pages: pages,
	}
}

func TestActionBaselinePagedReadIsQuiet(t *testing.T) {
	runActionBaselinePagedReadIsQuiet(actionBaselineContext(t), t, actionBaselineQuietReadFixture(), nil)
}

func runActionBaselinePagedReadIsQuiet(ctx context.Context, t *testing.T, fixture *actionBaselineRBACPageExport, samples []time.Duration) {
	// Native history binds owned UI actions, not internal host calls.
	ctx = invocation.NewScope(invocation.KindWindow).Context(ctx)
	catalog := makeActionBaselineCatalog()
	catalog.Types[0].Type, catalog.Types[0].DisplayName = actionBaselineRBACRole, "Role"
	descriptors := []sdkaction.Descriptor{fixture.Descriptor}
	pageByCursor := make(map[string]sdkresource.Value, len(fixture.Pages))
	next := ""
	for i, page := range fixture.Pages {
		if _, duplicate := pageByCursor[next]; duplicate {
			t.Fatalf("page %d: repeated cursor", i+1)
		}
		pageByCursor[next] = page.Value
		next = page.Value.Map["nextCursor"].String
	}
	started, stopped := make(chan struct{}, 1), make(chan error, 1)
	store := appstate.NewTestService(t).RootDir()
	ctrl, wire := newActionBaselineController(t, &mockProvider{
		CatalogFunc: func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) {
			return catalog, nil
		},
		GetActionsFunc: func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			return descriptors, nil
		},
		ActionFunc: func(ctx context.Context, request sdkresource.ActionRequest) (sdkresource.Value, error) {
			cursor := request.Input.Map["cursor"].String
			if cursor == actionBaselineAbortCursor {
				started <- struct{}{}
				<-ctx.Done()
				stopped <- ctx.Err()
				return sdkresource.Value{}, ctx.Err()
			}
			if page, ok := pageByCursor[cursor]; ok {
				return page, nil
			}
			return sdkresource.Value{}, sdkresource.NewError("INVALID_REQUEST", "Unknown page cursor.")
		},
	})
	sink := newIngestSink()
	settings := &ingestSettings{}
	settings.enabled.Store(true)
	ingest := NewGraphIngest(ctrl, sink, settings, logging.NewNop(), nil)
	history := &actionBaselineHistory{ingest: ingest}
	t.Cleanup(func() {
		shutdownCtx, stopShutdown := context.WithTimeout(context.Background(), 2*time.Second)
		defer stopShutdown()
		require.NoError(t, ingest.Shutdown(shutdownCtx))
		_, writes := sink.actions()
		require.Zero(t, writes, "quiet pages and cancellation must not write ActionRun history")
	})

	var changes atomic.Uint64
	activities, err := hostactivity.NewService(store, func(string, hostactivity.Change) {
		changes.Add(1)
	})
	require.NoError(t, err)
	ctrl.SetRecorder(hostactions.NewRecorder(activities, nil, history))
	t.Cleanup(func() {
		ctrl.Hub.Runs().StopAll()
		require.NoError(t, activities.Shutdown())
	})
	const owner = "action-baseline-test"
	sub, err := activities.Subscribe(owner)
	require.NoError(t, err)
	_, err = activities.Attach(owner, sub.ID)
	require.NoError(t, err)
	before, err := store.ReadFile("activity-history.json")
	require.NoError(t, err)
	request, err := actionBaselineDiscover(ctx, ctrl, actionBaselineRBACRole, fixture.Descriptor.ID)
	require.NoError(t, err)
	mark := wire.since(actionBaselineCounts{})

	request.Input = fixture.Input
	request.Input.Map["cursor"] = sdkresource.Value{Kind: "string"}
	_, err = ctrl.StartResourceAction(ctx, sdkactivity.StartResourceActionRequest{
		PluginID: actionBaselinePlugin, Request: request, Presentation: sdkresource.ActivityPresentation{Title: fixture.Descriptor.Label},
	})
	require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
	require.Zero(t, wire.since(mark), "a quiet read cannot enter the tracked lane")

	for i, page := range fixture.Pages {
		var start time.Time
		if samples != nil {
			start = time.Now()
		}
		result, pageErr := ctrl.Action(ctx, actionBaselinePlugin, request)
		if samples != nil {
			// Replay includes host admission and wire encoding/decoding.
			// Add the matching provider call measured before export.
			hostElapsed := time.Since(start)
			elapsed := hostElapsed + page.ProviderNanos
			if elapsed < hostElapsed {
				t.Fatalf("page %d: composite duration overflows", i+1)
			}
			samples[i] = elapsed
		}
		require.NoError(t, pageErr, "page %d", i+1)
		require.Equal(t, page.Value, result, "page %d", i+1)
		request.Input.Map["cursor"] = result.Map["nextCursor"]
	}
	require.Equal(t, sdkresource.Value{Kind: "string"}, request.Input.Map["cursor"])

	request.Input.Map["cursor"] = sdkresource.Value{Kind: "string", String: actionBaselineAbortCursor}
	readCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, callErr := ctrl.Action(readCtx, actionBaselinePlugin, request)
		result <- callErr
	}()
	_, err = actionBaselineReceive(ctx, started)
	require.NoError(t, err)
	cancel()
	callErr, err := actionBaselineReceive(ctx, result)
	require.NoError(t, err)
	require.Equal(t, "CANCELLED", requireAppError(t, callErr).Code)
	stoppedErr, err := actionBaselineReceive(ctx, stopped)
	require.NoError(t, err)
	require.ErrorIs(t, stoppedErr, context.Canceled)

	require.Equal(t, actionBaselineCounts{actionBaselineUnary: actionBaselineReadPages + 1}, wire.since(mark))
	require.Zero(t, history.bindings.Load(), "quiet pages and cancellation must not bind ActionRun history")
	require.Empty(t, activities.Snapshot().Records)
	require.Zero(t, changes.Load(), "quiet pages and cancellation must not publish activity changes")
	after, err := store.ReadFile("activity-history.json")
	require.NoError(t, err)
	require.Equal(t, before, after, "quiet pages must not write the activity store")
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
		descriptor := actionBaselineDescriptor("inspect", true, sdkaction.EffectRead)
		f := newActionBaselineExecution(t, descriptor, actionBaselineBlockingStream(false, started, stopped))
		request, err := f.discover(ctx)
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
		require.Equal(t, actionBaselineCounts{actionBaselineStream: 1}, counts)
	})

	for _, adopted := range []bool{false, true} {
		name := "Attached"
		descriptor := actionBaselineDescriptor("inspect", true, sdkaction.EffectRead)
		if adopted {
			name = "Adopted"
			descriptor = actionBaselineDescriptor("restart", true, sdkaction.EffectWrite)
		}
		t.Run(name, func(t *testing.T) {
			ctx := actionBaselineContext(t)
			stopped := make(chan error, 1)
			f := newActionBaselineExecution(t, descriptor, actionBaselineBlockingStream(true, nil, stopped))
			request, err := f.discover(ctx)
			require.NoError(t, err)

			var cancel func() error
			if adopted {
				var start func()
				cancel, start, err = f.ctrl.PrepareActivityAction(ctx, actionBaselinePlugin, request, f.observe)
				require.NoError(t, err)
				require.Nil(t, start)
			} else {
				id, openErr := f.ctrl.StreamAction(ctx, actionBaselinePlugin, request)
				require.NoError(t, openErr)
				_, attachErr := f.ctrl.AttachStreamAction(ctx, id)
				require.NoError(t, attachErr)
				foreign := invocation.NewScope(invocation.KindWindow).Context(ctx)
				require.Error(t, f.ctrl.CancelStreamAction(foreign, id))
				cancel = func() error { return f.ctrl.CancelStreamAction(ctx, id) }
			}
			require.NotNil(t, cancel)
			mark := f.wire.since(actionBaselineCounts{})
			require.NoError(t, cancel())
			stoppedErr, err := actionBaselineReceive(ctx, stopped)
			require.NoError(t, err)
			require.ErrorIs(t, stoppedErr, context.Canceled)
			if adopted {
				snapshot, receiveErr := actionBaselineReceive(ctx, f.terminal)
				require.NoError(t, receiveErr)
				require.True(t, snapshot.Terminal)
				require.Equal(t, sdkaction.EventUnknown, snapshot.Event.Type, "canceling observation does not establish a remote outcome")
				record, recordErr := actionBaselineReceive(ctx, f.recorded)
				require.NoError(t, recordErr)
				require.NotNil(t, record.Task)
				require.Equal(t, string(sdkaction.OutcomeUnknown), record.Task.State)
				require.Equal(t, "observation-lost", record.Task.UnknownReason)
			}
			counts := f.wire.since(mark)
			counts.log(t, "cancel after ready (native context canceled)")
			require.Zero(t, counts, "canceling observation must not replay dispatch or claim a native stop")
			require.EqualValues(t, 1, f.nativeRuns.Load())
		})
	}

	t.Run("OwnerBoundNativeStop", func(t *testing.T) {
		ctx := actionBaselineContext(t)
		stopped := make(chan error, 1)
		descriptor := actionBaselineDescriptor("restart", true, sdkaction.EffectWrite)
		descriptor.Cancellation = sdkaction.CancellationStop
		f := newActionBaselineExecution(t, descriptor, actionBaselineBlockingStream(true, nil, stopped))
		request, err := f.discover(ctx)
		require.NoError(t, err)
		mark := f.wire.since(actionBaselineCounts{})
		id, err := f.ctrl.StreamAction(ctx, actionBaselinePlugin, request)
		require.NoError(t, err)
		_, err = f.ctrl.AttachStreamAction(ctx, id)
		require.NoError(t, err)
		require.Equal(t, actionBaselineCounts{actionBaselineStream: 1}, f.wire.since(mark))
		records := f.activities.Snapshot().Records
		require.Len(t, records, 1)

		mark = f.wire.since(actionBaselineCounts{})
		_, err = f.activities.RequestCancellation(records[0].ID)
		require.Error(t, err, "observation of an activity ID does not grant cancellation authority")
		foreign := invocation.NewScope(invocation.KindWindow).Context(ctx)
		require.Error(t, f.ctrl.CancelStreamAction(foreign, id))
		require.Zero(t, f.wire.since(mark), "neither cancellation request may reach the plugin")

		require.NoError(t, f.ctrl.CancelStreamAction(ctx, id))
		stoppedErr, err := actionBaselineReceive(ctx, stopped)
		require.NoError(t, err)
		require.ErrorIs(t, stoppedErr, context.Canceled)
		terminal, err := f.waitForRecord(ctx, records[0].ID)
		require.NoError(t, err)
		require.NotNil(t, terminal.Task)
		require.Equal(t, string(sdkaction.OutcomeCancelled), terminal.Task.State)
		require.Equal(t, actionBaselineCounts{actionBaselineCancel: 1}, f.wire.since(mark))
		require.EqualValues(t, 1, f.nativeRuns.Load())
	})
}

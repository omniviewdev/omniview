package resource

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"google.golang.org/grpc"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	sdkresource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type actionBaselineWailsFixture struct {
	owner, other    context.Context
	resource        *ServiceWrapper
	activity        *hostactivity.FrontendService
	wire            *actionBaselineWire
	events          *recordingEmitter
	complete        chan<- struct{}
	activityChanged <-chan struct{}
}

func newActionBaselineWailsFixture(ctx context.Context, t *testing.T, catalog sdkresource.Catalog, descriptor sdkaction.Descriptor) actionBaselineWailsFixture {
	t.Helper()
	store := appstate.NewTestService(t).RootDir()
	result := actionBaselineResult()
	complete := make(chan struct{})
	type streamEvent = sdkaction.Event[sdkresource.Value, sdkresource.ResourceOperationError, sdkresource.ActivityPresentation]
	provider := &mockProvider{
		CatalogFunc: func(context.Context, sdkresource.CatalogRequest) (sdkresource.Catalog, error) { return catalog, nil },
		GetActionsFunc: func(context.Context, sdkresource.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			return []sdkaction.Descriptor{descriptor}, nil
		},
		ActionFunc: func(context.Context, sdkresource.ActionRequest) (sdkresource.Value, error) { return result, nil },
		StreamActionFunc: func(ctx context.Context, _ sdkresource.ActionRequest, out chan<- streamEvent) error {
			if sendErr := actionBaselineSend(ctx, out, streamEvent{Type: sdkaction.EventReady}); sendErr != nil {
				return sendErr
			}
			if _, waitErr := actionBaselineReceive(ctx, complete); waitErr != nil {
				return waitErr
			}
			return actionBaselineSend(ctx, out, streamEvent{Type: sdkaction.EventComplete, Data: &result})
		},
	}
	wire := &actionBaselineWire{}
	client := setupGRPCProviderWith(t, provider, grpc.UnaryInterceptor(wire.unary), grpc.StreamInterceptor(wire.stream))
	ctrl, events := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, actionBaselinePlugin, client)

	// Register windows as the native app does, leaving principal injection to the bindings.
	var onCreate func(application.Window)
	realm := invocation.NewWindowRealm(ctrl.RetireSourceOwner, invocation.WithNativeWindowCreation(func(fn func(application.Window)) {
		onCreate = fn
	}))
	windows := invocation.NewAuthenticatedWindows(realm)
	open := func(id uint) context.Context {
		window := &estatePerfWindow{id: id}
		onCreate(window)
		t.Cleanup(func() { window.closing(nil) })
		call := invocation.WithNativeWindowID(context.WithValue(ctx, application.WindowKey, window), id)
		_, _, err := windows.AdmitCaller(call)
		require.NoError(t, err)
		return call
	}
	owner, other := open(1), open(2)

	activityChanged := make(chan struct{}, 1)
	service := installTestActionRecorder(t, ctrl, store, func(string, sdkactivity.Change) {
		select {
		case activityChanged <- struct{}{}:
		default:
		}
	})
	service.SetActionStarter(ctrl.StartResourceAction)
	return actionBaselineWailsFixture{
		owner: owner, other: other, resource: &ServiceWrapper{Ctrl: ctrl, Realm: realm},
		activity: &hostactivity.FrontendService{Service: service, Realm: realm}, wire: wire, events: events,
		complete: complete, activityChanged: activityChanged,
	}
}

func encodeActionBaselineWails(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

func (f actionBaselineWailsFixture) warm(t *testing.T, descriptor sdkaction.Descriptor, representation string) (ResolvedReference, sdkresource.ActionRequest) {
	t.Helper()
	features, err := f.resource.Features(f.owner, actionBaselinePlugin)
	require.NoError(t, err)
	require.True(t, features.Has(sdkresource.FeaturePreparedActions))
	require.Equal(t, actionBaselineCounts{actionBaselineFeatures: 1}, f.wire.since(actionBaselineCounts{}))
	resolved, err := f.resource.ResolveReference(f.owner, actionBaselinePlugin, ResolveReferenceRequest{
		Route: actionBaselineRoute(), Type: actionBaselineType, ID: "synthetic-target",
		Scope: []sdkresource.ScopeEntry{{Dimension: "namespace", Value: "baseline"}}, Representation: representation,
	})
	require.NoError(t, err)
	menu, err := f.resource.GetActions(f.owner, actionBaselinePlugin, resolved.Route, actionBaselineType)
	require.NoError(t, err)
	var options []sdkaction.Descriptor
	require.NoError(t, json.Unmarshal([]byte(menu), &options))
	require.Equal(t, []sdkaction.Descriptor{descriptor}, options)

	mark := f.wire.since(actionBaselineCounts{})
	for range 3 {
		warm, menuErr := f.resource.GetActions(f.owner, actionBaselinePlugin, resolved.Route, actionBaselineType)
		require.NoError(t, menuErr)
		require.Equal(t, menu, warm)
	}
	require.Zero(t, f.wire.since(mark), "warm Wails discovery must not renegotiate features or rediscover actions")
	return resolved, sdkresource.ActionRequest{
		Route: resolved.Route, Reference: resolved.Reference, Action: options[0].ID, ExpectedDescriptor: &options[0],
		Input: sdkresource.Value{Kind: "map", Map: map[string]sdkresource.Value{"reason": {Kind: "string", String: actionBaselineReason}}},
	}
}

func (f actionBaselineWailsFixture) requireTracked(ctx context.Context, t *testing.T, resolved ResolvedReference, request, forged sdkresource.ActionRequest, mark actionBaselineCounts) {
	t.Helper()
	sub, err := f.activity.Subscribe(f.owner)
	require.NoError(t, err)
	_, err = f.activity.Attach(f.owner, sub.ID)
	require.NoError(t, err)
	input := sdkactivity.StartResourceActionRequest{
		PluginID: actionBaselinePlugin, Request: request, Presentation: sdkactivity.Presentation{Title: request.ExpectedDescriptor.Label},
		TargetID: resolved.TargetID, Representation: resolved.Representation,
	}
	encoded := encodeActionBaselineWails(t, input)
	_, err = f.activity.StartResourceAction(ctx, encoded)
	require.Error(t, err, "activity actions require a native window")
	input.Request = forged
	_, err = f.activity.StartResourceAction(f.owner, encodeActionBaselineWails(t, input))
	require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
	require.Zero(t, f.wire.since(mark), "unadmitted activity requests must not reach the plugin")

	accepted, err := f.activity.StartResourceAction(f.owner, encoded)
	require.NoError(t, err)
	require.NotEmpty(t, accepted.ID)
	close(f.complete)
	for {
		snapshot, attachErr := f.activity.Attach(f.owner, sub.ID)
		require.NoError(t, attachErr)
		require.Len(t, snapshot.Records, 1)
		record := snapshot.Records[0]
		if record.FinishedAt != "" {
			require.Equal(t, accepted.ID, record.ID)
			require.NotNil(t, record.Task)
			require.Equal(t, string(sdkaction.OutcomeSucceeded), record.Task.State)
			require.Nil(t, record.Data)
			require.NotContains(t, encodeActionBaselineWails(t, record), actionBaselineReason)
			break
		}
		_, waitErr := actionBaselineReceive(ctx, f.activityChanged)
		require.NoError(t, waitErr)
	}
	_, err = f.activity.Attach(f.other, sub.ID)
	require.Error(t, err, "a foreign window must not attach the activity subscription")
	require.Empty(t, f.events.EventsWithKey("action/stream/"), "private tracked work has no public resource stream")
}

func (f actionBaselineWailsFixture) requireStream(t *testing.T, request, forged sdkresource.ActionRequest) {
	t.Helper()
	_, err := f.resource.StreamAction(f.owner, actionBaselinePlugin, encodeActionBaselineWails(t, forged))
	require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
	id, err := f.resource.StreamAction(f.owner, actionBaselinePlugin, encodeActionBaselineWails(t, request))
	require.NoError(t, err)
	ready, err := f.resource.AttachStreamAction(f.owner, id)
	require.NoError(t, err)
	require.Equal(t, sdkaction.EventReady, ready.Event.Type)
	topic := "action/stream/" + id
	close(f.complete)
	notification := f.events.WaitForEvent(t, topic, 5*time.Second)
	require.Equal(t, topic, notification.Key)
	require.Empty(t, notification.Data, "stream notifications must not broadcast the result")
	_, err = f.resource.AttachStreamAction(f.other, id)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	terminal, err := f.resource.AttachStreamAction(f.owner, id)
	require.NoError(t, err)
	value, err := actionBaselineOutput(terminal)
	require.NoError(t, err)
	require.Equal(t, actionBaselineResult(), value)
}

func TestActionBaselineWailsBoundary(t *testing.T) {
	for _, lane := range actionBaselineLanes() {
		t.Run(lane.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			catalog := makeActionBaselineCatalog()
			descriptor := lane.descriptor()
			f := newActionBaselineWailsFixture(ctx, t, catalog, descriptor)
			resolved, request := f.warm(t, descriptor, catalog.Types[0].Representations[0].ID)
			forged := request
			forged.OperationID = "renderer-chosen"
			mark := f.wire.since(actionBaselineCounts{})
			switch {
			case lane.tracked:
				f.requireTracked(ctx, t, resolved, request, forged, mark)
			case lane.streaming:
				f.requireStream(t, request, forged)
			default:
				_, err := f.resource.Action(f.owner, actionBaselinePlugin, encodeActionBaselineWails(t, forged))
				require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)
				value, err := f.resource.Action(f.owner, actionBaselinePlugin, encodeActionBaselineWails(t, request))
				require.NoError(t, err)
				require.Equal(t, actionBaselineResult(), value)
			}
			require.Equal(t, lane.dispatches(), f.wire.since(mark), "include every warm RPC, including readiness, discovery and feature negotiation")
			if !lane.tracked {
				activities, err := f.activity.Snapshot(f.owner)
				require.NoError(t, err)
				require.Empty(t, activities.Records, "quiet reads must not create activities through Wails")
			}
		})
	}
}

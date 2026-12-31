package plugin

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func activityObserverService(t *testing.T) *hostactivity.Service {
	t.Helper()
	state, err := appstate.New(appstate.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	// The state directory holds a lock file that Windows cannot remove while the
	// service is open: the test's directory is removed after this cleanup runs.
	t.Cleanup(func() {
		if closeErr := state.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	service, err := hostactivity.NewService(state.RootDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func navigationPresentation(pluginID string) resourcev2.ActivityPresentation {
	return resourcev2.ActivityPresentation{
		Title: "Work",
		Actions: []resourcev2.ActivityAction{{
			ID: "view", Kind: "navigate-resource", Label: "View resource",
			Target: &resourcev2.ResourceNavigationIntent{
				PluginID: pluginID, TargetID: "target", Representation: "default",
				Route: resourcev2.AccessRoute{Connection: "connection"},
				Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
					Provider: pluginID, Authority: "authority", Type: "resource", ID: "object",
				}},
			},
		}},
	}
}

type wiredActivityController struct {
	resource.Controller
	hub *actions.Hub
}

func (c wiredActivityController) SetRecorder(recorder actions.Recorder) { c.hub.SetRecorder(recorder) }

type wiredActivityProvider struct {
	invoke func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error)
}

func (p wiredActivityProvider) GetActions(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
	return []sdkaction.Descriptor{{ID: "restart", Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite}}, nil
}

func (p wiredActivityProvider) Action(ctx context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	return p.invoke(ctx, request)
}

func (wiredActivityProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions}}, nil
}

func (p wiredActivityProvider) ActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return p.Action(ctx, request)
}

type cancellableWiredActivityProvider struct {
	wiredActivityProvider
	stopRequests chan<- string
}

func (p cancellableWiredActivityProvider) GetActions(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	descriptors, err := p.wiredActivityProvider.GetActions(ctx, route, typ)
	descriptors[0].Cancellation = sdkaction.CancellationStop
	return descriptors, err
}

func (p cancellableWiredActivityProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureActionCancellation}}, nil
}

func (p cancellableWiredActivityProvider) CancelAction(_ context.Context, id string) (bool, error) {
	p.stopRequests <- id
	return false, nil
}

type wiredActivityHost struct {
	*invocation.Boundary
	lifetime context.Context
	provider any
}

func (h wiredActivityHost) Acquire(ctx context.Context, _ string, _ resourcev2.AccessRoute) (actions.Source, func(), error) {
	stamp := actions.Stamp{Generation: h.lifetime, Revision: "rev", Binding: "bound"}
	return actions.Source{
		Context: ctx, Lifetime: h.lifetime, Provider: h.provider,
		Stamp: func(context.Context) (actions.Stamp, error) { return stamp, h.lifetime.Err() },
		Load: func(context.Context, string) (actions.Catalog, error) {
			return actions.Catalog{
				Stamp: stamp, Authorities: map[string]string{"resource": "authority"},
				Resource: resourcev2.Catalog{
					Provider: "alpha", Revision: stamp.Revision, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}},
					Types: []resourcev2.ResourceType{{
						Type: "resource", DisplayName: "Resource",
						IdentityDimensions: []resourcev2.Dimension{}, QueryDimensions: []resourcev2.Dimension{},
						Representations: []resourcev2.Representation{{ID: "default", Revision: "v1"}},
						Capabilities:    []resourcev2.Capability{{Operation: resourcev2.OperationAction}},
					}},
				},
			}, h.lifetime.Err()
		},
		Verify: func(context.Context, actions.Catalog) error { return h.lifetime.Err() },
	}, func() {}, nil
}

func (h wiredActivityHost) Finish(ctx context.Context, err *error) {
	if *err == nil {
		*err = ctx.Err()
	}
	if *err != nil {
		request, _ := invocation.FromContext(ctx)
		*err = apperror.ForResource(*err, request.ID())
	}
}

func (h wiredActivityHost) Log(context.Context, logging.Level, string, ...logging.Field) {}

func (h wiredActivityHost) PreviewWithholds(context.Context, string, resourcev2.ActionRequest, resourcev2.ResourceType) (func(sdkaction.Preview) []bool, error) {
	return nil, nil
}

const wiredActivityArgument = "private-action-argument"
const wiredActivityResult = "private-action-result"

type activityDispatch struct {
	request resourcev2.ActionRequest
	file    []byte
	err     error
}

type wiredActivityAction struct {
	hub        *actions.Hub
	service    *hostactivity.Service
	root       *appstate.ScopedRoot
	manager    *pluginManager
	dispatched chan activityDispatch
	finished   chan sdkactivity.Record
	release    chan struct{}
	retire     context.CancelFunc
}

func newWiredActivityAction(t *testing.T, outcomeErr error, stopRequests chan<- string) *wiredActivityAction {
	t.Helper()
	f := &wiredActivityAction{
		root: appstate.NewTestService(t).RootDir(), dispatched: make(chan activityDispatch, 4),
		finished: make(chan sdkactivity.Record, 4), release: make(chan struct{}),
	}
	service, err := hostactivity.NewService(f.root, func(_ string, change hostactivity.Change) {
		for _, record := range change.Records {
			if record.FinishedAt != "" {
				f.finished <- record.Record
			}
		}
	})
	require.NoError(t, err)
	f.service = service
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })
	sub, err := service.Subscribe("wired-action-test")
	require.NoError(t, err)
	_, err = service.Attach("wired-action-test", sub.ID)
	require.NoError(t, err)

	generation, retire := context.WithCancel(context.Background())
	f.retire = retire
	t.Cleanup(retire)
	provider := wiredActivityProvider{invoke: func(ctx context.Context, req resourcev2.ActionRequest) (resourcev2.Value, error) {
		file, readErr := f.root.ReadFile("activity-history.json")
		f.dispatched <- activityDispatch{request: req, file: file, err: readErr}
		select {
		case <-f.release:
			return resourcev2.Value{Kind: "string", String: wiredActivityResult}, outcomeErr
		case <-ctx.Done():
			return resourcev2.Value{}, ctx.Err()
		}
	}}
	host := wiredActivityHost{Boundary: invocation.NewBoundary(nil), lifetime: generation, provider: provider}
	if stopRequests != nil {
		host.provider = cancellableWiredActivityProvider{wiredActivityProvider: provider, stopRequests: stopRequests}
	}
	f.manager = joined(&pluginManager{logger: logging.NewNop(), emitter: resource.NoopEmitter{}})
	f.hub = actions.New(host, nil)
	t.Cleanup(f.hub.Runs().StopAll)
	ConfigureActivities(f.manager, wiredActivityController{hub: f.hub}, f.service, nil)
	return f
}

func (f *wiredActivityAction) start(t *testing.T) (sdkactivity.Record, error) {
	t.Helper()
	presentation := navigationPresentation("alpha")
	target := presentation.Actions[0].Target
	return f.hub.StartResourceAction(invocation.HostContext(t.Context()), sdkactivity.StartResourceActionRequest{
		PluginID: "alpha", Presentation: presentation,
		Request: resourcev2.ActionRequest{
			Route: target.Route, Reference: target.Reference, Action: "restart",
			Input: resourcev2.Value{Kind: "string", String: wiredActivityArgument},
		},
	})
}

func TestConfiguredActivityDoesNotExposeGenericCancellationForNativeMutation(t *testing.T) {
	stopRequests := make(chan string, 1)
	f := newWiredActivityAction(t, nil, stopRequests)
	accepted, err := f.start(t)
	require.NoError(t, err)
	require.Equal(t, "unsupported", accepted.Task.Cancellation)
	require.Empty(t, accepted.Task.CancelEffect)

	dispatch := activityTestReceive(t, f.dispatched)
	require.NoError(t, dispatch.err)
	require.Equal(t, accepted.ID, dispatch.request.OperationID)
	_, err = f.service.RequestCancellation(accepted.ID)
	require.Error(t, err)
	require.Empty(t, stopRequests, "generic activity cancel must not reach the provider")
	require.Empty(t, f.finished, "rejecting cancellation must not end observation")

	close(f.release)
	finished := activityTestReceive(t, f.finished)
	require.Equal(t, accepted.ID, finished.ID)
	require.Equal(t, "succeeded", finished.Task.State)
}

func activityTestReceive[T any](t *testing.T, events <-chan T) T {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for action observation")
		var zero T
		return zero
	}
}

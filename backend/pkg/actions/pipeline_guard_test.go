package actions

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const pipelineGuardPlugin = "p1"

type pipelineGuardProvider struct {
	*registryTestProvider
	dispatches atomic.Int32
	replyErr   error
	stream     func(chan<- actionStreamEvent) error
	// ordinary leaves the prepared lane unstated, for the tests of the dispatch-time lookup that only the ordinary lane has.
	ordinary bool
}

func (p *pipelineGuardProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	if p.ordinary {
		return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureStreamingActions}}, nil
	}
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureStreamingActions}}, nil
}

func (p *pipelineGuardProvider) ActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return p.Action(ctx, request)
}

func (p *pipelineGuardProvider) StreamActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType, out chan<- actionStreamEvent) error {
	return p.StreamAction(ctx, request, out)
}

func (p *pipelineGuardProvider) Action(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
	p.dispatches.Add(1)
	return resourcev2.Value{Kind: "null"}, p.replyErr
}

func (p *pipelineGuardProvider) StreamAction(_ context.Context, _ resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
	p.dispatches.Add(1)
	if p.stream != nil {
		return p.stream(out)
	}
	out <- actionStreamEvent{Type: sdkaction.EventReady}
	out <- actionStreamEvent{Type: sdkaction.EventComplete}
	return nil
}

func newPipelineGuardHub(t *testing.T, fixture *registryFixture, authorizer invocation.Authorizer) (*Hub, *pipelineGuardProvider, context.Context) {
	t.Helper()
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	provider := &pipelineGuardProvider{registryTestProvider: &fixture.p}
	source := fixture.source(ctx)
	source.Provider = provider
	hub := New(diagnosticHost{boundary: invocation.NewBoundary(authorizer), source: source}, nil)
	t.Cleanup(hub.Runs().StopAll)
	return hub, provider, ctx
}

func pipelineGuardRequest(fixture *registryFixture) resourcev2.ActionRequest {
	request := fixture.request()
	request.Route.Connection = "conn-1"
	return request
}

func usePipelineGuardRecorder(t *testing.T, hub *Hub) *hostactivity.Service {
	t.Helper()
	service, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	hub.SetRecorder(NewRecorder(service, nil, nil))
	t.Cleanup(func() {
		hub.Runs().StopAll()
		require.NoError(t, service.Shutdown())
	})
	return service
}

func requirePipelineCode(t *testing.T, err error, code string) {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.Equal(t, code, app.Code)
}

func TestOrdinaryActionDispatchRejectsChangedEffectWithoutReplay(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		name := "unary"
		if streaming {
			name = "stream"
		}
		t.Run(name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Streaming = streaming
			hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
			provider.ordinary = true
			request := pipelineGuardRequest(fixture)
			_, err := hub.GetActions(ctx, pipelineGuardPlugin, request.Route, request.TypeTarget.Type)
			require.NoError(t, err)
			// The route revision did not change. The ordinary provider ignores
			// ExpectedDescriptor and would now dispatch a write without a record.
			fixture.list[0].Effect = sdkaction.EffectWrite
			if streaming {
				_, err = hub.StreamAction(ctx, pipelineGuardPlugin, request)
			} else {
				_, err = hub.Action(ctx, pipelineGuardPlugin, request)
			}
			requirePipelineCode(t, err, "RESET_REQUIRED")
			require.Zero(t, provider.dispatches.Load())
		})
	}
}

func TestStagedOrdinaryActionRejectsRemovedCatalogCapability(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	provider.ordinary = true
	service := usePipelineGuardRecorder(t, hub)
	terminal := make(chan ActionSnapshot, 1)
	_, start, err := hub.PrepareActivityAction(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture), func(snapshot ActionSnapshot) { terminal <- snapshot })
	require.NoError(t, err)
	require.NotNil(t, start)
	fixture.catalog.Resource.Types[0].Capabilities = nil
	start()
	select {
	case snapshot := <-terminal:
		require.Equal(t, sdkaction.EventError, snapshot.Event.Type)
		require.Equal(t, "RESET_REQUIRED", snapshot.Event.Error.Code)
	case <-time.After(time.Second):
		t.Fatal("staged attempt never reported its admission failure")
	}
	require.Zero(t, provider.dispatches.Load())
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeFailed), records[0].Task.State)
}

func TestTrackedStreamRequiresStreamAuthorityBeforeRecording(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	fixture.list[0].Streaming = true
	authorizer := invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
		if operation == "resource.StreamAction" {
			return errors.New("streams denied")
		}
		return nil
	})
	hub, provider, ctx := newPipelineGuardHub(t, fixture, authorizer)
	service := usePipelineGuardRecorder(t, hub)
	_, err := hub.StartResourceAction(ctx, sdkactivity.StartResourceActionRequest{
		PluginID: pipelineGuardPlugin, Request: pipelineGuardRequest(fixture), Presentation: sdkactivity.Presentation{Title: "Change resource"},
	})
	requirePipelineCode(t, err, "FORBIDDEN")
	require.Zero(t, provider.dispatches.Load())
	require.Empty(t, service.Snapshot().Records)
}

func TestReadyStreamResetRefreshesActionDiscovery(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Streaming = true
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	provider.stream = func(out chan<- actionStreamEvent) error {
		out <- actionStreamEvent{Type: sdkaction.EventReady}
		out <- actionStreamEvent{Type: sdkaction.EventError, Error: &resourcev2.ResourceOperationError{Code: "RESET_REQUIRED", Message: "The action catalog changed."}}
		return nil
	}
	request := pipelineGuardRequest(fixture)

	terminal := make(chan ActionSnapshot, 1)
	_, err := hub.AdoptStreamAction(ctx, pipelineGuardPlugin, request, func(snapshot ActionSnapshot) {
		if snapshot.Terminal {
			terminal <- snapshot
		}
	})
	require.NoError(t, err)
	select {
	case snapshot := <-terminal:
		require.Equal(t, sdkaction.EventError, snapshot.Event.Type)
		require.Equal(t, "RESET_REQUIRED", snapshot.Event.Error.Code)
	case <-time.After(time.Second):
		t.Fatal("ready stream did not deliver its reset")
	}

	requireReloadedPipelineRoute(ctx, t, hub, fixture, request)
	require.EqualValues(t, 1, provider.dispatches.Load())
}

func requireReloadedPipelineRoute(ctx context.Context, t *testing.T, hub *Hub, fixture *registryFixture, request resourcev2.ActionRequest) {
	t.Helper()
	// The reset is the only notification. New discovery must not reuse the
	// earlier route catalog, which does not contain this type.
	added := fixture.catalog.Resource.Types[0]
	added.Type, added.DisplayName = "replacement", "Replacement"
	fixture.catalog.Resource.Types = append(fixture.catalog.Resource.Types, added)
	fixture.catalog.Authorities[added.Type] = "replacement-authority"
	list, err := hub.GetActions(ctx, pipelineGuardPlugin, request.Route, added.Type)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, request.Action, list[0].ID)
}

// This client has prepared methods but has not negotiated their support with
// the older server. Requests must use the legacy wire path.
type legacyPipelineGuardProvider struct{ *pipelineGuardProvider }

func (legacyPipelineGuardProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{
		resourcev2.FeatureActionCatalog,
		resourcev2.FeatureStreamingActions,
	}}, nil
}

func (legacyPipelineGuardProvider) ActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (resourcev2.Value, error) {
	return resourcev2.Value{}, errors.New("legacy server cannot dispatch prepared actions")
}

func (legacyPipelineGuardProvider) StreamActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType, chan<- actionStreamEvent) error {
	return errors.New("legacy server cannot dispatch prepared actions")
}

func TestLegacyActionResetKeepsUncertainOutcome(t *testing.T) {
	for _, test := range []struct {
		name          string
		rejectLocally bool
		ready         bool
		stream        func(chan<- actionStreamEvent, *resourcev2.ResourceOperationError) error
	}{
		{name: "unary reply"},
		{name: "local admission", rejectLocally: true},
		{name: "pre-ready reply", stream: func(_ chan<- actionStreamEvent, reset *resourcev2.ResourceOperationError) error {
			return reset
		}},
		{name: "post-ready reply", ready: true, stream: func(out chan<- actionStreamEvent, reset *resourcev2.ResourceOperationError) error {
			out <- actionStreamEvent{Type: sdkaction.EventReady}
			return reset
		}},
		{name: "terminal event", ready: true, stream: func(out chan<- actionStreamEvent, reset *resourcev2.ResourceOperationError) error {
			out <- actionStreamEvent{Type: sdkaction.EventReady}
			out <- actionStreamEvent{Type: sdkaction.EventError, Error: reset}
			return nil
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Streaming = test.stream != nil
			fixture.list[0].Effect = sdkaction.EffectWrite
			hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
			host, ok := hub.host.(diagnosticHost)
			require.True(t, ok)
			host.source.Provider = legacyPipelineGuardProvider{provider}
			hub.host = host
			service := usePipelineGuardRecorder(t, hub)
			request := pipelineGuardRequest(fixture)
			reset := &resourcev2.ResourceOperationError{Code: "RESET_REQUIRED", Message: "The action catalog changed."}
			if test.rejectLocally {
				_, err := hub.GetActions(ctx, pipelineGuardPlugin, request.Route, request.TypeTarget.Type)
				require.NoError(t, err)
				fixture.list[0].Effect = sdkaction.EffectRead
			}

			if test.stream == nil {
				provider.replyErr = reset
				_, err := hub.Action(ctx, pipelineGuardPlugin, request)
				requirePipelineCode(t, err, "RESET_REQUIRED")
			} else {
				provider.stream = func(out chan<- actionStreamEvent) error { return test.stream(out, reset) }
				requireUnknownLegacyStreamReset(ctx, t, hub, request, test.ready)
			}

			records := service.Snapshot().Records
			require.Len(t, records, 1)
			if test.rejectLocally {
				require.Equal(t, string(sdkaction.OutcomeFailed), records[0].Task.State)
				require.Zero(t, provider.dispatches.Load())
			} else {
				require.Equal(t, string(sdkaction.OutcomeUnknown), records[0].Task.State)
				require.EqualValues(t, 1, provider.dispatches.Load())
			}
			requireReloadedPipelineRoute(ctx, t, hub, fixture, request)
		})
	}
}

func requireUnknownLegacyStreamReset(ctx context.Context, t *testing.T, hub *Hub, request resourcev2.ActionRequest, ready bool) {
	t.Helper()
	terminal := make(chan ActionSnapshot, 1)
	_, err := hub.AdoptStreamAction(ctx, pipelineGuardPlugin, request, func(snapshot ActionSnapshot) {
		if snapshot.Terminal {
			terminal <- snapshot
		}
	})
	if ready {
		require.NoError(t, err)
	} else {
		requirePipelineCode(t, err, "RESET_REQUIRED")
	}
	select {
	case snapshot := <-terminal:
		require.Equal(t, sdkaction.EventUnknown, snapshot.Event.Type)
		require.Equal(t, "RESET_REQUIRED", snapshot.Event.Error.Code)
	case <-time.After(time.Second):
		t.Fatal("legacy stream did not report its terminal outcome")
	}
}

type lostActionResultError struct{ error }

func (e lostActionResultError) Unwrap() error            { return e.error }
func (lostActionResultError) ActionOutcomeUnknown() bool { return true }

func TestActionRecordsOnlyConfirmedTerminalOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want sdkaction.Outcome
	}{
		{"invalid result", lostActionResultError{resourcev2.NewError("INVALID_REQUEST", "Malformed result.")}, sdkaction.OutcomeUnknown},
		{"internal", resourcev2.NewError("INTERNAL", ""), sdkaction.OutcomeUnknown},
		{"unconfirmed cancellation", context.Canceled, sdkaction.OutcomeUnknown},
		{"confirmed cancellation", resourcev2.NewError("CANCELLED", ""), sdkaction.OutcomeCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Effect = sdkaction.EffectWrite
			hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
			service := usePipelineGuardRecorder(t, hub)
			provider.replyErr = tc.err
			_, err := hub.Action(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture))
			require.Error(t, err)
			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.False(t, problem.NotDispatched)
			var unobserved interface{ ActionOutcomeUnknown() bool }
			if tc.want == sdkaction.OutcomeUnknown {
				require.ErrorAs(t, err, &unobserved)
				require.True(t, unobserved.ActionOutcomeUnknown())
			} else {
				require.NotErrorAs(t, err, &unobserved)
			}
			require.EqualValues(t, 1, provider.dispatches.Load())
			records := service.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, string(tc.want), records[0].Task.State)
		})
	}
}

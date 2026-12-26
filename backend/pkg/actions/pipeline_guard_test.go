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
	// unprepared leaves prepared dispatch unstated, as a plugin that did not negotiate it.
	unprepared bool
	// onAction runs inside the plugin's one unary call.
	onAction func(context.Context)
}

func (p *pipelineGuardProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	if p.unprepared {
		return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureStreamingActions}}, nil
	}
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{
		resourcev2.FeaturePreparedActions, resourcev2.FeatureStreamingActions, resourcev2.FeatureActionPreview,
	}}, nil
}

// The dry run of a fix: it changes nothing that is listed, and names the revision that the write is held to. Only a descriptor that
// declares a dry run is asked for one.
func (p *pipelineGuardProvider) PreviewActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (sdkaction.Preview, error) {
	return sdkaction.Preview{Changes: []sdkaction.Change{}, Warnings: []string{}, Blockers: []string{}, Revision: "r1"}, nil
}

// declaresDryRun is a descriptor of an action that a fix run can be held to.
func declaresDryRun(d *sdkaction.Descriptor) { d.Preview = sdkaction.PreviewDryRun }

func (p *pipelineGuardProvider) ActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return p.Action(ctx, request)
}

func (p *pipelineGuardProvider) StreamActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType, out chan<- actionStreamEvent) error {
	return p.StreamAction(ctx, request, out)
}

func (p *pipelineGuardProvider) Action(ctx context.Context, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
	p.dispatches.Add(1)
	if p.onAction != nil {
		p.onAction(ctx)
	}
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

const cannotRunActions = "This plugin cannot run actions with this version of Omniview. Update the plugin."

// A plugin that did not state prepared dispatch verifies no pin, so nothing of it is run, asked about or recorded.
func TestAProviderThatDidNotStatePreparedDispatchRunsNothing(t *testing.T) {
	for name, lane := range map[string]struct{ streaming, tracked bool }{
		"unary":   {streaming: false, tracked: false},
		"stream":  {streaming: true, tracked: false},
		"tracked": {streaming: false, tracked: true},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			requireActionConsent(fixture, lane.streaming, sdkaction.EffectWrite)
			hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
			provider.unprepared = true
			service := usePipelineGuardRecorder(t, hub)
			person := &countedApprover{approved: true}
			hub.SetBroker(NewBroker(person))

			_, err := runConsentLane(ctx, hub, pipelineGuardRequest(fixture), lane.streaming, lane.tracked)

			requirePipelineCode(t, err, "UNSUPPORTED")
			require.ErrorContains(t, err, cannotRunActions)
			require.Zero(t, provider.dispatches.Load())
			require.Zero(t, person.asked.Load())
			require.Empty(t, service.Snapshot().Records)
		})
	}
}

func TestAProviderThatDidNotStatePreparedDispatchPreviewsNothing(t *testing.T) {
	r := newPreviewRig(t, automationAuthorizer())
	r.provider.features = resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureActionPreview}}
	r.request.ExpectedDescriptor = &r.list[0]

	_, _, err := r.hub.Preview(previewWindow(t), pipelineGuardPlugin, r.request)

	requirePipelineCode(t, err, "UNSUPPORTED")
	require.ErrorContains(t, err, cannotRunActions)
	require.Zero(t, r.provider.calls)
}

// preparedOnlyProvider implements the prepared methods and none of the ordinary ones, which the host calls no more.
type preparedOnlyProvider struct{ base *registryTestProvider }

func (p preparedOnlyProvider) Catalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	return p.base.Catalog(ctx, request)
}

func (p preparedOnlyProvider) GetActions(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	return p.base.GetActions(ctx, route, typ)
}

func (preparedOnlyProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureStreamingActions, resourcev2.FeatureActionPreview}}, nil
}

func (preparedOnlyProvider) ActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (resourcev2.Value, error) {
	return resourcev2.Value{Kind: "null"}, nil
}

func (preparedOnlyProvider) StreamActionPrepared(_ context.Context, _ resourcev2.ActionRequest, _ resourcev2.ResourceType, out chan<- actionStreamEvent) error {
	out <- actionStreamEvent{Type: sdkaction.EventReady}
	out <- actionStreamEvent{Type: sdkaction.EventComplete}
	return nil
}

func (preparedOnlyProvider) PreviewActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (sdkaction.Preview, error) {
	return sdkaction.Preview{}, nil
}

func TestAProviderWithThePreparedMethodsAloneStreamsAndPreviews(t *testing.T) {
	t.Run("stream", func(t *testing.T) {
		fixture := newRegistryFixture(t, 1, 1)
		fixture.list[0].Streaming = true
		hub, _, ctx := newPipelineGuardHub(t, fixture, nil)
		usePipelineProvider(t, hub, preparedOnlyProvider{base: &fixture.p})

		_, err := hub.StreamAction(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture))

		require.NoError(t, err)
	})
	t.Run("preview", func(t *testing.T) {
		r := newPreviewRig(t, automationAuthorizer())
		usePipelineProvider(t, r.hub, preparedOnlyProvider{base: r.provider.registryTestProvider})
		r.request.ExpectedDescriptor = &r.list[0]

		_, _, err := r.hub.Preview(previewWindow(t), pipelineGuardPlugin, r.request)

		require.NoError(t, err)
	})
}

func usePipelineProvider(t *testing.T, hub *Hub, provider any) {
	t.Helper()
	host, ok := hub.host.(diagnosticHost)
	require.True(t, ok)
	host.source.Provider = provider
	hub.host = host
}

// A listing that takes no execution of the catalog, as an agent's grouped call reads it, is held to the same rule.
func TestARetainedDiscoveryListsNoActionThatCannotRun(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 2)
	source := fixture.source(t.Context())
	source.Provider = &pipelineGuardProvider{registryTestProvider: &fixture.p, unprepared: true}
	source.Discovery = true
	request := fixture.request()
	registry := NewRegistry()

	retained, err := registry.List(t.Context(), source, registryTestPlugin, request.Route, request.TypeTarget.Type)
	require.NoError(t, err)
	unrecorded, err := registry.listUnrecorded(t.Context(), source, registryTestPlugin, request.Route, request.TypeTarget.Type)
	require.NoError(t, err)

	require.Empty(t, retained)
	require.Empty(t, unrecorded)
}

func TestAProviderThatDidNotStatePreparedDispatchListsNoAction(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 2)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	provider.unprepared = true
	request := pipelineGuardRequest(fixture)

	list, err := hub.GetActions(ctx, pipelineGuardPlugin, request.Route, request.TypeTarget.Type)

	require.NoError(t, err)
	require.Empty(t, list)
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
		PluginID: pipelineGuardPlugin, Request: pipelineGuardRequest(fixture), Presentation: resourcev2.ActivityPresentation{Title: "Change resource"},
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
		{"confirmed cancellation", resourcev2.WriteRefused(resourcev2.NewError("CANCELLED", "")), sdkaction.OutcomeCancelled},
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

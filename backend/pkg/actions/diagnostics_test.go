package actions

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

type readLifecycleHost struct {
	Host
	levels []logging.Level
}

func (h *readLifecycleHost) Log(_ context.Context, level logging.Level, message string, _ ...logging.Field) {
	if message == "resource action lifecycle" {
		h.levels = append(h.levels, level)
	}
}

func TestReadBindingRunsLogAtDebugWithoutActivityRows(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	hub, _, ctx := newPipelineGuardHub(t, fixture, nil)
	host := &readLifecycleHost{Host: hub.host}
	hub.host = host
	service := usePipelineGuardRecorder(t, hub)
	request := pipelineGuardRequest(fixture)
	for range 2 {
		_, err := hub.Action(WithReadBinding(ctx), pipelineGuardPlugin, request)
		require.NoError(t, err)
	}
	_, err := hub.Action(ctx, pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.Equal(t, []logging.Level{logging.LevelDebug, logging.LevelDebug, logging.LevelInfo}, host.levels)
	require.Empty(t, service.Snapshot().Records)
}

func TestActionDiagnosticDoesNotExportInputOrProviderError(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	hub, provider, _ := newPipelineGuardHub(t, fixture, nil)
	recorder := captureActionSpans(t, hub)
	request := pipelineGuardRequest(fixture)
	request.Input.Map["name"] = resourcev2.Value{Kind: "string", String: "secret-input"}
	provider.replyErr = resourcev2.NewError("FORBIDDEN", "secret-provider-message")

	_, err := hub.Action(invocation.HostContext(t.Context()), pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "FORBIDDEN")
	require.EqualValues(t, 1, provider.dispatches.Load())

	root := requireActionSpan(t, recorder, "resource.Action", "")
	dispatch := requireActionSpan(t, recorder, "resource.action.dispatch", "")
	require.Equal(t, root.SpanContext(), dispatch.Parent())
	require.Equal(t, "forbidden", dispatch.Status().Description)
	require.Equal(t, "error", diagnosticAttribute(dispatch, "omniview.outcome"))
	require.Equal(t, request.Action, diagnosticAttribute(root, "action"))
	require.Contains(t, root.Attributes(), telemetryutil.ConnectionID(request.Route.Connection))
	for _, span := range recorder.Ended() {
		for _, attr := range span.Attributes() {
			require.NotContains(t, []string{"connection_id", "resource_id"}, string(attr.Key), "span %s carries a raw identifier", span.Name())
		}
		require.NotContains(t, []string{"resource.action.record", "resource.action.first_event"}, span.Name())
		text := fmt.Sprint(span.Attributes(), span.Events(), span.Status())
		require.NotContains(t, text, "secret-input")
		require.NotContains(t, text, "secret-provider-message")
	}
	require.Equal(t, "PROVIDER_ERROR", telemetryutil.ErrorClass(errors.New("secret error")))
}

func TestActionStageFilterSkipsStagesWithoutChangingExecution(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	hub, provider, _ := newPipelineGuardHub(t, fixture, nil)
	service := usePipelineGuardRecorder(t, hub)
	spans := captureActionSpans(t, hub)
	hub.SetTraceStageFilter(func(trace.TracerProvider) bool { return false })

	_, err := hub.Action(invocation.HostContext(t.Context()), pipelineGuardPlugin, pipelineGuardRequest(fixture))
	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, "succeeded", records[0].Task.State)
	requireActionSpan(t, spans, "resource.Action", "")
	for _, span := range spans.Ended() {
		require.False(t, strings.HasPrefix(span.Name(), "resource.action."), span.Name())
	}
}

func TestActionStagesCloseWhenConfirmationIsCanceled(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectDestructive)
	authorized := make(chan time.Time, 1)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error {
		select {
		case authorized <- time.Now():
		default:
		}
		return nil
	}))
	service := usePipelineGuardRecorder(t, hub)
	presented, _ := holdActionConsent(hub)
	recorder := captureActionSpans(t, hub)
	hub.broker.tracer = hub.tracer

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := hub.Action(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture))
		done <- err
	}()
	at := receiveConsentTest(t, authorized)
	receiveConsentTest(t, presented)
	policy := requireActionSpan(t, recorder, "resource.action.policy", "")
	resolve := requireActionSpan(t, recorder, "resource.action.resolve", "")
	begin := requireActionSpan(t, recorder, "resource.action.record", "begin")
	require.False(t, policy.StartTime().After(at))
	require.False(t, policy.EndTime().Before(at))
	for _, span := range recorder.Ended() {
		require.NotEqual(t, "resource.action.confirm_wait", span.Name())
	}

	cancel()
	requirePipelineCode(t, receiveConsentTest(t, done), "CANCELLED")
	wait := requireActionSpan(t, recorder, "resource.action.confirm_wait", "")
	terminal := requireActionSpan(t, recorder, "resource.action.record", "terminal")
	root := requireActionSpan(t, recorder, "resource.Action", "")
	for _, stage := range []sdktrace.ReadOnlySpan{policy, resolve, begin, wait, terminal} {
		require.Equal(t, root.SpanContext(), stage.Parent(), stage.Name())
	}
	require.Equal(t, "cancelled", diagnosticAttribute(wait, "outcome"))
	require.Equal(t, "success", diagnosticAttribute(terminal, "omniview.outcome"))
	require.False(t, policy.EndTime().After(wait.StartTime()))
	require.False(t, resolve.EndTime().After(wait.StartTime()))
	require.False(t, begin.EndTime().After(wait.StartTime()))
	require.False(t, wait.EndTime().After(terminal.StartTime()))
	require.Zero(t, provider.dispatches.Load())
	for _, span := range recorder.Ended() {
		require.NotEqual(t, "resource.action.dispatch", span.Name())
	}
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, "cancelled", records[0].Task.State)
}

func TestStreamActionSpanCoversProducerLifetime(t *testing.T) {
	entered := make(chan time.Time, 1)
	sendReady := make(chan struct{})
	allowReady := sync.OnceFunc(func() { close(sendReady) })
	defer allowReady()
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	hub := newDiagnosticHub(t, func(_ context.Context, _ resourcev2.ActionRequest, events chan<- actionStreamEvent) error {
		entered <- time.Now()
		<-sendReady
		events <- actionStreamEvent{Type: sdkaction.EventReady}
		<-release
		return context.Canceled
	})
	recorder := captureActionSpans(t, hub)
	ctx := invocation.HostContext(t.Context())
	opened := make(chan error, 1)
	go func() {
		_, err := hub.StreamAction(ctx, "p1", diagnosticRequest("opaque", "restart"))
		opened <- err
	}()
	started := receiveConsentTest(t, entered)
	for _, span := range recorder.Ended() {
		require.NotContains(t, []string{"resource.action.first_event", "resource.action.dispatch", "resource.StreamAction"}, span.Name())
	}
	released := time.Now()
	allowReady()
	require.NoError(t, receiveConsentTest(t, opened))

	first := requireActionSpan(t, recorder, "resource.action.first_event", "")
	require.Equal(t, "success", diagnosticAttribute(first, "omniview.outcome"))
	require.False(t, first.StartTime().After(started))
	require.False(t, first.EndTime().Before(released))
	for _, span := range recorder.Ended() {
		require.NotContains(t, []string{"resource.action.dispatch", "resource.StreamAction"}, span.Name())
	}

	unblock()
	require.Eventually(t, func() bool {
		for _, span := range recorder.Ended() {
			if span.Name() == "resource.StreamAction" {
				return diagnosticAttribute(span, "outcome") == "canceled"
			}
		}
		return false
	}, 2*time.Second, time.Millisecond)
	producer := requireActionSpan(t, recorder, "resource.StreamAction", "")
	dispatch := requireActionSpan(t, recorder, "resource.action.dispatch", "")
	require.Equal(t, producer.SpanContext(), first.Parent())
	require.Equal(t, producer.SpanContext(), dispatch.Parent())
	require.Equal(t, "canceled", diagnosticAttribute(dispatch, "omniview.outcome"))
	require.False(t, dispatch.StartTime().After(started))
	require.False(t, dispatch.EndTime().Before(first.EndTime()))
}

func TestStreamActionSpanWaitsForTerminalObservation(t *testing.T) {
	returned := make(chan struct{})
	observed := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	hub := newDiagnosticHub(t, func(_ context.Context, _ resourcev2.ActionRequest, events chan<- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]) error {
		defer close(returned)
		events <- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]{Type: sdkaction.EventReady}
		events <- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]{Type: sdkaction.EventComplete}
		return nil
	})
	recorder := captureActionSpans(t, hub)
	ctx := invocation.HostContext(context.Background())
	_, err := hub.AdoptStreamAction(ctx, "p1", diagnosticRequest("opaque", "restart"), func(snapshot ActionSnapshot) {
		if snapshot.Terminal {
			close(observed)
			<-release
		}
	})
	require.NoError(t, err)
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("producer did not return")
	}
	select {
	case <-observed:
	case <-time.After(2 * time.Second):
		t.Fatal("terminal event was not observed")
	}
	terminal := requireActionSpan(t, recorder, "resource.action.record", "terminal")
	require.Equal(t, "success", diagnosticAttribute(terminal, "omniview.outcome"))
	for _, span := range recorder.Ended() {
		require.NotEqual(t, "resource.StreamAction", span.Name())
	}
	unblock()
	require.Eventually(t, func() bool {
		for _, span := range recorder.Ended() {
			if span.Name() == "resource.StreamAction" {
				return strings.Contains(fmt.Sprint(span.Events()), "resource.action.terminal")
			}
		}
		return false
	}, 2*time.Second, time.Millisecond)
}

func TestStreamActionSpanEndsAfterAdmissionFailure(t *testing.T) {
	for _, outcome := range []string{"failure", "canceled"} {
		t.Run(outcome, func(t *testing.T) {
			entered := make(chan struct{})
			release := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			hub := newDiagnosticHub(t, func(ctx context.Context, _ resourcev2.ActionRequest, _ chan<- actionStreamEvent) error {
				close(entered)
				if outcome == "canceled" {
					<-release
					return ctx.Err()
				}
				return errors.New("private provider error")
			})
			recorder := captureActionSpans(t, hub)
			ctx, cancel := context.WithCancel(invocation.HostContext(t.Context()))
			defer cancel()
			opened := make(chan error, 1)
			go func() {
				_, err := hub.StreamAction(ctx, "p1", diagnosticRequest("opaque", "restart"))
				opened <- err
			}()
			receiveConsentTest(t, entered)
			if outcome == "canceled" {
				cancel()
			}
			require.Error(t, receiveConsentTest(t, opened))
			first := requireActionSpan(t, recorder, "resource.action.first_event", "")
			require.Equal(t, map[string]string{"canceled": "canceled", "failure": "error"}[outcome], diagnosticAttribute(first, "omniview.outcome"))
			requireActionSpan(t, recorder, "resource.action.record", "terminal")
			unblock()
			require.Eventually(t, func() bool {
				for _, span := range recorder.Ended() {
					if span.Name() == "resource.StreamAction" {
						return diagnosticAttribute(span, "outcome") == outcome
					}
				}
				return false
			}, 2*time.Second, time.Millisecond)

			dispatch := requireActionSpan(t, recorder, "resource.action.dispatch", "")
			require.Equal(t, map[string]string{"canceled": "canceled", "failure": "error"}[outcome], diagnosticAttribute(dispatch, "omniview.outcome"))
			for _, span := range recorder.Ended() {
				require.NotContains(t, fmt.Sprint(span.Attributes(), span.Events(), span.Status()), "private provider error")
			}
		})
	}
}

func TestAgentRecordSpansReportStoreFailureWithoutRepeatingFinish(t *testing.T) {
	hub := New(nil, nil)
	spans := captureActionSpans(t, hub)
	ctx, parent := hub.tracer.Start(t.Context(), "mcp.relay.tools/call")
	endParent := sync.OnceFunc(func() { parent.End() })
	defer endParent()

	root := appstate.NewTestService(t).RootDir()
	service, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })
	history := newTestRunHistory()
	recorder := NewAgentRecorder(service, history)
	req := access.Confirmation{
		PluginID: pipelineGuardPlugin, SessionID: agentTestSession, Effect: string(sdkaction.EffectWrite),
		ArgumentsJSON: `{"password":"private-consent-value"}`, CredentialID: "private-agent-credential",
	}
	ctx, run, err := recorder.Begin(ctx, req)
	require.NoError(t, err)
	ctx, reused, err := recorder.Begin(ctx, req)
	require.NoError(t, err)
	require.Same(t, run, reused)

	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	request := pipelineGuardRequest(fixture)
	request.ExpectedDescriptor = &fixture.list[0]
	run.BindEvidence(ctx, pipelineGuardPlugin, request)
	require.Equal(t, run.ID(), receiveConsentTest(t, history.starts).RunID)
	endParent()

	require.NoError(t, root.Remove("activity-history.json"))
	require.NoError(t, root.MkdirAll("activity-history.json", 0700))
	t.Cleanup(func() { require.NoError(t, root.Remove("activity-history.json")) })
	commitErr := run.Finish(sdkaction.OutcomeSucceeded)
	require.Error(t, commitErr)
	require.ErrorIs(t, run.Finish(sdkaction.OutcomeUnknown), commitErr)
	history.requireEnd(t, run.ID(), sdkaction.OutcomeSucceeded)

	for _, phase := range []string{"begin", "evidence", "terminal"} {
		span := requireActionSpan(t, spans, "resource.action.record", phase)
		require.Equal(t, parent.SpanContext(), span.Parent())
		text := fmt.Sprint(span.Attributes(), span.Events(), span.Status())
		require.NotContains(t, text, "private-consent-value")
		require.NotContains(t, text, "private-agent-credential")
		require.NotContains(t, text, agentTestSession)
	}
	terminal := requireActionSpan(t, spans, "resource.action.record", "terminal")
	require.Equal(t, "error", diagnosticAttribute(terminal, "omniview.outcome"))
}

func requireActionSpan(t *testing.T, recorder *tracetest.SpanRecorder, name, phase string) sdktrace.ReadOnlySpan {
	t.Helper()
	var found sdktrace.ReadOnlySpan
	for _, span := range recorder.Ended() {
		if span.Name() == name && (phase == "" || diagnosticAttribute(span, "phase") == phase) {
			require.Nil(t, found, "duplicate span %s (%s)", name, phase)
			found = span
		}
	}
	require.NotNil(t, found, "missing span %s (%s)", name, phase)
	return found
}

func diagnosticAttribute(span sdktrace.ReadOnlySpan, key string) string {
	for _, attr := range span.Attributes() {
		if string(attr.Key) == key {
			return attr.Value.AsString()
		}
	}
	return ""
}

func captureActionSpans(t *testing.T, hub *Hub) *tracetest.SpanRecorder {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	hub.tracer = provider.Tracer("test")
	t.Cleanup(func() { require.NoError(t, provider.Shutdown(context.Background())) })
	return recorder
}

func diagnosticRequest(typ, action string) resourcev2.ActionRequest {
	return resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: "conn-1"},
		Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
			Provider: "p1", Authority: "host-issued", Type: typ, ID: "private-object", Scope: []resourcev2.ScopeEntry{},
		}},
		Action: action,
		Input:  resourcev2.Value{Kind: "null"},
	}
}

type diagnosticStream func(context.Context, resourcev2.ActionRequest, chan<- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]) error

func (s diagnosticStream) StreamAction(ctx context.Context, request resourcev2.ActionRequest, out chan<- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]) error {
	return s(ctx, request, out)
}

func (s diagnosticStream) StreamActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType, out chan<- actionStreamEvent) error {
	return s(ctx, request, out)
}

func (diagnosticStream) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureStreamingActions}}, nil
}

func (diagnosticStream) GetActions(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
	return []sdkaction.Descriptor{{ID: "restart", Label: "Restart", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite, Streaming: true}}, nil
}

type diagnosticHost struct {
	boundary *invocation.Boundary
	source   Source
}

func (h diagnosticHost) Admit(ctx context.Context, operation string, target invocation.Target) (context.Context, error) {
	ctx, err := h.boundary.Admit(ctx, operation, target)
	if err != nil {
		return ctx, err
	}
	request, _ := invocation.FromContext(ctx)
	return resourcev2.WithSession(ctx, resourcev2.Session{
		RequestID: request.ID(), RequesterID: string(request.Principal().Kind()), PluginID: target.Provider,
		Connection: &sdktypes.Connection{ID: target.Connection},
	}), nil
}

func (diagnosticHost) Finish(ctx context.Context, err *error) {
	if *err == nil {
		*err = ctx.Err()
	}
	if *err != nil {
		request, _ := invocation.FromContext(ctx)
		*err = apperror.ForResource(*err, request.ID())
	}
}

func (h diagnosticHost) Acquire(ctx context.Context, plugin string, route resourcev2.AccessRoute) (Source, func(), error) {
	if plugin != "p1" || route.Connection != "conn-1" {
		return Source{}, nil, resourcev2.NewError("NOT_FOUND", "Diagnostic source is not available.")
	}
	source := h.source
	source.Context = ctx
	return source, func() {}, nil
}

func (diagnosticHost) Log(context.Context, logging.Level, string, ...logging.Field) {}

func (diagnosticHost) PreviewWithholds(context.Context, string, resourcev2.ActionRequest, resourcev2.ResourceType) (func([]sdkaction.Change) []bool, error) {
	return nil, nil
}

func newDiagnosticHub(t *testing.T, stream diagnosticStream) *Hub {
	t.Helper()
	lifetime, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	epoch, epochErr := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, epochErr)
	revision, revisionErr := resourcev2.BindCatalogRevision(epoch, "r1")
	require.NoError(t, revisionErr)
	stamp := Stamp{Generation: lifetime, Epoch: 1, Changes: 1, Revision: revision, Binding: epoch}
	catalog := Catalog{
		Resource: resourcev2.Catalog{
			Provider: "p1", Revision: revision, Coverage: resourcev2.Coverage{Kind: "complete", Paths: []string{}},
			Types: []resourcev2.ResourceType{{
				Type: "opaque", DisplayName: "Opaque", IdentityDimensions: []resourcev2.Dimension{}, QueryDimensions: []resourcev2.Dimension{},
				Representations: []resourcev2.Representation{{ID: "native", Revision: "r1"}},
				Capabilities:    []resourcev2.Capability{{Operation: resourcev2.OperationAction}},
			}},
		},
		Authorities: map[string]string{"opaque": "host-issued"},
		Stamp:       stamp,
	}
	current := func(ctx context.Context) (Stamp, error) {
		return stamp, errors.Join(ctx.Err(), lifetime.Err())
	}
	hub := New(diagnosticHost{
		boundary: invocation.NewBoundary(nil),
		source: Source{
			Lifetime: lifetime, Provider: stream, Stamp: current,
			Load: func(ctx context.Context, _ string) (Catalog, error) {
				_, err := current(ctx)
				return catalog, err
			},
			Verify: func(ctx context.Context, admitted Catalog) error {
				now, err := current(ctx)
				if err != nil {
					return err
				}
				if now != admitted.Stamp {
					return resourcev2.NewError("RESET_REQUIRED", "Diagnostic catalog changed.")
				}
				return nil
			},
		},
	}, nil)
	service, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	hub.SetRecorder(NewRecorder(service, nil, nil))
	t.Cleanup(func() {
		hub.Runs().StopAll()
		require.NoError(t, service.Shutdown())
	})
	return hub
}

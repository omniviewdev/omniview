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

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestActionDiagnosticDoesNotExportInputOrProviderError(t *testing.T) {
	hub := New(nil, nil)
	recorder := captureActionSpans(t, hub)
	request := diagnosticRequest("nodes", "drain")
	request.Input = resourcev2.Value{Kind: "string", String: "secret-input"}
	ctx, diagnostic := hub.beginActionDiagnostic(context.Background(), "resource.Action", "p1", request)
	diagnostic.finish(ctx, "completion", &resourcev2.ResourceOperationError{Code: "FORBIDDEN", Message: "secret-provider-message"})
	spans := recorder.Ended()
	require.Len(t, spans, 1)
	text := fmt.Sprint(spans[0].Attributes(), spans[0].Events(), spans[0].Status())
	require.Contains(t, text, "FORBIDDEN")
	require.Contains(t, text, "failure")
	require.Equal(t, "FORBIDDEN", spans[0].Status().Description)
	require.Contains(t, text, "drain")
	require.NotContains(t, text, "secret-input")
	require.NotContains(t, text, "secret-provider-message")
	require.Equal(t, "PROVIDER_ERROR", telemetryutil.ErrorClass(errors.New("secret error")))
}

func TestStreamActionSpanCoversProducerLifetime(t *testing.T) {
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	hub := newDiagnosticHub(t, func(_ context.Context, _ resourcev2.ActionRequest, events chan<- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]) error {
		events <- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]{Type: sdkaction.EventReady}
		<-release
		return context.Canceled
	})
	recorder := captureActionSpans(t, hub)
	ctx := invocation.HostContext(context.Background())
	id, err := hub.StreamAction(ctx, "p1", diagnosticRequest("opaque", "restart"))
	require.NoError(t, err)
	for _, span := range recorder.Ended() {
		require.NotEqual(t, "resource.StreamAction", span.Name())
	}
	unblock()
	require.Eventually(t, func() bool {
		for _, span := range recorder.Ended() {
			if span.Name() == "resource.StreamAction" {
				return strings.Contains(fmt.Sprint(span.Attributes()), "canceled")
			}
		}
		return false
	}, 2*time.Second, time.Millisecond)
	_ = hub.CancelStreamAction(ctx, id)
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
	hub := newDiagnosticHub(t, func(context.Context, resourcev2.ActionRequest, chan<- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]) error {
		return errors.New("private provider error")
	})
	recorder := captureActionSpans(t, hub)
	ctx := invocation.HostContext(context.Background())
	_, err := hub.StreamAction(ctx, "p1", diagnosticRequest("opaque", "restart"))
	require.Error(t, err)
	require.Eventually(t, func() bool {
		for _, span := range recorder.Ended() {
			if span.Name() == "resource.StreamAction" {
				text := fmt.Sprint(span.Attributes(), span.Events(), span.Status())
				return strings.Contains(text, "PROVIDER_ERROR") && !strings.Contains(text, "private provider error")
			}
		}
		return false
	}, 2*time.Second, time.Millisecond)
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
		RequestID: request.ID(), RequesterID: string(request.Principal().Origin()), PluginID: target.Provider,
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

func (diagnosticHost) Log(context.Context, string, ...any) {}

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

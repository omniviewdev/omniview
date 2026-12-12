package actions

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	resourceOutcomeSuccess  = "success"
	resourceOutcomeFailure  = "failure"
	resourceOutcomeCanceled = "canceled"
	resourceOutcomeError    = "error"
)

func resourceTracer() trace.Tracer { return otel.Tracer("omniview.resource") }

func startOperation(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, func(*error)) {
	ctx, span := resourceTracer().Start(ctx, name, trace.WithAttributes(attrs...))
	return ctx, func(err *error) {
		span.SetAttributes(attribute.String("outcome", diagnosticOutcome(*err)))
		if *err != nil {
			telemetryutil.RecordError(span, *err)
		}
		span.End()
	}
}

func diagnosticOutcome(err error) string {
	if err == nil {
		return resourceOutcomeSuccess
	}
	if errors.Is(err, context.Canceled) {
		return resourceOutcomeCanceled
	}
	return resourceOutcomeFailure
}

type actionDiagnosticKey struct{}

type actionDiagnostic struct {
	host            Host
	target          invocation.Target
	span            trace.Span
	observationDone chan struct{}
}

func (h *Hub) beginActionDiagnostic(ctx context.Context, name, pluginID string, request resourcev2.ActionRequest) (context.Context, *actionDiagnostic) {
	return h.startActionDiagnostic(ctx, name, actionTarget(pluginID, request))
}

func (h *Hub) startActionDiagnostic(ctx context.Context, name string, target invocation.Target) (context.Context, *actionDiagnostic) {
	ctx, span := h.tracer.Start(ctx, name)
	d := &actionDiagnostic{host: h.host, target: target, span: span, observationDone: nil}
	span.SetAttributes(attribute.String("plugin_id", d.target.Provider), attribute.String("connection_id", d.target.Connection), attribute.String("resource_type", d.target.ResourceType), attribute.String("resource_id", d.target.Object), attribute.String("action", d.target.Action))
	return context.WithValue(ctx, actionDiagnosticKey{}, d), d
}

func (d *actionDiagnostic) record(ctx context.Context, stage, outcome string, err error) {
	if d == nil {
		return
	}
	if outcome == resourceOutcomeError {
		outcome = diagnosticOutcome(err)
	}
	class := telemetryutil.ErrorClass(err)
	d.span.AddEvent("resource.action."+stage, trace.WithAttributes(attribute.String("outcome", outcome), attribute.String("error_class", class)))
	if d.host != nil {
		d.host.Log(ctx, "resource action lifecycle", "pluginID", d.target.Provider, "connectionID", d.target.Connection, "resourceType", d.target.ResourceType, "resourceID", d.target.Object, "action", d.target.Action, "stage", stage, "outcome", outcome, "errorClass", class)
	}
}

func (d *actionDiagnostic) finish(ctx context.Context, stage string, err error) {
	outcome := diagnosticOutcome(err)
	class := telemetryutil.ErrorClass(err)
	if err != nil {
		d.span.SetStatus(codes.Error, class)
	}
	d.record(ctx, stage, outcome, err)
	d.span.SetAttributes(attribute.String("outcome", outcome), attribute.String("error_class", class))
	d.span.End()
}

func actionDiagnosticFromContext(ctx context.Context) *actionDiagnostic {
	d, _ := ctx.Value(actionDiagnosticKey{}).(*actionDiagnostic)
	return d
}

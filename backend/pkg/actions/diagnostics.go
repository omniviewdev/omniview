package actions

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	resourceOutcomeError = "error"

	resourceTraceScope   = "omniview.resource"
	actionResolveSpan    = "resource.action.resolve"
	actionPolicySpan     = "resource.action.policy"
	actionDispatchSpan   = "resource.action.dispatch"
	actionPreviewSpan    = "resource.action.preview"
	actionAccessSpan     = "resource.action.access"
	actionFirstEventSpan = "resource.action.first_event"
	actionRecordSpan     = "resource.action.record"
)

func resourceTracer() trace.Tracer { return otel.Tracer(resourceTraceScope) }

// A preview has one span, with no target or provider data. Keep its trace
// identity for the RPC without starting the run's resolve and policy stages.
func (h *Hub) startPreview(ctx context.Context) (context.Context, trace.Span) {
	ctx, span := h.tracer.Start(ctx, actionPreviewSpan)
	if span.IsRecording() {
		ctx = trace.ContextWithSpanContext(ctx, span.SpanContext())
	}
	return ctx, span
}

// A provider access question has one span, with no target, action id or provider text.
func (h *Hub) startAccess(ctx context.Context) (context.Context, trace.Span) {
	ctx, span := h.tracer.Start(ctx, actionAccessSpan)
	if span.IsRecording() {
		ctx = trace.ContextWithSpanContext(ctx, span.SpanContext())
	}
	return ctx, span
}

// TraceStageFilter reports whether a recording provider should start action stages.
type TraceStageFilter func(trace.TracerProvider) bool

type traceStageFilterKey struct{}

// Raw delete shares the consent and record paths without an action diagnostic.
func (h *Hub) withTraceStageFilter(ctx context.Context) context.Context {
	if h.traceStageFilter == nil || actionDiagnosticFromContext(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, traceStageFilterKey{}, h.traceStageFilter)
}

func traceStageFilterFromContext(ctx context.Context) TraceStageFilter {
	if d := actionDiagnosticFromContext(ctx); d != nil {
		return d.traceStageFilter
	}
	filter, _ := ctx.Value(traceStageFilterKey{}).(TraceStageFilter)
	return filter
}

func (f TraceStageFilter) allows(provider trace.TracerProvider) bool {
	return f == nil || f(provider)
}

func (f TraceStageFilter) provider(ctx context.Context) trace.TracerProvider {
	parent := trace.SpanFromContext(ctx)
	if !parent.IsRecording() {
		return nil
	}
	provider := parent.TracerProvider()
	if !f.allows(provider) {
		return nil
	}
	return provider
}

func (f TraceStageFilter) start(ctx context.Context, name string) (context.Context, trace.Span) {
	if provider := f.provider(ctx); provider != nil {
		return provider.Tracer(resourceTraceScope).Start(ctx, name)
	}
	return ctx, nil
}

func startActionStage(ctx context.Context, name string) (context.Context, trace.Span) {
	return traceStageFilterFromContext(ctx).start(ctx, name)
}

func restoreActionSpan(ctx, parent context.Context, stage trace.Span) context.Context {
	if stage != nil {
		return trace.ContextWithSpan(ctx, trace.SpanFromContext(parent))
	}
	return ctx
}

func endActionStage(span trace.Span, err error) {
	if span == nil {
		return
	}
	telemetryutil.EndSpan(span, err)
}

// Terminal recording can outlive its invocation. Retain only trace identity,
// not the request context, its cancellation, or a live span.
type actionRecordDiagnostic struct {
	provider trace.TracerProvider
	parent   trace.SpanContext
	filter   TraceStageFilter
}

func (f TraceStageFilter) beginRecordStage(ctx context.Context) (context.Context, trace.Span, *actionRecordDiagnostic) {
	provider := f.provider(ctx)
	if provider == nil {
		return ctx, nil, nil
	}
	d := &actionRecordDiagnostic{provider: provider, parent: trace.SpanContextFromContext(ctx), filter: f}
	ctx, span := provider.Tracer(resourceTraceScope).Start(ctx, actionRecordSpan, trace.WithAttributes(attribute.String("phase", "begin")))
	return ctx, span, d
}

func (d *actionRecordDiagnostic) terminalSpan() trace.Span {
	if d == nil || !d.filter.allows(d.provider) {
		return nil
	}
	ctx := trace.ContextWithSpanContext(context.Background(), d.parent)
	_, span := d.provider.Tracer(resourceTraceScope).Start(ctx, actionRecordSpan, trace.WithAttributes(attribute.String("phase", "terminal")))
	return span
}

type readBindingKey struct{}

// WithReadBinding marks automatic unary runs for debug-level lifecycle logging.
// The read arm audits the shared upstream, not each run.
func WithReadBinding(ctx context.Context) context.Context {
	return context.WithValue(ctx, readBindingKey{}, true)
}

type actionDiagnosticKey struct{}

type actionDiagnostic struct {
	host             Host
	target           invocation.Target
	span             trace.Span
	traceStageFilter TraceStageFilter
	observationDone  chan struct{}
}

// beginActionDiagnostic starts the diagnostic of a run of the request. A request whose target is not valid starts nothing and is refused, before any admission.
func (h *Hub) beginActionDiagnostic(ctx context.Context, name, pluginID string, request resourcev2.ActionRequest) (context.Context, *actionDiagnostic, error) {
	target, err := RunTarget(pluginID, request)
	if err != nil {
		return ctx, nil, err
	}
	ctx, diagnostic := h.startActionDiagnostic(ctx, name, target)
	return ctx, diagnostic, nil
}

func (h *Hub) startActionDiagnostic(ctx context.Context, name string, target invocation.Target) (context.Context, *actionDiagnostic) {
	ctx, span := h.tracer.Start(ctx, name)
	d := &actionDiagnostic{host: h.host, target: target, span: span, traceStageFilter: h.traceStageFilter, observationDone: nil}
	if span.IsRecording() {
		span.SetAttributes(attribute.String("plugin_id", d.target.Provider), telemetryutil.ConnectionID(d.target.Connection), attribute.String("resource_type", d.target.ResourceType), attribute.String("action", d.target.Action))
	}
	return context.WithValue(ctx, actionDiagnosticKey{}, d), d
}

func (d *actionDiagnostic) record(ctx context.Context, stage, outcome string, err error) {
	if d == nil {
		return
	}
	if outcome == resourceOutcomeError {
		outcome = telemetryutil.Outcome(err)
	}
	class := telemetryutil.ErrorClass(err)
	d.span.AddEvent("resource.action."+stage, trace.WithAttributes(attribute.String("outcome", outcome), attribute.String("error_class", class)))
	if d.host != nil {
		level := logging.LevelInfo
		if ctx.Value(readBindingKey{}) == true {
			level = logging.LevelDebug
		}
		d.host.Log(ctx, level, "resource action lifecycle",
			logging.String("pluginID", d.target.Provider), logging.String("connectionID", d.target.Connection),
			logging.String("resourceType", d.target.ResourceType), logging.String("resourceID", d.target.Object),
			logging.String("action", d.target.Action), logging.String("stage", stage),
			logging.String("outcome", outcome), logging.String("errorClass", class))
	}
}

func (d *actionDiagnostic) finish(ctx context.Context, stage string, err error) {
	outcome := telemetryutil.Outcome(err)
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

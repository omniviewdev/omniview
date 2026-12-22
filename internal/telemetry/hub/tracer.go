package hub

import (
	"context"

	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
	"go.opentelemetry.io/otel/trace/noop"
)

// SetProfileLinks labels sampled host work while the hosted CPU profiler runs.
func (h *Hub) SetProfileLinks(enabled bool) { h.light.profiling.Store(enabled) }

// tracerProvider is the hub's stable tracer provider. Its tracers check one atomic flag per
// span: at level off they return a noop span (plan 02 §2.4: an explicit noop tracer at off);
// otherwise they start spans on the hub's light tracer (lightspan.go), which feeds the hub's
// processors. Span names are mapped to the registry's form (SpanName) on the way in.
type tracerProvider struct {
	embedded.TracerProvider

	hub *Hub
}

// Tracer implements trace.TracerProvider.
func (p *tracerProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return &tracer{Tracer: nil, hub: p.hub, light: p.hub.light.tracer(name, opts...)}
}

type tracer struct {
	embedded.Tracer

	hub   *Hub
	light *lightTracer
}

// Start implements trace.Tracer.
func (t *tracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if !t.hub.tracing.Load() {
		var off noop.Tracer
		return off.Start(ctx, name)
	}
	return t.light.Start(ctx, SpanName(name), opts...)
}

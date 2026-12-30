package hub

import (
	"context"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// DropFrontendQueue counts records the page dropped from its own queue before they reached the
// hub (the envelope's "dropped" field).
const DropFrontendQueue = "frontend_queue_full"

// IngestSpans hands spans recorded outside the hub's tracer (the page's, validated by the
// caller) to the same pipeline as the host's own: every span is counted into the per-minute
// aggregates, sampled and promoted spans reach the local store, and the selector decides what
// is uploaded at the effective level. The resource and the scope are the spans' own, which the
// caller sets from the host.
//
// Root spans are sampled by the per-root-name rate limit the host's roots use; a span takes its
// root's decision in the same call. At local level a delayed RPC server and its children
// can also inherit an exact sampled host client link. At level off, and
// after Shutdown, the spans are counted dropped.
func (h *Hub) IngestSpans(spans []sdktrace.ReadOnlySpan) {
	if len(spans) == 0 {
		return
	}
	if !h.tracing.Load() {
		h.countDrop(DropLevelOff, len(spans))
		return
	}
	var roots map[trace.TraceID]bool
	for _, s := range spans {
		if s.Parent().IsValid() {
			continue
		}
		tid := s.SpanContext().TraceID()
		if _, seen := roots[tid]; seen {
			continue
		}
		if roots == nil {
			roots = make(map[trace.TraceID]bool, len(spans))
		}
		res := h.rate.ShouldSample(sdktrace.SamplingParameters{ //nolint:exhaustruct // the rate limit reads the name only
			ParentContext: context.Background(),
			TraceID:       tid,
			Name:          s.Name(),
		})
		roots[tid] = res.Decision == sdktrace.RecordAndSample
	}
	var linked map[clientKey]bool
	if h.Level() == privacy.LevelLocal {
		linked = h.links.linked(spans)
	}
	for _, s := range spans {
		sc := s.SpanContext()
		sampled := roots[sc.TraceID()]
		in := ingested{ReadOnlySpan: s, sc: sc.WithTraceFlags(sc.TraceFlags().WithSampled(sampled))}
		h.agg.OnEnd(in)
		if h.observer != nil {
			h.observer.OnEnd(in)
		}
		if !sampled && linked[clientKey{trace: sc.TraceID(), span: sc.SpanID()}] {
			// A local join must never expand the set eligible for upload.
			in.sc = sc.WithTraceFlags(sc.TraceFlags().WithSampled(true))
			h.links.store.OnEnd(in)
		} else {
			h.keep.OnEnd(in)
		}
	}
}

// ingested is a span from outside the hub's tracer, with the sampling decision the hub made
// for it.
type ingested struct {
	sdktrace.ReadOnlySpan

	sc trace.SpanContext
}

func (s ingested) SpanContext() trace.SpanContext { return s.sc }

// RecordLogs writes log records from outside the hub (n of them in req) to the local store,
// unless store writes are stopped. Nothing written this way is uploaded: the hub has no log
// upload path yet.
func (h *Hub) RecordLogs(req *collogpb.ExportLogsServiceRequest, n int) {
	if n == 0 || req == nil {
		return
	}
	if reason := h.recordBlocked(); reason != "" {
		h.countDrop(reason, n)
		return
	}
	h.store.WriteLogs(req)
}

// RecordMetrics writes pre-aggregated metric points from outside the hub (n of them in req) to
// the local store, unless store writes are stopped. Nothing written this way is uploaded: the
// hub has no metric upload path yet.
func (h *Hub) RecordMetrics(req *colmetricpb.ExportMetricsServiceRequest, n int) {
	if n <= 0 || req == nil {
		return
	}
	if reason := h.recordBlocked(); reason != "" {
		h.countPointDrop(reason, n)
		return
	}
	h.store.WriteMetrics(req)
}

// recordBlocked says why records from outside the hub cannot be written now: the level is off
// (or the hub is shut down), or store writes are stopped.
func (h *Hub) recordBlocked() string {
	if !h.tracing.Load() {
		return DropLevelOff
	}
	return h.storeBlocked()
}

// CountDropped adds n records dropped before they reached the hub to [Status.Dropped] under
// reason.
func (h *Hub) CountDropped(reason string, n int) {
	if n > 0 {
		h.countDrop(reason, n)
	}
}

// CountRejected adds n records, or attributes, that ingest validation refused to
// [Status.Rejected] under reason.
func (h *Hub) CountRejected(reason string, n int) {
	if n <= 0 {
		return
	}
	h.dropMu.Lock()
	h.rejected[reason] += uint64(n)
	h.dropMu.Unlock()
}

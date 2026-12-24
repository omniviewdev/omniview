package store

import (
	"encoding/hex"
	"sync"
	"time"

	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
)

// Span status values in [SpanSummary.Status].
const (
	StatusUnset = "unset"
	StatusOK    = "ok"
	StatusError = "error"
)

const serviceNameKey = "service.name"

// SpanSummary is the short form of a span the recent index keeps and span
// queries return.
type SpanSummary struct {
	Name         string        `json:"name"`
	TraceID      string        `json:"trace_id"`
	SpanID       string        `json:"span_id"`
	ParentSpanID string        `json:"parent_span_id,omitempty"`
	Service      string        `json:"service,omitempty"`
	Start        time.Time     `json:"start"`
	Duration     time.Duration `json:"duration_ns"`
	Status       string        `json:"status"`
}

func summarize(res *resourcepb.Resource, sp *tracepb.Span) SpanSummary {
	start, end := sp.GetStartTimeUnixNano(), sp.GetEndTimeUnixNano()
	var dur time.Duration
	if end > start {
		dur = time.Duration(end - start) //nolint:gosec // A span shorter than 292 years.
	}
	status := StatusUnset
	switch sp.GetStatus().GetCode() {
	case tracepb.Status_STATUS_CODE_ERROR:
		status = StatusError
	case tracepb.Status_STATUS_CODE_OK:
		status = StatusOK
	case tracepb.Status_STATUS_CODE_UNSET:
	}
	return SpanSummary{
		Name:         sp.GetName(),
		TraceID:      hex.EncodeToString(sp.GetTraceId()),
		SpanID:       hex.EncodeToString(sp.GetSpanId()),
		ParentSpanID: hex.EncodeToString(sp.GetParentSpanId()),
		Service:      resourceAttr(res, serviceNameKey),
		Start:        fromNanos(start),
		Duration:     dur,
		Status:       status,
	}
}

func summarizeTraces(req *coltracepb.ExportTraceServiceRequest) []SpanSummary {
	var out []SpanSummary
	for _, rs := range req.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			for _, sp := range ss.GetSpans() {
				out = append(out, summarize(rs.GetResource(), sp))
			}
		}
	}
	return out
}

func resourceAttr(res *resourcepb.Resource, key string) string {
	for _, kv := range res.GetAttributes() {
		if kv.GetKey() == key {
			return kv.GetValue().GetStringValue()
		}
	}
	return ""
}

func fromNanos(n uint64) time.Time {
	if n == 0 || n > uint64(1<<63-1) {
		return time.Time{}
	}
	return time.Unix(0, int64(n)).UTC()
}

type recentEntry struct {
	written time.Time
	span    SpanSummary
}

// recentIndex is the in-memory ring of span summaries written in the last
// window. coveredFrom is the earliest write time from which it holds every
// stored span.
type recentIndex struct {
	mu          sync.Mutex
	window      time.Duration
	maxSpans    int
	entries     []recentEntry
	coveredFrom time.Time
}

func newRecentIndex(window time.Duration, maxSpans int, now time.Time) *recentIndex {
	return &recentIndex{mu: sync.Mutex{}, window: window, maxSpans: maxSpans, entries: nil, coveredFrom: now}
}

func (r *recentIndex) add(now time.Time, spans []SpanSummary) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, sp := range spans {
		r.entries = append(r.entries, recentEntry{written: now, span: sp})
	}
	if over := len(r.entries) - r.maxSpans; over > 0 {
		r.coveredFrom = latest(r.coveredFrom, r.entries[over-1].written.Add(time.Nanosecond))
		r.entries = append(r.entries[:0:0], r.entries[over:]...)
	}
	r.pruneLocked(now)
}

func (r *recentIndex) prune(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
}

func (r *recentIndex) pruneLocked(now time.Time) {
	cutoff := now.Add(-r.window)
	i := 0
	for i < len(r.entries) && r.entries[i].written.Before(cutoff) {
		i++
	}
	if i > 0 {
		r.entries = append(r.entries[:0:0], r.entries[i:]...)
	}
	r.coveredFrom = latest(r.coveredFrom, cutoff)
}

// query answers q from memory when the index holds every span that can
// match; ok is false otherwise.
func (r *recentIndex) query(q SpanQuery, now time.Time) ([]SpanResult, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	if q.Full || q.Since.IsZero() || q.Since.Before(r.coveredFrom) {
		return nil, false
	}
	var out []SpanResult
	for i := len(r.entries) - 1; i >= 0; i-- {
		if sp := r.entries[i].span; q.matches(sp) {
			out = append(out, SpanResult{SpanSummary: sp, Resource: nil, Scope: nil, Span: nil})
		}
	}
	return finishSpans(out, q.limit()), true
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

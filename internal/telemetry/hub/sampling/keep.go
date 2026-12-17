package sampling

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Keep defaults (plan 02 §2.4).
const (
	// DefaultKeepWindow is how long unsampled spans are held in memory, and how long a promoted
	// trace keeps promoting the spans that end after it.
	DefaultKeepWindow = 30 * time.Second
	// DefaultKeepMaxSpans bounds the spans held in memory.
	DefaultKeepMaxSpans = 4096
)

// KeepStats counts what [Keep] did.
type KeepStats struct {
	Sampled  int64 // sampled spans forwarded as they ended
	Promoted int64 // unsampled spans forwarded because they ended in error or ran slow
	Rescued  int64 // held spans forwarded because another span of their trace was promoted
	Followed int64 // spans forwarded because they ended after their trace was promoted
	Evicted  int64 // held spans dropped by age or by the span cap
	Held     int   // spans held now
}

// KeepOptions configures [NewKeep]. Zero fields take the defaults.
type KeepOptions struct {
	Slow     time.Duration    // DefaultSlow; a negative value disables the slow rule
	Window   time.Duration    // DefaultKeepWindow
	MaxSpans int              // DefaultKeepMaxSpans
	Now      func() time.Time // time.Now
}

// Keep forwards sampled spans to next, and also forwards unsampled (RecordOnly) spans that end
// in error or run slower than Slow. When it promotes such a span it also forwards the spans of
// the same trace it still holds in memory, and any span of that trace that ends within Window,
// so an error trace reaches the store whole. Forwarded unsampled spans are marked sampled, so a
// batch span processor downstream exports them.
type Keep struct {
	next     sdktrace.SpanProcessor
	slow     time.Duration
	window   time.Duration
	maxSpans int
	now      func() time.Time

	mu     sync.Mutex
	held   map[trace.TraceID][]sdktrace.ReadOnlySpan
	order  []heldRef // oldest first, from head
	head   int
	nheld  int
	kept   map[trace.TraceID]time.Time // promoted traces and when they stop promoting
	stats  KeepStats
	lastGC time.Time
}

type heldRef struct {
	trace trace.TraceID
	at    time.Time
}

// NewKeep returns a Keep that forwards to next.
func NewKeep(next sdktrace.SpanProcessor, o KeepOptions) *Keep {
	k := &Keep{ //nolint:exhaustruct // The other fields start at their zero values.
		next:     next,
		slow:     o.Slow,
		window:   o.Window,
		maxSpans: o.MaxSpans,
		now:      o.Now,
		held:     map[trace.TraceID][]sdktrace.ReadOnlySpan{},
		kept:     map[trace.TraceID]time.Time{},
	}
	if k.slow == 0 {
		k.slow = DefaultSlow
	}
	if k.window <= 0 {
		k.window = DefaultKeepWindow
	}
	if k.maxSpans <= 0 {
		k.maxSpans = DefaultKeepMaxSpans
	}
	if k.now == nil {
		k.now = time.Now
	}
	return k
}

// sampledView reports a promoted span as sampled.
type sampledView struct{ sdktrace.ReadOnlySpan }

func (v sampledView) SpanContext() trace.SpanContext {
	sc := v.ReadOnlySpan.SpanContext()
	return sc.WithTraceFlags(sc.TraceFlags().WithSampled(true))
}

// IsErrorOrSlow reports whether s ended in error or ran longer than slow (slow <= 0 disables the
// duration rule).
func IsErrorOrSlow(s sdktrace.ReadOnlySpan, slow time.Duration) bool {
	if s.Status().Code == codes.Error {
		return true
	}
	return slow > 0 && s.EndTime().Sub(s.StartTime()) > slow
}

// OnStart implements sdktrace.SpanProcessor.
func (k *Keep) OnStart(ctx context.Context, s sdktrace.ReadWriteSpan) { k.next.OnStart(ctx, s) }

// OnEnd implements sdktrace.SpanProcessor.
func (k *Keep) OnEnd(s sdktrace.ReadOnlySpan) {
	sc := s.SpanContext()
	if sc.IsSampled() {
		k.mu.Lock()
		k.stats.Sampled++
		k.mu.Unlock()
		k.next.OnEnd(s)
		return
	}
	now := k.now()
	tid := sc.TraceID()
	var forward []sdktrace.ReadOnlySpan

	k.mu.Lock()
	k.expire(now)
	switch {
	case IsErrorOrSlow(s, k.slow):
		k.kept[tid] = now.Add(k.window)
		forward = append(k.take(tid), s)
		k.stats.Rescued += int64(len(forward) - 1)
		k.stats.Promoted++
	case k.isKept(tid, now):
		forward = []sdktrace.ReadOnlySpan{s}
		k.stats.Followed++
	default:
		k.hold(tid, s, now)
	}
	k.mu.Unlock()

	for _, f := range forward {
		k.next.OnEnd(sampledView{f})
	}
}

func (k *Keep) isKept(tid trace.TraceID, now time.Time) bool {
	until, ok := k.kept[tid]
	return ok && now.Before(until)
}

// hold keeps s in memory, evicting the oldest held span past the cap. Callers hold k.mu.
func (k *Keep) hold(tid trace.TraceID, s sdktrace.ReadOnlySpan, now time.Time) {
	for k.nheld >= k.maxSpans {
		k.evictOldest()
	}
	k.held[tid] = append(k.held[tid], s)
	k.order = append(k.order, heldRef{trace: tid, at: now})
	k.nheld++
}

// take removes and returns the held spans of tid. Their entries in k.order become stale and are
// skipped when they reach the head. Callers hold k.mu.
func (k *Keep) take(tid trace.TraceID) []sdktrace.ReadOnlySpan {
	spans := k.held[tid]
	delete(k.held, tid)
	k.nheld -= len(spans)
	return spans
}

// evictOldest drops the oldest held span. Callers hold k.mu.
func (k *Keep) evictOldest() {
	for k.head < len(k.order) {
		ref := k.order[k.head]
		k.head++
		if k.dropFirst(ref.trace) {
			break
		}
	}
	k.compact()
}

// dropFirst drops the oldest held span of tid and reports whether there was one; a trace whose
// spans a promotion took leaves stale entries in k.order. Callers hold k.mu.
func (k *Keep) dropFirst(tid trace.TraceID) bool {
	spans := k.held[tid]
	if len(spans) == 0 {
		return false
	}
	if len(spans) == 1 {
		delete(k.held, tid)
	} else {
		spans[0] = nil
		k.held[tid] = spans[1:]
	}
	k.nheld--
	k.stats.Evicted++
	return true
}

// expire drops held spans older than the window and forgets expired promotions. Callers hold
// k.mu.
func (k *Keep) expire(now time.Time) {
	cutoff := now.Add(-k.window)
	for k.head < len(k.order) && k.order[k.head].at.Before(cutoff) {
		k.dropFirst(k.order[k.head].trace)
		k.head++
	}
	if now.Sub(k.lastGC) >= k.window {
		k.lastGC = now
		for tid, until := range k.kept {
			if !now.Before(until) {
				delete(k.kept, tid)
			}
		}
	}
	k.compact()
}

// compact reclaims the consumed front of k.order. Callers hold k.mu.
func (k *Keep) compact() {
	if k.head == len(k.order) {
		k.order, k.head = k.order[:0], 0
		return
	}
	if k.head > 1024 && k.head*2 > len(k.order) {
		n := copy(k.order, k.order[k.head:])
		k.order, k.head = k.order[:n], 0
	}
}

// Stats returns counters and the number of spans held now.
func (k *Keep) Stats() KeepStats {
	k.mu.Lock()
	defer k.mu.Unlock()
	st := k.stats
	st.Held = k.nheld
	return st
}

// Shutdown drops held spans and shuts down next.
func (k *Keep) Shutdown(ctx context.Context) error {
	k.mu.Lock()
	k.held = map[trace.TraceID][]sdktrace.ReadOnlySpan{}
	k.order, k.head, k.nheld = nil, 0, 0
	k.mu.Unlock()
	return k.next.Shutdown(ctx)
}

// ForceFlush flushes next.
func (k *Keep) ForceFlush(ctx context.Context) error { return k.next.ForceFlush(ctx) }

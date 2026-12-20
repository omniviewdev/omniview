package sampling

import (
	"context"
	"sync"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// refKeep is the Keep of before the ring: a map of held spans per trace and a queue of arrivals. The tests compare Keep with it.
type refKeep struct {
	next     sdktrace.SpanProcessor
	slow     time.Duration
	window   time.Duration
	maxSpans int
	now      func() time.Time

	mu     sync.Mutex
	held   map[trace.TraceID][]sdktrace.ReadOnlySpan
	order  []refHeldRef // oldest first, from head
	head   int
	nheld  int
	kept   map[trace.TraceID]time.Time // promoted traces and when they stop promoting
	stats  KeepStats
	lastGC time.Time
}

type refHeldRef struct {
	trace trace.TraceID
	at    time.Time
}

// NewKeep returns a Keep that forwards to next.
func newRefKeep(next sdktrace.SpanProcessor, o KeepOptions) *refKeep {
	k := &refKeep{ //nolint:exhaustruct // The other fields start at their zero values.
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

// OnStart implements sdktrace.SpanProcessor.
func (k *refKeep) OnStart(ctx context.Context, s sdktrace.ReadWriteSpan) { k.next.OnStart(ctx, s) }

// OnEnd implements sdktrace.SpanProcessor.
func (k *refKeep) OnEnd(s sdktrace.ReadOnlySpan) {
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

func (k *refKeep) isKept(tid trace.TraceID, now time.Time) bool {
	until, ok := k.kept[tid]
	return ok && now.Before(until)
}

// hold keeps s in memory, evicting the oldest held span past the cap. Callers hold k.mu.
func (k *refKeep) hold(tid trace.TraceID, s sdktrace.ReadOnlySpan, now time.Time) {
	for k.nheld >= k.maxSpans {
		k.evictOldest()
	}
	k.held[tid] = append(k.held[tid], s)
	k.order = append(k.order, refHeldRef{trace: tid, at: now})
	k.nheld++
}

// take removes and returns the held spans of tid. Their entries in k.order become stale and are
// skipped when they reach the head. Callers hold k.mu.
func (k *refKeep) take(tid trace.TraceID) []sdktrace.ReadOnlySpan {
	spans := k.held[tid]
	delete(k.held, tid)
	k.nheld -= len(spans)
	return spans
}

// evictOldest drops the oldest held span. Callers hold k.mu.
func (k *refKeep) evictOldest() {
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
func (k *refKeep) dropFirst(tid trace.TraceID) bool {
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
func (k *refKeep) expire(now time.Time) {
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
func (k *refKeep) compact() {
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
func (k *refKeep) Stats() KeepStats {
	k.mu.Lock()
	defer k.mu.Unlock()
	st := k.stats
	st.Held = k.nheld
	return st
}

// Shutdown drops held spans and shuts down next.
func (k *refKeep) Shutdown(ctx context.Context) error {
	k.mu.Lock()
	k.held = map[trace.TraceID][]sdktrace.ReadOnlySpan{}
	k.order, k.head, k.nheld = nil, 0, 0
	k.mu.Unlock()
	return k.next.Shutdown(ctx)
}

// ForceFlush flushes next.
func (k *refKeep) ForceFlush(ctx context.Context) error { return k.next.ForceFlush(ctx) }

// recorder remembers the spans it is given, by span id, in order.
type recorder struct {
	mu  sync.Mutex
	ids []trace.SpanID
	cnt []bool // whether the span arrived marked sampled
}

func (*recorder) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (r *recorder) OnEnd(s sdktrace.ReadOnlySpan) {
	r.mu.Lock()
	r.ids = append(r.ids, s.SpanContext().SpanID())
	r.cnt = append(r.cnt, s.SpanContext().IsSampled())
	r.mu.Unlock()
}
func (*recorder) Shutdown(context.Context) error   { return nil }
func (*recorder) ForceFlush(context.Context) error { return nil }

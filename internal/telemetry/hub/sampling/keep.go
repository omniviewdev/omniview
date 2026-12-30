package sampling

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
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

	sampled atomic.Int64 // KeepStats.Sampled, counted outside the lock

	mu sync.Mutex
	// ring holds the held spans in the order they arrived. Arrival n lives in
	// ring[n&(len(ring)-1)]; the live range is [head, tail). A span a promotion takes leaves a
	// hole (a nil span), which head skips when it gets there.
	ring       []heldSlot
	head, tail uint64
	nheld      int
	// traces indexes the held spans of each trace, oldest first.
	traces map[trace.TraceID]*heldTrace
	spare  []*heldTrace
	kept   map[trace.TraceID]time.Time // promoted traces and when they stop promoting
	stats  KeepStats
	lastGC time.Time
}

// heldSlot is a held span. next is the arrival number of the next span of the same trace, or 0.
type heldSlot struct {
	span sdktrace.ReadOnlySpan
	at   time.Time
	tid  trace.TraceID
	next uint64
}

// heldTrace is the arrival numbers of the oldest and newest held span of a trace.
type heldTrace struct{ oldest, newest uint64 }

const initialRing = 64

// NewKeep returns a Keep that forwards to next.
func NewKeep(next sdktrace.SpanProcessor, o KeepOptions) *Keep {
	k := &Keep{ //nolint:exhaustruct // The other fields start at their zero values.
		next:     next,
		slow:     o.Slow,
		window:   o.Window,
		maxSpans: o.MaxSpans,
		now:      o.Now,
		head:     1,
		tail:     1,
		traces:   map[trace.TraceID]*heldTrace{},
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
		k.sampled.Add(1)
		// A sampled page error can follow unsampled RPC and plugin spans
		// from another batch. Promote those siblings under the same trace.
		if s.Name() != telemetrykeys.SpanFrontendSourceViewSync || s.Status().Code != codes.Error {
			k.next.OnEnd(s)
			return
		}
	}
	now := k.now()
	tid := sc.TraceID()
	promote := IsErrorOrSlow(s, k.slow)
	var forward []sdktrace.ReadOnlySpan

	k.mu.Lock()
	k.expire(now)
	switch {
	case promote:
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
	if len(k.kept) == 0 {
		return false
	}
	until, ok := k.kept[tid]
	return ok && now.Before(until)
}

// hold keeps s in memory, evicting the oldest held span past the cap. Callers hold k.mu.
func (k *Keep) hold(tid trace.TraceID, s sdktrace.ReadOnlySpan, now time.Time) {
	for k.nheld >= k.maxSpans {
		k.evictOldest()
	}
	if k.tail-k.head >= uint64(len(k.ring)) {
		k.makeRoom()
	}
	seq := k.tail
	k.tail++
	k.ring[seq&k.mask()] = heldSlot{span: s, at: now, tid: tid, next: 0}
	if e := k.traces[tid]; e != nil {
		k.ring[e.newest&k.mask()].next = seq
		e.newest = seq
	} else {
		k.traces[tid] = k.newTrace(seq)
	}
	k.nheld++
}

func (k *Keep) mask() uint64 { return uint64(len(k.ring)) - 1 }

func (k *Keep) newTrace(seq uint64) *heldTrace {
	if n := len(k.spare); n > 0 {
		e := k.spare[n-1]
		k.spare = k.spare[:n-1]
		e.oldest, e.newest = seq, seq
		return e
	}
	return &heldTrace{oldest: seq, newest: seq}
}

// makeRoom frees a slot of a full ring: it moves head past holes, and grows the ring if the
// held spans (and the holes between them) fill it. Callers hold k.mu.
func (k *Keep) makeRoom() {
	for k.head < k.tail && k.ring[k.head&k.mask()].span == nil {
		k.head++
	}
	if k.tail-k.head < uint64(len(k.ring)) {
		return
	}
	size := max(initialRing, len(k.ring)<<1)
	ring := make([]heldSlot, size)
	for seq := k.head; seq < k.tail; seq++ {
		ring[seq&uint64(size-1)] = k.ring[seq&k.mask()]
	}
	k.ring = ring
}

// take removes and returns the held spans of tid, oldest first. Their slots become holes.
// Callers hold k.mu.
func (k *Keep) take(tid trace.TraceID) []sdktrace.ReadOnlySpan {
	e := k.traces[tid]
	if e == nil {
		return nil
	}
	delete(k.traces, tid)
	var spans []sdktrace.ReadOnlySpan
	for seq := e.oldest; seq != 0; {
		slot := &k.ring[seq&k.mask()]
		spans = append(spans, slot.span)
		seq, slot.span, slot.next = slot.next, nil, 0
	}
	k.nheld -= len(spans)
	k.spare = append(k.spare, e)
	return spans
}

// evictOldest drops the oldest held span. Callers hold k.mu.
func (k *Keep) evictOldest() {
	for k.head < k.tail {
		slot := &k.ring[k.head&k.mask()]
		k.head++
		if slot.span != nil {
			k.drop(slot)
			return
		}
	}
}

// drop removes the span in slot, which is the oldest held span of its trace, and counts it
// evicted. Callers hold k.mu.
func (k *Keep) drop(slot *heldSlot) {
	e := k.traces[slot.tid]
	if slot.next == 0 {
		delete(k.traces, slot.tid)
		k.spare = append(k.spare, e)
	} else {
		e.oldest = slot.next
	}
	slot.span, slot.next = nil, 0
	k.nheld--
	k.stats.Evicted++
}

// expire drops held spans older than the window and forgets expired promotions. Callers hold
// k.mu.
func (k *Keep) expire(now time.Time) {
	cutoff := now.Add(-k.window)
	for k.head < k.tail {
		slot := &k.ring[k.head&k.mask()]
		if slot.span != nil {
			if !slot.at.Before(cutoff) {
				break
			}
			k.drop(slot)
		}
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
}

// Stats returns counters and the number of spans held now.
func (k *Keep) Stats() KeepStats {
	k.mu.Lock()
	defer k.mu.Unlock()
	st := k.stats
	st.Sampled = k.sampled.Load()
	st.Held = k.nheld
	return st
}

// Shutdown drops held spans and shuts down next.
func (k *Keep) Shutdown(ctx context.Context) error {
	k.mu.Lock()
	k.ring, k.head, k.tail, k.nheld = nil, 1, 1, 0
	k.traces = map[trace.TraceID]*heldTrace{}
	k.spare = nil
	k.mu.Unlock()
	return k.next.Shutdown(ctx)
}

// ForceFlush flushes next.
func (k *Keep) ForceFlush(ctx context.Context) error { return k.next.ForceFlush(ctx) }

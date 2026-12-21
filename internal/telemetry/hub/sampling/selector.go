package sampling

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// UploadMode is what the consent level lets the selector upload.
type UploadMode int32

// Upload modes, from the consent levels (contract §2).
const (
	// UploadNone uploads no traces (levels off, local and crash).
	UploadNone UploadMode = iota
	// UploadErrors uploads only traces with an error or slow span (level error).
	UploadErrors
	// UploadAll also uploads a few ordinary traces per root name (level all).
	UploadAll
)

// Selector defaults (plan 02 §2.5).
const (
	secondsPerMinute = 60

	DefaultErrorTracesPerMinute = 60
	DefaultRootTracesPerMinute  = 1.0
	DefaultSessionDaySpans      = 5000
	DefaultSelectorWindow       = 30 * time.Second
	DefaultSelectorMaxSpans     = 4096
)

// SelectorOptions configures [NewSelector]. Zero fields take the defaults.
type SelectorOptions struct {
	Slow                 time.Duration // DefaultSlow
	ErrorTracesPerMinute float64       // all error or slow traces, together
	RootTracesPerMinute  float64       // ordinary traces, per root span name (UploadAll only)
	SessionDaySpans      int           // spans uploaded per 24 hours of a session
	Window               time.Duration // how long a trace waits for its root, and how long a decision is remembered
	MaxSpans             int           // spans held while traces wait for their root
	Now                  func() time.Time
}

// SelectorStats counts what [Selector] did.
type SelectorStats struct {
	Traces          int64 // traces forwarded
	ErrorTraces     int64 // of which error or slow
	Spans           int64 // spans forwarded
	Mode            int64 // spans dropped because the mode uploads nothing or no ordinary traces
	ErrorBudget     int64 // spans of error traces over the per-minute budget
	RootRate        int64 // spans of ordinary traces over the per-root-name rate
	DayBudget       int64 // spans over the per-session-day budget
	NoRoot          int64 // spans whose root never ended within the window
	Cap             int64 // spans dropped because too many were held
	Pending         int   // spans held now
	SessionDayTotal int   // spans forwarded in the current session day
}

// Selector picks whole traces for upload: every span of a trace waits until the trace's local
// root ends, then the trace is kept or dropped as one. Error and slow traces share a
// per-minute budget; ordinary traces (UploadAll only) are limited per root span name; and all
// uploads share a per-session-day span budget. Put it after [Keep], in front of the upload
// batch processor.
type Selector struct {
	next sdktrace.SpanProcessor
	o    SelectorOptions
	mode atomic.Int32

	mu         sync.Mutex
	scale      float64
	pending    map[trace.TraceID]*pendingTrace
	npending   int
	decided    map[trace.TraceID]decision
	errors     tokenBucket
	roots      keyedBuckets
	dayStart   time.Time
	daySpans   int
	lastExpire time.Time
	stats      SelectorStats
}

type pendingTrace struct {
	first      time.Time
	spans      []sdktrace.ReadOnlySpan
	sourceView bool
}

type decision struct {
	keep  bool
	err   bool // the trace had an error or slow span, so UploadErrors still allows it
	until time.Time
}

// NewSelector returns a selector in mode UploadNone that forwards to next.
func NewSelector(next sdktrace.SpanProcessor, o SelectorOptions) *Selector {
	if o.Slow == 0 {
		o.Slow = DefaultSlow
	}
	if o.ErrorTracesPerMinute <= 0 {
		o.ErrorTracesPerMinute = DefaultErrorTracesPerMinute
	}
	if o.RootTracesPerMinute <= 0 {
		o.RootTracesPerMinute = DefaultRootTracesPerMinute
	}
	if o.SessionDaySpans <= 0 {
		o.SessionDaySpans = DefaultSessionDaySpans
	}
	if o.Window <= 0 {
		o.Window = DefaultSelectorWindow
	}
	if o.MaxSpans <= 0 {
		o.MaxSpans = DefaultSelectorMaxSpans
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Selector{ //nolint:exhaustruct // The other fields start at their zero values.
		next:    next,
		o:       o,
		scale:   1,
		pending: map[trace.TraceID]*pendingTrace{},
		decided: map[trace.TraceID]decision{},
	}
}

// SetMode sets what the selector uploads. Lowering the mode drops traces still waiting.
func (s *Selector) SetMode(m UploadMode) {
	old := UploadMode(s.mode.Swap(int32(m)))
	if m < old {
		s.mu.Lock()
		for tid, p := range s.pending {
			s.stats.Mode += int64(len(p.spans))
			s.npending -= len(p.spans)
			delete(s.pending, tid)
		}
		s.mu.Unlock()
	}
}

// Mode returns the current upload mode.
func (s *Selector) Mode() UploadMode { return UploadMode(s.mode.Load()) }

// SetScale multiplies the per-minute budgets by scale in [0, 1] (gateway directive).
func (s *Selector) SetScale(scale float64) {
	s.mu.Lock()
	s.scale = clampScale(scale)
	s.mu.Unlock()
}

// OnStart implements sdktrace.SpanProcessor.
func (s *Selector) OnStart(ctx context.Context, rw sdktrace.ReadWriteSpan) { s.next.OnStart(ctx, rw) }

// OnEnd implements sdktrace.SpanProcessor.
func (s *Selector) OnEnd(span sdktrace.ReadOnlySpan) {
	mode := s.Mode()
	if mode == UploadNone {
		s.mu.Lock()
		s.stats.Mode++
		s.mu.Unlock()
		return
	}
	now := s.o.Now()
	tid := span.SpanContext().TraceID()
	var forward []sdktrace.ReadOnlySpan

	s.mu.Lock()
	s.expire(now)
	if d, ok := s.decided[tid]; ok && now.Before(d.until) && !s.reopens(tid, d, span) {
		// A span that ends after its trace's root: follow the decision, as long as the current
		// mode still allows the trace. A decision made under UploadAll does not carry an
		// ordinary trace's late spans into UploadErrors.
		if d.keep && (mode == UploadAll || d.err) {
			forward = s.charge(now, []sdktrace.ReadOnlySpan{span})
		} else {
			s.stats.Mode++ // counted with the trace's drop reason family
		}
	} else {
		forward = s.hold(tid, span, mode, now)
	}
	s.mu.Unlock()

	for _, f := range forward {
		s.next.OnEnd(f)
	}
}

// reopens reports whether span starts a new decision for a trace already dropped as ordinary.
// One trace can have several local roots: each host binding.handle whose parent is the page's
// span is one, and the first to end decides the trace. A later segment that errs or runs slow
// still gets the error budget, so an ordinary segment's drop does not hide it. Callers hold s.mu.
func (s *Selector) reopens(tid trace.TraceID, d decision, span sdktrace.ReadOnlySpan) bool {
	if d.keep || d.err {
		return false
	}
	return s.pending[tid] != nil || IsErrorOrSlow(span, s.o.Slow)
}

// hold buffers a span of an undecided trace and decides the trace when its local root ends.
// The caller holds s.mu.
func (s *Selector) hold(tid trace.TraceID, span sdktrace.ReadOnlySpan, mode UploadMode, now time.Time) []sdktrace.ReadOnlySpan {
	p := s.pending[tid]
	if p == nil {
		p = &pendingTrace{first: now, spans: nil, sourceView: false}
		s.pending[tid] = p
	}
	p.spans = append(p.spans, span)
	s.npending++
	// Opening a view returns before its first snapshot. A successful RPC is
	// not the result of that read. Keep its context until the page reports
	// the result, even if the interaction root has already ended.
	switch span.Name() {
	case telemetrykeys.SpanViewdataOpen, telemetrykeys.SpanViewdataSync, telemetrykeys.SpanViewdataRefresh,
		telemetrykeys.SpanResourceSourceOpen, telemetrykeys.SpanResourceSourceSnapshot, telemetrykeys.SpanKubernetesResourceRequest:
		p.sourceView = true
	case telemetrykeys.SpanFrontendSourceViewSync:
		return s.decide(tid, p, span.Name(), mode, now)
	}
	if isLocalRoot(span) && !p.sourceView || p.sourceView && IsErrorOrSlow(span, s.o.Slow) {
		return s.decide(tid, p, span.Name(), mode, now)
	}
	if s.npending > s.o.MaxSpans {
		s.dropOldestPending()
	}
	return nil
}

func isLocalRoot(span sdktrace.ReadOnlySpan) bool {
	parent := span.Parent()
	return !parent.IsValid() || parent.IsRemote()
}

// decide keeps or drops a whole trace when its root ends. Callers hold s.mu.
func (s *Selector) decide(tid trace.TraceID, p *pendingTrace, rootName string, mode UploadMode, now time.Time) []sdktrace.ReadOnlySpan {
	delete(s.pending, tid)
	s.npending -= len(p.spans)

	isErr := false
	for _, sp := range p.spans {
		if IsErrorOrSlow(sp, s.o.Slow) {
			isErr = true
			break
		}
	}
	keep := false
	switch {
	case isErr:
		perMin := s.o.ErrorTracesPerMinute * s.scale
		if keep = perMin > 0 && s.errors.take(now, perMin/secondsPerMinute, perMin); !keep {
			s.stats.ErrorBudget += int64(len(p.spans))
		}
	case mode == UploadAll:
		perMin := s.o.RootTracesPerMinute * s.scale
		if keep = perMin > 0 && s.roots.take(rootName, now, perMin/secondsPerMinute, 1); !keep {
			s.stats.RootRate += int64(len(p.spans))
		}
	default:
		s.stats.Mode += int64(len(p.spans))
	}
	var forward []sdktrace.ReadOnlySpan
	if keep {
		forward = s.charge(now, p.spans)
		keep = len(forward) > 0
		if keep {
			s.stats.Traces++
			if isErr {
				s.stats.ErrorTraces++
			}
		}
	}
	s.decided[tid] = decision{keep: keep, err: isErr, until: now.Add(s.o.Window)}
	return forward
}

// charge counts spans against the session-day budget and returns the ones that fit. A trace
// that does not fit whole is dropped whole. Callers hold s.mu.
func (s *Selector) charge(now time.Time, spans []sdktrace.ReadOnlySpan) []sdktrace.ReadOnlySpan {
	if s.dayStart.IsZero() || now.Sub(s.dayStart) >= 24*time.Hour {
		s.dayStart, s.daySpans = now, 0
	}
	if s.daySpans+len(spans) > s.o.SessionDaySpans {
		s.stats.DayBudget += int64(len(spans))
		return nil
	}
	s.daySpans += len(spans)
	s.stats.Spans += int64(len(spans))
	return spans
}

// expire drops traces whose root did not end within the window and forgets old decisions.
// Callers hold s.mu.
func (s *Selector) expire(now time.Time) {
	if now.Sub(s.lastExpire) < time.Second {
		return
	}
	s.lastExpire = now
	cutoff := now.Add(-s.o.Window)
	for tid, p := range s.pending {
		if p.first.Before(cutoff) {
			s.stats.NoRoot += int64(len(p.spans))
			s.npending -= len(p.spans)
			delete(s.pending, tid)
		}
	}
	for tid, d := range s.decided {
		if !now.Before(d.until) {
			delete(s.decided, tid)
		}
	}
}

// dropOldestPending drops the trace that has waited longest. Callers hold s.mu.
func (s *Selector) dropOldestPending() {
	var oldest trace.TraceID
	var at time.Time
	for tid, p := range s.pending {
		if at.IsZero() || p.first.Before(at) {
			oldest, at = tid, p.first
		}
	}
	if p := s.pending[oldest]; p != nil {
		s.stats.Cap += int64(len(p.spans))
		s.npending -= len(p.spans)
		delete(s.pending, oldest)
	}
}

// Stats returns counters and the spans held now.
func (s *Selector) Stats() SelectorStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.stats
	st.Pending = s.npending
	st.SessionDayTotal = s.daySpans
	return st
}

// Shutdown drops waiting traces and shuts down next.
func (s *Selector) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.pending = map[trace.TraceID]*pendingTrace{}
	s.npending = 0
	s.mu.Unlock()
	return s.next.Shutdown(ctx)
}

// ForceFlush flushes next.
func (s *Selector) ForceFlush(ctx context.Context) error { return s.next.ForceFlush(ctx) }

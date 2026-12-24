// Package sampling holds the telemetry hub's trace sampling pipeline (plan 02 §2.4 and §2.5):
//
//   - [RateLimit], a root sampler that keeps a few traces per second per root span name and
//     records the rest without sampling them;
//   - [Keep], a processor that promotes unsampled spans that end in error or run slow, together
//     with the rest of their trace still held in memory;
//   - [Aggregator], a processor that counts every ended span, sampled or not, into per-minute
//     rate, error and duration aggregates;
//   - [Selector], a processor that picks whole traces for upload under per-minute and per-day
//     budgets.
//
// Nothing here touches the network or the disk; the hub wires the processors to the local
// store and the upload spool.
package sampling

import (
	"context"
	"math"
	"sync"
	"sync/atomic"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Default sampling parameters (contract v2, plan 02 §2.5).
const (
	// DefaultStoreRate is root traces per second per root span name kept for the local store.
	DefaultStoreRate = 0.1
	// DefaultSlow is the duration over which an unsampled span is kept anyway.
	DefaultSlow = 250 * time.Millisecond
	// maxNames bounds the per-name buckets; names past it share one bucket.
	maxNames = 256
)

// tokenBucket is a token bucket refilled at rate tokens per second up to burst.
type tokenBucket struct {
	tokens float64
	last   time.Time
}

func (b *tokenBucket) take(now time.Time, rate, burst float64) bool {
	if b.last.IsZero() {
		b.tokens = burst
	} else if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens = math.Min(burst, b.tokens+elapsed*rate)
	}
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true
	}
	return false
}

// keyedBuckets is a bounded set of token buckets keyed by name.
type keyedBuckets struct {
	mu       sync.Mutex
	buckets  map[string]*tokenBucket
	overflow tokenBucket
}

func (k *keyedBuckets) take(name string, now time.Time, rate, burst float64) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.buckets == nil {
		k.buckets = map[string]*tokenBucket{}
	}
	b := k.buckets[name]
	if b == nil {
		if len(k.buckets) >= maxNames {
			b = &k.overflow
		} else {
			b = &tokenBucket{} //nolint:exhaustruct // The other fields start at their zero values.
			k.buckets[name] = b
		}
	}
	return b.take(now, rate, burst)
}

// RateLimit is a root sampler that keeps at most Rate root spans per second per span name
// (token bucket with a burst of one second's worth, at least 1). Roots over the limit are
// RecordOnly, so [Keep] can still promote them when they end in error or run slow.
type RateLimit struct {
	mu    sync.Mutex // guards rate and scale; ShouldSample reads effective instead
	rate  float64
	scale float64
	// effective is rate*scale as float64 bits, so a span start reads it without a lock.
	effective atomic.Uint64
	now       func() time.Time
	names     keyedBuckets
}

// NewRateLimit returns a root sampler keeping rate traces per second per root name. now may be
// nil for time.Now.
func NewRateLimit(rate float64, now func() time.Time) *RateLimit {
	if now == nil {
		now = time.Now
	}
	r := &RateLimit{rate: rate, scale: 1, now: now} //nolint:exhaustruct // The other fields start at their zero values.
	r.effective.Store(math.Float64bits(rate))
	return r
}

// SetRate changes the per-name rate (for example from SetTelemetryConfig).
func (r *RateLimit) SetRate(rate float64) {
	r.mu.Lock()
	r.rate = rate
	r.effective.Store(math.Float64bits(r.rate * r.scale))
	r.mu.Unlock()
}

// SetScale multiplies the rate by scale in [0, 1]; a gateway directive can only lower sampling.
func (r *RateLimit) SetScale(scale float64) {
	r.mu.Lock()
	r.scale = clampScale(scale)
	r.effective.Store(math.Float64bits(r.rate * r.scale))
	r.mu.Unlock()
}

func (r *RateLimit) effectiveRate() float64 { return math.Float64frombits(r.effective.Load()) }

// ShouldSample implements sdktrace.Sampler.
func (r *RateLimit) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	return r.sampleRoot(p.Name, trace.SpanContextFromContext(p.ParentContext).TraceState())
}

func (r *RateLimit) sampleRoot(name string, ts trace.TraceState) sdktrace.SamplingResult {
	rate := r.effectiveRate()
	if rate > 0 && r.names.take(name, r.now(), rate, math.Max(1, rate)) {
		return sdktrace.SamplingResult{Decision: sdktrace.RecordAndSample, Tracestate: ts, Attributes: nil}
	}
	return sdktrace.SamplingResult{Decision: sdktrace.RecordOnly, Tracestate: ts, Attributes: nil}
}

// Description implements sdktrace.Sampler.
func (*RateLimit) Description() string { return "RateLimitPerRootName" }

// NewSampler returns the sampler the hub uses: a span with a parent is sampled when its parent
// is, and recorded only when it is not (so an error deep in an unsampled trace still reaches
// [Keep]); a root goes to root. It decides what sdktrace.ParentBased(root, ...) with those
// two rules decides, with one look at the parent instead of one per level.
func NewSampler(root sdktrace.Sampler) sdktrace.Sampler {
	limit, _ := root.(*RateLimit)
	return &parentBased{root: root, limit: limit}
}

type parentBased struct {
	root sdktrace.Sampler
	// limit is root when it is a *RateLimit, which can take the parent's trace state as given.
	limit *RateLimit
}

func (s *parentBased) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	psc := trace.SpanContextFromContext(p.ParentContext)
	switch {
	case !psc.IsValid():
		if s.limit != nil {
			return s.limit.sampleRoot(p.Name, psc.TraceState())
		}
		return s.root.ShouldSample(p)
	case psc.IsSampled():
		return sdktrace.SamplingResult{Decision: sdktrace.RecordAndSample, Tracestate: psc.TraceState(), Attributes: nil}
	default:
		return sdktrace.SamplingResult{Decision: sdktrace.RecordOnly, Tracestate: psc.TraceState(), Attributes: nil}
	}
}

func (s *parentBased) Description() string {
	return "ParentBased{root:" + s.root.Description() + ",remoteParentSampled:AlwaysOnSampler,remoteParentNotSampled:RecordOnly,localParentSampled:AlwaysOnSampler,localParentNotSampled:RecordOnly}"
}

func clampScale(scale float64) float64 {
	switch {
	case math.IsNaN(scale) || scale < 0:
		return 0
	case scale > 1:
		return 1
	default:
		return scale
	}
}

// fanout forwards every call to each processor in order.
type fanout []sdktrace.SpanProcessor

// Fanout returns a processor that forwards to each of ps in order.
func Fanout(ps ...sdktrace.SpanProcessor) sdktrace.SpanProcessor { return fanout(ps) }

func (f fanout) OnStart(ctx context.Context, s sdktrace.ReadWriteSpan) {
	for _, p := range f {
		p.OnStart(ctx, s)
	}
}

func (f fanout) OnEnd(s sdktrace.ReadOnlySpan) {
	for _, p := range f {
		p.OnEnd(s)
	}
}

func (f fanout) Shutdown(ctx context.Context) error {
	var first error
	for _, p := range f {
		if err := p.Shutdown(ctx); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (f fanout) ForceFlush(ctx context.Context) error {
	var first error
	for _, p := range f {
		if err := p.ForceFlush(ctx); err != nil && first == nil {
			first = err
		}
	}
	return first
}

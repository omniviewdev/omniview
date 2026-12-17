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
	mu    sync.RWMutex
	rate  float64
	scale float64
	now   func() time.Time
	names keyedBuckets
}

// NewRateLimit returns a root sampler keeping rate traces per second per root name. now may be
// nil for time.Now.
func NewRateLimit(rate float64, now func() time.Time) *RateLimit {
	if now == nil {
		now = time.Now
	}
	return &RateLimit{rate: rate, scale: 1, now: now} //nolint:exhaustruct // The other fields start at their zero values.
}

// SetRate changes the per-name rate (for example from SetTelemetryConfig).
func (r *RateLimit) SetRate(rate float64) {
	r.mu.Lock()
	r.rate = rate
	r.mu.Unlock()
}

// SetScale multiplies the rate by scale in [0, 1]; a gateway directive can only lower sampling.
func (r *RateLimit) SetScale(scale float64) {
	r.mu.Lock()
	r.scale = clampScale(scale)
	r.mu.Unlock()
}

func (r *RateLimit) effectiveRate() float64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.rate * r.scale
}

// ShouldSample implements sdktrace.Sampler.
func (r *RateLimit) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	ts := trace.SpanContextFromContext(p.ParentContext).TraceState()
	rate := r.effectiveRate()
	if rate > 0 && r.names.take(p.Name, r.now(), rate, math.Max(1, rate)) {
		return sdktrace.SamplingResult{Decision: sdktrace.RecordAndSample, Tracestate: ts, Attributes: nil}
	}
	return sdktrace.SamplingResult{Decision: sdktrace.RecordOnly, Tracestate: ts, Attributes: nil}
}

// Description implements sdktrace.Sampler.
func (*RateLimit) Description() string { return "RateLimitPerRootName" }

// recordOnly records, without sampling, the children of unsampled parents, so that an error deep
// in an unsampled trace still reaches [Keep].
type recordOnly struct{}

func (recordOnly) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	return sdktrace.SamplingResult{
		Decision:   sdktrace.RecordOnly,
		Tracestate: trace.SpanContextFromContext(p.ParentContext).TraceState(),
		Attributes: nil,
	}
}

func (recordOnly) Description() string { return "RecordOnly" }

// NewSampler returns ParentBased(root) where the children of unsampled parents are still
// recorded.
func NewSampler(root sdktrace.Sampler) sdktrace.Sampler {
	return sdktrace.ParentBased(root,
		sdktrace.WithLocalParentNotSampled(recordOnly{}),
		sdktrace.WithRemoteParentNotSampled(recordOnly{}))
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

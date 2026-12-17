package sampling

import (
	"context"
	"math"
	"sort"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Aggregate keys and names (telemetry/registry.yaml).
const (
	// SpanDurationMetric is the per-minute span duration histogram the aggregator produces.
	SpanDurationMetric = "omniview.span.duration"
	// SpanOperationKey carries the span name on aggregate data points.
	SpanOperationKey = attribute.Key("omniview.span.operation")
	// OutcomeKey is the shared outcome attribute.
	OutcomeKey = attribute.Key("omniview.outcome")
	// ErrorTypeKey is the shared error class attribute.
	ErrorTypeKey = attribute.Key("error.type")

	// OtherSpanName replaces span names past the per-minute key cap.
	OtherSpanName = "_other"
	// HistogramScale is the exponential histogram scale: base 2^(1/8), about 9% relative error.
	HistogramScale = 3

	defaultMaxKeys = 1024
	maxPendingMins = 60
	// bucketEpsilon absorbs float error when a value sits exactly on a bucket boundary.
	bucketEpsilon = 1e-9
)

// AggregateKey identifies one aggregate series.
type AggregateKey struct {
	Name      string
	Outcome   string
	ErrorType string
}

// Aggregate is one minute of one series: every ended span with that key, sampled or not.
type Aggregate struct {
	Key       AggregateKey
	Start     time.Time // minute start
	Count     uint64
	Sum       float64 // milliseconds
	Min, Max  float64 // milliseconds
	ZeroCount uint64
	// Buckets holds exponential histogram counts at HistogramScale: bucket i covers
	// (base^(Offset+i), base^(Offset+i+1)] milliseconds.
	Offset  int32
	Buckets []uint64
}

type aggBuilder struct {
	count     uint64
	sum       float64
	min, max  float64
	zeroCount uint64
	buckets   map[int32]uint64
}

// AggregatorOptions configures [NewAggregator]. Zero fields take the defaults.
type AggregatorOptions struct {
	MaxKeys int              // per minute; 1024
	Now     func() time.Time // time.Now
}

// Aggregator is a span processor that counts every ended span into per-minute aggregates keyed
// by span name, outcome and error type, with an exponential duration histogram (plan 02 §2.4,
// step 1). It needs every span recorded, which the [NewSampler] tree does.
type Aggregator struct {
	maxKeys int
	now     func() time.Time

	mu      sync.Mutex
	minutes map[time.Time]map[AggregateKey]*aggBuilder
	dropped int64
}

// NewAggregator returns an empty aggregator.
func NewAggregator(o AggregatorOptions) *Aggregator {
	a := &Aggregator{maxKeys: o.MaxKeys, now: o.Now, minutes: map[time.Time]map[AggregateKey]*aggBuilder{}} //nolint:exhaustruct // The other fields start at their zero values.
	if a.maxKeys <= 0 {
		a.maxKeys = defaultMaxKeys
	}
	if a.now == nil {
		a.now = time.Now
	}
	return a
}

// OnStart implements sdktrace.SpanProcessor.
func (*Aggregator) OnStart(context.Context, sdktrace.ReadWriteSpan) {}

// OnEnd implements sdktrace.SpanProcessor.
func (a *Aggregator) OnEnd(s sdktrace.ReadOnlySpan) {
	key := keyOf(s)
	minute := s.EndTime().UTC().Truncate(time.Minute)
	ms := float64(s.EndTime().Sub(s.StartTime())) / float64(time.Millisecond)

	a.mu.Lock()
	defer a.mu.Unlock()
	series := a.minutes[minute]
	if series == nil {
		if len(a.minutes) >= maxPendingMins {
			a.dropped++
			return
		}
		series = map[AggregateKey]*aggBuilder{}
		a.minutes[minute] = series
	}
	b := series[key]
	if b == nil {
		if len(series) >= a.maxKeys {
			key.Name = OtherSpanName
			b = series[key]
		}
		if b == nil {
			b = &aggBuilder{min: ms, max: ms, buckets: map[int32]uint64{}, count: 0, sum: 0, zeroCount: 0}
			series[key] = b
		}
	}
	b.add(ms)
}

func keyOf(s sdktrace.ReadOnlySpan) AggregateKey {
	k := AggregateKey{Name: s.Name(), Outcome: "", ErrorType: ""}
	for _, kv := range s.Attributes() {
		switch kv.Key {
		case OutcomeKey:
			k.Outcome = kv.Value.String()
		case ErrorTypeKey:
			k.ErrorType = kv.Value.String()
		}
	}
	if k.Outcome == "" {
		if s.Status().Code == codes.Error {
			k.Outcome = "error"
		} else {
			k.Outcome = "success"
		}
	}
	return k
}

func (b *aggBuilder) add(ms float64) {
	b.count++
	b.sum += ms
	b.min = math.Min(b.min, ms)
	b.max = math.Max(b.max, ms)
	if ms <= 0 {
		b.zeroCount++
		return
	}
	b.buckets[bucketIndex(ms)]++
}

// bucketIndex returns the exponential histogram index of v > 0 at HistogramScale: the i with
// base^i < v <= base^(i+1).
func bucketIndex(v float64) int32 {
	scaled := math.Log2(v) * (1 << HistogramScale)
	idx := int32(math.Ceil(scaled)) - 1
	// Exact powers of the base land on the bucket below, as the OTLP spec requires; correct
	// floating point error at those boundaries.
	if math.Abs(scaled-math.Round(scaled)) < bucketEpsilon {
		idx = int32(math.Round(scaled)) - 1
	}
	return idx
}

// Drain returns and forgets the aggregates of every minute that ended before now.
func (a *Aggregator) Drain() []Aggregate {
	return a.drain(a.now().UTC().Truncate(time.Minute))
}

// DrainAll returns and forgets every aggregate, including the current minute (for shutdown).
func (a *Aggregator) DrainAll() []Aggregate { return a.drain(time.Time{}) }

func (a *Aggregator) drain(before time.Time) []Aggregate {
	a.mu.Lock()
	var minutes []time.Time
	for m := range a.minutes {
		if before.IsZero() || m.Before(before) {
			minutes = append(minutes, m)
		}
	}
	sort.Slice(minutes, func(i, j int) bool { return minutes[i].Before(minutes[j]) })
	var out []Aggregate
	for _, m := range minutes {
		for k, b := range a.minutes[m] {
			out = append(out, b.build(k, m))
		}
		delete(a.minutes, m)
	}
	a.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Start.Equal(out[j].Start) {
			return out[i].Start.Before(out[j].Start)
		}
		return lessKey(out[i].Key, out[j].Key)
	})
	return out
}

func lessKey(a, b AggregateKey) bool {
	if a.Name != b.Name {
		return a.Name < b.Name
	}
	if a.Outcome != b.Outcome {
		return a.Outcome < b.Outcome
	}
	return a.ErrorType < b.ErrorType
}

func (b *aggBuilder) build(k AggregateKey, minute time.Time) Aggregate {
	agg := Aggregate{Key: k, Start: minute, Count: b.count, Sum: b.sum, Min: b.min, Max: b.max, ZeroCount: b.zeroCount, Offset: 0, Buckets: nil}
	if len(b.buckets) == 0 {
		return agg
	}
	lo, hi := int32(math.MaxInt32), int32(math.MinInt32)
	for i := range b.buckets {
		lo, hi = min(lo, i), max(hi, i)
	}
	agg.Offset = lo
	agg.Buckets = make([]uint64, hi-lo+1)
	for i, n := range b.buckets {
		agg.Buckets[i-lo] = n
	}
	return agg
}

// Dropped counts spans not aggregated because too many minutes were pending (Drain not called).
func (a *Aggregator) Dropped() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.dropped
}

// Shutdown implements sdktrace.SpanProcessor; aggregates stay until drained.
func (*Aggregator) Shutdown(context.Context) error { return nil }

// ForceFlush implements sdktrace.SpanProcessor.
func (*Aggregator) ForceFlush(context.Context) error { return nil }

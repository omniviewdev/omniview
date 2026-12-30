package sampling

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// modelBuilder counts what the aggregator should, the plain way: a map per series.
type modelBuilder struct {
	count, zero uint64
	sum         float64
	min, max    float64
	buckets     map[int32]uint64
}

type modelKey struct {
	minute time.Time
	key    AggregateKey
}

// TestAggregatorMatchesAModel feeds the aggregator spans from several minutes, zones and
// durations, and compares its aggregates with a model that follows the contract.
//
//nolint:gocognit // One model run, read top to bottom.
func TestAggregatorMatchesAModel(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 9))
	zones := []*time.Location{time.UTC, time.FixedZone("x", -7*3600), time.Local}
	base := time.Date(2026, 12, 17, 12, 0, 30, 0, time.UTC)
	agg := NewAggregator(AggregatorOptions{MaxKeys: 1 << 20})
	model := map[modelKey]*modelBuilder{}

	for i := range 5000 {
		end := base.Add(time.Duration(r.IntN(4*60*1000)) * time.Millisecond).In(zones[r.IntN(len(zones))])
		var d time.Duration
		switch r.IntN(5) {
		case 0:
			d = 0
		case 1:
			d = time.Duration(1) << r.IntN(20) * time.Microsecond // exact powers of two
		default:
			d = time.Duration(r.Float64() * float64(300*time.Millisecond))
		}
		name := []string{"a.op", "b.op", "c.op", "d.op"}[r.IntN(4)]
		stub := tracetest.SpanStub{
			Name:      name,
			StartTime: end.Add(-d),
			EndTime:   end,
			SpanContext: trace.NewSpanContext(trace.SpanContextConfig{
				TraceID: trace.TraceID{1}, SpanID: trace.SpanID{byte(i%250 + 1)}, TraceFlags: 0, TraceState: trace.TraceState{}, Remote: false,
			}),
		}
		key := AggregateKey{Name: name, Outcome: "success", ErrorType: ""}
		switch r.IntN(6) {
		case 0:
			stub.Attributes = []attribute.KeyValue{OutcomeKey.String("canceled")}
			key.Outcome = "canceled"
		case 1:
			stub.Status = sdktrace.Status{Code: codes.Error, Description: ""}
			stub.Attributes = []attribute.KeyValue{ErrorTypeKey.String("timeout")}
			key.Outcome, key.ErrorType = "error", "timeout"
		case 2:
			stub.Status = sdktrace.Status{Code: codes.Error, Description: ""}
			key.Outcome = "error"
		}
		agg.OnEnd(stub.Snapshot())

		mk := modelKey{minute: end.UTC().Truncate(time.Minute), key: key}
		m := model[mk]
		ms := float64(end.Sub(end.Add(-d))) / float64(time.Millisecond)
		if m == nil {
			m = &modelBuilder{min: ms, max: ms, buckets: map[int32]uint64{}, count: 0, zero: 0, sum: 0}
			model[mk] = m
		}
		m.count++
		m.sum += ms
		m.min, m.max = math.Min(m.min, ms), math.Max(m.max, ms)
		if ms <= 0 {
			m.zero++
		} else {
			m.buckets[bucketIndex(ms)]++
		}
	}

	got := agg.DrainAll()
	if len(got) != len(model) {
		t.Fatalf("%d aggregates, want %d", len(got), len(model))
	}
	for _, a := range got {
		m := model[modelKey{minute: a.Start, key: a.Key}]
		if m == nil {
			t.Fatalf("unexpected aggregate %+v", a)
		}
		if a.Start != a.Start.UTC().Truncate(time.Minute) {
			t.Fatalf("start %v is not the UTC minute, as a map key would compare", a.Start)
		}
		if a.Count != m.count || a.ZeroCount != m.zero || a.Min != m.min || a.Max != m.max || math.Abs(a.Sum-m.sum) > 1e-6 {
			t.Fatalf("aggregate %+v, model %+v", a, m)
		}
		counted := map[int32]uint64{}
		for i, n := range a.Buckets {
			if n != 0 {
				counted[a.Offset+int32(i)] = n
			}
		}
		if len(counted) != len(m.buckets) {
			t.Fatalf("buckets %v, model %v", counted, m.buckets)
		}
		for idx, n := range m.buckets {
			if counted[idx] != n {
				t.Fatalf("bucket %d: %d, model %d", idx, counted[idx], n)
			}
		}
		if len(a.Buckets) > 0 && (a.Buckets[0] == 0 || a.Buckets[len(a.Buckets)-1] == 0) {
			t.Fatalf("the buckets run from the lowest to the highest used: %v", a.Buckets)
		}
	}
	if !slices.IsSortedFunc(got, func(x, y Aggregate) int { return x.Start.Compare(y.Start) }) {
		t.Fatal("drain is ordered by minute")
	}
}

func TestAggregatorMinuteOfNegativeAndZeroTimes(t *testing.T) {
	for _, end := range []time.Time{{}, time.Unix(-61, 5), time.Unix(-60, 0), time.Unix(59, 999), time.Unix(60, 0)} {
		if got, want := time.Unix(floorDiv(end.Unix(), secondsPerMinute)*secondsPerMinute, 0).UTC(), end.UTC().Truncate(time.Minute); got != want {
			t.Errorf("minute of %v: %v, want %v", end, got, want)
		}
	}
}

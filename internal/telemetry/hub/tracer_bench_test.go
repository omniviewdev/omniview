package hub

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// BenchmarkSpanOff is the cost of one span at level off, where the tracer returns a noop span
// (plan 02 §2.8). The attributes are those of a typical host span; the noop path must not build
// or keep them.
func BenchmarkSpanOff(b *testing.B) {
	h, err := New(context.Background(), Options{
		Dir:       b.TempDir(),
		Level:     privacy.LevelOff,
		Interval:  time.Hour,
		FreeSpace: func(string) (uint64, error) { return plentyFree, nil },
	})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = h.Shutdown(context.Background()) })
	tr := h.TracerProvider().Tracer("bench")
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, sp := tr.Start(ctx, "resource.get", trace.WithAttributes(
			attribute.String("omniview.op.domain", "resource"),
			attribute.String("omniview.op.name", "get"),
			attribute.String("omniview.outcome", "success"),
		))
		sp.End()
	}
}

// BenchmarkSpanNoopBare is the same span on the OpenTelemetry noop tracer, called through the
// trace.Tracer interface as host code calls it, with no hub. The difference to BenchmarkSpanOff
// is the hub's own cost at off: one atomic load.
func BenchmarkSpanNoopBare(b *testing.B) {
	tr := noop.NewTracerProvider().Tracer("bench")
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, sp := tr.Start(ctx, "resource.get", trace.WithAttributes(
			attribute.String("omniview.op.domain", "resource"),
			attribute.String("omniview.op.name", "get"),
			attribute.String("omniview.outcome", "success"),
		))
		sp.End()
	}
}

// benchmarkSpanMix is a root span with a child, each carrying five attributes, as the overhead
// harness (cmd/telemetry-overhead) emits them: 2% of the spans end in error. Unlike
// BenchmarkStartEndLocal it takes the sampler, the attribute copy and every processor through
// their usual work, so its allocs/op and B/op are those of one two-span trace, not of one span. With a pause, the
// benchmark sleeps between traces as the harness does and reports the time spent working
// (busy-ns/op); that figure is higher than the back-to-back one because caches and branch
// predictors are cold after a sleep.
func benchmarkSpanMix(b *testing.B, level privacy.Level, pause time.Duration) {
	b.Helper()
	h, err := New(context.Background(), Options{
		Dir:       b.TempDir(),
		Level:     level,
		Interval:  time.Hour,
		FreeSpace: func(string) (uint64, error) { return plentyFree, nil },
	})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = h.Shutdown(context.Background()) })
	benchmarkTracerMix(b, h.TracerProvider().Tracer("bench"), pause)
}

func benchmarkTracerMix(b *testing.B, tr trace.Tracer, pause time.Duration) {
	b.Helper()
	ctx := context.Background()
	buckets := []string{"0", "1", "2-10", "11-50", "51-200", "201-1000", "1001+"}

	b.ReportAllocs()
	b.ResetTimer()
	var busy time.Duration
	i := 0
	for b.Loop() {
		if pause > 0 {
			time.Sleep(pause)
		}
		now := time.Now()
		pctx := ctx
		for depth := range 2 {
			i++
			outcome := "success"
			if i%50 == 0 {
				outcome = "error"
			}
			_, sp := tr.Start(pctx, "resource.get", trace.WithTimestamp(now.Add(-5*time.Millisecond)), trace.WithAttributes(
				attribute.String("omniview.op.domain", "resource"),
				attribute.String("omniview.connection.ref", "9f2c4be01a7d3e55"),
				attribute.String("omniview.outcome", outcome),
				attribute.String("omniview.resource.kind_class", "core"),
				attribute.String("omniview.count_bucket", buckets[i%len(buckets)]),
			))
			if outcome == "error" {
				sp.SetStatus(codes.Error, "")
			}
			sp.End(trace.WithTimestamp(now))
			if depth == 0 {
				pctx = trace.ContextWithSpanContext(ctx, sp.SpanContext())
			}
		}
		if pause > 0 {
			busy += time.Since(now)
		}
	}
	if pause > 0 {
		b.ReportMetric(float64(busy.Nanoseconds())/float64(b.N), "busy-ns/op")
	}
}

func BenchmarkSpanMixLocal(b *testing.B) { benchmarkSpanMix(b, privacy.LevelLocal, 0) }
func BenchmarkSpanMixOff(b *testing.B)   { benchmarkSpanMix(b, privacy.LevelOff, 0) }
func BenchmarkSpanMixLocalPaced(b *testing.B) {
	benchmarkSpanMix(b, privacy.LevelLocal, 5*time.Millisecond)
}
func BenchmarkSpanMixOffPaced(b *testing.B) {
	benchmarkSpanMix(b, privacy.LevelOff, 5*time.Millisecond)
}

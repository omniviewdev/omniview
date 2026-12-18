package hub

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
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

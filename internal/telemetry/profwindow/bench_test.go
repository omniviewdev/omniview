package profwindow_test

import (
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/internal/telemetry/profwindow"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// benchSpans are ended spans shaped like the host's: the host resource, five attributes, and a
// mix of names. plugin gives them a plugin id attribute.
func benchSpans(plugin string, name string) []sdktrace.ReadOnlySpan {
	res := resource.NewSchemaless(attribute.String("service.name", "omniview"), attribute.String("service.version", "1.0"))
	end := time.Now()
	out := make([]sdktrace.ReadOnlySpan, 64)
	for i := range out {
		attrs := []attribute.KeyValue{
			attribute.String("omniview.op.domain", "resource"),
			attribute.String("omniview.connection.ref", "9f2c4be01a7d3e55"),
			attribute.String("omniview.outcome", "success"),
			attribute.String("omniview.resource.kind_class", "core"),
			attribute.String("omniview.count_bucket", "2-10"),
		}
		if plugin != "" {
			attrs = append(attrs, attribute.String(string(telemetrykeys.AttrPluginID), plugin))
		}
		out[i] = tracetest.SpanStub{Name: name, StartTime: end.Add(-5 * time.Millisecond), EndTime: end, Attributes: attrs, Resource: res}.Snapshot()
	}
	return out
}

func benchWatcher(b *testing.B, spans []sdktrace.ReadOnlySpan) {
	b.Helper()
	w := profwindow.NewWatcher(profwindow.WatcherOptions{BindingBudget: func() time.Duration { return time.Hour }})
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		w.OnEnd(spans[i%len(spans)])
		i++
	}
}

// BenchmarkWatcherOnEndHostSpan is a span the watcher has no use for: no plugin, not a binding
// call. Most spans are of this kind.
func BenchmarkWatcherOnEndHostSpan(b *testing.B) { benchWatcher(b, benchSpans("", "resource.get")) }

func BenchmarkWatcherOnEndPluginSpan(b *testing.B) {
	benchWatcher(b, benchSpans("kubernetes", "plugin.rpc"))
}

func BenchmarkWatcherOnEndBindingSpan(b *testing.B) {
	benchWatcher(b, benchSpans("", telemetrykeys.SpanBindingHandle))
}

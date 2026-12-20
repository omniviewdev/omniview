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
func benchSpans(plugin string, name string) ([]sdktrace.ReadOnlySpan, time.Time) {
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
	return out, end
}

func benchWatcher(b *testing.B, spans []sdktrace.ReadOnlySpan, end time.Time) {
	b.Helper()
	// The watcher's clock stands at the spans' end, so they stay within its horizon however long the run is.
	w := profwindow.NewWatcher(profwindow.WatcherOptions{
		BindingBudget: func() time.Duration { return time.Hour },
		Now:           func() time.Time { return end },
	})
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
func BenchmarkWatcherOnEndHostSpan(b *testing.B) {
	spans, end := benchSpans("", "resource.get")
	benchWatcher(b, spans, end)
}

func BenchmarkWatcherOnEndPluginSpan(b *testing.B) {
	spans, end := benchSpans("kubernetes", "plugin.rpc")
	benchWatcher(b, spans, end)
}

func BenchmarkWatcherOnEndBindingSpan(b *testing.B) {
	spans, end := benchSpans("", telemetrykeys.SpanBindingHandle)
	benchWatcher(b, spans, end)
}

func spanWith(res *resource.Resource, end time.Time, attrs ...attribute.KeyValue) sdktrace.ReadOnlySpan {
	return tracetest.SpanStub{Name: "plugin.rpc", StartTime: end.Add(-time.Second), EndTime: end, Attributes: attrs, Resource: res}.Snapshot()
}

// A resource that names the plugin, even by an empty id, decides it: a span attribute does not.
// The watcher keeps the answer for the last resource, so resources are alternated here.
func TestWatcherPluginFromResourceWinsAndSurvivesAlternatingResources(t *testing.T) {
	end := time.Now()
	w := profwindow.NewWatcher(profwindow.WatcherOptions{Now: func() time.Time { return end }})
	id := string(telemetrykeys.AttrPluginID)
	kube := resource.NewSchemaless(attribute.String(id, "kubernetes"))
	empty := resource.NewSchemaless(attribute.String(id, ""))
	bare := resource.NewSchemaless(attribute.String("service.name", "omniview"))

	for range 3 {
		w.OnEnd(spanWith(kube, end))
		w.OnEnd(spanWith(empty, end, attribute.String(id, "evil")))
		w.OnEnd(spanWith(bare, end, attribute.String(id, "flux")))
	}
	if got := w.Dominant(); got != "kubernetes" && got != "flux" {
		t.Fatalf("dominant plugin %q: want kubernetes or flux", got)
	}
	w2 := profwindow.NewWatcher(profwindow.WatcherOptions{Now: func() time.Time { return end }})
	w2.OnEnd(spanWith(empty, end, attribute.String(id, "evil")))
	if got := w2.Dominant(); got != "" {
		t.Fatalf("a resource with an empty plugin id gave the span to %q", got)
	}
}

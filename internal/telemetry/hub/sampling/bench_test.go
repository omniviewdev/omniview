package sampling

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// benchSpans returns n ended-span snapshots shaped like the overhead harness's: five string
// attributes, about 5 ms long, unsampled, two spans per trace.
func benchSpans(n int) []sdktrace.ReadOnlySpan {
	names := []string{"exec.write", "resource.get", "plugin.rpc", "metric.query", "logs.batch"}
	end := time.Now()
	out := make([]sdktrace.ReadOnlySpan, 0, n)
	for i := range n {
		var tid trace.TraceID
		binary.BigEndian.PutUint64(tid[8:], uint64(i/2+1))
		var sid trace.SpanID
		binary.BigEndian.PutUint64(sid[:], uint64(i+1))
		out = append(out, tracetest.SpanStub{
			Name: names[i%len(names)],
			SpanContext: trace.NewSpanContext(trace.SpanContextConfig{
				TraceID: tid, SpanID: sid, TraceFlags: 0,
			}),
			StartTime: end.Add(-5 * time.Millisecond),
			EndTime:   end,
			Attributes: []attribute.KeyValue{
				attribute.String("omniview.op.domain", "resource"),
				attribute.String("omniview.connection.ref", "9f2c4be01a7d3e55"),
				attribute.String("omniview.outcome", "success"),
				attribute.String("omniview.resource.kind_class", "core"),
				attribute.String("omniview.count_bucket", "2-10"),
			},
		}.Snapshot())
	}
	return out
}

func BenchmarkAggregatorOnEnd(b *testing.B) {
	a := NewAggregator(AggregatorOptions{})
	spans := benchSpans(1024)
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		a.OnEnd(spans[i%len(spans)])
		i++
	}
}

// BenchmarkKeepOnEndHeld is the usual case: an unsampled span that neither fails nor runs slow
// is held until it expires or the cap evicts it.
func BenchmarkKeepOnEndHeld(b *testing.B) {
	k := NewKeep(discardProcessor{}, KeepOptions{})
	spans := benchSpans(1 << 15)
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		k.OnEnd(spans[i%len(spans)])
		i++
	}
}

func BenchmarkRateLimitShouldSample(b *testing.B) {
	s := NewSampler(NewRateLimit(DefaultStoreRate, nil))
	ctx := context.Background()
	names := []string{"exec.write", "resource.get", "plugin.rpc", "metric.query", "logs.batch"}
	b.ReportAllocs()
	b.ResetTimer()
	i := 0
	for b.Loop() {
		s.ShouldSample(sdktrace.SamplingParameters{ParentContext: ctx, Name: names[i%len(names)]})
		i++
	}
}

type discardProcessor struct{}

func (discardProcessor) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (discardProcessor) OnEnd(sdktrace.ReadOnlySpan)                     {}
func (discardProcessor) Shutdown(context.Context) error                  { return nil }
func (discardProcessor) ForceFlush(context.Context) error                { return nil }

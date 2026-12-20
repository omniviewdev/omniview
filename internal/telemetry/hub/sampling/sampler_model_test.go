package sampling

import (
	"context"
	"reflect"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

type recordOnlyRef struct{}

func (recordOnlyRef) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	return sdktrace.SamplingResult{Decision: sdktrace.RecordOnly, Tracestate: trace.SpanContextFromContext(p.ParentContext).TraceState(), Attributes: nil}
}
func (recordOnlyRef) Description() string { return "RecordOnly" }

// TestSamplerDecidesAsParentBased compares the hub's sampler with the SDK's ParentBased built
// from the same rules, for every kind of parent.
func TestSamplerDecidesAsParentBased(t *testing.T) {
	ts, err := trace.ParseTraceState("k=v")
	if err != nil {
		t.Fatal(err)
	}
	tid, sid := trace.TraceID{1}, trace.SpanID{2}
	parents := map[string]trace.SpanContext{"none": {}}
	for _, remote := range []bool{false, true} {
		for _, flags := range []trace.TraceFlags{0, trace.FlagsSampled} {
			name := map[bool]string{false: "local", true: "remote"}[remote]
			if flags != 0 {
				name += "-sampled"
			}
			parents[name] = trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: flags, TraceState: ts, Remote: remote})
		}
	}
	for _, rate := range []float64{0, 0.1, 5} {
		for name, psc := range parents {
			c1, c2 := newClock(), newClock()
			got := NewSampler(NewRateLimit(rate, c1.Now))
			want := sdktrace.ParentBased(NewRateLimit(rate, c2.Now),
				sdktrace.WithLocalParentNotSampled(recordOnlyRef{}), sdktrace.WithRemoteParentNotSampled(recordOnlyRef{}))
			for i := range 4 {
				p := sdktrace.SamplingParameters{ParentContext: trace.ContextWithSpanContext(context.Background(), psc), TraceID: tid, Name: "op", Kind: trace.SpanKindInternal}
				if g, w := got.ShouldSample(p), want.ShouldSample(p); !reflect.DeepEqual(g, w) {
					t.Fatalf("rate %v parent %s call %d: %+v, want %+v", rate, name, i, g, w)
				}
			}
		}
	}
}

func TestRateLimitRateAndScaleCompose(t *testing.T) {
	c := newClock()
	r := NewRateLimit(10, c.Now)
	r.SetScale(0.5)
	r.SetRate(4)
	if got := r.effectiveRate(); got != 2 {
		t.Fatalf("effective rate %v, want 2", got)
	}
	r.SetScale(0)
	if got := r.effectiveRate(); got != 0 {
		t.Fatalf("effective rate %v, want 0", got)
	}
}

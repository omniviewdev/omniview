package sampling

import (
	"encoding/binary"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// TestKeepMatchesTheQueueItReplaced drives Keep and the map-and-queue Keep it replaced with
// the same spans and clock, with a small cap and window so spans are evicted, expire and are
// rescued often, and requires the same spans forwarded, in the same order, and the same counters.
func TestKeepMatchesTheQueueItReplaced(t *testing.T) {
	for seed := uint64(1); seed <= 400; seed++ {
		r := rand.New(rand.NewPCG(seed, 3)) //nolint:gosec // Test data.
		c := newClock()
		opts := KeepOptions{Slow: 100 * time.Millisecond, Window: time.Duration(2+r.IntN(20)) * time.Second, MaxSpans: 2 + r.IntN(30), Now: c.Now}
		var gotRec, wantRec recorder
		got, want := NewKeep(&gotRec, opts), newRefKeep(&wantRec, opts)
		traces := 3 + r.IntN(12)
		for i := range 400 {
			c.Advance(time.Duration(r.IntN(1500)) * time.Millisecond)
			var tid trace.TraceID
			binary.BigEndian.PutUint64(tid[8:], uint64(r.IntN(traces)+1))
			var sid trace.SpanID
			binary.BigEndian.PutUint64(sid[:], uint64(i+1))
			flags := trace.TraceFlags(0)
			if r.IntN(15) == 0 {
				flags = trace.FlagsSampled
			}
			stub := tracetest.SpanStub{
				Name:        "op",
				SpanContext: trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: flags, TraceState: trace.TraceState{}, Remote: false}),
				StartTime:   c.Now(),
				EndTime:     c.Now().Add(time.Duration(r.IntN(120)) * time.Millisecond),
			}
			if r.IntN(12) == 0 {
				stub.Status = sdktrace.Status{Code: codes.Error, Description: ""}
			}
			snap := stub.Snapshot()
			got.OnEnd(snap)
			want.OnEnd(snap)

			if !slices.Equal(gotRec.ids, wantRec.ids) || !slices.Equal(gotRec.cnt, wantRec.cnt) {
				t.Fatalf("seed %d step %d: forwarded %v, want %v", seed, i, gotRec.ids, wantRec.ids)
			}
			if g, w := got.Stats(), want.Stats(); g != w {
				t.Fatalf("seed %d step %d: stats %+v, want %+v", seed, i, g, w)
			}
		}
	}
}

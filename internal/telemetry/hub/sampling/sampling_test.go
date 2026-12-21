package sampling

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	metricpb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

// clock is a settable test clock.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func provider(t *testing.T, sampler sdktrace.Sampler, ps ...sdktrace.SpanProcessor) trace.Tracer {
	t.Helper()
	opts := []sdktrace.TracerProviderOption{sdktrace.WithSampler(sampler)}
	for _, p := range ps {
		opts = append(opts, sdktrace.WithSpanProcessor(p))
	}
	tp := sdktrace.NewTracerProvider(opts...)
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return tp.Tracer("test")
}

// span starts and ends a span at the clock's time, lasting d, optionally in error.
func span(ctx context.Context, tr trace.Tracer, c *clock, name string, d time.Duration, fail bool) (context.Context, trace.Span) {
	start := c.Now()
	ctx, s := tr.Start(ctx, name, trace.WithTimestamp(start))
	if fail {
		s.SetStatus(codes.Error, "boom")
	}
	return ctx, endAt{Span: s, at: start.Add(d)}
}

type endAt struct {
	trace.Span
	at time.Time
}

func (e endAt) End(...trace.SpanEndOption) { e.Span.End(trace.WithTimestamp(e.at)) }

func names(spans []sdktrace.ReadOnlySpan) map[string]int {
	out := map[string]int{}
	for _, s := range spans {
		out[s.Name()]++
	}
	return out
}

func TestRateLimitKeepsRatePerRootName(t *testing.T) {
	c := newClock()
	rec := tracetest.NewSpanRecorder()
	tr := provider(t, NewSampler(NewRateLimit(0.1, c.Now)), rec)
	sampled := func(name string) int {
		n := 0
		for i := 0; i < 50; i++ {
			_, s := tr.Start(context.Background(), name)
			if s.SpanContext().IsSampled() {
				n++
			}
			if !s.IsRecording() {
				t.Fatal("unsampled roots must still record")
			}
			s.End()
		}
		return n
	}
	if n := sampled("a"); n != 1 {
		t.Fatalf("first burst: %d sampled, want 1", n)
	}
	if n := sampled("b"); n != 1 {
		t.Fatalf("other name has its own bucket: %d sampled, want 1", n)
	}
	c.Advance(5 * time.Second)
	if n := sampled("a"); n != 0 {
		t.Fatalf("after 5 s at 0.1/s: %d sampled, want 0", n)
	}
	c.Advance(5 * time.Second)
	if n := sampled("a"); n != 1 {
		t.Fatalf("after 10 s at 0.1/s: %d sampled, want 1", n)
	}
}

func TestRateLimitScaleAndChildren(t *testing.T) {
	c := newClock()
	rl := NewRateLimit(10, c.Now)
	tr := provider(t, NewSampler(rl), tracetest.NewSpanRecorder())

	ctx, root := tr.Start(context.Background(), "root")
	if !root.SpanContext().IsSampled() {
		t.Fatal("first root should be sampled")
	}
	_, child := tr.Start(ctx, "child")
	if !child.SpanContext().IsSampled() {
		t.Fatal("children of a sampled root are sampled")
	}

	rl.SetScale(0)
	ctx2, root2 := tr.Start(context.Background(), "root")
	if root2.SpanContext().IsSampled() {
		t.Fatal("scale 0 samples nothing")
	}
	_, child2 := tr.Start(ctx2, "child")
	if child2.SpanContext().IsSampled() || !child2.IsRecording() {
		t.Fatal("children of an unsampled root are recorded, not sampled")
	}
	rl.SetScale(7) // clamped to 1
	c.Advance(time.Second)
	if _, s := tr.Start(context.Background(), "root"); !s.SpanContext().IsSampled() {
		t.Fatal("scale above 1 is clamped to 1")
	}
}

func TestKeepPromotesErrorTraceWhole(t *testing.T) {
	c := newClock()
	rec := tracetest.NewSpanRecorder()
	keep := NewKeep(rec, KeepOptions{Now: c.Now})
	tr := provider(t, NewSampler(NewRateLimit(0, c.Now)), keep)

	ctx, root := span(context.Background(), tr, c, "root", 10*time.Millisecond, false)
	_, ok1 := span(ctx, tr, c, "ok", time.Millisecond, false)
	ok1.End()
	_, bad := span(ctx, tr, c, "bad", time.Millisecond, true)
	bad.End()
	root.End() // ends after the promotion: followed

	// An ordinary trace stays in memory.
	ctx2, root2 := span(context.Background(), tr, c, "root", time.Millisecond, false)
	_, ok2 := span(ctx2, tr, c, "ok", time.Millisecond, false)
	ok2.End()
	root2.End()

	got := rec.Ended()
	if want := map[string]int{"ok": 1, "bad": 1, "root": 1}; fmt.Sprint(names(got)) != fmt.Sprint(want) {
		t.Fatalf("forwarded %v, want %v", names(got), want)
	}
	for _, s := range got {
		if !s.SpanContext().IsSampled() {
			t.Fatalf("forwarded span %s not marked sampled", s.Name())
		}
	}
	st := keep.Stats()
	if st.Promoted != 1 || st.Rescued != 1 || st.Followed != 1 || st.Held != 2 {
		t.Fatalf("stats %+v", st)
	}
}

func TestKeepPromotesSlowSpansAndForwardsSampled(t *testing.T) {
	c := newClock()
	rec := tracetest.NewSpanRecorder()
	rl := NewRateLimit(0, c.Now)
	keep := NewKeep(rec, KeepOptions{Now: c.Now})
	tr := provider(t, NewSampler(rl), keep)

	_, slow := span(context.Background(), tr, c, "slow", 300*time.Millisecond, false)
	slow.End()
	_, fast := span(context.Background(), tr, c, "fast", 249*time.Millisecond, false)
	fast.End()
	rl.SetRate(100)
	_, sampled := span(context.Background(), tr, c, "sampled", time.Millisecond, false)
	sampled.End()

	if got := names(rec.Ended()); got["slow"] != 1 || got["fast"] != 0 || got["sampled"] != 1 {
		t.Fatalf("forwarded %v", got)
	}
}

func TestKeepWindowAndCap(t *testing.T) {
	c := newClock()
	rec := tracetest.NewSpanRecorder()
	keep := NewKeep(rec, KeepOptions{Now: c.Now, MaxSpans: 3})
	tr := provider(t, NewSampler(NewRateLimit(0, c.Now)), keep)

	ctx, root := span(context.Background(), tr, c, "root", time.Minute, false)
	_, old := span(ctx, tr, c, "old", time.Millisecond, false)
	old.End()
	c.Advance(31 * time.Second)
	_, bad := span(ctx, tr, c, "bad", time.Millisecond, true)
	bad.End()
	if got := names(rec.Ended()); got["old"] != 0 || got["bad"] != 1 {
		t.Fatalf("a span older than the window must not be rescued: %v", got)
	}
	root.End()

	for i := 0; i < 5; i++ {
		_, s := span(context.Background(), tr, c, "filler", time.Millisecond, false)
		s.End()
	}
	if st := keep.Stats(); st.Held != 3 || st.Evicted != 3 {
		t.Fatalf("cap: %+v (want 3 held, 3 evicted: 1 by age, 2 by cap)", st)
	}
}

// TestKeepSpanMix is the X2 acceptance check: with a low store rate, every error and slow span
// still reaches the store.
func TestKeepSpanMix(t *testing.T) {
	c := newClock()
	rec := tracetest.NewSpanRecorder()
	agg := NewAggregator(AggregatorOptions{Now: c.Now})
	tr := provider(t, NewSampler(NewRateLimit(DefaultStoreRate, c.Now)), agg, NewKeep(rec, KeepOptions{Now: c.Now}))

	var wantErr, wantSlow, total int
	for i := 0; i < 5000; i++ {
		c.Advance(5 * time.Millisecond)
		fail, slow := i%20 == 0, i%33 == 0
		d := time.Millisecond
		if slow {
			d = 400 * time.Millisecond
		}
		ctx, root := span(context.Background(), tr, c, fmt.Sprintf("op.%d", i%7), d, false)
		_, child := span(ctx, tr, c, "child", time.Millisecond, fail)
		child.End()
		root.End()
		total += 2
		if fail {
			wantErr++
		}
		if slow {
			wantSlow++
		}
	}
	var gotErr, gotSlow int
	for _, s := range rec.Ended() {
		if s.Status().Code == codes.Error {
			gotErr++
		}
		if s.EndTime().Sub(s.StartTime()) > DefaultSlow {
			gotSlow++
		}
	}
	if gotErr != wantErr || gotSlow != wantSlow {
		t.Fatalf("kept %d/%d error and %d/%d slow spans", gotErr, wantErr, gotSlow, wantSlow)
	}
	if n := len(rec.Ended()); n > total/4 {
		t.Fatalf("kept %d of %d spans; the store rate should keep far fewer", n, total)
	}
	var counted uint64
	for _, a := range agg.DrainAll() {
		counted += a.Count
	}
	if counted != uint64(total) {
		t.Fatalf("aggregates counted %d spans, want every one of %d", counted, total)
	}
}

func TestAggregator(t *testing.T) {
	c := newClock()
	agg := NewAggregator(AggregatorOptions{Now: c.Now, MaxKeys: 3})
	tr := provider(t, NewSampler(NewRateLimit(0, c.Now)), agg)

	for _, d := range []time.Duration{0, time.Millisecond, 2 * time.Millisecond, 3 * time.Millisecond} {
		_, s := span(context.Background(), tr, c, "list", d, false)
		s.End()
	}
	_, s := span(context.Background(), tr, c, "list", 5*time.Millisecond, true)
	s.SetAttributes(ErrorTypeKey.String("timeout"))
	s.End()
	_, s = span(context.Background(), tr, c, "get", time.Millisecond, false)
	s.SetAttributes(OutcomeKey.String("canceled"))
	s.End()
	_, s = span(context.Background(), tr, c, "overflow", time.Millisecond, false)
	s.End()

	if got := agg.Drain(); len(got) != 0 {
		t.Fatalf("the current minute is not drained yet: %v", got)
	}
	c.Advance(time.Minute)
	got := agg.Drain()
	byKey := map[AggregateKey]Aggregate{}
	for _, a := range got {
		byKey[a.Key] = a
	}
	ok := byKey[AggregateKey{Name: "list", Outcome: "success"}]
	if ok.Count != 4 || ok.ZeroCount != 1 || ok.Min != 0 || ok.Max != 3 || ok.Sum != 6 {
		t.Fatalf("list success: %+v", ok)
	}
	var inBuckets uint64
	for _, n := range ok.Buckets {
		inBuckets += n
	}
	if inBuckets+ok.ZeroCount != ok.Count {
		t.Fatalf("buckets hold %d + zero %d, count %d", inBuckets, ok.ZeroCount, ok.Count)
	}
	if a := byKey[AggregateKey{Name: "list", Outcome: "error", ErrorType: "timeout"}]; a.Count != 1 {
		t.Fatalf("error series: %+v", got)
	}
	if a := byKey[AggregateKey{Name: "get", Outcome: "canceled"}]; a.Count != 1 {
		t.Fatalf("outcome attribute wins over status: %+v", got)
	}
	if a := byKey[AggregateKey{Name: OtherSpanName, Outcome: "success"}]; a.Count != 1 {
		t.Fatalf("names past the key cap fold into %q: %+v", OtherSpanName, got)
	}
	if len(agg.Drain()) != 0 {
		t.Fatal("drained minutes are forgotten")
	}
}

func TestBucketIndex(t *testing.T) {
	for _, tc := range []struct {
		v    float64
		want int32
	}{{1, -1}, {1.0001, 0}, {2, 7}, {2.0001, 8}, {0.5, -9}, {1000, 79}} {
		if got := bucketIndex(tc.v); got != tc.want {
			t.Errorf("bucketIndex(%v) = %d, want %d", tc.v, got, tc.want)
		}
	}
}

func TestAggregatesToOTLP(t *testing.T) {
	if AggregatesToOTLP(nil, nil) != nil {
		t.Fatal("no aggregates, no request")
	}
	start := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	res := resource.NewSchemaless(attribute.String("service.name", "omniview"))
	req := AggregatesToOTLP(res, []Aggregate{{
		Key: AggregateKey{Name: "list", Outcome: "error", ErrorType: "timeout"}, Start: start,
		Count: 3, Sum: 7, Min: 1, Max: 4, Offset: -1, Buckets: []uint64{1, 0, 2},
	}})
	rm := req.GetResourceMetrics()[0]
	if rm.GetResource().GetAttributes()[0].GetValue().GetStringValue() != "omniview" {
		t.Fatalf("resource: %v", rm.GetResource())
	}
	m := rm.GetScopeMetrics()[0].GetMetrics()[0]
	if m.GetName() != SpanDurationMetric || m.GetUnit() != "ms" {
		t.Fatalf("metric %s %s", m.GetName(), m.GetUnit())
	}
	eh := m.GetExponentialHistogram()
	if eh.GetAggregationTemporality() != metricpb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA {
		t.Fatal("aggregates are deltas")
	}
	dp := eh.GetDataPoints()[0]
	if dp.GetCount() != 3 || dp.GetSum() != 7 || dp.GetScale() != HistogramScale || dp.GetPositive().GetOffset() != -1 ||
		len(dp.GetAttributes()) != 3 || dp.GetTimeUnixNano()-dp.GetStartTimeUnixNano() != uint64(time.Minute) {
		t.Fatalf("data point %v", dp)
	}
}

func selectorRig(t *testing.T, o SelectorOptions) (*Selector, *tracetest.SpanRecorder, trace.Tracer, *clock) {
	t.Helper()
	c := newClock()
	o.Now = c.Now
	rec := tracetest.NewSpanRecorder()
	sel := NewSelector(rec, o)
	return sel, rec, provider(t, sdktrace.AlwaysSample(), sel), c
}

func runTrace(tr trace.Tracer, c *clock, root string, fail bool) {
	ctx, r := span(context.Background(), tr, c, root, time.Millisecond, false)
	_, child := span(ctx, tr, c, "child", time.Millisecond, fail)
	child.End()
	r.End()
}

func TestSourceFailureAfterSuccessfulRPC(t *testing.T) {
	sel, rec, tr, c := selectorRig(t, SelectorOptions{})
	sel.SetMode(UploadErrors)
	ctx, root := span(context.Background(), tr, c, "ui.interaction", time.Millisecond, false)
	backend, dispatch := span(ctx, tr, c, "binding.handle", time.Millisecond, false)
	_, open := span(backend, tr, c, "viewdata.open", time.Millisecond, false)
	open.End()
	dispatch.End()
	root.End()
	if len(rec.Ended()) != 0 {
		t.Fatal("a successful open cannot authorize an error-only upload")
	}
	c.Advance(5 * time.Second)
	_, failure := span(ctx, tr, c, "frontend.source_view.sync", time.Millisecond, true)
	failure.End()
	if got := names(rec.Ended()); len(got) != 4 || got["frontend.source_view.sync"] != 1 {
		t.Fatalf("missing source failure or preceding RPC context: %v", got)
	}
}

func TestSourceFailureWithMissingPageRoot(t *testing.T) {
	sel, rec, tr, c := selectorRig(t, SelectorOptions{})
	sel.SetMode(UploadErrors)
	ctx, _ := span(context.Background(), tr, c, "ui.interaction", time.Millisecond, false)
	_, failure := span(ctx, tr, c, "frontend.source_view.sync", time.Millisecond, true)
	failure.End()
	if got := names(rec.Ended()); got["frontend.source_view.sync"] != 1 {
		t.Fatalf("page batch lost the failed child: %v", got)
	}
}

func TestSelectorModes(t *testing.T) {
	sel, rec, tr, c := selectorRig(t, SelectorOptions{})
	runTrace(tr, c, "a", true)
	if len(rec.Ended()) != 0 {
		t.Fatal("UploadNone uploads nothing")
	}

	sel.SetMode(UploadErrors)
	runTrace(tr, c, "a", false)
	runTrace(tr, c, "a", true)
	if got := names(rec.Ended()); got["a"] != 1 || got["child"] != 1 {
		t.Fatalf("UploadErrors keeps the error trace whole and nothing else: %v", got)
	}

	sel.SetMode(UploadAll)
	rec.Reset()
	runTrace(tr, c, "a", false) // the 1/min bucket for "a" is full
	runTrace(tr, c, "a", false)
	runTrace(tr, c, "b", false)
	if got := names(rec.Ended()); got["a"] != 1 || got["b"] != 1 || got["child"] != 2 {
		t.Fatalf("UploadAll keeps one ordinary trace per root name per minute: %v", got)
	}
	c.Advance(time.Minute)
	runTrace(tr, c, "a", false)
	if got := names(rec.Ended()); got["a"] != 2 {
		t.Fatalf("the per-root bucket refills: %v", got)
	}
	st := sel.Stats()
	if st.Traces != 4 || st.ErrorTraces != 1 || st.RootRate != 2 {
		t.Fatalf("stats %+v", st)
	}
}

func TestSelectorErrorAndDayBudgets(t *testing.T) {
	sel, rec, tr, c := selectorRig(t, SelectorOptions{SessionDaySpans: 150})
	sel.SetMode(UploadErrors)
	for i := 0; i < 70; i++ {
		runTrace(tr, c, "a", true)
	}
	if st := sel.Stats(); st.ErrorTraces != 60 || st.ErrorBudget != 20 {
		t.Fatalf("60 error traces per minute: %+v", st)
	}
	c.Advance(time.Minute)
	for i := 0; i < 70; i++ {
		runTrace(tr, c, "a", true)
	}
	st := sel.Stats()
	if len(rec.Ended()) != 150 || st.DayBudget == 0 || st.SessionDayTotal != 150 {
		t.Fatalf("session-day budget of 150 spans: uploaded %d, %+v", len(rec.Ended()), st)
	}
	c.Advance(24 * time.Hour)
	runTrace(tr, c, "a", true)
	if st2 := sel.Stats(); st2.SessionDayTotal != 2 {
		t.Fatalf("the day budget resets after 24 h: %+v", st2)
	}
}

func TestSelectorWaitsForRoot(t *testing.T) {
	sel, rec, tr, c := selectorRig(t, SelectorOptions{})
	sel.SetMode(UploadErrors)

	// A root that never ends: its spans expire.
	ctx, _ := span(context.Background(), tr, c, "stuck", time.Millisecond, false)
	_, child := span(ctx, tr, c, "child", time.Millisecond, true)
	child.End()
	c.Advance(31 * time.Second)
	runTrace(tr, c, "x", false)
	if st := sel.Stats(); st.NoRoot != 1 {
		t.Fatalf("a trace without its root expires: %+v", st)
	}

	// A child that ends after its root follows the root's decision.
	rec.Reset()
	ctx, root := span(context.Background(), tr, c, "late", time.Millisecond, false)
	_, early := span(ctx, tr, c, "early", time.Millisecond, true)
	early.End()
	_, late := span(ctx, tr, c, "late-child", time.Millisecond, false)
	root.End()
	late.End()
	if got := names(rec.Ended()); got["late-child"] != 1 || got["early"] != 1 || got["late"] != 1 {
		t.Fatalf("late child follows the kept trace: %v", got)
	}

	sel.SetScale(0)
	rec.Reset()
	runTrace(tr, c, "a", true)
	if len(rec.Ended()) != 0 {
		t.Fatal("scale 0 uploads nothing")
	}
}

func TestSelectorLateChildAfterDowngrade(t *testing.T) {
	sel, rec, tr, c := selectorRig(t, SelectorOptions{})
	sel.SetMode(UploadAll)
	ctx, root := span(context.Background(), tr, c, "ok", time.Millisecond, false)
	_, late := span(ctx, tr, c, "late-child", time.Millisecond, false)
	root.End() // kept under UploadAll
	sel.SetMode(UploadErrors)
	late.End()
	if got := names(rec.Ended()); got["ok"] != 1 || got["late-child"] != 0 {
		t.Fatalf("an ordinary trace's late child is not uploaded after a downgrade to UploadErrors: %v", got)
	}
}

// Two host segments of one page trace, each a local root under the page's remote span: the first
// ends ordinary and is dropped, and the second, which fails, is still uploaded with its child.
func TestSelectorLaterErrorSegmentOfADroppedTrace(t *testing.T) {
	sel, rec, tr, c := selectorRig(t, SelectorOptions{})
	sel.SetMode(UploadErrors)
	page := trace.ContextWithRemoteSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1}, SpanID: trace.SpanID{1}, TraceFlags: trace.FlagsSampled, Remote: true,
	}))
	_, fast := span(page, tr, c, "fast", time.Millisecond, false)
	fast.End()
	ctx, failed := span(page, tr, c, "failed", time.Millisecond, false)
	_, child := span(ctx, tr, c, "child", time.Millisecond, true)
	child.End()
	failed.End()
	_, after := span(page, tr, c, "after", time.Millisecond, false)
	after.End()
	if got := names(rec.Ended()); got["fast"] != 0 || got["failed"] != 1 || got["child"] != 1 || got["after"] != 1 {
		t.Fatalf("the failed segment and what follows it are uploaded, the earlier ordinary one is not: %v", got)
	}
	if st := sel.Stats(); st.ErrorTraces != 1 || st.Mode != 1 {
		t.Fatalf("stats %+v", st)
	}
}

// TestPipelineConcurrent runs the whole tree under the race detector.
func TestPipelineConcurrent(t *testing.T) {
	up := tracetest.NewSpanRecorder()
	store := tracetest.NewSpanRecorder()
	sel := NewSelector(up, SelectorOptions{})
	sel.SetMode(UploadAll)
	agg := NewAggregator(AggregatorOptions{})
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSampler(NewSampler(NewRateLimit(DefaultStoreRate, nil))),
		sdktrace.WithSpanProcessor(agg),
		sdktrace.WithSpanProcessor(NewKeep(Fanout(store, sel), KeepOptions{})),
	)
	tr := tp.Tracer("test")
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				ctx, root := tr.Start(context.Background(), fmt.Sprintf("op.%d", i%5))
				_, child := tr.Start(ctx, "child")
				if i%10 == g {
					child.RecordError(errors.New("x"))
					child.SetStatus(codes.Error, "x")
				}
				child.End()
				root.End()
			}
		}(g)
	}
	wg.Wait()
	if err := tp.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	var counted uint64
	for _, a := range agg.DrainAll() {
		counted += a.Count
	}
	if counted != 8*500*2 {
		t.Fatalf("aggregated %d spans, want %d", counted, 8*500*2)
	}
	if len(store.Ended()) == 0 || len(up.Ended()) == 0 {
		t.Fatalf("store got %d, upload got %d", len(store.Ended()), len(up.Ended()))
	}
}

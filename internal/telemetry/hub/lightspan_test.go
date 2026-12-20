package hub

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// The light tracer must record what the SDK's tracer records. These tests drive both with the
// same scripts of span operations and compare every span the processors see.

// view is what a processor can read from an ended span, with ids replaced by the order the
// spans started in.
type view struct {
	logical, parentLogical int
	name                   string
	sampled                bool
	traceState             string
	hasParent              bool
	kind                   trace.SpanKind
	start, end             time.Time
	attrs                  []attribute.KeyValue
	events                 []sdktrace.Event
	links                  []sdktrace.Link
	status                 sdktrace.Status
	droppedAttrs           int
	droppedEvents          int
	droppedLinks           int
	children               int
	scope                  instrumentation.Scope
	res                    *resource.Resource
}

// capture records a view of each span as it ends. It also reads the span again at the end of
// the test (late), because processors keep spans.
type capture struct {
	mu    sync.Mutex
	spans []sdktrace.ReadOnlySpan
	views []view
	ids   map[trace.SpanID]int
}

func newCapture() *capture { return &capture{ids: map[trace.SpanID]int{}} }

func (c *capture) OnStart(_ context.Context, s sdktrace.ReadWriteSpan) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ids[s.SpanContext().SpanID()] = len(c.ids)
}

func (c *capture) OnEnd(s sdktrace.ReadOnlySpan) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.spans = append(c.spans, s)
	c.views = append(c.views, c.viewOf(s))
}

func (c *capture) viewOf(s sdktrace.ReadOnlySpan) view {
	parent := -1
	if p := s.Parent().SpanID(); p.IsValid() {
		if i, ok := c.ids[p]; ok {
			parent = i
		}
	}
	return view{
		logical:       c.ids[s.SpanContext().SpanID()],
		parentLogical: parent,
		name:          s.Name(),
		sampled:       s.SpanContext().IsSampled(),
		traceState:    s.SpanContext().TraceState().String(),
		hasParent:     s.Parent().IsValid(),
		kind:          s.SpanKind(),
		start:         s.StartTime(),
		end:           s.EndTime(),
		attrs:         slices.Clone(s.Attributes()),
		events:        slices.Clone(s.Events()),
		links:         slices.Clone(s.Links()),
		status:        s.Status(),
		droppedAttrs:  s.DroppedAttributes(),
		droppedEvents: s.DroppedEvents(),
		droppedLinks:  s.DroppedLinks(),
		children:      s.ChildSpanCount(),
		scope:         s.InstrumentationScope(),
		res:           s.Resource(),
	}
}

func (*capture) Shutdown(context.Context) error   { return nil }
func (*capture) ForceFlush(context.Context) error { return nil }

// testSampler decides by span name: "drop" spans are dropped, "rec" spans are recorded only,
// "attr" spans get an attribute from the sampler, the rest are sampled.
type testSampler struct{}

func (testSampler) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	ts := trace.SpanContextFromContext(p.ParentContext).TraceState()
	r := sdktrace.SamplingResult{Decision: sdktrace.RecordAndSample, Tracestate: ts, Attributes: nil}
	switch {
	case len(p.Name) >= 4 && p.Name[:4] == "drop":
		r.Decision = sdktrace.Drop
	case len(p.Name) >= 3 && p.Name[:3] == "rec":
		r.Decision = sdktrace.RecordOnly
	case len(p.Name) >= 4 && p.Name[:4] == "attr":
		r.Attributes = []attribute.KeyValue{attribute.String("sampler.attr", "x"), attribute.String("a", "from-sampler")}
	}
	return r
}

func (testSampler) Description() string { return "test" }

var testRes = //nolint:gochecknoglobals // A fixed test resource.
resource.NewSchemaless(attribute.String("service.name", "light-test"))

// tracers builds an SDK tracer and a light tracer that capture into separate captures.
func tracers(t *testing.T, name string) (trace.Tracer, trace.Tracer, *capture, *capture) {
	t.Helper()
	sdkCap, lightCap := newCapture(), newCapture()
	sdkTP := sdktrace.NewTracerProvider(sdktrace.WithResource(testRes), sdktrace.WithSampler(testSampler{}), sdktrace.WithSpanProcessor(sdkCap))
	t.Cleanup(func() { _ = sdkTP.Shutdown(context.Background()) })
	lp := newLightProvider(sdkTP, testSampler{}, testRes, lightCap)
	return sdkTP.Tracer(name), lp.tracer(name), sdkCap, lightCap
}

type opKind int

const (
	opStart opKind = iota
	opSetAttrs
	opSetStatus
	opSetName
	opAddEvent
	opRecordError
	opAddLink
	opEnd
	opProbe
	numOps
)

type step struct {
	op       opKind
	target   int // span index
	parent   int // span index, or -1
	name     string
	attrs    []attribute.KeyValue
	links    []trace.Link
	kind     trace.SpanKind
	newRoot  bool
	code     codes.Code
	at       time.Time
	hasTime  bool
	errValue error
}

var attrKeys = //nolint:gochecknoglobals // Test data.
[]string{"a", "b", "c", "d", "e", "f", "g", "omniview.outcome", "error.type", ""}

func randAttr(r *rand.Rand, exotic bool) attribute.KeyValue {
	k := attrKeys[r.IntN(len(attrKeys))]
	n := 7
	if exotic {
		n = 12
	}
	switch r.IntN(n) {
	case 0:
		return attribute.String(k, fmt.Sprint("v", r.IntN(4)))
	case 1:
		return attribute.Int64(k, int64(r.IntN(100)))
	case 2:
		return attribute.Bool(k, r.IntN(2) == 0)
	case 3:
		return attribute.Float64(k, float64(r.IntN(100))/8)
	case 4:
		return attribute.StringSlice(k, []string{"x", "y"})
	case 5:
		return attribute.Int64Slice(k, []int64{1, 2, 3})
	case 6:
		return attribute.String(k, "")
	case 7:
		return attribute.KeyValue{Key: attribute.Key(k)} // an empty value: invalid
	case 8:
		return attribute.Slice(k, attribute.StringValue("a"), attribute.Int64Value(1))
	case 9:
		return attribute.Map(k, attribute.String("m", "1"), attribute.String("m", "2"), attribute.Int64("n", 3))
	case 10:
		return attribute.KeyValue{Key: attribute.Key(k), Value: attribute.ByteSliceValue([]byte{1, 2, 3})}
	default:
		return attribute.Slice(k, attribute.MapValue(attribute.String("d", "1"), attribute.String("d", "2")))
	}
}

func randAttrs(r *rand.Rand, most int, exotic bool) []attribute.KeyValue {
	n := r.IntN(most + 1)
	if n == 0 {
		return nil
	}
	out := make([]attribute.KeyValue, n)
	for i := range out {
		out[i] = randAttr(r, exotic)
	}
	return out
}

func randLink(r *rand.Rand) trace.Link {
	if r.IntN(4) == 0 {
		return trace.Link{Attributes: randAttrs(r, 2, false)} // maybe empty: ignored
	}
	var tid trace.TraceID
	var sid trace.SpanID
	tid[0], tid[15], sid[7] = 1, byte(r.IntN(200)+1), byte(r.IntN(200)+1)
	return trace.Link{
		SpanContext: trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled}),
		Attributes:  randAttrs(r, 3, true),
	}
}

var spanNamesForScripts = //nolint:gochecknoglobals // Test data.
[]string{"op.one", "op.two", "attr.op", "rec.op", "drop.op", "op.three"}

//nolint:gocognit // A generator: one switch per operation.
func randScript(seed uint64, exotic bool) []step {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	var script []step
	started := 0
	for i := range 60 {
		at := base.Add(time.Duration(i) * time.Millisecond)
		op := opKind(r.IntN(int(numOps)))
		if started == 0 || (op == opStart && started < 12) {
			s := step{op: opStart, parent: -1, name: spanNamesForScripts[r.IntN(len(spanNamesForScripts))], at: at, hasTime: true}
			if started > 0 && r.IntN(3) != 0 {
				s.parent = r.IntN(started)
			}
			s.attrs = randAttrs(r, 6, exotic)
			s.kind = trace.SpanKind(r.IntN(6))
			s.newRoot = r.IntN(8) == 0
			if r.IntN(5) == 0 {
				for range r.IntN(3) {
					s.links = append(s.links, randLink(r))
				}
			}
			script = append(script, s)
			started++
			continue
		}
		s := step{op: op, target: r.IntN(started), parent: -1, at: at, hasTime: true}
		switch op {
		case opSetAttrs:
			s.attrs = randAttrs(r, 5, exotic)
		case opSetStatus:
			s.code = codes.Code(r.IntN(3))
			s.name = []string{"", "boom", "bad"}[r.IntN(3)]
		case opSetName:
			s.name = fmt.Sprint("renamed", r.IntN(3))
		case opAddEvent:
			s.name = "ev"
			s.attrs = randAttrs(r, 4, exotic)
		case opRecordError:
			s.errValue = errors.New("failure")
			if r.IntN(5) == 0 {
				s.errValue = nil
			}
		case opAddLink:
			s.links = []trace.Link{randLink(r)}
		case opEnd, opStart, opProbe, numOps:
		}
		script = append(script, s)
	}
	for i := range started {
		script = append(script, step{op: opEnd, target: i, parent: -1, at: base.Add(time.Hour), hasTime: true})
	}
	return script
}

// run applies script to tr and returns what the span methods answered along the way.
//
//nolint:gocognit // An interpreter: one case per operation.
func run(tr trace.Tracer, script []step) []string {
	var spans []trace.Span
	var ctxs []context.Context
	var log []string
	for _, s := range script {
		switch s.op {
		case opStart:
			ctx := context.Background()
			if s.parent >= 0 {
				ctx = ctxs[s.parent]
			}
			opts := []trace.SpanStartOption{trace.WithSpanKind(s.kind)}
			if s.hasTime {
				opts = append(opts, trace.WithTimestamp(s.at))
			}
			if s.attrs != nil {
				opts = append(opts, trace.WithAttributes(s.attrs...))
			}
			if s.links != nil {
				opts = append(opts, trace.WithLinks(s.links...))
			}
			if s.newRoot {
				opts = append(opts, trace.WithNewRoot())
			}
			c, sp := tr.Start(ctx, s.name, opts...)
			ctxs, spans = append(ctxs, c), append(spans, sp)
			log = append(log, fmt.Sprint("start recording=", sp.IsRecording(), " sampled=", sp.SpanContext().IsSampled(),
				" valid=", sp.SpanContext().IsValid(), " ctxspan=", trace.SpanFromContext(c).SpanContext().Equal(sp.SpanContext())))
		case opSetAttrs:
			spans[s.target].SetAttributes(s.attrs...)
		case opSetStatus:
			spans[s.target].SetStatus(s.code, s.name)
		case opSetName:
			spans[s.target].SetName(s.name)
		case opAddEvent:
			spans[s.target].AddEvent(s.name, trace.WithTimestamp(s.at), trace.WithAttributes(s.attrs...))
		case opRecordError:
			spans[s.target].RecordError(s.errValue, trace.WithTimestamp(s.at))
		case opAddLink:
			spans[s.target].AddLink(s.links[0])
		case opEnd:
			var opts []trace.SpanEndOption
			if s.hasTime {
				opts = append(opts, trace.WithTimestamp(s.at))
			}
			spans[s.target].End(opts...)
		case opProbe:
			log = append(log, fmt.Sprint("probe recording=", spans[s.target].IsRecording()))
		case numOps:
		}
	}
	return log
}

// byLogical orders views by the span's start order, the order the SDK and the light tracer
// share however the spans ended.
func byLogical(vs []view) []view {
	out := slices.Clone(vs)
	slices.SortFunc(out, func(a, b view) int { return a.logical - b.logical })
	return out
}

func normalize(v view) view {
	// An SDK span with no events or links reports nil in its snapshot; so does the light span.
	if len(v.events) == 0 {
		v.events = nil
	}
	if len(v.links) == 0 {
		v.links = nil
	}
	if len(v.attrs) == 0 {
		v.attrs = nil
	}
	return v
}

func requireSameViews(t *testing.T, want, got []view) {
	t.Helper()
	want, got = byLogical(want), byLogical(got)
	require.Len(t, got, len(want))
	for i := range want {
		w, g := normalize(want[i]), normalize(got[i])
		assert.Equal(t, w.name, g.name, "span %d name", w.logical)
		assert.Equal(t, w.logical, g.logical)
		assert.Equal(t, w.parentLogical, g.parentLogical, "span %d parent", w.logical)
		assert.Equal(t, w.hasParent, g.hasParent, "span %d has parent", w.logical)
		assert.Equal(t, w.sampled, g.sampled, "span %d sampled", w.logical)
		assert.Equal(t, w.traceState, g.traceState, "span %d trace state", w.logical)
		assert.Equal(t, w.kind, g.kind, "span %d kind", w.logical)
		assert.True(t, w.start.Equal(g.start), "span %d start", w.logical)
		assert.True(t, w.end.Equal(g.end), "span %d end: %v != %v", w.logical, w.end, g.end)
		assert.Equal(t, w.attrs, g.attrs, "span %d attributes", w.logical)
		assert.Equal(t, w.events, g.events, "span %d events", w.logical)
		assert.Equal(t, w.links, g.links, "span %d links", w.logical)
		assert.Equal(t, w.status, g.status, "span %d status", w.logical)
		assert.Equal(t, w.droppedAttrs, g.droppedAttrs, "span %d dropped attributes", w.logical)
		assert.Equal(t, w.droppedEvents, g.droppedEvents, "span %d dropped events", w.logical)
		assert.Equal(t, w.droppedLinks, g.droppedLinks, "span %d dropped links", w.logical)
		assert.Equal(t, w.children, g.children, "span %d child count", w.logical)
		assert.Equal(t, w.scope, g.scope, "span %d scope", w.logical)
		assert.True(t, w.res.Equal(g.res), "span %d resource", w.logical)
	}
}

func TestLightSpanMatchesTheSDK(t *testing.T) {
	for _, exotic := range []bool{false, true} {
		t.Run(fmt.Sprint("exotic=", exotic), func(t *testing.T) {
			for seed := uint64(1); seed <= 300; seed++ {
				sdkTr, lightTr, sdkCap, lightCap := tracers(t, "light.test")
				script := randScript(seed, exotic)
				wantLog := run(sdkTr, script)
				gotLog := run(lightTr, script)
				require.Equal(t, wantLog, gotLog, "seed %d: span answers", seed)
				requireSameViews(t, sdkCap.views, lightCap.views)
				if t.Failed() {
					t.Fatalf("seed %d differs", seed)
				}
			}
		})
	}
}

// A span's attribute count past the limit is where the SDK dedupes and drops.
func TestLightSpanMatchesTheSDKPastTheAttributeLimit(t *testing.T) {
	for _, batches := range [][]int{{130}, {60, 60, 20}, {128}, {127, 2}, {200, 1}, {5, 130, 5}} {
		sdkTr, lightTr, sdkCap, lightCap := tracers(t, "light.limit")
		apply := func(tr trace.Tracer) {
			_, sp := tr.Start(context.Background(), "op.limit", trace.WithTimestamp(time.Unix(100, 0)))
			n := 0
			for _, b := range batches {
				kvs := make([]attribute.KeyValue, b)
				for i := range kvs {
					kvs[i] = attribute.Int(fmt.Sprint("k", (n+i)%150), n+i)
				}
				n += b
				sp.SetAttributes(kvs...)
			}
			sp.End(trace.WithTimestamp(time.Unix(101, 0)))
		}
		apply(sdkTr)
		apply(lightTr)
		requireSameViews(t, sdkCap.views, lightCap.views)
		require.NotEmpty(t, lightCap.views)
	}
}

func TestLightSpanMatchesTheSDKWithValueLimits(t *testing.T) {
	t.Setenv("OTEL_SPAN_ATTRIBUTE_VALUE_LENGTH_LIMIT", "4")
	t.Setenv("OTEL_SPAN_EVENT_COUNT_LIMIT", "2")
	sdkTr, lightTr, sdkCap, lightCap := tracers(t, "light.env")
	apply := func(tr trace.Tracer) {
		_, sp := tr.Start(context.Background(), "op.env", trace.WithTimestamp(time.Unix(100, 0)),
			trace.WithAttributes(attribute.String("a", "longer than four"), attribute.StringSlice("b", []string{"abcdefgh", "x"})))
		for i := range 4 {
			sp.AddEvent(fmt.Sprint("e", i), trace.WithTimestamp(time.Unix(100, int64(i))))
		}
		sp.End(trace.WithTimestamp(time.Unix(101, 0)))
	}
	apply(sdkTr)
	apply(lightTr)
	requireSameViews(t, sdkCap.views, lightCap.views)
	require.Equal(t, "long", lightCap.views[0].attrs[0].Value.AsString())
	require.Equal(t, 2, lightCap.views[0].droppedEvents)
}

func TestLightSpanRecordsAPanicWhileEnding(t *testing.T) {
	sdkTr, lightTr, sdkCap, lightCap := tracers(t, "light.panic")
	apply := func(tr trace.Tracer) (recovered any) { //nolint:nonamedreturns // A deferred recover can only hand its value out through a named result.
		defer func() { recovered = recover() }()
		_, sp := tr.Start(context.Background(), "op.panic", trace.WithTimestamp(time.Unix(100, 0)), trace.WithAttributes(attribute.String("a", "b")))
		defer sp.End(trace.WithTimestamp(time.Unix(101, 0)))
		panic(errors.New("kaboom"))
	}
	want, got := apply(sdkTr), apply(lightTr)
	require.Equal(t, fmt.Sprint(want), fmt.Sprint(got), "the panic goes on")
	for _, c := range []*capture{sdkCap, lightCap} {
		require.Len(t, c.views, 1)
		require.Len(t, c.views[0].events, 1)
		c.views[0].events[0].Time = time.Time{} // taken when the event is recorded
	}
	requireSameViews(t, sdkCap.views, lightCap.views)
	require.Equal(t, "exception", lightCap.views[0].events[0].Name)
}

func TestLightSpanIgnoresCallsAfterEnd(t *testing.T) {
	_, lightTr, _, lightCap := tracers(t, "light.after")
	_, sp := lightTr.Start(context.Background(), "op.after", trace.WithTimestamp(time.Unix(100, 0)), trace.WithAttributes(attribute.String("a", "1")))
	sp.End(trace.WithTimestamp(time.Unix(101, 0)))
	sp.SetAttributes(attribute.String("late", "x"))
	sp.SetStatus(codes.Error, "late")
	sp.SetName("late")
	sp.AddEvent("late")
	sp.RecordError(errors.New("late"))
	sp.AddLink(randLink(rand.New(rand.NewPCG(1, 1))))
	sp.End(trace.WithTimestamp(time.Unix(200, 0)))

	require.Len(t, lightCap.views, 1, "a second End does not report the span again")
	v := lightCap.views[0]
	assert.Equal(t, "op.after", v.name)
	assert.Equal(t, []attribute.KeyValue{attribute.String("a", "1")}, v.attrs)
	assert.Empty(t, v.events)
	assert.Equal(t, sdktrace.Status{Code: codes.Unset, Description: ""}, v.status)
	assert.True(t, v.end.Equal(time.Unix(101, 0)))
	assert.False(t, sp.IsRecording())
}

// Spans end and change from many goroutines at once; run with -race.
func TestLightSpanIsSafeForConcurrentUse(t *testing.T) {
	_, lightTr, _, lightCap := tracers(t, "light.race")
	ctx, root := lightTr.Start(context.Background(), "op.root")
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			for j := range 50 {
				_, sp := lightTr.Start(ctx, "op.child")
				var inner sync.WaitGroup
				inner.Go(func() { sp.SetAttributes(attribute.Int("i", i), attribute.Int("j", j)) })
				inner.Go(func() { sp.AddEvent("e") })
				inner.Go(func() { _ = sp.IsRecording() })
				sp.SetStatus(codes.Error, "x")
				sp.End()
				inner.Wait()
			}
		})
	}
	wg.Wait()
	root.End()
	lightCap.mu.Lock()
	defer lightCap.mu.Unlock()
	require.Len(t, lightCap.views, 16*50+1)
	assert.Equal(t, 16*50, lightCap.views[len(lightCap.views)-1].children)
}

func TestLightTracerIsCachedPerScope(t *testing.T) {
	sdkTP := sdktrace.NewTracerProvider()
	t.Cleanup(func() { _ = sdkTP.Shutdown(context.Background()) })
	lp := newLightProvider(sdkTP, testSampler{}, testRes)
	a := lp.tracer("one", trace.WithInstrumentationVersion("1"))
	assert.Same(t, a, lp.tracer("one", trace.WithInstrumentationVersion("1")))
	assert.NotSame(t, a, lp.tracer("one", trace.WithInstrumentationVersion("2")))
	assert.NotSame(t, a, lp.tracer("two", trace.WithInstrumentationVersion("1")))
	assert.Equal(t, "one", a.scope.Name)
	assert.Equal(t, "1", a.scope.Version)
}

func TestLightSpanReportsTheSDKsDefaultScopeName(t *testing.T) {
	sdkTr, lightTr, sdkCap, lightCap := tracers(t, "")
	for _, tr := range []trace.Tracer{sdkTr, lightTr} {
		_, sp := tr.Start(context.Background(), "op.scope", trace.WithTimestamp(time.Unix(100, 0)))
		sp.End(trace.WithTimestamp(time.Unix(101, 0)))
	}
	requireSameViews(t, sdkCap.views, lightCap.views)
	require.NotEmpty(t, lightCap.views[0].scope.Name)
}

// Without timestamps, a span starts when Start runs and ends when End does.
func TestLightSpanTakesTimesFromTheClock(t *testing.T) {
	_, lightTr, _, lightCap := tracers(t, "light.clock")
	before := time.Now()
	_, sp := lightTr.Start(context.Background(), "op.clock")
	time.Sleep(2 * time.Millisecond)
	sp.End()
	after := time.Now()
	require.Len(t, lightCap.views, 1)
	v := lightCap.views[0]
	assert.False(t, v.start.Before(before))
	assert.True(t, v.end.After(v.start))
	assert.False(t, v.end.After(after))
}

// The resource a span reports is the SDK's: the one given, merged with the environment's.
func TestLightSpanReportsTheMergedResource(t *testing.T) {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "deployment.environment=test")
	sdkTr, lightTr, sdkCap, lightCap := tracers(t, "light.res")
	for _, tr := range []trace.Tracer{sdkTr, lightTr} {
		_, sp := tr.Start(context.Background(), "op.res", trace.WithTimestamp(time.Unix(100, 0)))
		sp.End(trace.WithTimestamp(time.Unix(101, 0)))
	}
	requireSameViews(t, sdkCap.views, lightCap.views)
	v, ok := lightCap.views[0].res.Set().Value("deployment.environment")
	require.True(t, ok)
	assert.Equal(t, "test", v.AsString())
}

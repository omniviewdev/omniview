package startup

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

type harness struct {
	join   *Join
	reader *sdkmetric.ManualReader
	spans  *tracetest.InMemoryExporter
}

func newHarness(t *testing.T, o Options) harness {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	spans := tracetest.NewInMemoryExporter()
	o.Meter = sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	o.Tracer = sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans))
	if o.Kind == "" {
		o.Kind = telemetrykeys.StartupKindNormal
	}
	j, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(j.Close)
	return harness{join: j, reader: reader, spans: spans}
}

// collect returns the histogram points by phase and the counter totals by phase ("" for
// session.count).
func (h harness) collect(t *testing.T) (map[string]float64, map[string]int64) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := h.reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	durations, counts := map[string]float64{}, map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			switch d := m.Data.(type) {
			case metricdata.Histogram[float64]:
				for _, p := range d.DataPoints {
					phase, _ := p.Attributes.Value(telemetrykeys.AttrStartupPhase)
					durations[phase.AsString()] = p.Sum
				}
			case metricdata.Sum[int64]:
				for _, p := range d.DataPoints {
					phase, _ := p.Attributes.Value(telemetrykeys.AttrStartupPhase)
					counts[m.Name+"/"+phase.AsString()] += p.Value
				}
			}
		}
	}
	return durations, counts
}

func TestJoinTimesEveryPhaseFromTheOrigin(t *testing.T) {
	origin := time.Unix(1000, 0)
	h := newHarness(t, Options{Origin: origin, Kind: telemetrykeys.StartupKindAfterUpdate})
	h.join.Observe(RuntimeReady, origin.Add(80*time.Millisecond))
	h.join.Observe(WindowShown, origin.Add(900*time.Millisecond))
	h.join.Observe(WindowShown, origin.Add(5*time.Second)) // a later show does not count
	h.join.Observe(PluginsReady, origin.Add(1500*time.Millisecond))
	h.join.Observe("bogus", origin)
	if n := len(h.spans.GetSpans()); n != 0 {
		t.Fatalf("trace emitted before every phase was in: %d spans", n)
	}
	h.join.Observe(UIInteractive, origin.Add(1200*time.Millisecond))

	durations, counts := h.collect(t)
	want := map[string]float64{"runtime_ready": 80, "window_shown": 900, "ui_interactive": 1200, "plugins_ready": 1500}
	for phase, ms := range want {
		if durations[phase] != ms {
			t.Fatalf("durations = %v, want %v", durations, want)
		}
	}
	if counts[telemetrykeys.MetricSessionCount+"/"] != 1 {
		t.Fatalf("session count = %v", counts)
	}

	spans := h.spans.GetSpans()
	if len(spans) != 5 {
		t.Fatalf("want 1 root and 4 phase spans, got %d", len(spans))
	}
	var root tracetest.SpanStub
	children := map[string]tracetest.SpanStub{}
	for _, s := range spans {
		if s.Name == telemetrykeys.SpanAppStartup {
			root = s
			continue
		}
		for _, kv := range s.Attributes {
			if kv.Key == telemetrykeys.AttrStartupPhase {
				children[kv.Value.AsString()] = s
			}
		}
	}
	if !root.StartTime.Equal(origin) || !root.EndTime.Equal(origin.Add(1500*time.Millisecond)) {
		t.Fatalf("root span %v to %v", root.StartTime, root.EndTime)
	}
	// The phases chain in time order: each starts where the one before it ended.
	ui := children["ui_interactive"]
	if !ui.StartTime.Equal(origin.Add(900*time.Millisecond)) || !ui.EndTime.Equal(origin.Add(1200*time.Millisecond)) {
		t.Fatalf("ui_interactive span %v to %v", ui.StartTime, ui.EndTime)
	}
	if ui.Parent.SpanID() != root.SpanContext.SpanID() {
		t.Fatal("phase span is not a child of app.startup")
	}

	// Nothing counts after the join finished.
	h.join.Observe(RuntimeReady, origin)
	if _, after := h.collect(t); after[telemetrykeys.MetricStartupIncomplete+"/runtime_ready"] != 0 {
		t.Fatal("incomplete counted after finishing")
	}
}

func TestJoinCountsMissingPhasesAtTheDeadline(t *testing.T) {
	origin := time.Unix(1000, 0)
	h := newHarness(t, Options{Origin: origin, Deadline: 20 * time.Millisecond})
	h.join.Observe(RuntimeReady, origin.Add(50*time.Millisecond))
	h.join.Observe(WindowShown, origin.Add(400*time.Millisecond))

	deadline := time.Now().Add(5 * time.Second)
	for len(h.spans.GetSpans()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no trace after the deadline")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_, counts := h.collect(t)
	for _, missing := range []string{"ui_interactive", "plugins_ready"} {
		if counts[telemetrykeys.MetricStartupIncomplete+"/"+missing] != 1 {
			t.Fatalf("incomplete counts = %v", counts)
		}
	}
	if counts[telemetrykeys.MetricStartupIncomplete+"/window_shown"] != 0 {
		t.Fatalf("reached phase counted as incomplete: %v", counts)
	}
	if n := len(h.spans.GetSpans()); n != 3 {
		t.Fatalf("want a root and two phase spans, got %d", n)
	}
}

func TestJoinWithoutOriginUsesRuntimeReady(t *testing.T) {
	h := newHarness(t, Options{})
	start := time.Unix(2000, 0)
	h.join.Observe(RuntimeReady, start)
	h.join.Observe(WindowShown, start.Add(300*time.Millisecond))
	durations, _ := h.collect(t)
	if durations["runtime_ready"] != 0 || durations["window_shown"] != 300 {
		t.Fatalf("durations = %v", durations)
	}
}

func TestCloseCountsNothing(t *testing.T) {
	h := newHarness(t, Options{Origin: time.Unix(1, 0), Deadline: 10 * time.Millisecond})
	h.join.Close()
	time.Sleep(40 * time.Millisecond)
	if _, counts := h.collect(t); len(counts) != 0 {
		t.Fatalf("counts after Close = %v", counts)
	}
}

func TestNewRejectsUnknownKindAndPhase(t *testing.T) {
	if _, err := New(Options{Kind: "warm"}); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if _, err := New(Options{Kind: telemetrykeys.StartupKindNormal, Expect: []Phase{"bogus"}}); err == nil {
		t.Fatal("unknown phase accepted")
	}
}

func TestJoinFinishesOnTheExpectedPhases(t *testing.T) {
	origin := time.Unix(1000, 0)
	h := newHarness(t, Options{Origin: origin, Deadline: 10 * time.Millisecond, Expect: []Phase{RuntimeReady, WindowShown}})
	h.join.Observe(UIInteractive, origin.Add(time.Second)) // not reported by this build: ignored
	h.join.Observe(RuntimeReady, origin.Add(10*time.Millisecond))
	h.join.Observe(WindowShown, origin.Add(20*time.Millisecond))
	if n := len(h.spans.GetSpans()); n != 3 {
		t.Fatalf("want a root and two phase spans, got %d", n)
	}
	time.Sleep(40 * time.Millisecond)
	if _, counts := h.collect(t); counts[telemetrykeys.MetricStartupIncomplete+"/ui_interactive"] != 0 {
		t.Fatalf("a phase the build does not report counted as incomplete: %v", counts)
	}
}

func TestDoneClosesWhenTheJoinFinishes(t *testing.T) {
	isDone := func(j *Join) bool {
		select {
		case <-j.Done():
			return true
		default:
			return false
		}
	}
	var none *Join
	if !isDone(none) {
		t.Fatal("a nil join's Done is open")
	}
	origin := time.Unix(1000, 0)
	h := newHarness(t, Options{Origin: origin, Deadline: time.Hour, Expect: []Phase{RuntimeReady, WindowShown}})
	h.join.Observe(RuntimeReady, origin)
	if isDone(h.join) {
		t.Fatal("Done closed with a phase still expected")
	}
	h.join.Observe(WindowShown, origin.Add(time.Second))
	if !isDone(h.join) {
		t.Fatal("Done open after every expected phase arrived")
	}
	// Done closes after the startup trace has ended.
	if n := len(h.spans.GetSpans()); n != 3 {
		t.Fatalf("Done closed with %d of the 3 startup spans ended", n)
	}
	h.join.Close()   // closing a finished join closes nothing twice
	h.join.Discard() // nor does discarding it

	// Startup did not finish when the join is closed at shutdown.
	closed := newHarness(t, Options{Origin: origin, Deadline: time.Hour})
	closed.join.Close()
	closed.join.expire() // the deadline passing after Close counts nothing
	if isDone(closed.join) {
		t.Fatal("Done closed by Close")
	}
	discarded := newHarness(t, Options{Origin: origin, Deadline: time.Hour})
	discarded.join.Discard()
	if !isDone(discarded.join) {
		t.Fatal("Done open after Discard")
	}
	expired := newHarness(t, Options{Origin: origin, Deadline: 10 * time.Millisecond})
	select {
	case <-expired.join.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("Done open after the deadline")
	}
}

func TestKind(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "telemetry")
	steps := []struct{ version, want string }{
		{"v1.0.0", telemetrykeys.StartupKindFirstRun},
		{"v1.0.0", telemetrykeys.StartupKindNormal},
		{"v1.1.0", telemetrykeys.StartupKindAfterUpdate},
		{"v1.1.0", telemetrykeys.StartupKindNormal},
	}
	for i, s := range steps {
		got, err := Kind(dir, s.version, HasEarlierContent(dir))
		if err != nil {
			t.Fatal(err)
		}
		if got != s.want {
			t.Fatalf("launch %d of %s: kind %s, want %s", i, s.version, got, s.want)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, kindFile), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Kind(dir, "v1.1.0", true); err != nil || got != telemetrykeys.StartupKindNormal {
		t.Fatalf("corrupt record: %s, %v", got, err)
	}
	if got, _ := Kind(dir, "v1.1.0", true); got != telemetrykeys.StartupKindNormal {
		t.Fatalf("record not replaced: %s", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp files left: %v", entries)
	}
}

// An install that ran a release before the launch record existed has the hub's store in the
// telemetry directory but no record: its first launch with the record is an update.
func TestKindOfAnExistingInstallWithoutARecord(t *testing.T) {
	dir := t.TempDir()
	if HasEarlierContent(filepath.Join(dir, "missing")) || HasEarlierContent(dir) {
		t.Fatal("a missing or empty directory has earlier content")
	}
	// A record being written is not earlier content.
	if err := os.WriteFile(filepath.Join(dir, kindTempPrefix+"1.tmp"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if HasEarlierContent(dir) {
		t.Fatal("a temp record counts as earlier content")
	}
	if err := os.Mkdir(filepath.Join(dir, "store"), 0o700); err != nil {
		t.Fatal(err)
	}
	earlier := HasEarlierContent(dir)
	if !earlier {
		t.Fatal("the hub's store is not earlier content")
	}
	if got, err := Kind(dir, "v2.0.0", earlier); err != nil || got != telemetrykeys.StartupKindAfterUpdate {
		t.Fatalf("existing install: %s, %v; want after_update", got, err)
	}
	if got, _ := Kind(dir, "v2.0.0", true); got != telemetrykeys.StartupKindNormal {
		t.Fatalf("next launch: %s, want normal", got)
	}
}

// The join emits with its lock released: the meter and tracer run their processors
// synchronously, and one that calls back into the join must not deadlock.
func TestJoinEmitsWithoutItsLock(t *testing.T) {
	origin := time.Unix(1000, 0)
	reader := sdkmetric.NewManualReader()
	spans := tracetest.NewInMemoryExporter()
	var join *Join
	ended := make(chan int, 8)
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(callbackProcessor{onEnd: func() { ended <- len(join.Reached()) }}),
		sdktrace.WithSyncer(spans),
	)
	j, err := New(Options{
		Origin: origin, Kind: telemetrykeys.StartupKindNormal, Meter: sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
		Tracer: tp, Deadline: time.Hour, Expect: []Phase{RuntimeReady, WindowShown},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(j.Close)
	join = j
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		j.Observe(RuntimeReady, origin.Add(10*time.Millisecond))
		j.Observe(WindowShown, origin.Add(20*time.Millisecond))
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("a span processor that reads the join deadlocked it")
	}
	if n := len(spans.GetSpans()); n != 3 {
		t.Fatalf("want a root and two phase spans, got %d", n)
	}
	if got := <-ended; got != 2 {
		t.Fatalf("the processor saw %d phases, want 2", got)
	}
}

type callbackProcessor struct{ onEnd func() }

func (callbackProcessor) OnStart(context.Context, sdktrace.ReadWriteSpan) {}
func (p callbackProcessor) OnEnd(sdktrace.ReadOnlySpan)                   { p.onEnd() }
func (callbackProcessor) Shutdown(context.Context) error                  { return nil }
func (callbackProcessor) ForceFlush(context.Context) error                { return nil }

func TestDiscardRecordsNothingMore(t *testing.T) {
	origin := time.Unix(1000, 0)
	h := newHarness(t, Options{Origin: origin, Deadline: 10 * time.Millisecond})
	h.join.Observe(RuntimeReady, origin.Add(50*time.Millisecond))
	h.join.Discard()
	h.join.Observe(WindowShown, origin.Add(400*time.Millisecond))
	time.Sleep(40 * time.Millisecond)
	durations, counts := h.collect(t)
	if _, ok := durations["window_shown"]; ok || len(counts) != 0 {
		t.Fatalf("after Discard: durations %v, counts %v", durations, counts)
	}
	if n := len(h.spans.GetSpans()); n != 0 {
		t.Fatalf("a discarded join emitted %d spans", n)
	}
	var none *Join
	none.Discard()
}

func TestJoinNotesBecomeEventsOfTheStartupSpan(t *testing.T) {
	origin := time.Unix(1000, 0)
	h := newHarness(t, Options{Origin: origin, Expect: []Phase{RuntimeReady, UIInteractive}})
	h.join.Note("js.main.start", origin.Add(300*time.Millisecond))
	// Only the first of a name counts, and a note with no name is none.
	h.join.Note("js.main.start", origin.Add(400*time.Millisecond))
	h.join.Note("", origin)
	h.join.Note("js.first.commit", origin.Add(500*time.Millisecond))
	h.join.Observe(RuntimeReady, origin.Add(50*time.Millisecond))
	h.join.Observe(UIInteractive, origin.Add(700*time.Millisecond))
	h.join.Note("late", origin.Add(time.Second)) // the join has finished

	var root tracetest.SpanStub
	for _, s := range h.spans.GetSpans() {
		if s.Name == telemetrykeys.SpanAppStartup {
			root = s
		}
	}
	got := map[string]time.Time{}
	for _, e := range root.Events {
		got[e.Name] = e.Time
	}
	want := map[string]time.Time{
		"js.main.start":   origin.Add(300 * time.Millisecond),
		"js.first.commit": origin.Add(500 * time.Millisecond),
	}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for name, at := range want {
		if !got[name].Equal(at) {
			t.Fatalf("event %s at %v, want %v", name, got[name], at)
		}
	}
}

func TestJoinNotesAreBounded(t *testing.T) {
	origin := time.Unix(1000, 0)
	h := newHarness(t, Options{Origin: origin, Expect: []Phase{RuntimeReady}})
	for i := range maxNotes + 4 {
		h.join.Note(string(rune('a'+i)), origin.Add(time.Duration(i)*time.Millisecond))
	}
	h.join.Observe(RuntimeReady, origin.Add(time.Second))
	var root *tracetest.SpanStub
	for _, s := range h.spans.GetSpans() {
		if s.Name == telemetrykeys.SpanAppStartup {
			root = &s
		}
	}
	if root == nil {
		t.Fatal("no app.startup span")
	}
	if len(root.Events) != maxNotes {
		t.Fatalf("%d events, want %d", len(root.Events), maxNotes)
	}
}

// doneChecker fails the test when a startup span ends after the join's Done or a Reaching
// channel has closed. It holds the channels it watches, taken before the join finishes, so it
// checks the very channels a waiter got.
type doneChecker struct {
	t        *testing.T
	mu       sync.Mutex
	done     <-chan struct{}
	reaching <-chan struct{}
	ended    int
}

func (c *doneChecker) watch(j *Join, p Phase) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.done, c.reaching = j.Done(), j.Reaching(p)
}

func (c *doneChecker) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ended
}

func (c *doneChecker) OnStart(context.Context, sdktrace.ReadWriteSpan) {}

func (c *doneChecker) OnEnd(s sdktrace.ReadOnlySpan) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ended++
	for what, ch := range map[string]<-chan struct{}{"Done": c.done, "Reaching": c.reaching} {
		select {
		case <-ch:
			c.t.Errorf("span %s ended after %s closed", s.Name(), what)
		default:
		}
	}
}

func (c *doneChecker) Shutdown(context.Context) error   { return nil }
func (c *doneChecker) ForceFlush(context.Context) error { return nil }

func TestJoinEndsTheTraceBeforeSignallingDone(t *testing.T) {
	origin := time.Unix(1000, 0)
	for _, viaDeadline := range []bool{false, true} {
		checker := &doneChecker{t: t}
		o := Options{
			Origin: origin,
			Kind:   telemetrykeys.StartupKindNormal,
			Tracer: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(checker)),
			Expect: []Phase{RuntimeReady, UIInteractive},
		}
		if viaDeadline {
			o.Deadline = 200 * time.Millisecond
		}
		join, err := New(o)
		if err != nil {
			t.Fatal(err)
		}
		// plugins_ready is not expected, so its channel closes only when the join finishes.
		checker.watch(join, PluginsReady)
		join.Observe(RuntimeReady, origin.Add(time.Second))
		if !viaDeadline {
			join.Observe(UIInteractive, origin.Add(2*time.Second))
		}
		select {
		case <-join.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the join did not finish")
		}
		// The root and one span per phase reached, all ended before Done closed.
		want := 3
		if viaDeadline {
			want = 2
		}
		if got := checker.count(); got != want {
			t.Fatalf("deadline=%v: %d spans ended before Done, want %d", viaDeadline, got, want)
		}
		join.Close()
	}
}

func TestOrigin(t *testing.T) {
	origin := time.Unix(1000, 0)
	h := newHarness(t, Options{Origin: origin})
	if got := h.join.Origin(); !got.Equal(origin) {
		t.Fatalf("Origin = %v, want %v", got, origin)
	}
	fallback := newHarness(t, Options{})
	if got := fallback.join.Origin(); !got.IsZero() {
		t.Fatalf("Origin before runtime_ready = %v, want zero", got)
	}
	ready := origin.Add(time.Second)
	fallback.join.Observe(RuntimeReady, ready)
	if got := fallback.join.Origin(); !got.Equal(ready) {
		t.Fatalf("Origin without a process start = %v, want the runtime_ready mark %v", got, ready)
	}
	var nilJoin *Join
	if !nilJoin.Origin().IsZero() {
		t.Fatal("a nil join has an origin")
	}
}

func TestReachingClosesWhenThePhaseArrives(t *testing.T) {
	origin := time.Unix(1000, 0)
	h := newHarness(t, Options{Origin: origin})
	ui := h.join.Reaching(UIInteractive)
	plugins := h.join.Reaching(PluginsReady)
	h.join.Observe(WindowShown, origin.Add(time.Second))
	select {
	case <-ui:
		t.Fatal("closed before ui_interactive")
	default:
	}
	h.join.Observe(UIInteractive, origin.Add(2*time.Second))
	select {
	case <-ui:
	default:
		t.Fatal("not closed at ui_interactive")
	}
	select {
	case <-plugins:
		t.Fatal("another phase's channel closed")
	default:
	}
	// A phase already reached reads closed at once.
	select {
	case <-h.join.Reaching(UIInteractive):
	default:
		t.Fatal("a reached phase's channel is open")
	}
}

func TestReachingClosesWhenTheJoinFinishesWithoutThePhase(t *testing.T) {
	h := newHarness(t, Options{Origin: time.Unix(1000, 0), Deadline: time.Millisecond, Expect: []Phase{RuntimeReady, UIInteractive}})
	select {
	case <-h.join.Reaching(UIInteractive):
	case <-time.After(5 * time.Second):
		t.Fatal("not closed at the deadline")
	}
	select {
	case <-h.join.Reaching(PluginsReady):
	default:
		t.Fatal("a finished join's channel is open")
	}

	var nilJoin *Join
	select {
	case <-nilJoin.Reaching(UIInteractive):
	default:
		t.Fatal("a nil join's channel is open")
	}
	nilJoin.Note("js.main.start", time.Now())
}

// Reaching follows Done for a phase that never arrives: a discarded join closes it, a join
// closed at shutdown does not.
func TestReachingFollowsDoneWithoutThePhase(t *testing.T) {
	origin := time.Unix(1000, 0)
	discarded := newHarness(t, Options{Origin: origin, Deadline: time.Hour})
	before := discarded.join.Reaching(UIInteractive)
	discarded.join.Discard()
	for _, ch := range []<-chan struct{}{before, discarded.join.Reaching(UIInteractive), discarded.join.Reaching(PluginsReady)} {
		select {
		case <-ch:
		default:
			t.Fatal("a discarded join's channel is open")
		}
	}

	closed := newHarness(t, Options{Origin: origin, Deadline: 10 * time.Millisecond})
	early := closed.join.Reaching(UIInteractive)
	closed.join.Close()
	late := closed.join.Reaching(PluginsReady)
	time.Sleep(40 * time.Millisecond)
	for _, ch := range []<-chan struct{}{early, late} {
		select {
		case <-ch:
			t.Fatal("Close closed a Reaching channel")
		default:
		}
	}
}

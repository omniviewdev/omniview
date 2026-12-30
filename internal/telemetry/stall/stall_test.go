package stall

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/flight"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

type harness struct {
	reader *sdkmetric.ManualReader
	spans  *tracetest.InMemoryExporter
	mon    *Monitor
}

func newHarness(t *testing.T, opts Options) *harness {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	spans := tracetest.NewInMemoryExporter()
	opts.Meter = sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	opts.Tracer = sdktrace.NewTracerProvider(sdktrace.WithSyncer(spans))
	opts.Visible = true
	mon, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mon.Close)
	return &harness{reader: reader, spans: spans, mon: mon}
}

// stalls returns omniview.stall.count by source.
func (h *harness) stalls(t *testing.T) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := h.reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != telemetrykeys.MetricStallCount {
				continue
			}
			sum, ok := m.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("%s is %T", m.Name, m.Data)
			}
			for _, dp := range sum.DataPoints {
				src, _ := dp.Attributes.Value(telemetrykeys.AttrStallSource)
				out[src.AsString()] += dp.Value
			}
		}
	}
	return out
}

func (h *harness) waitStalls(t *testing.T, source string, want int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if h.stalls(t)[source] >= want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("stalls = %v, want %d from %s", h.stalls(t), want, source)
}

// mainLoop is a stand-in for the Wails main thread: it runs posted functions in order.
type mainLoop struct{ work chan func() }

func newMainLoop(t *testing.T) *mainLoop {
	t.Helper()
	l := &mainLoop{work: make(chan func(), 64)}
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		for {
			select {
			case <-done:
				return
			case fn := <-l.work:
				fn()
			}
		}
	}()
	return l
}

func (l *mainLoop) invoke(fn func()) { l.work <- fn }

func attrs(kvs []attribute.KeyValue) map[attribute.Key]string {
	out := map[attribute.Key]string{}
	for _, kv := range kvs {
		out[kv.Key] = kv.Value.String()
	}
	return out
}

func mainThreadSpans(spans tracetest.SpanStubs) []tracetest.SpanStub {
	var out []tracetest.SpanStub
	for _, s := range spans {
		if s.Name == telemetrykeys.SpanAppStall &&
			attrs(s.Attributes)[telemetrykeys.AttrStallSource] == telemetrykeys.StallSourceMainThread {
			out = append(out, s)
		}
	}
	return out
}

// The plan's acceptance for E2.1: blocking the main loop for 400 ms gives one main_thread
// stall and one snapshot.
func TestBlockedMainLoopGivesOneStallAndOneSnapshot(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, Options{FlightDir: dir, Getenv: func(string) string { return "" }})
	h.mon.SetLevel(privacy.LevelLocal)
	if err := h.mon.Arm(); err != nil {
		t.Fatal(err)
	}
	loop := newMainLoop(t)
	h.mon.WatchMainThread(loop.invoke)

	time.Sleep(3 * Interval) // let the beats settle
	blockedAt := time.Now()
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })
	h.waitStalls(t, telemetrykeys.StallSourceMainThread, 1)
	time.Sleep(3 * Interval) // a second stall would show by now
	h.mon.Close()

	if got := h.stalls(t)[telemetrykeys.StallSourceMainThread]; got != 1 {
		t.Fatalf("main_thread stalls = %d, want 1", got)
	}
	snaps, err := filepath.Glob(filepath.Join(dir, "flight-*-stall_main_thread.trace"))
	if err != nil || len(snaps) != 1 {
		t.Fatalf("snapshots = %v (%v), want one", snaps, err)
	}
	spans := mainThreadSpans(h.spans.GetSpans())
	if len(spans) != 1 {
		t.Fatalf("app.stall spans = %d, want 1", len(spans))
	}
	a := attrs(spans[0].Attributes)
	if a[telemetrykeys.AttrFlightSnapshotRef] != filepath.Base(snaps[0]) {
		t.Fatalf("snapshot_ref = %q, want %q", a[telemetrykeys.AttrFlightSnapshotRef], filepath.Base(snaps[0]))
	}
	if got := spans[0].EndTime.Sub(spans[0].StartTime); got < Threshold {
		t.Fatalf("span length %v, want at least %v", got, Threshold)
	}
	// The span starts when the blocked beat was due, no earlier than the beat before the block.
	// Its exact bounds, not shifted by the snapshot, are TestStallSpanUsesTheDetectionTime's.
	if s := spans[0].StartTime; s.Before(blockedAt.Add(-Interval)) {
		t.Fatalf("span starts %v; the main loop was blocked from %v", s, blockedAt)
	}
	// The snapshot is a Go execution trace, which `go tool trace` opens.
	head, err := os.ReadFile(snaps[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(head, []byte("go 1.")) || !bytes.Contains(head[:16], []byte(" trace")) {
		t.Fatalf("snapshot does not start like a Go trace: %q", head[:min(16, len(head))])
	}
}

func TestStallBeforeArmIsCountedWithoutASnapshot(t *testing.T) {
	synctest.Test(t, stallBeforeArm)
}

func stallBeforeArm(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, Options{FlightDir: dir, Getenv: func(string) string { return "" }})
	loop := newMainLoop(t)
	h.mon.SetLevel(privacy.LevelLocal)
	h.mon.WatchMainThread(loop.invoke)

	time.Sleep(3 * Interval)
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })
	h.waitStalls(t, telemetrykeys.StallSourceMainThread, 1)
	h.mon.Close()

	if snaps, _ := filepath.Glob(filepath.Join(dir, "*.trace")); len(snaps) != 0 {
		t.Fatalf("snapshots = %v, want none before Arm", snaps)
	}
	for _, s := range mainThreadSpans(h.spans.GetSpans()) {
		if _, ok := attrs(s.Attributes)[telemetrykeys.AttrFlightSnapshotRef]; ok {
			t.Fatal("span has a snapshot_ref without a snapshot")
		}
	}
}

func TestStopAndStartAgain(t *testing.T) {
	synctest.Test(t, stopAndStartAgain)
}

func stopAndStartAgain(t *testing.T) {
	h := newHarness(t, Options{})
	loop := newMainLoop(t)
	h.mon.WatchMainThread(loop.invoke)
	h.mon.SetLevel(privacy.LevelLocal)
	h.mon.SetLevel(privacy.LevelOff)
	time.Sleep(Interval) // the detectors notice the stop
	// Stopped: a blocked main loop counts nothing.
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })
	time.Sleep(600 * time.Millisecond)
	if got := h.stalls(t)[telemetrykeys.StallSourceMainThread]; got != 0 {
		t.Fatalf("stalls while stopped = %d", got)
	}
	h.mon.SetLevel(privacy.LevelAll)
	time.Sleep(3 * Interval)
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })
	h.waitStalls(t, telemetrykeys.StallSourceMainThread, 1)
}

func TestKillSwitchKeepsTheRecorderOff(t *testing.T) {
	h := newHarness(t, Options{FlightDir: t.TempDir(), Getenv: func(k string) string {
		if k == EnvFlightRecorder {
			return "off"
		}
		return ""
	}})
	if err := h.mon.Arm(); !errors.Is(err, ErrFlightOff) {
		t.Fatalf("Arm = %v, want ErrFlightOff", err)
	}
	if _, err := h.mon.flight.Snapshot("x"); !errors.Is(err, flight.ErrNotRunning) {
		t.Fatalf("Snapshot = %v, want ErrNotRunning", err)
	}
}

func TestSnapshotCaps(t *testing.T) {
	h := newHarness(t, Options{FlightDir: t.TempDir(), Getenv: func(string) string { return "" }})
	h.mon.SetLevel(privacy.LevelLocal)
	if err := h.mon.Arm(); err != nil {
		t.Fatal(err)
	}
	rec := h.mon.flight
	if _, err := rec.Snapshot("stall_go_scheduler"); err != nil {
		t.Fatal(err)
	}
	// Five minutes between snapshots.
	if _, err := rec.Snapshot("stall_go_scheduler"); !errors.Is(err, flight.ErrRateLimited) {
		t.Fatalf("second snapshot = %v, want ErrRateLimited", err)
	}
	if rec.taken != 1 {
		t.Fatalf("taken = %d after a refused snapshot, want 1", rec.taken)
	}
	// Three per launch.
	rec.taken = FlightMaxPerSession
	if _, err := rec.Snapshot("stall_go_scheduler"); !errors.Is(err, ErrSessionCap) {
		t.Fatalf("snapshot past the cap = %v, want ErrSessionCap", err)
	}
	// Below local the recorder stops, and it runs again after.
	h.mon.SetLevel(privacy.LevelOff)
	waitRecorder(t, rec, false)
	h.mon.SetLevel(privacy.LevelLocal)
	waitRecorder(t, rec, true)
	// Close stops the recorder for good.
	h.mon.Close()
	if err := h.mon.Arm(); err != nil {
		t.Fatal(err)
	}
	h.mon.SetLevel(privacy.LevelAll)
	time.Sleep(50 * time.Millisecond)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.rec != nil {
		t.Fatal("the recorder runs again after Close")
	}
}

func waitRecorder(t *testing.T, r *recorder, running bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		got := r.rec != nil
		r.mu.Unlock()
		if got == running {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("recorder running = %v, want %v", !running, running)
}

func TestRPCWindowAfterStallCap(t *testing.T) {
	dir := t.TempDir()
	m := newHarness(t, Options{FlightDir: dir, Getenv: func(string) string { return "" }}).mon
	m.SetLevel(privacy.LevelLocal)
	if err := m.Arm(); err != nil {
		t.Fatal(err)
	}
	m.flight.mu.Lock()
	m.flight.taken = FlightMaxPerSession
	m.flight.last = time.Now()
	m.flight.mu.Unlock()
	old := m.RPCWindow()
	m.SetLevel(privacy.LevelOff)
	old.Snapshot(1, true, 0, 0, 0)
	waitRecorder(t, m.flight, false)
	m.SetLevel(privacy.LevelLocal)
	waitRecorder(t, m.flight, true)
	old.Snapshot(1, true, 0, 0, 0)
	current := m.RPCWindow()
	current.Snapshot(2, false, time.Millisecond, time.Second, 5*time.Second)
	current.Snapshot(3, true, 0, 0, 0)
	files, err := filepath.Glob(filepath.Join(dir, "*.trace"))
	if err != nil || len(files) != 1 || !strings.HasSuffix(files[0], "-rpc_unavailable.trace") {
		t.Fatalf("expected one current RPC snapshot, got %v (%v)", files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil || !bytes.Contains(data, []byte("backend=2 health=unavailable fetch_us=1000 health_us=1000000 streak_us=5000000")) {
		t.Fatalf("missing RPC trace marker: %v", err)
	}
}

func TestArmWaitsForTheLevel(t *testing.T) {
	h := newHarness(t, Options{FlightDir: t.TempDir(), Getenv: func(string) string { return "" }})
	// No level is set yet: Arm starts nothing.
	if err := h.mon.Arm(); err != nil {
		t.Fatal(err)
	}
	waitRecorder(t, h.mon.flight, false)
	h.mon.SetLevel(privacy.LevelOff)
	waitRecorder(t, h.mon.flight, false)
	h.mon.SetLevel(privacy.LevelError)
	waitRecorder(t, h.mon.flight, true)
}

func TestDurationClass(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{260 * time.Millisecond, "250-500"},
		{500 * time.Millisecond, "500-1000"},
		{1500 * time.Millisecond, "1-2s"},
		{2 * time.Second, "2-5s"},
		{9 * time.Second, "5s+"},
	} {
		if got := DurationClass(tc.d); got != tc.want {
			t.Errorf("DurationClass(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestNilMonitor(t *testing.T) {
	var m *Monitor
	m.SetLevel(privacy.LevelAll)
	m.SetVisible(true)
	m.WatchMainThread(func(func()) {})
	m.SystemSleep()
	m.SystemWake()
	if err := m.Arm(); err != nil {
		t.Fatal(err)
	}
	m.Close()
}

func TestSnapshotNowHasItsOwnCaps(t *testing.T) {
	var nilMon *Monitor
	if _, err := nilMon.SnapshotNow("x"); !errors.Is(err, flight.ErrNotRunning) {
		t.Fatalf("nil monitor SnapshotNow = %v, want ErrNotRunning", err)
	}
	h := newHarness(t, Options{FlightDir: t.TempDir(), Getenv: func(string) string { return "" }})
	if _, err := h.mon.SnapshotNow("report_retro"); !errors.Is(err, flight.ErrNotRunning) {
		t.Fatalf("SnapshotNow before Arm = %v, want ErrNotRunning", err)
	}
	h.mon.SetLevel(privacy.LevelLocal)
	if err := h.mon.Arm(); err != nil {
		t.Fatal(err)
	}
	rec := h.mon.flight
	// A stall's snapshot, and the launch's stall cap, do not refuse a person's request.
	if _, err := rec.Snapshot("stall_go_scheduler"); err != nil {
		t.Fatal(err)
	}
	rec.taken = FlightMaxPerSession
	path, err := h.mon.SnapshotNow("report_retro")
	if err != nil || path == "" {
		t.Fatalf("SnapshotNow after a stall snapshot = %q, %v", path, err)
	}
	// Requests are spaced, and a refused one keeps no place.
	if _, err = h.mon.SnapshotNow("report_record"); !errors.Is(err, ErrOnDemandCap) {
		t.Fatalf("second SnapshotNow at once = %v, want ErrOnDemandCap", err)
	}
	if rec.demandTaken != 1 {
		t.Fatalf("demandTaken = %d after a refused request, want 1", rec.demandTaken)
	}
	rec.mu.Lock()
	rec.demandLast = time.Now().Add(-FlightOnDemandMinInterval)
	rec.demandTaken = FlightOnDemandMaxPerSession
	rec.mu.Unlock()
	if _, err = h.mon.SnapshotNow("report_record"); !errors.Is(err, ErrOnDemandCap) {
		t.Fatalf("SnapshotNow past the cap = %v, want ErrOnDemandCap", err)
	}
}

func TestSnapshotNowObeysTheKillSwitch(t *testing.T) {
	h := newHarness(t, Options{FlightDir: t.TempDir(), Getenv: func(k string) string {
		if k == EnvFlightRecorder {
			return "off"
		}
		return ""
	}})
	if _, err := h.mon.SnapshotNow("report_retro"); !errors.Is(err, ErrFlightOff) {
		t.Fatalf("SnapshotNow = %v, want ErrFlightOff", err)
	}
}

// OnStall hears each counted stall once, with its source and length, and none that was dropped.
func TestOnStallHearsACountedStall(t *testing.T) {
	synctest.Test(t, onStallHearsACountedStall)
}

func onStallHearsACountedStall(t *testing.T) {
	type heard struct {
		source string
		length time.Duration
	}
	got := make(chan heard, 4)
	h := newHarness(t, Options{OnStall: func(source string, length time.Duration) { got <- heard{source, length} }})
	h.mon.SetLevel(privacy.LevelLocal)
	loop := newMainLoop(t)
	h.mon.WatchMainThread(loop.invoke)
	time.Sleep(3 * Interval)
	loop.invoke(func() { time.Sleep(400 * time.Millisecond) })
	h.waitStalls(t, telemetrykeys.StallSourceMainThread, 1)
	h.mon.Close()

	select {
	case s := <-got:
		if s.source != telemetrykeys.StallSourceMainThread || s.length < Threshold {
			t.Fatalf("OnStall heard %+v", s)
		}
	default:
		t.Fatal("OnStall heard nothing")
	}
	if len(got) != 0 {
		t.Fatalf("OnStall heard %d more", len(got))
	}
}

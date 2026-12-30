package telemetry

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// fakeHeartbeatWindow stands in for the main window's page.
type fakeHeartbeatWindow struct {
	pings chan Ping
}

func newFakeHeartbeatWindow() *fakeHeartbeatWindow {
	return &fakeHeartbeatWindow{pings: make(chan Ping, 16)}
}

// Ping hands p to the test; a page that is not read drops it, as a hidden page would.
func (w *fakeHeartbeatWindow) Ping(p Ping) {
	select {
	case w.pings <- p:
	default:
	}
}

// fakeTickers hands out tickers whose ticks the test sends.
type fakeTickers struct {
	mu      sync.Mutex
	active  int
	started int
	current chan time.Time
}

func (f *fakeTickers) newTicker(time.Duration) (<-chan time.Time, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := make(chan time.Time, 1)
	f.active++
	f.started++
	f.current = c
	var once sync.Once
	return c, func() {
		once.Do(func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.active--
		})
	}
}

// counts returns the running tickers and every ticker ever started.
func (f *fakeTickers) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active, f.started
}

// tick fires the newest ticker.
func (f *fakeTickers) tick() {
	f.mu.Lock()
	c := f.current
	f.mu.Unlock()
	c <- time.Time{}
}

type heartbeatHarness struct {
	window  *fakeHeartbeatWindow
	tickers *fakeTickers
	// origin is the test clock's reading when the heartbeat is built; now counts from it.
	origin time.Time
	now    atomic.Int64
	reader *sdkmetric.ManualReader
	spans  *tracetest.InMemoryExporter
	// asleep makes the sleep check report every round trip as across a sleep.
	asleep atomic.Bool
	// checked counts the sleep checks.
	checked atomic.Int64
	// unresponsive counts the calls of OnUnresponsive.
	unresponsive atomic.Int64
	hb           *Heartbeat
}

func newHeartbeatHarness(t *testing.T) *heartbeatHarness {
	t.Helper()
	h := &heartbeatHarness{
		window: newFakeHeartbeatWindow(), tickers: &fakeTickers{mu: sync.Mutex{}, active: 0, started: 0, current: nil},
		origin: time.Date(2026, time.December, 18, 9, 0, 0, 0, time.UTC), now: atomic.Int64{}, reader: sdkmetric.NewManualReader(), spans: tracetest.NewInMemoryExporter(),
		asleep: atomic.Bool{}, checked: atomic.Int64{}, unresponsive: atomic.Int64{}, hb: nil,
	}
	hb, err := NewHeartbeat(HeartbeatOptions{
		Window: h.window,
		// The service's meter provider carries the registry's views: the round trip is exponential.
		Meter:     sdkmetric.NewMeterProvider(sdkmetric.WithReader(h.reader), sdkmetric.WithView(ExponentialViews()...)),
		Tracer:    sdktrace.NewTracerProvider(sdktrace.WithSyncer(h.spans)),
		Interval:  HeartbeatInterval,
		Now:       func() time.Time { return h.origin.Add(time.Duration(h.now.Load())) },
		NewTicker: h.tickers.newTicker,
		Slept: func(from, to time.Time) bool {
			h.checked.Add(1)
			return h.asleep.Load() && to.After(from)
		},
		OnUnresponsive: func() { h.unresponsive.Add(1) },
	})
	require.NoError(t, err)
	t.Cleanup(hb.Close)
	h.hb = hb
	return h
}

func (h *heartbeatHarness) advance(d time.Duration) { h.now.Add(int64(d)) }

// ping fires the ticker and returns the ping the window's page got.
func (h *heartbeatHarness) ping(t *testing.T) Ping {
	t.Helper()
	h.tickers.tick()
	select {
	case p := <-h.window.pings:
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("no ping")
		return Ping{Seq: 0, HostMonoNs: 0}
	}
}

func (h *heartbeatHarness) noPing(t *testing.T) {
	t.Helper()
	select {
	case p := <-h.window.pings:
		t.Fatalf("unexpected ping %+v", p)
	case <-time.After(50 * time.Millisecond):
	}
}

// running starts the heartbeat: the window shown and the level local.
func (h *heartbeatHarness) running(t *testing.T) {
	t.Helper()
	h.hb.SetLevel(privacy.LevelLocal)
	h.hb.SetVisible(true)
	require.True(t, h.hb.Running())
}

type heartbeatMetrics struct {
	rttCount uint64
	rttSum   float64
	// stalls is omniview.stall.count by source and duration class.
	stalls map[[2]string]int64
}

func (h *heartbeatHarness) metrics(t *testing.T) heartbeatMetrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(t, h.reader.Collect(context.Background(), &rm))
	out := heartbeatMetrics{rttCount: 0, rttSum: 0, stalls: map[[2]string]int64{}}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			switch m.Name {
			case telemetrykeys.MetricIpcHeartbeatRtt:
				hist, ok := m.Data.(metricdata.ExponentialHistogram[float64])
				require.True(t, ok, "%s is %T", m.Name, m.Data)
				assert.Equal(t, telemetrykeys.MetricIpcHeartbeatRttUnit, m.Unit)
				for _, dp := range hist.DataPoints {
					assert.Equal(t, 0, dp.Attributes.Len(), "the round trip carries no attributes")
					out.rttCount += dp.Count
					out.rttSum += dp.Sum
				}
			case telemetrykeys.MetricStallCount:
				sum, ok := m.Data.(metricdata.Sum[int64])
				require.True(t, ok, "%s is %T", m.Name, m.Data)
				for _, dp := range sum.DataPoints {
					src, _ := dp.Attributes.Value(telemetrykeys.AttrStallSource)
					class, _ := dp.Attributes.Value(telemetrykeys.AttrStallDurationClass)
					out.stalls[[2]string{src.AsString(), class.AsString()}] += dp.Value
				}
			}
		}
	}
	return out
}

func TestHeartbeatPingsOnlyWhileTheWindowIsVisibleAndTheLevelIsOn(t *testing.T) {
	h := newHeartbeatHarness(t)

	// Built hidden and off: no ticker, no goroutine.
	assert.False(t, h.hb.Running())
	h.hb.SetLevel(privacy.LevelLocal)
	assert.False(t, h.hb.Running(), "the window has not been shown")
	h.hb.SetLevel(privacy.LevelOff)
	h.hb.SetVisible(true)
	assert.False(t, h.hb.Running(), "the level is off")
	active, started := h.tickers.counts()
	assert.Equal(t, 0, active)
	assert.Equal(t, 0, started)

	h.hb.SetLevel(privacy.LevelLocal)
	require.True(t, h.hb.Running())
	p := h.ping(t)
	assert.Equal(t, uint64(1), p.Seq)
	assert.Equal(t, int64(0), p.HostMonoNs, "the clock counts from when the heartbeat was built")
	h.advance(HeartbeatInterval)
	p = h.ping(t)
	assert.Equal(t, uint64(2), p.Seq)
	assert.Equal(t, int64(HeartbeatInterval), p.HostMonoNs)

	// Minimised: the ticker stops and a late tick sends nothing.
	stale := h.tickers.current
	h.hb.SetVisible(false)
	assert.False(t, h.hb.Running())
	active, _ = h.tickers.counts()
	assert.Equal(t, 0, active, "the ticker is stopped when the window is minimised")
	stale <- time.Time{}
	h.noPing(t)

	// Shown again, then the level goes off.
	h.hb.SetVisible(true)
	require.True(t, h.hb.Running())
	assert.Equal(t, uint64(3), h.ping(t).Seq)
	h.hb.SetLevel(privacy.LevelOff)
	assert.False(t, h.hb.Running())
	active, started = h.tickers.counts()
	assert.Equal(t, 0, active, "the ticker is stopped at off")
	assert.Equal(t, 2, started)

	// Every level from local up pings.
	for _, level := range []privacy.Level{privacy.LevelCrash, privacy.LevelError, privacy.LevelAll} {
		h.hb.SetLevel(level)
		assert.True(t, h.hb.Running(), "level %s", level)
	}
}

func TestHeartbeatRecordsTheRoundTripFromTheHostClock(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)

	p := h.ping(t)
	h.advance(12 * time.Millisecond)
	h.hb.Pong(p.Seq, true)
	p = h.ping(t)
	h.advance(3 * time.Millisecond)
	h.hb.Pong(p.Seq, true)

	m := h.metrics(t)
	assert.Equal(t, uint64(2), m.rttCount)
	assert.InDelta(t, 15.0, m.rttSum, 1e-9)
	assert.Empty(t, m.stalls, "no round trip was over 1000 ms")
}

func TestHeartbeatPongThroughTheBinding(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)
	svc := New(DefaultConfig(false), "test", "", "", false, t.TempDir())
	binding := NewTelemetryBinding(svc)

	binding.Pong(1, true) // no heartbeat yet: nothing happens
	svc.heartbeat.Store(h.hb)
	p := h.ping(t)
	h.advance(7 * time.Millisecond)
	binding.Pong(p.Seq, true)

	m := h.metrics(t)
	assert.Equal(t, uint64(1), m.rttCount)
	assert.InDelta(t, 7.0, m.rttSum, 1e-9)
}

func TestHeartbeatDiscardsOldUnknownAndUnwantedPongs(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)

	// Unknown sequence numbers.
	h.hb.Pong(0, true)
	h.hb.Pong(99, true)

	// Older than 30 s.
	p := h.ping(t)
	h.advance(PongMaxAge + time.Millisecond)
	h.hb.Pong(p.Seq, true)

	// Answered twice: the second is unknown.
	p = h.ping(t)
	h.advance(4 * time.Millisecond)
	h.hb.Pong(p.Seq, true)
	h.hb.Pong(p.Seq, true)

	// The page was not visible: its timers are throttled.
	p = h.ping(t)
	h.advance(2 * time.Second)
	h.hb.Pong(p.Seq, false)

	// The level went off while the ping waited: forgotten, and nothing records at off.
	p = h.ping(t)
	h.hb.SetLevel(privacy.LevelOff)
	h.hb.Pong(p.Seq, true)
	h.hb.SetLevel(privacy.LevelLocal)
	h.hb.Pong(p.Seq, true)

	m := h.metrics(t)
	assert.Equal(t, uint64(1), m.rttCount, "only the first answer of the second ping counts")
	assert.InDelta(t, 4.0, m.rttSum, 1e-9)
	assert.Empty(t, m.stalls)
}

func TestHeartbeatPongAfterTheWindowHidesStillCounts(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)
	p := h.ping(t)
	h.hb.SetVisible(false)
	h.advance(9 * time.Millisecond)
	h.hb.Pong(p.Seq, true)
	assert.Equal(t, uint64(1), h.metrics(t).rttCount)
}

func TestHeartbeatCountsARoundTripOverOneSecondAsAWebviewStall(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)

	for _, rtt := range []time.Duration{
		WebviewStallThreshold, // not over the threshold
		1500 * time.Millisecond,
		1999 * time.Millisecond,
		3 * time.Second,
		6 * time.Second,
	} {
		p := h.ping(t)
		h.advance(rtt)
		h.hb.Pong(p.Seq, true)
	}

	m := h.metrics(t)
	assert.Equal(t, uint64(5), m.rttCount, "every round trip is in the histogram")
	webview := telemetrykeys.StallSourceWebview
	assert.Equal(t, map[[2]string]int64{
		{webview, telemetrykeys.StallDurationClass1To2s}:  2,
		{webview, telemetrykeys.StallDurationClass2To5s}:  1,
		{webview, telemetrykeys.StallDurationClass5sPlus}: 1,
	}, m.stalls)
	assert.Len(t, h.spans.GetSpans(), 4, "each webview stall is an app.stall span")
}

// A webview stall is an app.stall span from the ping to its pong, as the stall detectors
// record theirs.
func TestHeartbeatWebviewStallSpan(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)
	h.advance(time.Minute)
	p := h.ping(t)
	sent := h.origin.Add(time.Minute)
	h.advance(1500 * time.Millisecond)
	h.hb.Pong(p.Seq, true)

	spans := h.spans.GetSpans()
	require.Len(t, spans, 1)
	span := spans[0]
	assert.Equal(t, telemetrykeys.SpanAppStall, span.Name)
	assert.True(t, span.StartTime.Equal(sent), "starts at the ping: %v", span.StartTime)
	assert.True(t, span.EndTime.Equal(sent.Add(1500*time.Millisecond)), "ends at the pong: %v", span.EndTime)
	attrs := map[string]string{}
	for _, kv := range span.Attributes {
		attrs[string(kv.Key)] = kv.Value.AsString()
	}
	assert.Equal(t, map[string]string{
		string(telemetrykeys.AttrStallSource):        telemetrykeys.StallSourceWebview,
		string(telemetrykeys.AttrStallDurationClass): telemetrykeys.StallDurationClass1To2s,
	}, attrs)
}

// A round trip across a system sleep, or the wake after it, measures the sleep: neither the
// round trip nor a stall is recorded, as the stall detectors drop a stall across a sleep.
func TestHeartbeatDropsARoundTripAcrossASleep(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)
	h.asleep.Store(true)
	p := h.ping(t)
	h.advance(3 * time.Second)
	h.hb.Pong(p.Seq, true)

	m := h.metrics(t)
	assert.Equal(t, uint64(0), m.rttCount)
	assert.Empty(t, m.stalls)
	assert.Empty(t, h.spans.GetSpans())
	assert.Equal(t, int64(1), h.checked.Load())

	h.asleep.Store(false)
	p = h.ping(t)
	h.advance(3 * time.Second)
	h.hb.Pong(p.Seq, true)
	m = h.metrics(t)
	assert.Equal(t, uint64(1), m.rttCount)
	assert.Equal(t, map[[2]string]int64{
		{telemetrykeys.StallSourceWebview, telemetrykeys.StallDurationClass2To5s}: 1,
	}, m.stalls)
}

func TestHeartbeatKeepsFewPingsWaiting(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)

	// Pings no page answers, 1 s apart so none expires: the oldest go beyond the bound.
	var last Ping
	for range 3 * maxOutstandingPings {
		last = h.ping(t)
		h.advance(time.Second)
	}
	h.hb.mu.Lock()
	waiting := len(h.hb.pending)
	_, oldestKept := h.hb.pending[last.Seq-maxOutstandingPings+1]
	_, evicted := h.hb.pending[last.Seq-maxOutstandingPings]
	h.hb.mu.Unlock()
	assert.Equal(t, maxOutstandingPings, waiting)
	assert.True(t, oldestKept)
	assert.False(t, evicted)

	// At the 5 s interval pings expire before the bound matters.
	h.advance(PongMaxAge)
	for range 7 {
		h.ping(t)
		h.advance(HeartbeatInterval)
	}
	h.hb.mu.Lock()
	waiting = len(h.hb.pending)
	h.hb.mu.Unlock()
	assert.LessOrEqual(t, waiting, 7)
}

func TestHeartbeatClose(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)
	p := h.ping(t)

	h.hb.Close()
	h.hb.Close()
	assert.False(t, h.hb.Running())
	active, _ := h.tickers.counts()
	assert.Equal(t, 0, active)

	// Nothing restarts it, and a pong after close records nothing.
	h.hb.SetLevel(privacy.LevelAll)
	h.hb.SetVisible(true)
	assert.False(t, h.hb.Running())
	h.hb.Pong(p.Seq, true)
	assert.Equal(t, uint64(0), h.metrics(t).rttCount)

	var nilHB *Heartbeat
	nilHB.SetLevel(privacy.LevelAll)
	nilHB.SetVisible(true)
	nilHB.Pong(1, true)
	nilHB.Close()
	assert.False(t, nilHB.Running())
}

func TestNewHeartbeatNeedsAWindow(t *testing.T) {
	_, err := NewHeartbeat(HeartbeatOptions{
		Window: nil, Meter: nil, Tracer: nil, Interval: 0, Now: nil, NewTicker: nil, Slept: nil, OnUnresponsive: nil,
	})
	require.Error(t, err)
}

func TestHeartbeatWithTheRealTicker(t *testing.T) {
	window := newFakeHeartbeatWindow()
	hb, err := NewHeartbeat(HeartbeatOptions{
		Window: window, Meter: nil, Tracer: nil, Interval: 5 * time.Millisecond, Now: nil, NewTicker: nil, Slept: nil, OnUnresponsive: nil,
	})
	require.NoError(t, err)
	hb.SetLevel(privacy.LevelLocal)
	hb.SetVisible(true)
	first := <-window.pings
	second := <-window.pings
	assert.Equal(t, first.Seq+1, second.Seq)
	assert.Greater(t, second.HostMonoNs, first.HostMonoNs)
	hb.Close()
	assert.False(t, hb.Running())
}

// A page whose process ended is not one that hangs: nothing is counted until a page answers again.
func TestAPageThatIsGoneIsNotCalledUnresponsive(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)
	h.ping(t)

	h.hb.PageGone()
	for range HeartbeatMissLimit * 2 {
		h.ping(t)
	}
	assert.Zero(t, h.unresponsive.Load())

	h.hb.Pong(h.ping(t).Seq, true)
	for range HeartbeatMissLimit + 1 {
		h.ping(t)
	}
	assert.EqualValues(t, 1, h.unresponsive.Load(), "the page that is there again is watched again")
}

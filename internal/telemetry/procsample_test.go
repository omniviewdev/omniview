package telemetry

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func TestClassifyWebviewImage(t *testing.T) {
	cases := map[string]string{
		"WebKitWebProces":    telemetrykeys.ProcessTypeWebview, // the kernel cuts comm to 15 bytes
		"WebKitNetworkPr":    telemetrykeys.ProcessTypeWebview,
		"WebKitGPUProces":    telemetrykeys.ProcessTypeGpu,
		"msedgewebview2.exe": telemetrykeys.ProcessTypeWebview,
		"MSEdgeWebView2.EXE": telemetrykeys.ProcessTypeWebview,
	}
	for name, want := range cases {
		got, ok := classifyWebviewImage(name)
		assert.True(t, ok, name)
		assert.Equal(t, want, got, name)
	}
	for _, name := range []string{"", "omniview", "plugin", "msedge.exe", "WebKit"} {
		_, ok := classifyWebviewImage(name)
		assert.False(t, ok, name)
	}
}

func TestAppStateTrackerGivesTheStateThatHeldLongest(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	tr := newAppStateTracker(false, true, func() time.Time { return now })
	pass := func(d time.Duration) { now = now.Add(d) }

	assert.Equal(t, AppStateBackground, tr.Take(), "no time has passed: the state it is in")
	tr.SetVisible(true)
	pass(50 * time.Second)
	tr.SetFocused(false)
	pass(10 * time.Second)
	assert.Equal(t, AppStateActive, tr.Take(), "looking away just before the sample does not make the minute idle")
	pass(60 * time.Second)
	assert.Equal(t, AppStateIdle, tr.Take())

	// Three short looks add up to more than either stay.
	for range 3 {
		tr.SetFocused(true)
		pass(12 * time.Second)
		tr.SetFocused(false)
		pass(4 * time.Second)
		tr.SetVisible(false)
		pass(4 * time.Second)
		tr.SetVisible(true)
	}
	assert.Equal(t, AppStateActive, tr.Take())
	tr.SetVisible(false)
	tr.SetFocused(true)
	pass(60 * time.Second)
	assert.Equal(t, AppStateBackground, tr.Take(), "a hidden window is background, whatever its focus")
}

func TestAppStateTrackerMarksTheTwoMinutesAfterAConnectionOpens(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	tr := newAppStateTracker(true, true, func() time.Time { return now })
	pass := func(d time.Duration) { now = now.Add(d) }

	pass(55 * time.Second)
	tr.SetConnected("kubernetes/a", true)
	pass(5 * time.Second)
	assert.Equal(t, AppStateConnecting, tr.Take(), "five seconds of the first lists are not an active minute's cost")
	pass(time.Minute)
	tr.SetConnected("kubernetes/a", true) // a second window reports the same open connection
	assert.Equal(t, AppStateConnecting, tr.Take())
	pass(time.Minute)
	assert.Equal(t, AppStateConnecting, tr.Take(), "the mark ended 55 s into this minute")
	pass(time.Minute)
	assert.Equal(t, AppStateActive, tr.Take())

	tr.SetConnected("kubernetes/a", false)
	pass(time.Minute)
	assert.Equal(t, AppStateActive, tr.Take(), "a connection that closes marks nothing")
	tr.SetConnected("kubernetes/a", true)
	pass(time.Minute)
	assert.Equal(t, AppStateConnecting, tr.Take(), "one that opens again does")
}

func TestAppStateTrackerNilSafe(t *testing.T) {
	var tr *AppStateTracker
	tr.SetVisible(false)
	tr.SetFocused(false)
	tr.SetConnected("kubernetes/a", true)
	assert.Equal(t, AppStateActive, tr.Take())
}

// procHarness runs a sampler on fake processes, a fake ticker and a manual reader.
type procHarness struct {
	t       *testing.T
	reader  *sdkmetric.ManualReader
	sampler *ProcSampler

	mu      sync.Mutex
	procs   []procSample
	now     time.Time
	passes  int
	state   string
	states  int
	tickers int
	stopped int
}

func newProcHarness(t *testing.T) *procHarness {
	t.Helper()
	h := &procHarness{t: t, reader: sdkmetric.NewManualReader(), now: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC), state: AppStateActive}
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(h.reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	sampler, err := NewProcSampler(ProcSamplerOptions{
		Meter:    provider,
		Plugins:  func() []PluginProcess { return []PluginProcess{{PluginID: "kubernetes", PID: 7}} },
		AppState: func() string { h.mu.Lock(); defer h.mu.Unlock(); h.states++; return h.state },
		NewTicker: func(time.Duration) (<-chan time.Time, func()) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.tickers++
			return nil, func() { h.mu.Lock(); h.stopped++; h.mu.Unlock() }
		},
		Now: func() time.Time { h.mu.Lock(); defer h.mu.Unlock(); return h.now },
		read: func(host int, plugins map[int]struct{}, out []procSample) []procSample {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.passes++
			assert.Equal(t, 1, host)
			assert.Contains(t, plugins, 7)
			return append(out, h.procs...)
		},
		pid: 1,
	})
	require.NoError(t, err)
	t.Cleanup(sampler.Close)
	h.sampler = sampler
	return h
}

func (h *procHarness) set(procs ...procSample) {
	h.mu.Lock()
	h.procs = procs
	h.mu.Unlock()
}

func (h *procHarness) passCount() int { h.mu.Lock(); defer h.mu.Unlock(); return h.passes }

func (h *procHarness) waitPasses(n int) {
	h.t.Helper()
	require.Eventually(h.t, func() bool { return h.passCount() >= n }, 5*time.Second, time.Millisecond)
}

// Drive the same sampling cadence synchronously. Observing a read does not mean
// the sampler has taken its clock reading or recorded the resulting metrics.
func (h *procHarness) sample(n int) {
	if n > 0 {
		h.now = h.now.Add(procSampleRSSInterval)
	}
	h.sampler.pass(h.t.Context(), n%procSampleCPUEvery == 0)
}

func (h *procHarness) collect() map[string]metricdata.Metrics {
	h.t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(h.t, h.reader.Collect(context.Background(), &rm))
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m
		}
	}
	return out
}

func int64Points(m metricdata.Metrics) map[string]metricdata.HistogramDataPoint[int64] {
	out := map[string]metricdata.HistogramDataPoint[int64]{}
	data, isInt := m.Data.(metricdata.Histogram[int64])
	if !isInt {
		return out
	}
	for _, dp := range data.DataPoints {
		v, _ := dp.Attributes.Value(telemetrykeys.AttrProcessType)
		out[v.AsString()] = dp
	}
	return out
}

func TestProcSamplerRecordsRSSPerProcess(t *testing.T) {
	h := newProcHarness(t)
	h.set(
		procSample{pid: 1, kind: telemetrykeys.ProcessTypeHost, rss: 300 << 20},
		procSample{pid: 7, kind: telemetrykeys.ProcessTypePlugin, rss: 50 << 20},
		procSample{pid: 8, kind: telemetrykeys.ProcessTypePlugin, rss: 60 << 20},
		procSample{pid: 9, kind: telemetrykeys.ProcessTypeWebview, rss: 200 << 20},
		procSample{pid: 10, kind: telemetrykeys.ProcessTypeGpu, rss: 0}, // unreadable, never recorded as zero
	)
	h.sample(0)

	m, ok := h.collect()[telemetrykeys.MetricProcessMemoryRss]
	require.True(t, ok)
	assert.Equal(t, telemetrykeys.MetricProcessMemoryRssUnit, m.Unit)
	points := int64Points(m)
	assert.Equal(t, uint64(1), points[telemetrykeys.ProcessTypeHost].Count)
	assert.Equal(t, int64(300<<20), points[telemetrykeys.ProcessTypeHost].Sum)
	assert.Equal(t, uint64(2), points[telemetrykeys.ProcessTypePlugin].Count, "each plugin process is one sample")
	assert.Equal(t, int64(110<<20), points[telemetrykeys.ProcessTypePlugin].Sum)
	assert.Equal(t, uint64(1), points[telemetrykeys.ProcessTypeWebview].Count)
	assert.NotContains(t, points, telemetrykeys.ProcessTypeGpu)
}

func TestProcSamplerCPUUtilizationPerTypeAndState(t *testing.T) {
	h := newProcHarness(t)
	h.state = AppStateIdle
	h.set(
		procSample{pid: 1, kind: telemetrykeys.ProcessTypeHost, rss: 1, cpu: 10},
		procSample{pid: 9, kind: telemetrykeys.ProcessTypeWebview, rss: 1, cpu: 100},
		procSample{pid: 10, kind: telemetrykeys.ProcessTypeWebview, rss: 1, cpu: 100},
	)
	h.sample(0) // CPU baseline
	assert.Equal(t, 1, h.states, "the baseline starts the interval the state is given for")
	h.set(
		procSample{pid: 1, kind: telemetrykeys.ProcessTypeHost, rss: 1, cpu: 16},      // +6 s
		procSample{pid: 9, kind: telemetrykeys.ProcessTypeWebview, rss: 1, cpu: 103},  // +3 s
		procSample{pid: 10, kind: telemetrykeys.ProcessTypeWebview, rss: 1, cpu: 109}, // +9 s
		procSample{pid: 11, kind: telemetrykeys.ProcessTypeWebview, rss: 1, cpu: 500}, // new: no baseline
	)
	h.sample(1) // RSS only
	assert.NotContains(t, h.collect(), telemetrykeys.MetricProcessCPUUtilization)
	h.sample(2) // CPU over 60 s

	m, ok := h.collect()[telemetrykeys.MetricProcessCPUUtilization]
	require.True(t, ok)
	assert.Equal(t, "%", m.Unit)
	got := map[string]float64{}
	data, isFloat := m.Data.(metricdata.Histogram[float64])
	require.True(t, isFloat)
	for _, dp := range data.DataPoints {
		typ, _ := dp.Attributes.Value(telemetrykeys.AttrProcessType)
		state, _ := dp.Attributes.Value(telemetrykeys.AttrAppState)
		assert.Equal(t, AppStateIdle, state.AsString())
		assert.Equal(t, uint64(1), dp.Count)
		got[typ.AsString()] = dp.Sum
	}
	assert.InDelta(t, 10.0, got[telemetrykeys.ProcessTypeHost], 1e-9)    // 6 s of 60 s
	assert.InDelta(t, 20.0, got[telemetrykeys.ProcessTypeWebview], 1e-9) // 12 s of 60 s
	assert.Len(t, got, 2, "types with no process at both passes record nothing")
}

func TestProcSamplerLevelGating(t *testing.T) {
	h := newProcHarness(t)
	h.set(procSample{pid: 1, kind: telemetrykeys.ProcessTypeHost, rss: 1})

	h.sampler.SetLevel(privacy.LevelOff)
	assert.False(t, h.sampler.Running())
	assert.Zero(t, h.passCount(), "off reads nothing")

	h.sampler.SetLevel(privacy.LevelLocal)
	assert.True(t, h.sampler.Running())
	h.waitPasses(1)
	h.sampler.SetLevel(privacy.LevelAll)
	assert.True(t, h.sampler.Running(), "a higher level keeps the one loop")
	assert.Equal(t, 1, h.tickers)

	h.sampler.SetLevel(privacy.LevelOff)
	assert.False(t, h.sampler.Running())
	h.mu.Lock()
	assert.Equal(t, 1, h.stopped, "off stops the ticker")
	h.mu.Unlock()
	before := h.passCount()
	time.Sleep(20 * time.Millisecond)
	assert.Equal(t, before, h.passCount())

	// Back on: a new loop with no CPU memory of the old one.
	h.sampler.SetLevel(privacy.LevelError)
	h.waitPasses(before + 1)
	assert.Equal(t, 2, h.tickers)
	h.sampler.Close()
	h.sampler.SetLevel(privacy.LevelLocal)
	assert.False(t, h.sampler.Running(), "a closed sampler stays stopped")
}

func TestProcSamplerNilSafe(t *testing.T) {
	var p *ProcSampler
	p.SetLevel(privacy.LevelLocal)
	p.Close()
	assert.False(t, p.Running())
}

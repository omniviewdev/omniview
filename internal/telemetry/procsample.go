package telemetry

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/metric"
	noopmeter "go.opentelemetry.io/otel/metric/noop"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Process sampler (plans/06 sections 2.1 and 3, E1.3). While the consent level is local or
// above, the host reads the resident memory of its own process, of each plugin process it
// started and of its webview processes every 30 s, and the CPU use of each process type every
// 60 s. It runs no external command: Linux reads /proc, macOS calls libproc, Windows calls the
// toolhelp and process APIs. One pass reads every process once; the CPU sample reuses the
// pass of every second tick.
//
// Limits:
//   - Linux finds the webview by walking the parent chain of WebKitWebProcess,
//     WebKitNetworkProcess and WebKitGPUProcess up to the host. USER_HZ is taken as 100.
//   - Windows finds every msedgewebview2.exe descendant of the host as "webview"; it cannot tell
//     the GPU process from the other ones without reading command lines, so it reports no "gpu".
//   - macOS puts WKWebView's WebContent and GPU services under launchd, not under the host.
//     Finding them needs WKWebView's _webProcessIdentifier or the responsible pid, both private
//     API, so macOS samples the host and the plugins only.

const (
	// procSampleRSSInterval is the time between two samples of resident memory.
	procSampleRSSInterval = 30 * time.Second
	// procSampleCPUEvery is the number of RSS ticks in one CPU sample (60 s).
	procSampleCPUEvery = 2
	// procSampleMaxProcesses bounds one pass.
	procSampleMaxProcesses = 256
	procSampleInitialBuf   = 32
	percent                = 100
	// connectingFor is how long after a connection opens its first lists and watches are taken to run.
	connectingFor = 2 * time.Minute
)

// App states of [AppStateTracker], the values of omniview.app.state.
const (
	AppStateActive     = telemetrykeys.AppStateActive
	AppStateIdle       = telemetrykeys.AppStateIdle
	AppStateBackground = telemetrykeys.AppStateBackground
	AppStateConnecting = telemetrykeys.AppStateConnecting
)

// AppStateTracker holds what the app did since the last [AppStateTracker.Take]: how long the main
// window was on screen with the focus (active), on screen without it (idle) and off screen
// (background), and whether a connection opened. Its methods are nil-safe and may run on any
// goroutine.
type AppStateTracker struct {
	now func() time.Time

	mu      sync.Mutex
	visible bool
	focused bool
	// since is when the state now holding began, or the last Take if that was later.
	since time.Time
	// taken is the last Take.
	taken time.Time
	held  map[string]time.Duration
	// connected holds the connections that are open, so that a second report of one opens nothing.
	connected       map[string]struct{}
	connectingUntil time.Time
}

// NewAppStateTracker returns a tracker with the given starting state. A server build has no
// window and starts it visible and focused.
func NewAppStateTracker(visible, focused bool) *AppStateTracker {
	return newAppStateTracker(visible, focused, time.Now)
}

func newAppStateTracker(visible, focused bool, now func() time.Time) *AppStateTracker {
	start := now()
	return &AppStateTracker{
		now: now, mu: sync.Mutex{}, visible: visible, focused: focused, since: start, taken: start,
		held: map[string]time.Duration{}, connected: map[string]struct{}{}, connectingUntil: time.Time{},
	}
}

// SetVisible says whether the main window is on screen.
func (t *AppStateTracker) SetVisible(visible bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.settleLocked()
	t.visible = visible
}

// SetFocused says whether the main window has the focus.
func (t *AppStateTracker) SetFocused(focused bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.settleLocked()
	t.focused = focused
}

// SetConnected says whether the connection key names is open. One that opens marks the two
// minutes that follow.
func (t *AppStateTracker) SetConnected(key string, open bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !open {
		delete(t.connected, key)
		return
	}
	if _, known := t.connected[key]; !known {
		t.connected[key] = struct{}{}
		t.connectingUntil = t.now().Add(connectingFor)
	}
}

// Take gives the state of the time since the last Take and starts the next interval. It is
// connecting when any of that time lay in the two minutes after a connection opened, whatever the
// window did, so that the cost of opening one is never read as the cost of an idle or an active
// app. Otherwise it is the state that held longest. A nil tracker is active.
func (t *AppStateTracker) Take() string {
	if t == nil {
		return AppStateActive
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.settleLocked()
	state := t.stateLocked()
	for _, other := range telemetrykeys.AppStateValues {
		if t.held[other] > t.held[state] {
			state = other
		}
	}
	if t.connectingUntil.After(t.taken) {
		state = AppStateConnecting
	}
	clear(t.held)
	t.taken = t.since
	return state
}

// settleLocked adds the time since the last change to the state that held.
func (t *AppStateTracker) settleLocked() {
	now := t.now()
	t.held[t.stateLocked()] += now.Sub(t.since)
	t.since = now
}

func (t *AppStateTracker) stateLocked() string {
	switch {
	case !t.visible:
		return AppStateBackground
	case !t.focused:
		return AppStateIdle
	default:
		return AppStateActive
	}
}

// procSample is one process read by one pass.
type procSample struct {
	pid  int
	kind string // a telemetrykeys.ProcessType value
	// rss is resident bytes.
	rss int64
	// cpu is cumulative CPU seconds, user and system.
	cpu float64
}

// procReader reads the host, the given plugin processes and the host's webview processes, and
// appends them to out. An unreadable process is left out, never zero.
type procReader func(host int, plugins map[int]struct{}, out []procSample) []procSample

// ProcSamplerOptions configures a [ProcSampler].
type ProcSamplerOptions struct {
	// Meter receives the samples. Nil means no-op.
	Meter metric.MeterProvider
	// Plugins lists the plugin processes the host started. Nil means none.
	Plugins func() []PluginProcess
	// AppState gives omniview.app.state for the time since it was last called, once each CPU
	// pass ([AppStateTracker.Take]). Nil means active.
	AppState func() string
	// Interval is the time between passes. Zero means 30 s.
	Interval time.Duration
	// NewTicker makes the pass ticker. Nil means time.NewTicker.
	NewTicker func(time.Duration) (<-chan time.Time, func())
	// Now reads the clock. Nil means time.Now.
	Now func() time.Time

	// read replaces the OS reader (tests).
	read procReader
	// pid replaces the host pid (tests).
	pid int
}

// ProcSampler records the SLIs memory.rss and cpu.active. Its methods are nil-safe.
type ProcSampler struct {
	rss      metric.Int64Histogram
	cpu      metric.Float64Histogram
	pressure runtimePressure
	plugins  func() []PluginProcess
	appState func() string
	interval time.Duration
	ticker   func(time.Duration) (<-chan time.Time, func())
	now      func() time.Time
	read     procReader
	host     int

	mu      sync.Mutex
	enabled bool
	closed  bool
	stop    context.CancelFunc
	wg      sync.WaitGroup

	// The fields below belong to the loop goroutine, one at a time: a pass runs only while
	// mu says a loop exists, and a new loop starts after the old one's wg.Wait.
	buf      []procSample
	set      map[int]struct{}
	prevCPU  map[int]float64
	prevTime time.Time
	baseline bool
}

// NewProcSampler builds a stopped sampler. SetLevel starts it.
func NewProcSampler(opts ProcSamplerOptions) (*ProcSampler, error) {
	provider := opts.Meter
	if provider == nil {
		provider = noopmeter.NewMeterProvider()
	}
	p := &ProcSampler{
		plugins: opts.Plugins, appState: opts.AppState, interval: opts.Interval, ticker: opts.NewTicker, now: opts.Now,
		read: opts.read, host: opts.pid, mu: sync.Mutex{}, wg: sync.WaitGroup{},
		rss: nil, cpu: nil, enabled: false, closed: false, stop: nil, prevTime: time.Time{}, baseline: false,
		buf: make([]procSample, 0, procSampleInitialBuf), set: map[int]struct{}{}, prevCPU: map[int]float64{},
	}
	if p.interval <= 0 {
		p.interval = procSampleRSSInterval
	}
	if p.ticker == nil {
		p.ticker = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)
			return t.C, t.Stop
		}
	}
	if p.now == nil {
		p.now = time.Now
	}
	if p.read == nil {
		p.read = readProcesses
	}
	if p.host == 0 {
		p.host = os.Getpid()
	}
	meter := provider.Meter("github.com/omniviewdev/omniview/internal/telemetry/procsample")
	var err error
	// The registry declares both exponential: the meter provider's views give them their aggregation.
	if p.rss, err = meter.Int64Histogram(telemetrykeys.MetricProcessMemoryRss,
		metric.WithUnit(telemetrykeys.MetricProcessMemoryRssUnit),
		metric.WithDescription("Resident memory of one process, sampled every 30 s.")); err != nil {
		return nil, fmt.Errorf("procsample: %w", err)
	}
	if p.cpu, err = meter.Float64Histogram(telemetrykeys.MetricProcessCPUUtilization,
		metric.WithUnit(telemetrykeys.MetricProcessCPUUtilizationUnit),
		metric.WithDescription("CPU use of one process type in percent of one core, sampled every 60 s.")); err != nil {
		return nil, fmt.Errorf("procsample: %w", err)
	}
	if err = p.pressure.register(meter); err != nil {
		return nil, fmt.Errorf("procsample: %w", err)
	}
	return p, nil
}

// SetLevel samples at local and above and stops below.
func (p *ProcSampler) SetLevel(level privacy.Level) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.enabled = level.AtLeast(privacy.LevelLocal)
	p.updateLocked()
	p.mu.Unlock()
}

// Running reports whether the sampler has a loop.
func (p *ProcSampler) Running() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stop != nil
}

// Close stops the sampler for good and waits for its loop.
func (p *ProcSampler) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	p.updateLocked()
	p.mu.Unlock()
	p.wg.Wait()
}

func (p *ProcSampler) updateLocked() {
	run := p.enabled && !p.closed
	switch {
	case run && p.stop == nil:
		ticks, stopTicker := p.ticker(p.interval)
		ctx, cancel := context.WithCancel(context.Background())
		p.stop = func() { cancel(); stopTicker() }
		// A loop that stopped has left its wait to the next start.
		p.wg.Wait()
		clear(p.prevCPU)
		p.baseline = false
		p.pressure.last = time.Time{}
		p.wg.Add(1)
		go p.loop(ctx, ticks)
	case !run && p.stop != nil:
		p.stop()
		p.stop = nil
	}
}

func (p *ProcSampler) loop(ctx context.Context, ticks <-chan time.Time) {
	defer p.wg.Done()
	n := 0
	for {
		p.pass(ctx, n%procSampleCPUEvery == 0)
		n++
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		}
	}
}

// pass reads every process once, records resident memory, and on a CPU pass records the CPU use
// since the last CPU pass. The first CPU pass only sets the baseline.
func (p *ProcSampler) pass(ctx context.Context, cpuPass bool) {
	clear(p.set)
	if p.plugins != nil {
		for _, proc := range p.plugins() {
			if proc.PID > 0 && len(p.set) < procSampleMaxProcesses {
				p.set[proc.PID] = struct{}{}
			}
		}
	}
	p.buf = p.read(p.host, p.set, p.buf[:0])
	if ctx.Err() != nil {
		return
	}
	for _, s := range p.buf {
		if s.rss > 0 {
			p.rss.Record(ctx, s.rss, metric.WithAttributes(telemetrykeys.AttrProcessType.String(s.kind)))
		}
	}
	now := p.now()
	p.pressure.sample(ctx, now, p.interval)
	if !cpuPass {
		return
	}
	state := AppStateActive
	if p.appState != nil {
		state = p.appState()
	}
	if p.baseline {
		p.recordCPU(ctx, now.Sub(p.prevTime), state)
	}
	clear(p.prevCPU)
	for _, s := range p.buf {
		p.prevCPU[s.pid] = s.cpu
	}
	p.prevTime, p.baseline = now, true
}

// recordCPU records, for each process type, the CPU seconds that the processes present at both
// passes used, as percent of one core, under the state of the time between them. A process that is new or
// gone counts for neither.
func (p *ProcSampler) recordCPU(ctx context.Context, elapsed time.Duration, state string) {
	if elapsed <= 0 {
		return
	}
	var used [4]float64
	var seen [4]bool
	for _, s := range p.buf {
		before, ok := p.prevCPU[s.pid]
		i := kindIndex(s.kind)
		if !ok || i < 0 {
			continue
		}
		seen[i] = true
		if d := s.cpu - before; d > 0 {
			used[i] += d
		}
	}
	for i, kind := range procKinds() {
		if seen[i] {
			p.cpu.Record(ctx, used[i]/elapsed.Seconds()*percent, metric.WithAttributes(
				telemetrykeys.AttrProcessType.String(kind), telemetrykeys.AttrAppState.String(state)))
		}
	}
}

func procKinds() [4]string {
	return [4]string{
		telemetrykeys.ProcessTypeHost, telemetrykeys.ProcessTypePlugin, telemetrykeys.ProcessTypeWebview, telemetrykeys.ProcessTypeGpu,
	}
}

func kindIndex(kind string) int {
	for i, k := range procKinds() {
		if k == kind {
			return i
		}
	}
	return -1
}

// classifyWebviewImage names the process type of a webview helper by its process name: Linux
// comm (cut to 15 bytes by the kernel) or Windows image name.
func classifyWebviewImage(name string) (string, bool) {
	switch {
	case strings.HasPrefix(name, "WebKitWebProces"), strings.HasPrefix(name, "WebKitNetworkPr"):
		return telemetrykeys.ProcessTypeWebview, true
	case strings.HasPrefix(name, "WebKitGPUProces"):
		return telemetrykeys.ProcessTypeGpu, true
	case strings.EqualFold(name, "msedgewebview2.exe"):
		return telemetrykeys.ProcessTypeWebview, true
	}
	return "", false
}

// StartProcSampler starts the process sampler on the service's providers, following the consent
// level. appState gives the state since it was last asked (nil means active). Plugin processes come from
// RegisterPluginProcessSource. Call it after Init, once. It returns nil if the sampler cannot
// start, and every caller tolerates that.
func (s *Service) StartProcSampler(appState func() string) *ProcSampler {
	s.mu.RLock()
	var meter metric.MeterProvider
	if s.meterProvider != nil {
		meter = s.meterProvider
	}
	s.mu.RUnlock()
	p, err := NewProcSampler(ProcSamplerOptions{
		Meter: meter, Plugins: registeredPluginProcesses, AppState: appState, Interval: 0, NewTicker: nil, Now: nil, read: nil, pid: 0,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "telemetry: %v\n", err)
		return nil
	}
	s.OnLevel(func(state LevelState) { p.SetLevel(privacy.Level(state.Level)) })
	return p
}

// registeredPluginProcesses lists the plugin processes of the registered source.
func registeredPluginProcesses() []PluginProcess {
	pluginProcesses.Lock()
	source := pluginProcesses.source
	pluginProcesses.Unlock()
	if source == nil {
		return nil
	}
	return source()
}

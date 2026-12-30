package telemetry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	noopmeter "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	nooptrace "go.opentelemetry.io/otel/trace/noop"

	"github.com/omniviewdev/omniview/internal/telemetry/stall"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// The IPC heartbeat (plans/04 section 2.4): while the main window is visible and the level is
// local or above, the host sends the main window's page PingEvent every HeartbeatInterval, the
// page answers at once with TelemetryBinding.Pong, and the host records the round trip in
// omniview.ipc.heartbeat.rtt from its monotonic clock. The round trip covers the whole
// host -> webview -> host path: event dispatch, the page's main thread and the binding request.
// A round trip over WebviewStallThreshold is also a webview stall, counted in
// omniview.stall.count and recorded as an app.stall span as the stall detectors record theirs
// (plans/06 section 2.4). A round trip across a system sleep, or the wake after it, measures the
// sleep: it is dropped, as the detectors drop such a stall.

// PingEvent is the page event that carries a [Ping] to the main window.
const PingEvent = "telemetry/ping"

// Heartbeat settings.
const (
	// HeartbeatInterval is the time between two pings while the heartbeat runs.
	HeartbeatInterval = 5 * time.Second
	// PongMaxAge is the oldest a ping may be when its pong comes; an older pong is discarded.
	PongMaxAge = 30 * time.Second
	// WebviewStallThreshold is the round trip over which a pong counts as a webview stall.
	WebviewStallThreshold = time.Second
	// maxOutstandingPings bounds the pings waiting for a pong. At one ping per 5 s and 30 s
	// before a ping expires, at most 7 can be live; the oldest goes first beyond the bound.
	maxOutstandingPings = 8
)

// Ping is the data of [PingEvent]: its sequence number, which the pong returns, and when the
// host sent it on its monotonic clock, from when the heartbeat was built. It carries nothing
// else.
type Ping struct {
	Seq        uint64 `json:"seq"`
	HostMonoNs int64  `json:"hostMonoNs"`
}

// HeartbeatWindow is the main window as the heartbeat sees it. Whether it is on screen comes
// from the caller, through [Heartbeat.SetVisible].
type HeartbeatWindow interface {
	// Ping sends p to the window's page as [PingEvent].
	Ping(p Ping)
}

// HeartbeatOptions configures a [Heartbeat].
type HeartbeatOptions struct {
	// Window is the main window. Required.
	Window HeartbeatWindow
	// Meter receives omniview.ipc.heartbeat.rtt and omniview.stall.count. Nil means no-op.
	Meter metric.MeterProvider
	// Tracer receives the app.stall span of a webview stall. Nil means no-op.
	Tracer trace.TracerProvider
	// Interval is the time between pings; zero means HeartbeatInterval.
	Interval time.Duration
	// Now reads the clock; round trips are measured on its monotonic reading. Nil means time.Now.
	Now func() time.Time
	// NewTicker starts a ticker and returns its channel and its stop func. Nil means time.NewTicker.
	NewTicker func(time.Duration) (<-chan time.Time, func())
	// Slept reports whether the system slept, or was waking, between two readings of Now; a
	// round trip across one is dropped. Nil checks nothing (the stall monitor's Slept).
	Slept func(from, to time.Time) bool
	// OnUnresponsive runs once when HeartbeatMissLimit pings in a row got no pong while the page
	// was not known to be hidden, and again only after the page answered and went quiet again.
	// It runs on the ping loop's goroutine and must not block. Nil means nothing runs.
	OnUnresponsive func()
}

// Heartbeat sends the pings and records the pongs. It starts with the window hidden and the
// level off; it pings only while the window is visible and the level is local or above, and
// runs no goroutine or ticker otherwise. Its methods are nil-safe.
type Heartbeat struct {
	window    HeartbeatWindow
	rtt       metric.Float64Histogram
	stalls    metric.Int64Counter
	tracer    trace.Tracer
	interval  time.Duration
	now       func() time.Time
	start     time.Time
	newTicker func(time.Duration) (<-chan time.Time, func())
	slept     func(from, to time.Time) bool
	// unresponsive runs when the page stops answering; nil when nothing listens.
	unresponsive func()

	mu      sync.Mutex
	visible bool
	enabled bool
	closed  bool
	// done is closed to stop the ping loop; nil while no loop runs.
	done       chan struct{}
	stopTicker func()
	seq        uint64
	// pending holds when each ping waiting for its pong was sent, by sequence number.
	pending map[uint64]time.Time
	wg      sync.WaitGroup
	// answered is the highest sequence number a pong answered, or the last one sent when the
	// ping loop started.
	answered uint64
	// missed counts the pings in a row that were still unanswered when the next one was due.
	missed int
	// fired is true from the unresponsive call to the next pong.
	fired bool
	// pageHidden is whether the last pong said the page was hidden; the webview throttles a
	// hidden page, and Linux has no event that stops the heartbeat for a hidden window.
	pageHidden bool
	// gone is true from the end of the page's process to the next pong of a page.
	gone bool
}

// NewHeartbeat builds a stopped heartbeat. SetVisible and SetLevel start it.
func NewHeartbeat(opts HeartbeatOptions) (*Heartbeat, error) {
	if opts.Window == nil {
		return nil, errors.New("heartbeat: no window")
	}
	meterProvider := opts.Meter
	if meterProvider == nil {
		meterProvider = noopmeter.NewMeterProvider()
	}
	tracerProvider := opts.Tracer
	if tracerProvider == nil {
		tracerProvider = nooptrace.NewTracerProvider()
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = HeartbeatInterval
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	slept := opts.Slept
	if slept == nil {
		slept = func(time.Time, time.Time) bool { return false }
	}
	newTicker := opts.NewTicker
	if newTicker == nil {
		newTicker = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)
			return t.C, t.Stop
		}
	}
	const scope = "github.com/omniviewdev/omniview/internal/telemetry/heartbeat"
	h := &Heartbeat{
		window: opts.Window, rtt: nil, stalls: nil, tracer: tracerProvider.Tracer(scope), interval: interval,
		now: now, start: now(), newTicker: newTicker, slept: slept, unresponsive: opts.OnUnresponsive, mu: sync.Mutex{}, visible: false,
		enabled: false, closed: false, done: nil, stopTicker: nil, seq: 0,
		pending: make(map[uint64]time.Time, maxOutstandingPings), wg: sync.WaitGroup{},
		answered: 0, missed: 0, fired: false, pageHidden: false, gone: false,
	}
	meter := meterProvider.Meter(scope)
	var err error
	// The registry declares the round trip exponential: the meter provider's views give it its
	// aggregation (ExponentialViews).
	if h.rtt, err = meter.Float64Histogram(telemetrykeys.MetricIpcHeartbeatRtt,
		metric.WithUnit(telemetrykeys.MetricIpcHeartbeatRttUnit),
		metric.WithDescription("Round trip of the host's ping to the page and the page's pong.")); err != nil {
		return nil, fmt.Errorf("heartbeat: %w", err)
	}
	if h.stalls, err = meter.Int64Counter(telemetrykeys.MetricStallCount,
		metric.WithUnit(telemetrykeys.MetricStallCountUnit),
		metric.WithDescription("Stalls over 250 ms, counted when they end.")); err != nil {
		return nil, fmt.Errorf("heartbeat: %w", err)
	}
	return h, nil
}

// SetLevel turns the heartbeat on at local and above and off below. At off it forgets the
// pings waiting for a pong, and pongs that come later are discarded.
func (h *Heartbeat) SetLevel(level privacy.Level) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.enabled = level.AtLeast(privacy.LevelLocal)
	if !h.enabled {
		clear(h.pending)
	}
	h.updateLocked()
}

// SetVisible says whether the main window is on screen; the heartbeat pings only while it is.
func (h *Heartbeat) SetVisible(visible bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.visible = visible
	h.updateLocked()
}

// PageGone says that the page's process ended: what goes unanswered from now on is no sign of a page that hangs, until a
// page answers again. Nil-safe.
func (h *Heartbeat) PageGone() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gone = true
	h.resetEpisodeLocked()
}

// Running reports whether the heartbeat is pinging.
func (h *Heartbeat) Running() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.done != nil
}

// updateLocked starts the ping loop when the heartbeat should run and stops it when it
// should not. It never waits for the loop.
func (h *Heartbeat) updateLocked() {
	run := h.visible && h.enabled && !h.closed
	switch {
	case run && h.done == nil:
		h.resetEpisodeLocked()
		ticks, stop := h.newTicker(h.interval)
		done := make(chan struct{})
		h.done, h.stopTicker = done, stop
		h.wg.Add(1)
		go h.loop(done, ticks)
	case !run && h.done != nil:
		h.resetEpisodeLocked()
		h.stopTicker()
		close(h.done)
		h.done, h.stopTicker = nil, nil
	}
}

// resetEpisodeLocked forgets the misses, so that a window shown again starts a new episode.
func (h *Heartbeat) resetEpisodeLocked() {
	h.answered, h.missed, h.fired, h.pageHidden = h.seq, 0, false, false
}

func (h *Heartbeat) loop(done chan struct{}, ticks <-chan time.Time) {
	defer h.wg.Done()
	for {
		select {
		case <-done:
			return
		case <-ticks:
			p, unresponsive, ok := h.nextPing(done)
			if !ok {
				continue
			}
			if unresponsive && h.unresponsive != nil {
				h.unresponsive()
			}
			h.window.Ping(p)
		}
	}
}

// nextPing numbers the next ping and remembers when it was sent, unless the loop that asks
// has been stopped. It counts the previous ping as missed when no pong answered it, and says
// when that makes the page unresponsive. It returns the ping, whether the page is now
// unresponsive, and whether there is a ping.
func (h *Heartbeat) nextPing(done chan struct{}) (Ping, bool, bool) {
	unresponsive := false
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done != done {
		return Ping{Seq: 0, HostMonoNs: 0}, false, false
	}
	if h.answered < h.seq && !h.gone {
		h.missed++
	} else {
		h.missed = 0
	}
	if h.missed >= HeartbeatMissLimit && !h.fired && !h.pageHidden {
		h.fired, unresponsive = true, true
	}
	now := h.now()
	h.forgetLocked(now)
	h.seq++
	h.pending[h.seq] = now
	return Ping{Seq: h.seq, HostMonoNs: now.Sub(h.start).Nanoseconds()}, unresponsive, true
}

// forgetLocked drops the pings too old for a pong, and the oldest ones beyond the bound, so
// that the next ping fits.
func (h *Heartbeat) forgetLocked(now time.Time) {
	for seq, sent := range h.pending {
		if now.Sub(sent) > PongMaxAge {
			delete(h.pending, seq)
		}
	}
	for len(h.pending) >= maxOutstandingPings {
		oldest := h.seq
		for seq := range h.pending {
			oldest = min(oldest, seq)
		}
		delete(h.pending, oldest)
	}
}

// Pong records the round trip of the ping numbered seq. It discards the pong of an unknown or
// already answered ping, of a ping older than PongMaxAge, of a page that was not visible
// (whose timers and events the webview throttles, so its round trip measures the throttling,
// not the path), of a round trip across a system sleep or its wake, and any pong while the
// level is off.
func (h *Heartbeat) Pong(seq uint64, pageVisible bool) {
	if h == nil {
		return
	}
	now := h.now()
	h.mu.Lock()
	sent, ok := h.pending[seq]
	delete(h.pending, seq)
	if ok {
		// Any answer, however late or from a hidden page, says the page is alive.
		h.answered, h.missed, h.fired, h.pageHidden, h.gone = max(h.answered, seq), 0, false, !pageVisible, false
	}
	on := h.enabled && !h.closed
	h.mu.Unlock()
	if !ok || !on || !pageVisible {
		return
	}
	rtt := now.Sub(sent)
	if rtt < 0 || rtt > PongMaxAge || h.slept(sent, now) {
		return
	}
	ctx := context.Background()
	h.rtt.Record(ctx, float64(rtt)/float64(time.Millisecond))
	if rtt <= WebviewStallThreshold {
		return
	}
	attrs := []attribute.KeyValue{
		telemetrykeys.AttrStallSource.String(telemetrykeys.StallSourceWebview),
		telemetrykeys.AttrStallDurationClass.String(stall.DurationClass(rtt)),
	}
	h.stalls.Add(ctx, 1, metric.WithAttributes(attrs...))
	// The stall runs from the ping to its pong; a webview stall takes no flight snapshot.
	_, span := h.tracer.Start(ctx, telemetrykeys.SpanAppStall, trace.WithTimestamp(sent), trace.WithAttributes(attrs...))
	span.End(trace.WithTimestamp(now))
}

// Close stops the heartbeat for good and waits for its loop to end. Nil-safe.
func (h *Heartbeat) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	clear(h.pending)
	h.updateLocked()
	h.mu.Unlock()
	h.wg.Wait()
}

// StartHeartbeat starts the IPC heartbeat on the main window, on the service's providers,
// following the consent level; TelemetryBinding.Pong reaches it, and the caller tells it with
// SetVisible whether the window is on screen. slept is the stall monitor's sleep check
// (stall.Monitor.Slept); nil checks nothing. onUnresponsive runs when the page misses
// HeartbeatMissLimit pings in a row (HeartbeatOptions.OnUnresponsive); nil does nothing. Call it after Init, once. It returns nil if the
// heartbeat cannot start, and every caller tolerates that.
func (s *Service) StartHeartbeat(window HeartbeatWindow, slept func(from, to time.Time) bool, onUnresponsive func()) *Heartbeat {
	s.mu.RLock()
	tracer := s.globalTracerProvider()
	var meter metric.MeterProvider
	if s.meterProvider != nil {
		meter = s.meterProvider
	}
	s.mu.RUnlock()
	hb, err := NewHeartbeat(HeartbeatOptions{
		Window: window, Meter: meter, Tracer: tracer, Interval: 0, Now: nil, NewTicker: nil, Slept: slept, OnUnresponsive: onUnresponsive,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "telemetry: %v\n", err)
		return nil
	}
	s.heartbeat.Store(hb)
	s.OnLevel(func(state LevelState) { hb.SetLevel(privacy.Level(state.Level)) })
	return hb
}

// StartWebviewHealth makes the webview health recorder, which records its events on the service's logger (webview_health.go).
// notify tells the main window's page a notice. Call it after Init.
func (s *Service) StartWebviewHealth(notify func(WebviewNotice)) *WebviewHealth {
	s.mu.RLock()
	zl := s.zapLogger
	s.mu.RUnlock()
	var log logging.Logger
	if zl != nil {
		log = logging.New(logging.Config{
			Name: "webview", Backend: NewZapBackend(zl), Level: logging.NewLevelController(logging.LevelDebug), Fields: nil, Now: nil,
		})
	}
	return NewWebviewHealth(WebviewHealthOptions{Log: log, Notify: notify, Now: nil, Engine: ""})
}

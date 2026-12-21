// Package stall watches the host for stalls (plans/06 section 2.4): the Wails main thread and
// the Go scheduler each get a 100 ms heartbeat, and a beat more than 250 ms late is a stall.
// A stall is counted once when it ends, in omniview.stall.count, and recorded as an app.stall
// span. Once armed, a flight recorder keeps the last seconds of execution trace, and each
// stall writes a snapshot of it into the local flight directory, within the caps below.
//
// The detectors run while the consent level is local or above and a window is on screen: a
// hidden app is not what the user waits on, and on macOS App Nap coalesces its timers, which
// would read as stalls. A stall that overlaps a system sleep is dropped, and keeps no
// snapshot: the clocks tell (sleep.go), and so does the system's own sleep and wake notice.
//
// The webview detector (heartbeat round trips and frame gaps that the page reports) comes with
// the page's telemetry, in plans/04.
package stall

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/flight"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Detector settings (plans/06 section 2.4).
const (
	// Interval is the time between heartbeats.
	Interval = 100 * time.Millisecond
	// Threshold is how late a beat may be before it counts as a stall.
	Threshold = 250 * time.Millisecond
)

// Flight recorder settings (plans/06 section 2.4, from experiment X3).
const (
	// FlightMaxBytes bounds the recorder's in-memory window.
	FlightMaxBytes = 4 << 20
	// FlightMinInterval is the least time between two snapshots.
	FlightMinInterval = 5 * time.Minute
	// FlightMaxPerSession is the most snapshots one launch writes for stalls.
	FlightMaxPerSession = 3
	// FlightOnDemandMinInterval is the least time between two snapshots that a person asks for
	// (Report slowness); they are counted apart from the stalls' snapshots.
	FlightOnDemandMinInterval = 2 * time.Second
	// FlightOnDemandMaxPerSession is the most snapshots one launch writes on request.
	FlightOnDemandMaxPerSession = 12
	// EnvFlightRecorder turns the flight recorder off when it is set to off (the kill switch).
	EnvFlightRecorder = "OMNIVIEW_FLIGHT_RECORDER"
)

// Errors.
var (
	// ErrSessionCap is the error of a stall that came after this launch's last snapshot.
	ErrSessionCap = errors.New("stall: flight snapshots for this launch used up")
	// ErrOnDemandCap is the error of a snapshot asked for after this launch's last one, or too soon after
	// the one before.
	ErrOnDemandCap = errors.New("stall: flight snapshots on request for this launch used up or too close together")
	// ErrFlightOff is returned by Arm when the kill switch is set.
	ErrFlightOff = errors.New("stall: flight recorder turned off by " + EnvFlightRecorder)
)

// Options configures a Monitor.
type Options struct {
	// Meter and Tracer receive omniview.stall.count and app.stall. Nil means no-op.
	Meter  metric.MeterProvider
	Tracer trace.TracerProvider
	// FlightDir is where snapshots go. Empty means no flight recorder.
	FlightDir string
	// Getenv reads the kill switch. Nil reads the process environment.
	Getenv func(string) string
	// Visible is whether a window is on screen when the monitor starts; SetVisible follows it
	// after.
	Visible bool
	// OnStall is called once for each stall that is counted, when it ends, with the detector's
	// source and the stall's length. It runs on the detector's goroutine and must not block.
	// Nil means none.
	OnStall func(source string, length time.Duration)
}

// Monitor runs the stall detectors and owns the flight recorder.
type Monitor struct {
	stalls metric.Int64Counter
	tracer trace.Tracer
	flight *recorder
	// clock reads the clocks a stall is checked against; tests replace it.
	clock func() reading
	// onStall is Options.OnStall.
	onStall func(string, time.Duration)

	mu      sync.Mutex
	done    chan struct{} // closed to stop the running detectors; nil while they are stopped
	wg      sync.WaitGroup
	invoke  func(func()) // posts a function to the main thread; nil until WatchMainThread
	allowed bool         // the consent level is local or above
	visible bool         // a window is on screen
	closed  bool
	power   suspension
}

// New builds a Monitor. Its detectors start once SetLevel allows them.
func New(opts Options) (*Monitor, error) {
	meter := opts.Meter
	if meter == nil {
		meter = noopMeter
	}
	tracer := opts.Tracer
	if tracer == nil {
		tracer = noopTracer
	}
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	m := &Monitor{
		stalls: nil, tracer: tracer.Tracer("github.com/omniviewdev/omniview/internal/telemetry/stall"), flight: nil,
		clock: readClocks, onStall: opts.OnStall, mu: sync.Mutex{}, done: nil, wg: sync.WaitGroup{}, invoke: nil,
		allowed: false, visible: opts.Visible, closed: false, power: suspension{asleep: false, slept: time.Time{}, woke: time.Time{}},
	}
	var err error
	if m.stalls, err = meter.Meter("github.com/omniviewdev/omniview/internal/telemetry/stall").Int64Counter(
		telemetrykeys.MetricStallCount,
		metric.WithUnit(telemetrykeys.MetricStallCountUnit),
		metric.WithDescription("Stalls over 250 ms, counted when they end."),
	); err != nil {
		return nil, fmt.Errorf("stall: %w", err)
	}
	if opts.FlightDir != "" {
		m.flight = &recorder{
			dir: opts.FlightDir, off: getenv(EnvFlightRecorder) == "off", apply: sync.Mutex{},
			mu: sync.Mutex{}, rec: nil, armed: false, blocked: true, closed: false, taken: 0, last: time.Time{},
			rpcTaken: false, epoch: 0, demandTaken: 0, demandLast: time.Time{},
		}
	}
	return m, nil
}

// SetLevel runs the detectors and the armed flight recorder at consent level local and above,
// and stops them below it (plans/06 section 2.4). It does not block, so it may run as a level
// listener. Nil-safe.
func (m *Monitor) SetLevel(level privacy.Level) {
	if m == nil {
		return
	}
	allowed := level.AtLeast(privacy.LevelLocal)
	if m.flight != nil {
		m.flight.block(!allowed)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.allowed = allowed
	m.reconcileLocked()
}

// SetVisible runs the detectors while a window is on screen and pauses them while none is
// (plans/06 section 2.4: the main thread is watched while a window is visible). Nil-safe.
func (m *Monitor) SetVisible(visible bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.visible = visible
	m.reconcileLocked()
}

// WatchMainThread watches the main thread through invoke, which must run its argument on the
// main thread without waiting for it. Call it once the main window is on screen. Nil-safe.
func (m *Monitor) WatchMainThread(invoke func(func())) {
	if m == nil || invoke == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.invoke != nil {
		return
	}
	m.invoke = invoke
	if m.done != nil {
		m.startMainLocked()
	}
}

// reconcileLocked starts the detectors when the level allows them, a window is on screen and
// the monitor is open, and stops them otherwise. Stopping does not wait for them, so it may
// run under a lock. Callers hold m.mu.
func (m *Monitor) reconcileLocked() {
	want := m.allowed && m.visible && !m.closed
	switch {
	case want && m.done == nil:
		m.done = make(chan struct{})
		m.runLocked(telemetrykeys.StallSourceGoScheduler, func(r *report) <-chan time.Time {
			return tickerBeats(m.done, func() { r.beats.add(m.clock()) })
		})
		m.startMainLocked()
	case !want && m.done != nil:
		close(m.done)
		m.done = nil
	}
}

func (m *Monitor) startMainLocked() {
	if m.invoke == nil {
		return
	}
	invoke, done := m.invoke, m.done
	m.runLocked(telemetrykeys.StallSourceMainThread, func(r *report) <-chan time.Time {
		beats, err := flight.Heartbeat(done, Interval, func(stop <-chan struct{}) {
			ran := make(chan struct{})
			var beat reading // read on the main thread, so it comes before whatever runs there next
			invoke(func() {
				beat = m.clock()
				close(ran)
			})
			select {
			case <-ran:
				r.beats.add(beat)
			case <-stop:
			}
		})
		if err != nil {
			return nil // Interval is positive, so this cannot happen
		}
		return beats
	})
}

// runLocked starts one detector on the beats that start gives it. Callers hold m.mu.
func (m *Monitor) runLocked(source string, start func(*report) <-chan time.Time) {
	r := newReport(m, source)
	beats := start(r)
	if beats == nil {
		return
	}
	d := &flight.StallDetector{
		Source: source, Interval: Interval, Threshold: Threshold, Snap: nil, OnStall: r.onStall,
	}
	done := m.done
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		d.Run(done, beats)
	}()
}

// Arm starts the flight recorder, if the consent level allows it now, or once it does. Later
// calls do nothing. Nil-safe; a monitor with no flight directory has nothing to arm.
func (m *Monitor) Arm() error {
	if m == nil || m.flight == nil {
		return nil
	}
	return m.flight.arm()
}

// Close stops the detectors and the flight recorder for good, after the stalls in progress
// have been reported. Nil-safe.
func (m *Monitor) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	m.reconcileLocked()
	m.mu.Unlock()
	m.wg.Wait()
	if m.flight != nil {
		m.flight.close()
	}
}

// SnapshotNow writes a snapshot of the flight recorder's window (about the last 10 s) because a
// person asked for it, and returns its path. It has its own caps (FlightOnDemandMaxPerSession,
// FlightOnDemandMinInterval), so a stall's snapshot does not refuse it. It fails with
// flight.ErrNotRunning while the recorder is not recording (not armed, below consent level
// local, or no directory) and with ErrFlightOff under the kill switch. Nil-safe.
func (m *Monitor) SnapshotNow(reason string) (string, error) {
	if m == nil || m.flight == nil {
		return "", flight.ErrNotRunning
	}
	return m.flight.snapshotNow(reason)
}

// tickerBeats beats every Interval from a goroutine of its own, so the beats run late when
// the scheduler starves it (CPU starvation, GC pauses). onBeat runs before each beat is sent.
func tickerBeats(done <-chan struct{}, onBeat func()) <-chan time.Time {
	beats := make(chan time.Time, 1)
	go func() {
		t := time.NewTicker(Interval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				onBeat()
				select {
				case beats <- time.Now():
				default: // the detector is behind; drop the beat
				}
			}
		}
	}()
	return beats
}

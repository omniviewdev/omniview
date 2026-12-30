// Package startup times the host's launch (plans/06 section 2.3).
//
// Each phase is timed from the moment the OS created the process. A Join takes the phase
// marks as they happen, records omniview.startup.phase.duration once per phase, counts the
// session when the window first shows, and, once every phase is in or the deadline passes,
// emits one app.startup trace with a child span per phase, and an event for each named instant
// that is no phase (the page's own marks), and counts the phases it missed.
package startup

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// Phase is one startup phase, a value of omniview.startup.phase.
type Phase string

// The phases, in the order a launch usually reaches them.
const (
	RuntimeReady  Phase = telemetrykeys.StartupPhaseRuntimeReady
	WindowShown   Phase = telemetrykeys.StartupPhaseWindowShown
	UIInteractive Phase = telemetrykeys.StartupPhaseUiInteractive
	PluginsReady  Phase = telemetrykeys.StartupPhasePluginsReady
)

// Phases lists every phase.
//
//nolint:gochecknoglobals // a fixed list, the registry's enum in launch order
var Phases = []Phase{RuntimeReady, WindowShown, UIInteractive, PluginsReady}

// DefaultDeadline is how long a launch has to reach every phase before the missing ones are
// counted as incomplete.
const DefaultDeadline = 120 * time.Second

// instrumentationName is the meter and tracer scope.
const instrumentationName = "omniview/startup"

// Options configures a Join.
type Options struct {
	// Origin is when the OS created the process. Zero means it could not be read; the join
	// then uses the runtime_ready mark as the origin and that phase reads 0.
	Origin time.Time
	// Kind is the launch kind, a value of omniview.startup.kind.
	Kind string
	// Meter and Tracer receive the measurements; nil uses the no-op providers.
	Meter  metric.MeterProvider
	Tracer trace.TracerProvider
	// Deadline is how long the launch has to reach every phase (DefaultDeadline).
	Deadline time.Duration
	// Expect lists the phases this build reports; empty means every phase. The join finishes
	// once these are in, and only these count as incomplete.
	Expect []Phase
}

// Join gathers the startup phases of one launch. Its methods are safe for concurrent use, and
// Observe, Note and Close do nothing on a nil Join.
type Join struct {
	origin time.Time
	kind   attribute.KeyValue
	tracer trace.Tracer

	duration   metric.Float64Histogram
	sessions   metric.Int64Counter
	incomplete metric.Int64Counter

	expect []Phase

	mu sync.Mutex
	at map[Phase]time.Time
	// waits are the Reaching channels, kept once made: a phase's closes after its mark is
	// recorded, or, for a phase that never arrives, when Done closes.
	waits    map[Phase]chan struct{}
	notes    []note // named instants of the launch, events on the app.startup span
	finished bool
	done     chan struct{} // closed once finished, after the startup trace is out
	timer    *time.Timer
}

// note is a named instant of the launch that is no phase of its own, such as the page's first
// script line.
type note struct {
	name string
	at   time.Time
}

// maxNotes bounds the named instants a join keeps.
const maxNotes = 8

// New starts a join. Its deadline runs from now.
func New(o Options) (*Join, error) {
	if !slices.Contains(telemetrykeys.StartupKindValues, o.Kind) {
		return nil, errors.New("startup: unknown launch kind " + o.Kind)
	}
	meter := o.Meter
	if meter == nil {
		meter = noopMeter
	}
	tracer := o.Tracer
	if tracer == nil {
		tracer = noopTracer
	}
	j := &Join{
		origin:     o.Origin,
		kind:       telemetrykeys.AttrStartupKind.String(o.Kind),
		tracer:     tracer.Tracer(instrumentationName),
		duration:   nil,
		sessions:   nil,
		incomplete: nil,
		at:         make(map[Phase]time.Time, len(Phases)),
		waits:      make(map[Phase]chan struct{}),
		notes:      nil,
		expect:     Phases,
		mu:         sync.Mutex{},
		finished:   false,
		done:       make(chan struct{}),
		timer:      nil,
	}
	m := meter.Meter(instrumentationName)
	var err error
	if j.duration, err = m.Float64Histogram(telemetrykeys.MetricStartupPhaseDuration,
		metric.WithUnit(telemetrykeys.MetricStartupPhaseDurationUnit),
		metric.WithDescription("OS process creation to the startup phase mark")); err != nil {
		return nil, err
	}
	if j.sessions, err = m.Int64Counter(telemetrykeys.MetricSessionCount,
		metric.WithUnit(telemetrykeys.MetricSessionCountUnit),
		metric.WithDescription("launches that showed a window")); err != nil {
		return nil, err
	}
	if j.incomplete, err = m.Int64Counter(telemetrykeys.MetricStartupIncomplete,
		metric.WithUnit(telemetrykeys.MetricStartupIncompleteUnit),
		metric.WithDescription("launches that did not reach a phase before the deadline")); err != nil {
		return nil, err
	}
	if len(o.Expect) > 0 {
		for _, p := range o.Expect {
			if !slices.Contains(Phases, p) {
				return nil, errors.New("startup: unknown phase " + string(p))
			}
		}
		j.expect = slices.Clone(o.Expect)
	}
	deadline := o.Deadline
	if deadline <= 0 {
		deadline = DefaultDeadline
	}
	// The timer is set under the lock that expire takes, so a deadline that passes at once
	// still sees it.
	j.mu.Lock()
	j.timer = time.AfterFunc(deadline, j.expire)
	j.mu.Unlock()
	return j, nil
}

// Observe records that the launch reached phase p at the given time. Only the first mark of
// each expected phase counts, and nothing counts once the join has finished.
func (j *Join) Observe(p Phase, at time.Time) {
	if j == nil || !slices.Contains(j.expect, p) {
		return
	}
	j.mu.Lock()
	if j.finished {
		j.mu.Unlock()
		return
	}
	if _, seen := j.at[p]; seen {
		j.mu.Unlock()
		return
	}
	if j.origin.IsZero() && p == RuntimeReady {
		j.origin = at
	}
	j.at[p] = at
	out := emission{
		phase: p, timed: !j.origin.IsZero(), elapsed: j.elapsed(at), session: p == WindowShown, incomplete: nil, trace: nil,
		reached: j.waitLocked(p), finished: false, unreached: nil,
	}
	if len(j.at) == len(j.expect) {
		out.trace, out.unreached, out.finished = j.finishLocked(), j.unreachedLocked(), true
	}
	j.mu.Unlock()
	j.emit(out)
}

// Reaching is closed once the launch's mark for phase p is recorded, or, when p never arrives,
// once Done closes: startup finished without it or the join was discarded. Like Done, it does
// not close when the join is closed at shutdown. A nil join's channel is already closed.
func (j *Join) Reaching(p Phase) <-chan struct{} {
	if j == nil {
		return closedChan()
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if wait, ok := j.waits[p]; ok {
		return wait
	}
	if j.finished {
		// p did not arrive, and no channel waits on it: Done closes once the call that
		// finished the join has its trace out, or has closed already.
		return j.done
	}
	return j.waitLocked(p)
}

// waitLocked returns phase p's Reaching channel, making it if none was asked for yet. Callers
// hold j.mu.
func (j *Join) waitLocked(p Phase) chan struct{} {
	wait, ok := j.waits[p]
	if !ok {
		wait = make(chan struct{})
		j.waits[p] = wait
	}
	return wait
}

// unreachedLocked returns the Reaching channels of the phases that never arrived, for the call
// that finishes or discards the join to close with Done. The channels of the phases that did
// arrive are closed by the Observe that recorded them. Callers hold j.mu and have marked the
// join finished.
func (j *Join) unreachedLocked() []chan struct{} {
	var out []chan struct{}
	for p, wait := range j.waits {
		if _, seen := j.at[p]; !seen {
			out = append(out, wait)
		}
	}
	return out
}

// Note records a named instant of the launch that is no phase of its own, such as the page's
// first script line; the app.startup span carries each as an event at its time. Only the first
// instant of each name counts, at most maxNotes names, and nothing counts once the join has
// finished.
func (j *Join) Note(name string, at time.Time) {
	if j == nil || name == "" {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.finished || len(j.notes) >= maxNotes {
		return
	}
	for _, n := range j.notes {
		if n.name == name {
			return
		}
	}
	j.notes = append(j.notes, note{name: name, at: at})
}

// Origin is the instant the join times the launch from: when the OS created the process, or,
// when that could not be read, the runtime_ready mark once it is in. It is zero before then,
// and on a nil join.
func (j *Join) Origin() time.Time {
	if j == nil {
		return time.Time{}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.origin
}

// Reached reports the phases seen so far and their times.
func (j *Join) Reached() map[Phase]time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make(map[Phase]time.Time, len(j.at))
	for p, at := range j.at {
		out[p] = at
	}
	return out
}

// Close stops the deadline without counting anything; a launch that ends early is not
// counted as incomplete. Done stays open: the launch's startup did not finish. A nil join
// does nothing, as Observe does.
func (j *Join) Close() {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.timer.Stop()
	j.finished = true
}

// Done is closed once startup has finished: every expected phase arrived or the deadline
// passed, and the app.startup trace has ended; or the join was discarded. Close does not close
// it. A nil join's Done is already closed.
func (j *Join) Done() <-chan struct{} {
	if j == nil {
		return closedChan()
	}
	return j.done
}

func closedChan() <-chan struct{} {
	closed := make(chan struct{})
	close(closed)
	return closed
}

// Discard ends the join without recording anything more, for a launch whose consent level
// dropped to off before startup finished. It closes Done and the Reaching channels of the
// phases that did not arrive, as startup is no longer waited on. A nil join does nothing.
func (j *Join) Discard() {
	if j == nil {
		return
	}
	j.mu.Lock()
	if j.finished {
		j.mu.Unlock()
		return
	}
	j.timer.Stop()
	j.finished = true
	unreached := j.unreachedLocked()
	j.mu.Unlock()
	signal(j.done, unreached)
}

func (j *Join) expire() {
	j.mu.Lock()
	if j.finished {
		j.mu.Unlock()
		return
	}
	var out emission
	for _, p := range j.expect {
		if _, seen := j.at[p]; !seen {
			out.incomplete = append(out.incomplete, p)
		}
	}
	out.trace, out.unreached, out.finished = j.finishLocked(), j.unreachedLocked(), true
	j.mu.Unlock()
	j.emit(out)
}

// emission is what one call records, gathered under j.mu and emitted after it is released:
// the meter and tracer run their processors and exporters synchronously.
type emission struct {
	// phase was reached; timed says whether its duration from the origin is known.
	phase   Phase
	timed   bool
	elapsed float64
	// session counts the launch, at its first window_shown.
	session bool
	// incomplete are the phases the deadline found missing.
	incomplete []Phase
	// trace is the startup trace to emit, when the join finished with one.
	trace *startupTrace
	// reached is phase's Reaching channel, closed once phase is recorded (and, when this call
	// finished the join, the trace has ended).
	reached chan struct{}
	// finished is set by the call that finished the join, which closes Done, and unreached,
	// the Reaching channels of the phases that never arrived, once the rest is out.
	finished  bool
	unreached []chan struct{}
}

// startupTrace is the app.startup trace of a finished join: the origin, the phases reached,
// in time order, and the named instants.
type startupTrace struct {
	origin time.Time
	order  []reached
	notes  []note
}

type reached struct {
	phase Phase
	at    time.Time
}

// finishLocked marks the join finished and returns its startup trace, or nil when it has no
// origin or no phase. Callers hold j.mu.
func (j *Join) finishLocked() *startupTrace {
	j.finished = true
	j.timer.Stop()
	if j.origin.IsZero() || len(j.at) == 0 {
		return nil
	}
	order := make([]reached, 0, len(j.at))
	for p, at := range j.at {
		order = append(order, reached{p, at})
	}
	slices.SortFunc(order, func(a, b reached) int { return a.at.Compare(b.at) })
	return &startupTrace{origin: j.origin, order: order, notes: slices.Clone(j.notes)}
}

// emit records out. It runs without j.mu.
func (j *Join) emit(out emission) {
	ctx := context.Background()
	if out.phase != "" && out.timed {
		j.duration.Record(ctx, out.elapsed, metric.WithAttributes(j.kind, phaseAttr(out.phase)))
	}
	if out.session {
		j.sessions.Add(ctx, 1)
	}
	for _, p := range out.incomplete {
		j.incomplete.Add(ctx, 1, metric.WithAttributes(phaseAttr(p)))
	}
	if out.trace != nil {
		j.emitTrace(out.trace)
	}
	if out.reached != nil {
		close(out.reached)
	}
	if out.finished {
		signal(j.done, out.unreached)
	}
}

// signal closes Done and the Reaching channels of the phases that never arrived. Only the call
// that finished or discarded the join runs it, once.
func signal(done chan struct{}, unreached []chan struct{}) {
	close(done)
	for _, wait := range unreached {
		close(wait)
	}
}

// emitTrace emits one app.startup span with a child span per phase, each from the phase
// before it to its mark, and an event per named instant.
func (j *Join) emitTrace(t *startupTrace) {
	last := t.order[len(t.order)-1].at
	ctx, root := j.tracer.Start(context.Background(), telemetrykeys.SpanAppStartup,
		trace.WithTimestamp(t.origin), trace.WithAttributes(j.kind), trace.WithSpanKind(trace.SpanKindInternal))
	from := t.origin
	for _, r := range t.order {
		_, span := j.tracer.Start(ctx, telemetrykeys.SpanAppStartupPhase,
			trace.WithTimestamp(from), trace.WithAttributes(j.kind, phaseAttr(r.phase)))
		span.End(trace.WithTimestamp(r.at))
		from = r.at
	}
	for _, n := range t.notes {
		root.AddEvent(n.name, trace.WithTimestamp(n.at))
	}
	root.End(trace.WithTimestamp(last))
}

// elapsed is the time from the origin to at in milliseconds; a mark before the origin reads 0.
func (j *Join) elapsed(at time.Time) float64 {
	d := at.Sub(j.origin)
	if d < 0 {
		d = 0
	}
	return float64(d) / float64(time.Millisecond)
}

func phaseAttr(p Phase) attribute.KeyValue {
	return telemetrykeys.AttrStartupPhase.String(string(p))
}

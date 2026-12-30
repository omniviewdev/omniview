package stall

import (
	"context"
	"path/filepath"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/flight"
)

// report turns one detector's stall reports into a count, a span and a snapshot. The
// detector reports a stall when it is detected (Duration 0) and again when it ends, in order,
// on its own goroutine; it takes no snapshot itself, so that a stall across a system sleep
// keeps none.
type report struct {
	m      *Monitor
	source string
	// beats are the detector's recent beats, logged by its beat source.
	beats *beatLog
	// cur is the stall in progress. Only the detector's goroutine touches it.
	cur *detected
}

// detected is one stall, as it was when the detector saw it.
type detected struct {
	// at is when the stall was detected, late is how late the beat was then: the beat was due
	// at at less late.
	at   reading
	late time.Duration
	// before is the last beat before the stall began; hasBefore is false when it is no longer
	// logged.
	before    reading
	hasBefore bool
	// asleep is set when the stall overlaps a system sleep.
	asleep bool
	// snapped is closed once the stall's snapshot has been written or refused; nil when it took
	// none. path, discard and err are its outcome, set before snapped is closed; discard deletes
	// the snapshot and gives back its place within the caps.
	snapped chan struct{}
	path    string
	discard func()
	err     error
}

func newReport(m *Monitor, source string) *report {
	r := &report{m: m, source: source, beats: new(beatLog), cur: nil}
	// The detector counts its first beat from when it starts.
	r.beats.add(m.clock())
	return r
}

// onStall is the detector's callback.
func (r *report) onStall(st flight.Stall) {
	if st.Duration == 0 {
		r.detect(st)
		return
	}
	d := r.cur
	r.cur = nil
	if d == nil {
		return // detected before a restart of the detector
	}
	r.end(d, st)
}

// detect records a stall as it is detected and, unless it overlaps a system sleep, requests
// its snapshot.
func (r *report) detect(st flight.Stall) {
	now := r.m.clock()
	due := now.at.Add(-st.Late)
	// The beat before the stall came Interval before the one that was due.
	before, hasBefore := r.beats.before(due.Add(-Interval))
	d := &detected{
		at: now, late: st.Late, before: before, hasBefore: hasBefore,
		asleep:  (hasBefore && sleptBetween(before, now)) || r.m.suspended(due, now.at),
		snapped: nil, path: "", discard: nil, err: nil,
	}
	r.cur = d
	if d.asleep || r.m.flight == nil {
		return
	}
	d.snapped = make(chan struct{})
	r.m.wg.Add(1)
	go func() {
		defer r.m.wg.Done()
		d.path, d.discard, d.err = r.m.flight.capture("stall_" + r.source)
		close(d.snapped)
	}()
}

// end counts a stall that ended and records its span once its snapshot is done. A stall that
// overlaps a system sleep is dropped, with its snapshot.
func (r *report) end(d *detected, st flight.Stall) {
	// The sleep check runs to the detector's own reading at the recovery beat, not to a later
	// one: a sleep between that beat and this call is not part of the stall. The detector's
	// clock has no awake clock, so on Windows only a sleep that began before the stall was
	// detected shows from the clocks here; the system's notices cover the rest.
	end := reading{at: st.End, wall: st.End.Round(0), awake: 0, hasAwake: false}
	// The beat was due when the stall began; it came Duration after the beat before it, which
	// is Interval less than the stall's length after that.
	start := d.at.at.Add(-d.late)
	length := st.Duration - Interval
	stop := start.Add(length)
	if d.asleep || (d.hasBefore && sleptBetween(d.before, end)) || r.m.suspended(start, stop) {
		r.drop(d)
		return
	}
	attrs := []attribute.KeyValue{
		telemetrykeys.AttrStallSource.String(r.source),
		telemetrykeys.AttrStallDurationClass.String(DurationClass(length)),
	}
	r.m.stalls.Add(context.Background(), 1, metric.WithAttributes(attrs...))
	if r.m.onStall != nil {
		r.m.onStall(r.source, length)
	}
	if d.snapped == nil {
		r.span(start, stop, attrs)
		return
	}
	r.m.wg.Add(1)
	go func() {
		defer r.m.wg.Done()
		<-d.snapped
		if d.path != "" {
			attrs = append(attrs, telemetrykeys.AttrFlightSnapshotRef.String(filepath.Base(d.path)))
		}
		r.span(start, stop, attrs)
	}()
}

// drop deletes the snapshot of a stall that overlaps a system sleep, once it is written, and
// gives back its place within the caps. The snapshot has to be taken while the stall runs, for
// the flight recorder's window to hold it, so a sleep that shows only at the end undoes it.
func (r *report) drop(d *detected) {
	if d.snapped == nil {
		return
	}
	r.m.wg.Add(1)
	go func() {
		defer r.m.wg.Done()
		<-d.snapped
		if d.discard != nil {
			d.discard()
		}
	}()
}

func (r *report) span(start, end time.Time, attrs []attribute.KeyValue) {
	_, span := r.m.tracer.Start(context.Background(), telemetrykeys.SpanAppStall,
		trace.WithTimestamp(start), trace.WithAttributes(attrs...))
	span.End(trace.WithTimestamp(end))
}

// DurationClass buckets a stall's length (registry enum omniview.stall.duration_class), for
// every source, the webview heartbeat's included.
func DurationClass(d time.Duration) string {
	switch {
	case d < 500*time.Millisecond:
		return telemetrykeys.StallDurationClass250To500
	case d < time.Second:
		return telemetrykeys.StallDurationClass500To1000
	case d < 2*time.Second:
		return telemetrykeys.StallDurationClass1To2s
	case d < 5*time.Second:
		return telemetrykeys.StallDurationClass2To5s
	default:
		return telemetrykeys.StallDurationClass5sPlus
	}
}

package signals

import (
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// A terminal evaluation can establish absence without establishing a physical observation. Rank by
// evaluation on the requested grid, breaking ties by receipt order, never by a provider's ObservedAt.
// An exact current answer (including an absence) has already won before this lookup.
func (c *cacheRead) promote(p *demand, now time.Time) *pairResult {
	read := p.key.window.current
	at := min(read.At, now.UnixMicro())
	base := p.key.withoutWindow()
	var best *cachedPair
	var found bool
	var latest int64
	for entry := c.ranges[base]; entry != nil; entry = entry.olderRange {
		if !entry.promotable || !entry.valid(p, now) || !entry.result.completeSeries() {
			continue
		}
		evaluation, value, reached := entry.terminal(entry.key.window.span, at)
		if !reached || (found && evaluation <= latest) {
			continue // The newest receipt for a tied evaluation came first.
		}
		latest, found, best = evaluation, true, nil
		if value {
			best = entry
		}
	}
	if best == nil || best.result.frames[0].Meta.ObservedAt == nil {
		return nil
	}
	frame := &best.result.frames[0]
	observed := *frame.Meta.ObservedAt
	if observed == 0 || observed > latest || observed < read.At-read.MaxSampleAge.Microseconds() {
		return nil
	}
	sample := currentSample(frame, observed)
	if sample != nil {
		c.touch(best)
	}
	return sample
}

// A numeric row cannot identify which of multiple labelled series it represents. An ambiguous
// evaluation cannot supply a value, but it still supersedes an older unambiguous answer.
func (e *cachedPair) terminal(w signals.Window, at int64) (int64, bool, bool) {
	window, ok := reachedWindow(w, min(e.received, at))
	if !ok {
		return 0, false, false
	}
	var latest int64
	var reached, value bool
	for i := range e.result.frames {
		t, present, evaluated := terminal(&e.result.frames[i], window)
		if evaluated && (!reached || t > latest) {
			latest, reached, value = t, true, present
		}
	}
	return latest, value && len(e.result.frames) == 1, reached
}

// The window ends at the last position reached by both receipt and the requested instant.
// On a grid, omission there settles absence even if earlier rows still fit MaxSampleAge.
func terminal(frame *signals.Frame, w signals.Window) (int64, bool, bool) {
	if frame.Rows == 0 {
		return w.To, false, w.Step > 0
	}
	last := frame.Rows - 1
	evaluation := frame.Fields[seriesTimeField].TimeAt(last)
	if evaluation > w.To {
		return 0, false, false
	}
	if w.Step > 0 && evaluation < w.To {
		return w.To, false, true
	}
	return evaluation, !frame.Fields[valueField].IsNull(last), true
}

func currentSample(series *signals.Frame, observed int64) *pairResult {
	field := &series.Fields[valueField]
	builder := signals.NewNumeric(signals.NumericSpec{
		Source: series.Meta.Source, Stream: nil, Rows: 1, Signal: field.Name, Display: field.Display,
		Unit: field.Unit, IdentityScope: series.Meta.IdentityScope,
	})
	subject := &series.Meta.Subjects[0]
	n, err := builder.AddSubject(subject.PluginID, subject.Subject)
	if err != nil {
		return nil
	}
	builder.Value(n, field.Numbers[series.Rows-1], observed)
	frame, err := builder.Frame()
	if err != nil {
		return nil
	}
	result := new(pairResult)
	result.add(frame)
	return result
}

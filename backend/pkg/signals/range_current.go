package signals

import (
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// A terminal evaluation can establish absence without establishing a physical observation. Rank by
// evaluation on the requested grid, breaking ties by receipt order, never by a provider's ObservedAt.
// An exact current answer (including an absence) has already won before this lookup.
func (c *pairCache) promote(p *demand, now time.Time) *pairResult {
	read := p.key.window.current
	at := min(read.At, now.UnixMicro())
	base := p.key.withoutWindow()
	var best *signals.Frame
	var order uint64
	var latest int64
	for key, entry := range c.pairs {
		if !entry.promotable || key.withoutWindow() != base || !entry.valid(p, now) || !entry.result.completeSeries() {
			continue
		}
		evaluation, value, reached := entry.terminal(key.window.span, at)
		if !reached || (order != 0 && (evaluation < latest || (evaluation == latest && entry.order <= order))) {
			continue
		}
		latest, order, best = evaluation, entry.order, nil
		if value {
			best = &entry.result.frames[0]
		}
	}
	if best == nil || best.Meta.ObservedAt == nil {
		return nil
	}
	observed := *best.Meta.ObservedAt
	if observed == 0 || observed > latest || observed < read.At-read.MaxSampleAge.Microseconds() {
		return nil
	}
	return currentSample(best, observed)
}

// A numeric row cannot identify which of multiple labelled series it represents. An ambiguous
// evaluation cannot supply a value, but it still supersedes an older unambiguous answer.
func (e cachedPair) terminal(w signals.Window, at int64) (int64, bool, bool) {
	received := e.expires.Add(-CacheTTL).UnixMicro()
	var latest int64
	var reached, value bool
	for i := range e.result.frames {
		t, present, ok := terminal(&e.result.frames[i], w, received, at)
		if ok && (!reached || t > latest) {
			latest, reached, value = t, true, present
		}
	}
	return latest, value && len(e.result.frames) == 1, reached
}

// An empty future-ending answer can rule out an older value only through the last grid point already
// reached at receipt. A lookup must not advance that fence. A nonempty future-ending answer keeps its
// last evaluated point until the requested terminal position itself becomes due.
func terminal(frame *signals.Frame, w signals.Window, received, at int64) (int64, bool, bool) {
	if frame.Rows == 0 {
		w.To = min(w.To, received, at)
		if w.To < w.From || w.Step == 0 {
			return 0, false, false
		}
		return grid(w).to, false, true
	}
	last := frame.Rows - 1
	evaluation := frame.Fields[seriesTimeField].TimeAt(last)
	if evaluation > at {
		return 0, false, false
	}
	if w.Step > 0 {
		if end := grid(w).to; end <= at && evaluation < end {
			return end, false, true
		}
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

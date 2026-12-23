package signalbind

import (
	"time"

	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// The columns of a numeric frame.
const (
	subjectColumn = iota
	valueColumn
	statusColumn
	observedColumn
)

// answer reduces the reading to what aggregate asks of it at now.
func (r *reading) answer(aggregate check.Aggregate, now time.Time) eval.BindingValue {
	var out eval.BindingValue
	// By the wall clock: the clock that only runs while the machine does says that nothing grew old as it slept.
	now = now.Round(0)
	switch {
	case now.Sub(r.read.at) > staleAfter*r.read.cadence:
		out.Reason = check.ReasonUnavailable
	case r.reason != "":
		out.Reason = r.reason
	case r.series.values == 0 || r.behind(now):
		out.Reason = check.ReasonMissing
	default:
		value, of, reason := r.reduce(aggregate)
		if reason != "" {
			out.Reason = reason
			break
		}
		if of == unit.None {
			of = ""
		}
		out.Metric = &check.MetricValue{Value: value, At: time.UnixMicro(r.series.lastAt), Unit: string(of)}
	}
	return out
}

// behind says that the last sample is too old to say anything: of a current read against now, as a source may date a
// value at the start of its period, and of a window against the end of its grid, which is behind now by itself.
func (r *reading) behind(now time.Time) bool {
	last := time.UnixMicro(r.series.lastAt)
	if r.read.points == 0 {
		return now.Sub(last) > currentStaleAfter*r.read.cadence
	}
	return time.UnixMicro(r.read.to).Sub(last) > staleAfter*r.read.cadence
}

func (r *reading) reduce(aggregate check.Aggregate) (float64, unit.ID, check.Reason) {
	s, of := &r.series, r.read.unit
	switch aggregate {
	case "", check.AggregateCurrent, check.AggregateLast:
		return s.last, of, ""
	case check.AggregateMin, check.AggregateMax, check.AggregateAvg, check.AggregateRate:
	}
	if !r.whole() {
		return 0, "", check.ReasonMissing
	}
	switch aggregate {
	case check.AggregateMin:
		return s.min, of, ""
	case check.AggregateMax:
		return s.max, of, ""
	case check.AggregateAvg:
		return s.mean, of, ""
	case check.AggregateRate, check.AggregateCurrent, check.AggregateLast:
	}
	switch of {
	case unit.Bytes:
		of = unit.BytesPerSecond
	case unit.Count:
		of = unit.CountPerSecond
	case unit.None, unit.Cores, unit.Seconds, unit.Ratio, unit.Percent, unit.BytesPerSecond, unit.CountPerSecond:
		return 0, "", check.ReasonInvalid
	default:
		return 0, "", check.ReasonInvalid
	}
	// A counter that started again within the window falls, and says nothing of its rate.
	if s.last < s.first {
		return 0, "", check.ReasonMissing
	}
	seconds := (time.Duration(s.lastAt-s.firstAt) * time.Microsecond).Seconds()
	return (s.last - s.first) / seconds, of, ""
}

// whole says that the window has a value at both ends of its grid and lacks no more than one in ten.
func (r *reading) whole() bool {
	s, read := &r.series, r.read
	return read.points > 1 && s.firstAt == read.from && s.lastAt == read.to && (read.points-s.values)*10 <= read.points
}

// cut says that part of an answer is left out. A clock that is off moves times and drops nothing.
func cut(truncation signals.Truncation) bool {
	for _, cause := range truncation.Causes {
		if cause != signals.CauseClockSkew {
			return true
		}
	}
	return false
}

// results are the readings of the members of one batch as an answer fills them. A member the answer says nothing of is
// unavailable.
type results struct {
	readings []reading
	seen     []bool
}

func newResults(read *batchRead, members []member) *results {
	r := &results{readings: make([]reading, len(members)), seen: make([]bool, len(members))}
	for i := range members {
		r.readings[i].read, r.readings[i].incarnation = read, members[i].reference.Incarnation
		r.readings[i].reason = check.ReasonUnavailable
	}
	return r
}

// take gives the reading of member i for one series of it. A second series says which of them is meant is not known.
func (r *results) take(i int) (*reading, bool) {
	out := &r.readings[i]
	if r.seen[i] {
		out.reason = check.ReasonInvalid
		return nil, false
	}
	r.seen[i], out.reason = true, ""
	return out, true
}

// refused records the pairs that the answer has no data for.
func (r *results) refused(answer *hubsignals.Answer) {
	for _, none := range answer.NoData {
		if out, ok := r.take(none.Subject); ok {
			status := answer.Frames[none.Frame].Meta.Status
			out.reason, out.source = statusReason(status), statusSource(status)
		}
	}
}

// current fills the results from the numeric frames of a current read.
func (r *results) current(answer *hubsignals.Answer, byAddress map[string]int) {
	r.refused(answer)
	for f := range answer.Frames {
		frame := &answer.Frames[f]
		if frame.Meta.Status != signals.StatusOK {
			continue
		}
		for row := range frame.Rows {
			i, asked := byAddress[frame.Meta.Subjects[frame.Fields[subjectColumn].Refs[row]].AddressKey]
			if !asked {
				continue
			}
			out, ok := r.take(i)
			if !ok {
				continue
			}
			status := signals.StatusFromCode(int(frame.Fields[statusColumn].Codes[row]))
			switch {
			case cut(frame.Meta.Truncated):
				out.reason = check.ReasonUnavailable
			case status != signals.StatusOK:
				out.reason, out.source = statusReason(status), statusSource(status)
			case !frame.Fields[valueColumn].IsNull(row) && !frame.Fields[observedColumn].IsNull(row):
				value, at := frame.Fields[valueColumn].Numbers[row], frame.Fields[observedColumn].Times[row]
				out.series = series{first: value, last: value, min: value, max: value, mean: value, firstAt: at, lastAt: at, values: 1}
			}
		}
	}
}

// window fills the results from the summaries of a window read.
func (r *results) window(answer *hubsignals.ReadAnswer, byAddress map[string]int) {
	r.refused(&answer.Answer)
	for s := range answer.Summaries {
		summary := &answer.Summaries[s]
		for n := range summary.Meta.Subjects {
			i, asked := byAddress[summary.Meta.Subjects[n].AddressKey]
			if !asked {
				continue
			}
			out, ok := r.take(i)
			if !ok {
				continue
			}
			if cut(summary.Meta.Truncated) {
				out.reason = check.ReasonUnavailable
				continue
			}
			out.series = series{
				first: summary.First, last: summary.Last, min: summary.Min, max: summary.Max, mean: summary.Mean,
				firstAt: summary.FirstAt, lastAt: summary.LastAt, values: summary.Rows - summary.Gaps,
			}
		}
	}
}

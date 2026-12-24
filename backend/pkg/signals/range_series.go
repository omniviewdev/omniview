package signals

import (
	"slices"
	"sort"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Pieces are disjoint, in time order and on the request's grid. The frame columns remain immutable
// views until the total row count has passed the reader's remaining point budget.
type piece struct {
	span
	result *pairResult
}

type seriesRows struct {
	frame       *signals.Frame
	first, past int
}

type seriesParts struct {
	template *signals.Frame
	segments []seriesRows
	rows     int
	last     int
}

func assemble(w signals.Window, pieces []piece, room int) (*pairResult, error) {
	var groups []seriesParts
	for i, part := range pieces {
		for j := range part.result.frames {
			frame := &part.result.frames[j]
			slice := rowsWithin(frame, part.span)
			count := slice.past - slice.first
			room -= count
			if room < 0 {
				return nil, NewError(ClassTooLarge)
			}
			var err error
			groups, err = includeSeries(groups, i, slice, len(pieces) > 1)
			if err != nil {
				return nil, err
			}
		}
	}
	out := new(pairResult)
	for i := range groups {
		out.add(groups[i].frame(w))
	}
	return out, nil
}

func includeSeries(groups []seriesParts, index int, rows seriesRows, merging bool) ([]seriesParts, error) {
	frame := rows.frame
	group := -1
	if merging {
		group = slices.IndexFunc(groups, func(s seriesParts) bool {
			return sameLabels(s.template.Fields[valueField].Labels, frame.Fields[valueField].Labels)
		})
	}
	if group < 0 {
		if len(groups) == signals.MaxSeriesPerSubject {
			return nil, NewError(ClassTooLarge)
		}
		group = len(groups)
		groups = append(groups, seriesParts{template: frame, segments: nil, rows: 0, last: -1})
	}
	g := &groups[group]
	if g.last == index || g.template.Meta.IdentityScope != frame.Meta.IdentityScope {
		// Neither two indistinguishable series nor two different notions of identity
		// can be spliced into a single history.
		return nil, NewError(ClassInvalid)
	}
	g.last = index
	if rows.past > rows.first {
		g.rows += rows.past - rows.first
		g.segments = append(g.segments, rows)
	}
	return groups, nil
}

func sameLabels(a, b []signals.Label) bool {
	if len(a) != len(b) {
		return false
	}
	if slices.Equal(a, b) {
		return true
	}
	// The SDK validates unique label keys, not their order.
	for _, label := range a {
		if !slices.Contains(b, label) {
			return false
		}
	}
	return true
}

func rowsWithin(f *signals.Frame, x span) seriesRows {
	times := &f.Fields[seriesTimeField]
	first := sort.Search(f.Rows, func(i int) bool { return times.TimeAt(i) >= x.from })
	past := sort.Search(f.Rows, func(i int) bool { return times.TimeAt(i) > x.to })
	return seriesRows{f, first, past}
}

func (s *seriesParts) frame(w signals.Window) signals.Frame {
	out := *s.template
	out.Rows = s.rows
	// A source observation describes the original series, not a new slice of it. Only original
	// admitted contributions are eligible for promotion; an assembly never enters the cache.
	out.Meta.ObservedAt = nil
	out.Meta.Window = &w
	out.Fields = slices.Clone(out.Fields)
	times, values := &out.Fields[seriesTimeField], &out.Fields[valueField]
	times.Valid, values.Valid = nil, nil
	if int64(s.rows) == (w.To-w.From)/w.Step+1 {
		times.Grid, times.Times = signals.Grid{From: w.From, Step: w.Step}, nil
	} else {
		// Omissions do not become nulls. Sparse timestamps stay explicit even on a requested grid.
		w.Step = 0
		times.Grid, times.Times = signals.Grid{From: 0, Step: 0}, make([]int64, s.rows)
	}
	values.Numbers = make([]float64, s.rows)
	row := 0
	for _, segment := range s.segments {
		source := &segment.frame.Fields[valueField]
		copy(values.Numbers[row:], source.Numbers[segment.first:segment.past])
		for i := segment.first; i < segment.past; i++ {
			if times.Times != nil {
				times.Times[row] = segment.frame.Fields[seriesTimeField].TimeAt(i)
			}
			if source.IsNull(i) {
				if values.Valid == nil {
					values.Valid = validPrefix(s.rows, row)
				}
			} else if values.Valid != nil {
				values.Valid[row/bitsPerByte] |= 1 << (row % bitsPerByte)
			}
			row++
		}
	}
	return out
}

func validPrefix(rows, n int) []byte {
	valid := make([]byte, (rows+bitsPerByte-1)/bitsPerByte)
	for i := range n {
		valid[i/bitsPerByte] |= 1 << (i % bitsPerByte)
	}
	return valid
}

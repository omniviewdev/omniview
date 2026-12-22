package desktop

import (
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Lines are batched by frame: a payload holds the frames as they came, so that nothing is copied for a window that keeps up. Only a frame that is past what one payload of
// lines holds is made into several.

// The place of the column of the bodies of a logs frame, and what a line costs on the wire beyond its body.
const (
	logBody   = 1
	lineBytes = 64
)

// linesLocked takes a logs frame: as it came, or in parts when it is past what one payload of lines holds.
func (q *Queue) linesLocked(next *item) {
	if next.rows > q.limits.BatchRows || next.rows > 1 && next.size+next.tableBytes > q.limits.BatchBytes {
		q.splitLocked(next)
		return
	}
	q.batchLocked(next)
}

// batchLocked adds a logs frame to the payload being built. A frame that would take it past its bounds starts the next one.
func (q *Queue) batchLocked(next *item) {
	if b := q.batch; b != nil && (b.rows+next.rows > q.limits.BatchRows || b.size+b.tableBytes+next.size+next.tableBytes > q.limits.BatchBytes) {
		q.sealLocked()
	}
	if b := q.batch; b == nil {
		q.batch = next
	} else {
		b.frames = append(b.frames, next.frames...)
		b.rows, b.size = b.rows+next.rows, b.size+next.size
		b.entries, b.tableBytes = b.entries+next.entries, b.tableBytes+next.tableBytes
	}
	switch {
	case q.batch.rows >= q.limits.BatchRows || q.batch.size+q.batch.tableBytes >= q.limits.BatchBytes:
		q.sealLocked()
	case q.flush == nil:
		q.armLocked()
	}
}

// splitLocked takes a frame in parts that a payload of lines holds, one line at the least in each. The tables and what was cut go with the first.
func (q *Queue) splitLocked(next *item) {
	frame := &next.frames[0]
	body := &frame.Fields[logBody]
	start, bytes := 0, next.tableBytes
	part := func(end int) {
		rows := newItem(itemRows)
		piece := slicedFrame(frame, start, end)
		if start > 0 {
			piece.Meta.Subjects, piece.Meta.Sources, piece.Meta.Truncated = nil, nil, signals.Cut()
		} else {
			rows.entries, rows.tableBytes = next.entries, next.tableBytes
		}
		// The frame was written once already, so a part of it can be.
		size, tables, _ := measure(&piece)
		rows.frames, rows.rows, rows.size = []signals.Frame{piece}, piece.Rows, size-tables
		q.batchLocked(rows)
		start, bytes = end, 0
	}
	for i := range frame.Rows {
		cost := lineBytes + textLen(body.Bytes(i))
		if i > start && (i-start == q.limits.BatchRows || bytes+cost > q.limits.BatchBytes) {
			part(i)
		}
		bytes += cost
	}
	part(frame.Rows)
}

// slicedFrame is a frame of the rows from start up to end, which owns its columns: a part that waits does not keep the whole.
func slicedFrame(frame *signals.Frame, start, end int) signals.Frame {
	out := *frame
	out.Rows = end - start
	out.Fields = slices.Clone(frame.Fields)
	for i := range out.Fields {
		f := &out.Fields[i]
		f.Valid = slicedBits(f.Valid, start, end)
		f.Bits = slicedBits(f.Bits, start, end)
		f.Times = sliced(f.Times, start, end)
		f.Numbers = sliced(f.Numbers, start, end)
		f.Ints = sliced(f.Ints, start, end)
		f.Codes = sliced(f.Codes, start, end)
		f.Refs = sliced(f.Refs, start, end)
		if f.Grid.Step > 0 {
			f.Grid.From += int64(start) * f.Grid.Step
		}
		if len(f.Offsets) > 0 {
			from, to := f.Offsets[start], f.Offsets[end]
			offsets := sliced(f.Offsets, start, end+1)
			for j := range offsets {
				offsets[j] -= from
			}
			f.Offsets, f.Blob = offsets, slices.Clone(f.Blob[from:to])
		}
	}
	return out
}

// sliced is a copy of the elements from start up to end of a column, and nil for a field that has no such column.
func sliced[E any](column []E, start, end int) []E {
	if len(column) == 0 {
		return nil
	}
	return slices.Clone(column[start:end])
}

// slicedBits is the bits from start up to end of a bit set, and nil for none.
func slicedBits(bits []byte, start, end int) []byte {
	if bits == nil {
		return nil
	}
	const perByte = 8
	out := make([]byte, (end-start+perByte-1)/perByte)
	for i := range end - start {
		if at := start + i; bits[at/perByte]&(1<<(at%perByte)) != 0 {
			out[i/perByte] |= 1 << (i % perByte)
		}
	}
	return out
}

// armLocked starts the time that a payload waits for company.
func (q *Queue) armLocked() {
	q.flushGen++
	generation := q.flushGen
	q.flush = q.config.AfterFunc(q.limits.FlushAfter, func() { q.flushDue(generation) })
}

func (q *Queue) flushDue(generation uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	// A timer that fired while its payload was sealed by something else is not the wait of the one being built.
	if q.flush == nil || q.flushGen != generation {
		return
	}
	q.sealLocked()
	q.kickLocked()
}

// sealLocked ends the payload being built: it joins the queue, behind everything that came before it.
func (q *Queue) sealLocked() {
	if q.flush != nil {
		q.flush.Stop()
		q.flush = nil
	}
	if q.batch == nil {
		return
	}
	next := q.batch
	q.batch = nil
	q.pushLocked(next)
	q.evictLocked()
}

// emptiedRows is what is left of a payload that has no row: the table entries that it brings, which every later row may name, and what a frame of them must say.
type emptiedRows struct {
	kind     signals.Kind
	source   signals.Source
	seq      uint64
	causes   []signals.Cause
	subjects []signals.SubjectEntry
	sources  []signals.SourceEntry
}

// noRows is what no frame has said anything into.
func noRows() emptiedRows {
	return emptiedRows{kind: "", source: signals.Source{}, seq: 0, causes: nil, subjects: nil, sources: nil} //nolint:exhaustruct // The source of no frame.
}

// atSeq numbers a stream frame that brings no new entry of its own to a builder.
func atSeq(seq uint64) *signals.Stream {
	return &signals.Stream{Seq: seq, FirstSubject: 0, FirstSource: 0}
}

// head takes what a frame says of itself, without its table entries.
func (e *emptiedRows) head(meta *signals.Meta) {
	e.kind, e.source = meta.Kind, meta.Source
	if meta.Seq != nil {
		e.seq = *meta.Seq
	}
	e.causes = signals.Cut(append(e.causes, meta.Truncated.Causes...)...).Causes
}

// describe adds what a frame says of itself and its table entries. The entries are copied into the slices of e, never into the frame's.
func (e *emptiedRows) describe(meta *signals.Meta) {
	e.head(meta)
	e.subjects = append(e.subjects, meta.Subjects...)
	e.sources = append(e.sources, meta.Sources...)
}

// peelLocked queues the table entries of meta in payloads of no row, each with what one payload holds, one entry at the least. Every subject goes before the first source,
// which names one.
func (q *Queue) peelLocked(meta *signals.Meta) {
	subjects, sources := meta.Subjects, meta.Sources
	if len(subjects) > 0 || len(sources) > 0 {
		// The lines before name earlier entries, and go first.
		q.sealLocked()
	}
	for len(subjects) > 0 || len(sources) > 0 {
		bytes, nSubjects, nSources := 0, 0, 0
		for ; nSubjects < len(subjects); nSubjects++ {
			cost := entryBytes(meta.Kind, subjects[nSubjects:nSubjects+1], nil)
			if nSubjects > 0 && bytes+cost > q.limits.BatchBytes {
				break
			}
			bytes += cost
		}
		for ; nSubjects == len(subjects) && nSources < len(sources); nSources++ {
			cost := entryBytes(meta.Kind, nil, sources[nSources:nSources+1])
			if nSubjects+nSources > 0 && bytes+cost > q.limits.BatchBytes {
				break
			}
			bytes += cost
		}
		left := noRows()
		left.head(meta)
		left.subjects, left.sources = slices.Clone(subjects[:nSubjects]), slices.Clone(sources[:nSources])
		subjects, sources = subjects[nSubjects:], sources[nSources:]
		next := newItem(itemRows)
		next.emptied, next.entries, next.tableBytes = &left, nSubjects+nSources, bytes
		q.pushLocked(next)
	}
}

// compact makes a payload with no row hold its tables and what was cut, and nothing else of the frames that it came as.
func (it *item) compact() {
	if it.bare() && it.emptied == nil {
		it.emptied, it.frames, it.merged, it.size = it.tables(), nil, nil, 0
	}
}

// empty drops the rows of an item of rows, counting each by the source of a line or the subject of an event.
func (it *item) empty() {
	if it.dropped == nil {
		it.dropped = make(map[uint32]int)
	}
	left := it.tables()
	if m := it.merged; m != nil {
		for i := range m.events {
			it.dropped[m.events[i].Subject]++
		}
	}
	for i := range it.frames {
		for j := range it.frames[i].Fields {
			if field := &it.frames[i].Fields[j]; field.Type == signals.TypeSource || field.Type == signals.TypeSubject {
				for _, n := range field.Refs {
					it.dropped[n]++
				}
			}
		}
	}
	it.frames, it.merged, it.emptied = nil, nil, left
	it.rows, it.size = 0, 0
}

// tables returns the table entries of an item of rows, as an item with no row keeps them. They are a copy: nothing of the rows is reached through it.
func (it *item) tables() *emptiedRows {
	switch {
	case it.emptied != nil:
		return it.emptied
	case it.merged != nil:
		left := it.merged.emptiedRows
		return &left
	}
	none := noRows()
	left := &none
	for i := range it.frames {
		left.describe(&it.frames[i].Meta)
	}
	return left
}

// join takes an item with no row into one with none that stands before it.
func (it *item) join(after *item) {
	left, more := it.tables(), after.tables()
	left.seq, left.causes = more.seq, signals.Cut(append(left.causes, more.causes...)...).Causes
	left.subjects = append(left.subjects, more.subjects...)
	left.sources = append(left.sources, more.sources...)
	it.emptied = left
	it.entries, it.tableBytes = it.entries+after.entries, it.tableBytes+after.tableBytes
	for n, count := range after.dropped {
		if it.dropped == nil {
			it.dropped = make(map[uint32]int, len(after.dropped))
		}
		it.dropped[n] += count
	}
}

// frames makes the frames that bring the table entries and say what was cut: none when there is neither, and as many as the cap of a table asks for otherwise. A source
// names a subject, so every subject is brought before the first source.
func (e *emptiedRows) frames() ([]signals.Frame, error) {
	var out []signals.Frame
	subjects, sources := e.subjects, e.sources
	for len(subjects) > 0 || len(sources) > 0 || out == nil && len(e.causes) > 0 {
		frame, err := e.frame()
		if err != nil {
			return nil, err
		}
		nSubjects, nSources := min(len(subjects), signals.MaxTableEntries), 0
		if nSubjects == len(subjects) {
			nSources = min(len(sources), signals.MaxTableEntries)
		}
		frame.Meta.Subjects, frame.Meta.Sources = subjects[:nSubjects], sources[:nSources]
		subjects, sources = subjects[nSubjects:], sources[nSources:]
		out = append(out, frame)
	}
	return out, nil
}

// frame makes a stream frame of the kind with its columns and no row.
func (e *emptiedRows) frame() (signals.Frame, error) {
	var frame signals.Frame
	var err error
	if e.kind == signals.KindEvents {
		frame, err = signals.NewEvents(signals.EventsSpec{Source: e.source, Stream: atSeq(e.seq), Rows: 0}).Frame()
	} else {
		frame, err = signals.NewLogs(signals.LogsSpec{Source: e.source, Stream: atSeq(e.seq), Rows: 0, Bytes: 0}).Frame()
	}
	if err != nil {
		return frame, err
	}
	frame.Meta.Truncated = signals.Cut(e.causes...)
	return frame, nil
}

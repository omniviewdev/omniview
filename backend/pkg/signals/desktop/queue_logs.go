package desktop

import "github.com/omniviewdev/plugin-sdk/pkg/signals"

// Lines are batched by frame: a payload holds the frames as they came, so that nothing is copied for a window that keeps up.

// linesLocked adds a logs frame to the payload being built. A frame that would take it past its bounds starts the next one.
func (q *Queue) linesLocked(next *item) {
	next.bytes = next.frames[0].Size() + rowOverhead*next.rows
	if b := q.batch; b != nil && (b.rows+next.rows > q.limits.BatchRows || b.bytes+next.bytes > q.limits.BatchBytes) {
		q.sealLocked()
	}
	if b := q.batch; b == nil {
		q.batch = next
	} else {
		b.frames = append(b.frames, next.frames...)
		b.rows, b.bytes = b.rows+next.rows, b.bytes+next.bytes
		b.entries, b.tableBytes = b.entries+next.entries, b.tableBytes+next.tableBytes
	}
	switch {
	case q.batch.rows >= q.limits.BatchRows || q.batch.bytes >= q.limits.BatchBytes:
		q.sealLocked()
	case q.flush == nil:
		q.armLocked()
	}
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

// emptiedRows is what is left of the rows that were dropped: the table entries that they brought, which every later row may name, and what a frame of them must say.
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

// describe adds what a frame says of itself and its table entries. The entries are copied into the slices of e, never into the frame's.
func (e *emptiedRows) describe(meta *signals.Meta) {
	e.kind, e.source = meta.Kind, meta.Source
	if meta.Seq != nil {
		e.seq = *meta.Seq
	}
	e.causes = signals.Cut(append(e.causes, meta.Truncated.Causes...)...).Causes
	e.subjects = append(e.subjects, meta.Subjects...)
	e.sources = append(e.sources, meta.Sources...)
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
	it.rows, it.bytes = 0, it.tableBytes
}

// tables returns the table entries of an item of rows, as an item with no rows keeps them.
func (it *item) tables() *emptiedRows {
	switch {
	case it.emptied != nil:
		return it.emptied
	case it.merged != nil:
		return &it.merged.emptiedRows
	}
	none := noRows()
	left := &none
	for i := range it.frames {
		left.describe(&it.frames[i].Meta)
	}
	return left
}

// join takes an item with no rows into one with none that stands before it.
func (it *item) join(after *item) {
	left, more := it.tables(), after.tables()
	left.seq, left.causes = more.seq, signals.Cut(append(left.causes, more.causes...)...).Causes
	left.subjects = append(left.subjects, more.subjects...)
	left.sources = append(left.sources, more.sources...)
	it.frames, it.emptied = nil, left
	it.entries, it.tableBytes = it.entries+after.entries, it.tableBytes+after.tableBytes
	it.bytes = it.tableBytes
	for n, count := range after.dropped {
		if it.dropped == nil {
			it.dropped = make(map[uint32]int, len(after.dropped))
		}
		it.dropped[n] += count
	}
}

// roomForMeta is what the frames of table entries leave of a frame's bytes to what it says of itself.
const roomForMeta = 64 << 10

// frames makes the frames that bring the table entries and say what was cut: none when there is neither, and as many as the caps of a frame ask for otherwise. A source
// names a subject, so every subject is brought before the first source.
func (e *emptiedRows) frames() ([]signals.Frame, error) {
	var out []signals.Frame
	subjects, sources := e.subjects, e.sources
	for len(subjects) > 0 || len(sources) > 0 || out == nil && len(e.causes) > 0 {
		frame, err := e.frame()
		if err != nil {
			return nil, err
		}
		bytes, nSubjects, nSources := 0, 0, 0
		for nSubjects < min(len(subjects), signals.MaxTableEntries) {
			bytes += subjects[nSubjects].Size()
			if bytes > signals.MaxResponseBytes-roomForMeta && nSubjects > 0 {
				break
			}
			nSubjects++
		}
		for nSubjects == len(subjects) && nSources < min(len(sources), signals.MaxTableEntries) {
			bytes += sources[nSources].Size()
			if bytes > signals.MaxResponseBytes-roomForMeta && nSubjects+nSources > 0 {
				break
			}
			nSources++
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

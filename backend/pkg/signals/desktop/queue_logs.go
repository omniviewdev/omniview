package desktop

import (
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// A logs frame is written once, when it is given and before the queue is held: its lines and its table entries are kept as the JSON that is sent. The entries go in frames of
// their own, ahead of the lines that name them, so that lines can be dropped and entries kept without writing either again.

const (
	// logSource is the place of the column of the sources of a logs frame.
	logSource = 3
	// halves is what a part past what one payload holds is made into.
	halves = 2
)

// part is a frame that waits as its JSON: a frame of table entries, which has no row and is never dropped, or a frame of lines.
type part struct {
	json []byte
	rows int
	// entries is the table entries of a frame of them, and counts the lines of each source of a frame of lines.
	entries int
	counts  []sourceRows
}

type sourceRows struct {
	source uint32
	rows   int
}

// item is a payload that holds the part.
func (p part) item() *item {
	it := newItem(itemRows)
	it.parts, it.rows, it.entries, it.keys = []part{p}, p.rows, p.entries, len(p.counts)
	if p.rows == 0 {
		it.tableBytes = len(p.json)
	} else {
		it.size = len(p.json)
	}
	return it
}

// tableParts writes what a frame brings besides its rows, its table entries and what was cut, as frames with no row, and nothing when it brings neither. Entries past what one
// payload holds are written in several.
func (q *Queue) tableParts(frame *signals.Frame) ([]part, error) {
	meta := &frame.Meta
	if frame.Rows > 0 && len(meta.Subjects) == 0 && len(meta.Sources) == 0 && !meta.Truncated.Truncated {
		return nil, nil
	}
	return q.appendTables(nil, slicedFrame(frame, 0, 0), meta.Subjects, meta.Sources)
}

// appendTables writes bare with the entries, or with each half of them when that is more than one payload holds. Every subject goes before the first source, which names one.
func (q *Queue) appendTables(parts []part, bare signals.Frame, subjects []signals.SubjectEntry, sources []signals.SourceEntry) ([]part, error) {
	bare.Meta.Subjects, bare.Meta.Sources = subjects, sources
	json, err := q.frameJSON(&bare)
	if err != nil {
		return nil, err
	}
	entries := len(subjects) + len(sources)
	if len(json)+envelopeBytes <= q.limits.BatchBytes || entries <= 1 {
		return append(parts, part{json: json, rows: 0, entries: entries, counts: nil}), nil
	}
	half := entries / halves
	first := min(half, len(subjects))
	if parts, err = q.appendTables(parts, bare, subjects[:first], sources[:half-first]); err != nil {
		return nil, err
	}
	bare.Meta.Truncated = signals.Cut() // It is said once.
	return q.appendTables(parts, bare, subjects[first:], sources[half-first:])
}

// lineParts writes the lines of a frame, without what tableParts writes of it, in as many parts as payloads of lines take them.
func (q *Queue) lineParts(parts []part, frame *signals.Frame) ([]part, error) {
	lines := *frame
	lines.Meta.Subjects, lines.Meta.Sources, lines.Meta.Truncated = nil, nil, signals.Cut()
	var err error
	for start := 0; start < frame.Rows && err == nil; start += q.limits.BatchRows {
		parts, err = q.appendLines(parts, &lines, start, min(start+q.limits.BatchRows, frame.Rows))
	}
	return parts, err
}

// appendLines writes the lines from start up to end, or each half of them when that is more than one payload holds, one line at the least.
func (q *Queue) appendLines(parts []part, lines *signals.Frame, start, end int) ([]part, error) {
	piece := *lines
	if start > 0 || end < lines.Rows {
		piece = slicedFrame(lines, start, end)
	}
	json, err := q.frameJSON(&piece)
	if err != nil {
		return nil, err
	}
	if len(json)+envelopeBytes > q.limits.BatchBytes && end-start > 1 {
		middle := start + (end-start)/halves
		if parts, err = q.appendLines(parts, lines, start, middle); err != nil {
			return nil, err
		}
		return q.appendLines(parts, lines, middle, end)
	}
	return append(parts, part{json: json, rows: end - start, entries: 0, counts: countSources(piece.Fields[logSource].Refs)}), nil
}

// countSources is the lines of each source of a column of them.
func countSources(refs []uint32) []sourceRows {
	sorted := slices.Clone(refs)
	slices.Sort(sorted)
	var counts []sourceRows
	for _, n := range sorted {
		if last := len(counts) - 1; last >= 0 && counts[last].source == n {
			counts[last].rows++
		} else {
			counts = append(counts, sourceRows{source: n, rows: 1})
		}
	}
	return counts
}

// slicedFrame is a frame of the rows from start up to end, with what the whole says of itself. It owns its columns.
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

// batchLocked adds a part of a logs frame to the payload being built. One that would take it past its bounds starts the next.
func (q *Queue) batchLocked(next *item) {
	if b := q.batch; b != nil && (b.rows+next.rows > q.limits.BatchRows || b.charge()+next.charge()-envelopeBytes > q.limits.BatchBytes) {
		q.sealLocked()
	}
	if q.batch == nil {
		q.batch = next
	} else {
		q.batch.join(next)
	}
	switch {
	case q.batch.rows >= q.limits.BatchRows || q.batch.charge() >= q.limits.BatchBytes:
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

// join takes the payload that follows it into the item.
func (it *item) join(after *item) {
	it.parts = append(it.parts, after.parts...)
	it.rows, it.size = it.rows+after.rows, it.size+after.size
	it.entries, it.tableBytes, it.keys = it.entries+after.entries, it.tableBytes+after.tableBytes, it.keys+after.keys
	for n, count := range after.dropped {
		if it.dropped == nil {
			it.dropped = make(map[uint32]int, len(after.dropped))
		}
		it.dropped[n] += count
	}
}

// empty drops the rows of an item of rows, counting each by the source of a line or the subject of an event. Its frames of table entries stay.
func (it *item) empty() {
	if it.dropped == nil {
		it.dropped = make(map[uint32]int)
	}
	for _, p := range it.parts {
		for _, count := range p.counts {
			it.dropped[count.source] += count.rows
		}
	}
	// What stays takes only its own room.
	it.parts = append([]part(nil), slices.DeleteFunc(it.parts, func(p part) bool { return p.rows > 0 })...)
	if it.events != nil {
		it.events.countSubjects(it.dropped)
		it.events = nil
	}
	it.rows, it.size, it.keys, it.envelopes = 0, 0, 0, 1
}

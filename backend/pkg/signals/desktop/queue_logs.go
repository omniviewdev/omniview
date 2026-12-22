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
	// causeBytes is more than every cause of a cut takes beside one.
	causeBytes = 128
)

// part is a frame that waits: a frame of table entries, which has no row and is never dropped, or a frame of lines, both as their JSON, or an events frame.
type part struct {
	json []byte
	// rows is the lines of a frame of them.
	rows int
	// entries is the table entries of a frame of them, and counts the lines of each source of a frame of lines.
	entries int
	counts  []sourceRows
	events  *eventRows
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

// cutNote is what was cut from the rows of a payload, which is said once for all of them.
type cutNote struct {
	// frame has no row and no table entry: the causes are written with it.
	frame  signals.Frame
	causes []signals.Cause
	// size is the bytes of the frame that says them, or more.
	size int
}

// noteCut takes what a frame says was cut.
func (q *Queue) noteCut(frame *signals.Frame) (*cutNote, error) {
	note := &cutNote{frame: selectedFrame(frame, nil), causes: slices.Clone(frame.Meta.Truncated.Causes), size: 0}
	note.frame.Meta.Subjects, note.frame.Meta.Sources = nil, nil
	n, err := q.frameLen(&note.frame)
	note.size = n + causeBytes
	return note, err
}

// with is what both notes say.
func (n *cutNote) with(more *cutNote) *cutNote {
	if n == nil {
		return more
	}
	if more == nil {
		return n
	}
	return &cutNote{frame: more.frame, causes: signals.Cut(append(slices.Clone(n.causes), more.causes...)...).Causes, size: max(n.size, more.size)}
}

// tableParts writes the table entries of a frame as frames with no row, one or, past what one payload holds, several.
func (q *Queue) tableParts(frame *signals.Frame) ([]part, error) {
	meta := &frame.Meta
	if len(meta.Subjects) == 0 && len(meta.Sources) == 0 {
		return nil, nil
	}
	bare := selectedFrame(frame, nil)
	bare.Meta.Truncated = signals.Cut() // What was cut is kept apart.
	return q.appendTables(nil, bare, meta.Subjects, meta.Sources)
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
		return append(parts, part{json: json, rows: 0, entries: entries, counts: nil, events: nil}), nil
	}
	half := entries / halves
	first := min(half, len(subjects))
	if parts, err = q.appendTables(parts, bare, subjects[:first], sources[:half-first]); err != nil {
		return nil, err
	}
	return q.appendTables(parts, bare, subjects[first:], sources[half-first:])
}

// lineParts writes the lines of a frame, without its table entries and what was cut, in as many parts as payloads of lines take them.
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
		rows := make([]int, end-start)
		for i := range rows {
			rows[i] = start + i
		}
		piece = selectedFrame(lines, rows)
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
	return append(parts, part{json: json, rows: end - start, entries: 0, counts: countSources(piece.Fields[logSource].Refs), events: nil}), nil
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

// selectedFrame is a logs or events frame of the rows, in their order, with what the whole says of itself. It owns its columns.
func selectedFrame(frame *signals.Frame, rows []int) signals.Frame {
	out := *frame
	out.Rows = len(rows)
	out.Fields = slices.Clone(frame.Fields)
	for i := range out.Fields {
		f := &out.Fields[i]
		f.Valid = selectedBits(f.Valid, rows)
		f.Bits = selectedBits(f.Bits, rows)
		f.Times = selected(f.Times, rows)
		f.Numbers = selected(f.Numbers, rows)
		f.Ints = selected(f.Ints, rows)
		f.Codes = selected(f.Codes, rows)
		f.Refs = selected(f.Refs, rows)
		if len(f.Offsets) > 0 {
			offsets, size := make([]uint32, len(rows)+1), 0
			for _, row := range rows {
				size += int(f.Offsets[row+1] - f.Offsets[row])
			}
			blob := make([]byte, 0, size)
			for j, row := range rows {
				blob = append(blob, f.Bytes(row)...)
				offsets[j+1] = uint32(len(blob)) //nolint:gosec // A part of a blob whose offsets are uint32.
			}
			f.Offsets, f.Blob = offsets, blob
		}
	}
	return out
}

// selected is the elements of the rows of a column, and nil for a field that has no such column.
func selected[E any](column []E, rows []int) []E {
	if len(column) == 0 {
		return nil
	}
	out := make([]E, len(rows))
	for i, row := range rows {
		out[i] = column[row]
	}
	return out
}

// selectedBits is the bits of the rows of a bit set, and nil for none.
func selectedBits(bits []byte, rows []int) []byte {
	if bits == nil {
		return nil
	}
	const perByte = 8
	out := make([]byte, (len(rows)+perByte-1)/perByte)
	for i, at := range rows {
		if bits[at/perByte]&(1<<(at%perByte)) != 0 {
			out[i/perByte] |= 1 << (i % perByte)
		}
	}
	return out
}

// batchLocked adds a part of a logs frame to the payload being built. One that would take it past its bounds starts the next.
func (q *Queue) batchLocked(next *item) {
	if b := q.batch; b != nil && (b.rows+next.rows > q.limits.BatchRows || !b.takes(next, q.limits.BatchBytes)) {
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
	for i := range after.parts {
		if held := after.parts[i].events; held != nil {
			held.owner = it
		}
	}
	it.parts = append(it.parts, after.parts...)
	it.cut = it.cut.with(after.cut)
	it.rows, it.size = it.rows+after.rows, it.size+after.size
	it.entries, it.tableBytes, it.keys = it.entries+after.entries, it.tableBytes+after.tableBytes, it.keys+after.keys
	for n, count := range after.dropped {
		if it.dropped == nil {
			it.dropped = make(map[uint32]int, len(after.dropped))
		}
		it.dropped[n] += count
	}
}

// count adds the rows of the part to the counts, by the source of a line or the subject of an event.
func (p *part) count(counts map[uint32]int) {
	for _, c := range p.counts {
		counts[c.source] += c.rows
	}
	if p.events != nil {
		for n, rows := range p.events.subjects {
			counts[n] += rows
		}
	}
}

// empty drops the rows of an item of rows and counts them. Its frames of table entries and what was cut stay.
func (it *item) empty() {
	if it.dropped == nil {
		it.dropped = make(map[uint32]int)
	}
	for i := range it.parts {
		it.parts[i].count(it.dropped)
	}
	// What stays takes only its own room.
	it.parts = append([]part(nil), slices.DeleteFunc(it.parts, func(p part) bool { return p.rows > 0 || p.events != nil })...)
	it.rows, it.size, it.keys = 0, 0, 0
}

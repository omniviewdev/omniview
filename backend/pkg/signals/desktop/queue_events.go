package desktop

import (
	"slices"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Events are not written when they are given, unlike lines, since of the events that wait between two reports there is one version of each id: a frame waits as it came,
// and the rows that a later frame replaces are left out of it when it is written. The rows of two frames are never made one, so that what is written is always a frame that
// the SDK took or a part of its rows, which it can write again in no more bytes. Frames that wait go into one payload while their bytes allow.

// The places of the columns of an events frame.
const (
	eventTime = iota
	eventLast
	eventSeverity
	eventReason
	eventMessage
	eventSubject
	eventCount
	eventID
	eventOrigin
)

// eventRowBytes is what a row of an events frame takes on the wire beside its texts, at the least, so that leaving it out takes no less: a comma in each column of texts and
// of times, and a digit and a comma in those of its severity, subject and count.
const eventRowBytes = 12

// identified says whether every event of a frame has an id that reaches a window as it is. Ids that are not UTF-8 would be written with the same replacement and be one
// there, and the SDK takes them, so the queue refuses their frame.
func identified(frame *signals.Frame) bool {
	if frame.Meta.Kind != signals.KindEvents || frame.Rows == 0 || len(frame.Fields) <= eventID {
		return true
	}
	ids := &frame.Fields[eventID]
	for i := range frame.Rows {
		if !utf8.Valid(ids.Bytes(i)) {
			return false
		}
	}
	return true
}

// eventRows is an events frame that waits.
type eventRows struct {
	// owner is the payload that holds it.
	owner *item
	// frame is the frame as it came, without its table entries and what was cut, or the rows of it that were left when most were replaced.
	frame signals.Frame
	// ids, bytes and dead are of each row of frame: its id, the bytes that it takes on the wire at the least, and whether a newer version has taken its place. rows is those
	// that have not.
	ids   []string
	bytes []int
	dead  []bool
	rows  int
	// subjects counts the rows that are not dead by their subject.
	subjects map[uint32]int
	// measured is the bytes of frame on the wire when it was written to know them, or more, and what the payload is charged for it: all of it stays reachable until the dead
	// rows are copied out. deadBytes is the bytes of those rows.
	measured, deadBytes int
	// wide says that two times of the frame are further apart than a window holds as one step, so that leaving a row out could make a frame that cannot be written. All of
	// its rows are sent, and the window takes the newer version that follows.
	wide bool
}

// eventAt is where the version of an event that waits stands.
type eventAt struct {
	rows *eventRows
	row  int
}

// eventsItem takes the rows of an events frame, whose table entries and what was cut are kept apart, and writes it once to know what it costs.
func (q *Queue) eventsItem(frame *signals.Frame) (*item, error) {
	held := &eventRows{
		owner: nil, frame: *frame, ids: make([]string, frame.Rows), bytes: make([]int, frame.Rows), dead: make([]bool, frame.Rows), subjects: make(map[uint32]int),
		measured: 0, deadBytes: 0, wide: wide(&frame.Fields[eventTime]) || wide(&frame.Fields[eventLast]), rows: frame.Rows,
	}
	held.frame.Meta.Subjects, held.frame.Meta.Sources, held.frame.Meta.Truncated = nil, nil, signals.Cut()
	fields := frame.Fields
	for i := range frame.Rows {
		held.ids[i] = string(fields[eventID].Bytes(i))
		held.bytes[i] = eventRowBytes + textLen(held.ids[i]) + textLen(fields[eventReason].Bytes(i)) + textLen(fields[eventMessage].Bytes(i)) +
			textLen(fields[eventOrigin].Bytes(i))
		held.subjects[fields[eventSubject].Refs[i]]++
	}
	measured, err := q.frameLen(&held.frame)
	if err != nil {
		return nil, err
	}
	held.measured = measured
	it := newItem(itemRows)
	it.parts = []part{{json: nil, rows: 0, entries: 0, counts: nil, events: held}}
	it.rows, it.size, it.keys = frame.Rows, measured, len(held.subjects)
	return it, nil
}

// wide says whether two values of a time column are further apart than a window holds.
func wide(column *signals.Field) bool {
	var low, high int64
	seen := false
	for i, t := range column.Times {
		if column.IsNull(i) {
			continue
		}
		if !seen {
			low, high, seen = t, t, true
		}
		low, high = min(low, t), max(high, t)
	}
	return high-low > signals.MaxSafeInt
}

// eventsLocked adds the events of a frame: into the payload that waits last while it has room, and else as a payload of its own.
func (q *Queue) eventsLocked(next *item) {
	held := next.parts[len(next.parts)-1].events
	q.supersedeLocked(held)
	if n := len(q.items); n > 0 && q.items[n-1].takes(next, q.limits.MergedBytes) {
		target := q.items[n-1]
		q.countLocked(target, -1)
		target.join(next)
		q.countLocked(target, 1)
	} else {
		q.pushLocked(next)
	}
	q.indexLocked(held)
}

// takes says whether what next holds goes into the payload of the item with it.
func (it *item) takes(next *item, bytes int) bool {
	return it.kind == itemRows && it.charge()+next.charge()-envelopeBytes <= bytes
}

// indexLocked notes where the events of the rows stand, for a later version of one to find it.
func (q *Queue) indexLocked(held *eventRows) {
	if held.wide {
		return
	}
	if q.latest == nil {
		q.latest = make(map[string]eventAt, len(held.ids))
	}
	for row, id := range held.ids {
		if !held.dead[row] {
			q.latest[id] = eventAt{rows: held, row: row}
		}
	}
}

// forgetLocked takes the events of an item out of where later versions look.
func (q *Queue) forgetLocked(it *item) {
	for i := range it.parts {
		if held := it.parts[i].events; held != nil {
			for row, id := range held.ids {
				if at, ok := q.latest[id]; ok && at.rows == held && at.row == row {
					delete(q.latest, id)
				}
			}
		}
	}
}

// supersedeLocked takes out of the payloads that wait since the last report the events that the frame brings a newer version of.
func (q *Queue) supersedeLocked(next *eventRows) {
	spent := false
	for _, id := range next.ids {
		if at, ok := q.latest[id]; ok {
			spent = q.killLocked(at) || spent
		}
	}
	if !spent {
		return
	}
	// The frames that have no row left go, and then the payloads that have nothing left to say.
	for i := len(q.items) - 1; i >= 0 && !q.items[i].report(); i-- {
		it := q.items[i]
		q.countLocked(it, -1)
		it.parts = slices.DeleteFunc(it.parts, func(p part) bool { return p.events != nil && p.events.rows == 0 })
		q.countLocked(it, 1)
		switch {
		case !it.bare():
		case len(it.parts) == 0 && len(it.dropped) == 0 && it.cut == nil:
			q.removeLocked(i)
		default:
			q.joinLocked(i + 1)
			q.joinLocked(i)
		}
	}
}

// killLocked takes one waiting version of an event out of its payload, and says whether that left its frame without a row. Its bytes are charged while they are reachable: until
// the frame goes, or is copied once its dead rows are more than half of it.
func (q *Queue) killLocked(at eventAt) bool {
	held, row := at.rows, at.row
	it := held.owner
	q.countLocked(it, -1)
	held.dead[row] = true
	held.deadBytes += held.bytes[row]
	held.rows--
	it.rows--
	subject := held.frame.Fields[eventSubject].Refs[row]
	if held.subjects[subject]--; held.subjects[subject] == 0 {
		delete(held.subjects, subject)
		it.keys--
	}
	delete(q.latest, held.ids[row])
	switch {
	case held.rows == 0:
		it.size -= held.measured
	case held.deadBytes*halves > held.measured:
		q.compactLocked(held)
	}
	q.countLocked(it, 1)
	return held.rows == 0
}

// compactLocked makes the rows that are left of a frame ones of their own, so that the dead ones take no room and are no longer charged.
func (q *Queue) compactLocked(held *eventRows) {
	keep := held.live()
	ids, sizes := make([]string, len(keep)), make([]int, len(keep))
	for i, row := range keep {
		ids[i], sizes[i] = held.ids[row], held.bytes[row]
	}
	held.frame = selectedFrame(&held.frame, keep)
	held.ids, held.bytes, held.dead = ids, sizes, make([]bool, len(keep))
	held.owner.size -= held.deadBytes
	held.measured, held.deadBytes = held.measured-held.deadBytes, 0
	q.indexLocked(held)
}

// live is the rows that are not dead.
func (held *eventRows) live() []int {
	rows := make([]int, 0, held.rows)
	for row, dead := range held.dead {
		if !dead {
			rows = append(rows, row)
		}
	}
	return rows
}

// toSend is the frame of the rows that are sent.
func (held *eventRows) toSend() signals.Frame {
	if held.rows == len(held.ids) {
		return held.frame
	}
	return selectedFrame(&held.frame, held.live())
}

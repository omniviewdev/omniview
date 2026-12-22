package desktop

import (
	"cmp"
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Events are not batched by time. While one payload of them waits, what follows it goes into it, as one version of each id.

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

// mergedEvents is the events of several frames that wait: the newest version of each id, and the table entries of all of them.
type mergedEvents struct {
	emptiedRows

	// at is where each id stands in events.
	at     map[string]int
	events []signals.Event
	// bytes is what the events cost against the bounds on bytes.
	bytes int
}

// eventsLocked adds an events frame: into the payload of events that waits last, or as a payload of its own, which goes as it came.
func (q *Queue) eventsLocked(next *item) {
	next.bytes = next.frames[0].Size() + rowOverhead*next.rows
	if n := len(q.items); n > 0 && next.rows > 0 && q.items[n-1].takesEvents(next) {
		last := q.items[n-1]
		q.countLocked(last, -1)
		last.mergeEvents(next, q.limits.MergedRows, q.limits.MergedBytes)
		q.countLocked(last, 1)
		return
	}
	q.pushLocked(next)
}

// takesEvents says whether the events of next can be made one with the item: it holds events, and its table stays within what one frame brings.
func (it *item) takesEvents(next *item) bool {
	if it.kind != itemRows || it.rows == 0 {
		return false
	}
	var held int
	switch {
	case it.merged != nil:
		held = len(it.merged.subjects)
	case it.frames[0].Meta.Kind == signals.KindEvents:
		held = len(it.frames[0].Meta.Subjects)
	default:
		return false
	}
	// The events and the entries of the merged frame stay within the caps of one frame, so that the builder leaves nothing out of it.
	return held+len(next.frames[0].Meta.Subjects) <= signals.MaxTableEntries && it.tableBytes+next.tableBytes <= maxMergedTableBytes
}

// mergeEvents takes the events of next into the item, and drops the oldest, counted by subject, when they are past what a frame holds.
func (it *item) mergeEvents(next *item, rows, bytes int) {
	if it.merged == nil {
		it.merged = &mergedEvents{emptiedRows: noRows(), at: make(map[string]int), events: nil, bytes: 0}
		it.merged.add(&it.frames[0])
		it.frames = nil
	}
	m := it.merged
	m.add(&next.frames[0])
	it.entries, it.tableBytes = it.entries+next.entries, it.tableBytes+next.tableBytes
	for _, gone := range m.trim(rows, bytes) {
		if it.dropped == nil {
			it.dropped = make(map[uint32]int)
		}
		it.dropped[gone.Subject]++
	}
	it.rows, it.bytes = len(m.events), it.tableBytes+m.bytes
}

// add takes in the events of a frame, which it copies: the frame is not changed.
func (m *mergedEvents) add(frame *signals.Frame) {
	m.describe(&frame.Meta)
	fields, scale := frame.Fields, severity.All()
	for i := range frame.Rows {
		event := signals.Event{
			Time: fields[eventTime].TimeAt(i), Reason: string(fields[eventReason].Bytes(i)), Message: string(fields[eventMessage].Bytes(i)),
			Subject: fields[eventSubject].Refs[i], ID: string(fields[eventID].Bytes(i)), Origin: string(fields[eventOrigin].Bytes(i)),
			Last: 0, Severity: "", Count: 0,
		}
		if code := int(fields[eventSeverity].Codes[i]); code > 0 && code <= len(scale) {
			event.Severity = scale[code-1]
		}
		if !fields[eventLast].IsNull(i) {
			event.Last = fields[eventLast].TimeAt(i)
		}
		if !fields[eventCount].IsNull(i) {
			event.Count = fields[eventCount].Ints[i]
		}
		if at, again := m.at[event.ID]; again {
			m.bytes -= eventBytes(&m.events[at])
			m.events[at] = event
		} else {
			m.at[event.ID] = len(m.events)
			m.events = append(m.events, event)
		}
		m.bytes += eventBytes(&event)
	}
}

func eventBytes(e *signals.Event) int {
	return rowOverhead + len(e.ID) + len(e.Reason) + len(e.Message) + len(e.Origin)
}

// happened is the time that an event is ordered by: when it last happened.
func happened(e *signals.Event) int64 {
	if e.Last != 0 {
		return e.Last
	}
	return e.Time
}

// trim drops the oldest events once there are more than rows of them, or more than bytes of them, and returns what it dropped. It leaves a quarter of the room free, so that
// it does not sort again at every frame.
func (m *mergedEvents) trim(rows, bytes int) []signals.Event {
	if len(m.events) <= rows && m.bytes <= bytes {
		return nil
	}
	slices.SortStableFunc(m.events, func(a, b signals.Event) int { return cmp.Compare(happened(&b), happened(&a)) })
	const kept, of = 3, 4
	keep, size := 0, 0
	for keep < min(len(m.events), max(rows*kept/of, 1)) {
		next := eventBytes(&m.events[keep])
		if size+next > bytes*kept/of && keep > 0 {
			break
		}
		size += next
		keep++
	}
	gone := slices.Clone(m.events[keep:])
	clear(m.events[keep:])
	m.events, m.bytes = m.events[:keep], size
	clear(m.at)
	for i := range m.events {
		m.at[m.events[i].ID] = i
	}
	return gone
}

// frame makes the one frame of the events that wait, newest first.
func (m *mergedEvents) frame() (signals.Frame, error) {
	builder := signals.NewEvents(signals.EventsSpec{Source: m.source, Stream: atSeq(m.seq), Rows: len(m.events)})
	for i := range m.events {
		builder.Event(m.events[i])
	}
	frame, err := builder.Frame()
	if err != nil {
		return signals.Frame{}, err
	}
	// The entries are those that the frames brought, with their numbers: the builder would number them anew.
	frame.Meta.Subjects = m.subjects
	frame.Meta.Truncated = signals.Cut(append(frame.Meta.Truncated.Causes, m.causes...)...)
	return frame, nil
}

package desktop

import (
	"slices"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Events are not batched by time. While one payload of them waits, what follows it goes into it, and of the events that wait between two reports there is one version of
// each id.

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

// eventBytesBeyondText is what an event costs on the wire beyond its texts: its times, its numbers and what stands between them.
const eventBytesBeyondText = 80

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

// mergedEvents is the events of several frames that wait, one version of each id, and the table entries of all of them.
type mergedEvents struct {
	emptiedRows

	// at is where each id stands in events.
	at     map[string]int
	events []signals.Event
	// size is what the events cost against the bounds on bytes.
	size int
}

// eventsLocked adds an events frame: into the payload of events that waits last, or as a payload of its own, which goes as it came.
func (q *Queue) eventsLocked(next *item) {
	if next.rows == 0 {
		q.pushLocked(next)
		return
	}
	var target *item
	if n := len(q.items); n > 0 && q.items[n-1].takesEvents(next, &q.limits) {
		target = q.items[n-1]
	}
	q.supersedeLocked(&next.frames[0], target)
	if target == nil {
		q.pushLocked(next)
		return
	}
	q.countLocked(target, -1)
	target.mergeEvents(next)
	q.countLocked(target, 1)
}

// holdsEvents says whether the item has events that wait.
func (it *item) holdsEvents() bool {
	return it.kind == itemRows && it.rows > 0 && (it.merged != nil || it.frames[0].Meta.Kind == signals.KindEvents)
}

// takesEvents says whether the events of next can be made one with the item, so that the frame of both stays within its caps. It is asked before anything is copied.
func (it *item) takesEvents(next *item, limits *queueLimits) bool {
	if !it.holdsEvents() {
		return false
	}
	return it.rows+next.rows <= limits.MergedRows && it.size+next.size <= limits.MergedBytes &&
		it.tableBytes+next.tableBytes <= limits.MergedTableBytes && it.entries+next.entries <= signals.MaxTableEntries
}

// supersedeLocked takes out of the payloads that wait since the last report, other than target, the events that the frame brings a newer version of.
func (q *Queue) supersedeLocked(frame *signals.Frame, target *item) {
	var ids map[string]struct{}
	for i := len(q.items) - 1; i >= 0 && !q.items[i].report(); i-- {
		it := q.items[i]
		if it == target || !it.holdsEvents() {
			continue
		}
		if ids == nil {
			ids = make(map[string]struct{}, frame.Rows)
			for row := range frame.Rows {
				ids[string(frame.Fields[eventID].Bytes(row))] = struct{}{}
			}
		}
		if !it.holdsAny(ids) {
			continue
		}
		q.countLocked(it, -1)
		it.without(ids)
		q.countLocked(it, 1)
		q.joinLocked(i + 1)
		q.joinLocked(i)
	}
}

// holdsAny says whether the item has an event of one of the ids.
func (it *item) holdsAny(ids map[string]struct{}) bool {
	if m := it.merged; m != nil {
		return slices.ContainsFunc(m.events, func(e signals.Event) bool { _, ok := ids[e.ID]; return ok })
	}
	for row := range it.frames[0].Rows {
		if _, ok := ids[string(it.frames[0].Fields[eventID].Bytes(row))]; ok {
			return true
		}
	}
	return false
}

// without takes the events of the ids out of the item. One that is left with no event keeps its tables.
func (it *item) without(ids map[string]struct{}) {
	m := it.merge()
	kept := m.events[:0]
	clear(m.at)
	for i := range m.events {
		if _, gone := ids[m.events[i].ID]; gone {
			m.size -= eventBytes(&m.events[i])
			continue
		}
		m.at[m.events[i].ID] = len(kept)
		kept = append(kept, m.events[i])
	}
	clear(m.events[len(kept):])
	m.events = kept
	it.rows, it.size = len(kept), bareBytes+m.size
	it.compact()
}

// merge makes the events of an item ones that can be changed. They are copied: the frame is not.
func (it *item) merge() *mergedEvents {
	if it.merged == nil {
		it.merged = &mergedEvents{emptiedRows: noRows(), at: make(map[string]int), events: nil, size: 0}
		it.merged.add(&it.frames[0])
		it.frames = nil
	}
	return it.merged
}

// mergeEvents takes the events of next into the item.
func (it *item) mergeEvents(next *item) {
	m := it.merge()
	m.add(&next.frames[0])
	it.entries, it.tableBytes = it.entries+next.entries, it.tableBytes+next.tableBytes
	// The columns of the one frame cost what a frame with no row does.
	it.rows, it.size = len(m.events), bareBytes+m.size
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
			m.size -= eventBytes(&m.events[at])
			m.events[at] = event
		} else {
			m.at[event.ID] = len(m.events)
			m.events = append(m.events, event)
		}
		m.size += eventBytes(&event)
	}
}

// eventBytes is what an event costs on the wire, or more.
func eventBytes(e *signals.Event) int {
	return eventBytesBeyondText + textLen(e.ID) + textLen(e.Reason) + textLen(e.Message) + textLen(e.Origin)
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

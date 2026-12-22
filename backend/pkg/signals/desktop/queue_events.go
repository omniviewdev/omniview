package desktop

import (
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Events are not written when they are given, unlike lines: while one payload of them waits, what follows it goes into it, and of the events that wait between two reports
// there is one version of each id. So the rows that wait are kept as they came, or as events once two frames are made one, and are written when they are sent. Their table
// entries are written when given, as those of lines are.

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

const (
	// eventBytesBeyondText is what an event costs on the wire beyond its texts, or more: its times, its numbers and what stands between them.
	eventBytesBeyondText = 80
	// eventsFrameBytes is what the frame of events that were made one costs beyond its events, or more.
	eventsFrameBytes = 1 << 10
)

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

// heldEvents is the events of a payload that waits.
type heldEvents struct {
	// frame is the one frame that brought them, without its table entries, until they are made events.
	frame signals.Frame
	// at is where each id stands in list, and nil while frame holds them.
	at     map[string]int
	list   []signals.Event
	source signals.Source
	seq    uint64
	// estimate is what the events cost against the bounds on bytes: no less than on the wire.
	estimate int
}

// eventsItem takes the rows of an events frame, which has its table entries written apart, and writes it once to know what it costs.
func (q *Queue) eventsItem(frame *signals.Frame) (*item, error) {
	held := &heldEvents{frame: *frame, at: nil, list: nil, source: frame.Meta.Source, seq: 0, estimate: 0}
	held.frame.Meta.Subjects, held.frame.Meta.Sources, held.frame.Meta.Truncated = nil, nil, signals.Cut()
	if frame.Meta.Seq != nil {
		held.seq = *frame.Meta.Seq
	}
	for i := range frame.Rows {
		held.estimate += eventBytesBeyondText + textLen(frame.Fields[eventID].Bytes(i)) + textLen(frame.Fields[eventReason].Bytes(i)) +
			textLen(frame.Fields[eventMessage].Bytes(i)) + textLen(frame.Fields[eventOrigin].Bytes(i))
	}
	size, err := q.frameLen(&held.frame)
	if err != nil {
		return nil, err
	}
	it := newItem(itemRows)
	it.events, it.rows, it.size = held, frame.Rows, size
	subjects := slices.Clone(frame.Fields[eventSubject].Refs)
	slices.Sort(subjects)
	it.keys = len(slices.Compact(subjects))
	// Events that are replaced may leave the rest in several payloads, each of which may come to hold a count for each subject.
	it.envelopes = 1 + 2*held.estimate/q.limits.MergedBytes
	return it, nil
}

// eventsLocked adds the events of a frame: into the payload of events that waits last, or as a payload of its own, which goes as it came.
func (q *Queue) eventsLocked(next *item) {
	var target *item
	if n := len(q.items); n > 0 && q.items[n-1].takesEvents(next, &q.limits) {
		target = q.items[n-1]
	}
	q.supersedeLocked(&next.events.frame, target)
	if target == nil {
		q.pushLocked(next)
		return
	}
	q.countLocked(target, -1)
	target.mergeEvents(next)
	q.countLocked(target, 1)
}

// takesEvents says whether the events of next can be made one with the item, so that the frame of both stays within the caps of one. It is asked before anything is copied.
func (it *item) takesEvents(next *item, limits *queueLimits) bool {
	return it.events != nil && it.rows+next.rows <= limits.MergedRows &&
		it.events.estimate+next.events.estimate+it.tableBytes+next.tableBytes <= limits.MergedBytes
}

// supersedeLocked takes out of the payloads that wait since the last report, other than target, the events that the frame brings a newer version of.
func (q *Queue) supersedeLocked(frame *signals.Frame, target *item) {
	var ids map[string]struct{}
	for i := len(q.items) - 1; i >= 0 && !q.items[i].report(); i-- {
		it := q.items[i]
		if it == target || it.events == nil {
			continue
		}
		if ids == nil {
			ids = make(map[string]struct{}, frame.Rows)
			for row := range frame.Rows {
				ids[string(frame.Fields[eventID].Bytes(row))] = struct{}{}
			}
		}
		if !it.events.holdsAny(ids) {
			continue
		}
		q.countLocked(it, -1)
		rest := it.without(ids, &q.limits)
		q.items = slices.Insert(q.items, i+1, rest...)
		q.countLocked(it, 1)
		for _, other := range rest {
			q.countLocked(other, 1)
		}
		if it.bare() && len(it.parts) == 0 && len(it.dropped) == 0 {
			q.removeLocked(i) // Nothing is left to say.
			continue
		}
		q.joinLocked(i + 1)
		q.joinLocked(i)
	}
}

// holdsAny says whether there is an event of one of the ids.
func (h *heldEvents) holdsAny(ids map[string]struct{}) bool {
	if h.at != nil {
		return slices.ContainsFunc(h.list, func(e signals.Event) bool { _, ok := ids[e.ID]; return ok })
	}
	for row := range h.frame.Rows {
		if _, ok := ids[string(h.frame.Fields[eventID].Bytes(row))]; ok {
			return true
		}
	}
	return false
}

// without takes the events of the ids out of the item. What stays takes only its own room, and is returned in further items when it is more than one payload holds. An item that
// is left with no event keeps its tables and its counts.
func (it *item) without(ids map[string]struct{}, limits *queueLimits) []*item {
	h := it.events
	h.open()
	var chunks [][]signals.Event
	var survivors []signals.Event
	bytes := 0
	for i := range h.list {
		event := &h.list[i]
		if _, gone := ids[event.ID]; gone {
			continue
		}
		cost := eventBytes(event)
		if len(survivors) > 0 && (bytes+cost > limits.MergedBytes || len(survivors) >= limits.MergedRows) {
			chunks, survivors, bytes = append(chunks, slices.Clone(survivors)), survivors[:0], 0
		}
		survivors, bytes = append(survivors, *event), bytes+cost
	}
	if len(survivors) > 0 {
		chunks = append(chunks, slices.Clone(survivors))
	}
	if len(chunks) == 0 {
		it.events, it.rows, it.size, it.keys, it.envelopes = nil, 0, 0, 0, 1
		return nil
	}
	it.hold(chunks[0], h.source, h.seq)
	var rest []*item
	for _, chunk := range chunks[1:] {
		next := newItem(itemRows)
		next.hold(chunk, h.source, h.seq)
		rest = append(rest, next)
	}
	return rest
}

// hold makes the events of the list the rows of the item.
func (it *item) hold(list []signals.Event, source signals.Source, seq uint64) {
	var none signals.Frame
	h := &heldEvents{frame: none, at: make(map[string]int, len(list)), list: list, source: source, seq: seq, estimate: 0}
	subjects := make(map[uint32]struct{})
	for i := range list {
		h.at[list[i].ID] = i
		h.estimate += eventBytes(&list[i])
		subjects[list[i].Subject] = struct{}{}
	}
	it.events, it.rows, it.size, it.keys, it.envelopes = h, len(list), eventsFrameBytes+h.estimate, len(subjects), 1
}

// mergeEvents takes the events of next, and the frames of its table entries, into the item.
func (it *item) mergeEvents(next *item) {
	h := it.events
	h.open()
	h.add(&next.events.frame)
	h.seq = next.events.seq
	it.parts = append(it.parts, next.parts...)
	it.entries, it.tableBytes, it.keys = it.entries+next.entries, it.tableBytes+next.tableBytes, it.keys+next.keys
	it.rows, it.size, it.envelopes = len(h.list), eventsFrameBytes+h.estimate, 1
}

// open makes the events of the frame ones that can be changed. They are copied: the frame is not changed.
func (h *heldEvents) open() {
	if h.at != nil {
		return
	}
	frame := h.frame
	var none signals.Frame
	h.frame, h.at, h.list, h.estimate = none, make(map[string]int, frame.Rows), make([]signals.Event, 0, frame.Rows), 0
	h.add(&frame)
}

// add takes in the events of a frame, which it copies.
func (h *heldEvents) add(frame *signals.Frame) {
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
		if at, again := h.at[event.ID]; again {
			h.estimate -= eventBytes(&h.list[at])
			h.list[at] = event
		} else {
			h.at[event.ID] = len(h.list)
			h.list = append(h.list, event)
		}
		h.estimate += eventBytes(&event)
	}
}

// countSubjects adds the events to the counts, by their subjects.
func (h *heldEvents) countSubjects(counts map[uint32]int) {
	if h.at != nil {
		for i := range h.list {
			counts[h.list[i].Subject]++
		}
		return
	}
	for _, n := range h.frame.Fields[eventSubject].Refs {
		counts[n]++
	}
}

// eventBytes is what an event costs on the wire, or more.
func eventBytes(e *signals.Event) int {
	return eventBytesBeyondText + textLen(e.ID) + textLen(e.Reason) + textLen(e.Message) + textLen(e.Origin)
}

// wire is the frame of the events that wait: the one that brought them, or one made of them, newest first.
func (h *heldEvents) wire() (signals.Frame, error) {
	if h.at == nil {
		return h.frame, nil
	}
	builder := signals.NewEvents(signals.EventsSpec{Source: h.source, Stream: atSeq(h.seq), Rows: len(h.list)})
	for i := range h.list {
		builder.Event(h.list[i])
	}
	frame, err := builder.Frame()
	if err == nil && frame.Rows != len(h.list) {
		err = errors.New("signals: a frame of events that were made one does not hold them all")
	}
	return frame, err
}

// atSeq numbers a stream frame that brings no new table entry to a builder.
func atSeq(seq uint64) *signals.Stream {
	return &signals.Stream{Seq: seq, FirstSubject: 0, FirstSource: 0}
}

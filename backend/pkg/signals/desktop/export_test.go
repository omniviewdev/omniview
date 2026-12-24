package desktop

import (
	"fmt"
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// QueueLimits are the bounds of one queue, which a test makes small.
type QueueLimits = queueLimits

// BeforeEncoding makes the queue call f, under no lock, before it writes each payload. A test sets it before it gives the queue anything.
func (q *Queue) BeforeEncoding(f func()) { q.encoding = f }

// CountBytes is what one count of dropped rows is taken to cost.
const CountBytes = countBytes

// Emptied is how many payloads that wait have no row, and how many of those still hold events.
func (q *Queue) Emptied() (int, int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	bare, holding := 0, 0
	for _, it := range q.items {
		if it.bare() {
			bare++
			if slices.ContainsFunc(it.parts, func(p part) bool { return p.events != nil }) {
				holding++
			}
		}
	}
	return bare, holding
}

// HeldRows is how many rows wait, those of the payload being built included.
func (q *Queue) HeldRows() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	rows := 0
	for _, it := range q.items {
		rows += it.rows
	}
	if q.batch != nil {
		rows += q.batch.rows
	}
	return rows
}

// Prepare does what [Queue.Frame] does with a frame before the queue is held, which a benchmark times alone.
func (q *Queue) Prepare(frame *signals.Frame) error {
	_, err := q.prepare(frame)
	return err
}

// OnFrameEncoding makes the queue call f before it encodes a frame.
func (q *Queue) OnFrameEncoding(f func()) { q.encodingFrame = f }

// Unlocked says whether nothing holds the queue.
func (q *Queue) Unlocked() bool {
	if !q.mu.TryLock() {
		return false
	}
	q.mu.Unlock()
	return true
}

// HeldEventRoom is how many events wait in merged payloads, and how many their storage has room for.
func (q *Queue) HeldEventRoom() (int, int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	held, room := 0, 0
	for _, it := range q.items {
		for _, p := range it.parts {
			if p.events != nil {
				held, room = held+p.events.rows, room+cap(p.events.ids)
			}
		}
	}
	return held, room
}

// InflightBytes is what the queue counts for the payloads that were sent and are not acknowledged.
func (q *Queue) InflightBytes() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.inflightBytes
}

// HeldKept is what waits and is never dropped, the payload being built included.
func (q *Queue) HeldKept() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.batch != nil {
		return q.kept + q.batch.kept()
	}
	return q.kept
}

// recounted is the item as its parts give it, whatever it says of itself.
func recounted(it *item) item {
	out := *it
	if it.kind != itemRows {
		return out
	}
	out.rows, out.size, out.tableBytes, out.entries, out.keys = 0, 0, 0, 0, 0
	for _, p := range it.parts {
		out.entries += p.entries
		switch {
		case p.events != nil:
			held, subjects := p.events, map[uint32]bool{}
			out.size += held.measured
			for row, dead := range held.dead {
				if dead {
					continue
				}
				out.rows++
				subjects[held.frame.Fields[eventSubject].Refs[row]] = true
			}
			out.keys += len(subjects)
		case p.rows > 0:
			out.rows, out.size, out.keys = out.rows+p.rows, out.size+len(p.json), out.keys+len(p.counts)
		default:
			out.tableBytes += len(p.json)
		}
	}
	return out
}

// Recount is what the counters of the queue say less than, or more than, what it holds, counted from the rows that it holds.
func (q *Queue) Recount() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	var want Queue
	for i, it := range q.items {
		counted := recounted(it)
		got := [...]int{it.rows, it.size, it.tableBytes, it.entries, it.keys}
		if held := [...]int{counted.rows, counted.size, counted.tableBytes, counted.entries, counted.keys}; got != held {
			return fmt.Sprintf("item %d says rows, size, tableBytes, entries, keys are %v and holds %v", i, got, held)
		}
		want.countLocked(&counted, 1)
	}
	for _, payload := range q.inflight {
		want.inflightBytes += payload.bytes
	}
	got := [...]int{q.data, q.dataBytes, q.reports, q.reportBytes, q.entries, q.kept, q.inflightBytes}
	counted := [...]int{want.data, want.dataBytes, want.reports, want.reportBytes, want.entries, want.kept, want.inflightBytes}
	if got != counted {
		return fmt.Sprintf("counters data, dataBytes, reports, reportBytes, entries, kept, inflightBytes are %v and hold %v", got, counted)
	}
	return ""
}

// Limits are the bounds of the queue. A test changes them before it gives the queue anything.
func (q *Queue) Limits() *QueueLimits { return &q.limits }

// HeldItems is how many payloads wait to be sent.
func (q *Queue) HeldItems() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// HeldEntries is how many table entries wait to be sent.
func (q *Queue) HeldEntries() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.entries
}

// HeldEventStorage is the bytes of the columns that the events frames that wait keep reachable, and the bytes that the payloads with rows are charged.
func (q *Queue) HeldEventStorage() (int, int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	reachable := 0
	for _, it := range q.items {
		for _, p := range it.parts {
			if p.events == nil {
				continue
			}
			for _, field := range p.events.frame.Fields {
				reachable += cap(field.Blob)
			}
		}
	}
	return reachable, q.dataBytes
}

// HeldFrames are the events frames that wait to be sent as they came.
func (q *Queue) HeldFrames() []signals.Frame {
	q.mu.Lock()
	defer q.mu.Unlock()
	var frames []signals.Frame
	for _, it := range q.items {
		for _, p := range it.parts {
			if p.events != nil && p.events.rows == len(p.events.ids) {
				frames = append(frames, p.events.frame)
			}
		}
	}
	return frames
}

// Unacknowledged is how many payloads were sent and are not acknowledged.
func (q *Queue) Unacknowledged() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.inflight)
}

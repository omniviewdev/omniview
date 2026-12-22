package desktop

import (
	"fmt"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// QueueLimits are the bounds of one queue, which a test makes small.
type QueueLimits = queueLimits

// BeforeEncoding makes the queue call f, under no lock, before it writes each payload. A test sets it before it gives the queue anything.
func (q *Queue) BeforeEncoding(f func()) { q.encoding = f }

// Emptied is how many payloads that wait have no row, and how many of those still hold events.
func (q *Queue) Emptied() (int, int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	bare, holding := 0, 0
	for _, it := range q.items {
		if it.bare() {
			bare++
			if it.events != nil {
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
		if it.events != nil && it.events.at != nil {
			held, room = held+len(it.events.list), room+cap(it.events.list)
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

// Recount is what the counters of the queue say less than, or more than, what it holds.
func (q *Queue) Recount() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	var want Queue
	for _, it := range q.items {
		want.countLocked(it, 1)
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

// HeldFrames are the events frames that wait to be sent as they came.
func (q *Queue) HeldFrames() []signals.Frame {
	q.mu.Lock()
	defer q.mu.Unlock()
	var frames []signals.Frame
	for _, it := range q.items {
		if it.events != nil && it.events.at == nil {
			frames = append(frames, it.events.frame)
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

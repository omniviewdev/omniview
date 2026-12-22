package desktop

import "github.com/omniviewdev/plugin-sdk/pkg/signals"

// QueueLimits are the bounds of one queue, which a test makes small.
type QueueLimits = queueLimits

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

// HeldFrames are the frames that wait to be sent as they came.
func (q *Queue) HeldFrames() []signals.Frame {
	q.mu.Lock()
	defer q.mu.Unlock()
	var frames []signals.Frame
	for _, it := range q.items {
		frames = append(frames, it.frames...)
	}
	if q.batch != nil {
		frames = append(frames, q.batch.frames...)
	}
	return frames
}

// Unacknowledged is how many payloads were sent and are not acknowledged.
func (q *Queue) Unacknowledged() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.inflight)
}

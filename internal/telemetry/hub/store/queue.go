package store

import (
	"context"
	"sync"

	"google.golang.org/protobuf/proto"
)

type record struct {
	signal Signal
	msg    proto.Message
}

var zeroRecord record //nolint:gochecknoglobals // The zero value clears a slot.

type pushResult int

const (
	pushOK pushResult = iota
	pushDropped
	pushClosed
)

// queue is a bounded drop-oldest ring of records with progress tracking for
// Flush.
type queue struct {
	mu        sync.Mutex
	buf       []record
	head, n   int
	closed    bool
	enqueued  uint64
	processed uint64 // written or dropped
	notify    chan struct{}
	progress  chan struct{} // closed and replaced whenever processed grows
}

func (q *queue) init(size int) {
	q.buf = make([]record, size)
	q.notify = make(chan struct{}, 1)
	q.progress = make(chan struct{})
}

func (q *queue) push(r record) pushResult {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return pushClosed
	}
	res := pushOK
	q.enqueued++
	if q.n == len(q.buf) {
		q.buf[q.head] = zeroRecord
		q.head = (q.head + 1) % len(q.buf)
		q.n--
		q.advanceLocked(1)
		res = pushDropped
	}
	q.buf[(q.head+q.n)%len(q.buf)] = r
	q.n++
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
	return res
}

func (q *queue) popAll() []record {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]record, q.n)
	for i := range out {
		idx := (q.head + i) % len(q.buf)
		out[i] = q.buf[idx]
		q.buf[idx] = zeroRecord
	}
	q.head, q.n = 0, 0
	return out
}

// dropAll empties the queue and returns how many records it held.
func (q *queue) dropAll() int {
	return len(q.popAllProcessed())
}

func (q *queue) popAllProcessed() []record {
	out := q.popAll()
	q.markProcessed(len(out))
	return out
}

func (q *queue) markProcessed(n int) {
	if n <= 0 {
		return
	}
	q.mu.Lock()
	q.advanceLocked(uint64(n))
	q.mu.Unlock()
}

func (q *queue) advanceLocked(n uint64) {
	q.processed += n
	close(q.progress)
	q.progress = make(chan struct{})
}

func (q *queue) enqueuedCount() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.enqueued
}

func (q *queue) waitProcessed(ctx context.Context, target uint64) error {
	for {
		q.mu.Lock()
		done := q.processed >= target
		ch := q.progress
		q.mu.Unlock()
		if done {
			return nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (q *queue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.n
}

func (q *queue) close() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
}

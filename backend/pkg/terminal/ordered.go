package terminal

import (
	"errors"
	"sync"
)

// errNoRoom says the queue holds as much input as it may: the operation was not taken in.
var errNoRoom = errors.New("the terminal's input queue is full")

// device is what a session's input is applied to: the master side of its pty.
type device interface {
	// Write sends bytes to the shell. It may block for as long as the shell does not read.
	Write(p []byte) (int, error)
	// Resize sets the size of the terminal.
	Resize(rows, cols uint16) error
}

type opKind int

const (
	opWrite opKind = iota
	opResize
)

// op is one input operation: what a caller asked for and the place its answer goes.
type op struct {
	data []byte
	rows uint16
	cols uint16
	kind opKind
	// applied, when set, is told how many bytes of a write the device took out of how many it was given, the moment the write returns
	// and before the operation is answered: the terminal counts the input of a writer by it (docs/ui-next/terminal-channel-protocol.md
	// section 5). A write the queue never made (it was closed first) is not told.
	applied func(took, given int)
	once    sync.Once
	// done receives the one answer; it has room for it, so answering never blocks.
	done chan error
}

func newOp(kind opKind) *op {
	return &op{data: nil, rows: 0, cols: 0, kind: kind, applied: nil, once: sync.Once{}, done: make(chan error, 1)}
}

// finish answers the caller, once: whoever ends the operation first decides the answer.
func (o *op) finish(err error) { o.once.Do(func() { o.done <- err }) }

// queueLimits are the bounds of one queue.
type queueLimits struct {
	ops   int
	bytes int
}

// inputQueue applies the writes and resizes of ONE session one at a time, in the order the queue took them in, and holds at most
// limits.ops operations (and limits.bytes bytes) that are not applied yet. Nothing about it is shared with another session: a
// device that does not read stalls this queue and no other. The order is the stream's: the frames of a stream arrive in the order
// the page sent them.
//
// Past a bound the queue has no room and says so (admitOrWait): the operation was not taken in, and the caller may wait for room.
// An operation that carries no bytes (a resize) is held only by the operations bound. The queue keeps its own copy of a write's
// bytes from the moment it takes the write in.
type inputQueue struct {
	dev   device
	limit queueLimits

	// ready holds released operations in the order they are applied. Its capacity is limits.ops and
	// no more than that many operations are ever pending, so sending to it never blocks.
	ready   chan *op
	quit    chan struct{}
	stopped chan struct{}

	mu      sync.Mutex
	err     error // set when the queue is closed: what every pending and later operation fails with
	pending int   // operations ready or running
	bytes   int   // their bytes
	running *op
	// changed is closed, and set to nil, when room in the queue may have grown or the queue is closed, for a caller that waits for
	// room (admitOrWait). It is made when one waits: an operation that finishes with nobody waiting allocates nothing.
	changed chan struct{}
}

func newInputQueue(dev device, limit queueLimits) *inputQueue {
	q := &inputQueue{
		dev: dev, limit: limit,
		ready: make(chan *op, limit.ops), quit: make(chan struct{}), stopped: make(chan struct{}),
		mu: sync.Mutex{}, err: nil, pending: 0, bytes: 0, running: nil, changed: nil,
	}
	go q.run()
	return q
}

// admitOrWait takes the operation in, or says why not. A queue with no room answers errNoRoom and the channel that is closed when room
// may have grown or the queue is closed: the caller waits on it and asks again.
//
//nolint:nilnil // An operation that was taken in has nothing to wait for and no error.
func (q *inputQueue) admitOrWait(o *op) (<-chan struct{}, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.err != nil {
		return nil, q.err
	}
	if q.full(o) {
		if q.changed == nil {
			q.changed = make(chan struct{})
		}
		return q.changed, errNoRoom
	}
	q.accept(o)
	return nil, nil
}

// full says the queue has no room for the operation: too many operations pending, or an input that does not fit the room that is
// left, so that the bytes pending never pass the bound. A queue that holds no bytes takes any input: it never waits for room it
// cannot have.
func (q *inputQueue) full(o *op) bool {
	return q.pending >= q.limit.ops || (len(o.data) > 0 && q.bytes > 0 && q.bytes+len(o.data) > q.limit.bytes)
}

// roomLocked tells whoever waits for room that it may have grown, or that the queue is closed. The caller holds q.mu.
func (q *inputQueue) roomLocked() {
	if q.changed != nil {
		close(q.changed)
		q.changed = nil
	}
}

// own gives the operation its own copy of the bytes of a write, once the queue has taken it in: the
// caller's slice is the caller's again when close answers the call, and the executor may still be
// reading it then.
func (o *op) own() {
	if len(o.data) > 0 {
		o.data = append([]byte(nil), o.data...)
	}
}

// accept puts an operation in line to be applied. The caller holds q.mu.
func (q *inputQueue) accept(o *op) {
	o.own()
	q.pending++
	q.bytes += len(o.data)
	q.ready <- o
}

// run is the queue's one executor: it applies the line's operations, one at a time.
func (q *inputQueue) run() {
	defer close(q.stopped)
	for {
		select {
		case <-q.quit:
			return
		case o := <-q.ready:
			q.mu.Lock()
			if q.err != nil {
				err := q.err
				q.mu.Unlock()
				o.finish(err)
				continue
			}
			q.running = o
			q.mu.Unlock()
			err := q.apply(o)
			q.mu.Lock()
			q.running = nil
			q.pending--
			q.bytes -= len(o.data)
			q.roomLocked()
			q.mu.Unlock()
			o.finish(err)
		}
	}
}

func (q *inputQueue) apply(o *op) error {
	switch o.kind {
	case opWrite:
		if len(o.data) == 0 {
			return nil
		}
		n, err := q.dev.Write(o.data)
		if o.applied != nil {
			o.applied(n, len(o.data))
		}
		return err
	case opResize:
		return q.dev.Resize(o.rows, o.cols)
	}
	return nil
}

// close ends the queue: every operation that is waiting or running is answered with cause at
// once, and so is every later one. It does not wait for the executor, which may be inside a write the
// device has not returned from; the executor ends when that write does.
//
// The answer to a write that ends the shell is therefore decided by who comes first: the executor, once the
// thread that wrote the line is scheduled again, or this close, which the end of the shell brings about: on a
// busy machine the shell can read its line, end, and close the queue before the thread that handed the line to the
// kernel has run again, and the call is answered with the cause although the bytes were delivered. No flag the
// executor sets can close that window, because it is the executor waiting for a CPU. A caller whose line ends the
// shell does not rely on the answer.
func (q *inputQueue) close(cause error) {
	q.mu.Lock()
	if q.err != nil {
		q.mu.Unlock()
		return
	}
	q.err = cause
	q.roomLocked()
	running := q.running
	q.mu.Unlock()
	close(q.quit)
	if running != nil {
		running.finish(cause)
	}
	for {
		select {
		case o := <-q.ready:
			o.finish(cause)
		default:
			return
		}
	}
}

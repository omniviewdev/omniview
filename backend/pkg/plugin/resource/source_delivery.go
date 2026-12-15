package resource

import (
	"errors"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// EventSourceViews is the one topic a window hears the events of its source views on. The events of every view the window holds come in it, as a batch, in the order the views made
// them; the runtime tells the views apart by their ids. The topic is a constant of the host's API: there is no topic for a view, so no view is named by an event and none needs a rule
// of its own at the audit gateway.
const EventSourceViews = "resource/source-views"

// HostSourceViewBatch is what a window is told of its views each time it is told: the events that its views made since it was last told, in the order they were made. One view's
// events are in the order that view made them, and no event is left out or put out of order: a reset, a resync, a denial, a failure and the end of a snapshot are in the batch as any
// other event is.
type HostSourceViewBatch struct {
	Events []HostSourceViewEvent `json:"events"`
}

const (
	// sourceBatchInterval is the least time between the start of one batch of a window and the start of the next. A window that has been quiet for that long is told at once.
	sourceBatchInterval = 100 * time.Millisecond
	// sourceBatchBytes bounds what one batch carries, in the bytes that its events are estimated to take as JSON. An event is never split, so one that is larger goes alone.
	sourceBatchBytes = 4 << 20
	// sourcePendingBytes bounds what a window holds to tell: a view that would take it past that waits until a batch has gone, and its own queue, which is bounded as it was, holds
	// what it makes meanwhile.
	sourcePendingBytes = 2 * sourceBatchBytes
	// sourceControlBytes is what an event that carries no rows is taken to weigh.
	sourceControlBytes = 512
	// sourceRecordEnvelopeBytes is what the envelope of a record is taken to weigh besides its body (the V0 baseline for a pod: 879).
	sourceRecordEnvelopeBytes = 1024
)

// ViewWindows says which window serves an owner, as it is at the moment of asking: the realm of the windows is one. The host tells a window the events of its views through the
// window that this names then, and never through a window that was named when the view opened: a window that was replaced or retired is not the one it was, and a page of a browser
// whose socket is not registered is no other window.
type ViewWindows interface {
	WindowOf(owner string) (application.Window, error)
}

// sourceDelivery tells each window the events of its views. A view makes its events on its own worker, and gives each to the delivery of its owner: the window. The delivery
// keeps them in the order it was given them and tells the window in batches, at most one batch in an interval, and never two at once, so that a batch that is slow to leave is
// never overtaken by the next. It holds no timer while a window has nothing to be told.
//
// ORDER. A window's batches are taken in the order its emit lock is taken, and a batch is taken after the lock is held, so that what is told first was made first. The window's own lock
// guards what is pending and is never held across the call that tells the window.
//
// LOCKS. sourceDelivery.mu, then windowQueue.mu, and windowQueue.emit before windowQueue.mu. No lock of a session or of the coordinator is held when the delivery is called, and
// the delivery takes none except to ask the coordinator which views an owner holds (resync), under none of its own.
type sourceDelivery struct {
	interval  time.Duration
	now       func() time.Time
	afterFunc func(time.Duration, func()) func() bool
	// resync asks the views of an owner to be built again: the window was not told what they made while it could not be reached.
	resync func(owner string)

	mu      sync.Mutex
	windows ViewWindows
	queues  map[string]*windowQueue
}

func newSourceDelivery(resync func(owner string)) *sourceDelivery {
	return &sourceDelivery{
		interval: sourceBatchInterval, now: time.Now, afterFunc: realAfterFunc, resync: resync,
		mu: sync.Mutex{}, windows: nil, queues: make(map[string]*windowQueue),
	}
}

// realAfterFunc is time.AfterFunc, with the way to stop it.
func realAfterFunc(wait time.Duration, call func()) func() bool {
	return time.AfterFunc(wait, call).Stop
}

// SetViewWindows installs the windows that the events of the source views are told to. Native composition only.
func (c *controller) SetViewWindows(windows ViewWindows) {
	c.sources.delivery.setWindows(windows)
}

// resyncOwner asks every view of the owner to be built again: the window was not told what they made while it could not be reached.
func (sc *sourceCoordinator) resyncOwner(owner string) {
	sc.mu.Lock()
	var views []*sourceView
	for _, v := range sc.views {
		if v.owner == owner {
			views = append(views, v)
		}
	}
	sc.mu.Unlock()
	for _, v := range views {
		v.resyncLater()
	}
}

// setWindows says where the windows are found.
func (d *sourceDelivery) setWindows(windows ViewWindows) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.windows = windows
}

// resolve names the window that serves the owner now. With no windows to ask, no owner has one.
func (d *sourceDelivery) resolve(owner string) (application.Window, error) {
	d.mu.Lock()
	windows := d.windows
	d.mu.Unlock()
	if windows == nil {
		return nil, invocation.ErrWindowUnavailable
	}
	return windows.WindowOf(owner)
}

// queueOf is the delivery of the owner, made when the owner is first given an event.
func (d *sourceDelivery) queueOf(owner string) *windowQueue {
	d.mu.Lock()
	defer d.mu.Unlock()
	q := d.queues[owner]
	if q == nil {
		q = &windowQueue{d: d, owner: owner, emit: sync.Mutex{}, mu: sync.Mutex{}, space: nil, pending: nil, bytes: 0, last: time.Time{}, armed: false, timer: nil, dead: false, lost: false}
		q.space = sync.NewCond(&q.mu)
		d.queues[owner] = q
	}
	return q
}

// add gives the delivery of the owner one event of one of its views, which weighs bytes, and a function that gives back what the event holds (the view's transient charge) once the
// event has been told or let go. It waits while the window holds as much as it may to tell. It lets the event go, and calls done, for a window that is retired.
func (d *sourceDelivery) add(owner string, event HostSourceViewEvent, bytes int, done func()) {
	q := d.queueOf(owner)
	q.mu.Lock()
	for !q.dead && q.bytes > 0 && q.bytes+bytes > sourcePendingBytes {
		q.space.Wait()
	}
	if q.dead {
		q.mu.Unlock()
		done()
		return
	}
	q.pending = append(q.pending, pendingViewEvent{event: event, bytes: bytes, done: done})
	q.bytes += bytes
	tell := q.armLocked()
	q.mu.Unlock()
	if tell {
		q.flush()
	}
}

// retire lets go of the delivery of an owner that was retired, with what it holds to tell: the window is gone, and so are its views.
func (d *sourceDelivery) retire(owner string) {
	d.mu.Lock()
	q := d.queues[owner]
	delete(d.queues, owner)
	d.mu.Unlock()
	if q != nil {
		q.kill()
	}
}

// forget lets go of a delivery whose window is gone.
func (d *sourceDelivery) forget(q *windowQueue) {
	d.mu.Lock()
	if d.queues[q.owner] == q {
		delete(d.queues, q.owner)
	}
	d.mu.Unlock()
	q.kill()
}

// timers is how many windows have a batch to be told when its timer runs out: none for a host whose windows have nothing to be told.
func (d *sourceDelivery) timers() int {
	d.mu.Lock()
	queues := make([]*windowQueue, 0, len(d.queues))
	for _, q := range d.queues {
		queues = append(queues, q)
	}
	d.mu.Unlock()
	timers := 0
	for _, q := range queues {
		q.mu.Lock()
		if q.timer != nil {
			timers++
		}
		q.mu.Unlock()
	}
	return timers
}

// pendingViewEvent is an event of a view that its window has not been told.
type pendingViewEvent struct {
	event HostSourceViewEvent
	// bytes is what the event is estimated to take as JSON.
	bytes int
	// done gives back what the event holds. It is called once, when the event has been told or let go, and never under a lock of the queue.
	done func()
}

// windowQueue is the delivery of one window: the events of its views that it has not been told.
type windowQueue struct {
	d     *sourceDelivery
	owner string
	// emit orders the batches: it is held from before a batch is taken until it has been told.
	emit sync.Mutex
	mu   sync.Mutex
	// space wakes the views that wait for room.
	space   *sync.Cond
	pending []pendingViewEvent
	bytes   int
	// last is when the last batch began.
	last time.Time
	// armed says that a batch is due: its timer is set, or the view that found the window quiet is telling it.
	armed bool
	// timer stops the timer of the batch that is due, and is nil when there is none.
	timer func() bool
	// dead says that the window is gone: nothing is kept for it.
	dead bool
	// lost says that a batch was let go because the window could not be reached, and its views were not built again since.
	lost bool
}

// armLocked sees to it that a batch is told for what is pending: now, when the window has been quiet for an interval, and else when the interval is over. It reports whether the caller
// is to tell it. The caller holds mu.
func (q *windowQueue) armLocked() bool {
	if q.armed {
		return false
	}
	q.armed = true
	now := q.d.now()
	wait := q.d.interval - now.Sub(q.last)
	if wait <= 0 {
		q.last = now
		return true
	}
	q.timer = q.d.afterFunc(wait, q.due)
	return false
}

// due is the end of the interval a batch waited for.
func (q *windowQueue) due() {
	q.mu.Lock()
	q.timer = nil
	q.last = q.d.now()
	q.mu.Unlock()
	q.flush()
}

// kill lets go of what the window holds to tell, and of its timer, and wakes the views that wait for room.
func (q *windowQueue) kill() {
	q.mu.Lock()
	q.dead, q.armed = true, false
	stop := q.timer
	q.timer = nil
	dropped := q.pending
	q.pending, q.bytes = nil, 0
	q.space.Broadcast()
	q.mu.Unlock()
	if stop != nil {
		stop()
	}
	for _, event := range dropped {
		event.done()
	}
}

// takeLocked takes the events of the next batch off what is pending: as many, in the order they were given, as fit in sourceBatchBytes, and at least one. The caller holds mu.
func (q *windowQueue) takeLocked() []pendingViewEvent {
	n, bytes := 0, 0
	for n < len(q.pending) {
		weight := q.pending[n].bytes
		if n > 0 && bytes+weight > sourceBatchBytes {
			break
		}
		bytes += weight
		n++
	}
	batch := make([]pendingViewEvent, n)
	copy(batch, q.pending[:n])
	clear(q.pending[:n])
	q.pending = q.pending[n:]
	if len(q.pending) == 0 {
		q.pending = nil
	}
	q.bytes -= bytes
	q.space.Broadcast()
	return batch
}

// flush tells the window what is pending, a batch at a time. It holds the emit lock for as long as it takes batches, so that the next flush takes its batch after this one is told.
func (q *windowQueue) flush() {
	q.emit.Lock()
	defer q.emit.Unlock()
	for {
		q.mu.Lock()
		if q.dead || len(q.pending) == 0 {
			q.armed = false
			q.mu.Unlock()
			return
		}
		q.last = q.d.now()
		batch := q.takeLocked()
		again := false
		switch {
		case len(q.pending) == 0:
			q.armed = false
		case q.d.interval > 0:
			q.timer = q.d.afterFunc(q.d.interval, q.due)
		default:
			again = true
		}
		q.mu.Unlock()
		q.tell(batch)
		if !again {
			return
		}
	}
}

// tell sends a batch to the window that serves the owner now, and gives back what its events hold.
//
// A window that is gone is let go of with what it holds. A page whose events socket is not registered is told nothing, and nothing is told in its place: the batch is let go, and the
// page is marked. When the page can be reached again, what it is then sent is let go too, and its views are built again, which tells it a reset and every row that its views hold.
func (q *windowQueue) tell(batch []pendingViewEvent) {
	window, err := q.d.resolve(q.owner)
	q.mu.Lock()
	lost := q.lost
	switch {
	case err == nil:
		q.lost = false
	case errors.Is(err, invocation.ErrBrowserWindowPending):
		q.lost = true
	}
	q.mu.Unlock()
	switch {
	case err == nil && lost:
		q.d.resync(q.owner)
	case err == nil:
		events := make([]HostSourceViewEvent, len(batch))
		for i := range batch {
			events[i] = batch[i].event
		}
		emitTo(window, EventSourceViews, HostSourceViewBatch{Events: events})
	case errors.Is(err, invocation.ErrBrowserWindowPending):
	default:
		q.d.forget(q)
	}
	for i := range batch {
		batch[i].done()
	}
}

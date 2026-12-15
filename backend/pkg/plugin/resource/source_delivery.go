package resource

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// EventSourceViews is the one topic a window hears the events of its source views on. The events of every view the window holds come in it, as a batch, in the order the views made
// them; the runtime tells the views apart by their ids. The topic is a constant of the host's API: there is no topic for a view, so no view is named by an event and none needs a rule
// of its own at the audit gateway.
//
// A native window is told through its own, with the batch as its data, and nothing else hears it. A page of a browser cannot be addressed: what is emitted for a page reaches every page
// and every audit session. So a page is sent the topic with no data (a batch with no events) and nothing else: it says that events are held, and the page asks for its own by
// PullSourceViewEvents, which is its owner's call, answered with its owner's events (source_delivery.go).
const EventSourceViews = "resource/source-views"

// HostSourceViewBatch is what a window is told of its views each time it is told: the events that its views made since it was last told, in the order they were made. One view's
// events are in the order that view made them, and no event is left out or put out of order: a reset, a resync, a denial, a failure and the end of a snapshot are in the batch as any
// other event is. A batch with no events is what a page is sent to say that events are held for it, and what a page is answered when none is.
type HostSourceViewBatch struct {
	Events []HostSourceViewEvent `json:"events,omitempty"`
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
	// noticed is when the pages were last told that events are held for them, notice stops the timer of the notice that is due (nil when none is), and noticePage is the page it is sent
	// through. mu guards them.
	noticed    time.Time
	notice     func() bool
	noticePage application.Window
}

func newSourceDelivery(resync func(owner string)) *sourceDelivery {
	return &sourceDelivery{
		interval: sourceBatchInterval, now: time.Now, afterFunc: realAfterFunc, resync: resync,
		mu: sync.Mutex{}, windows: nil, queues: make(map[string]*windowQueue), noticed: time.Time{}, notice: nil, noticePage: nil,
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

// PullSourceViewEvents gives a page the events of its views that it was not sent. A page cannot be addressed, so what it is sent is a bare event on the topic of the views that says that
// events are held, and it asks for them here: as its own principal, and for its own views. It is given the events of its owner and of no other, in the order they were made, at most one
// batch at a time, and none when none is held.
//
//nolint:nonamedreturns // Deferred completion of the admitted request observes the returned error.
func (c *controller) PullSourceViewEvents(ctx context.Context) (_batch HostSourceViewBatch, retErr error) {
	//nolint:exhaustruct // The call names no target: it reads what the caller's own views made.
	ctx, admissionErr := c.admit(ctx, "resource.PullSourceViewEvents", invocation.Target{})
	if admissionErr != nil {
		return _batch, admissionErr
	}
	defer finishResource(ctx, &retErr)
	request, _ := invocation.FromContext(ctx)
	return HostSourceViewBatch{Events: c.sources.delivery.pull(request.Principal().Owner())}, nil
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
		q = &windowQueue{d: d, owner: owner, emit: sync.Mutex{}, mu: sync.Mutex{}, space: nil, pending: nil, outbox: nil, bytes: 0, last: time.Time{}, armed: false, timer: nil, dead: false, lost: false}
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

// pull gives the page of the owner the events that were held for it, in the order they were made: at most one batch, and none when it holds none. The events give back what they hold.
func (d *sourceDelivery) pull(owner string) []HostSourceViewEvent {
	d.mu.Lock()
	q := d.queues[owner]
	d.mu.Unlock()
	if q == nil {
		return nil
	}
	q.mu.Lock()
	n, bytes := batchOf(q.outbox)
	taken := make([]pendingViewEvent, n)
	copy(taken, q.outbox[:n])
	clear(q.outbox[:n])
	q.outbox = q.outbox[n:]
	if len(q.outbox) == 0 {
		q.outbox = nil
	}
	q.bytes -= bytes
	q.space.Broadcast()
	q.mu.Unlock()
	events := make([]HostSourceViewEvent, n)
	for i := range taken {
		events[i] = taken[i].event
		taken[i].done()
	}
	return events
}

// notify tells the pages that events are held for them, which they ask for: the one bare event of the topic, through the page, since a page cannot be told alone and what any page is
// sent every page hears, at most once in an interval whatever the number of pages and of events. It holds a timer only while one is due.
func (d *sourceDelivery) notify(page application.Window) {
	d.mu.Lock()
	d.noticePage = page
	if d.notice != nil {
		d.mu.Unlock()
		return
	}
	now := d.now()
	if wait := d.interval - now.Sub(d.noticed); wait > 0 {
		d.notice = d.afterFunc(wait, d.noticeDue)
		d.mu.Unlock()
		return
	}
	d.noticed = now
	d.mu.Unlock()
	emitTo(page, EventSourceViews, HostSourceViewBatch{Events: nil})
}

// noticeDue is the end of the interval that a notice waited for.
func (d *sourceDelivery) noticeDue() {
	d.mu.Lock()
	page := d.noticePage
	d.notice, d.noticePage = nil, nil
	d.noticed = d.now()
	d.mu.Unlock()
	if page != nil {
		emitTo(page, EventSourceViews, HostSourceViewBatch{Events: nil})
	}
}

// timers is how many timers are set that will tell a window or a page something when they run out: none for a host that has nothing to tell.
func (d *sourceDelivery) timers() int {
	d.mu.Lock()
	queues := make([]*windowQueue, 0, len(d.queues))
	for _, q := range d.queues {
		queues = append(queues, q)
	}
	timers := 0
	if d.notice != nil {
		timers++
	}
	d.mu.Unlock()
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
	// outbox is what was taken for a page and is held until the page asks for it: a page cannot be told what it is to hear, so it is told that there is something. The bound on what the
	// window holds counts it with pending.
	outbox []pendingViewEvent
	bytes  int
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
	dropped := slices.Concat(q.pending, q.outbox)
	q.pending, q.outbox, q.bytes = nil, nil, 0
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
	n, bytes := batchOf(q.pending)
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

// batchOf is how many of the first events of a list make the next batch, and what they weigh: as many as fit in sourceBatchBytes, and at least one.
func batchOf(list []pendingViewEvent) (int, int) {
	n, bytes := 0, 0
	for n < len(list) {
		weight := list[n].bytes
		if n > 0 && bytes+weight > sourceBatchBytes {
			break
		}
		bytes += weight
		n++
	}
	return n, bytes
}

// hold keeps a batch for the page that will ask for it, and says whether it did: a queue that was killed keeps nothing.
func (q *windowQueue) hold(batch []pendingViewEvent) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.dead {
		return false
	}
	for i := range batch {
		q.bytes += batch[i].bytes
	}
	q.outbox = append(q.outbox, batch...)
	return true
}

// dropHeld lets go of what is held for a page that cannot be reached: it is built again when it can be, and what it did not ask for is not what it needs.
func (q *windowQueue) dropHeld() {
	q.mu.Lock()
	dropped := q.outbox
	q.outbox = nil
	for i := range dropped {
		q.bytes -= dropped[i].bytes
	}
	q.space.Broadcast()
	q.mu.Unlock()
	for i := range dropped {
		dropped[i].done()
	}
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
	case err == nil && isBrowserPage(window):
		if q.hold(batch) {
			q.d.notify(window)
			return
		}
	case err == nil:
		events := make([]HostSourceViewEvent, len(batch))
		for i := range batch {
			events[i] = batch[i].event
		}
		emitTo(window, EventSourceViews, HostSourceViewBatch{Events: events})
	case errors.Is(err, invocation.ErrBrowserWindowPending):
		q.dropHeld()
	default:
		q.d.forget(q)
	}
	for i := range batch {
		batch[i].done()
	}
}

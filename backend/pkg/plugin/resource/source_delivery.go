package resource

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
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

// HostSourceViewBatch carries each view's events in order. A page receives only
// an empty notice. Its private pull reply also carries the next cursor per view.
type HostSourceViewBatch struct {
	Events  []HostSourceViewEvent `json:"events,omitempty"`
	Cursors map[string]string     `json:"cursors,omitempty"`
}

const (
	// sourceBatchInterval is the least time between the start of one batch of a window and the start of the next. A window that has been quiet for that long is told at once.
	sourceBatchInterval = 100 * time.Millisecond
	// sourceBatchBytes bounds a batch's estimated JSON bytes. Views split snapshots before assigning sequences.
	sourceBatchBytes = 4 << 20
	// sourcePendingBytes bounds what a window holds to tell: a view that would take it past that waits until a batch has gone, and its own queue, which is bounded as it was, holds
	// what it makes meanwhile.
	sourcePendingBytes = 2 * sourceBatchBytes
	// A page that stops pulling cannot keep a session's scratch indefinitely.
	// Even a partially filled outbox may exhaust its window's scratch share.
	sourcePageIdle = 30 * time.Second
	// sourceControlBytes is what an event that carries no rows is taken to weigh.
	sourceControlBytes = 512
	// sourceChangesKind is the kind of a view's event that carries a batch of changes. Only a flow of these is what puts a window over its budget: a snapshot is paced, and is never a
	// degradation.
	sourceChangesKind = "changes"
	// sourceResetOverflow and sourceResetResync are the reasons a reset gives for a view that the host builds again, because the host could not keep up with it or was asked to.
	sourceResetOverflow = "overflow"
	sourceResetResync   = "resync"
	// sourceRecoveryShare is the part of its burst that a window's budget must have back, one half, before its interval is narrowed again.
	sourceRecoveryShare = 2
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
// BUDGET. A window is told a burst of bytes at once and a sustained number in a second after that (source_budget.go). A batch is taken only as far as the window's budget holds, and
// an event it cannot yet hold waits for the time the budget takes to fill, in the order it was given. A window whose budget holds back its changes for longer than its interval is
// over its budget: its interval is widened from 100 ms to 250 ms and then to 1 s, and the views of the window say that they are degraded, until its budget is half full again. Nothing
// is dropped for the budget: what waits is bounded as it was.
//
// LOCKS. emit before windowQueue.mu before sourceView.mu. A view releases its lock before it queues or cancels delivery.
// Neither the queue nor the view lock is held across dispatch, window lookup, resync or announce.
type sourceDelivery struct {
	interval time.Duration
	// sustained is how many bytes in a second, and burst how many at once, a window is told (source_budget.go).
	sustained, burst int64
	now              func() time.Time
	afterFunc        func(time.Duration, func()) func() bool
	// resync asks the views of an owner to be built again: the window was not told what they made while it could not be reached.
	resync func(owner string)
	// announce asks the views of an owner to tell their window their status again: what the budget of the window says of its views changed.
	announce func(owner string)
	// coalesced counts the events that were told in a batch with another, dropped the events that were let go with the window still there to be told them (a page whose socket was lost
	// or that stopped pulling: its views are built again), and rebuilds the resets that told a window to build a view again. The counters (source_diagnostics.go) read them.
	coalesced, dropped, rebuilds atomic.Int64

	mu      sync.Mutex
	windows ViewWindows
	queues  map[string]*windowQueue
	// noticed is when the pages were last told that events are held for them, notice stops the timer of the notice that is due (nil when none is), and noticePage is the page it is sent
	// through. mu guards them.
	noticed    time.Time
	notice     func() bool
	noticePage application.Window
}

func newSourceDelivery(resync, announce func(owner string)) *sourceDelivery {
	return &sourceDelivery{
		interval: sourceBatchInterval, sustained: sourceSustainedBytes, burst: sourceBurstBytes, now: time.Now, afterFunc: realAfterFunc, resync: resync, announce: announce,
		coalesced: atomic.Int64{}, dropped: atomic.Int64{}, rebuilds: atomic.Int64{},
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

// PullSourceViewEvents returns one batch for the requested views of the admitted owner.
// Start with each open's private pullCursor. After processing a reply, merge its cursors
// into since and pull again, even for the last batch. Retry a lost reply with since unchanged.
//
//nolint:nonamedreturns // Deferred completion of the admitted request observes the returned error.
func (c *controller) PullSourceViewEvents(ctx context.Context, viewIDs []string, since map[string]string) (_batch HostSourceViewBatch, retErr error) {
	var target invocation.Target
	ctx, admissionErr := c.admit(ctx, "resource.PullSourceViewEvents", target)
	if admissionErr != nil {
		return _batch, admissionErr
	}
	defer finishResource(ctx, &retErr)
	request, _ := invocation.FromContext(ctx)
	return c.sources.delivery.pull(request.Principal().Owner(), viewIDs, since), nil
}

// resyncOwner asks every view of the owner to be built again: the window was not told what they made while it could not be reached.
func (sc *sourceCoordinator) resyncOwner(owner string) {
	for _, v := range sc.viewsOf(owner) {
		v.resyncLater()
	}
}

// announceOwner asks every view of the owner to tell its window its status again: what the budget of the window says of its views changed (it is over its budget, or it is not).
func (sc *sourceCoordinator) announceOwner(owner string) {
	for _, v := range sc.viewsOf(owner) {
		v.announceLater()
	}
}

// viewsOf are the views that the owner holds now.
func (sc *sourceCoordinator) viewsOf(owner string) []*sourceView {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	var views []*sourceView
	for _, v := range sc.views {
		if v.owner == owner {
			views = append(views, v)
		}
	}
	return views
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
		q = new(windowQueue)
		q.d, q.owner = d, owner
		q.space = sync.NewCond(&q.mu)
		q.budget = newSourceBudget(d.sustained, d.burst, d.now())
		d.queues[owner] = q
	}
	return q
}

// degraded says that the budget of the owner's window holds back what its views are told: the interval of the window is widened. It takes no lock of the window, so that a view can ask
// it while it holds its own.
func (d *sourceDelivery) degraded(owner string) bool {
	q := d.lookup(owner)
	return q != nil && q.level.Load() != sourceWithinBudget
}

// deliveryStats is what the deliveries of the windows hold now, and what they have counted.
type deliveryStats struct {
	windows, degraded int64
	// held is the bytes that windows have been given and not yet been told or let go (pending, and in flight), and used is the bytes of their burst that they have used; most is the
	// greatest of either for one window.
	held, heldMost, used, usedMost int64
	coalesced, dropped, rebuilds   int64
}

// stats samples the deliveries: what each window's queue holds when it is asked, and what the delivery has counted. It holds no lock of a window across another.
func (d *sourceDelivery) stats() deliveryStats {
	d.mu.Lock()
	queues := slices.Collect(maps.Values(d.queues))
	d.mu.Unlock()
	stats := deliveryStats{
		windows: int64(len(queues)), degraded: 0, held: 0, heldMost: 0, used: 0, usedMost: 0,
		coalesced: d.coalesced.Load(), dropped: d.dropped.Load(), rebuilds: d.rebuilds.Load(),
	}
	for _, q := range queues {
		q.mu.Lock()
		q.budget.fill(q.d.now())
		held, used := int64(q.bytes), q.budget.used()
		if q.level.Load() != sourceWithinBudget {
			stats.degraded++
		}
		q.mu.Unlock()
		stats.held += held
		stats.heldMost = max(stats.heldMost, held)
		stats.used += used
		stats.usedMost = max(stats.usedMost, used)
	}
	return stats
}

// add waits for room only while the view is open. In particular a final closed
// control must never leave a worker waiting for a page that stopped pulling.
func (d *sourceDelivery) add(item pendingViewEvent) {
	if item.event.Kind == sourceViewResetKind && item.event.Reset != nil && (item.event.Reset.Reason == sourceResetOverflow || item.event.Reset.Reason == sourceResetResync) {
		d.rebuilds.Add(1)
	}
	q := d.queueOf(item.view.owner)
	q.mu.Lock()
	epoch := q.expiryEpoch
	for !q.dead && q.paused == nil && epoch == q.expiryEpoch && item.deliveryCurrent(false) {
		if item.bytes <= sourcePendingBytes-q.bytes {
			q.pending = append(q.pending, item)
			q.bytes += item.bytes
			tell := q.armLocked()
			q.mu.Unlock()
			if tell {
				q.flush()
			}
			return
		}
		item.view.mu.Lock()
		closed := item.view.closed
		item.view.mu.Unlock()
		if closed {
			break
		}
		q.space.Wait()
	}
	newView := q.paused != nil && q.pauseViewLocked(item.view)
	if !q.dead && item.wanted() {
		d.dropped.Add(1)
	}
	q.mu.Unlock()
	item.done()
	// A view opened after expiry may be the first thing a visible page is
	// listening for. It needs a bare wakeup, not a new backlog.
	if newView {
		if window, err := d.resolve(q.owner); err == nil && isBrowserPage(window) {
			d.notify(window)
		}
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

func (d *sourceDelivery) lookup(owner string) *windowQueue {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.queues[owner]
}

// cancel releases rows and wakes a blocked worker even when there is no more
// traffic. An explicit close also ends the page's interest in control events.
func (d *sourceDelivery) cancel(v *sourceView) {
	q := d.lookup(v.owner)
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = q.discardLocked(q.pending, func(item *pendingViewEvent) bool {
		return item.view == v && !item.deliveryCurrent(false)
	})
	q.outbox = q.discardLocked(q.outbox, func(item *pendingViewEvent) bool {
		return item.view == v && !item.deliveryCurrent(true)
	})
	if len(q.outbox) == 0 {
		q.stopExpiryLocked()
	}
	if q.paused != nil && v.detached.Load() {
		delete(q.paused, v.id)
		if len(q.paused) == 0 {
			q.paused, q.lost = nil, false
		}
	}
	q.space.Broadcast()
}

func requestedPageCursors(viewIDs []string, since map[string]string) map[string]string {
	requested := make(map[string]string, len(viewIDs))
	for _, id := range viewIDs {
		if cursor := since[id]; cursor != "" {
			requested[id] = cursor
		}
	}
	return requested
}

// pull acknowledges only requested views. A cursor is an opaque, one-reply
// capability, never a Wails client id. A missing or wrong cursor is indistinguishable
// from an unknown view. Retired rows cannot be replayed, even by the right caller.
func (d *sourceDelivery) pull(owner string, viewIDs []string, since map[string]string) HostSourceViewBatch {
	q := d.lookup(owner)
	if q == nil || len(viewIDs) == 0 || len(viewIDs) > maxSourceWindowViews {
		return HostSourceViewBatch{Events: nil, Cursors: nil}
	}
	requested := requestedPageCursors(viewIDs, since)
	q.mu.Lock()
	if q.paused != nil && q.canResumeLocked(requested) {
		q.paused = nil
		q.missedLocked(nil)
		return HostSourceViewBatch{Events: nil, Cursors: nil}
	}
	q.outbox = q.readmitLocked(q.outbox, requested)
	var replay uint64
	acknowledged := false
	q.outbox = q.discardLocked(q.outbox, func(item *pendingViewEvent) bool {
		if !item.deliveryCurrent(true) {
			return true
		}
		v := item.view
		cursor := requested[v.id]
		if cursor == "" {
			return false
		}
		if v.acknowledgePullLocked(cursor) {
			acknowledged = true
		}
		if item.offered == 0 || !sameCursor(cursor, v.pullCursor) {
			return false
		}
		if v.pullNext == "" {
			return true // This reply was acknowledged.
		}
		if replay == 0 {
			replay = item.offered
		}
		return false
	})
	before := q.level.Load() != sourceWithinBudget
	reply := q.replyLocked(requested, replay)
	moved := before != (q.level.Load() != sourceWithinBudget)
	if len(q.outbox) == 0 {
		q.stopExpiryLocked()
	} else if acknowledged || len(reply.Events) != 0 {
		q.watchOutboxLocked()
	}
	q.mu.Unlock()
	if moved {
		d.announce(owner)
	}
	return reply
}

func sameCursor(got, want string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// The window queue lock guards both cursors. Even after an outbox expires,
// a pull with the next cursor invalidates the previous one.
func (v *sourceView) acknowledgePullLocked(cursor string) bool {
	if !sameCursor(cursor, v.pullNext) {
		return false
	}
	v.pullCursor, v.pullNext = v.pullNext, ""
	return true
}

func (item *pendingViewEvent) needsAdmission(requested map[string]string) bool {
	if !item.hasRows() {
		return false
	}
	v := item.view
	if requested != nil {
		cursor := requested[v.id]
		// A next cursor only acknowledges a previous offer. It can receive
		// rows from a new offer, but will not receive those old rows again.
		if !sameCursor(cursor, v.pullCursor) && (item.offered != 0 || !sameCursor(cursor, v.pullNext)) {
			return false
		}
	}
	return item.deliveryCurrent(requested != nil)
}

// readmitLocked checks each session of the recipient once. Refusing a reader
// cancels its queued deliveries, so release mu before taking a ticket. A native
// batch is private to its emitter. A page's outbox can change under us; inspect
// it again for new recipients before using any answers or advancing cursors.
func (q *windowQueue) readmitLocked(batch []pendingViewEvent, requested map[string]string) []pendingViewEvent {
	page := requested != nil
	answers := make(map[*sourceSession]bool)
	var ask []*sourceSession
	for {
		for i := range batch {
			item := &batch[i]
			s := item.view.session
			if _, checked := answers[s]; !checked && item.needsAdmission(requested) {
				answers[s] = false
				ask = append(ask, s)
			}
		}
		if len(ask) == 0 {
			break
		}
		q.mu.Unlock()
		for _, s := range ask {
			answers[s] = s.admitDelivery(q.owner)
		}
		q.mu.Lock()
		if !page {
			break
		}
		batch = q.outbox
		ask = ask[:0]
	}
	return q.discardLocked(batch, func(item *pendingViewEvent) bool {
		allowed, checked := answers[item.view.session]
		return !item.deliveryCurrent(page) || item.hasRows() && checked && !allowed
	})
}

// pageAllowanceLocked prices the actual reply, not the notice. A retry must
// wait for the entire original offer: acknowledging a prefix with its cursor
// would also acknowledge the missing tail.
func (q *windowQueue) pageAllowanceLocked(requested map[string]string, replay uint64) int {
	q.budget.fill(q.d.now())
	total, allowed, blocked, changes := 0, 0, 0, 0
	for i := range q.outbox {
		item := &q.outbox[i]
		if item.offered != replay || !sameCursor(requested[item.view.id], item.view.pullCursor) {
			continue
		}
		total += item.bytes
		if item.event.Kind == sourceChangesKind {
			changes = total
		}
		if total > sourceBatchBytes || blocked != 0 {
			continue
		}
		if q.budget.need(int64(item.bytes)) > q.budget.bytes()-int64(allowed) {
			blocked = item.bytes
			continue
		}
		allowed = total
	}
	if replay != 0 && blocked != 0 {
		allowed, blocked = 0, total
	}
	q.budget.take(int64(allowed))
	q.widenLocked(changes - allowed)
	if blocked != 0 && q.pullWake == nil {
		q.pullWake = q.d.afterFunc(max(q.interval(), q.budget.until(int64(blocked))), q.wakePage)
	}
	if len(q.pending) == 0 {
		q.recoverLocked()
		q.recoverSoonLocked()
	}
	return allowed
}

// The page stops pulling after an empty reply. Wake it when tokens return,
// even if no producer ever gives this window another event.
func (q *windowQueue) wakePage() {
	q.mu.Lock()
	q.pullWake = nil
	waiting := !q.dead && len(q.outbox) != 0
	q.mu.Unlock()
	if waiting {
		if window, err := q.d.resolve(q.owner); err == nil && isBrowserPage(window) {
			q.d.notify(window)
		}
	}
}

// replyLocked preserves a lost reply's boundary even if more events arrived.
// One offer number groups its events; each view has its own independent cursor.
func (q *windowQueue) replyLocked(requested map[string]string, replay uint64) HostSourceViewBatch {
	var reply HostSourceViewBatch
	left := q.pageAllowanceLocked(requested, replay)
	for i := range q.outbox {
		if left == 0 {
			break
		}
		item := &q.outbox[i]
		v := item.view
		if item.offered != replay || !sameCursor(requested[v.id], v.pullCursor) {
			continue
		}
		if reply.Cursors == nil {
			reply.Cursors = make(map[string]string)
			if replay == 0 {
				q.offer++
			}
		}
		if replay == 0 {
			if reply.Cursors[v.id] == "" {
				v.pullNext = rand.Text()
			}
			item.offered = q.offer
		}
		reply.Cursors[v.id] = v.pullNext
		reply.Events = append(reply.Events, item.event)
		left -= item.bytes
	}
	return reply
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
	page.EmitEvent(EventSourceViews, HostSourceViewBatch{Events: nil, Cursors: nil})
}

// noticeDue is the end of the interval that a notice waited for.
func (d *sourceDelivery) noticeDue() {
	d.mu.Lock()
	page := d.noticePage
	d.notice, d.noticePage = nil, nil
	d.noticed = d.now()
	d.mu.Unlock()
	if page != nil {
		page.EmitEvent(EventSourceViews, HostSourceViewBatch{Events: nil, Cursors: nil})
	}
}

// timers counts delivery, notice, outbox and recovery timers. An idle owner holds none, and a window that is over its budget holds the recovery timer until its budget is back.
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
		if q.expiry != nil {
			timers++
		}
		if q.pullWake != nil {
			timers++
		}
		if q.recovering != nil {
			timers++
		}
		q.mu.Unlock()
	}
	return timers
}

// pendingViewEvent keeps the ticket's recipient and the delivery it admitted.
type pendingViewEvent struct {
	view     *sourceView
	revision uint64
	event    HostSourceViewEvent
	bytes    int
	offered  uint64 // A page reply awaiting acknowledgment; zero until first offered.
	done     func() // Releases member handles and ledger charges, never calls back into delivery.
}

func (item *pendingViewEvent) hasRows() bool {
	e := &item.event
	return len(e.Records) != 0 || len(e.Upserts) != 0 || len(e.Removes) != 0 || len(e.MemberRevisions) != 0
}

// wanted says that the view of the event is open and the event is of its current delivery: the view still wants the window told it. A control that outlives its view (the reset that
// says it was closed) is not wanted, and one that a reset has replaced is not either.
func (item *pendingViewEvent) wanted() bool {
	v := item.view
	v.mu.Lock()
	defer v.mu.Unlock()
	return !v.closed && !v.detached.Load() && v.deliveryRevision == item.revision
}

// deliveryCurrent runs under the queue lock at both handoffs. Ordinary status
// can carry counts, coverage or errors. Only a reset or denial survives retirement.
func (item *pendingViewEvent) deliveryCurrent(page bool) bool {
	v := item.view
	v.mu.Lock()
	defer v.mu.Unlock()
	if page && v.unsubscribed {
		return false
	}
	if !v.closed && !v.detached.Load() && v.deliveryRevision == item.revision {
		return true
	}
	e := &item.event
	return !item.hasRows() && (e.Kind == sourceViewResetKind || (e.Status != nil && sourceStatusDenied(e.Status)))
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
	// outbox includes offered but unacknowledged replies. The queue lock also
	// protects the views' pull cursors. bytes includes in-flight native batches.
	outbox []pendingViewEvent
	offer  uint64
	bytes  int
	// One deadline for the page, renewed by pulls, never by producer traffic.
	expiry      func() bool
	pullWake    func() bool // A bare notice for a pull blocked by the byte budget.
	deadline    time.Time
	expiryEpoch uint64 // Fences waiters and window lookups that outlive expiry and resume.
	// A timed-out page stays lost until a pull proves it holds a live view.
	// No events or charges are held. Detaching a view removes it from paused.
	paused map[string]*sourceView
	// last is when the last batch began.
	last time.Time
	// armed says that a batch is due: its timer is set, or the view that found the window quiet is telling it.
	armed bool
	// timer stops the timer of the batch that is due, and is nil when there is none.
	timer func() bool
	// budget is what the window may still be told (source_budget.go), and level is how far its interval is widened: sourceWithinBudget, or a step over it. The budget and the timer that
	// ends the widening, recovering, are guarded by mu; level is read without it, by the views that say whether they are degraded.
	budget     sourceBudget
	level      atomic.Int32
	recovering func() bool
	// dead says that the window is gone: nothing is kept for it.
	dead bool
	// lost says that a batch was let go because the window could not be reached, and its views were not built again since.
	lost bool
}

func (q *windowQueue) watchOutboxLocked() {
	q.deadline = q.d.now().Add(sourcePageIdle)
	if q.expiry == nil {
		q.expiry = q.d.afterFunc(sourcePageIdle, q.expireOutbox)
	}
}

func (q *windowQueue) stopExpiryLocked() {
	if q.pullWake != nil && q.pullWake() {
		q.pullWake = nil
	}
	// If the callback is already waiting for mu it will observe an empty
	// outbox or rearm for the new deadline, without a second timer racing it.
	if q.expiry != nil && q.expiry() {
		q.expiry = nil
	}
}

func (q *windowQueue) expireOutbox() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.expiry = nil
	if len(q.outbox) == 0 {
		return
	}
	if wait := q.deadline.Sub(q.d.now()); wait > 0 {
		q.expiry = q.d.afterFunc(wait, q.expireOutbox)
		return
	}
	q.expiryEpoch++
	q.stopExpiryLocked()
	q.paused = make(map[string]*sourceView)
	for _, list := range [][]pendingViewEvent{q.outbox, q.pending} {
		for i := range list {
			q.pauseViewLocked(list[i].view)
		}
		q.dropLocked(list)
	}
	q.outbox, q.pending = nil, nil
	q.lost = len(q.paused) != 0
	if !q.lost {
		q.paused = nil
	}
	if q.timer != nil && q.timer() {
		q.timer, q.armed = nil, false
	}
}

func (q *windowQueue) pauseViewLocked(v *sourceView) bool {
	if v.detached.Load() || q.paused[v.id] != nil {
		return false
	}
	q.paused[v.id] = v
	return true
}

func (q *windowQueue) canResumeLocked(requested map[string]string) bool {
	resume := false
	for id, cursor := range requested {
		v := q.paused[id]
		if v != nil && !v.detached.Load() && (v.acknowledgePullLocked(cursor) || sameCursor(cursor, v.pullCursor)) {
			resume = true
		}
	}
	return resume
}

// interval is the least time between the start of one batch of the window and the start of the next: the interval of the delivery, widened by a step while the window is over its
// budget (100 ms, 250 ms, 1 s).
func (q *windowQueue) interval() time.Duration {
	switch q.level.Load() {
	case sourceOverBudget:
		return max(q.d.interval, sourceIntervalWide)
	case sourceFarOverBudget:
		return max(q.d.interval, sourceIntervalSlow)
	default:
		return q.d.interval
	}
}

// armLocked sees to it that a batch is told for what is pending: now, when the window has been quiet for an interval, and else when the interval is over. It reports whether the caller
// is to tell it. The caller holds mu.
func (q *windowQueue) armLocked() bool {
	if q.armed {
		return false
	}
	q.armed = true
	wait := q.interval() - q.d.now().Sub(q.last)
	if wait <= 0 {
		return true
	}
	q.timer = q.d.afterFunc(wait, q.due)
	return false
}

// due is the end of the wait that a batch had: the interval, or the time the budget needed to hold the event that was next.
func (q *windowQueue) due() {
	q.mu.Lock()
	q.timer = nil
	q.mu.Unlock()
	q.flush()
}

// kill lets go of what the window holds to tell, and of its timers, and wakes the views that wait for room.
func (q *windowQueue) kill() {
	q.mu.Lock()
	q.dead, q.armed = true, false
	q.stopExpiryLocked()
	q.paused = nil
	stop, stopRecovery := q.timer, q.recovering
	q.timer, q.recovering = nil, nil
	q.releaseLocked(q.pending)
	q.releaseLocked(q.outbox)
	q.pending, q.outbox = nil, nil
	q.space.Broadcast()
	q.mu.Unlock()
	if stop != nil {
		stop()
	}
	if stopRecovery != nil {
		stopRecovery()
	}
}

// takeLocked transfers a prefix to the emitter without releasing its charge. The prefix is as many events as a batch holds and the window's budget holds, in the order they were
// given: an event that the budget cannot yet hold ends it, however small the events behind it are, so that no view's events overtake another's.
func (q *windowQueue) takeLocked(page bool) []pendingViewEvent {
	n, bytes := 0, 0
	allowed := q.budget.bytes()
	for n < len(q.pending) {
		item := &q.pending[n]
		if item.bytes > sourceBatchBytes-bytes || !page && q.budget.need(int64(item.bytes)) > allowed-int64(bytes) {
			break
		}
		bytes += item.bytes
		n++
	}
	if !page {
		q.budget.take(int64(bytes))
	}
	batch := q.pending[:n:n]
	q.pending = q.pending[n:]
	if len(q.pending) == 0 {
		q.pending = nil
	}
	return batch
}

// discardLocked compacts in place, releasing each discarded charge exactly once.
func (q *windowQueue) discardLocked(list []pendingViewEvent, discard func(*pendingViewEvent) bool) []pendingViewEvent {
	kept := 0
	for i := range list {
		item := &list[i]
		if discard(item) {
			q.bytes -= item.bytes
			item.done()
			continue
		}
		if i != kept {
			list[kept] = *item
		}
		kept++
	}
	if kept != len(list) {
		clear(list[kept:])
		q.space.Broadcast()
	}
	if kept == 0 {
		return nil
	}
	return list[:kept]
}

func (q *windowQueue) releaseLocked(list []pendingViewEvent) {
	for i := range list {
		q.bytes -= list[i].bytes
		list[i].done()
	}
	clear(list)
	q.space.Broadcast()
}

// dropLocked gives back what the events hold, which the window was not told: the window could not be reached, or stopped asking. An event whose view still wants it is counted as
// dropped, and the views of the window are built again when it can be reached. The events of a window that is gone are not counted: there is no one to tell them to. Nor is one that
// a reply to a page carried (offered): the page may have been told it.
func (q *windowQueue) dropLocked(list []pendingViewEvent) {
	if !q.dead {
		for i := range list {
			if list[i].offered == 0 && list[i].wanted() {
				q.d.dropped.Add(1)
			}
		}
	}
	q.releaseLocked(list)
}

// takenBatch is what a flush took: the batch, the expiry epoch it was taken in, whether the flush goes on at once to take another, and whether the window began or ceased to be degraded.
type takenBatch struct {
	batch        []pendingViewEvent
	epoch        uint64
	again, moved bool
}

// takeBatchLocked takes the batch that is due, as far as the budget holds, and arms the timer of the one after it: the interval of the window is over, and the budget holds what is
// next. A window that is over its budget is within it again only when it has nothing left to be told and its budget is half full: while events wait, the interval stays as wide as it
// is, since a narrower one would use the budget up again. The caller holds mu.
func (q *windowQueue) takeBatchLocked(page bool) takenBatch {
	now := q.d.now()
	before := q.level.Load() != sourceWithinBudget
	q.budget.fill(now)
	batch := q.takeLocked(page)
	if len(batch) > 0 {
		q.last = now
		q.d.coalesced.Add(int64(len(batch) - 1))
	}
	taken := takenBatch{batch: batch, epoch: q.expiryEpoch, again: false, moved: false}
	if len(q.pending) == 0 {
		q.armed = false
		q.recoverLocked()
		q.recoverSoonLocked()
	} else {
		held := q.budgetDelayLocked(page)
		if wait := max(q.last.Add(q.interval()).Sub(now), held); wait > 0 {
			q.timer = q.d.afterFunc(wait, q.due)
		} else {
			taken.again = true
		}
	}
	taken.moved = before != (q.level.Load() != sourceWithinBudget)
	return taken
}

// Pages stage events without spending tokens. Native batches wait for the
// first event, but choose the interval according to the entire backlog.
func (q *windowQueue) budgetDelayLocked(page bool) time.Duration {
	if page {
		return 0
	}
	if q.level.Load() < sourceFarOverBudget {
		total, changes := 0, 0
		for i := range q.pending {
			total += q.pending[i].bytes
			if q.pending[i].event.Kind == sourceChangesKind {
				changes = total
			}
		}
		q.widenLocked(changes)
	}
	return q.budget.until(int64(q.pending[0].bytes))
}

// Count all bytes through the last waiting change. An individual small change
// may need very few tokens while the backlog needs seconds of replenishment.
func (q *windowQueue) widenLocked(changes int) {
	if level := q.level.Load(); changes > 0 && level < sourceFarOverBudget && q.budget.until(int64(changes)) > q.interval() {
		q.level.Store(level + 1)
	}
}

// recoverLocked narrows the window's interval again if its budget is half full, which a window with nothing to be told is asked at the end of each batch and by the timer that waits for
// it. It ends that timer.
func (q *windowQueue) recoverLocked() {
	if q.level.Load() == sourceWithinBudget || q.budget.bytes() < q.budget.burst/sourceRecoveryShare {
		return
	}
	q.level.Store(sourceWithinBudget)
	if q.recovering != nil {
		// If the callback is already waiting for mu it finds the window within its budget and ends.
		q.recovering()
		q.recovering = nil
	}
}

// recoverSoonLocked arms the timer that ends the widening of a window that has nothing left to be told: nothing else would say that its budget is back, and its views would say that
// they are degraded for as long as it is quiet. A window that is within its budget, or that has events to be told, holds none: the next batch settles it.
func (q *windowQueue) recoverSoonLocked() {
	if q.level.Load() == sourceWithinBudget || q.recovering != nil {
		return
	}
	q.recovering = q.d.afterFunc(q.budget.until(q.budget.burst/sourceRecoveryShare), q.recover)
}

// recover is the end of the wait for the budget of a quiet window to be back.
func (q *windowQueue) recover() {
	q.mu.Lock()
	q.recovering = nil
	if q.dead || len(q.pending) != 0 {
		q.mu.Unlock()
		return
	}
	degraded := q.level.Load() != sourceWithinBudget
	q.budget.fill(q.d.now())
	q.recoverLocked()
	moved := degraded && q.level.Load() == sourceWithinBudget
	// The timer ran before the budget was back, if the window used some of it meanwhile: it waits again.
	q.recoverSoonLocked()
	q.mu.Unlock()
	if moved {
		q.d.announce(q.owner)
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
		epoch := q.expiryEpoch
		q.mu.Unlock()
		window, err := q.d.resolve(q.owner)
		page := err == nil && isBrowserPage(window)
		q.mu.Lock()
		if epoch != q.expiryEpoch || q.dead || len(q.pending) == 0 {
			q.mu.Unlock()
			continue
		}
		taken := q.takeBatchLocked(page)
		q.mu.Unlock()
		if taken.moved {
			q.d.announce(q.owner)
		}
		if len(taken.batch) > 0 {
			q.tell(taken.batch, taken.epoch, window, err, page)
		}
		if !taken.again {
			return
		}
	}
}

// tell sends a batch to the window that serves the owner now, and gives back what its events hold.
//
// A window that is gone is let go of with what it holds. A page whose events socket is not registered is told nothing, and nothing is told in its place: the batch is let go, and the
// page is marked. When the page can be reached again, what it is then sent is let go too, and its views are built again, which tells it a reset and every row that its views hold.
func (q *windowQueue) tell(batch []pendingViewEvent, epoch uint64, window application.Window, err error, page bool) {
	q.mu.Lock()
	if epoch != q.expiryEpoch {
		q.dropLocked(batch)
		q.mu.Unlock()
		return
	}
	if q.dead || err != nil || q.lost {
		if !q.dead && (err == nil || errors.Is(err, invocation.ErrBrowserWindowPending)) {
			// A page that cannot be reached for now, or that could not be, and will be built again: the events were let go with it still there to be told.
			q.dropLocked(batch)
		} else {
			q.releaseLocked(batch)
		}
		q.missedLocked(err)
		return
	}
	if page {
		batch = q.discardLocked(batch, func(item *pendingViewEvent) bool {
			return !item.deliveryCurrent(true)
		})
	} else {
		batch = q.readmitLocked(batch, nil)
		if q.dead {
			q.releaseLocked(batch)
			q.mu.Unlock()
			return
		}
	}
	if len(batch) == 0 {
		q.mu.Unlock()
		return
	}
	if page {
		if len(q.outbox) == 0 {
			q.outbox = batch
			q.watchOutboxLocked()
		} else {
			q.outbox = append(q.outbox, batch...)
			clear(batch)
		}
		q.mu.Unlock()
		q.d.notify(window)
		return
	}
	events := make([]HostSourceViewEvent, len(batch))
	for i := range batch {
		events[i] = batch[i].event
	}
	q.mu.Unlock()
	// Never pass rows to an emitter that could broadcast them.
	window.DispatchWailsEvent(&application.CustomEvent{Name: EventSourceViews, Data: HostSourceViewBatch{Events: events, Cursors: nil}, Sender: ""})
	q.mu.Lock()
	q.releaseLocked(batch)
	q.mu.Unlock()
}

// missedLocked handles a lost window or its first successful resolution after
// a socket loss. It releases the queue lock before contacting the coordinator.
func (q *windowQueue) missedLocked(err error) {
	switch {
	case q.dead:
		q.mu.Unlock()
	case err == nil:
		q.lost = false
		q.mu.Unlock()
		q.d.resync(q.owner)
	case errors.Is(err, invocation.ErrBrowserWindowPending):
		q.lost = true
		q.stopExpiryLocked()
		q.dropLocked(q.outbox)
		q.outbox = nil
		q.mu.Unlock()
	default:
		q.mu.Unlock()
		q.d.forget(q)
	}
}

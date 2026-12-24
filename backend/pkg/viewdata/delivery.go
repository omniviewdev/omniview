package viewdata

import (
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// BatchInterval is the least time between the start of one batch of a window and the start of the next. A window that has been quiet for that long is told at once.
	BatchInterval = 100 * time.Millisecond
	// Bound first-snapshot coalescing and the page notice to one nominal frame.
	firstSnapshotInterval = 16 * time.Millisecond
	// BatchBytes bounds a batch's estimated JSON bytes. Views split snapshots before assigning sequences.
	BatchBytes = 4 << 20
	// ControlBytes is what an event that carries no rows is taken to weigh.
	ControlBytes = 512
	// MaxWindowViews is how many views one window holds open at once, and so how many a page may ask the events of in one pull.
	MaxWindowViews = 256
	// pendingBytes bounds what a window holds to tell: a view that would take it past that waits until a batch has gone, and its own queue, which is bounded as it was, holds what it
	// makes meanwhile.
	pendingBytes = 2 * BatchBytes
	// A page that stops pulling cannot keep a session's scratch indefinitely.
	// Even a partially filled outbox may exhaust its window's scratch share.
	pageIdle = 30 * time.Second
	// resetOverflow and resetResync are the reasons a reset gives for a view that the host builds again, because the host could not keep up with it or was asked to.
	resetOverflow = "overflow"
	resetResync   = "resync"
	// recoveryShare is the part of its burst that a window's budget must have back, one half, before its interval is narrowed again.
	recoveryShare = 2
)

// Delivery tells each window the events of its views. A view makes its events on its own worker, and gives each to the delivery of its owner: the window. The delivery keeps them in the
// order it was given them and tells the window in batches, at most one per interval unless an immediate item waits, and never two at once, so that a slow batch is never overtaken by the
// next. It holds no timer while a window has nothing to be told. Every arm that tells a window what a binding holds gives its events to the one delivery of the window, so that the
// order of what the window is told and the budget of its bytes are the window's.
//
// ORDER. A window's batches are taken in the order its emit lock is taken, and a batch is taken after the lock is held, so that what is told first was made first. The window's own lock
// guards what is pending and is never held across the call that tells the window.
//
// BUDGET. A window is told a burst of bytes at once and a sustained number in a second after that (budget.go). A batch is taken only as far as the window's budget holds, and an event
// it cannot yet hold waits for the time the budget takes to fill, in the order it was given. A window whose budget holds back its changes for longer than its interval is over its
// budget: its interval is widened from 100 ms to 250 ms and then to 1 s, and the views of the window say that they are degraded, until its budget is half full again. Nothing is
// dropped for the budget: what waits is bounded as it was.
//
// HAND-OFF. Both sinks, the native batch and the page's reply, ask the view again whether the event is still of its current delivery (retirement and revision), and ask the host again
// whether the recipient may be told the rows (the view's Admitter), before an event leaves: one answer for each upstream the batch holds events of. A page is told no data and pulls
// with a private cursor of each view.
//
// LOCKS. emit before windowQueue.mu before the view's own lock. A view releases its lock before it queues or cancels delivery. Neither the queue nor the view lock is held across
// dispatch, window lookup, resync or announce.
type Delivery struct {
	interval time.Duration
	// sustained is how many bytes in a second, and burst how many at once, a window is told (budget.go).
	sustained, burst int64
	now              func() time.Time
	afterFunc        func(time.Duration, func()) func() bool
	// resync asks the views of an owner to be built again: the window was not told what they made while it could not be reached.
	resync func(owner string)
	// announce asks the views of an owner to tell their window their status again: what the budget of the window says of its views changed.
	announce func(owner string)
	// coalesced counts the events that were told in a batch with another, dropped the events that were let go with the window still there to be told them (a page whose socket was lost
	// or that stopped pulling: its views are built again), and rebuilds the resets that told a window to build a view again. The counters (Stats) read them.
	coalesced, dropped, rebuilds atomic.Int64

	mu      sync.Mutex
	windows Windows
	queues  map[string]*windowQueue
	// slots counts all arms together, including unsynced views. A negative count permanently fences a retired window identity.
	slots map[string]int
	// noticed is when the pages were last told that events are held for them, notice stops the timer of the notice that is due (nil when none is), and noticePage is the page it is sent
	// through. mu guards them.
	noticed    time.Time
	notice     func() bool
	noticePage application.Window
}

// Option says how a delivery differs from the host's: a test of what is told when moves the clock and the limits, as the host never does.
type Option func(*Delivery)

// WithInterval sets the least time between the start of one batch of a window and the start of the next.
func WithInterval(interval time.Duration) Option {
	return func(d *Delivery) { d.interval = interval }
}

// WithBudget sets how many bytes in a second, and how many at once, a window is told.
func WithBudget(sustained, burst int64) Option {
	return func(d *Delivery) { d.sustained, d.burst = sustained, burst }
}

// WithClock sets the time that the delivery reads, and the way it waits on it.
func WithClock(now func() time.Time, afterFunc func(time.Duration, func()) func() bool) Option {
	return func(d *Delivery) { d.now, d.afterFunc = now, afterFunc }
}

// NewDelivery makes a delivery. resync asks the views of an owner to be built again, and announce asks them to tell their window their status again; each runs under no lock of the
// delivery.
func NewDelivery(resync, announce func(owner string), options ...Option) *Delivery {
	d := &Delivery{
		interval: BatchInterval, sustained: SustainedBytes, burst: BurstBytes, now: time.Now, afterFunc: AfterFunc, resync: resync, announce: announce,
		coalesced: atomic.Int64{}, dropped: atomic.Int64{}, rebuilds: atomic.Int64{},
		mu: sync.Mutex{}, windows: nil, queues: make(map[string]*windowQueue), slots: make(map[string]int), noticed: time.Time{}, notice: nil, noticePage: nil,
	}
	for _, option := range options {
		option(d)
	}
	return d
}

// AfterFunc schedules call with time.AfterFunc and returns the timer's stop function.
func AfterFunc(wait time.Duration, call func()) func() bool {
	return time.AfterFunc(wait, call).Stop
}

// SetWindows installs the windows that the events of the views are told to. Native composition only.
func (d *Delivery) SetWindows(windows Windows) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.windows = windows
}

// resolve names the window that serves the owner now. With no windows to ask, no owner has one.
func (d *Delivery) resolve(owner string) (application.Window, error) {
	d.mu.Lock()
	windows := d.windows
	d.mu.Unlock()
	if windows == nil {
		return nil, invocation.ErrWindowUnavailable
	}
	return windows.WindowOf(owner)
}

// TakeView reserves a window slot at publication, under the arm's lock. Retirement fences pending opens before sweeping the arms.
func (d *Delivery) TakeView(owner string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case d.slots[owner] < 0:
		return resourcev2.NewError(codeNotFound, "Source owner retired.")
	case d.slots[owner] >= MaxWindowViews:
		return apperror.Busy(resourcev2.NewError(schemaCodeLimit, "Window view limit reached."))
	}
	d.slots[owner]++
	return nil
}

// ReleaseView returns the slot of a view removed from its arm. A retired window cannot open again.
func (d *Delivery) ReleaseView(owner string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch d.slots[owner] {
	case 1:
		delete(d.slots, owner)
	case -1:
		// Retirement already reclaimed every slot.
	default:
		d.slots[owner]--
	}
}

// Retired reports the window retirement fence shared by all view and source interests.
func (d *Delivery) Retired(owner string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.slots[owner] < 0
}

// queueOf is the delivery of the owner, made when the owner is first given an event.
func (d *Delivery) queueOf(owner string, retained bool) *windowQueue {
	d.mu.Lock()
	defer d.mu.Unlock()
	// A retiring native source may still owe a final denial and close control. No data may start a new queue.
	if d.slots[owner] < 0 && !retained {
		return nil
	}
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

// Degraded says that the budget of the owner's window holds back what its views are told: the interval of the window is widened. It takes no lock of the window, so that a view can ask
// it while it holds its own.
func (d *Delivery) Degraded(owner string) bool {
	q := d.lookup(owner)
	return q != nil && q.level.Load() != sourceWithinBudget
}

// Stats is what the deliveries of the windows hold now, and what they have counted.
type Stats struct {
	Windows, Degraded int64
	// Held is the bytes that windows have been given and not yet been told or let go (pending, and in flight), and Used is the bytes of their burst that they have used; HeldMost and
	// UsedMost are the greatest of either for one window.
	Held, HeldMost, Used, UsedMost int64
	Coalesced, Dropped, Rebuilds   int64
}

// Stats samples the deliveries: what each window's queue holds when it is asked, and what the delivery has counted. It holds no lock of a window across another.
func (d *Delivery) Stats() Stats {
	d.mu.Lock()
	queues := slices.Collect(maps.Values(d.queues))
	d.mu.Unlock()
	stats := Stats{
		Windows: int64(len(queues)), Degraded: 0, Held: 0, HeldMost: 0, Used: 0, UsedMost: 0,
		Coalesced: d.coalesced.Load(), Dropped: d.dropped.Load(), Rebuilds: d.rebuilds.Load(),
	}
	for _, q := range queues {
		q.mu.Lock()
		q.budget.fill(q.d.now())
		held, used := int64(q.bytes), q.budget.used()
		if q.level.Load() != sourceWithinBudget {
			stats.Degraded++
		}
		q.mu.Unlock()
		stats.Held += held
		stats.HeldMost = max(stats.HeldMost, held)
		stats.Used += used
		stats.UsedMost = max(stats.UsedMost, used)
	}
	return stats
}

// Add gives an event to the delivery of its view's window, and waits for room only while the view is open. In particular a final closed control must never leave a worker waiting for
// a page that stopped pulling.
func (d *Delivery) Add(given Item) {
	item := pendingViewEvent{
		view: given.View, upstream: nil, revision: given.Revision, event: given.Event, bytes: given.Bytes,
		data: given.Event.carriesData(), retained: given.retainedControl(), immediate: given.Immediate, offered: 0, done: given.Done,
	}
	if item.data {
		item.upstream = item.view.Admitter()
	}
	if item.done == nil {
		item.done = noDone
	}
	if item.event.Kind == KindReset && item.event.Reset != nil && (item.event.Reset.Reason == resetOverflow || item.event.Reset.Reason == resetResync) {
		d.rebuilds.Add(1)
	}
	q := d.queueOf(item.view.Owner(), item.retained)
	if q == nil {
		item.done()
		return
	}
	q.mu.Lock()
	epoch := q.expiryEpoch
	for !q.dead && q.paused == nil && epoch == q.expiryEpoch && item.deliveryCurrent(false) {
		if item.bytes <= pendingBytes-q.bytes {
			tell := q.enqueueLocked(&item)
			if tell && given.AwaitImmediate && !item.immediate && q.interval() > 0 {
				// A snapshot row alone is not displayable. Let its completion
				// take this timer over instead of making two trips to the page.
				q.timer = q.d.afterFunc(min(q.interval(), firstSnapshotInterval), q.due)
				tell = false
			}
			q.mu.Unlock()
			if tell {
				q.flush()
			}
			return
		}
		if item.view.Standing().Closed {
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
		q.notifyPage()
	}
}

func noDone() {}

// Retire lets go of the delivery of an owner that was retired, with what it holds to tell: the window is gone, and so are its views.
func (d *Delivery) Retire(owner string) {
	d.mu.Lock()
	if d.slots[owner] < 0 {
		d.mu.Unlock()
		return
	}
	d.slots[owner] = -1
	q := d.queues[owner]
	delete(d.queues, owner)
	d.mu.Unlock()
	if q != nil {
		q.kill()
	}
}

// forget lets go of a delivery whose window is gone.
func (d *Delivery) forget(q *windowQueue) {
	d.mu.Lock()
	if d.queues[q.owner] == q {
		delete(d.queues, q.owner)
	}
	d.mu.Unlock()
	q.kill()
}

func (d *Delivery) lookup(owner string) *windowQueue {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.queues[owner]
}

// Cancel releases rows and wakes a blocked worker even when there is no more
// traffic. An explicit close also ends the page's interest in control events.
func (d *Delivery) Cancel(v View) {
	q := d.lookup(v.Owner())
	if q == nil {
		return
	}
	id := v.ID()
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = q.discardLocked(q.pending, func(item *pendingViewEvent) bool {
		discard := item.view.ID() == id && !item.deliveryCurrent(false)
		if discard && item.immediate {
			q.immediate--
		}
		return discard
	})
	q.outbox = q.discardLocked(q.outbox, func(item *pendingViewEvent) bool {
		return item.view.ID() == id && !item.deliveryCurrent(true)
	})
	if len(q.outbox) == 0 {
		q.stopExpiryLocked()
	}
	if q.paused != nil && v.Detached() {
		delete(q.paused, id)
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

// Pull acknowledges only requested views. A cursor is an opaque, one-reply
// capability, never a Wails client id. A missing or wrong cursor is indistinguishable
// from an unknown view. Retired rows cannot be replayed, even by the right caller.
// Start with each open's private pull cursor. After processing a reply, merge its cursors
// into since and pull again, even for the last batch. Retry a lost reply with since unchanged.
func (d *Delivery) Pull(owner string, viewIDs []string, since map[string]string) Batch {
	q := d.lookup(owner)
	if q == nil || len(viewIDs) == 0 || len(viewIDs) > MaxWindowViews {
		return Batch{Events: nil, Cursors: nil}
	}
	requested := requestedPageCursors(viewIDs, since)
	q.mu.Lock()
	if q.paused != nil && q.canResumeLocked(requested) {
		q.paused = nil
		q.missedLocked(nil)
		return Batch{Events: nil, Cursors: nil}
	}
	q.outbox = q.readmitLocked(q.outbox, requested)
	var replay uint64
	acknowledged := false
	q.outbox = q.discardLocked(q.outbox, func(item *pendingViewEvent) bool {
		if !item.deliveryCurrent(true) {
			return true
		}
		v := item.view
		cursor := requested[v.ID()]
		if cursor == "" {
			return false
		}
		cursors := v.Cursors()
		acknowledged = cursors.acknowledge(cursor) || acknowledged
		if item.offered == 0 || !sameCursor(cursor, cursors.Current) {
			return false
		}
		if cursors.Next == "" {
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

func (item *pendingViewEvent) needsAdmission(requested map[string]string) bool {
	if !item.data {
		return false
	}
	v := item.view
	if requested != nil {
		cursor := requested[v.ID()]
		cursors := v.Cursors()
		// A next cursor only acknowledges a previous offer. It can receive
		// rows from a new offer, but will not receive those old rows again.
		if !sameCursor(cursor, cursors.Current) && (item.offered != 0 || !sameCursor(cursor, cursors.Next)) {
			return false
		}
	}
	return item.deliveryCurrent(requested != nil)
}

// readmitLocked checks each upstream of the recipient once. Refusing a reader
// cancels its queued deliveries, so release mu before taking a ticket. A native
// batch is private to its emitter. A page's outbox can change under us; inspect
// it again for new recipients before using any answers or advancing cursors. A view
// that carries rows and names no upstream to ask is refused.
func (q *windowQueue) readmitLocked(batch []pendingViewEvent, requested map[string]string) []pendingViewEvent {
	page := requested != nil
	answers := make(map[Admitter]bool)
	var ask []Admitter
	for {
		for i := range batch {
			item := &batch[i]
			s := item.upstream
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
			answers[s] = s != nil && s.AdmitDelivery(q.owner)
		}
		q.mu.Lock()
		if !page {
			break
		}
		batch = q.outbox
		ask = ask[:0]
	}
	return q.discardLocked(batch, func(item *pendingViewEvent) bool {
		allowed, checked := answers[item.upstream]
		// Only an unrequested page item can wait for a later admission.
		return !item.deliveryCurrent(page) || item.data && !allowed && (!page || checked)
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
		if item.offered != replay || !sameCursor(requested[item.view.ID()], item.view.Cursors().Current) {
			continue
		}
		total += item.bytes
		if item.event.Kind == KindChanges {
			changes = total
		}
		if total > BatchBytes || blocked != 0 {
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
		q.notifyPage()
	}
}

func (q *windowQueue) notifyPage() {
	if window, err := q.d.resolve(q.owner); err == nil && invocation.IsBrowserPage(window) {
		q.d.notify(window, false)
	}
}

// replyLocked preserves a lost reply's boundary even if more events arrived.
// One offer number groups its events; each view has its own independent cursor.
func (q *windowQueue) replyLocked(requested map[string]string, replay uint64) Batch {
	var reply Batch
	left := q.pageAllowanceLocked(requested, replay)
	for i := range q.outbox {
		if left == 0 {
			break
		}
		item := &q.outbox[i]
		v := item.view
		cursors := v.Cursors()
		if item.offered != replay || !sameCursor(requested[v.ID()], cursors.Current) {
			continue
		}
		if reply.Cursors == nil {
			reply.Cursors = make(map[string]string)
			if replay == 0 {
				q.offer++
			}
		}
		if replay == 0 {
			if reply.Cursors[v.ID()] == "" {
				cursors.Next = rand.Text()
			}
			item.offered = q.offer
		}
		reply.Cursors[v.ID()] = cursors.Next
		reply.Events = append(reply.Events, item.event)
		left -= item.bytes
	}
	return reply
}

// notify tells the pages that events are held for them, which they ask for: the one bare event of the topic, through the page, since a page cannot be told alone and what any page is
// sent every page hears. A completed initial snapshot can advance the shared notice to the next frame, never bypassing the pull budget.
func (d *Delivery) notify(page application.Window, snapshotReady bool) {
	d.mu.Lock()
	d.noticePage = page
	interval := d.interval
	if snapshotReady {
		interval = min(interval, firstSnapshotInterval)
	}
	if d.notice != nil {
		if !snapshotReady || !d.notice() {
			d.mu.Unlock()
			return
		}
		d.notice = nil
	}
	now := d.now()
	if wait := interval - now.Sub(d.noticed); wait > 0 {
		d.notice = d.afterFunc(wait, d.noticeDue)
		d.mu.Unlock()
		return
	}
	d.noticed = now
	d.mu.Unlock()
	page.EmitEvent(EventViewData, Batch{Events: nil, Cursors: nil})
}

// noticeDue is the end of the interval that a notice waited for.
func (d *Delivery) noticeDue() {
	d.mu.Lock()
	page := d.noticePage
	d.notice, d.noticePage = nil, nil
	d.noticed = d.now()
	d.mu.Unlock()
	if page != nil {
		page.EmitEvent(EventViewData, Batch{Events: nil, Cursors: nil})
	}
}

// Timers counts delivery, notice, outbox and recovery timers. An idle owner holds none, and a window that is over its budget holds the recovery timer until its budget is back.
func (d *Delivery) Timers() int {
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
	view     View
	upstream Admitter // The admission key and authority for the data, pinned at Add.
	data     bool     // Includes counts and coverage in a status without rows.
	revision uint64
	event    Event
	bytes    int
	// retained says that the event outlives the retirement of its view (Item.Retained); immediate that it does not wait for the interval (Item.Immediate).
	retained, immediate bool
	offered             uint64 // A page reply awaiting acknowledgment; zero until first offered.
	done                func() // Releases member handles and ledger charges, never calls back into delivery.
}

// wanted says that the view of the event is open and the event is of its current delivery: the view still wants the window told it. A control that outlives its view (the reset that
// says it was closed) is not wanted, and one that a reset has replaced is not either.
func (item *pendingViewEvent) wanted() bool {
	st := item.view.Standing()
	return !st.Closed && !st.Detached && st.Revision == item.revision
}

// deliveryCurrent runs under the queue lock at both handoffs. Ordinary status
// can carry counts, coverage or errors. Only a reset or a retained event (a denial) survives retirement.
func (item *pendingViewEvent) deliveryCurrent(page bool) bool {
	st := item.view.Standing()
	if page && st.Unsubscribed {
		return false
	}
	if !st.Closed && !st.Detached && st.Revision == item.revision {
		return true
	}
	return item.retained
}

// windowQueue is the delivery of one window: the events of its views that it has not been told.
type windowQueue struct {
	d     *Delivery
	owner string
	// emit orders the batches: it is held from before a batch is taken until it has been told.
	emit sync.Mutex
	mu   sync.Mutex
	// space wakes the views that wait for room.
	space     *sync.Cond
	pending   []pendingViewEvent
	immediate int // Number of pending items that must not wait for the interval, even across batch boundaries.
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
	paused map[string]View
	// last is when the last batch began.
	last time.Time
	// armed says that a batch is due: its timer is set, or the view that found the window quiet is telling it.
	armed bool
	// timer stops the timer of the batch that is due, and is nil when there is none.
	timer func() bool
	// budget is what the window may still be told (budget.go), and level is how far its interval is widened: sourceWithinBudget, or a step over it. The budget and the timer that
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
	q.deadline = q.d.now().Add(pageIdle)
	if q.expiry == nil {
		q.expiry = q.d.afterFunc(pageIdle, q.expireOutbox)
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
	q.paused = make(map[string]View)
	for _, list := range [][]pendingViewEvent{q.outbox, q.pending} {
		for i := range list {
			q.pauseViewLocked(list[i].view)
		}
		q.dropLocked(list)
	}
	q.outbox, q.pending, q.immediate = nil, nil, 0
	q.lost = len(q.paused) != 0
	if !q.lost {
		q.paused = nil
	}
	if q.timer != nil && q.timer() {
		q.timer, q.armed = nil, false
	}
}

func (q *windowQueue) pauseViewLocked(v View) bool {
	if v.Detached() || q.paused[v.ID()] != nil {
		return false
	}
	q.paused[v.ID()] = v
	return true
}

func (q *windowQueue) canResumeLocked(requested map[string]string) bool {
	resume := false
	for id, cursor := range requested {
		v := q.paused[id]
		if v != nil && !v.Detached() {
			cursors := v.Cursors()
			if cursors.acknowledge(cursor) || sameCursor(cursor, cursors.Current) {
				resume = true
			}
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

// enqueueLocked charges the item and reports whether the caller must flush.
// An immediate item takes over a scheduled flush, but never a running one.
func (q *windowQueue) enqueueLocked(item *pendingViewEvent) bool {
	q.pending = append(q.pending, *item)
	q.bytes += item.bytes
	if item.immediate {
		q.immediate++
	}
	if q.armed {
		if item.immediate && q.timer != nil && q.timer() {
			q.timer = nil
			return true
		}
		return false
	}
	q.armed = true
	wait := q.interval() - q.d.now().Sub(q.last)
	if wait <= 0 || item.immediate {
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
	q.pending, q.outbox, q.immediate = nil, nil, 0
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
		if item.bytes > BatchBytes-bytes || !page && q.budget.need(int64(item.bytes)) > allowed-int64(bytes) {
			break
		}
		if item.immediate {
			q.immediate--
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
		wait := q.budgetDelayLocked(page)
		if q.immediate == 0 {
			wait = max(q.last.Add(q.interval()).Sub(now), wait)
		}
		if wait > 0 {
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
			if q.pending[i].event.Kind == KindChanges {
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
	if q.level.Load() == sourceWithinBudget || q.budget.bytes() < q.budget.burst/recoveryShare {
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
	q.recovering = q.d.afterFunc(q.budget.until(q.budget.burst/recoveryShare), q.recover)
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
		page := err == nil && invocation.IsBrowserPage(window)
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
		snapshotReady := slices.ContainsFunc(batch, func(item pendingViewEvent) bool {
			return item.immediate && item.event.Kind == "snapshotEnd"
		})
		if len(q.outbox) == 0 {
			q.outbox = batch
			q.watchOutboxLocked()
		} else {
			q.outbox = append(q.outbox, batch...)
			clear(batch)
		}
		q.mu.Unlock()
		q.d.notify(window, snapshotReady)
		return
	}
	events := make([]Event, len(batch))
	for i := range batch {
		events[i] = batch[i].event
	}
	q.mu.Unlock()
	// Never pass rows to an emitter that could broadcast them.
	window.DispatchWailsEvent(&application.CustomEvent{Name: EventViewData, Data: Batch{Events: events, Cursors: nil}, Sender: ""})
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

package resource

import (
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The delivery of the events of source views to the windows that own them (source_delivery.go): who is told, when, in what order, and what is let go.

// deliveryClock is the time the delivery reads and waits on, which a test moves.
type deliveryClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*deliveryTimer
}

type deliveryTimer struct {
	at      time.Time
	call    func()
	stopped bool
}

func newDeliveryClock() *deliveryClock {
	return &deliveryClock{mu: sync.Mutex{}, now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), timers: nil}
}

func (c *deliveryClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *deliveryClock) afterFunc(wait time.Duration, call func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &deliveryTimer{at: c.now.Add(wait), call: call, stopped: false}
	c.timers = append(c.timers, timer)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		pending := !timer.stopped
		timer.stopped = true
		return pending
	}
}

// advance moves the time, and runs the timers that fall due on the way in the order they fall due.
func (c *deliveryClock) advance(by time.Duration) {
	c.mu.Lock()
	until := c.now.Add(by)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *deliveryTimer
		for _, timer := range c.timers {
			if !timer.stopped && !timer.at.After(until) && (next == nil || timer.at.Before(next.at)) {
				next = timer
			}
		}
		if next == nil {
			c.now = until
			c.mu.Unlock()
			return
		}
		next.stopped = true
		c.now = next.at
		c.mu.Unlock()
		next.call()
	}
}

// deliveryWindows says which window serves each owner, as the realm of windows does: the owner that is not reached has the error the realm gives.
type deliveryWindows struct {
	mu      sync.Mutex
	windows map[string]application.Window
	failing map[string]error
}

func newDeliveryWindows() *deliveryWindows {
	return &deliveryWindows{mu: sync.Mutex{}, windows: make(map[string]application.Window), failing: make(map[string]error)}
}

func (w *deliveryWindows) WindowOf(owner string) (application.Window, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.failing[owner]; err != nil {
		return nil, err
	}
	if window, ok := w.windows[owner]; ok {
		return window, nil
	}
	return nil, invocation.ErrWindowUnavailable
}

func (w *deliveryWindows) reach(owner string, window application.Window) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.windows[owner] = window
	delete(w.failing, owner)
}

func (w *deliveryWindows) fail(owner string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failing[owner] = err
}

// deliveredWindow is a native window as Wails builds it, to the extent that a batch reaches it: through its own, and it records what it was told.
type deliveredWindow struct {
	application.Window

	mu      sync.Mutex
	batches [][]HostSourceViewEvent
	named   []string
}

func newDeliveredWindow() *deliveredWindow {
	return &deliveredWindow{Window: nil, mu: sync.Mutex{}, batches: nil, named: nil}
}

func (w *deliveredWindow) DispatchWailsEvent(event *application.CustomEvent) {
	batch, _ := event.Data.(HostSourceViewBatch)
	w.mu.Lock()
	w.batches, w.named = append(w.batches, batch.Events), append(w.named, event.Name)
	w.mu.Unlock()
}

// told lists, for each batch the window was told, the ids of the views whose events it held, in order.
func (w *deliveredWindow) told() [][]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	batches := make([][]string, len(w.batches))
	for i, events := range w.batches {
		for _, event := range events {
			batches[i] = append(batches[i], event.ViewID+"/"+event.Kind+"/"+event.Sequence)
		}
	}
	return batches
}

// deliveredPage is the page of a browser: Wails names it by a client, cannot address it, and sends what it emits to every page.
type deliveredPage struct {
	*deliveredWindow
}

func (p *deliveredPage) ClientID() string { return "page" }

func (p *deliveredPage) EmitEvent(name string, data ...any) bool {
	batch, _ := data[0].(HostSourceViewBatch)
	p.mu.Lock()
	p.batches, p.named = append(p.batches, batch.Events), append(p.named, name)
	p.mu.Unlock()
	return true
}

func viewEventOf(view, kind, sequence string) HostSourceViewEvent {
	var event HostSourceViewEvent
	event.ViewID, event.Kind, event.Sequence = view, kind, sequence
	return event
}

// deliveryUnderTest is a delivery on a clock that a test moves, with the windows a test gives it. resynced lists the owners whose views it asked to be built again.
type deliveryUnderTest struct {
	*sourceDelivery
	clock    *deliveryClock
	windows  *deliveryWindows
	mu       sync.Mutex
	resynced []string
}

func newDeliveryUnderTest() *deliveryUnderTest {
	d := &deliveryUnderTest{sourceDelivery: nil, clock: newDeliveryClock(), windows: newDeliveryWindows(), mu: sync.Mutex{}, resynced: nil}
	d.sourceDelivery = newSourceDelivery(func(owner string) {
		d.mu.Lock()
		d.resynced = append(d.resynced, owner)
		d.mu.Unlock()
	})
	d.now, d.afterFunc = d.clock.Now, d.clock.afterFunc
	d.setWindows(d.windows)
	return d
}

func (d *deliveryUnderTest) resyncs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.resynced)
}

func (d *deliveryUnderTest) queueCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.queues)
}

func noCharge() {}

func TestAWindowIsToldTheEventsOfItsOwnViewsAndNoOtherWindowIs(t *testing.T) {
	d := newDeliveryUnderTest()
	first, second := newDeliveredWindow(), newDeliveredWindow()
	d.windows.reach("window-1", first)
	d.windows.reach("window-2", second)

	d.add("window-1", viewEventOf("view-1", "snapshot", "1"), 10, noCharge)
	d.add("window-2", viewEventOf("view-2", "snapshot", "1"), 10, noCharge)
	d.add("window-1", viewEventOf("view-1b", "snapshotEnd", "1"), 10, noCharge)

	require.Equal(t, [][]string{{"view-1/snapshot/1"}}, first.told(), "the window that owns the views hears them, and the second event waits for the interval")
	require.Equal(t, [][]string{{"view-2/snapshot/1"}}, second.told(), "the other window hears its own view alone")
	require.Equal(t, []string{EventSourceViews}, second.named)
}

func TestAWindowIsToldAtMostOneBatchInAnIntervalAndNothingWaitsWhileItIsQuiet(t *testing.T) {
	d := newDeliveryUnderTest()
	window := newDeliveredWindow()
	d.windows.reach("window", window)
	require.Equal(t, 100*time.Millisecond, d.interval)

	d.add("window", viewEventOf("view", "changes", "1"), 10, noCharge)
	require.Equal(t, [][]string{{"view/changes/1"}}, window.told(), "a window that was quiet is told at once")
	require.Zero(t, d.timers())

	d.add("window", viewEventOf("view", "changes", "2"), 10, noCharge)
	d.add("window", viewEventOf("view", "changes", "3"), 10, noCharge)
	require.Len(t, window.told(), 1)
	require.Equal(t, 1, d.timers(), "what comes within the interval waits for one timer, whatever its number")
	d.clock.advance(d.interval - time.Millisecond)
	require.Len(t, window.told(), 1)
	d.clock.advance(time.Millisecond)
	require.Equal(t, [][]string{{"view/changes/1"}, {"view/changes/2", "view/changes/3"}}, window.told())
	require.Zero(t, d.timers(), "a window that has nothing to be told holds no timer")

	d.clock.advance(10 * d.interval)
	require.Zero(t, d.timers())
	d.add("window", viewEventOf("view", "changes", "4"), 10, noCharge)
	require.Len(t, window.told(), 3, "and is told at once again when it has been quiet for an interval")
}

func TestNoEventIsLeftOutOrPutOutOfOrderAndEachGivesBackWhatItHolds(t *testing.T) {
	d := newDeliveryUnderTest()
	window := newDeliveredWindow()
	d.windows.reach("window", window)
	kinds := []string{"snapshot", "reset", "status", "changes", "snapshotEnd", "reset", "status", "changes", "snapshot", "snapshotEnd"}
	var want []string
	given := 0
	for i, kind := range kinds {
		view, sequence := "view-"+string(rune('a'+i%2)), string(rune('1'+i))
		want = append(want, view+"/"+kind+"/"+sequence)
		d.add("window", viewEventOf(view, kind, sequence), 10, func() { given++ })
		if i%3 == 2 {
			d.clock.advance(d.interval)
		}
	}
	d.clock.advance(d.interval)

	var got []string
	for _, batch := range window.told() {
		got = append(got, batch...)
	}
	require.Equal(t, want, got, "every event, control events included, is told once, in the order the views made them")
	require.Equal(t, len(kinds), given, "every event gave back what it held")
	require.Zero(t, d.timers())
}

func TestABatchHoldsAtMostFourMiBAndAtLeastOneEvent(t *testing.T) {
	d := newDeliveryUnderTest()
	q := d.queueOf("window")
	q.mu.Lock()
	for i := range 3 {
		q.pending = append(q.pending, pendingViewEvent{event: viewEventOf("view", "changes", string(rune('1'+i))), bytes: sourceBatchBytes/2 + 1, done: noCharge})
	}
	first := q.takeLocked()
	q.pending, q.bytes = nil, 0
	q.pending = append(q.pending, pendingViewEvent{event: viewEventOf("view", "snapshot", "9"), bytes: 3 * sourceBatchBytes, done: noCharge})
	large := q.takeLocked()
	q.mu.Unlock()

	require.Len(t, first, 1, "two of them hold more than a batch may")
	require.Len(t, large, 1, "an event larger than a batch is told, alone, and is not held back for ever")
}

func TestAPageWithNoSocketIsToldNothingAndItsViewsAreBuiltAgainWhenItIsReachedAgain(t *testing.T) {
	d := newDeliveryUnderTest()
	d.interval = 0
	page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
	given := 0
	count := func() { given++ }

	d.windows.reach("page", page)
	d.windows.fail("page", invocation.ErrBrowserWindowPending)
	d.add("page", viewEventOf("view", "changes", "1"), 10, count)
	require.Equal(t, 1, given, "what the event held is given back, though no one was told")
	require.Empty(t, page.told())
	require.Empty(t, d.resyncs(), "nothing is built again while the page cannot hear it")

	d.windows.reach("page", page)
	d.add("page", viewEventOf("view", "changes", "2"), 10, count)
	require.Equal(t, 2, given)
	require.Empty(t, page.told(), "what a page that was lost is sent is not what it missed: it is let go, and the views are built again")
	require.Equal(t, []string{"page"}, d.resyncs())

	d.add("page", viewEventOf("view", "reset", "3"), 10, count)
	require.Equal(t, [][]string{nil}, page.told(), "a page that was built again is sent no data, only that there is something held for it")
	require.Equal(t, []string{EventSourceViews}, page.named)
	require.Equal(t, 2, given, "what is held for the page still holds the charge of its event")
	require.Equal(t, []string{"view/reset/3"}, eventsOf(d.pull("page")))
	require.Equal(t, 3, given, "and gives it back when the page has asked for it")
	require.Equal(t, []string{"page"}, d.resyncs(), "once")
}

func eventsOf(events []HostSourceViewEvent) []string {
	told := make([]string, len(events))
	for i, event := range events {
		told[i] = event.ViewID + "/" + event.Kind + "/" + event.Sequence
	}
	return told
}

// slowWindow is a native window whose first batch is slow to leave: it holds the batch until the test lets it go, and notes how many batches were being told at once.
type slowWindow struct {
	*deliveredWindow
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	mu      sync.Mutex
	now     int
	most    int
}

func (w *slowWindow) DispatchWailsEvent(event *application.CustomEvent) {
	w.mu.Lock()
	w.now++
	w.most = max(w.most, w.now)
	w.mu.Unlock()
	w.once.Do(func() {
		close(w.entered)
		<-w.release
	})
	w.deliveredWindow.DispatchWailsEvent(event)
	w.mu.Lock()
	w.now--
	w.mu.Unlock()
}

func TestABatchThatIsSlowToLeaveIsNotOvertakenByTheNextAndEachViewKeepsItsOrder(t *testing.T) {
	d := newDeliveryUnderTest()
	window := &slowWindow{deliveredWindow: newDeliveredWindow(), entered: make(chan struct{}), release: make(chan struct{}), once: sync.Once{}, mu: sync.Mutex{}, now: 0, most: 0}
	d.windows.reach("window", window)

	first := make(chan struct{})
	go func() {
		defer close(first)
		d.add("window", viewEventOf("view-a", "changes", "1"), 10, noCharge)
	}()
	<-window.entered
	d.add("window", viewEventOf("view-b", "changes", "1"), 10, noCharge)
	d.add("window", viewEventOf("view-a", "changes", "2"), 10, noCharge)

	// The interval is over while the first batch is still being told: the second is due, and must wait for the first.
	second := make(chan struct{})
	go func() {
		defer close(second)
		d.clock.advance(d.interval)
	}()
	for d.timers() != 0 {
		runtime.Gosched()
	}
	close(window.release)
	<-first
	<-second

	require.Equal(t, [][]string{{"view-a/changes/1"}, {"view-b/changes/1", "view-a/changes/2"}}, window.told(), "the batches are told in the order they were taken, and each view's events in the order it made them")
	require.Equal(t, 1, window.most, "no batch was told while another was still being told")
}

func TestAViewThatWouldTakeAWindowPastItsBoundWaitsUntilWhatIsHeldIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
		d.windows.reach("page", page)
		given := atomic.Int32{}
		count := func() { given.Add(1) }

		d.add("page", viewEventOf("view", "snapshot", "1"), sourceBatchBytes, count)
		d.add("page", viewEventOf("view", "snapshot", "2"), sourceBatchBytes, count)
		var added atomic.Bool
		go func() {
			d.add("page", viewEventOf("view", "snapshot", "3"), sourceBatchBytes, count)
			added.Store(true)
		}()
		synctest.Wait()
		require.False(t, added.Load(), "the window holds as much as it may: a view that would take it past that waits, and what its own queue holds meanwhile is bounded there")
		require.Zero(t, given.Load())

		require.Equal(t, []string{"view/snapshot/1"}, eventsOf(d.pull("page")), "the page asks for what is held for it")
		synctest.Wait()
		require.True(t, added.Load(), "and the view that waited goes on")
		require.Equal(t, int32(1), given.Load())

		d.clock.advance(d.interval)
		require.Equal(t, []string{"view/snapshot/2"}, eventsOf(d.pull("page")), "in the order the view made them, a batch at a time")
		d.clock.advance(d.interval)
		require.Equal(t, []string{"view/snapshot/3"}, eventsOf(d.pull("page")))
		require.Equal(t, int32(3), given.Load())
		require.Empty(t, d.pull("page"), "a page that asks when nothing is held is given nothing")
	})
}

func TestAPageIsSentNoDataAndReadsItsOwnEventsByAskingForThem(t *testing.T) {
	d := newDeliveryUnderTest()
	first, second := &deliveredPage{deliveredWindow: newDeliveredWindow()}, &deliveredPage{deliveredWindow: newDeliveredWindow()}
	d.windows.reach("owner-1", first)
	d.windows.reach("owner-2", second)

	d.add("owner-1", viewEventOf("view-1", "snapshot", "1"), 10, noCharge)
	d.add("owner-2", viewEventOf("view-2", "snapshot", "1"), 10, noCharge)
	d.add("owner-1", viewEventOf("view-1", "snapshotEnd", "2"), 10, noCharge)
	for _, page := range []*deliveredPage{first, second} {
		for _, batch := range page.told() {
			require.Empty(t, batch, "what is emitted for a page reaches every page and every audit session, so it carries no event")
		}
	}

	require.Equal(t, []string{"view-1/snapshot/1"}, eventsOf(d.pull("owner-1")), "the page of an owner is given the events of its owner")
	d.clock.advance(d.interval)
	require.Equal(t, []string{"view-1/snapshotEnd/2"}, eventsOf(d.pull("owner-1")))
	require.Equal(t, []string{"view-2/snapshot/1"}, eventsOf(d.pull("owner-2")), "and no page is given another's")
	require.Empty(t, d.pull("owner-1"))
	require.Empty(t, d.pull("an owner that holds nothing"))
}

func TestPagesAreToldThatEventsAreHeldByOneBareEventAtMostOnceInAnInterval(t *testing.T) {
	d := newDeliveryUnderTest()
	first, second := &deliveredPage{deliveredWindow: newDeliveredWindow()}, &deliveredPage{deliveredWindow: newDeliveredWindow()}
	d.windows.reach("owner-1", first)
	d.windows.reach("owner-2", second)
	notices := func() int { return len(first.told()) + len(second.told()) }

	d.add("owner-1", viewEventOf("view-1", "changes", "1"), 10, noCharge)
	require.Equal(t, 1, notices(), "a page that has nothing yet is told at once")
	d.add("owner-2", viewEventOf("view-2", "changes", "1"), 10, noCharge)
	d.add("owner-2", viewEventOf("view-2", "changes", "2"), 10, noCharge)
	require.Equal(t, 1, notices(), "what is held for another page, within the interval, is told with the next notice: a page hears what any page is sent")
	require.Equal(t, 2, d.timers(), "one for the notice, and one for the batch of the window that waits for its own interval")
	d.clock.advance(d.interval)
	require.Equal(t, 2, notices(), "one bare event, for every page that has something held")
	d.clock.advance(d.interval)
	require.Equal(t, 3, notices(), "and the batch that waited is held now, and its page is told")
	require.Zero(t, d.timers(), "nothing waits when nothing is held")
	d.clock.advance(10 * d.interval)
	require.Equal(t, 3, notices())
}

func TestAPageIsGivenTheEventsOfItsOwnerAndOfNoOtherAndTheHostIsAskedAsItsOwnPrincipal(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	windows := newDeliveryWindows()
	ctrl.sources.delivery.setWindows(windows)
	a, b := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	windows.reach(a.Principal().Owner(), &deliveredPage{deliveredWindow: newDeliveredWindow()})
	windows.reach(b.Principal().Owner(), &deliveredPage{deliveredWindow: newDeliveredWindow()})
	ctrl.sources.delivery.add(a.Principal().Owner(), viewEventOf("view-a", "snapshot", "1"), 10, noCharge)
	ctrl.sources.delivery.add(b.Principal().Owner(), viewEventOf("view-b", "snapshot", "1"), 10, noCharge)

	got, err := ctrl.PullSourceViewEvents(a.Context(t.Context()))
	require.NoError(t, err)
	require.Equal(t, []string{"view-a/snapshot/1"}, eventsOf(got.Events))
	got, err = ctrl.PullSourceViewEvents(a.Context(t.Context()))
	require.NoError(t, err)
	require.Empty(t, got.Events)
	got, err = ctrl.PullSourceViewEvents(testInvocationContext())
	require.NoError(t, err)
	require.Empty(t, got.Events, "the host holds no events of a window")
	got, err = ctrl.PullSourceViewEvents(b.Context(t.Context()))
	require.NoError(t, err)
	require.Equal(t, []string{"view-b/snapshot/1"}, eventsOf(got.Events))
}

// A page that cannot be reached holds nothing: what was held for it is let go, since it is built again when it can be reached, and its views are not left charged for events it will
// not ask for.
func TestWhatIsHeldForAPageThatCannotBeReachedIsLetGo(t *testing.T) {
	d := newDeliveryUnderTest()
	page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
	d.windows.reach("page", page)
	given := 0
	d.add("page", viewEventOf("view", "changes", "1"), 10, func() { given++ })
	require.Zero(t, given)

	d.windows.fail("page", invocation.ErrBrowserWindowPending)
	d.clock.advance(d.interval)
	d.add("page", viewEventOf("view", "changes", "2"), 10, func() { given++ })
	d.clock.advance(d.interval)
	require.Equal(t, 2, given, "what was held, and what could not be told, gave back what they held")
	require.Empty(t, d.pull("page"))
}

func TestAnEventOfAWindowThatWasRetiredIsLetGoAndItsDeliveryWithIt(t *testing.T) {
	d := newDeliveryUnderTest()
	d.interval = 0
	window := newDeliveredWindow()
	d.windows.reach("window", window)
	given := 0
	count := func() { given++ }

	d.add("window", viewEventOf("view", "changes", "1"), 10, count)
	require.Len(t, window.told(), 1)
	require.Equal(t, 1, d.queueCount())

	d.windows.fail("window", invocation.ErrWindowUnavailable)
	d.add("window", viewEventOf("view", "changes", "2"), 10, count)
	require.Equal(t, 2, given, "the event gave back what it held")
	require.Len(t, window.told(), 1, "and the window that is gone is told nothing more")
	require.Zero(t, d.queueCount(), "its delivery is let go: nothing is kept for a window that is gone")
	require.Zero(t, d.timers())
}

func TestAWindowThatIsRetiredWithEventsNotYetToldLetsGoOfThemAndOfTheirTimer(t *testing.T) {
	d := newDeliveryUnderTest()
	window := newDeliveredWindow()
	d.windows.reach("window", window)
	given := 0

	d.add("window", viewEventOf("view", "changes", "1"), 10, noCharge)
	d.add("window", viewEventOf("view", "changes", "2"), 10, func() { given++ })
	require.Equal(t, 1, d.timers())
	d.retire("window")

	require.Equal(t, 1, given, "what the retired window was not told gave back what it held")
	require.Zero(t, d.timers(), "and holds no timer")
	d.clock.advance(d.interval)
	require.Len(t, window.told(), 1)
}

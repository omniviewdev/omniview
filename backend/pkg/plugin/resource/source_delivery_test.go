package resource

import (
	"slices"
	"sync"
	"testing"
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
	require.Equal(t, [][]string{{"view/reset/3"}}, page.told(), "a page that was built again is told what its views make, through the one way a page is told")
	require.Equal(t, []string{EventSourceViews}, page.named)
	require.Equal(t, []string{"page"}, d.resyncs(), "once")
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

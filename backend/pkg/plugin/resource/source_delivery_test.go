package resource

import (
	"context"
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
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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

// nextTimer is when the timer that falls due first does, if there is one.
func (c *deliveryClock) nextTimer() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var next time.Time
	found := false
	for _, timer := range c.timers {
		if !timer.stopped && (!found || timer.at.Before(next)) {
			next, found = timer.at, true
		}
	}
	return next, found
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
	global [][]any
}

func (p *deliveredPage) ID() uint         { return 1 }
func (p *deliveredPage) ClientID() string { return "page" }

func (p *deliveredPage) EmitEvent(name string, data ...any) bool {
	batch, _ := data[0].(HostSourceViewBatch)
	p.mu.Lock()
	p.global = append(p.global, data)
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
	// announced lists the owners whose views the delivery asked to tell their window their status again, in order: each time what the budget of their window says of them changed.
	announced []string
	views     map[string]*sourceView
}

func newDeliveryUnderTest() *deliveryUnderTest {
	d := &deliveryUnderTest{clock: newDeliveryClock(), windows: newDeliveryWindows(), views: make(map[string]*sourceView)}
	d.sourceDelivery = newSourceDelivery(func(owner string) {
		d.mu.Lock()
		d.resynced = append(d.resynced, owner)
		d.mu.Unlock()
	}, func(owner string) {
		d.mu.Lock()
		d.announced = append(d.announced, owner)
		d.mu.Unlock()
	})
	d.now, d.afterFunc = d.clock.Now, d.clock.afterFunc
	d.setWindows(d.windows)
	return d
}

// Synthetic views start with a known cursor. Tests of the binding use real opens.
func (d *deliveryUnderTest) add(owner string, event HostSourceViewEvent, bytes int, done func()) {
	d.mu.Lock()
	v := d.views[event.ViewID]
	if v == nil {
		v = &sourceView{id: event.ViewID, owner: owner, pullCursor: "initial"}
		d.views[event.ViewID] = v
	}
	d.mu.Unlock()
	d.sourceDelivery.add(pendingViewEvent{view: v, event: event, bytes: bytes, done: done})
}

func (d *deliveryUnderTest) pageBatch(owner, id, cursor string) HostSourceViewBatch {
	return d.pull(owner, []string{id}, map[string]string{id: cursor})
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

func TestDeliverySnapshotFitsBeforeAssigningSequences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Two observations of about 2.25 MiB each under the delivery estimate.
		v := boundedSourceViewFixture(t, 384<<10, 2)
		defer v.close()
		d := newDeliveryUnderTest()
		v.session.coordinator.delivery = d.sourceDelivery
		window := newDeliveredWindow()
		d.windows.reach(v.owner, window)
		v.syncLocked("")
		v.statusLocked()
		go v.emitLoop()
		synctest.Wait()
		d.clock.advance(d.interval)
		require.Equal(t, [][]string{{"view/snapshot/1"}, {"view/snapshot/2", "view/snapshotEnd/3", "view/status/4"}}, window.told())
		require.Len(t, window.batches[0][0].Records, 1)
		require.Len(t, window.batches[1][0].Records, 1)
	})
}

func TestDeliverySnapshotWaitsForEarlierChunk(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := boundedSourceViewFixture(t, 0, 2)
		defer v.close()
		for id, member := range v.session.members {
			member.transient = 140 << 20
			v.session.members[id] = member
		}
		d := newDeliveryUnderTest()
		v.session.coordinator.delivery = d.sourceDelivery
		window := newDeliveredWindow()
		d.windows.reach(v.owner, window)
		d.add(v.owner, viewEventOf("other", "status", "1"), sourceControlBytes, noCharge)
		v.syncLocked("")
		generation := v.generation
		go v.emitLoop()
		synctest.Wait()
		for range 2 {
			d.clock.advance(d.interval)
			synctest.Wait()
		}
		require.Equal(t, [][]string{{"other/status/1"}, {"view/snapshot/1"}, {"view/snapshot/2", "view/snapshotEnd/3"}}, window.told())
		require.Equal(t, generation, window.batches[2][0].ViewGeneration)
		require.True(t, v.transientLedger.reserve(maxSourceTransientBytes))
		v.transientLedger.release(maxSourceTransientBytes)
	})
}

func TestDeliverySnapshotCannotWaitOnItsOwnQueuedChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := boundedSourceViewFixture(t, 0, 1)
		defer v.close()
		m := v.session.members["0"]
		m.transient = 140 << 20
		v.session.members["0"] = m
		d := newDeliveryUnderTest()
		v.session.coordinator.delivery = d.sourceDelivery
		window := newDeliveredWindow()
		d.windows.reach(v.owner, window)

		v.syncLocked("")
		// Before the worker starts, another frame queues a charge that only
		// this worker can release, and only after finishing the snapshot.
		v.changesLocked([]sourceMember{m}, nil)
		go v.emitLoop()
		synctest.Wait()
		for range 3 {
			d.clock.advance(d.interval)
			synctest.Wait()
		}
		var ended bool
		for _, batch := range window.batches {
			for _, event := range batch {
				if event.Kind == "snapshotEnd" {
					require.False(t, event.ViewSyncFailed)
					ended = true
				}
			}
		}
		require.True(t, ended, "the later change cannot prevent its own snapshot from finishing")
		require.True(t, v.transientLedger.reserve(maxSourceTransientBytes))
		v.transientLedger.release(maxSourceTransientBytes)
	})
}

func TestDeliveryBatchSplitsPendingEventsAtFourMiB(t *testing.T) {
	d := newDeliveryUnderTest()
	window := newDeliveredWindow()
	d.windows.reach("window", window)
	d.add("window", viewEventOf("a", "status", "1"), sourceControlBytes, noCharge)
	d.add("window", viewEventOf("a", "changes", "2"), sourceBatchBytes/2+1, noCharge)
	d.add("window", viewEventOf("a", "changes", "3"), sourceBatchBytes/2+1, noCharge)
	d.add("window", viewEventOf("a", "changes", "4"), sourceBatchBytes/2-1, noCharge)
	d.clock.advance(2 * d.interval)
	require.Equal(t, [][]string{{"a/status/1"}, {"a/changes/2"}, {"a/changes/3", "a/changes/4"}}, window.told())
}

func TestDeliveryCloseCancelsBlockedViews(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		d.windows.reach("owner", &deliveredPage{deliveredWindow: newDeliveredWindow()})
		d.add("owner", viewEventOf("held", "snapshot", "1"), sourceBatchBytes, noCharge)
		d.add("owner", viewEventOf("held", "snapshot", "2"), sourceBatchBytes, noCharge)
		d.clock.advance(d.interval)
		defer d.retire("owner")
		for range 3 {
			v := boundedSourceViewFixture(t, 0, 1)
			v.session.coordinator.delivery = d.sourceDelivery
			v.syncLocked("")
			stopped := make(chan struct{})
			go func() {
				v.emitLoop()
				close(stopped)
			}()
			synctest.Wait()
			v.close()
			synctest.Wait()
			select {
			case <-stopped:
			default:
				t.Fatal("closing a view left its worker blocked on a page that stopped pulling")
			}
			require.True(t, v.transientLedger.reserve(maxSourceTransientBytes))
			v.transientLedger.release(maxSourceTransientBytes)
		}
	})
}

func TestDeliveryRejectsSingleOversizedRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		v := boundedSourceViewFixture(t, sourceBatchBytes+1, 1)
		defer v.close()
		d := newDeliveryUnderTest()
		v.session.coordinator.delivery = d.sourceDelivery
		window := newDeliveredWindow()
		d.windows.reach(v.owner, window)
		v.syncLocked("")
		go v.emitLoop()
		synctest.Wait()
		d.clock.advance(d.interval)
		var failed bool
		for _, batch := range window.batches {
			for _, event := range batch {
				require.Empty(t, event.Records)
				if event.ViewSyncFailed {
					require.Equal(t, "RESOURCE_LIMIT", event.Status.Error.Code)
					failed = true
				}
			}
		}
		require.True(t, failed, "an indivisible row that exceeds the batch bound fails the view")
	})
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
	batch := d.pageBatch("page", "view", "initial")
	require.Equal(t, []string{"view/reset/3"}, eventsOf(batch.Events))
	require.Empty(t, d.pageBatch("page", "view", batch.Cursors["view"]))
	require.Equal(t, 3, given, "and gives it back when the page has acknowledged it")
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

func TestDeliveryInFlightBytesStayCharged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		window := &slowWindow{deliveredWindow: newDeliveredWindow(), entered: make(chan struct{}), release: make(chan struct{})}
		d.windows.reach("window", window)
		release := sync.OnceFunc(func() { close(window.release) })
		defer release()
		go d.add("window", viewEventOf("a", "snapshot", "1"), sourceBatchBytes, noCharge)
		<-window.entered
		d.add("window", viewEventOf("b", "snapshot", "1"), sourceBatchBytes, noCharge)
		var added atomic.Bool
		go func() {
			d.add("window", viewEventOf("c", "snapshot", "1"), sourceBatchBytes, noCharge)
			added.Store(true)
		}()
		synctest.Wait()
		require.False(t, added.Load(), "the batch inside DispatchWailsEvent still counts against the window")
		release()
		synctest.Wait()
		require.True(t, added.Load())
		d.clock.advance(2 * d.interval)
		require.Equal(t, [][]string{{"a/snapshot/1"}, {"b/snapshot/1"}, {"c/snapshot/1"}}, window.told())
	})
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

		first := d.pageBatch("page", "view", "initial")
		require.Equal(t, []string{"view/snapshot/1"}, eventsOf(first.Events))
		d.clock.advance(d.interval)
		synctest.Wait()
		require.False(t, added.Load(), "both the answer and what was held meanwhile still count")
		second := d.pageBatch("page", "view", first.Cursors["view"])
		require.Equal(t, []string{"view/snapshot/2"}, eventsOf(second.Events))
		synctest.Wait()
		require.True(t, added.Load(), "acknowledging the first answer lets the waiting view go on")
		require.Equal(t, int32(1), given.Load())

		d.clock.advance(d.interval)
		third := d.pageBatch("page", "view", second.Cursors["view"])
		require.Equal(t, []string{"view/snapshot/3"}, eventsOf(third.Events))
		require.Empty(t, d.pageBatch("page", "view", third.Cursors["view"]))
		require.Equal(t, int32(3), given.Load())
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

	start := d.pageBatch("owner-1", "view-1", "initial")
	require.Equal(t, []string{"view-1/snapshot/1"}, eventsOf(start.Events))
	d.clock.advance(d.interval)
	end := d.pageBatch("owner-1", "view-1", start.Cursors["view-1"])
	require.Equal(t, []string{"view-1/snapshotEnd/2"}, eventsOf(end.Events))
	require.Equal(t, []string{"view-2/snapshot/1"}, eventsOf(d.pageBatch("owner-2", "view-2", "initial").Events))
	require.Empty(t, d.pageBatch("owner-1", "view-1", end.Cursors["view-1"]))
	require.Empty(t, d.pageBatch("an owner that holds nothing", "view-2", "initial"))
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
	require.Equal(t, 4, d.timers(), "one notice, one batch waiting for its interval, one expiry per page")
	d.clock.advance(d.interval)
	require.Equal(t, 2, notices(), "one bare event, for every page that has something held")
	d.clock.advance(d.interval)
	require.Equal(t, 3, notices(), "and the batch that waited is held now, and its page is told")
	require.Equal(t, 2, d.timers(), "only the two unacknowledged pages still need timers")
	d.clock.advance(10 * d.interval)
	require.Equal(t, 3, notices())
}

func TestDeliveryPageRequiresAuthenticatedCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
		realm := invocation.NewWindowRealm(ctrl.RetireSourceOwner, invocation.WithPageSweep(func(client string) application.Window {
			if client == page.ClientID() {
				return page
			}
			return nil
		}, time.Second))
		wrapper := ServiceWrapper{Ctrl: ctrl, Realm: realm, MutationWindows: invocation.NewAuthenticatedWindows(realm)}
		ctrl.sources.delivery = newSourceDelivery(ctrl.sources.resyncOwner, ctrl.sources.announceOwner)
		ctrl.SetViewWindows(realm)
		direct := context.WithValue(t.Context(), application.WindowKey, page)
		ctx := invocation.WithPage(direct, page.ClientID())
		view, err := wrapper.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer ctrl.RetireSourceOwner(realm.ScopeForWindow(page).Principal().Owner())
		require.NoError(t, wrapper.SyncSourceView(ctx, "p1", view.ViewID))
		snapshot(sourceNextOpen(t, provider), "private")
		synctest.Wait()

		require.Equal(t, [][]any{{HostSourceViewBatch{}}}, page.global, "the global emitter gets only a bare notice")
		ids, since := []string{view.ViewID}, map[string]string{view.ViewID: view.PullCursor}
		_, err = wrapper.PullSourceViewEvents(direct, ids, since)
		require.Error(t, err, "a direct call that Wails resolved to the page is not that page")
		// Even with matching document headers, the caller needs the secret of this open.
		for _, wrong := range []map[string]string{nil, {view.ViewID: "wrong"}} {
			empty, pullErr := wrapper.PullSourceViewEvents(ctx, ids, wrong)
			require.NoError(t, pullErr)
			require.Empty(t, empty)
		}
		got, err := wrapper.PullSourceViewEvents(ctx, ids, since)
		require.NoError(t, err)
		require.Equal(t, []string{view.ViewID + "/snapshot/1"}, eventsOf(got.Events))
		require.True(t, got.Cursors[view.ViewID] != "" && got.Cursors[view.ViewID] != view.PullCursor)
		require.NoError(t, wrapper.CloseSourceView(ctx, "p1", view.ViewID))
		synctest.Wait()
		time.Sleep(sourceBatchInterval)
		synctest.Wait()
		empty, err := wrapper.PullSourceViewEvents(ctx, ids, since)
		require.NoError(t, err)
		require.Empty(t, empty, "a page that explicitly closed a view will not acknowledge any more events")
	})
}

func TestDeliveryPageCannotReplayStaleStatus(t *testing.T) {
	d := newDeliveryUnderTest()
	d.windows.reach("page", &deliveredPage{deliveredWindow: newDeliveredWindow()})
	count := "123"
	status := viewEventOf("view", "status", "1")
	status.Status = &HostSourceStatus{State: sourceStateFollowing, Count: resourcev2.Count{Kind: "exact", Value: &count}}
	d.add("page", status, sourceControlBytes, noCharge)
	offered := d.pageBatch("page", "view", "initial")
	require.Equal(t, []string{"view/status/1"}, eventsOf(offered.Events))

	// The consumer missed the reply. Advance the generation after handoff to
	// the outbox, before replay, without relying on the producer to purge it.
	v := d.views["view"]
	v.mu.Lock()
	v.deliveryRevision++
	v.mu.Unlock()
	require.Empty(t, d.pageBatch("page", "view", "initial").Events, "a replay must not reveal the old count")
}

func TestDeliveryFullPageExpiresUntilItPulls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		defer d.retire("page")
		d.windows.reach("page", &deliveredPage{deliveredWindow: newDeliveredWindow()})
		var released atomic.Int32
		done := func() { released.Add(1) }

		d.add("page", viewEventOf("view", "snapshot", "1"), sourceBatchBytes, done)
		d.add("page", viewEventOf("view", "snapshot", "2"), sourceBatchBytes, done)
		d.clock.advance(d.interval)
		first := d.pageBatch("page", "view", "initial")
		require.Equal(t, []string{"view/snapshot/1"}, eventsOf(first.Events))
		go d.add("page", viewEventOf("view", "snapshot", "3"), sourceBatchBytes, done)
		synctest.Wait()

		d.clock.advance(30*time.Second - time.Millisecond)
		require.Zero(t, released.Load(), "the answer and the next chunk still count, the third is blocked")
		require.Empty(t, d.pageBatch("page", "view", "wrong"), "an unrelated caller cannot keep the outbox alive")
		d.clock.advance(time.Millisecond)
		synctest.Wait()
		require.Equal(t, int32(3), released.Load(), "expiry must also let the blocked worker give back its charge")
		require.Zero(t, d.timers())
		d.add("page", viewEventOf("view", "changes", "4"), sourceControlBytes, done)
		require.Equal(t, int32(4), released.Load(), "a hidden page must not refill the outbox")
		require.Empty(t, d.pageBatch("page", "view", "wrong"))
		require.Empty(t, d.resyncs(), "neither a producer nor an unrelated caller can resume the page")
		require.Empty(t, d.pageBatch("page", "view", first.Cursors["view"]))
		require.Equal(t, []string{"page"}, d.resyncs(), "the first valid pull requests the authoritative snapshot")
		require.Empty(t, d.pageBatch("page", "view", first.Cursors["view"]))
		require.Equal(t, []string{"page"}, d.resyncs(), "only once")
		d.add("page", viewEventOf("view", "reset", "5"), sourceControlBytes, done)
		require.Empty(t, d.pageBatch("page", "view", "initial").Events, "resuming with the next cursor also acknowledges the old one")
		reset := d.pageBatch("page", "view", first.Cursors["view"])
		require.Equal(t, []string{"view/reset/5"}, eventsOf(reset.Events))
	})
}

type delayedPageLookup struct {
	page    application.Window
	entered chan struct{}
	resume  chan struct{}
}

func (lookup *delayedPageLookup) WindowOf(string) (application.Window, error) {
	close(lookup.entered)
	<-lookup.resume
	return lookup.page, nil
}

func TestDeliveryPageCannotRefillFromExpiredFlush(t *testing.T) {
	d := newDeliveryUnderTest()
	page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
	d.windows.reach("page", page)
	d.add("page", viewEventOf("view", "snapshot", "1"), sourceBatchBytes, noCharge)
	d.clock.advance(29 * time.Second)
	lookup := &delayedPageLookup{page: page, entered: make(chan struct{}), resume: make(chan struct{})}
	d.setWindows(lookup)
	finished := make(chan struct{})
	go func() {
		d.add("page", viewEventOf("view", "changes", "2"), sourceBatchBytes, noCharge)
		close(finished)
	}()
	<-lookup.entered
	d.clock.advance(time.Second)
	first := d.pageBatch("page", "view", "initial")
	close(lookup.resume)
	<-finished
	require.Empty(t, first.Events)
	require.Equal(t, []string{"page"}, d.resyncs())
	require.Empty(t, d.pageBatch("page", "view", "initial").Events, "a flush started before expiry cannot restore part of a discarded sequence")
	require.Zero(t, d.timers())
}

func TestDeliveryPageExpiryFollowsPullProgress(t *testing.T) {
	d := newDeliveryUnderTest()
	d.windows.reach("page", &deliveredPage{deliveredWindow: newDeliveredWindow()})
	released := 0
	done := func() { released++ }
	d.add("page", viewEventOf("view", "snapshot", "1"), sourceBatchBytes, done)
	d.add("page", viewEventOf("view", "snapshot", "2"), sourceBatchBytes, done)
	d.clock.advance(29 * time.Second)
	first := d.pageBatch("page", "view", "initial")
	d.clock.advance(29 * time.Second)
	require.Zero(t, released, "a reader making progress still owns the reply")
	second := d.pageBatch("page", "view", first.Cursors["view"])
	require.Equal(t, []string{"view/snapshot/2"}, eventsOf(second.Events))
	require.Equal(t, 1, released)
	require.Equal(t, 1, d.timers(), "one expiry while the page holds a reply")
	require.Empty(t, d.pageBatch("page", "view", second.Cursors["view"]))
	require.Equal(t, 2, released)
	require.Zero(t, d.timers(), "no timer after the last acknowledgment")
	d.clock.advance(30 * time.Second)
	require.Empty(t, d.pageBatch("page", "view", second.Cursors["view"]))
	require.Empty(t, d.resyncs())
}

func TestDeliveryHiddenPageResumesAfterLostReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		owner, ctx := rig.window(t)
		d := newDeliveryUnderTest()
		d.resync = rig.ctrl.sources.resyncOwner
		rig.ctrl.sources.delivery = d.sourceDelivery
		id := owner.Principal().Owner()
		d.windows.reach(id, &deliveredPage{deliveredWindow: newDeliveredWindow()})
		view := rig.open(ctx, t)
		session := retryTestSession(rig.ctrl, view.ViewID)
		open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(open, "first")
		synctest.Wait()
		d.clock.advance(d.interval)
		require.NotEmpty(t, d.pageBatch(id, view.ViewID, view.PullCursor).Events)

		d.clock.advance(30 * time.Second)
		upserted(open, observationsOf(open.request.Target, "next")[0])
		synctest.Wait()
		require.True(t, session.viewTransientLedger.reserve(maxSourceTransientBytes), "no page scratch remains while hidden")
		session.viewTransientLedger.release(maxSourceTransientBytes)
		require.Empty(t, d.pageBatch(id, view.ViewID, view.PullCursor).Events, "the old unacknowledged reply is gone")
		synctest.Wait()
		d.clock.advance(d.interval)
		replacement := d.pageBatch(id, view.ViewID, view.PullCursor)
		require.Len(t, replacement.Events, 3)
		require.Equal(t, "reset", replacement.Events[0].Kind)
		require.Equal(t, "snapshot", replacement.Events[1].Kind)
		require.Len(t, replacement.Events[1].Records, 2)
		require.Equal(t, "snapshotEnd", replacement.Events[2].Kind)
		require.Empty(t, d.pageBatch(id, view.ViewID, replacement.Cursors[view.ViewID]))
	})
}

func TestDeliveryPagePendingRevocation(t *testing.T) {
	for _, reason := range []string{"denied", "refused"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, nil)
				gate := rig.gate()
				owner, ctx := rig.window(t)
				d := newDeliveryUnderTest()
				rig.ctrl.sources.delivery = d.sourceDelivery
				page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
				d.windows.reach(owner.Principal().Owner(), page)
				view := rig.open(ctx, t)
				session := retryTestSession(rig.ctrl, view.ViewID)
				open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
				snapshot(open, "private")
				synctest.Wait()
				ids, since := []string{view.ViewID}, map[string]string{view.ViewID: view.PullCursor}
				if reason == "denied" {
					lost, pullErr := rig.ctrl.PullSourceViewEvents(ctx, ids, since)
					require.NoError(t, pullErr)
					require.Len(t, lost.Events[0].Records, 1)
				}
				d.clock.advance(10 * time.Millisecond)
				upserted(open, observationsOf(open.request.Target, "queued")[0])
				synctest.Wait()
				d.clock.advance(10 * time.Millisecond)
				if reason == "denied" {
					sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN"}})
				} else {
					gate.refuseType(owner, rig.target.Target.Type)
					upserted(open, observationsOf(open.request.Target, "refused")[0])
				}
				synctest.Wait()
				require.True(t, session.viewTransientLedger.reserve(maxSourceTransientBytes), "revocation releases held and queued rows before flush or pull")
				session.viewTransientLedger.release(maxSourceTransientBytes)
				d.clock.advance(d.interval - 20*time.Millisecond)
				batch, err := rig.ctrl.PullSourceViewEvents(ctx, ids, since)
				require.NoError(t, err)
				var reset bool
				for _, event := range batch.Events {
					require.Equal(t, view.ViewID, event.ViewID)
					require.Empty(t, event.Records)
					require.Empty(t, event.Upserts)
					require.Empty(t, event.Removes)
					require.Empty(t, event.MemberRevisions)
					require.True(t, event.Status == nil || sourceStatusDenied(event.Status), "ordinary status metadata must not survive revocation")
					reset = reset || event.Kind == "reset"
				}
				require.True(t, reset, "control events must still reach the page")
			})
		})
	}
}

func TestDeliveryPageReplaysLostResponse(t *testing.T) {
	d := newDeliveryUnderTest()
	page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
	d.windows.reach("page", page)
	released := 0
	d.add("page", viewEventOf("view", "snapshotEnd", "1"), sourceControlBytes, func() { released++ })
	first := d.pageBatch("page", "view", "initial")
	require.Equal(t, []string{"view/snapshotEnd/1"}, eventsOf(first.Events))
	require.Zero(t, released, "returning a pull response is not an acknowledgment")
	d.clock.advance(d.interval)
	d.add("page", viewEventOf("view", "status", "2"), sourceControlBytes, func() { released++ })
	replayed := d.pageBatch("page", "view", "initial")
	require.Equal(t, first.Events, replayed.Events, "a retry gets the same final snapshot boundary, not the next batch")
	require.Equal(t, first.Cursors["view"], replayed.Cursors["view"])
	require.Zero(t, released)
	next := d.pageBatch("page", "view", replayed.Cursors["view"])
	require.Equal(t, []string{"view/status/2"}, eventsOf(next.Events))
	require.Equal(t, 1, released)
	require.Empty(t, d.pageBatch("page", "view", "initial"), "an old cursor cannot read or acknowledge new events")
	require.Equal(t, 1, released)
	require.Empty(t, d.pageBatch("page", "view", next.Cursors["view"]))
	require.Equal(t, 2, released)
}

func TestAPageIsGivenTheEventsOfItsOwnerAndOfNoOtherAndTheHostIsAskedAsItsOwnPrincipal(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	d := newDeliveryUnderTest()
	ctrl.sources.delivery = d.sourceDelivery
	a, b := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	d.windows.reach(a.Principal().Owner(), &deliveredPage{deliveredWindow: newDeliveredWindow()})
	d.windows.reach(b.Principal().Owner(), &deliveredPage{deliveredWindow: newDeliveredWindow()})
	d.add(a.Principal().Owner(), viewEventOf("view-a", "snapshot", "1"), 10, noCharge)
	d.add(a.Principal().Owner(), viewEventOf("view-a2", "snapshot", "1"), 10, noCharge)
	d.add(b.Principal().Owner(), viewEventOf("view-b", "snapshot", "1"), 10, noCharge)
	d.clock.advance(d.interval)

	ids := []string{"view-a2", "view-b"}
	since := map[string]string{"view-a": "initial", "view-a2": "initial", "view-b": "initial"}
	got, err := ctrl.PullSourceViewEvents(a.Context(t.Context()), ids, since)
	require.NoError(t, err)
	require.Equal(t, []string{"view-a2/snapshot/1"}, eventsOf(got.Events))
	require.Len(t, got.Cursors, 1)
	got, err = ctrl.PullSourceViewEvents(a.Context(t.Context()), ids, got.Cursors)
	require.NoError(t, err)
	require.Empty(t, got)
	got, err = ctrl.PullSourceViewEvents(testInvocationContext(), ids, since)
	require.NoError(t, err)
	require.Empty(t, got, "the host holds no events of a window")
	got, err = ctrl.PullSourceViewEvents(b.Context(t.Context()), ids, since)
	require.NoError(t, err)
	require.Equal(t, []string{"view-b/snapshot/1"}, eventsOf(got.Events))
	got, err = ctrl.PullSourceViewEvents(a.Context(t.Context()), []string{"view-a"}, since)
	require.NoError(t, err)
	require.Equal(t, []string{"view-a/snapshot/1"}, eventsOf(got.Events), "the other listener's events were never taken")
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
	require.Empty(t, d.pageBatch("page", "view", "initial"))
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

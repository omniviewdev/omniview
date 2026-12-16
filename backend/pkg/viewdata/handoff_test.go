package viewdata

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// What the delivery asks of the view and of its upstream at hand-off, which an arm that is not a source session answers as a source session does (view.go), and the events that an arm
// has a rhythm of its own for.

// fakeAdmitter is the upstream of views: it answers for the recipient, counts what it was asked, and notes whether the window's queue lock was held when it was.
type fakeAdmitter struct {
	d     *deliveryUnderTest
	allow bool

	mu       sync.Mutex
	asked    int
	lockHeld bool
}

func (a *fakeAdmitter) AdmitDelivery(owner string) bool {
	q := a.d.lookup(owner)
	locked := !q.mu.TryLock()
	if !locked {
		q.mu.Unlock()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked++
	a.lockHeld = a.lockHeld || locked
	return a.allow
}

func (a *fakeAdmitter) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.asked
}

func (d *deliveryUnderTest) addFor(v *fakeView, event Event, bytes int, done func()) {
	d.Add(Item{View: v, Event: event, Bytes: bytes, Done: done})
}

func (d *deliveryUnderTest) addImmediate(owner string, event Event, bytes int) {
	d.mu.Lock()
	v := d.views[event.ViewID]
	if v == nil {
		v = &fakeView{id: event.ViewID, owner: owner, cursors: Cursors{Current: "initial"}, admitter: &fakeAdmitter{d: d, allow: true}}
		d.views[event.ViewID] = v
	}
	d.mu.Unlock()
	d.Add(Item{View: v, Event: event, Bytes: bytes, Immediate: true, Done: noCharge})
}

func answerOf(view, sequence string) Event {
	event := viewEventOf(view, "answer", sequence)
	event.Read = &ReadPayload{}
	return event
}

func TestAnImmediateEventIsToldAtOnceWithWhatWaitsAheadOfItAndInOrder(t *testing.T) {
	d := newDeliveryUnderTest()
	window := newDeliveredWindow()
	d.windows.reach("window", window)

	d.add("window", viewEventOf("list", "changes", "1"), 10, noCharge)
	d.add("window", viewEventOf("list", "changes", "2"), 10, noCharge)
	require.Equal(t, [][]string{{"list/changes/1"}}, window.told(), "the second change waits for the interval of the window")
	require.Equal(t, 1, d.timers())

	d.addImmediate("window", answerOf("answer", "1"), 10)
	require.Equal(t, [][]string{{"list/changes/1"}, {"list/changes/2", "answer/answer/1"}}, window.told(), "an arm with a rhythm of its own is not made to wait for the interval, and what waited ahead of it is told with it, in order")
	require.Zero(t, d.timers(), "the batch that waited was taken forward: no timer is left for it")

	d.add("window", viewEventOf("list", "changes", "3"), 10, noCharge)
	require.Len(t, window.told(), 2, "an event that is not immediate still waits for the interval")
	d.clock.advance(d.interval)
	require.Len(t, window.told(), 3)
	require.Zero(t, d.timers())
}

func TestAnImmediateEventStillWaitsForTheBudgetOfItsWindow(t *testing.T) {
	d := newDeliveryUnderTest()
	window := newDeliveredWindow()
	d.windows.reach("window", window)
	d.SpendBurst("window")

	d.addImmediate("window", answerOf("answer", "1"), mib)
	require.Empty(t, window.told(), "the budget holds the event back, however it is marked")
	require.Equal(t, 1, d.timers())
	d.clock.advance(249 * time.Millisecond)
	require.Empty(t, window.told(), "the MiB takes 250 ms to come back")
	d.clock.advance(time.Millisecond)
	require.Equal(t, [][]string{{"answer/answer/1"}}, window.told())
	require.Zero(t, d.timers())
}

// admissionViews are the views of a window over two upstreams, one that admits the window and one that refuses it, and one view that names no upstream. Each is given an answer that
// carries rows, and the refused one a status that carries none.
func admissionViews(d *deliveryUnderTest, done func()) (*fakeAdmitter, *fakeAdmitter) {
	admitted, refused := &fakeAdmitter{d: d, allow: true}, &fakeAdmitter{d: d, allow: false}
	views := []*fakeView{
		{id: "a", owner: "window", cursors: Cursors{Current: "a-0"}, admitter: admitted},
		{id: "b", owner: "window", cursors: Cursors{Current: "b-0"}, admitter: admitted},
		{id: "denied", owner: "window", cursors: Cursors{Current: "d-0"}, admitter: refused},
		{id: "nameless", owner: "window", cursors: Cursors{Current: "n-0"}},
	}
	for _, v := range views {
		d.addFor(v, answerOf(v.id, "1"), 10, done)
	}
	d.addFor(views[2], viewEventOf("denied", "status", "2"), 10, done)
	return admitted, refused
}

func TestTheRowsOfAnArmAreAdmittedOnceForEachUpstreamAtHandOffAndAViewThatNamesNoUpstreamIsRefused(t *testing.T) {
	d := newDeliveryUnderTest()
	window := newDeliveredWindow()
	d.windows.reach("window", window)
	released := 0
	admitted, refused := admissionViews(d, func() { released++ })
	d.clock.advance(d.interval)

	var told []string
	for _, batch := range window.told() {
		told = append(told, batch...)
	}
	require.Equal(t, []string{"a/answer/1", "b/answer/1", "denied/status/2"}, told, "a window is told the rows of the views whose upstream admits it, in order, and the status that carries none")
	require.Equal(t, 2, admitted.count(), "the upstream was asked once for the first batch, and once for the second, which held the events of two of its views")
	require.Equal(t, 1, refused.count(), "and the one that refuses, once, for the second batch, with two of its views' events in it")
	require.False(t, admitted.lockHeld || refused.lockHeld, "the host is asked with the window's queue lock released")
	require.GreaterOrEqual(t, released, 2, "what the events that were refused held was given back")
}

func TestThePageIsGivenTheRowsOfAnArmOnlyForTheUpstreamsThatAdmitItAndAViewThatNamesNoUpstreamIsRefused(t *testing.T) {
	d := newDeliveryUnderTest()
	d.windows.reach("window", &deliveredPage{deliveredWindow: newDeliveredWindow()})
	released := 0
	admitted, refused := admissionViews(d, func() { released++ })
	d.clock.advance(d.interval)

	var told []string
	for id, cursor := range map[string]string{"a": "a-0", "b": "b-0", "denied": "d-0", "nameless": "n-0"} {
		told = append(told, eventsOf(d.pageBatch("window", id, cursor).Events)...)
	}
	require.ElementsMatch(t, []string{"a/answer/1", "b/answer/1", "denied/status/2"}, told, "a page is given the rows of the views whose upstream admits it, and the status that carries none")
	require.False(t, admitted.lockHeld || refused.lockHeld, "the host is asked with the window's queue lock released")
	require.Positive(t, refused.count())
	require.GreaterOrEqual(t, released, 2, "what the events that were refused held was given back")
}

func TestAnEventThatIsRetainedOutlivesItsViewAndAnOrdinaryStatusDoesNot(t *testing.T) {
	d := newDeliveryUnderTest()
	d.interval = 0
	window := newDeliveredWindow()
	d.windows.reach("window", window)
	closed := &fakeView{id: "view", owner: "window", cursors: Cursors{Current: "initial"}, closed: true}
	released := 0
	done := func() { released++ }

	d.addFor(closed, viewEventOf("view", "status", "1"), 10, done)
	require.Empty(t, window.told(), "the status of a view that was closed is not told")
	require.Equal(t, 1, released)

	denial := viewEventOf("view", "status", "2")
	d.Add(Item{View: closed, Event: denial, Bytes: 10, Retained: true, Done: done})
	d.addFor(closed, viewEventOf("view", KindReset, "3"), 10, done)
	require.Equal(t, [][]string{{"view/status/2"}, {"view/reset/3"}}, window.told(), "a denial that the arm retained, and a reset, are told to the window of a view that was closed: it must hear them")

	rows := viewEventOf("view", "changes", "4")
	rows.Upserts = []HostRecord{{Key: "row"}}
	d.Add(Item{View: closed, Event: rows, Bytes: 10, Retained: true, Done: done})
	require.Len(t, window.told(), 2, "retention outlives the view for an event that carries no rows, and for none that does")
}

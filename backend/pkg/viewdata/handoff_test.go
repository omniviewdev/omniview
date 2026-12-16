package viewdata

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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

func TestDeliveryImmediateDrainsAcrossBatchBoundary(t *testing.T) {
	for _, deficit := range []int64{0, mib / 4} {
		t.Run(map[bool]string{true: "tokens ready", false: "short refill"}[deficit == 0], func(t *testing.T) {
			d := newDeliveryUnderTest()
			d.burst = ControlBytes + 5*mib - deficit
			window := newDeliveredWindow()
			d.windows.reach("window", window)
			upstream := &fakeAdmitter{d: d, allow: true}
			v := &fakeView{id: "view", owner: "window", admitter: upstream}
			d.addFor(v, viewEventOf(v.id, "status", "1"), ControlBytes, noCharge)
			d.addFor(v, answerOf(v.id, "2"), 3*mib, noCharge)
			d.Add(Item{View: v, Event: answerOf(v.id, "3"), Bytes: 2 * mib, Immediate: true})

			if deficit != 0 {
				wait := time.Duration(deficit) * time.Second / SustainedBytes
				d.clock.advance(wait - time.Nanosecond)
				require.Equal(t, [][]string{{"view/status/1"}, {"view/answer/2"}}, window.told())
				d.clock.advance(time.Nanosecond)
			}
			require.Equal(t, [][]string{{"view/status/1"}, {"view/answer/2"}, {"view/answer/3"}}, window.told())
			require.Equal(t, 2, upstream.count(), "each batch needs its own admission")
			require.Zero(t, d.timers())
		})
	}
}

func TestAnImmediateEventStillWaitsForTheBudgetOfItsWindow(t *testing.T) {
	d := newDeliveryUnderTest()
	window := newDeliveredWindow()
	d.windows.reach("window", window)
	q := d.queueOf("window", false)
	q.mu.Lock()
	q.budget.take(q.budget.burst)
	q.mu.Unlock()

	d.addImmediate("window", answerOf("answer", "1"), mib)
	require.Empty(t, window.told(), "the budget holds the event back, however it is marked")
	require.Equal(t, 1, d.timers())
	d.clock.advance(249 * time.Millisecond)
	require.Empty(t, window.told(), "the MiB takes 250 ms to come back")
	d.clock.advance(time.Millisecond)
	require.Equal(t, [][]string{{"answer/answer/1"}}, window.told())
	require.Zero(t, d.timers())
}

// A view may wrap its upstream afresh each time. Bound lookups so a broken
// outbox rescan fails the test instead of looping forever.
type wrappingView struct {
	*fakeView
	t       *testing.T
	lookups int
}

func (v *wrappingView) Admitter() Admitter {
	v.lookups++
	require.LessOrEqual(v.t, v.lookups, 2, "delivery kept resolving the same item")
	return &struct{ Admitter }{v.admitter}
}

func TestDeliveryNativeCannotBypassFreshAdmitterDenial(t *testing.T) {
	d := newDeliveryUnderTest()
	window := newDeliveredWindow()
	d.windows.reach("window", window)
	upstream := &fakeAdmitter{d: d}
	v := &wrappingView{fakeView: &fakeView{id: "view", owner: "window", admitter: upstream}, t: t}
	d.Add(Item{View: v, Event: answerOf(v.id, "1"), Bytes: ControlBytes})
	require.Empty(t, window.told())
	require.Equal(t, 1, upstream.count())
	require.Zero(t, d.stats().Held)
}

func TestDeliveryReadmitsStandaloneSnapshotEndAtBothSinks(t *testing.T) {
	count := "0"
	for name, event := range map[string]Event{
		"count":           {Status: &HostSourceStatus{Count: resourcev2.Count{Kind: "exact", Value: &count}}},
		"source coverage": {Status: &HostSourceStatus{Coverage: &resourcev2.SourceCoverage{Enumeration: resourcev2.EnumerationExhausted}}},
		"state coverage":  {State: &DataState{Coverage: CoveragePartial}},
		"truncation":      {State: &DataState{Coverage: CoverageUnknown, Truncated: TruncationLimit}},
		"as of":           {State: &DataState{Coverage: CoverageUnknown, AsOf: time.Unix(1, 0)}},
	} {
		event.ViewID, event.Kind, event.Sequence = "view", "snapshotEnd", "2"
		t.Run(name+"/native", func(t *testing.T) {
			d, window := newDeliveryUnderTest(), newDeliveredWindow()
			d.windows.reach("window", window)
			upstream := &fakeAdmitter{d: d, allow: true}
			v := &fakeView{id: event.ViewID, owner: "window", admitter: upstream}
			d.addFor(v, viewEventOf(v.id, "status", "1"), ControlBytes, noCharge)
			d.addFor(v, event, ControlBytes, noCharge)
			upstream.allow = false
			d.clock.advance(d.interval)
			require.Equal(t, [][]string{{"view/status/1"}}, window.told())
			require.Equal(t, 1, upstream.count())
			require.Zero(t, d.stats().Held)
		})
		t.Run(name+"/page", func(t *testing.T) {
			d := newDeliveryUnderTest()
			d.windows.reach("page", &deliveredPage{deliveredWindow: newDeliveredWindow()})
			upstream := &fakeAdmitter{d: d, allow: true}
			v := &fakeView{id: event.ViewID, owner: "page", admitter: upstream, cursors: Cursors{Current: "initial"}}
			d.addFor(v, event, ControlBytes, noCharge)
			upstream.allow = false
			require.Empty(t, d.pageBatch(v.owner, v.id, "initial"))
			require.Equal(t, 1, upstream.count())
			require.Zero(t, d.stats().Held)
		})
	}
}

func TestDeliveryPageReadmitsPinnedUpstreamOnReplay(t *testing.T) {
	d := newDeliveryUnderTest()
	d.windows.reach("page", &deliveredPage{deliveredWindow: newDeliveredWindow()})
	upstream := &fakeAdmitter{d: d, allow: true}
	v := &wrappingView{fakeView: &fakeView{id: "view", owner: "page", cursors: Cursors{Current: "initial"}, admitter: upstream}, t: t}
	d.Add(Item{View: v, Event: answerOf(v.id, "1"), Bytes: ControlBytes})
	v.admitter = &fakeAdmitter{d: d, allow: true}
	require.Equal(t, []string{"view/answer/1"}, eventsOf(d.pageBatch(v.owner, v.id, "initial").Events))
	upstream.allow = false
	require.Empty(t, d.pageBatch(v.owner, v.id, "initial"))
	require.Equal(t, 2, upstream.count())
	require.Zero(t, d.stats().Held)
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
	rows.Upserts = []ViewRecord{{Key: "row"}}
	d.Add(Item{View: closed, Event: rows, Bytes: 10, Retained: true, Done: done})
	require.Len(t, window.told(), 2, "retention outlives the view for an event that carries no rows, and for none that does")
}

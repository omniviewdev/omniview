package viewdata

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The counters of the deliveries of windows are sampled from the state that holds them (Delivery.Stats).

func TestTheDeliverySamplesWhatItHoldsAndHasUsedForEachWindowAndCountsWhatItDid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		busy, quiet := newTimedWindow(d.clock), newDeliveredWindow()
		d.windows.reach("busy", busy)
		d.windows.reach("quiet", quiet)
		go func() {
			for i := range 12 {
				d.add("busy", viewEventOf("view", "changes", strconv.Itoa(i+1)), 3*mib, noCharge)
			}
		}()
		d.add("quiet", viewEventOf("other", "status", "1"), ControlBytes, noCharge)
		synctest.Wait()
		d.run(t, 700*time.Millisecond)

		stats := d.stats()
		require.EqualValues(t, 2, stats.Windows)
		require.EqualValues(t, 1, stats.Degraded, "one window is over its budget, and the other is not")
		require.EqualValues(t, 6*mib, stats.Held, "what has been given to a window and not told: two changes are waiting")
		require.EqualValues(t, 6*mib, stats.HeldMost)
		require.Greater(t, stats.Used, int64(15*mib), "the busy window has used nearly all of its burst")
		require.LessOrEqual(t, stats.UsedMost, int64(BurstBytes))
		require.False(t, d.degraded("quiet"))
		require.Zero(t, stats.Dropped)

		d.run(t, time.Minute)
		stats = d.stats()
		require.Zero(t, stats.Held)
		require.Zero(t, stats.Degraded)
		require.Zero(t, stats.Dropped, "nothing was dropped for the budget")
		require.Zero(t, stats.Coalesced, "the budget told one change in each batch, which is more than 4 MiB can hold of 3 MiB changes")
	})
}

func TestEventsToldInOneBatchAreCountedAsCoalescedAndAResetThatBuildsAViewAgainAsARebuild(t *testing.T) {
	d := newDeliveryUnderTest()
	window := newDeliveredWindow()
	d.windows.reach("window", window)

	d.add("window", viewEventOf("view", "changes", "1"), 10, noCharge)
	require.Zero(t, d.coalesced.Load(), "a batch of one event coalesced nothing")
	for i := 2; i <= 5; i++ {
		d.add("window", viewEventOf("view", "changes", strconv.Itoa(i)), 10, noCharge)
	}
	d.clock.advance(d.interval)
	require.Equal(t, [][]string{{"view/changes/1"}, {"view/changes/2", "view/changes/3", "view/changes/4", "view/changes/5"}}, window.told())
	require.EqualValues(t, 3, d.coalesced.Load(), "four events told in one batch: three were coalesced into it")

	for sequence, reason := range []string{"overflow", "resync", "sourceReset", "closed"} {
		reset := viewEventOf("view", "reset", strconv.Itoa(sequence+6))
		reset.Reset = &HostSourceViewReset{Reason: reason, Message: ""}
		d.add("window", reset, 10, noCharge)
		d.clock.advance(d.interval)
	}
	require.EqualValues(t, 2, d.rebuilds.Load(), "the host built a view again twice: it could not keep up with it, and it was asked to; the upstream's reset and the view's close are not that")
}

func TestWhatAPageWasNotToldIsCountedAsDroppedAndAWindowThatIsToldEverythingDropsNothing(t *testing.T) {
	d := newDeliveryUnderTest()
	d.interval = 0
	page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
	d.windows.reach("page", page)
	d.windows.fail("page", invocation.ErrBrowserWindowPending)
	d.add("page", viewEventOf("page-view", "changes", "1"), 10, noCharge)
	require.EqualValues(t, 1, d.dropped.Load(), "an event that a page without a socket was not told is let go, and counted: its views are built again when it returns")
	d.windows.reach("page", page)
	d.add("page", viewEventOf("page-view", "changes", "2"), 10, noCharge)
	require.EqualValues(t, 2, d.dropped.Load(), "so is what it is sent when it can be reached again, which its views are built again instead of")
	require.Equal(t, []string{"page"}, d.resyncs())

	d.windows.fail("gone", invocation.ErrWindowUnavailable)
	d.add("gone", viewEventOf("gone-view", "changes", "1"), 10, noCharge)
	require.EqualValues(t, 2, d.dropped.Load(), "an event for a window that is gone is not counted: there is no one to tell it to")

	window := newDeliveredWindow()
	d.windows.reach("window", window)
	for i := range 20 {
		d.add("window", viewEventOf("window-view", "changes", strconv.Itoa(i+1)), 10, noCharge)
		d.clock.advance(d.interval)
	}
	require.Len(t, window.told(), 20)
	require.EqualValues(t, 2, d.dropped.Load(), "a native window is told what it is given")
}

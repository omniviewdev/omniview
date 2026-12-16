package resource

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The host's counters for source sessions and their deliveries (source_diagnostics.go) are sampled from the state that holds them.

func TestTheCountersSampleTheUpstreamsByAudienceTheirReadersAndTheLingeringOnesAndNameNoCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		rig.ctrl.boundary = invocation.NewBoundary(deliveryRules(nil))
		_, actx := rig.window(t)
		_, bctx := rig.window(t)
		agent := invocation.ForAgent("session-1")
		t.Cleanup(func() { rig.ctrl.RetireSourceOwner(agent.Principal().Owner()) })
		agentCtx := agent.Context(t.Context())

		state := rig.ctrl.sources.viewState()
		require.Empty(t, state.Upstreams, "a host that reads nothing has no upstream")
		require.Zero(t, state.Readers+state.Windows)

		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		viewAgent := rig.open(agentCtx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 2, "two windows share one upstream, and the agent has one of its own")
		for _, open := range opens {
			snapshot(open, "r1")
		}
		synctest.Wait()

		state = rig.ctrl.sources.viewState()
		require.Equal(t, map[string]int64{"person": 1, "agent": 1}, state.Upstreams, "open upstreams by the class of their audience: no session id, no window")
		require.Empty(t, state.Lingering)
		require.EqualValues(t, 3, state.Readers, "the readers of the upstreams, added")
		require.EqualValues(t, 2, state.MostReaders, "and the most one upstream has")
		require.Zero(t, state.Degraded)
		require.Zero(t, state.HeldBytes, "everything that was given to a window was told")
		require.Zero(t, state.Dropped)

		// The windows leave. The person's upstream follows its source and holds its rows, so it lingers for a reader that returns; the agent's stays, for its reader.
		require.NoError(t, rig.ctrl.CloseSourceView(actx, "p1", viewA.ViewID))
		require.NoError(t, rig.ctrl.CloseSourceView(bctx, "p1", viewB.ViewID))
		synctest.Wait()
		state = rig.ctrl.sources.viewState()
		require.Equal(t, map[string]int64{"agent": 1}, state.Upstreams)
		require.Equal(t, map[string]int64{"person": 1}, state.Lingering, "lingering upstreams, by audience")
		require.EqualValues(t, 1, state.Readers)
		require.EqualValues(t, 1, state.MostReaders)

		require.NoError(t, rig.ctrl.CloseSourceView(agentCtx, "p1", viewAgent.ViewID))
		time.Sleep(sourceSessionLinger)
		synctest.Wait()
		state = rig.ctrl.sources.viewState()
		require.Empty(t, state.Upstreams, "after the linger, and 5 s, no upstream is left")
		require.Empty(t, state.Lingering)
		require.Zero(t, state.Readers)
	})
}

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
		d.add("quiet", viewEventOf("other", "status", "1"), sourceControlBytes, noCharge)
		synctest.Wait()
		d.run(t, 700*time.Millisecond)

		stats := d.stats()
		require.EqualValues(t, 2, stats.windows)
		require.EqualValues(t, 1, stats.degraded, "one window is over its budget, and the other is not")
		require.EqualValues(t, 6*mib, stats.held, "what has been given to a window and not told: two changes are waiting")
		require.EqualValues(t, 6*mib, stats.heldMost)
		require.Greater(t, stats.used, int64(15*mib), "the busy window has used nearly all of its burst")
		require.LessOrEqual(t, stats.usedMost, int64(sourceBurstBytes))
		require.False(t, d.degraded("quiet"))
		require.Zero(t, stats.dropped)

		d.run(t, time.Minute)
		stats = d.stats()
		require.Zero(t, stats.held)
		require.Zero(t, stats.degraded)
		require.Zero(t, stats.dropped, "nothing was dropped for the budget")
		require.Zero(t, stats.coalesced, "the budget told one change in each batch, which is more than 4 MiB can hold of 3 MiB changes")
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

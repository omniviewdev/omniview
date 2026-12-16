package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// What a window's budget holds back is the window's own, and holds an event back whenever it cannot yet hold it, however long the window has been quiet. The tests of
// source_budget_test.go and source_budget_view_test.go run a window that is told a great deal; these are the two edges they leave to the timers: the event that arrives after a quiet
// interval, and two windows that read one session.

// The interval of a window says when a batch may be taken, and the budget says what it may hold. A window that has used its burst and has then been quiet for longer than its interval is
// told the next event as soon as its budget holds it, and not as soon as its interval is over.
func TestAnEventThatArrivesAfterAQuietIntervalWaitsForTheBudgetToHoldIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		window := newTimedWindow(d.clock)
		d.windows.reach("window", window)
		start := d.clock.Now()
		q := d.queueOf("window")
		q.mu.Lock()
		q.budget.take(q.budget.burst)
		q.mu.Unlock()

		// Half a second of the sustained rate has come back: 2 MiB.
		d.run(t, 500*time.Millisecond)
		d.add("window", viewEventOf("list", "snapshot", "1"), 3*mib, noCharge)
		synctest.Wait()
		require.Empty(t, window.told(), "the window has been quiet for longer than its interval, and its budget holds 2 MiB of the 3 MiB the event needs")

		d.run(t, 249*time.Millisecond)
		require.Empty(t, window.told(), "the last MiB takes 250 ms to come back")
		d.run(t, time.Millisecond)
		require.Equal(t, [][]string{{"list/snapshot/1"}}, window.told())
		require.Equal(t, []time.Time{start.Add(750 * time.Millisecond)}, window.times, "the event was told when the budget held it")
		require.False(t, d.degraded("window"), "a snapshot that waits for the budget is paced, and is no degradation")
		require.Zero(t, d.timers())
		require.Zero(t, d.dropped.Load())
	})
}

// What the budget of a window says of its views is said to the views of that window, whatever they share. Two windows read one session, which is one upstream with one set of rows: the
// window that is over its budget is told so, and the window that is not is not.
func TestTwoWindowsThatReadOneSessionAreMarkedEachByItsOwnBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		a, actx := rig.window(t)
		b, bctx := rig.window(t)
		d := newDeliveryUnderTest()
		announce := d.announce
		d.announce = func(owner string) {
			announce(owner)
			rig.ctrl.sources.announceOwner(owner)
		}
		d.resync = rig.ctrl.sources.resyncOwner
		rig.ctrl.sources.delivery = d.sourceDelivery
		windowA, windowB := newDeliveredWindow(), newDeliveredWindow()
		ownerA, ownerB := a.Principal().Owner(), b.Principal().Owner()
		d.windows.reach(ownerA, windowA)
		d.windows.reach(ownerB, windowB)

		// The first window is over its budget and has used all of its burst. The second has used none of it.
		q := d.queueOf(ownerA)
		q.mu.Lock()
		q.budget.take(q.budget.burst)
		q.mu.Unlock()
		q.level.Store(sourceOverBudget)
		d.queueOf(ownerB)

		viewA, viewB := rig.open(actx, t), rig.open(bctx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1, "the two windows read one upstream")
		require.Equal(t, 1, rig.sessions())
		snapshot(opens[0], "r0")
		synctest.Wait()
		d.run(t, time.Second)
		require.Equal(t, []bool{true}, degradedOf(statusesOf(windowA, viewA.ViewID)), "the view of the window that is over its budget says so")
		require.Equal(t, []bool{false}, degradedOf(statusesOf(windowB, viewB.ViewID)), "the view of the other window, of the same session, does not")

		// The first window's budget comes back: its view says so, and the other is told nothing.
		d.run(t, 2*time.Second)
		require.Equal(t, []bool{true, false}, degradedOf(statusesOf(windowA, viewA.ViewID)))
		require.Equal(t, []bool{false}, degradedOf(statusesOf(windowB, viewB.ViewID)))
		require.Equal(t, []string{ownerA}, d.announced, "only the views of the window whose budget changed were asked to say so")
		require.Zero(t, d.dropped.Load())
		require.Zero(t, d.timers())
	})
}

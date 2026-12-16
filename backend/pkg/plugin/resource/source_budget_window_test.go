package resource

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// What a window's budget holds back is the window's own. The tests of the delivery's budget (package viewdata) run a window that is told a great deal; this is the edge they leave to the
// views: two windows that read one session.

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
		rig.ctrl.sources.delivery = d.Delivery
		windowA, windowB := newDeliveredWindow(), newDeliveredWindow()
		ownerA, ownerB := a.Principal().Owner(), b.Principal().Owner()
		d.windows.reach(ownerA, windowA)
		d.windows.reach(ownerB, windowB)

		// The first window is over its budget and has used all of its burst. The second has used none of it.
		d.SpendBurst(ownerA)
		d.SetOverBudget(ownerA, true)
		d.SetOverBudget(ownerB, false)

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
		require.Zero(t, d.Stats().Dropped)
		require.Zero(t, d.timers())
	})
}

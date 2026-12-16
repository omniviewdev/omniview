package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The slots of a window that every arm shares (Delivery.TakeView): what a view of the graph arm takes of them, and each path that gives it back. A slot that is not given back is a window that
// can open fewer views than it may, and one that is given back twice is a window that the delivery fences as retired, so every path is counted exactly.

// slotsHeld is how many of the delivery's view slots the window holds, and -1 once the window was retired. The delivery says no more than whether it has a slot to give, so the rig asks for
// every slot that is free, counts them, and gives them back.
func (r *graphArmRig) slotsHeld(owner string) int {
	r.t.Helper()
	free := 0
	for {
		err := r.delivery.TakeView(owner)
		if err == nil {
			free++
			continue
		}
		for range free {
			r.delivery.ReleaseView(owner)
		}
		if resourcev2.ErrorCode(err) == "NOT_FOUND" {
			return -1
		}
		return viewdata.MaxWindowViews - free
	}
}

// A view holds one slot, whether it made its upstream or joined it, and every path that ends it gives that slot back once: the close of its reader (and a second close, which has no effect), and
// the lapse of its reader's access.
func TestAGraphViewTakesOneSlotAndEveryPathGivesItBackOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader, other := rig.reader(11), rig.reader(12)
		first := rig.open(reader, rig.findPods("busy"))
		joined := rig.open(reader, rig.findPods("busy"))
		require.Len(t, rig.upstreamsOf(reader), 1)
		assert.Equal(t, 2, rig.slotsHeld(reader.owner), "two views of one upstream hold a slot each")
		assert.Zero(t, rig.slotsHeld(other.owner), "the slots of another window are its own")

		require.NoError(t, rig.arm.Close(reader.ctx, first.ViewID))
		require.NoError(t, rig.arm.Close(reader.ctx, first.ViewID), "a close of a view that is gone has no effect")
		assert.Equal(t, 1, rig.slotsHeld(reader.owner), "a view gives its slot back once")

		theirs := rig.open(other, rig.findPods("busy"))
		assert.Equal(t, 1, rig.slotsHeld(other.owner))
		rig.refuse(reader.owner, true)
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(rig.arm.Sync(reader.ctx, joined.ViewID)), "a view whose reader lost its access is retired")
		assert.Zero(t, rig.slotsHeld(reader.owner), "and gives its slot back once")
		assert.Equal(t, 1, rig.slotsHeld(other.owner), "what another window holds is not touched")
		require.NoError(t, rig.arm.Close(other.ctx, theirs.ViewID))
		assert.Zero(t, rig.slotsHeld(other.owner))
	})
}

// An open that is refused holds no slot and leaves no upstream: the host's refusal of the reader, a binding that no verb serves and a window that holds as many views as it may.
func TestAGraphOpenThatIsRefusedHoldsNoSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader, refused := rig.reader(11), rig.reader(12)
		rig.refuse(refused.owner, true)
		_, err := rig.openOnly(refused, rig.findPods("busy"))
		require.Error(t, err)
		assert.Zero(t, rig.slotsHeld(refused.owner), "a reader that the host refuses holds nothing")
		assert.Empty(t, rig.upstreamsOf(refused))

		for range viewdata.MaxWindowViews - 1 {
			require.NoError(t, rig.delivery.TakeView(reader.owner), "the slots that the other arms' views hold")
		}
		kept := rig.open(reader, rig.findPods("busy"))
		_, err = rig.openOnly(reader, rig.findPods("quiet"))
		require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err))
		assert.Equal(t, viewdata.MaxWindowViews, rig.slotsHeld(reader.owner), "a refused open takes nothing")
		assert.Len(t, rig.upstreamsOf(reader), 1, "and leaves no upstream behind")

		require.NoError(t, rig.arm.Close(reader.ctx, kept.ViewID))
		assert.Equal(t, viewdata.MaxWindowViews-1, rig.slotsHeld(reader.owner), "the slot of the view that closed is the window's again, for any arm")
	})
}

// The retirement of a window ends every view of it and fences it: it holds no slot and cannot open another, and a window that is not retired is not touched. A close that follows the
// retirement gives nothing back twice.
func TestRetiringAWindowFencesItsSlotsAndTouchesNoOtherWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		gone, stays := rig.reader(11), rig.reader(12)
		views := []viewdata.Opened{rig.open(gone, rig.findPods("busy")), rig.open(gone, rig.findPods("quiet"))}
		rig.open(stays, rig.findPods("busy"))
		require.Equal(t, 2, rig.slotsHeld(gone.owner))

		rig.arm.RetireOwner(gone.owner)
		synctest.Wait()
		assert.Equal(t, -1, rig.slotsHeld(gone.owner), "the window is fenced")
		assert.Empty(t, rig.upstreamsOf(gone))
		_, err := rig.openOnly(gone, rig.findPods("busy"))
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err), "a window that was retired opens nothing")
		for _, view := range views {
			require.NoError(t, rig.arm.Close(gone.ctx, view.ViewID), "a close of a view that the retirement ended has no effect")
		}
		assert.Equal(t, -1, rig.slotsHeld(gone.owner), "and gives back nothing that was not held")
		assert.Equal(t, 1, rig.slotsHeld(stays.owner), "the other window holds what it held")
	})
}

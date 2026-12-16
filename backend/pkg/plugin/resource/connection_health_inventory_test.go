package resource

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestHealthInventoryFollowsLossNotSingleFailures(t *testing.T) {
	h := newHealthHarness(t)
	told := 0
	stop := h.ctrl.OnInventoryChange(func() { told++ })
	defer stop()

	h.refused()
	h.timers.fire(t)
	h.healthy()
	h.timers.fire(t)
	require.Zero(t, told, "a single missed check changed no listed state")

	h.refused()
	h.timers.fire(t)
	h.timers.fire(t)
	require.Equal(t, 1, told)
	h.answers(types.ConnectionStatusForbidden, nil)
	h.timers.fire(t)
	require.Equal(t, 2, told, "a different loss code changes the inventory")
	h.timers.fire(t)
	require.Equal(t, 2, told, "the same loss code does not")
}

// What the host lists as connected changes when the health checks find a loss and when they find it ended (withHealth), so the subscribers of the inventory are told then: the MCP relay lists its tools by it, and has no
// clock to find out.
func TestHealthLossAndRecoveryTellTheInventorySubscribers(t *testing.T) {
	h := newHealthHarness(t)
	told := 0
	stop := h.ctrl.OnInventoryChange(func() {
		told++
		require.True(t, h.ctrl.health.pub.TryLock(), "the subscribers are told after the order of the events is let go")
		h.ctrl.health.pub.Unlock()
		_, err := h.ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err, "and may read the inventory at once")
	})
	defer stop()

	h.refused()
	h.timers.fire(t)
	require.Zero(t, told, "one failed check is a blip, which changes nothing that is listed")
	h.timers.fire(t)
	require.Equal(t, 1, told, "the second failed check is the loss, which is told once")
	h.timers.fire(t)
	require.Equal(t, 1, told, "a loss that goes on is not told again")

	h.healthy()
	h.timers.fire(t)
	require.Equal(t, 2, told, "the first healthy check ends the loss, which is told")
	h.timers.fire(t)
	require.Equal(t, 2, told, "a healthy check of a connection that is healthy tells nothing")
}

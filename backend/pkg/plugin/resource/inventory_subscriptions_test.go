package resource

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestInventorySubscribersObserveCommittedProfilesOutsideLocks(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	native := profileTestConnection("route", "native")
	provider := connectionOverlayTestProvider(native)
	registerMockPlugin(ctrl, "plugin", provider)
	_, err := ctrl.replayConnectionProfiles(testInvocationContext(), "plugin", []types.Connection{native})
	require.NoError(t, err)
	notifications := 0
	unsubscribe := ctrl.OnInventoryChange(func() {
		notifications++
		require.True(t, ctrl.pluginsMu.TryLock())
		ctrl.pluginsMu.Unlock()
		require.True(t, ctrl.connsMu.TryLock())
		ctrl.connsMu.Unlock()
		require.True(t, ctrl.profileLocks.plugin("plugin").TryLock())
		ctrl.profileLocks.plugin("plugin").Unlock()
		require.True(t, ctrl.lifecycleMu.TryLock())
		ctrl.lifecycleMu.Unlock()
		_, err := ctrl.ListAllConnections(testInvocationContext())
		require.NoError(t, err)
	})
	_, err = ctrl.SaveConnectionProfile(testInvocationContext(), "plugin", profileTestConnection("route", "updated"), nil)
	require.NoError(t, err)
	require.Equal(t, 1, notifications)
	require.NoError(t, ctrl.RemoveConnection(testInvocationContext(), "plugin", "route"))
	require.Equal(t, 2, notifications)
	unsubscribe()
	unsubscribe()
	_, err = ctrl.ResetConnectionProfile(testInvocationContext(), "plugin", "route")
	require.NoError(t, err)
	require.Equal(t, 2, notifications)
}

// A subscriber can subscribe another one, and end its own subscription, while it is told: it is told without the lock. The new one is told of
// the next change.
func TestASubscriptionBeginsAndEndsWhileANoticeRuns(t *testing.T) {
	var inventory inventorySubscriptions
	first, second := 0, 0
	var end func()
	end = inventory.OnInventoryChange(func() {
		first++
		inventory.OnInventoryChange(func() { second++ })
		end()
	})
	inventory.notifyInventory()
	require.Equal(t, []int{1, 0}, []int{first, second})
	inventory.notifyInventory()
	require.Equal(t, []int{1, 1}, []int{first, second})
}

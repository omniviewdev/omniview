package categories

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOnlyMacOSHasTheSwitchAndItIsOff(t *testing.T) {
	require.Equal(t, false, notificationSettings("darwin")[SettingSystemNotifications].Default)
	require.Len(t, notificationGroups("darwin"), 2)
	for _, system := range []string{"linux", "windows"} {
		require.NotContains(t, notificationSettings(system), SettingSystemNotifications)
		require.Len(t, notificationGroups(system), 1)
	}
}

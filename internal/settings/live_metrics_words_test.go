package categories

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// The settings window and the menu of a page offer the same choice, and name it alike (`ui-next/shell/live-metrics`).
func TestLiveMetricsChoicesAreSaidByHowOftenTheyRead(t *testing.T) {
	setting := General.Settings[settingLiveMetrics]
	labels := make([]string, len(setting.Options))
	for i, option := range setting.Options {
		labels[i] = option.Label
	}
	require.Equal(t, []string{"Every 15 s", "Every minute", "Off"}, labels)
	require.Empty(t, setting.Description)
}

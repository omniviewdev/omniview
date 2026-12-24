//go:build ui_next

package categories

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/settings"
)

func TestNextFlavourDeclaresTheExtensionsCategory(t *testing.T) {
	for _, isDev := range []bool{false, true} {
		var ids []string
		for _, category := range Definitions(isDev) {
			ids = append(ids, category.ID)
		}
		require.Contains(t, ids, Extensions.ID)
		require.Contains(t, ids, ResourceVisuals.ID)
		require.Contains(t, ids, Graph.ID)
		require.Contains(t, ids, GraphHistory.ID)
		require.Contains(t, ids, Layout.ID)
		require.Contains(t, ids, Keymap.ID)
	}
}

func TestGraphLiveStatusIsOptIn(t *testing.T) {
	require.Equal(t, "graph", Graph.ID)
	status, ok := Graph.Settings["liveStatus"]
	require.True(t, ok)
	require.Equal(t, "liveStatus", status.ID)
	require.Equal(t, settings.Toggle, status.Type)
	require.Equal(t, false, status.Default)
	require.False(t, status.RequiresRestart)
	require.NotContains(t, GraphHistory.Settings, "liveStatus")
}

func TestACategoryAnotherBuildCannotUseIsLeftOut(t *testing.T) {
	for _, isDev := range []bool{false, true} {
		var ids []string
		for _, category := range Definitions(isDev, GraphHistory.ID, "no-such-category") {
			ids = append(ids, category.ID)
		}
		require.NotContains(t, ids, GraphHistory.ID, "a build without the history draws no category for it")
		require.Contains(t, ids, Graph.ID, "live status does not require recorded history")
		require.Contains(t, ids, ResourceVisuals.ID, "the other categories are left as they were")
		require.Contains(t, ids, Extensions.ID)
		require.Len(t, ids, len(Definitions(isDev))-1, "a name that is no category leaves nothing out")
	}
}

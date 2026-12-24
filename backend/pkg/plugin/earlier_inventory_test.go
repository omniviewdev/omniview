package plugin

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// v0.36.0 rewrites plugin_state.json at every start with the fields it declares: "installedAt" for the time, and nothing of
// the release channel or of where the package came from.
func TestInventoryKeepsOriginsThroughAStartOfVersion036(t *testing.T) {
	state, err := appstate.New(appstate.WithRoot(t.TempDir()))
	require.NoError(t, err)
	pm := &pluginManager{stateRoot: state.RootDir()}
	record := types.PluginStateRecord{
		ID:             "private",
		Metadata:       config.PluginMeta{ID: "private", Version: "1.0.0"},
		InstalledAt:    time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		ReleaseChannel: "beta",
		ArchiveProvenance: types.ArchiveProvenance{
			Kind: types.ArchiveRegistry, RegistryID: "company", RegistryURL: "https://plugins.example.test",
		},
	}
	upgraded := record
	upgraded.ID, upgraded.Metadata.ID = "upgraded", "upgraded"
	require.NoError(t, pm.writePluginStateRecords([]types.PluginStateRecord{record, upgraded}))

	asVersion036(t, pm, func(entry map[string]any) {
		if entry["id"] == "upgraded" {
			entry["metadata"] = map[string]any{"id": "upgraded", "version": "2.0.0"}
		}
	})

	read, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, read, 2)
	require.Equal(t, record.ReleaseChannel, read[0].ReleaseChannel)
	require.Equal(t, record.ArchiveProvenance, read[0].ArchiveProvenance)
	require.Equal(t, record.InstalledAt, read[0].InstalledAt)
	require.Empty(t, read[1].ArchiveProvenance, "another version is another package")

	// What this build writes itself is taken as it is, an origin it cleared included.
	read[0].ArchiveProvenance, read[0].ReleaseChannel = types.ArchiveProvenance{}, ""
	require.NoError(t, pm.writePluginStateRecords(read))
	read, err = pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Empty(t, read[0].ArchiveProvenance)
}

func asVersion036(t *testing.T, pm *pluginManager, change func(map[string]any)) {
	t.Helper()
	data, err := pm.stateRoot.ReadFile(stateFileName)
	require.NoError(t, err)
	var entries []map[string]any
	require.NoError(t, json.Unmarshal(data, &entries))
	for _, entry := range entries {
		delete(entry, "archiveInstalledAt")
		delete(entry, "releaseChannel")
		delete(entry, "archiveProvenance")
		entry["installedAt"] = "2026-03-04T05:06:07Z"
		change(entry)
	}
	data, err = json.Marshal(entries)
	require.NoError(t, err)
	require.NoError(t, pm.stateRoot.WriteFile(stateFileName, data, stateFilePerm))
}

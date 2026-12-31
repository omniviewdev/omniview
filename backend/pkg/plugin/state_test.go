package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

func newTestManagerWithAppstate(t *testing.T) *pluginManager {
	t.Helper()
	svc := appstate.NewTestService(t)
	return joined(&pluginManager{
		logger:        testLogger(t),
		pidTracker:    NewPIDTracker(svc.RootDir()),
		pluginFolders: pluginFolders{stateRoot: svc.RootDir(), pluginsRoot: svc.Plugins()},
		pluginRecords: pluginRecords{
			records: make(map[string]*types.PluginRecord),
		},
	})
}

func TestWriteAndReadJSON_RoundTrip(t *testing.T) {
	pm := newTestManagerWithAppstate(t)
	pm.records = map[string]*types.PluginRecord{
		"test-plugin": {
			ID:          "test-plugin",
			Phase:       lifecycle.PhaseRunning,
			Metadata:    config.PluginMeta{ID: "test-plugin", Name: "Test", Version: "1.0"},
			Enabled:     true,
			DevMode:     true,
			DevPath:     "/dev/path",
			InstalledAt: time.Now().Truncate(time.Second),
		},
	}

	require.NoError(t, pm.writePluginStateJSON())

	records, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, records, 1)

	r := records[0]
	assert.Equal(t, "test-plugin", r.ID)
	assert.Equal(t, lifecycle.PhaseRunning, r.Phase)
	assert.True(t, r.Enabled)
	assert.True(t, r.DevMode)
	assert.Equal(t, "/dev/path", r.DevPath)
}

func TestReadJSON_MigratesOnlyStoredBranding(t *testing.T) {
	pm := newTestManagerWithAppstate(t)
	const checksum = "bf45da0283b04ce2978a46a85609fa5651489b44448ede6c2523d6be159d28df"
	const wire = `[
		{"id":"branded","phase":"Stopped","enabled":false,"devMode":true,"devPath":"/src/branded","releaseChannel":"beta",
		 "installedAt":"2026-01-05T02:04:06Z","archiveProvenance":{"kind":"registry","registryID":"official","verifiedSHA256":"` + checksum + `"},
		 "metadata":{"id":"branded","capabilities":["ui"],"theme":{"colors":{"primary":"#123456","secondary":"#234567","tertiary":"#345678"}}}},
		{"id":"unbranded","enabled":true,"metadata":{"id":"unbranded","theme":{"colors":{"primary":"","secondary":"","tertiary":""}}}},
		{"id":"current","metadata":{"id":"current","accent":{"colors":{"primary":"#456789"}},"roles":[{"id":"outline","derive":"accent"}]}}
	]`
	var states []types.PluginStateRecord
	require.ErrorContains(t, json.Unmarshal([]byte(wire), &states), "accent", "ordinary SDK consumers must still reject retired branding")
	require.NoError(t, pm.stateRoot.WriteFile(stateFileName, []byte(wire), 0o644))

	states, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, states, 3)
	branded := states[0]
	require.Equal(t, config.PluginThemeColors{Primary: "#123456", Secondary: "#234567", Tertiary: "#345678"}, branded.Metadata.Accent.Colors)
	require.Equal(t, []string{"ui"}, branded.Metadata.Capabilities)
	require.Nil(t, branded.Metadata.Themes)
	require.Nil(t, branded.Metadata.Roles)
	require.False(t, branded.Enabled)
	require.True(t, branded.DevMode)
	require.Equal(t, "/src/branded", branded.DevPath)
	require.Equal(t, "beta", branded.ReleaseChannel)
	require.Equal(t, types.ArchiveProvenance{Kind: types.ArchiveRegistry, RegistryID: "official", VerifiedSHA256: checksum}, branded.ArchiveProvenance)
	require.True(t, branded.InstalledAt.IsZero(), "a historical load time is not an installation date")
	require.True(t, states[1].Enabled)
	require.Zero(t, states[1].ArchiveProvenance)
	require.Nil(t, states[1].Metadata.Capabilities)
	require.Equal(t, "#456789", states[2].Metadata.Accent.Colors.Primary)
	require.Len(t, states[2].Metadata.Roles, 1)
	require.Equal(t, "outline", states[2].Metadata.Roles[0].ID)

	unchanged, err := pm.stateRoot.ReadFile(stateFileName)
	require.NoError(t, err)
	if string(unchanged) != wire {
		t.Fatal("reading inventory rewrote the file")
	}
	require.NoError(t, pm.writePluginStateRecords(states))
	current, err := pm.stateRoot.ReadFile(stateFileName)
	require.NoError(t, err)
	var rewritten []types.PluginStateRecord
	require.NoError(t, json.Unmarshal(current, &rewritten), "the next ordinary write must emit only the released format")
	require.Equal(t, states, rewritten)
}

func TestReadJSON_RejectsMixedOrMalformedStoredBranding(t *testing.T) {
	for name, fields := range map[string]string{
		"ambiguous accent":     `"theme":{},"accent":{}`,
		"mixed declarations":   `"theme":{},"themes":{"families":["x.json"]}`,
		"mixed roles":          `"theme":{},"roles":[{"id":"promoted","derive":"accent"}]`,
		"wrong scope":          `"theme":{"archiveProvenance":{"kind":"registry"}}`,
		"unknown legacy color": `"theme":{"colors":{"primary":"#123456","verified":true}}`,
		"null legacy branding": `"theme":null`,
		"invalid current role": `"accent":{},"roles":null`,
		"duplicate branding":   `"theme":{},"theme":{}`,
	} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManagerWithAppstate(t)
			wire := `[{"id":"flux","metadata":{"id":"flux",` + fields + `}}]`
			require.NoError(t, pm.stateRoot.WriteFile(stateFileName, []byte(wire), 0o644))
			records, err := pm.readPluginStateJSON()
			require.Error(t, err)
			require.Nil(t, records)
		})
	}
}

func TestReadJSON_CannotMergeLegacyAndCurrentSnapshots(t *testing.T) {
	pm := newTestManagerWithAppstate(t)
	wire := `[{"id":"flux","metadata":{"id":"flux","theme":{}},"metadata":{"roles":[{"id":"promoted","derive":"accent"}]}}]`
	require.NoError(t, pm.stateRoot.WriteFile(stateFileName, []byte(wire), 0o644))
	records, err := pm.readPluginStateJSON()
	require.Error(t, err)
	require.Nil(t, records)
}

func TestReadJSON_EmptyFile(t *testing.T) {
	pm := newTestManagerWithAppstate(t)

	// Write empty JSON array.
	require.NoError(t, pm.stateRoot.WriteFile(stateFileName, []byte("[]"), 0644))

	records, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	assert.Empty(t, records)
}

func TestReadJSON_NonexistentFile(t *testing.T) {
	pm := newTestManagerWithAppstate(t)

	records, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	assert.Nil(t, records)
}

func TestReadJSON_CorruptJSON(t *testing.T) {
	pm := newTestManagerWithAppstate(t)

	require.NoError(t, pm.stateRoot.WriteFile(stateFileName, []byte("{invalid json"), 0644))

	_, err := pm.readPluginStateJSON()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parsing state file")
}

func TestWriteJSON_AtomicDoesNotCorrupt(t *testing.T) {
	pm := newTestManagerWithAppstate(t)
	pm.records = map[string]*types.PluginRecord{
		"plugin-a": {
			ID:       "plugin-a",
			Phase:    lifecycle.PhaseRunning,
			Metadata: config.PluginMeta{ID: "plugin-a"},
			Enabled:  true,
		},
	}

	// Write initial state.
	require.NoError(t, pm.writePluginStateJSON())

	// Verify the temp file was cleaned up.
	_, err := pm.stateRoot.Stat(stateFileName + ".tmp")
	assert.True(t, os.IsNotExist(err))

	// Read and verify the file is valid JSON.
	data, err := pm.stateRoot.ReadFile(stateFileName)
	require.NoError(t, err)
	assert.True(t, json.Valid(data))
}

func TestMergeAndWrite_DropsGhostEntries(t *testing.T) {
	pm := newTestManagerWithAppstate(t)

	// Create a plugin directory for "alive-plugin" only -- "ghost-plugin" has no directory.
	require.NoError(t, pm.pluginsRoot.MkdirAll("alive-plugin", 0755))

	persisted := []types.PluginStateRecord{
		{ID: "ghost-plugin", Phase: lifecycle.PhaseRunning, Enabled: true},
		{ID: "alive-plugin", Phase: lifecycle.PhaseRunning, Enabled: true},
	}

	require.NoError(t, pm.mergeAndWritePluginState(persisted))

	records, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, records, 1, "ghost entry should have been dropped")
	assert.Equal(t, "alive-plugin", records[0].ID)
}

func TestMergeAndWrite_PreservesNotLoadedWithDirectory(t *testing.T) {
	pm := newTestManagerWithAppstate(t)

	// Both plugins have directories on disk.
	require.NoError(t, pm.pluginsRoot.MkdirAll("loaded-plugin", 0755))
	require.NoError(t, pm.pluginsRoot.MkdirAll("unloaded-plugin", 0755))

	pm.records = map[string]*types.PluginRecord{
		"loaded-plugin": {
			ID:       "loaded-plugin",
			Phase:    lifecycle.PhaseRunning,
			Metadata: config.PluginMeta{ID: "loaded-plugin"},
			Enabled:  true,
		},
	}

	persisted := []types.PluginStateRecord{
		{ID: "loaded-plugin", Phase: lifecycle.PhaseRunning, Enabled: true},
		{ID: "unloaded-plugin", Phase: lifecycle.PhaseStopped, Enabled: false, DevMode: true, DevPath: "/some/path"},
	}

	require.NoError(t, pm.mergeAndWritePluginState(persisted))

	records, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, records, 2, "not-loaded entry with directory should be preserved")

	byID := make(map[string]types.PluginStateRecord)
	for _, r := range records {
		byID[r.ID] = r
	}
	assert.True(t, byID["unloaded-plugin"].DevMode)
	assert.Equal(t, "/some/path", byID["unloaded-plugin"].DevPath)
}

func TestWriteJSON_MultipleRecords(t *testing.T) {
	pm := newTestManagerWithAppstate(t)
	pm.records = map[string]*types.PluginRecord{
		"a": {ID: "a", Phase: lifecycle.PhaseRunning, Metadata: config.PluginMeta{ID: "a"}, Enabled: true},
		"b": {ID: "b", Phase: lifecycle.PhaseStopped, Metadata: config.PluginMeta{ID: "b"}, Enabled: false},
	}

	require.NoError(t, pm.writePluginStateJSON())

	records, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	assert.Len(t, records, 2)

	byID := make(map[string]types.PluginStateRecord)
	for _, r := range records {
		byID[r.ID] = r
	}
	assert.True(t, byID["a"].Enabled)
	assert.False(t, byID["b"].Enabled)
	assert.Equal(t, lifecycle.PhaseStopped, byID["b"].Phase)
}

// installPluginFixtureAt creates a plugin directory with plugin.yaml and optional binary
// at the given pluginsRoot directory.
func installPluginFixtureAt(t *testing.T, pluginsDir string, id string, caps []string, withBinary bool) {
	t.Helper()
	dir := filepath.Join(pluginsDir, id)
	require.NoError(t, os.MkdirAll(dir, 0755))

	content := "id: " + id + "\nname: " + id + "\nversion: 1.0.0\n"
	if len(caps) > 0 {
		content += "capabilities:\n"
		var capsList strings.Builder
		for _, c := range caps {
			capsList.WriteString("  - " + c + "\n")
		}
		content += capsList.String()
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(content), 0644))

	if withBinary {
		writePluginFixture(t, filepath.Join(dir, "bin"), nil)
	}
}

package plugin

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/rail"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

func railIDs(layout rail.Layout) []string {
	ids := make([]string, 0, len(layout.Entries))
	for _, entry := range layout.Entries {
		ids = append(ids, entry.ID)
	}
	return ids
}

func railEvents(rec *testRecordingEmitter) int {
	count := 0
	for _, event := range rec.getEvents() {
		if event.event == EventRailChanged {
			count++
		}
	}
	return count
}

// holdRail adds the plugins to the manager's records, installed at the days given, as the host holds them after it has listed them.
func holdRail(pm *pluginManager, days map[string]int) {
	pm.recordsMu.Lock()
	defer pm.recordsMu.Unlock()
	for id, day := range days {
		pm.records[id] = &plugintypes.PluginRecord{
			ID:          id,
			Metadata:    config.PluginMeta{ID: id, Name: id},
			InstalledAt: time.Date(2026, time.March, 1+day, 9, 0, 0, 0, time.UTC),
		}
	}
}

func newRailManager(t *testing.T) (*pluginManager, *testRecordingEmitter) {
	t.Helper()
	pm := newTestManager(t)
	rec := &testRecordingEmitter{}
	pm.emitter = rec
	return pm, rec
}

func TestRailPlacesNothingUntilTheHostHasListedItsPlugins(t *testing.T) {
	pm, rec := newRailManager(t)
	holdRail(pm, map[string]int{"b": 2, "a": 1})

	// A place made for the plugins listed so far would depend on the order they finished loading in.
	layout, err := pm.GetRailLayout()
	require.NoError(t, err)
	assert.Empty(t, layout.Entries)
	assert.Zero(t, railEvents(rec))

	pm.railSettled.Store(true)
	layout, err = pm.GetRailLayout()
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, railIDs(layout))
	assert.Equal(t, 1, railEvents(rec), "the windows are told that the order was made")

	_, err = pm.GetRailLayout()
	require.NoError(t, err)
	assert.Equal(t, 1, railEvents(rec), "an order that did not change is not told again")
}

func TestRailLeavesOutThePluginsTheProductOwns(t *testing.T) {
	pm, _ := newRailManager(t)
	pm.railSettled.Store(true)
	holdRail(pm, map[string]int{"a": 1, "core": 0})
	pm.records["core"].Origin = builtinPluginOrigin

	layout, err := pm.GetRailLayout()
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, railIDs(layout))
}

func TestRailPlacesAPluginInstalledLaterAfterTheOthers(t *testing.T) {
	pm, rec := newRailManager(t)
	pm.railSettled.Store(true)
	holdRail(pm, map[string]int{"a": 1, "b": 2})
	_, err := pm.GetRailLayout()
	require.NoError(t, err)
	_, err = pm.MoveRailEntry("b", "a")
	require.NoError(t, err)

	// Installed on an earlier day than both, and listed first: it is new to the order, so it comes after it.
	holdRail(pm, map[string]int{"z": -5})
	layout, err := pm.GetRailLayout()
	require.NoError(t, err)
	assert.Equal(t, []string{"b", "a", "z"}, railIDs(layout))
	assert.Equal(t, 3, railEvents(rec))
}

func TestRailKeepsThePlaceOfAPluginThatIsUpdatedOrReinstalled(t *testing.T) {
	pm, _ := newRailManager(t)
	pm.railSettled.Store(true)
	holdRail(pm, map[string]int{"a": 1, "b": 2, "c": 3})
	_, err := pm.GetRailLayout()
	require.NoError(t, err)
	_, err = pm.MoveRailEntry("c", "a")
	require.NoError(t, err)
	_, err = pm.SetRailEntryHidden("b", true)
	require.NoError(t, err)

	// A reload takes its record out until the plugin has started again (loader.go), and a reinstall is a new install, with a new time.
	pm.recordsMu.Lock()
	delete(pm.records, "c")
	pm.recordsMu.Unlock()
	during, err := pm.GetRailLayout()
	require.NoError(t, err)
	assert.Equal(t, []string{"c", "a", "b"}, railIDs(during))

	holdRail(pm, map[string]int{"c": 90})
	after, err := pm.GetRailLayout()
	require.NoError(t, err)
	assert.Equal(t, []string{"c", "a", "b"}, railIDs(after))
	assert.True(t, after.Entries[2].Hidden)
}

func TestRailMoveAndHideAreKeptAndToldToTheWindows(t *testing.T) {
	pm, rec := newRailManager(t)
	pm.railSettled.Store(true)
	holdRail(pm, map[string]int{"a": 1, "b": 2, "c": 3})
	_, err := pm.GetRailLayout()
	require.NoError(t, err)
	told := railEvents(rec)

	layout, err := pm.MoveRailEntry("c", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, railIDs(layout), "already last")
	assert.Equal(t, told, railEvents(rec), "a move that changes nothing tells nothing")

	layout, err = pm.MoveRailEntry("a", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"b", "c", "a"}, railIDs(layout))
	layout, err = pm.SetRailEntryHidden("c", true)
	require.NoError(t, err)
	assert.True(t, layout.Entries[1].Hidden)
	assert.Equal(t, told+2, railEvents(rec))

	_, err = pm.MoveRailEntry("nope", "")
	require.ErrorIs(t, err, rail.ErrUnknown)
	_, err = pm.SetRailEntryHidden("nope", true)
	require.ErrorIs(t, err, rail.ErrUnknown)
	assert.Equal(t, told+2, railEvents(rec), "a refusal tells nothing")
}

func TestRailOrderIsOneForTheHostAcrossARestart(t *testing.T) {
	svc := appstate.NewTestService(t)
	first := joined(&pluginManager{emitter: &testRecordingEmitter{}, pluginFolders: pluginFolders{stateRoot: svc.RootDir()}, pluginRecords: pluginRecords{records: map[string]*plugintypes.PluginRecord{}}})
	first.railSettled.Store(true)
	holdRail(first, map[string]int{"a": 1, "b": 2})
	_, err := first.GetRailLayout()
	require.NoError(t, err)
	_, err = first.MoveRailEntry("b", "a")
	require.NoError(t, err)
	_, err = first.SetRailEntryHidden("a", true)
	require.NoError(t, err)

	second := joined(&pluginManager{emitter: &testRecordingEmitter{}, pluginFolders: pluginFolders{stateRoot: svc.RootDir()}, pluginRecords: pluginRecords{records: map[string]*plugintypes.PluginRecord{}}})
	layout, err := second.GetRailLayout()
	require.NoError(t, err, "before the host has listed its plugins the kept order is answered as it is")
	assert.Equal(t, []string{"b", "a"}, railIDs(layout))
	assert.True(t, layout.Entries[1].Hidden)
}

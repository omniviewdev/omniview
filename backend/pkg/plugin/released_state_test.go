package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// testdata/released/v0.36.0-plugin_state.json is the state file that v0.36.0's own writer made for the three released manifests beside it: Kubernetes turned off, AWS linked to a source tree.
func releasedState(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "released", "v0.36.0-plugin_state.json"))
	require.NoError(t, err)
	return data
}

func statesByID(states []plugintypes.PluginStateRecord) map[string]plugintypes.PluginStateRecord {
	byID := make(map[string]plugintypes.PluginStateRecord, len(states))
	for _, state := range states {
		byID[state.ID] = state
	}
	return byID
}

func TestTheStateFileOfTheReleasedHostKeepsWhatAPersonChose(t *testing.T) {
	pm := newTestManager(t)
	require.NoError(t, pm.stateRoot.WriteFile(stateFileName, releasedState(t), 0o644))

	states, err := pm.readPluginStateJSON()

	require.NoError(t, err)
	byID := statesByID(states)
	require.Len(t, byID, 3)
	assert.False(t, byID["kubernetes"].Enabled)
	assert.True(t, byID["aws"].DevMode)
	assert.Equal(t, "/Users/dev/omniview-plugin-aws", byID["aws"].DevPath)
	assert.Equal(t, "#326CE5", byID["kubernetes"].Metadata.Accent.Colors.Primary)
	assert.Equal(t, []string{"ui", "settings"}, byID["flux"].Metadata.Capabilities)
}

func TestAStateEntryThatListsADependencyKeepsItsChoicesWithoutTheMember(t *testing.T) {
	pm := newTestManager(t)
	require.NoError(t, pm.stateRoot.WriteFile(stateFileName, []byte(`[{"id":"acme","phase":"Stopped","enabled":false,"devMode":true,"devPath":"/src/acme",
		"metadata":{"id":"acme","version":"1.2.0","dependencies":["other"],"schema_version":2,"components":{"resource":[{"name":"x"}]},"sdk_protocol_version":1}}]`), 0o644))

	states, err := pm.readPluginStateJSON()

	require.NoError(t, err)
	require.Len(t, states, 1)
	assert.Equal(t, "acme", states[0].ID)
	assert.Equal(t, "1.2.0", states[0].Metadata.Version)
	assert.False(t, states[0].Enabled)
	assert.Equal(t, "/src/acme", states[0].DevPath)
}

func TestAStateFileThatCannotBeReadIsCopiedBesideItBeforeTheFoldersReplaceIt(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = t.Context()
	sink := &logtest.RecordingSink{}
	pm.logger = logging.New(logging.Config{Name: "state", Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug)})
	installPluginFixture(t, pm, "acme", []string{"ui"}, false)
	const damaged = `[{"id":"acme","enabled":false`
	require.NoError(t, pm.stateRoot.WriteFile(stateFileName, []byte(damaged), 0o644))

	states, err := pm.startupStates(pm.pluginsRoot.ResolvePath(""))

	require.NoError(t, err)
	require.Contains(t, statesByID(states), "acme", "the folders say what is installed")
	copies, err := filepath.Glob(pm.stateRoot.ResolvePath(stateFileName + ".unreadable-*"))
	require.NoError(t, err)
	require.Len(t, copies, 1)
	kept, err := os.ReadFile(copies[0])
	require.NoError(t, err)
	assert.Equal(t, damaged, string(kept))
	var named int
	for _, record := range sink.Records() {
		if record.Level != logging.LevelWarn {
			continue
		}
		for _, field := range record.Fields {
			if fmt.Sprint(field.Value) == filepath.Base(copies[0]) {
				named++
			}
		}
	}
	assert.Equal(t, 1, named, "one line names the copy")
}

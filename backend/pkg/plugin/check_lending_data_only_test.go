package plugin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const lentChecksMeta = `id: rules
name: Rules
version: 1.0.0
capabilities: [checks]
min_ide_version: 0.37.0
checks:
  packs: [checks/rules.yaml]
`

const lentChecksOwner = `id: demo
name: Widgets
version: 1.0.0
capabilities: [resource]
exports:
  connections:
    operations: [catalog, get, enumerate]
    resource_types: [widget, cog]
`

const lentChecksRequires = `requires:
  connections:
    - plugin: demo
      operations: [catalog, enumerate]
      resource_types: [widget]
      optional: true
`

// A plugin of only checks has no process. What its checks are lent comes of the two manifests alone, and one that asks
// nothing is lent nothing.
func TestAPluginOfOnlyChecksIsLentWhatItsManifestAsks(t *testing.T) {
	for name, meta := range map[string]string{"asks": lentChecksMeta + lentChecksRequires, "asks nothing": lentChecksMeta} {
		t.Run(name, func(t *testing.T) {
			asks := strings.Contains(meta, "requires:")
			pm := newTestManager(t)
			pm.sharing = &sharingState{resources: lendingController{}, processes: map[string]*sharingProcess{}}
			engine := newPackEngine(t, pm)
			writeBundleFile(t, pm.pluginsRoot.ResolvePath("demo"), pluginMetaFile, lentChecksOwner)
			var declared config.PluginMeta
			require.NoError(t, declared.Load(strings.NewReader(lentChecksOwner)))
			owner := newLoadRecord("demo", declared, nil)
			owner.Phase, owner.StateMachine = lifecycle.PhaseRunning, nil
			pm.records["demo"] = owner
			dir := pm.pluginsRoot.ResolvePath("rules")
			writeBundleFile(t, dir, pluginMetaFile, meta)
			writeBundleFile(t, dir, "checks/rules.yaml", widgetCheckPack)

			info, err := pm.LoadPlugin("rules", nil)
			require.NoError(t, err)
			require.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
			require.Nil(t, pm.records["rules"].Backend, "nothing is started for it")
			packFindings(t, pm, engine)
			require.Len(t, engine.Targets("rules"), 1, "its check is loaded")

			lending := LendingOf(pm, "rules", "demo")
			require.True(t, lending.Running)
			assert.Equal(t, asks, lending.Grant.Allows("enumerate", "widget"), "what a lent check is judged by")
			assert.False(t, lending.Grant.Allows("enumerate", "cog"), "a type it did not ask")
			assert.False(t, lending.Grant.Allows("get", "widget"), "an operation it did not ask")
			if asks {
				assert.Equal(t, "demo", lending.Requirement.Plugin)
				assert.Equal(t, []string{"rules"}, BorrowersOf(pm, "demo"))
			} else {
				assert.Empty(t, lending.Requirement.Plugin)
				assert.Empty(t, BorrowersOf(pm, "demo"))
			}

			require.NoError(t, pm.UnloadPlugin("rules"))
			assert.False(t, LendingOf(pm, "rules", "demo").Running)
		})
	}
}

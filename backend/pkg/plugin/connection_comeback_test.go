package plugin

import (
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// goneController is told of the plugins whose connections end, and what process ran then.
type goneController struct {
	trackingController
	pm   *pluginManager
	told []string
}

func (c *goneController) PluginGone(pluginID string, died bool) {
	c.pm.recordsMu.RLock()
	running := c.pm.records[pluginID].Backend != nil
	c.pm.recordsMu.RUnlock()
	switch {
	case !running:
		c.told = append(c.told, "too late")
	case died:
		c.told = append(c.told, "died")
	default:
		c.told = append(c.told, "loaded again")
	}
}

func (c *goneController) PluginTurnedOff(string) { c.told = append(c.told, "turned off") }

// The connections of a plugin are noted before anything of it ends, or nobody could say which were on.
func TestTheConnectionsOfAPluginAreNotedBeforeItEnds(t *testing.T) {
	for name, tc := range map[string]struct {
		end  func(*pluginManager, plugintypes.PluginBackend) error
		want string
	}{
		"its process died": {func(pm *pluginManager, process plugintypes.PluginBackend) error {
			pm.HandlePluginCrash("fixture-plugin", process)
			return nil
		}, "died"},
		"a reload": {func(pm *pluginManager, _ plugintypes.PluginBackend) error {
			_, err := pm.ReloadPlugin("fixture-plugin")
			return err
		}, "loaded again"},
		"an update": {func(pm *pluginManager, _ plugintypes.PluginBackend) error {
			previous := pm.records["fixture-plugin"].ToStateRecord()
			if err := pm.beginArchivePersistence("fixture-plugin"); err != nil {
				return err
			}
			stage, err := pm.pluginsRoot.MkdirTemp(".archive-fixture-plugin-")
			if err != nil {
				return err
			}
			candidate := filepath.Join(stage, "candidate")
			if err = pm.pluginsRoot.MkdirAll(candidate, 0o700); err != nil {
				return err
			}
			if err = pm.pluginsRoot.WriteFile(filepath.Join(candidate, "plugin.yaml"), []byte("id: fixture-plugin\nname: Fixture\nversion: 2.0.0\ncapabilities: [signals]\n"), 0o600); err != nil {
				return err
			}
			next, err := parseMetadataFromPluginPath(pm.pluginsRoot.ResolvePath(candidate))
			if err != nil {
				return err
			}
			recovery, err := pm.prepareArchiveRecovery("fixture-plugin", stage, &previous, *next)
			if err != nil {
				return err
			}
			return pm.unloadArchivePlugin(recovery)
		}, "loaded again"},
		"a person turned it off": {func(pm *pluginManager, _ plugintypes.PluginBackend) error {
			_, err := pm.SetPluginEnabled("fixture-plugin", false)
			return err
		}, "turned off"},
		"it is unloaded": {func(pm *pluginManager, _ plugintypes.PluginBackend) error {
			return pm.UnloadPlugin("fixture-plugin")
		}, "turned off"},
		"a new build takes its place": {func(pm *pluginManager, _ plugintypes.PluginBackend) error {
			return pm.unloadForReinstall("fixture-plugin", UnloadReloaded, false)
		}, "loaded again"},
		"it is uninstalled": {func(pm *pluginManager, _ plugintypes.PluginBackend) error {
			return pm.unloadForReinstall("fixture-plugin", UnloadUninstalled, false)
		}, "turned off"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pm, _ := signalsManager(t)
				pm.ctx = t.Context()
				gone := &goneController{pm: pm}
				pm.connfullControllers[capability.Resource] = gone
				first, _ := newSignalsProcess()
				second, _ := newSignalsProcess()
				servedBy(pm, first, second)
				_, err := pm.LoadPlugin("fixture-plugin", nil)
				require.NoError(t, err)

				require.NoError(t, tc.end(pm, first))

				require.NotEmpty(t, gone.told)
				require.Equal(t, tc.want, gone.told[0])
			})
		})
	}
}

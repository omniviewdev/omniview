package plugin

import (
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
		"a person turned it off": {func(pm *pluginManager, _ plugintypes.PluginBackend) error {
			return pm.UnloadPlugin("fixture-plugin")
		}, ""},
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

				if tc.want == "" {
					require.Empty(t, gone.told)
					return
				}
				require.NotEmpty(t, gone.told)
				require.Equal(t, tc.want, gone.told[0])
			})
		})
	}
}

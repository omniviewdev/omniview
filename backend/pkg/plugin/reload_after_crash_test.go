package plugin

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// closingController closes a provider of the plugin when the plugin is shut down, as the resource controller does.
type closingController struct {
	trackingController
	fails error
}

func (c *closingController) OnPluginShutdown(string, config.PluginMeta) error { return c.fails }

// closingPlugin is a running plugin whose provider answers its close with fails, and the log of its manager.
func closingPlugin(t *testing.T, fails error) (*pluginManager, *signalsProcess, *observer.ObservedLogs) {
	t.Helper()
	pm, _ := signalsManager(t)
	recorded := newManagerRecordingBackend()
	pm.logger = logging.New(logging.Config{
		Name:    "omniview",
		Backend: recorded,
		Level:   logging.NewLevelController(logging.LevelDebug),
	})
	first, _ := newSignalsProcess()
	second, _ := newSignalsProcess()
	servedBy(pm, first, second)
	_, err := pm.LoadPlugin("fixture-plugin", nil)
	require.NoError(t, err)
	pm.connfullControllers[capability.Resource] = &closingController{fails: fails}
	return pm, first, recorded.logs
}

// A process that is dead is shut down: that its provider cannot be asked to close is no failure of what stops the plugin.
func TestADeadPluginIsShutDown(t *testing.T) {
	for name, stop := range map[string]func(*pluginManager) error{
		"reload":      func(pm *pluginManager) error { _, err := pm.ReloadPlugin("fixture-plugin"); return err },
		"retry":       func(pm *pluginManager) error { _, err := pm.RetryFailedPlugin("fixture-plugin"); return err },
		"unload":      func(pm *pluginManager) error { return pm.UnloadPlugin("fixture-plugin") },
		"turn it off": func(pm *pluginManager) error { _, err := pm.SetPluginEnabled("fixture-plugin", false); return err },
	} {
		for _, phase := range []lifecycle.PluginPhase{lifecycle.PhaseRunning, lifecycle.PhaseFailed} {
			t.Run(name+", "+string(phase), func(t *testing.T) {
				pm, process, _ := closingPlugin(t, resourcev2.NewError("UNAVAILABLE", ""))
				process.dead.Store(true)
				pm.records["fixture-plugin"].Phase = phase
				require.NoError(t, stop(pm))
			})
		}
	}
}

// What else fails while a dead plugin is shut down is still a failure, and so is a living one that cannot be closed. The log says why.
func TestAReloadThatFailsLogsItsCause(t *testing.T) {
	for name, tc := range map[string]struct {
		dead bool
		code string
	}{"the plugin lives": {false, "UNAVAILABLE"}, "it is dead, and something else failed": {true, "CONFLICT"}} {
		t.Run(name, func(t *testing.T) {
			pm, process, logs := closingPlugin(t, resourcev2.NewError(tc.code, ""))
			process.dead.Store(tc.dead)
			_, err := pm.ReloadPlugin("fixture-plugin")
			require.Error(t, err)
			failed := logs.FilterMessage("plugin reload failed")
			require.Equal(t, tc.code, failed.FilterLevelExact(zapcore.ErrorLevel).All()[0].ContextMap()["causeClass"])
			said := failed.FilterLevelExact(zapcore.DebugLevel).All()
			require.Len(t, said, 1)
			require.Contains(t, said[0].ContextMap()[telemetryutil.LogKeyErrorText], "shutdown resource")
		})
	}
}

// A provider is out of reach a moment before the host knows that its process has ended.
func TestAPluginThatDiesWhileItIsShutDownIsShutDown(t *testing.T) {
	pm, process, _ := closingPlugin(t, resourcev2.NewError("UNAVAILABLE", ""))
	timer := time.AfterFunc(50*time.Millisecond, func() { process.dead.Store(true) })
	defer timer.Stop()
	_, err := pm.ReloadPlugin("fixture-plugin")
	require.NoError(t, err)
}

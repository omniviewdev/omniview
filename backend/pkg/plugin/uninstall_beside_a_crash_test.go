package plugin

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// An uninstall copies the record of its plugin under recordsMu, as SetPluginEnabled does, and writes it so: a crash that is reported meanwhile
// changes it, and the list reads it. A copy or a write without the lock is red only with -race, and not in each round.
func TestAnUninstallBesideACrashEndsAsAnUninstall(t *testing.T) {
	for name, end := range map[string]struct {
		before func(t *testing.T, pm *pluginManager)
		after  func(t *testing.T, pm *pluginManager, err error)
	}{
		"it succeeds": {
			before: func(*testing.T, *pluginManager) {},
			after: func(t *testing.T, pm *pluginManager, err error) {
				t.Helper()
				require.NoError(t, err)
				require.Empty(t, pm.ListPlugins())
				require.False(t, pm.Installed("alpha"))
			},
		},
		"it cannot erase": {
			before: func(_ *testing.T, pm *pluginManager) {
				observer := newUninstallObserverStub()
				observer.err = errors.New("store offline")
				pm.connlessControllers[capability.Exec] = observer
			},
			after: func(t *testing.T, pm *pluginManager, err error) {
				t.Helper()
				require.Error(t, err)
				listed := pm.ListPlugins()
				require.Len(t, listed, 1)
				require.Equal(t, string(lifecycle.PhaseFailed), listed[0].Phase)
				require.Contains(t, listed[0].LastError, "could not erase")
			},
		},
		"the place of the plugin is taken": {
			before: func(t *testing.T, pm *pluginManager) {
				t.Helper()
				_, err := pm.prepareUninstallRecovery("alpha", pm.records["alpha"])
				require.NoError(t, err)
				require.NoError(t, pm.pluginsRoot.Rename("alpha", "moved"))
				require.NoError(t, pm.pluginsRoot.MkdirAll("alpha", 0o700))
			},
			after: func(t *testing.T, pm *pluginManager, err error) {
				t.Helper()
				require.Error(t, err)
				listed := pm.ListPlugins()
				require.Len(t, listed, 1)
				require.Contains(t, listed[0].LastError, "pending uninstall recovery at")
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			for range 20 {
				pm := loadedAlpha(t)
				ctx, cancel := context.WithCancel(t.Context())
				pm.ctx = ctx
				end.before(t, pm)
				var calls sync.WaitGroup
				var err error
				calls.Go(func() { pm.reportCrash("alpha") })
				calls.Go(func() { pm.ListPlugins() })
				calls.Go(func() {
					defer cancel() // The crash does not wait to start the plugin again.
					_, err = pm.UninstallPlugin("alpha")
				})
				calls.Wait()
				end.after(t, pm, err)
			}
		})
	}
}

// shutdownHook is a controller that calls stops while its plugin is stopped.
type shutdownHook struct {
	*uninstallObserverStub
	stops func()
}

func (h *shutdownHook) OnPluginShutdown(string, config.PluginMeta) error { h.stops(); return nil }

// A release can be refused, and remembered, while the uninstall stops the plugin.
func TestAFailedUninstallKeepsWhatTheRecordCameToHold(t *testing.T) {
	pm := loadedAlpha(t)
	hook := &shutdownHook{uninstallObserverStub: newUninstallObserverStub(), stops: func() { pm.rememberUnfit("alpha", "2.0.0", "sum", "newer") }}
	hook.err = errors.New("store offline")
	pm.connlessControllers[capability.Exec] = hook
	_, err := pm.UninstallPlugin("alpha")
	require.Error(t, err)
	require.Len(t, pm.records["alpha"].UnfitReleases, 1)
}

func loadedAlpha(t *testing.T) *pluginManager {
	t.Helper()
	pm := newTestManager(t)
	pm.ctx = t.Context()
	pm.connfullControllers[capability.Resource] = &idRefusingController{}
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]any{"resource": struct{}{}}}), nil
	}
	installPluginFixture(t, pm, "alpha", []string{"resource"}, true)
	_, err := pm.LoadPlugin("alpha", nil)
	require.NoError(t, err)
	return pm
}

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

// A plugin whose uninstall is not finished cannot start, and only the uninstall can finish it: a retry leaves it listed, with its error.
func TestAReloadLeavesAPluginWhoseUninstallIsNotFinishedListed(t *testing.T) {
	for name, reload := range personReloads() {
		t.Run(name, func(t *testing.T) {
			pm := loadedAlpha(t)
			observer := newUninstallObserverStub()
			observer.err = errors.New("store offline")
			pm.connlessControllers[capability.Exec] = observer
			failed, err := pm.UninstallPlugin("alpha")
			require.Error(t, err)

			_, err = reload(pm, "alpha")
			require.ErrorContains(t, err, "complete the pending uninstall")
			listed := pm.ListPlugins()
			require.Len(t, listed, 1)
			require.Equal(t, failed.Phase, listed[0].Phase)
			require.Equal(t, failed.LastError, listed[0].LastError)

			observer.err = nil
			_, err = pm.UninstallPlugin("alpha")
			require.NoError(t, err)
			require.Empty(t, pm.ListPlugins())
			recovery, err := pm.readUninstallRecovery("alpha")
			require.NoError(t, err)
			require.Nil(t, recovery)
		})
	}
}

// A marker that cannot be read says that an uninstall may be owed. The next start moves it aside. Until then the plugin is left as it is.
func TestAReloadDoesNotStopAPluginWhoseUninstallMarkerCannotBeRead(t *testing.T) {
	pm := loadedAlpha(t)
	require.NoError(t, pm.stateRoot.WriteFile(uninstallRecoveryName("alpha"), []byte("{"), 0o600))
	_, err := pm.ReloadPlugin("alpha")
	require.ErrorContains(t, err, "Invalid pending plugin uninstall")
	listed := pm.ListPlugins()
	require.Len(t, listed, 1)
	require.Equal(t, string(lifecycle.PhaseRunning), listed[0].Phase)
}

// An uninstall writes its marker without the lifecycle lock, so it can come after a reload has looked for one.
func TestAnUninstallThatBeginsWithinAReloadFindsThePluginListed(t *testing.T) {
	pm := loadedAlpha(t)
	recorder := &reloadHook{whenReloaded: func() {
		_, err := pm.prepareUninstallRecovery("alpha", pm.records["alpha"])
		require.NoError(t, err)
	}}
	pm.emitter = recorder
	_, err := pm.ReloadPlugin("alpha")
	require.ErrorContains(t, err, "complete the pending uninstall")
	require.Equal(t, toldOf("alpha", "reloaded", "failed"), toldUnloaded(t, recorder.getEvents()))
	listed := pm.ListPlugins()
	require.Len(t, listed, 1)
	require.Equal(t, string(lifecycle.PhaseFailed), listed[0].Phase)
	_, err = pm.UninstallPlugin("alpha")
	require.NoError(t, err)
	require.Empty(t, pm.ListPlugins())
}

// reloadHook is an emitter that calls whenReloaded once, where a reload has stopped the plugin and has not begun to load it.
type reloadHook struct {
	testRecordingEmitter
	once         sync.Once
	whenReloaded func()
}

func (h *reloadHook) Emit(event string, data ...any) {
	h.testRecordingEmitter.Emit(event, data...)
	if event != EventUnloaded {
		return
	}
	if told, ok := data[0].(UnloadedPayload); ok && told.Cause == UnloadReloaded {
		h.once.Do(h.whenReloaded)
	}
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

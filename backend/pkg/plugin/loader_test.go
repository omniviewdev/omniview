package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// newTestManager creates a pluginManager suitable for unit tests with
// a backendFactory seam and a temp plugin directory.
func newTestManager(t *testing.T) *pluginManager {
	t.Helper()
	pm, _ := newTestManagerWithState(t)
	return pm
}

// newTestManagerWithState is newTestManager and also returns the state service
// the manager's roots belong to, for a test that holds the store and data roots a
// controller holds.
func newTestManagerWithState(t *testing.T) (*pluginManager, *appstate.Service) {
	t.Helper()
	svc := appstate.NewTestService(t)

	return &pluginManager{
		logger:              testLogger(t),
		stateRoot:           svc.RootDir(),
		pluginsRoot:         svc.Plugins(),
		records:             make(map[string]*plugintypes.PluginRecord),
		extensionsOff:       extensionStartupDisabled(),
		connlessControllers: make(map[capability.Capability]plugintypes.Controller),
		connfullControllers: make(map[capability.Capability]plugintypes.LifecycleController),
		managers:            make(map[string]plugintypes.PluginManager),
		pidTracker:          NewPIDTracker(svc.RootDir()),
		pluginOpsLocks:      make(map[string]*sync.Mutex),
		emitter:             testNoopEmitter{},
	}, svc
}

// reportCrash makes the report that a controller makes of the process the manager holds for the plugin now.
func (pm *pluginManager) reportCrash(id string) {
	pm.recordsMu.RLock()
	var backend plugintypes.PluginBackend
	if record := pm.records[id]; record != nil {
		backend = record.Backend
	}
	pm.recordsMu.RUnlock()
	pm.HandlePluginCrash(id, backend)
}

// installPluginFixture creates a plugin directory with plugin.yaml and optional binary.
func installPluginFixture(t *testing.T, pm *pluginManager, id string, caps []string, withBinary bool) {
	t.Helper()
	pluginsDir := pm.pluginsRoot.ResolvePath("")
	installPluginFixtureAt(t, pluginsDir, id, caps, withBinary)
}

func TestValidateForLoadRejectsInvalidConnectionDeclarations(t *testing.T) {
	meta := config.PluginMeta{
		ID: "consumer",
		Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{{
			Plugin: "consumer", Operations: []string{"get"}, ResourceTypes: []string{"type"},
		}}},
	}
	for _, devMode := range []bool{false, true} {
		require.Error(t, validateForLoad(meta.ID, meta, t.TempDir(), devMode))
	}
}

func TestLoadPlugin_NotFound(t *testing.T) {
	pm := newTestManager(t)

	_, err := pm.LoadPlugin("nonexistent", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

func TestLoadPlugin_MetadataMissing(t *testing.T) {
	pm := newTestManager(t)
	require.NoError(t, pm.pluginsRoot.MkdirAll("no-meta", 0755))

	_, err := pm.LoadPlugin("no-meta", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "metadata")
}

func TestLoadPlugin_AlreadyRunning_Idempotent(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "running-plugin", []string{"ui"}, false)

	// Pre-populate a running record.
	pm.records["running-plugin"] = &plugintypes.PluginRecord{
		ID:    "running-plugin",
		Phase: lifecycle.PhaseRunning,
		Metadata: config.PluginMeta{
			ID:      "running-plugin",
			Name:    "running-plugin",
			Version: "1.0.0",
		},
		Enabled: true,
	}

	info, err := pm.LoadPlugin("running-plugin", nil)
	require.NoError(t, err)
	assert.Equal(t, "running-plugin", info.ID)
}

func TestLoadPlugin_AlreadyStarting_Returns409(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "starting-plugin", []string{"ui"}, false)

	pm.records["starting-plugin"] = &plugintypes.PluginRecord{
		ID:    "starting-plugin",
		Phase: lifecycle.PhaseStarting,
	}

	_, err := pm.LoadPlugin("starting-plugin", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "starting")
}

func TestLoadPlugin_UIOnly_Succeeds(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "ui-plugin", []string{"ui"}, false)

	// UI plugins need assets directory.
	require.NoError(t, os.MkdirAll(filepath.Join(pm.pluginsRoot.ResolvePath("ui-plugin"), "assets"), 0755))

	info, err := pm.LoadPlugin("ui-plugin", nil)
	require.NoError(t, err)
	assert.Equal(t, "ui-plugin", info.ID)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	assert.True(t, info.Enabled)
}

func TestLoadPlugin_BackendPlugin_ViaFactory(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "backend-plugin", []string{"resource"}, true)

	factoryCalled := false
	pm.backendFactory = func(_ config.PluginMeta, _ string) (plugintypes.PluginBackend, error) {
		factoryCalled = true
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
			Providers: map[string]interface{}{"resource": "mock"},
		}), nil
	}

	info, err := pm.LoadPlugin("backend-plugin", nil)
	require.NoError(t, err)
	assert.True(t, factoryCalled)
	assert.Equal(t, "backend-plugin", info.ID)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
}

func TestLoadPlugin_NoBinary_FailsValidation(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "no-binary", []string{"resource"}, false)

	_, err := pm.LoadPlugin("no-binary", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "validation")
}

func TestLoadPlugin_DevMode_SkipsUIValidation(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "dev-plugin", []string{"resource", "ui"}, true)

	pm.backendFactory = func(_ config.PluginMeta, _ string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{}), nil
	}

	// Dev mode only validates binary, not UI assets.
	info, err := pm.LoadPlugin("dev-plugin", &LoadPluginOptions{
		DevMode:     true,
		DevModePath: "/dev/src",
	})
	require.NoError(t, err)
	assert.True(t, info.DevMode)
	assert.Equal(t, "/dev/src", info.DevPath)
}

func TestReloadPlugin_NotLoaded_Error(t *testing.T) {
	pm := newTestManager(t)

	_, err := pm.ReloadPlugin("nonexistent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not currently loaded")
}

func TestUnloadPlugin_NotLoaded_Idempotent(t *testing.T) {
	pm := newTestManager(t)

	err := pm.UnloadPlugin("nonexistent")
	assert.NoError(t, err)
}

func TestUnloadPlugin_Running_Stops(t *testing.T) {
	pm := newTestManager(t)

	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{})
	pm.records["test"] = &plugintypes.PluginRecord{
		ID:       "test",
		Phase:    lifecycle.PhaseRunning,
		Metadata: config.PluginMeta{ID: "test"},
		Backend:  backend,
	}

	err := pm.UnloadPlugin("test")
	require.NoError(t, err)
	assert.NotContains(t, pm.records, "test")
}

func TestLoadPlugin_ExistingState_Applied(t *testing.T) {
	pm := newTestManager(t)
	// Dev mode with backend caps requires a binary.
	installPluginFixture(t, pm, "state-plugin", []string{"resource"}, true)

	pm.backendFactory = func(_ config.PluginMeta, _ string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{}), nil
	}

	info, err := pm.LoadPlugin("state-plugin", &LoadPluginOptions{
		ExistingState: &plugintypes.PluginStateRecord{
			ID:      "state-plugin",
			Enabled: true,
			DevMode: true,
			DevPath: "/existing/path",
		},
	})
	require.NoError(t, err)
	assert.True(t, info.DevMode)
	assert.Equal(t, "/existing/path", info.DevPath)
}

func TestLoadPlugin_PreviousFailedRecord_Removed(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "failed-plugin", []string{"ui"}, false)
	require.NoError(t, os.MkdirAll(filepath.Join(pm.pluginsRoot.ResolvePath("failed-plugin"), "assets"), 0755))

	// Pre-populate a failed record.
	pm.records["failed-plugin"] = &plugintypes.PluginRecord{
		ID:    "failed-plugin",
		Phase: lifecycle.PhaseFailed,
	}

	info, err := pm.LoadPlugin("failed-plugin", nil)
	require.NoError(t, err)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
}

func TestReloadPlugin_ReloadsSuccessfully(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "reload-test", []string{"ui"}, false)
	require.NoError(t, os.MkdirAll(filepath.Join(pm.pluginsRoot.ResolvePath("reload-test"), "assets"), 0755))

	// First load.
	_, err := pm.LoadPlugin("reload-test", nil)
	require.NoError(t, err)
	pm.records["reload-test"].ReleaseChannel = "stable"

	// Reload.
	info, err := pm.ReloadPlugin("reload-test")
	require.NoError(t, err)
	assert.Equal(t, "reload-test", info.ID)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	assert.Equal(t, "stable", info.ReleaseChannel)
	assert.Equal(t, "stable", pm.records["reload-test"].ReleaseChannel)
}

func TestInstalledDateSurvivesStartupAndReload(t *testing.T) {
	pm := catalogManager(t, []CatalogEntry{{
		Metadata:       config.PluginMeta{ID: "bundled", Version: "1.0.0", Capabilities: []string{"ui"}},
		FrontendModule: "bundled",
	}})
	for _, id := range []string{"archive", "adopted", "legacy"} {
		installPluginFixture(t, pm, id, []string{"ui"}, false)
		require.NoError(t, pm.pluginsRoot.MkdirAll(id+"/assets", 0755))
	}
	installed := time.Date(2026, time.January, 5, 2, 4, 6, 0, time.UTC)
	require.NoError(t, pm.stateRoot.WriteFile(stateFileName, []byte(`[
		{"id":"archive","enabled":true,"archiveInstalledAt":"2026-01-05T02:04:06Z"},
		{"id":"legacy","enabled":true,"installedAt":"2026-01-05T02:04:06Z"},
		{"id":"bundled","enabled":true,"installedAt":"2026-01-05T02:04:06Z"}
	]`), 0600))

	require.NoError(t, pm.Initialize(context.Background()))
	for _, test := range []struct {
		id   string
		date time.Time
	}{{"archive", installed}, {"adopted", time.Time{}}, {"legacy", time.Time{}}, {"bundled", time.Time{}}} {
		info, err := pm.GetPlugin(test.id)
		require.NoError(t, err)
		assert.Equal(t, test.date, info.InstalledAt, "startup inventory for %s", test.id)
		info, err = pm.ReloadPlugin(test.id)
		require.NoError(t, err)
		assert.Equal(t, test.date, info.InstalledAt, "reloaded inventory for %s", test.id)
	}
	states, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	for _, state := range states {
		if state.ID == "archive" {
			assert.Equal(t, installed, state.InstalledAt)
		} else {
			assert.True(t, state.InstalledAt.IsZero(), "%s has no installation date", state.ID)
		}
	}
}

func TestReloadPlugin_PublishesRunningAfterReplacement(t *testing.T) {
	for _, origin := range []string{"external", "builtin"} {
		t.Run(origin, func(t *testing.T) {
			var pm *pluginManager
			if origin == "builtin" {
				pm = catalogManager(t, []CatalogEntry{{
					Metadata:       config.PluginMeta{ID: "reload-events", Version: "1.0.0", Capabilities: []string{"ui"}},
					FrontendModule: "reload-events",
				}})
				require.NoError(t, pm.Initialize(context.Background()))
			} else {
				pm = newTestManager(t)
				installPluginFixture(t, pm, "reload-events", []string{"ui"}, false)
				require.NoError(t, os.MkdirAll(filepath.Join(pm.pluginsRoot.ResolvePath("reload-events"), "assets"), 0755))
			}
			emitter := &testRecordingEmitter{}
			pm.emitter = emitter

			_, err := pm.LoadPlugin("reload-events", nil)
			require.NoError(t, err)
			previous := pm.records["reload-events"].StateMachine
			_, err = pm.ReloadPlugin("reload-events")
			require.NoError(t, err)
			require.NotSame(t, previous, pm.records["reload-events"].StateMachine)

			var phases []lifecycle.PluginPhase
			for _, event := range emitter.getEvents() {
				if event.event != EventStateChange {
					continue
				}
				require.Len(t, event.data, 1)
				payload, ok := event.data[0].(StateChangePayload)
				require.True(t, ok)
				require.Equal(t, "reload-events", payload.PluginID)
				phases = append(phases, payload.To)
			}
			require.GreaterOrEqual(t, len(phases), 3)
			require.Equal(t, lifecycle.PhaseRunning, phases[0], "initial activation must publish readiness")
			require.Equal(t, lifecycle.PhaseRunning, phases[len(phases)-1], "replacement must restore consumer readiness")
			for _, phase := range phases[1 : len(phases)-1] {
				require.Equal(t, lifecycle.PhaseStopped, phase)
			}
		})
	}
}

func TestCreateBackend_UsesFactory(t *testing.T) {
	pm := newTestManager(t)

	called := false
	pm.backendFactory = func(meta config.PluginMeta, location string) (plugintypes.PluginBackend, error) {
		called = true
		assert.Equal(t, "test-meta", meta.ID)
		assert.Equal(t, "/some/location", location)
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{}), nil
	}

	backend, err := pm.createBackend("test", config.PluginMeta{ID: "test-meta"}, "/some/location")
	require.NoError(t, err)
	assert.True(t, called)
	assert.NotNil(t, backend)
}

func TestInitPlugin_NilRecord(t *testing.T) {
	pm := newTestManager(t)

	err := pm.initPlugin(nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil")
}

func TestStartPlugin_NilRecord(t *testing.T) {
	pm := newTestManager(t)

	err := pm.startPlugin(nil, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil")
}

func TestStopPlugin_NilRecord(t *testing.T) {
	pm := newTestManager(t)

	err := pm.stopPlugin(nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil")
}

func TestShutdownPlugin_NilRecord(t *testing.T) {
	pm := newTestManager(t)

	err := pm.shutdownPlugin("test", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nil")
}

// ---------------------------------------------------------------------------
// Dev plugin state persistence tests
// ---------------------------------------------------------------------------

func TestDevInstall_StatePersistsDevModeFields(t *testing.T) {
	pm := newTestManager(t)
	installPluginFixture(t, pm, "dev-persist", []string{"resource", "ui"}, true)

	pm.backendFactory = func(_ config.PluginMeta, _ string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{}), nil
	}

	// Simulate what InstallInDevMode does: load with dev mode opts.
	_, err := pm.LoadPlugin("dev-persist", &LoadPluginOptions{
		DevMode:     true,
		DevModePath: "/dev/src",
	})
	require.NoError(t, err)

	// Write state (InstallInDevMode calls this after LoadPlugin).
	require.NoError(t, pm.writePluginStateJSON())

	// Read it back and verify dev fields survived serialization.
	records, err := pm.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, records, 1)

	r := records[0]
	assert.Equal(t, "dev-persist", r.ID)
	assert.True(t, r.DevMode, "DevMode should be persisted as true")
	assert.Equal(t, "/dev/src", r.DevPath, "DevPath should be persisted")
	assert.True(t, r.Enabled, "Enabled should be true")
}

func TestDevPlugin_SurvivesRestart(t *testing.T) {
	svc := appstate.NewTestService(t)

	// --- Session 1: install a dev plugin and persist state ---
	pm1 := &pluginManager{
		logger:              testLogger(t),
		stateRoot:           svc.RootDir(),
		pluginsRoot:         svc.Plugins(),
		records:             make(map[string]*plugintypes.PluginRecord),
		connlessControllers: make(map[capability.Capability]plugintypes.Controller),
		connfullControllers: make(map[capability.Capability]plugintypes.LifecycleController),
		managers:            make(map[string]plugintypes.PluginManager),
		pidTracker:          NewPIDTracker(svc.RootDir()),
		pluginOpsLocks:      make(map[string]*sync.Mutex),
	}

	installPluginFixtureAt(t, svc.Plugins().ResolvePath(""), "dev-restart", []string{"resource", "ui"}, true)

	pm1.backendFactory = func(_ config.PluginMeta, _ string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{}), nil
	}

	_, err := pm1.LoadPlugin("dev-restart", &LoadPluginOptions{
		DevMode:     true,
		DevModePath: "/dev/restart/src",
	})
	require.NoError(t, err)
	require.NoError(t, pm1.writePluginStateJSON())

	// --- Session 2: simulate restart with a new manager ---
	pm2 := &pluginManager{
		logger:              testLogger(t),
		stateRoot:           svc.RootDir(),
		pluginsRoot:         svc.Plugins(),
		records:             make(map[string]*plugintypes.PluginRecord),
		connlessControllers: make(map[capability.Capability]plugintypes.Controller),
		connfullControllers: make(map[capability.Capability]plugintypes.LifecycleController),
		managers:            make(map[string]plugintypes.PluginManager),
		pidTracker:          NewPIDTracker(svc.RootDir()),
		pluginOpsLocks:      make(map[string]*sync.Mutex),
		emitter:             testNoopEmitter{},
	}
	pm2.backendFactory = func(_ config.PluginMeta, _ string) (plugintypes.PluginBackend, error) {
		return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{}), nil
	}

	// Replay what Initialize does: read state, build lookup, load with ExistingState.
	states, err := pm2.readPluginStateJSON()
	require.NoError(t, err)
	require.Len(t, states, 1)

	stateByID := make(map[string]plugintypes.PluginStateRecord)
	for _, s := range states {
		stateByID[s.ID] = s
	}

	state, ok := stateByID["dev-restart"]
	require.True(t, ok, "dev-restart should be in persisted state")
	assert.True(t, state.DevMode)
	assert.Equal(t, "/dev/restart/src", state.DevPath)

	info, err := pm2.LoadPlugin("dev-restart", &LoadPluginOptions{
		ExistingState: &state,
	})
	require.NoError(t, err)
	assert.True(t, info.DevMode, "DevMode should survive restart")
	assert.Equal(t, "/dev/restart/src", info.DevPath, "DevPath should survive restart")
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
}

func TestInitialize_DoesNotLoseFailedPluginState(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = context.Background()

	// Persisted state: a dev plugin that was previously running.
	persistedStates := []plugintypes.PluginStateRecord{
		{
			ID:      "dev-lost",
			Phase:   lifecycle.PhaseRunning,
			Enabled: true,
			DevMode: true,
			DevPath: "/dev/lost/src",
		},
	}

	// Create the plugin directory with metadata but NO binary.
	// This causes LoadPlugin to fail validation for dev mode.
	installPluginFixture(t, pm, "dev-lost", []string{"resource", "ui"}, false)

	// Replay what Initialize does: read state, build lookup, attempt load.
	stateByID := make(map[string]plugintypes.PluginStateRecord)
	for _, s := range persistedStates {
		stateByID[s.ID] = s
	}

	state := stateByID["dev-lost"]
	_, err := pm.LoadPlugin("dev-lost", &LoadPluginOptions{ExistingState: &state})
	require.Error(t, err, "LoadPlugin should fail (missing binary)")

	// Now call mergeAndWritePluginState -- this is what Initialize does.
	// It should preserve the failed plugin's state.
	require.NoError(t, pm.mergeAndWritePluginState(persistedStates))

	// Read state file after merge.
	records, err := pm.readPluginStateJSON()
	require.NoError(t, err)

	// The dev-lost plugin failed to load, but its state should still be preserved.
	found := false
	for _, r := range records {
		if r.ID == "dev-lost" {
			found = true
			assert.True(t, r.DevMode, "DevMode should be preserved for failed plugin")
			assert.Equal(t, "/dev/lost/src", r.DevPath, "DevPath should be preserved for failed plugin")
			break
		}
	}
	assert.True(t, found, "Failed plugin state should still be in the state file")
}

// trackingController records each lifecycle call for assertions.
type trackingController struct {
	mu         sync.Mutex
	initCalls  []string
	startCalls []string
	stopCalls  []string
	shutCalls  []string
}

func (tc *trackingController) OnPluginInit(pluginID string, _ config.PluginMeta) {
	tc.mu.Lock()
	tc.initCalls = append(tc.initCalls, pluginID)
	tc.mu.Unlock()
}
func (tc *trackingController) OnPluginStart(pluginID string, _ config.PluginMeta, _ plugintypes.PluginBackend) error {
	tc.mu.Lock()
	tc.startCalls = append(tc.startCalls, pluginID)
	tc.mu.Unlock()
	return nil
}
func (tc *trackingController) OnPluginStop(pluginID string, _ config.PluginMeta) error {
	tc.mu.Lock()
	tc.stopCalls = append(tc.stopCalls, pluginID)
	tc.mu.Unlock()
	return nil
}
func (tc *trackingController) OnPluginShutdown(pluginID string, _ config.PluginMeta) error {
	tc.mu.Lock()
	tc.shutCalls = append(tc.shutCalls, pluginID)
	tc.mu.Unlock()
	return nil
}
func (tc *trackingController) OnPluginDestroy(_ string, _ config.PluginMeta) error { return nil }
func (tc *trackingController) ListPlugins() ([]string, error)                      { return nil, nil }
func (tc *trackingController) HasPlugin(_ string) bool                             { return false }

// capDetectingBackend is a mock backend that reports detected capabilities.
type capDetectingBackend struct {
	version int
	caps    []string
}

func (b *capDetectingBackend) Dispense(string) (interface{}, error) { return nil, nil }
func (b *capDetectingBackend) Healthy() bool                        { return true }
func (b *capDetectingBackend) Stop() error                          { return nil }
func (b *capDetectingBackend) Kill()                                {}
func (b *capDetectingBackend) Exited() bool                         { return false }
func (b *capDetectingBackend) NegotiatedVersion() int               { return b.version }
func (b *capDetectingBackend) DetectCapabilities() ([]string, error) {
	return b.caps, nil
}

func TestStartPlugin_SettingsNotCalledTwice(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = context.Background()

	settingsCtrl := &trackingController{}
	execCtrl := &trackingController{}
	pm.connlessControllers[capability.Settings] = settingsCtrl
	pm.connlessControllers[capability.Exec] = execCtrl

	// Settings is declared after exec but must be hydrated first and only once.
	backend := &capDetectingBackend{
		version: plugintypes.CurrentProtocolVersion,
		caps:    []string{"exec", "settings"},
	}

	record := &plugintypes.PluginRecord{
		ID:       "test",
		Phase:    lifecycle.PhaseStarting,
		Metadata: config.PluginMeta{ID: "test", Name: "test", Capabilities: []string{"exec", "settings"}},
	}

	err := pm.startPlugin(record, backend)
	require.NoError(t, err)

	settingsCtrl.mu.Lock()
	defer settingsCtrl.mu.Unlock()
	assert.Len(t, settingsCtrl.startCalls, 1, "settings OnPluginStart should be called exactly once")

	execCtrl.mu.Lock()
	defer execCtrl.mu.Unlock()
	assert.Len(t, execCtrl.startCalls, 1, "exec OnPluginStart should be called exactly once")
}

func TestStartPlugin_DoesNotStartUndeclaredSettings(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = context.Background()
	settings := &trackingController{}
	exec := &trackingController{}
	pm.connlessControllers[capability.Settings] = settings
	pm.connlessControllers[capability.Exec] = exec
	backend := &capDetectingBackend{version: plugintypes.CurrentProtocolVersion, caps: []string{"exec"}}
	record := &plugintypes.PluginRecord{ID: "test", Phase: lifecycle.PhaseStarting, Metadata: config.PluginMeta{ID: "test", Capabilities: []string{"exec"}}}
	require.NoError(t, pm.startPlugin(record, backend))
	settings.mu.Lock()
	defer settings.mu.Unlock()
	require.Empty(t, settings.startCalls, "settings startup must follow declared capability support")
	exec.mu.Lock()
	defer exec.mu.Unlock()
	require.Len(t, exec.startCalls, 1)
}

func TestStopPlugin_SettingsNotCalledTwice(t *testing.T) {
	pm := newTestManager(t)

	settingsCtrl := &trackingController{}
	pm.connlessControllers[capability.Settings] = settingsCtrl
	pm.connlessControllers[capability.Exec] = &trackingController{}

	record := &plugintypes.PluginRecord{
		ID:           "test",
		Phase:        lifecycle.PhaseRunning,
		Metadata:     config.PluginMeta{ID: "test"},
		Capabilities: []capability.Capability{capability.Exec, capability.Settings},
	}

	err := pm.stopPlugin(record)
	require.NoError(t, err)

	settingsCtrl.mu.Lock()
	defer settingsCtrl.mu.Unlock()
	assert.Len(t, settingsCtrl.stopCalls, 1, "settings OnPluginStop should be called exactly once")
}

func TestShutdownPlugin_SettingsNotCalledTwice(t *testing.T) {
	pm := newTestManager(t)

	settingsCtrl := &trackingController{}
	pm.connlessControllers[capability.Settings] = settingsCtrl

	backend := &mockBackend{version: plugintypes.CurrentProtocolVersion}
	record := &plugintypes.PluginRecord{
		ID:           "test",
		Phase:        lifecycle.PhaseRunning,
		Metadata:     config.PluginMeta{ID: "test", Capabilities: []string{"settings"}},
		Backend:      backend,
		Capabilities: []capability.Capability{capability.Settings},
	}

	err := pm.shutdownPlugin("test", record)
	require.NoError(t, err)

	settingsCtrl.mu.Lock()
	defer settingsCtrl.mu.Unlock()
	assert.Len(t, settingsCtrl.shutCalls, 1, "settings OnPluginShutdown should be called exactly once")
}

func TestConcurrentReloads_Serialized(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = context.Background()
	installPluginFixture(t, pm, "concurrent-test", []string{"ui"}, false)
	require.NoError(t, os.MkdirAll(filepath.Join(pm.pluginsRoot.ResolvePath("concurrent-test"), "assets"), 0755))

	// Initial load.
	_, err := pm.LoadPlugin("concurrent-test", nil)
	require.NoError(t, err)

	// Launch multiple concurrent reloads. With serialization, none should
	// panic with "concurrent map writes" or produce a race.
	const reloads = 10
	var wg sync.WaitGroup
	errs := make(chan error, reloads)
	wg.Add(reloads)
	for range reloads {
		go func() {
			defer wg.Done()
			_, reloadErr := pm.ReloadPlugin("concurrent-test")
			if reloadErr != nil {
				errs <- reloadErr
			}
		}()
	}
	wg.Wait()
	close(errs)
	for reloadErr := range errs {
		t.Logf("reload error (may be expected under contention): %v", reloadErr)
	}

	// Verify the plugin is still in a valid state.
	pm.recordsMu.RLock()
	_, ok := pm.records["concurrent-test"]
	pm.recordsMu.RUnlock()
	assert.True(t, ok, "plugin should still be loaded after concurrent reloads")
}

// mockBackend is a minimal PluginBackend for unit tests.
type mockBackend struct {
	version int
}

func (b *mockBackend) Dispense(string) (interface{}, error) { return nil, nil }
func (b *mockBackend) Healthy() bool                        { return true }
func (b *mockBackend) Stop() error                          { return nil }
func (b *mockBackend) Kill()                                {}
func (b *mockBackend) Exited() bool                         { return false }
func (b *mockBackend) NegotiatedVersion() int               { return b.version }

// testRecordingEmitter captures emitted events for test assertions.
type testRecordingEmitter struct {
	mu     sync.Mutex
	events []testEmittedEvent
}

type testEmittedEvent struct {
	event string
	data  []any
}

func (e *testRecordingEmitter) Emit(event string, data ...any) {
	e.mu.Lock()
	e.events = append(e.events, testEmittedEvent{event: event, data: data})
	e.mu.Unlock()
}

func (e *testRecordingEmitter) getEvents() []testEmittedEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	cp := make([]testEmittedEvent, len(e.events))
	copy(cp, e.events)
	return cp
}

func TestStartPlugin_DeprecatedProtocol_EmitsEvent(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = context.Background()

	rec := &testRecordingEmitter{}
	pm.emitter = rec

	record := &plugintypes.PluginRecord{
		ID:    "old-plugin",
		Phase: lifecycle.PhaseStarting,
		Metadata: config.PluginMeta{
			ID:   "old-plugin",
			Name: "Old Plugin",
		},
	}

	// Backend reports version 0 (older than CurrentProtocolVersion).
	backend := &mockBackend{version: 0}

	err := pm.startPlugin(record, backend)
	require.NoError(t, err)

	// Verify deprecation event was emitted.
	emitted := rec.getEvents()

	var found bool
	for _, e := range emitted {
		if e.event == EventDeprecatedProtocol {
			found = true
			require.Len(t, e.data, 1)
			payload, ok := e.data[0].(DeprecatedProtocolPayload)
			require.True(t, ok, "payload should be DeprecatedProtocolPayload")
			assert.Equal(t, "old-plugin", payload.PluginID)
			assert.Equal(t, 0, payload.Version)
			assert.Equal(t, plugintypes.CurrentProtocolVersion, payload.CurrentVersion)
			break
		}
	}
	assert.True(t, found, "expected EventDeprecatedProtocol to be emitted")
}

func TestStartPlugin_CurrentProtocol_NoDeprecationEvent(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = context.Background()

	rec := &testRecordingEmitter{}
	pm.emitter = rec

	record := &plugintypes.PluginRecord{
		ID:    "current-plugin",
		Phase: lifecycle.PhaseStarting,
		Metadata: config.PluginMeta{
			ID:   "current-plugin",
			Name: "Current Plugin",
		},
	}

	backend := &mockBackend{version: plugintypes.CurrentProtocolVersion}

	err := pm.startPlugin(record, backend)
	require.NoError(t, err)

	emitted := rec.getEvents()
	for _, e := range emitted {
		assert.NotEqual(t, EventDeprecatedProtocol, e.event, "should not emit deprecation for current version")
	}
}

func TestCapStringsToCapabilities_TableDriven(t *testing.T) {
	tests := []struct {
		name     string
		input    []string
		expected []capability.Capability
	}{
		{
			name:     "known capabilities",
			input:    []string{"resource", "exec", "log"},
			expected: []capability.Capability{capability.Resource, capability.Exec, capability.Log},
		},
		{
			name:     "declared settings preserved",
			input:    []string{"resource", "settings"},
			expected: []capability.Capability{capability.Resource, capability.Settings},
		},
		{
			name:     "empty input",
			input:    []string{},
			expected: nil,
		},
		{
			name:  "all known",
			input: []string{"resource", "exec", "networker", "log", "metric", "ui"},
			expected: []capability.Capability{
				capability.Resource,
				capability.Exec,
				capability.Networker,
				capability.Log,
				capability.Metric,
				capability.UI,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := capStringsToCapabilities(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// The detected path accepts every name on the one list, in the order the plugin reported them.
func TestCapStringsToCapabilitiesAcceptsEveryNameOnTheList(t *testing.T) {
	names := capability.Names()
	got, err := capStringsToCapabilities(names)
	require.NoError(t, err)
	require.Len(t, got, len(names))
	for i, name := range names {
		assert.Equal(t, capability.Capability(name), got[i])
	}
}

// startedWith starts a plugin whose manifest declares `declared` and whose process reports `reported`, with a
// spy on every controller, and returns the record and the spies by capability.
func startedWith(t *testing.T, declared, reported []string) (*plugintypes.PluginRecord, map[capability.Capability]*trackingController) {
	t.Helper()
	pm := newTestManager(t)
	pm.ctx = context.Background()
	spies := make(map[capability.Capability]*trackingController, len(capability.Names()))
	for _, name := range capability.Names() {
		c := capability.Capability(name)
		spies[c] = &trackingController{}
		if c == capability.Resource {
			pm.connfullControllers[c] = spies[c]
			continue
		}
		pm.connlessControllers[c] = spies[c]
	}
	record := &plugintypes.PluginRecord{
		ID: "acme", Phase: lifecycle.PhaseStarting,
		Metadata: config.PluginMeta{ID: "acme", Name: "acme", Capabilities: declared},
	}
	backend := &capDetectingBackend{version: plugintypes.CurrentProtocolVersion, caps: reported}
	require.NoError(t, pm.startPlugin(record, backend))
	return record, spies
}

func capabilityStartsOf(spies map[capability.Capability]*trackingController, c capability.Capability) int {
	spies[c].mu.Lock()
	defer spies[c].mu.Unlock()
	return len(spies[c].startCalls)
}

func TestStartPluginActivatesWhatTheManifestDeclaresAndTheProcessReports(t *testing.T) {
	record, spies := startedWith(t, []string{"resource", "exec"}, []string{"resource", "exec"})

	assert.Equal(t, []capability.Capability{capability.Resource, capability.Exec}, record.Capabilities)
	assert.Empty(t, record.UndeclaredCapabilities)
	assert.Equal(t, 1, capabilityStartsOf(spies, capability.Resource))
	assert.Equal(t, 1, capabilityStartsOf(spies, capability.Exec))
}

func TestStartPluginDoesNotActivateWhatTheProcessReportsAndTheManifestDoesNotDeclare(t *testing.T) {
	record, spies := startedWith(t, []string{"resource"}, []string{"resource", "exec", "networker"})

	assert.Equal(t, []capability.Capability{capability.Resource}, record.Capabilities)
	assert.Equal(t, []capability.Capability{capability.Exec, capability.Networker}, record.UndeclaredCapabilities,
		"the record names them, from the host's own list, so that the window can say so")
	assert.Equal(t, 1, capabilityStartsOf(spies, capability.Resource))
	assert.Zero(t, capabilityStartsOf(spies, capability.Exec), "no provider is started for a capability the manifest does not declare")
	assert.Zero(t, capabilityStartsOf(spies, capability.Networker))
}

func TestStartPluginDoesNotActivateWhatTheManifestDeclaresAndTheProcessDoesNotReport(t *testing.T) {
	record, spies := startedWith(t, []string{"resource", "exec"}, []string{"resource"})

	assert.Equal(t, []capability.Capability{capability.Resource}, record.Capabilities)
	assert.Empty(t, record.UndeclaredCapabilities, "declaring more than the process reports is not a mismatch of the kind the window names")
	assert.Zero(t, capabilityStartsOf(spies, capability.Exec))
}

// Settings is registered by the SDK on its own for a plugin that has settings, and no manifest declares it, so a
// reported settings is active whether or not it is declared. Credential is bound by its own path from the manifest
// (declaresCredential), so a reported one that the manifest does not declare is not active.
func TestStartPluginKeepsTheSettingsAndCredentialRules(t *testing.T) {
	record, spies := startedWith(t, []string{"resource"}, []string{"resource", "settings", "credential"})

	assert.Equal(t, []capability.Capability{capability.Resource, capability.Settings}, record.Capabilities)
	assert.Equal(t, []capability.Capability{capability.Credential}, record.UndeclaredCapabilities)
	assert.Equal(t, 1, capabilityStartsOf(spies, capability.Settings), "an undeclared settings that the process reports is started, as before")

	record, _ = startedWith(t, []string{"resource", "credential"}, []string{"resource", "credential"})
	assert.Equal(t, []capability.Capability{capability.Resource, capability.Credential}, record.Capabilities)
	assert.Empty(t, record.UndeclaredCapabilities)
}

func TestCapStringsToCapabilitiesRefusesWhatIsNotOnTheList(t *testing.T) {
	for _, input := range [][]string{{"unknown_cap"}, {"resource", "unknown_cap"}, {"Resource"}, {""}} {
		result, err := capStringsToCapabilities(input)
		require.ErrorIs(t, err, errUnknownDetectedCapability, "%q", input)
		assert.Nil(t, result)
	}
}

func TestStartPluginFailsOnAReportedCapabilityTheHostDoesNotKnowAndNamesNoCapability(t *testing.T) {
	pm := newTestManager(t)
	pm.ctx = context.Background()
	resourceCtrl := &trackingController{}
	pm.connfullControllers[capability.Resource] = resourceCtrl

	record := &plugintypes.PluginRecord{
		ID:       "acme",
		Phase:    lifecycle.PhaseStarting,
		Metadata: config.PluginMeta{ID: "acme", Name: "acme", Capabilities: []string{"resource"}},
	}
	backend := &capDetectingBackend{version: plugintypes.CurrentProtocolVersion, caps: []string{"resource", "gadgets"}}

	err := pm.startPlugin(record, backend)

	require.EqualError(t, err, "detect plugin capabilities: unknown capability reported by the plugin")
	assert.NotContains(t, err.Error(), "gadgets", "the name is the plugin's text")
	assert.Empty(t, record.Capabilities, "a refused start keeps no capability")
	resourceCtrl.mu.Lock()
	defer resourceCtrl.mu.Unlock()
	assert.Empty(t, resourceCtrl.startCalls, "no controller starts for a plugin that is refused")
}

// The rules of agents are shown as those of a plugin that is gone only when it is: one that this launch did not load is
// installed still.
func TestAPluginIsInstalledByItsRecordOrItsDirectory(t *testing.T) {
	pm := newTestManager(t)
	require.False(t, pm.Installed("widgets"))
	require.NoError(t, pm.pluginsRoot.MkdirAll("widgets", 0o755))
	require.True(t, pm.Installed("widgets"), "not loaded, as by a safe start")
	pm.records["gadgets"] = &plugintypes.PluginRecord{}
	require.True(t, pm.Installed("gadgets"))
}

type firstInstalls []string

func (f *firstInstalls) OnPluginUninstalled(context.Context, string) error { return nil }

func (f *firstInstalls) OnPluginFirstInstall(_ context.Context, id string) error {
	*f = append(*f, id)
	return nil
}

// What was saved for an ID whose plugin went with nobody told is forgotten before a plugin is installed under it, and not
// when the plugin there is replaced.
func TestOnlyAFirstInstallationForgetsWhatWasSavedForItsID(t *testing.T) {
	pm := newTestManager(t)
	var told firstInstalls
	pm.AddUninstallObserver(&told)
	require.NoError(t, pm.pluginsRoot.MkdirAll("widgets", 0o755))

	require.NoError(t, pm.forgetBeforeFirstInstall(t.Context(), "widgets"))
	require.NoError(t, pm.forgetBeforeFirstInstall(t.Context(), "gadgets"))

	require.Equal(t, firstInstalls{"gadgets"}, told)
}

// forgetNothing is a FirstInstallObserver whose saved state cannot be forgotten.
type forgetNothing struct{ firstInstalls }

func (f *forgetNothing) OnPluginFirstInstall(ctx context.Context, id string) error {
	return errors.Join(f.firstInstalls.OnPluginFirstInstall(ctx, id), errors.New("the disk refused"))
}

type noDevServer struct{ managedDevServers }

// An installation from an archive and one of a source directory both have what was saved for the ID forgotten first, and
// install nothing where that fails.
func TestEveryFirstInstallationForgetsBeforeItInstalls(t *testing.T) {
	manifest := "id: widgets\nversion: 1.0.0\ncapabilities: [ui]\n"
	for name, install := range map[string]func(*testing.T, *pluginManager) error{
		"an archive": func(t *testing.T, pm *pluginManager) error {
			archive := writeTestTarball(t, []tarEntry{{name: "plugin.yaml", mode: 0o644, body: manifest}, {name: "assets/entry.js", mode: 0o644, body: "x"}})
			_, err := pm.installPluginArchive(t.Context(), archive, "widgets", "1.0.0", "", archiveVerification{}, nil)
			return err
		},
		"a source directory": func(t *testing.T, pm *pluginManager) error {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(manifest), 0o600))
			pm.devServerMgr = noDevServer{}
			_, err := pm.InstallDevPluginFromPath(dir)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			observer := &forgetNothing{}
			pm.AddUninstallObserver(observer)

			err := install(t, pm)

			require.ErrorContains(t, err, "the disk refused")
			require.Equal(t, firstInstalls{"widgets"}, observer.firstInstalls)
			require.False(t, pm.Installed("widgets"))
		})
	}
}

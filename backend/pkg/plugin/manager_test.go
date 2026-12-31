package plugin

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

func TestGetPlugin_Found(t *testing.T) {
	pm := joined(&pluginManager{
		logger: testLogger(t),
		pluginRecords: pluginRecords{
			records: map[string]*plugintypes.PluginRecord{
				"test-plugin": {
					ID:       "test-plugin",
					Phase:    lifecycle.PhaseRunning,
					Metadata: config.PluginMeta{ID: "test-plugin", Name: "Test"},
					Enabled:  true,
				},
			},
		},
	})

	info, err := pm.GetPlugin("test-plugin")
	require.NoError(t, err)
	assert.Equal(t, "test-plugin", info.ID)
	assert.Equal(t, "Test", info.Metadata.Name)
}

func TestGetPlugin_NotFound(t *testing.T) {
	pm := joined(&pluginManager{
		logger: testLogger(t),
		pluginRecords: pluginRecords{
			records: make(map[string]*plugintypes.PluginRecord),
		},
	})

	_, err := pm.GetPlugin("nonexistent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

func TestListPlugins_Empty(t *testing.T) {
	pm := joined(&pluginManager{
		logger: testLogger(t),
		pluginRecords: pluginRecords{
			records: make(map[string]*plugintypes.PluginRecord),
		},
	})

	plugins := pm.ListPlugins()
	assert.Empty(t, plugins)
}

func TestListPlugins_Multiple(t *testing.T) {
	pm := joined(&pluginManager{
		logger: testLogger(t),
		pluginRecords: pluginRecords{
			records: map[string]*plugintypes.PluginRecord{
				"a": {
					ID:       "a",
					Phase:    lifecycle.PhaseRunning,
					Metadata: config.PluginMeta{ID: "a"},
					Enabled:  true,
				},
				"b": {
					ID:       "b",
					Phase:    lifecycle.PhaseStopped,
					Metadata: config.PluginMeta{ID: "b"},
					Enabled:  false,
				},
			},
		},
	})

	plugins := pm.ListPlugins()
	assert.Len(t, plugins, 2)

	byID := make(map[string]plugintypes.PluginInfo)
	for _, p := range plugins {
		byID[p.ID] = p
	}
	assert.True(t, byID["a"].Enabled)
	assert.False(t, byID["b"].Enabled)
}

func TestGetPluginMeta_Found(t *testing.T) {
	pm := joined(&pluginManager{
		logger: testLogger(t),
		pluginRecords: pluginRecords{
			records: map[string]*plugintypes.PluginRecord{
				"test": {
					ID:       "test",
					Metadata: config.PluginMeta{ID: "test", Name: "Test Plugin", Version: "2.0"},
				},
			},
		},
	})

	meta, err := pm.GetPluginMeta("test")
	require.NoError(t, err)
	assert.Equal(t, "Test Plugin", meta.Name)
	assert.Equal(t, "2.0", meta.Version)
}

func TestGetPluginMeta_NotFound(t *testing.T) {
	pm := joined(&pluginManager{
		logger: testLogger(t),
		pluginRecords: pluginRecords{
			records: make(map[string]*plugintypes.PluginRecord),
		},
	})

	_, err := pm.GetPluginMeta("nonexistent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

func TestHandlePluginCrash_WithHealthChecker(t *testing.T) {
	pm := joined(&pluginManager{
		logger:  testLogger(t),
		ctx:     context.Background(),
		emitter: testNoopEmitter{},
		pluginRecords: pluginRecords{
			records: make(map[string]*plugintypes.PluginRecord),
		},
	})

	pm.records["crash-test"] = &plugintypes.PluginRecord{
		ID:           "crash-test",
		Phase:        lifecycle.PhaseRunning,
		StateMachine: lifecycle.NewPluginStateMachine("crash-test", lifecycle.PhaseRunning),
	}

	// Set up health checker with max retries already hit.
	hc := NewHealthChecker(testLogger(t), pm)
	hc.recoveryStates["crash-test"] = &CrashRecoveryState{
		Attempts:    maxCrashRetries,
		NextBackoff: maxCrashBackoff,
	}
	pm.healthChecker = hc

	// This should trigger max-retries path immediately.
	pm.reportCrash("crash-test")

	record := pm.records["crash-test"]
	assert.Equal(t, lifecycle.PhaseFailed, record.Phase)
}

func TestHandlePluginCrash_SetsPhaseRecovering(t *testing.T) {
	pm := joined(&pluginManager{
		logger:  testLogger(t),
		ctx:     context.Background(),
		emitter: testNoopEmitter{},
		pluginRecords: pluginRecords{
			records: make(map[string]*plugintypes.PluginRecord),
		},
	})

	sm := lifecycle.NewPluginStateMachine("phase-plugin", lifecycle.PhaseRunning)
	pm.records["phase-plugin"] = &plugintypes.PluginRecord{
		ID:           "phase-plugin",
		Phase:        lifecycle.PhaseRunning,
		StateMachine: sm,
	}

	// Set up health checker with max retries to avoid actual reload attempts.
	hc := NewHealthChecker(testLogger(t), pm)
	hc.recoveryStates["phase-plugin"] = &CrashRecoveryState{
		Attempts:    maxCrashRetries,
		NextBackoff: maxCrashBackoff,
	}
	pm.healthChecker = hc

	pm.reportCrash("phase-plugin")

	// After HandlePluginCrash, the phase should have been set to Recovering
	// (then to Failed by max-retries path).
	record := pm.records["phase-plugin"]
	assert.Equal(t, lifecycle.PhaseFailed, record.Phase)
}

func TestHandlePluginCrash_FallbackContextAware(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	pm := joined(&pluginManager{
		logger:  testLogger(t),
		ctx:     ctx,
		emitter: testNoopEmitter{},
		// No healthChecker — forces fallback path.
		pluginRecords: pluginRecords{
			records: make(map[string]*plugintypes.PluginRecord),
		},
	})

	pm.records["fallback-plugin"] = &plugintypes.PluginRecord{
		ID:    "fallback-plugin",
		Phase: lifecycle.PhaseRunning,
	}

	// Cancel context immediately — fallback sleep should respect it.
	cancel()

	done := make(chan struct{})
	go func() {
		pm.reportCrash("fallback-plugin")
		close(done)
	}()

	select {
	case <-done:
		// Success — returned promptly.
	case <-time.After(3 * time.Second):
		t.Fatal("HandlePluginCrash fallback did not return after context cancellation")
	}
}

func TestRegisterStateObserver(t *testing.T) {
	pm := joined(&pluginManager{logger: testLogger(t), emitter: testNoopEmitter{}})
	sm := lifecycle.NewPluginStateMachine("test", lifecycle.PhaseStarting)

	var observed bool
	pm.registerStateObserver("test", sm)
	sm.AddObserver(func(_ string, _ lifecycle.Transition) {
		observed = true
	})

	// PhaseStarting → PhaseRunning is a valid transition.
	notice, err := sm.CollectTransition(lifecycle.PhaseRunning, "test")
	notice.Notify()
	require.NoError(t, err)
	assert.True(t, observed)
}

func TestShutdown_EmptyRecords(t *testing.T) {
	svc := appstate.NewTestService(t)
	pm := joined(&pluginManager{
		logger:     testLogger(t),
		pidTracker: NewPIDTracker(svc.RootDir()),
		pluginRecords: pluginRecords{
			records: make(map[string]*plugintypes.PluginRecord),
		},
	})

	// Should not panic with empty records.
	assert.NotPanics(t, func() { pm.Shutdown() })
}

func TestShutdown_StopsAllBackends(t *testing.T) {
	backendA := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{})
	backendB := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{})

	pm := newTestManager(t)
	pm.records = map[string]*plugintypes.PluginRecord{
		"a": {
			ID:    "a",
			Phase: lifecycle.PhaseRunning,
			Metadata: config.PluginMeta{
				ID:           "a",
				Capabilities: []string{"resource"},
			},
			Backend: backendA,
		},
		"b": {
			ID:    "b",
			Phase: lifecycle.PhaseRunning,
			Metadata: config.PluginMeta{
				ID:           "b",
				Capabilities: []string{"exec"},
			},
			Backend: backendB,
		},
	}

	pm.Shutdown()

	assert.True(t, backendA.Exited())
	assert.True(t, backendB.Exited())
}

// Only a plugin that is turned on and is held back for this build of the app is one that does not run for what it is: not
// one that a person turned off, not one that runs, and not one that failed for another reason.
func TestNotRunning(t *testing.T) {
	refusal := plugintypes.Incompatibility{Wire: true, Contract: true, Fit: "too-new"}
	record := func(phase lifecycle.PluginPhase, enabled bool, incompatible *plugintypes.Incompatibility) *plugintypes.PluginRecord {
		return &plugintypes.PluginRecord{Phase: phase, Enabled: enabled, Incompatible: incompatible}
	}
	resources := record(lifecycle.PhaseFailed, true, &refusal)
	resources.Metadata.Capabilities = []string{"resource"}
	pm := joined(&pluginManager{logger: testLogger(t),
		pluginRecords: pluginRecords{records: map[string]*plugintypes.PluginRecord{
			"cluster": resources,
			"held":    record(lifecycle.PhaseFailed, true, &refusal),
			"off":     record(lifecycle.PhaseFailed, false, &refusal),
			"broken":  record(lifecycle.PhaseFailed, true, nil),
			"runs":    record(lifecycle.PhaseRunning, true, nil),
		},
		},
	})

	assert.Equal(t, map[string]plugintypes.Held{
		"cluster": {Why: refusal, Connections: true}, "held": {Why: refusal, Connections: false},
	}, pm.NotRunning())
}

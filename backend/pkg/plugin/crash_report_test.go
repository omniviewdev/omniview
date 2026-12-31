package plugin

import (
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// reportedDuringAFailingStart makes the first process die while the plugin starts: its controller's report is made,
// and the start fails on the dead process. It returns a channel that closes when the report has been handled.
func reportedDuringAFailingStart(pm *pluginManager, process *signalsProcess) <-chan struct{} {
	reported, handled := make(chan struct{}), make(chan struct{})
	pm.crashReported = func() { close(reported) }
	process.fails = errors.New("the process has exited")
	process.onDispense = func() {
		go func() {
			defer close(handled)
			pm.HandlePluginCrash("fixture-plugin", process)
		}()
		// The report is now either waiting for the start to end, or has been handled without waiting.
		select {
		case <-reported:
		case <-handled:
		}
	}
	return handled
}

// A process that dies during its start fails the start, and its crash is still recovered.
func TestACrashDuringAStartThatFailsIsRecovered(t *testing.T) {
	recorder := recordLifecycleSpans(t)
	pm, controller := signalsManager(t)
	pm.ctx = t.Context()
	pm.healthChecker = NewHealthChecker(testLogger(t), pm)
	pm.healthChecker.recoveryStates["fixture-plugin"] = &CrashRecoveryState{NextBackoff: time.Millisecond}
	dying, _ := newSignalsProcess()
	next, provider := newSignalsProcess()
	servedBy(pm, dying, next)
	handled := reportedDuringAFailingStart(pm, dying)

	_, err := pm.LoadPlugin("fixture-plugin", nil)
	require.Error(t, err)
	<-handled

	found, ok := controller.Provider("fixture-plugin")
	require.True(t, ok, "the plugin is started again")
	assert.Same(t, provider, found)
	info, err := pm.GetPlugin("fixture-plugin")
	require.NoError(t, err)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	lifecycleSpanByName(t, recorder, "plugin.Reload")
}

// A recovery that is running retries a failed start itself, so the report of the attempt's process starts no other.
func TestACrashDuringTheStartOfARecoveryAttemptStartsNoSecondRecovery(t *testing.T) {
	pm, _ := signalsManager(t)
	pm.ctx = t.Context()
	pm.healthChecker = NewHealthChecker(testLogger(t), pm)
	pm.healthChecker.recoveryCancels["fixture-plugin"] = func() {}
	dying, _ := newSignalsProcess()
	servedBy(pm, dying)
	handled := reportedDuringAFailingStart(pm, dying)

	_, err := pm.LoadPlugin("fixture-plugin", nil)
	require.Error(t, err)
	<-handled

	assert.Empty(t, pm.healthChecker.crashBudgets, "no second crash is counted")
	info, err := pm.GetPlugin("fixture-plugin")
	require.NoError(t, err)
	assert.Equal(t, string(lifecycle.PhaseFailed), info.Phase)
}

// managedSource is a dev supervisor that holds one generation of a managed source and verifies no runtime.
type managedSource struct{ transactionDevServers }

func (*managedSource) LifecycleGeneration(string, string) string { return "generation" }
func (*managedSource) RuntimeGeneration(string, string) string   { return "" }
func (*managedSource) NotifyPluginLifecycle(string, string, string, bool, bool, error) bool {
	return true
}

// The process of a reload that is made while a recovery waits out its backoff can crash too, and fail the reload's start: the
// plugin is recovered, once.
func TestACrashOfAReloadThatFailsIsRecovered(t *testing.T) {
	for name, reload := range map[string]func(pm *pluginManager, source string) error{
		"a reload": func(pm *pluginManager, _ string) error {
			_, err := pm.ReloadPlugin("fixture-plugin")
			return err
		},
		"a managed reload": func(pm *pluginManager, source string) error {
			return pm.ReloadManagedPlugin(pm.ctx, "fixture-plugin", source, "generation")
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pm, controller := signalsManager(t)
				pm.ctx = t.Context()
				pm.healthChecker = NewHealthChecker(testLogger(t), pm)
				pm.devServerMgr = &managedSource{}
				source := devSourceFixture(t, "id: fixture-plugin\nversion: 1.0.0\ncapabilities: [signals]\n")
				first, _ := newSignalsProcess()
				dying, _ := newSignalsProcess()
				next, provider := newSignalsProcess()
				servedBy(pm, first, dying, next)
				_, err := pm.LoadPlugin("fixture-plugin", &LoadPluginOptions{DevMode: true, DevModePath: source})
				require.NoError(t, err)

				waited := make(chan struct{})
				go func() {
					defer close(waited)
					pm.HandlePluginCrash("fixture-plugin", first)
				}()
				synctest.Wait() // The recovery is in its backoff.
				handled := reportedDuringAFailingStart(pm, dying)
				require.Error(t, reload(pm, source))
				<-handled
				<-waited

				found, ok := controller.Provider("fixture-plugin")
				require.True(t, ok, "the plugin is started again")
				assert.Same(t, provider, found)
				info, err := pm.GetPlugin("fixture-plugin")
				require.NoError(t, err)
				assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
			})
		})
	}
}

// personReloads are the reloads that a person asks for.
func personReloads() map[string]func(*pluginManager, string) (plugintypes.PluginInfo, error) {
	return map[string]func(*pluginManager, string) (plugintypes.PluginInfo, error){
		"a reload": (*pluginManager).ReloadPlugin,
		"a retry":  (*pluginManager).RetryFailedPlugin,
	}
}

// A person who presses during the backoff is not worse off than one who waits: a press that fails leaves the recovery and what it
// counted as they were, and one that works ends it.
func TestAPressEndsAWaitingRecoveryOnlyIfItWorks(t *testing.T) {
	for name, reload := range personReloads() {
		for _, works := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, works: %t", name, works), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					pm, controller := signalsManager(t)
					pm.ctx = t.Context()
					pm.healthChecker = NewHealthChecker(testLogger(t), pm)
					first, _ := newSignalsProcess()
					pressed, provider := newSignalsProcess()
					next, recovered := newSignalsProcess()
					servedBy(pm, first, pressed, next)
					_, err := pm.LoadPlugin("fixture-plugin", nil)
					require.NoError(t, err)

					over := make(chan struct{})
					go func() {
						defer close(over)
						pm.HandlePluginCrash("fixture-plugin", first)
					}()
					synctest.Wait() // The recovery is in its backoff.
					if !works {
						pressed.fails, provider = errors.New("it does not start"), recovered
					}
					_, err = reload(pm, "fixture-plugin")
					require.Equal(t, works, err == nil)
					if !works {
						require.Contains(t, pm.healthChecker.crashBudgets, "fixture-plugin")
						require.Equal(t, 1, pm.healthChecker.crashBudgets["fixture-plugin"].count, "the press gives no new tries")
					}
					<-over

					found, ok := controller.Provider("fixture-plugin")
					require.True(t, ok, "the plugin runs")
					assert.Same(t, provider, found)
					assert.False(t, pm.healthChecker.recovering("fixture-plugin"))
				})
			})
		}
	}
}

// A recovery whose attempt left no record loads the plugin from what it saved. A reload has nothing to reload then, and
// leaves that recovery to go on.
func TestARefusedReloadLeavesTheRecoveryOfAPluginWithNoRecord(t *testing.T) {
	for name, reload := range personReloads() {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pm, controller := signalsManager(t)
				pm.ctx = t.Context()
				pm.healthChecker = NewHealthChecker(testLogger(t), pm)
				first, _ := newSignalsProcess()
				next, provider := newSignalsProcess()
				servedBy(pm, first, next)
				_, err := pm.LoadPlugin("fixture-plugin", nil)
				require.NoError(t, err)

				// An archive marker that comes once the attempt has stopped the plugin refuses the load before a record is stored.
				marker := archiveRecoveryName("fixture-plugin")
				pm.emitter = &reloadHook{whenReloaded: func() {
					assert.NoError(t, pm.stateRoot.WriteFile(marker, []byte("{"), 0o600))
				}}
				recovered := make(chan struct{})
				go func() {
					defer close(recovered)
					pm.HandlePluginCrash("fixture-plugin", first)
				}()
				synctest.Wait() // The first backoff.
				time.Sleep(initialCrashBackoff)
				synctest.Wait() // The first attempt has been refused, and the second backoff runs.
				require.False(t, pm.holds("fixture-plugin"), "the premise: the attempt left no record")
				require.NoError(t, pm.stateRoot.Remove(marker))

				_, err = reload(pm, "fixture-plugin")
				require.Error(t, err)
				<-recovered

				found, ok := controller.Provider("fixture-plugin")
				require.True(t, ok, "the plugin is started again")
				assert.Same(t, provider, found)
			})
		})
	}
}

// An archive replacement that is still pending refuses a reload before it changes anything. The recovery then stays the
// plugin's owner, or nothing would move it out of Recovering.
func TestAReloadThatAPendingArchiveRefusesLeavesTheRecovery(t *testing.T) {
	for name, reload := range personReloads() {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pm, controller := signalsManager(t)
				pm.ctx = t.Context()
				pm.healthChecker = NewHealthChecker(testLogger(t), pm)
				first, _ := newSignalsProcess()
				next, provider := newSignalsProcess()
				servedBy(pm, first, next)
				_, err := pm.LoadPlugin("fixture-plugin", nil)
				require.NoError(t, err)

				recovered := make(chan struct{})
				go func() {
					defer close(recovered)
					pm.HandlePluginCrash("fixture-plugin", first)
				}()
				synctest.Wait() // The recovery is in its backoff.
				marker := archiveRecoveryName("fixture-plugin")
				require.NoError(t, pm.stateRoot.WriteFile(marker, []byte("{"), 0o600))
				_, err = reload(pm, "fixture-plugin")
				require.Error(t, err)
				require.NoError(t, pm.stateRoot.Remove(marker))
				<-recovered

				found, ok := controller.Provider("fixture-plugin")
				require.True(t, ok, "the recovery starts the plugin once nothing refuses it")
				assert.Same(t, provider, found)
			})
		})
	}
}

// A preference write republishes a copy of the plugin's record. The recovery that waits out its backoff is of the same
// load, and goes on.
func TestARecoveryGoesOnWhenItsRecordIsRepublishedDuringTheBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pm, controller := signalsManager(t)
		pm.ctx = t.Context()
		pm.healthChecker = NewHealthChecker(testLogger(t), pm)
		first, _ := newSignalsProcess()
		next, provider := newSignalsProcess()
		servedBy(pm, first, next)
		_, err := pm.LoadPlugin("fixture-plugin", nil)
		require.NoError(t, err)
		require.NoError(t, pm.writePluginStateJSON())

		handled := make(chan struct{})
		go func() {
			defer close(handled)
			pm.HandlePluginCrash("fixture-plugin", first)
		}()
		synctest.Wait() // The recovery is in its backoff.
		record := func() *plugintypes.PluginRecord {
			pm.recordsMu.RLock()
			defer pm.recordsMu.RUnlock()
			return pm.records["fixture-plugin"]
		}
		before := record()
		_, err = pm.SetPluginEnabled("fixture-plugin", true)
		require.NoError(t, err)
		require.NotSame(t, before, record(), "the premise: the enable republished the record")
		<-handled

		found, ok := controller.Provider("fixture-plugin")
		require.True(t, ok, "the plugin is started again")
		assert.Same(t, provider, found)
		info, err := pm.GetPlugin("fixture-plugin")
		require.NoError(t, err)
		assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase)
	})
}

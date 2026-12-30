package plugin

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/signalsprovider"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// The signals capability ("signals": metrics, logs and events as frames, SDK pkg/signals) has a client and a controller
// of its own. It loads for a plugin that declares it and whose process reports it, and for no other.

func TestTheHostHasTheClientOfTheSignalsContractForEveryProtocolItRuns(t *testing.T) {
	accepted := plugintypes.AcceptedProtocols()
	ran := 0
	for protocol, clients := range versionedPlugins() {
		if !accepted.Contains(protocol) {
			continue
		}
		ran++
		client, served := clients[signalsplugin.PluginID]
		require.True(t, served, "protocol %d has a client of the capability %q", protocol, signalsplugin.PluginID)
		assert.IsType(t, new(signalsplugin.Plugin), client, "protocol %d", protocol)
	}
	require.NotZero(t, ran)
}

// signalsStart starts and stops a plugin whose manifest declares one list and whose process reports another, and says
// what the signals controller was told and what the record holds while it runs.
func signalsStart(
	t *testing.T, declared, reported []string,
) (*trackingController, []capability.Capability, []capability.Capability) {
	t.Helper()
	pm := newTestManager(t)
	pm.ctx = context.Background()
	controller := &trackingController{}
	pm.connlessControllers[capability.Signals] = controller

	record := &plugintypes.PluginRecord{
		ID: "fixture-plugin", Phase: lifecycle.PhaseStarting,
		Metadata: config.PluginMeta{ID: "fixture-plugin", Name: "Fixture", Capabilities: declared},
	}
	require.NoError(t, pm.startPlugin(record, &capDetectingBackend{version: plugintypes.CurrentProtocolVersion, caps: reported}))
	active, undeclared := record.Capabilities, record.UndeclaredCapabilities
	require.NoError(t, pm.stopPlugin(record))
	return controller, active, undeclared
}

func TestAPluginThatDeclaresSignalsIsServedByTheSignalsController(t *testing.T) {
	controller, active, undeclared := signalsStart(t, []string{"signals"}, []string{"signals"})

	assert.Equal(t, []capability.Capability{capability.Signals}, active)
	assert.Empty(t, undeclared)
	assert.Equal(t, []string{"fixture-plugin"}, controller.startCalls)
	assert.Equal(t, []string{"fixture-plugin"}, controller.stopCalls)
}

func TestSignalsReportedButNotDeclaredIsNotActive(t *testing.T) {
	controller, active, undeclared := signalsStart(t, []string{"exec"}, []string{"exec", "signals"})

	assert.NotContains(t, active, capability.Signals)
	assert.Equal(t, []capability.Capability{capability.Signals}, undeclared)
	assert.Empty(t, controller.startCalls)
}

func TestTheManagerGivesTheSignalsControllerTheCapabilityItServes(t *testing.T) {
	roots := appstate.NewTestService(t)
	catalog, err := NewCatalog(nil)
	require.NoError(t, err)
	signals := &trackingController{}

	manager := NewManager(testLogger(t), roots.RootDir(), roots.Plugins(), nil, nil, nil, nil, nil, nil, nil, signals, nil, nil, nil, nil, nil, catalog)

	pm, ok := manager.(*pluginManager)
	require.True(t, ok)
	assert.Same(t, signals, pm.controllerFor(capability.Signals))
	assert.Nil(t, pm.controllerFor(capability.Metric), "no controller was given for metrics here, and none is made up")
}

// A recovery that gives up marks the plugin failed and stops no controller, so the crash itself takes the provider away:
// the hub finds none until the plugin is started again.
func TestACrashTakesThePluginsSignalsProviderAway(t *testing.T) {
	pm := crashingManager(t, "fixture-plugin")
	controller := &trackingController{}
	pm.connlessControllers[capability.Signals] = controller

	pm.reportCrash("fixture-plugin")

	controller.mu.Lock()
	defer controller.mu.Unlock()
	assert.Equal(t, []string{"fixture-plugin"}, controller.stopCalls)
}

type lostForwards struct {
	*trackingController
	lost, uninstalled []string
}

func (l *lostForwards) OnPluginUninstalled(id string) error {
	l.uninstalled = append(l.uninstalled, id)
	return nil
}

func (l *lostForwards) OnPluginLost(id string) { l.lost = append(l.lost, id) }

func TestAnUninstallForgetsThePluginsPortForwards(t *testing.T) {
	h := newCutHost(t)
	require.NoError(t, h.install("1.0.0"))
	controller := &lostForwards{trackingController: &trackingController{}}
	h.pm.connlessControllers[capability.Networker] = controller
	require.NoError(t, h.install("2.0.0"))
	require.Empty(t, controller.uninstalled, "an update keeps them")

	_, err := h.pm.UninstallPlugin(cutPlugin)
	require.NoError(t, err)

	require.Equal(t, []string{cutPlugin}, controller.uninstalled)
}

func TestACrashEndsThePluginsPortForwards(t *testing.T) {
	pm := crashingManager(t, "fixture-plugin")
	controller := &lostForwards{trackingController: &trackingController{}}
	pm.connlessControllers[capability.Networker] = controller

	pm.reportCrash("fixture-plugin")

	assert.Equal(t, []string{"fixture-plugin"}, controller.lost)
}

// signalsProcess is the backend of a plugin's process that serves signals alone. onDispense runs while the host takes its
// provider, which is while the plugin is being started.
type signalsProcess struct {
	*plugintypes.InProcessBackend
	onDispense func()
	// fails, when set, is what taking its provider answers.
	fails error
	dead  atomic.Bool
}

func (p *signalsProcess) Dispense(name string) (any, error) {
	provider, err := p.InProcessBackend.Dispense(name)
	if name == signalsplugin.PluginID {
		if p.onDispense != nil {
			p.onDispense()
		}
		if p.fails != nil {
			return nil, p.fails
		}
	}
	return provider, err
}

func (p *signalsProcess) Exited() bool  { return p.dead.Load() || p.InProcessBackend.Exited() }
func (p *signalsProcess) Healthy() bool { return !p.dead.Load() && p.InProcessBackend.Healthy() }

// closedProvider counts how often the host closed it.
type closedProvider struct {
	*hubtest.Fake
	closes atomic.Int32
}

func (p *closedProvider) Close(context.Context) error {
	p.closes.Add(1)
	return nil
}

func newSignalsProcess() (*signalsProcess, *closedProvider) {
	provider := &closedProvider{Fake: hubtest.NewFake()}
	return &signalsProcess{InProcessBackend: plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]interface{}{signalsplugin.PluginID: provider},
	})}, provider
}

// signalsManager is the host's manager with the host's signals controller, and one installed plugin that declares the
// capability. A crash that it accepts is not recovered: the manager's context has ended, so its retry gives up at once.
func signalsManager(t *testing.T) (*pluginManager, *signalsprovider.Controller) {
	t.Helper()
	roots := appstate.NewTestService(t)
	catalog, err := NewCatalog(nil)
	require.NoError(t, err)
	controller := signalsprovider.NewController(testLogger(t))
	pm, ok := NewManager(testLogger(t), roots.RootDir(), roots.Plugins(), nil, nil, nil, nil, nil, nil, nil, controller,
		nil, nil, nil, nil, nil, catalog).(*pluginManager)
	require.True(t, ok)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	pm.ctx = ctx
	installPluginFixture(t, pm, "fixture-plugin", []string{"signals"}, true)
	return pm, controller
}

// servedBy makes the manager's next loads start the processes given, in turn.
func servedBy(pm *pluginManager, processes ...*signalsProcess) {
	started := 0
	pm.backendFactory = func(config.PluginMeta, string) (plugintypes.PluginBackend, error) {
		process := processes[started]
		started++
		return process, nil
	}
}

func TestARunningPluginIsServedByTheSignalsControllerUntilItStops(t *testing.T) {
	pm, controller := signalsManager(t)
	process, provider := newSignalsProcess()
	servedBy(pm, process)

	_, err := pm.LoadPlugin("fixture-plugin", nil)
	require.NoError(t, err)
	found, ok := controller.Provider("fixture-plugin")
	require.True(t, ok)
	assert.Same(t, provider, found)

	require.NoError(t, pm.UnloadPlugin("fixture-plugin"))
	_, ok = controller.Provider("fixture-plugin")
	assert.False(t, ok)
	assert.Equal(t, int32(1), provider.closes.Load())
}

// The report of a crash waits for the start that is in flight, and then takes the provider that the start registered.
func TestACrashReportedWhileThePluginStartsTakesItsProvider(t *testing.T) {
	pm, controller := signalsManager(t)
	process, provider := newSignalsProcess()
	servedBy(pm, process)
	reported, handled := make(chan struct{}), make(chan struct{})
	pm.crashReported = func() { close(reported) }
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

	_, err := pm.LoadPlugin("fixture-plugin", nil)
	require.NoError(t, err)
	<-handled

	_, ok := controller.Provider("fixture-plugin")
	assert.False(t, ok, "the process crashed: the hub finds no provider")
	assert.Equal(t, int32(1), provider.closes.Load())
}

// A report that arrives late is of the process it names, and not of the one that has replaced it.
func TestACrashReportOfAReplacedProcessLeavesTheReplacementsProvider(t *testing.T) {
	pm, controller := signalsManager(t)
	first, _ := newSignalsProcess()
	second, replacement := newSignalsProcess()
	servedBy(pm, first, second)
	_, err := pm.LoadPlugin("fixture-plugin", nil)
	require.NoError(t, err)
	_, err = pm.ReloadPlugin("fixture-plugin")
	require.NoError(t, err)

	pm.HandlePluginCrash("fixture-plugin", first)

	found, ok := controller.Provider("fixture-plugin")
	require.True(t, ok)
	assert.Same(t, replacement, found)
	assert.Zero(t, replacement.closes.Load())
	info, err := pm.GetPlugin("fixture-plugin")
	require.NoError(t, err)
	assert.Equal(t, string(lifecycle.PhaseRunning), info.Phase, "nothing of the replacement is retired")
}

// An archive install that is refused and cannot be rolled back leaves the plugin failed. The rollback resumes the
// process that ran before, whose provider is registered again, and then finds that it cannot finish: no provider is left,
// and nothing else that the process holds of the host, since no crash report of a failed plugin is taken.
func TestAFailedArchiveRollbackLeavesNoSignalsProvider(t *testing.T) {
	for name, fail := range map[string]func(*testing.T, *pluginManager, *signalsProcess){
		"the resumed process has exited": func(_ *testing.T, _ *pluginManager, process *signalsProcess) {
			process.dead.Store(true)
		},
		"the inventory cannot be restored": func(t *testing.T, pm *pluginManager, _ *signalsProcess) {
			require.NoError(t, pm.stateRoot.WriteFile(stateFileName, []byte("{"), 0600))
		},
	} {
		t.Run(name, func(t *testing.T) {
			pm, controller := signalsManager(t)
			process, provider := newSignalsProcess()
			servedBy(pm, process)
			servers := &transactionDevServers{}
			pm.devServerMgr = servers
			source := devSourceFixture(t, "id: fixture-plugin\nversion: 1.0.0\ncapabilities: [signals]\n")
			_, err := servers.StartDevServerForPath("fixture-plugin", source)
			require.NoError(t, err)
			_, err = pm.LoadPlugin("fixture-plugin", &LoadPluginOptions{DevMode: true, DevModePath: source})
			require.NoError(t, err)
			require.NoError(t, pm.writePluginStateJSON())
			// The dev server does not stop, so the install is refused before the process is touched, and the rollback resumes it.
			servers.stopErr = errors.New("the dev server does not stop")
			stopped := false
			pm.activities = &activityBinding{service: activityObserverService(t), processes: map[string]activityProcess{
				"fixture-plugin": {generation: "generation", stop: func() { stopped = true }},
			}}
			process.onDispense = func() {
				if lock := pm.pluginOpsLock("fixture-plugin"); lock.TryLock() {
					lock.Unlock()
					t.Error("the provider is taken without the plugin's lock, which a crash report waits for")
				}
				fail(t, pm, process)
			}

			_, err = pm.InstallPluginFromPath(writeTestTarball(t, []tarEntry{
				{name: "plugin.yaml", mode: 0644, body: "id: fixture-plugin\nversion: 0.4.0\ncapabilities: [signals]\n"},
				{name: "bin/", mode: 0755, dir: true},
				{name: "bin/plugin", mode: 0755, body: "candidate executable"},
			}))

			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			require.Equal(t, "Plugin archive rollback requires recovery", problem.Title)
			_, ok := controller.Provider("fixture-plugin")
			assert.False(t, ok, "a plugin that requires recovery has no provider")
			assert.True(t, stopped, "and no activity producer")
			assert.Equal(t, int32(2), provider.closes.Load(), "once when it is resumed, and once when the rollback fails")
		})
	}
}

// A plugin that does not report the capability is asked for nothing of it, whatever its manifest says.
func TestSignalsDeclaredButNotReportedStartsNoController(t *testing.T) {
	controller, active, _ := signalsStart(t, []string{"exec", "signals"}, []string{"exec"})

	assert.Equal(t, []capability.Capability{capability.Exec}, active)
	assert.Empty(t, controller.startCalls)
}

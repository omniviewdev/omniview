package plugin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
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

	pm.HandlePluginCrash("fixture-plugin")

	controller.mu.Lock()
	defer controller.mu.Unlock()
	assert.Equal(t, []string{"fixture-plugin"}, controller.stopCalls)
}

// A plugin that does not report the capability is asked for nothing of it, whatever its manifest says.
func TestSignalsDeclaredButNotReportedStartsNoController(t *testing.T) {
	controller, active, _ := signalsStart(t, []string{"exec", "signals"}, []string{"exec"})

	assert.Equal(t, []capability.Capability{capability.Exec}, active)
	assert.Empty(t, controller.startCalls)
}

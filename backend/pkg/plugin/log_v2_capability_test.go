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
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	sdklogsv2 "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// Log contract v2 (SDK pkg/v2/logs, the capability "log.v2") is served by a controller of its own beside the controller of contract v1 ("log"). A plugin registers one of the two, or both: the host starts the
// controller of each contract the plugin registered and no other, so a plugin that registers only "log" is served as it always was.

func TestTheHostHasTheClientOfTheV2LogContractForEveryProtocolItRuns(t *testing.T) {
	accepted := plugintypes.AcceptedProtocols()
	ran := 0
	for protocol, clients := range versionedPlugins() {
		if !accepted.Contains(protocol) {
			continue
		}
		ran++
		client, served := clients[sdklogsv2.PluginID]
		require.True(t, served, "protocol %d has a client of the capability %q", protocol, sdklogsv2.PluginID)
		assert.IsType(t, new(sdklogsv2.Plugin), client, "protocol %d", protocol)
		assert.Contains(t, clients, "log", "protocol %d keeps the client of contract v1", protocol)
	}
	require.NotZero(t, ran)
}

// startedAndStopped says how often each controller was started and stopped for a plugin that registered the capabilities, when the plugin starts, stops and shuts down.
func startedAndStopped(t *testing.T, registered []string) (*trackingController, *trackingController) {
	t.Helper()
	pm := newTestManager(t)
	pm.ctx = context.Background()
	v1, v2 := &trackingController{}, &trackingController{}
	pm.connlessControllers[capability.Log] = v1
	pm.connlessControllers[capability.LogV2] = v2

	record := &plugintypes.PluginRecord{
		ID: "logs", Phase: lifecycle.PhaseStarting, Metadata: config.PluginMeta{ID: "logs", Name: "logs", Capabilities: registered},
	}
	backend := &capDetectingBackend{version: plugintypes.CurrentProtocolVersion, caps: registered}
	require.NoError(t, pm.startPlugin(record, backend))
	require.NoError(t, pm.stopPlugin(record))
	record.Backend = backend
	require.NoError(t, pm.shutdownPlugin("logs", record))
	return v1, v2
}

func TestAPluginIsServedByTheLogControllerOfTheContractItRegistered(t *testing.T) {
	for _, test := range []struct {
		name       string
		registered []string
		v1, v2     int
	}{
		{"contract v1 only", []string{"log"}, 1, 0},
		{"contract v2 only", []string{"log.v2"}, 0, 1},
		{"both contracts", []string{"log", "log.v2"}, 1, 1},
		{"no logs", []string{"exec"}, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			v1, v2 := startedAndStopped(t, test.registered)
			for name, controller := range map[string]struct {
				tracker *trackingController
				want    int
			}{"v1": {v1, test.v1}, "v2": {v2, test.v2}} {
				controller.tracker.mu.Lock()
				assert.Len(t, controller.tracker.startCalls, controller.want, "%s starts", name)
				assert.Len(t, controller.tracker.stopCalls, controller.want, "%s stops", name)
				controller.tracker.mu.Unlock()
			}
		})
	}
}

func TestEveryLogControllerIsShutDownWithThePluginWhateverItRegistered(t *testing.T) {
	v1, v2 := startedAndStopped(t, []string{"exec"})
	for name, tracker := range map[string]*trackingController{"v1": v1, "v2": v2} {
		tracker.mu.Lock()
		assert.Equal(t, []string{"logs"}, tracker.shutCalls, "%s is told when the plugin shuts down, so that a session it holds is ended", name)
		tracker.mu.Unlock()
	}
}

func TestTheManagerGivesTheV2LogControllerTheCapabilityItServes(t *testing.T) {
	roots := appstate.NewTestService(t)
	catalog, err := NewCatalog(nil)
	require.NoError(t, err)
	v2 := &trackingController{}

	manager := NewManager(testLogger(t), roots.RootDir(), roots.Plugins(), nil, nil, nil, nil, nil, v2, nil, nil, nil, nil, nil, nil, nil, catalog)

	pm, ok := manager.(*pluginManager)
	require.True(t, ok)
	assert.Same(t, v2, pm.controllerFor(capability.LogV2))
	assert.Nil(t, pm.controllerFor(capability.Log), "no controller was given for contract v1 here, and none is made up")
}

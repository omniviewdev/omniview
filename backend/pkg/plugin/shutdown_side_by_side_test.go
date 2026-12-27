package plugin

import (
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// meetingController ends no plugin's retirement before every plugin's has begun.
type meetingController struct {
	trackingController
	arrived chan string
	release chan struct{}
}

func (c *meetingController) OnPluginShutdown(pluginID string, _ config.PluginMeta) error {
	c.arrived <- pluginID
	<-c.release
	return nil
}

// A quit stops the plugins side by side: one that takes its time does not hold the word to the others, which have until the quit's one bound.
func TestQuitStopsThePluginsSideBySide(t *testing.T) {
	pm := newTestManager(t)
	ctrl := &meetingController{arrived: make(chan string, 2), release: make(chan struct{})}
	pm.connlessControllers[capability.Networker] = ctrl
	for _, id := range []string{"one", "two"} {
		pm.records[id] = &plugintypes.PluginRecord{
			ID: id, Metadata: config.PluginMeta{ID: id}, Phase: lifecycle.PhaseRunning,
			Backend: plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{}),
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		pm.Shutdown()
	}()

	heard := []string{<-ctrl.arrived, <-ctrl.arrived}

	close(ctrl.release)
	<-done
	if heard[0] == heard[1] {
		t.Fatalf("one plugin was stopped twice: %v", heard)
	}
}

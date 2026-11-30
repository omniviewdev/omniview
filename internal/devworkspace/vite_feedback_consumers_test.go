package devworkspace

import "testing"

// Vite keeps serving the module it first read from /@fs/<package>/dist, on the same URL and with no message to the window, so a package that a Vite consumer
// loads must be followed by a restart of the consumers or its edit never reaches the page.
func TestFeedbackRestartsConsumersForEveryBuiltPackageTheyLoad(t *testing.T) {
	t.Parallel()
	for _, node := range []string{"base-ui", "ai-ui", "editors", "runtime", "vite-plugin", "kit"} {
		if !feedbackRestartsConsumers(WatchChange{Nodes: []string{node}}) {
			t.Errorf("a rebuilt %s does not restart the Vite consumers", node)
		}
	}
	for _, node := range []string{"plugin-ui:plugin", "host-frontend", "host-backend", "bindings"} {
		if feedbackRestartsConsumers(WatchChange{Nodes: []string{node}}) {
			t.Errorf("a rebuilt %s restarts the Vite consumers, which do not load it as a package", node)
		}
	}
	if !feedbackRestartsConsumers(WatchChange{RuntimeChanged: true}) {
		t.Error("a runtime change does not restart the Vite consumers")
	}
}

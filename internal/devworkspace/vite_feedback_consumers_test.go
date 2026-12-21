package devworkspace

import "testing"

func TestFeedbackRestartsConsumersForEveryBuiltPackageTheyLoad(t *testing.T) {
	t.Parallel()
	g := &BuildGraph{}
	for _, id := range []string{"base-ui", "ai-ui", "editors", "runtime", "vite-plugin", "kit", "future-package"} {
		change, _ := g.sourceWatchChange(nil, []BuildNode{
			{ID: id, Kind: "javascript"},
			{ID: "plugin-ui:dependent", Kind: "javascript", Dependencies: []string{id}},
			{ID: "plugin-ui:other", Kind: "javascript", Dependencies: []string{"unrelated"}},
			{ID: "host-frontend", Kind: "javascript", Dependencies: []string{id}},
		})
		if !feedbackRestartsConsumers(change) || !change.RestartHostVite || !change.RestartPlugins["dependent"] || change.RestartPlugins["other"] {
			t.Errorf("incorrect restart set after %s publication: %+v", id, change)
		}
	}
	change, _ := g.sourceWatchChange(nil, []BuildNode{
		{ID: "plugin-ui:plugin", Kind: "javascript"},
		{ID: "host-frontend", Kind: "javascript", Dependencies: []string{"plugin-ui:plugin", "kit"}},
	})
	if feedbackRestartsConsumers(change) {
		t.Error("source-only changes must preserve Fast Refresh")
	}
}

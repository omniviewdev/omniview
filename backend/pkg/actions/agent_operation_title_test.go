package actions

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The title of an agent's operation is the name the agent called, when that is a name an MCP client may see, and a fixed label for anything else.
func TestAgentOperationTitleKeepsOnlyAValidMCPName(t *testing.T) {
	const fallback = "Agent operation"
	for name, want := range map[string]string{
		"acme-widgets.v2_sync_all":    "acme-widgets.v2_sync_all",
		"omniview_graph_find":         "omniview_graph_find",
		strings.Repeat("a", 128):      strings.Repeat("a", 128),
		strings.Repeat("a", 129):      fallback,
		"":                            fallback,
		"acme widgets":                fallback,
		"acme/widgets":                fallback,
		"acme\nwidgets":               fallback,
		"acme_wïdgets":                fallback,
		"acme_widgets_<script>alert>": fallback,
	} {
		require.Equal(t, want, agentOperationTitle(name), name)
	}
}

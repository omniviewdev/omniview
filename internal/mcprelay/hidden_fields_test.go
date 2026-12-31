package mcprelay

import (
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The rule for hidden fields holds for each read.
func TestOneRuleForHiddenFieldsInEachRead(t *testing.T) {
	const hidden = "hunter2"
	body, err := resourcev2.JSONToValue([]byte(`{
		"ContainerDefinitions": [{"Name": "web", "Environment": [{"Name": "DB_PASSWORD", "Value": "hunter2"}, {"Name": "GH_PAT", "Value": "hunter2"}, {"Name": "MODE", "Value": "kept-mode"}],
			"Command": ["SENTRY_DSN=hunter2", "COMPASS_URL=kept-url"], "dbPass": "hunter2"}],
		"Tags": [{"Key": "api-token", "Value": "hunter2"}, {"Key": "Owner", "Value": "kept-owner"}, {"KEY": "DB_PASSWORD", "VALUE": "hunter2"}],
		"Definition": "[{\"Value\":\"hunter2\",\"Name\":\"DB_PASSWORD\"},{\"Name\":\"MODE\",\"Value\":\"kept-text\"}]"
	}`))
	require.NoError(t, err)
	h := newHarness(t)
	ctrl, source := generatedController(t)
	source.gets, source.body = true, &body
	observer, ok := ctrl.(catalogObserver)
	require.True(t, ok)
	serveResources(h, ctrl, observer)
	get := findGenerated(t, generatedTools(t, ctrl), "route-a", opGet)
	session := h.connect(t, nil)
	for operation, arguments := range map[string]map[string]any{
		"get":       {"reference": laneReference(get, get.Resource.Type)},
		"enumerate": {"limit": 1},
	} {
		t.Run(operation, func(t *testing.T) {
			result, callErr := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "fixture_resource_read", Arguments: map[string]any{
				"connection_id": "route-a", "operation": operation, "resource_type": get.Resource.Type, "arguments": arguments,
			}})
			text, failed := toolText(t, result, callErr)
			require.False(t, failed, text)
			structured, encodeErr := json.Marshal(result.StructuredContent)
			require.NoError(t, encodeErr)
			for _, shown := range []string{"DB_PASSWORD", "api-token", "kept-mode", "kept-owner", "kept-text", "kept-url"} {
				require.Contains(t, text, shown)
			}
			require.NotContains(t, text, hidden)
			require.NotContains(t, string(structured), hidden)
		})
	}
}

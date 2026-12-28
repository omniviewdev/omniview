package mcprelay

import (
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// A connection of a plugin whose first list has not come is not said to be none, by a tool or through the catalog.
func TestAConnectionOfAPluginThatIsStillReadingIsNotSaidToBeNone(t *testing.T) {
	h := hubRig(t)
	session := h.connect(t, nil)
	through := entryParams(t, h, callToolName, deleteResourceEntry, "no-such", map[string]any{"name": "cm"})
	direct := &mcp.CallToolParams{Name: "kubernetes_delete_resource", Arguments: map[string]any{actions.MCPConnectionID: "no-such", "name": "cm"}}

	h.hub.reading = []string{"kubernetes"}
	for _, params := range []*mcp.CallToolParams{through, direct} {
		text, failed := callNow(t, session, params)
		require.True(t, failed, params.Name)
		assert.Equal(t, refusalStillReading, text, params.Name)
	}

	h.hub.reading = []string{"alpha"}
	text, _ := callNow(t, session, through)
	assert.Equal(t, catalogNoConnection, text, "another plugin's list says nothing of this one")
}

// A list of connections that has no row of a plugin that is still reading says that it is.
func TestAListOfConnectionsSaysThatAPluginIsStillReading(t *testing.T) {
	h := lendingHarness(t)
	session := h.connect(t, nil)
	h.hub.connections["kubernetes"] = nil
	h.hub.reading = []string{"kubernetes"}

	answer, data := connectionsOf(t, session, nil)
	assert.Equal(t, noteConnectionsReading, answer.Note, data)
	text, failed := callNow(t, session, &mcp.CallToolParams{Name: "kubernetes_" + listConnectionsTool, Arguments: map[string]any{}})
	assert.True(t, failed)
	assert.Equal(t, refusalStillReading, text)

	h.hub.reading = nil
	answer, data = connectionsOf(t, session, nil)
	assert.Empty(t, answer.Note, data)
	assert.Empty(t, listedOfPlugin(t, session, "kubernetes"))
}

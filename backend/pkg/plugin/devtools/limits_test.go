package devtools

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devserver"
)

// The lines of the logs tool are bounded by the limits table of agentout. Each row names the
// number the tool had before the table, so a change of a value in the table is a failure here.
func TestTheLogLinesOfTheLogsToolAreTheNumbersTheyWereBeforeTheTable(t *testing.T) {
	host := newFakeHost(devPlugin("p", "Plugin", "resource"))
	for seq := range uint64(1500) {
		host.logs["p"] = append(host.logs["p"], devserver.LogEntry{Seq: seq + 1, Source: "go-build", Message: "line"})
	}
	service, _ := newService(t, host)
	tools := service.MCPTools()
	linesOf := func(arguments string) int {
		var page LogPage
		require.NoError(t, json.Unmarshal(call(t, tools, toolLogs, arguments).StructuredContent, &page))
		return len(page.Entries)
	}
	schema := toolsByName(tools)[toolLogs].ParamsSchema
	require.NotNil(t, schema)

	for _, row := range []struct {
		site      string
		before    int
		effective int
	}{
		{"omniview_dev_logs, no limit (defaultLogLines)", 200, linesOf(`{"plugin_id":"p"}`)},
		{"omniview_dev_logs, limit 1000 (maxToolLogLines)", 1000, linesOf(`{"plugin_id":"p","limit":1000}`)},
		{"omniview_dev_logs, limit over the most is cut to it", 1000, linesOf(`{"plugin_id":"p","limit":1001}`)},
		{"omniview_dev_logs, a huge limit is cut to the most", 1000, linesOf(fmt.Sprintf(`{"plugin_id":"p","limit":%d}`, 1<<30))},
	} {
		assert.Equal(t, row.before, row.effective, row.site)
	}
	assert.True(t, valid(schema, `{"plugin_id":"p","limit":1000}`), "the schema maximum")
	assert.False(t, valid(schema, `{"plugin_id":"p","limit":1001}`), "the schema maximum")
}

package mcprelay

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
)

// BenchmarkReply is what the reply path makes of a value: the cut, the redaction, the envelope and the provenance, for a catalog of 500 tools, a list
// of 200 records and a read of 5,000 log lines, at the least, the default and the most size that a person can set. The value is made before the clock
// starts. It reports the bytes of the whole result as written (result-B/op), which is what the size bounds, and of the text block alone.
func BenchmarkReply(b *testing.B) {
	tool := replyTool("resource.Enumerate")
	records := ResourceCollection{Records: someRecords(200, 200, "b"), Operation: "resource.Enumerate", Target: fixtureTarget(), Returned: 200}
	logs := ResourceLogsResult{Reference: fixtureReference(), Logs: &hostlogs.HeadlessResult{Lines: someLines(5000, "x")}}
	descriptors := someDescriptors(500, "d")
	kinds := []struct {
		name string
		make func(ctx context.Context) (*mcp.CallToolResult, error)
	}{
		{"catalog of 500 tools", func(ctx context.Context) (*mcp.CallToolResult, error) {
			return catalogResult(ctx, fixtureName, "conn-1", catalogRequest{resourceType: "type-3", action: "", after: ""}, descriptors)
		}},
		{"list of 200 records", func(ctx context.Context) (*mcp.CallToolResult, error) { return resourceReply(ctx, tool, records) }},
		{"read of 5000 log lines", func(ctx context.Context) (*mcp.CallToolResult, error) {
			return resourceReply(ctx, replyTool("logs.CreateSession"), logs)
		}},
	}
	for _, kind := range kinds {
		for _, size := range replySizes() {
			b.Run(kind.name+"/"+sizeText(size), func(b *testing.B) {
				ctx := agentout.WithResponseBytes(context.Background(), size)
				var result *mcp.CallToolResult
				var err error
				b.ReportAllocs()
				for b.Loop() {
					result, err = kind.make(ctx)
					if err != nil {
						b.Fatal(err)
					}
				}
				require.NotNil(b, result)
				b.ReportMetric(float64(wireSize(b, result)), "result-B/op")
				b.ReportMetric(float64(len(replyBlock(b, result))), "text-B/op")
			})
		}
	}
}

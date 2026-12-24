package mcprelay

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
)

// BenchmarkHostReply is what the relay makes of the answer of a host family: the redaction, the envelope, the provenance and the measure, for a body of about half
// of what each size holds (a graph answer of 250 nodes is of this size), which the family has cut already. It reports the bytes of the whole result as written.
func BenchmarkHostReply(b *testing.B) {
	tool := ToolInfo{PluginID: "omniview", Name: "omniview/graph.neighbourhood.v1", Host: true}
	for _, size := range replySizes() {
		entry := `{"plugin":"kubernetes","connection_id":"c1","type":"pods","name":"web-0000","reference":{"address":{"provider":"kubernetes","authority":"authority-of-c1","type":"pods","scope":[{"dimension":"namespace","value":"default"}],"id":"web-0000"},"incarnation":"uid-web-0000"},"depth":1,"state":"live"}`
		count := (size / 2) / (2 * len(entry))
		body := []byte(`{"nodes":[` + strings.Repeat(entry+",", count-1) + entry + `],"edges":[]}`)
		b.Run("graph answer/"+sizeText(size), func(b *testing.B) {
			ctx := agentout.WithResponseBytes(context.Background(), size)
			answer := &toolcatalog.Reply{Content: []toolcatalog.Text{{Text: string(body)}}, StructuredContent: body}
			var result *mcp.CallToolResult
			var err error
			b.ReportAllocs()
			for b.Loop() {
				result, err = hostToolResult(ctx, tool, answer)
				if err != nil {
					b.Fatal(err)
				}
			}
			require.NotNil(b, result.StructuredContent)
			b.ReportMetric(float64(wireSize(b, result)), "result-B/op")
		})
	}
}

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
			return catalogResult(ctx, fixtureName, "conn-1", catalogRequest{resourceType: "type-3", action: "", after: "", notOffered: notOffered{}}, descriptors)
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

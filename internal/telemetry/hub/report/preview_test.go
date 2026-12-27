package report

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
)

// The person sends what the preview shows, so it holds all of it: every record and the whole of each.
func TestAPreviewHoldsAllThatIsSent(t *testing.T) {
	const records = 600
	long := strings.Repeat("m", 2000) + "end-of-message"
	var log, plain strings.Builder
	for i := range records {
		fmt.Fprintf(&log, `{"ts":"2026-12-26T10:00:00Z","level":"info","msg":"%d %s","field":"%s"}`+"\n", i, long, long)
		fmt.Fprintf(&plain, `{"n":%d,"v":"%s"}`+"\n", i, long)
	}
	text := strings.Repeat("line\n", 20000) + "last-line"

	table := previewFile(bundle.ItemLogs, bundle.File{Name: "logs/host.jsonl", Data: []byte(log.String()), Records: records})
	require.Len(t, table.Rows, records)
	require.Equal(t, fmt.Sprintf("%d %s", records-1, long), table.Rows[records-1][2])
	require.Equal(t, "field="+long, table.Rows[records-1][3])

	pretty := previewFile(bundle.ItemMetrics, bundle.File{Name: "metrics.jsonl", Data: []byte(plain.String()), Records: records})
	require.Equal(t, records, strings.Count(pretty.Text, "end-of-message"))

	whole := previewFile(bundle.ItemSystem, bundle.File{Name: "system.json", Data: []byte(text), Records: 1})
	require.Equal(t, text, whole.Text)
}

package query

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// A search of 20,000 records of which none matches: what it allocates is not to grow with the records.
func BenchmarkSearchNoMatch(b *testing.B) {
	r := problems.New(nil)
	defer r.Close()
	records := make([]problems.Record, 20_000)
	for i := range records {
		records[i] = problems.Record{
			Key: "k" + strconv.Itoa(i), Severity: severity.Warning, Class: "fixture.widget.crash", Title: "A widget restarts.",
			Labels: map[string]string{"scope.zone": "a"},
		}
	}
	r.Publish(problems.Source{Name: "checks"}, records, nil)
	snapshot := r.Snapshot()
	q, err := Parse("widget scope.zone:a class:*.crash is:open severity:>=warning plugin:none", now, time.UTC)
	require.NoError(b, err)
	b.ReportAllocs()
	for b.Loop() {
		_, _ = Search(snapshot, all(), q, "", 0)
	}
}

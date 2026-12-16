package graphquery

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// Time the two nested calls on the same read. Subtracting percentiles from
// different runs can hide a slow translation or charge a slow store to the hub.
type timedStatementReader struct {
	Reader
	elapsed time.Duration
	calls   int
}

func (r *timedStatementReader) Statement(ctx context.Context, q graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	start := time.Now()
	out, err := r.Reader.Statement(ctx, q)
	r.elapsed += time.Since(start)
	r.calls++
	return out, err
}

// The wide fixture groups scopes by a linear search for each population.
// Report that cost separately, but keep it in the total overhead.
type timedObservation struct {
	*fixture
	elapsed time.Duration
}

func (s *timedObservation) Observe(ctx context.Context, plugin, connection string) (access.Observation, error) {
	start := time.Now()
	out, err := s.fixture.Observe(ctx, plugin, connection)
	s.elapsed += time.Since(start)
	return out, err
}

func BenchmarkWideStatementOverhead(b *testing.B) {
	e := newEstate(b).widened(b, graphhistory.MaxAllow)
	reader := &timedStatementReader{Reader: e.hub.reader}
	source := &timedObservation{fixture: &fixture{env: e.env, allow: e.allow}}
	e.hub.reader = reader
	e.hub.policy = e.policyOf(source)
	query := StatementRequest{Target: e.connection(), Text: benchRelationships}
	read := func() {
		reader.elapsed, reader.calls, source.elapsed = 0, 0, 0
		result, err := e.hub.Statement(e.personCtx, e.person, query)
		if err != nil || len(result.Envelope) == 0 || reader.calls != 2 {
			b.Fatalf("wide statement: %d bytes, %d history calls: %v", len(result.Envelope), reader.calls, err)
		}
	}
	read()
	overhead := make([]time.Duration, b.N)
	var total, extra, observe time.Duration
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		start := time.Now()
		read()
		elapsed := time.Since(start)
		overhead[i] = elapsed - reader.elapsed
		total += elapsed
		extra += overhead[i]
		observe += source.elapsed
	}
	b.StopTimer()
	slices.Sort(overhead)
	b.ReportMetric(float64(overhead[len(overhead)*95/100]), "p95-overhead-ns/op")
	b.ReportMetric(float64(extra)*100/float64(total), "overhead-%")
	b.ReportMetric(float64(observe)/float64(b.N), "fixture-ns/op")
}

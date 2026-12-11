package resource

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const estateBenchProbesPerRoute = 16

func estateBenchMedium() estatePerfConfig {
	return estatePerfConfig{routes: 8, rowsPerRoute: 2_500, catalogTypes: 256, payloadBytes: 512}
}

func estateBenchMatrix(b *testing.B, run func(*testing.B, estatePerfConfig, EstateInventoryPolicy)) {
	b.Helper()
	// Offered rows can exceed quota. The fake provider materializes them only
	// when Enumerate is called. No network, wire encoding, or frontend runs.
	corpora := [...]estatePerfConfig{
		{routes: 4, rowsPerRoute: 250, catalogTypes: 128, payloadBytes: 32 << 10},
		estateBenchMedium(),
		{routes: 16, rowsPerRoute: 6_250, catalogTypes: 512, payloadBytes: 512},
	}
	for _, cfg := range corpora {
		for _, mode := range []struct {
			name   string
			policy EstateInventoryPolicy
		}{{"off", nil}, {"on", estatePerfPolicy}} {
			b.Run(fmt.Sprintf("%d-rows/%s", cfg.rows(), mode.name), func(b *testing.B) { run(b, cfg, mode.policy) })
		}
	}
}

// BenchmarkHostEstateInventoryCold measures activation through scheduler
// settlement after explicit starts and one existing passive match per route.
// Run with -cpu=4 -benchtime=1x -count=3 -benchmem. The reported heap is a
// process-wide post-GC delta above that common passive baseline, not a peak.
func BenchmarkHostEstateInventoryCold(b *testing.B) {
	estateBenchMatrix(b, func(b *testing.B, config estatePerfConfig, policy EstateInventoryPolicy) {
		if b.N != 1 {
			b.Skip("use -benchtime=1x and -count=N for independent cold samples")
		}
		f := newEstatePerfFixture(b, config)
		b.ReportAllocs()
		b.ResetTimer()
		b.StopTimer()
		estateMeasureCold(b, f, policy)
	})
}

func estateMeasureCold(b *testing.B, f *estatePerfFixture, policy EstateInventoryPolicy) {
	search, ctx, retire := f.window(b, true)
	defer retire()
	beforeCalls := f.calls.load()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	b.StartTimer()
	inventory, stop := f.attach(ctx, b, policy)
	defer stop()
	routes := f.config.routes
	if policy == nil {
		routes = 0
	}
	report := estatePerfWait(ctx, b, inventory, routes)
	b.StopTimer()
	runtime.GC()
	runtime.ReadMemStats(&after)
	calls := f.calls.load()
	require.Equal(b, beforeCalls.rejected, calls.rejected)
	require.Zero(b, report.Denied)
	if policy == nil {
		require.Equal(b, beforeCalls, calls)
	} else {
		require.Positive(b, report.Pages)
	}
	store := &f.ctrl.searchObservations
	store.mu.Lock()
	indexed, charge := store.rows, store.cost
	store.mu.Unlock()
	tail := estatePerfName(f.config.rowsPerRoute - 1)
	var tails, sampled int
	for _, route := range f.started {
		if len(estatePerfExact(ctx, b, search, tail, route, 1)) != 0 {
			tails++
		}
		// Probe each equal-size rank bucket at its midpoint.
		for bucket := range estateBenchProbesPerRoute {
			name := estatePerfName((2*bucket + 1) * f.config.rowsPerRoute / (2 * estateBenchProbesPerRoute))
			if len(estatePerfExact(ctx, b, search, name, route, 1)) != 0 {
				sampled++
			}
		}
	}
	require.Equal(b, calls, f.calls.load(), "search probes must stay local")
	b.ReportMetric(float64(report.Pages), "pages/op")
	b.ReportMetric(float64(calls.enumerate-beforeCalls.enumerate), "enumerate-calls/op")
	b.ReportMetric(float64(calls.catalog-beforeCalls.catalog), "catalog-calls/op")
	b.ReportMetric(float64(calls.upstream()-beforeCalls.upstream()), "upstream-calls/op")
	b.ReportMetric(float64(calls.records-beforeCalls.records), "scanned-rows/op")
	b.ReportMetric(float64(report.Omitted), "omitted-rows/op")
	b.ReportMetric(float64(calls.payload-beforeCalls.payload), "provider-payload-B/op")
	b.ReportMetric(float64(report.PeakRunning), "peak-running")
	b.ReportMetric(float64(report.Retained), "inventory-rows/window")
	b.ReportMetric(float64(indexed), "indexed-rows/window")
	b.ReportMetric(float64(charge), "charged-B/window")
	b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)), "retained-delta-B/window")
	b.ReportMetric(float64(tails), "last-row-hits/window")
	b.ReportMetric(float64(sampled), "sample-hits/window")
	b.ReportMetric(float64(report.Exhausted), "exhausted-scopes/window")
	b.ReportMetric(float64(report.Partial), "partial-scopes/window")
	b.ReportMetric(float64(f.config.rows()), "offered-rows/window")
	b.ReportMetric(float64(estateBenchProbesPerRoute*f.config.routes), "sample-probes/window")
}

// BenchmarkHostEstateInventoryMixed runs the settled window with three local
// queries per exact foreground Get. Run with -cpu=4 -benchtime=128x -count=3
// -benchmem for four Go workers and 96 query / 32 Get latency samples per trial.
// BenchmarkHostEstateInventoryDuringScan measures concurrent publication.
func BenchmarkHostEstateInventoryMixed(b *testing.B) {
	estateBenchMatrix(b, func(b *testing.B, config estatePerfConfig, policy EstateInventoryPolicy) {
		f := newEstatePerfFixture(b, config)
		search, ctx, retire := f.window(b, true)
		defer retire()
		inventory, stop := f.attach(ctx, b, policy)
		defer stop()
		routes := config.routes
		if policy == nil {
			routes = 0
		}
		estatePerfWait(ctx, b, inventory, routes)
		traffic := newEstateBenchTraffic(ctx, b, f, search)
		before := f.calls.load()
		var next atomic.Uint64
		samples := newEstateBenchSamples(b.N)
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				i := int(next.Add(1) - 1)
				samples.record(i, traffic.sample(b, i%estateBenchKinds))
			}
		})
		b.StopTimer()
		after := f.calls.load()
		gets := after.get - before.get
		require.EqualValues(b, b.N/estateBenchKinds, gets)
		require.Equal(b, before.enumerate, after.enumerate)
		require.Equal(b, before.rejected, after.rejected)
		b.ReportMetric(float64(after.upstream()-before.upstream())/float64(b.N), "upstream-calls/op")
		b.ReportMetric(float64(gets)/float64(b.N), "get-calls/op")
		samples.report(b)
	})
}

const (
	estateBenchQueryCount = 3
	estateBenchKinds      = estateBenchQueryCount + 1
)

type estateBenchTraffic struct {
	search             *ObservedResourceSearch
	ctx                context.Context
	connection, handle string
	scoped             ObservedResourceScope
}

func newEstateBenchTraffic(ctx context.Context, b *testing.B, f *estatePerfFixture, search *ObservedResourceSearch) estateBenchTraffic {
	b.Helper()
	connection := f.started[1]
	hits := estatePerfExact(ctx, b, search, estatePerfPassive, connection, 1)
	require.Len(b, hits, 1)
	scope := ObservedResourceScope{PluginID: estatePerfPlugin, ConnectionID: connection, ResourceKey: estatePerfType}
	return estateBenchTraffic{search: search, ctx: ctx, connection: connection, handle: hits[0].Handle, scoped: scope}
}

func (t estateBenchTraffic) sample(b *testing.B, kind int) time.Duration {
	started := time.Now()
	if kind == estateBenchQueryCount {
		got, err := t.search.ResolveObservedResource(t.ctx, t.handle)
		elapsed := time.Since(started)
		if err != nil || got.Route.Connection != t.connection {
			b.Errorf("exact Get on %s returned %s: %v", t.connection, got.Route.Connection, err)
		}
		return elapsed
	}
	var query string
	var scope ObservedResourceScope
	switch kind {
	case 0:
		query = "payments"
	case 1:
		query, scope = "metrcs-collector", t.scoped
	default:
		query = "never-present-nonexistent"
	}
	_, err := t.search.SearchObservedResources(t.ctx, query, 20, scope)
	elapsed := time.Since(started)
	if err != nil {
		b.Error(err)
	}
	return elapsed
}

type estateBenchSamples struct{ queries, gets []time.Duration }

func newEstateBenchSamples(n int) estateBenchSamples {
	gets := n / estateBenchKinds
	return estateBenchSamples{queries: make([]time.Duration, n-gets), gets: make([]time.Duration, gets)}
}

func (s estateBenchSamples) record(i int, elapsed time.Duration) {
	group := i / estateBenchKinds
	if i%estateBenchKinds == estateBenchQueryCount {
		s.gets[group] = elapsed
	} else {
		s.queries[i-group] = elapsed
	}
}

func (s estateBenchSamples) report(b *testing.B) {
	estateReportLatency(b, "query", s.queries)
	estateReportLatency(b, "resolve-get", s.gets)
}

func estateReportLatency(b *testing.B, operation string, samples []time.Duration) {
	if len(samples) == 0 {
		return
	}
	slices.Sort(samples)
	for _, percentile := range []int{50, 95} {
		index := (len(samples)*percentile+99)/100 - 1
		b.ReportMetric(float64(samples[index])/float64(time.Microsecond), fmt.Sprintf("%s-p%d-us", operation, percentile))
	}
}

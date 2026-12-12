package resource

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
)

const (
	estateBenchProbesPerRoute = 16
	estateBenchLimit          = 20
	estateBenchWaves          = 32
	estateBenchRareTail       = "quasar-rleay-final"
	estateBenchRareFirst      = "beacon-sentienl-ready"
)

type estateBenchProfile struct {
	name   string
	search EstateSearchOptions
}

func estateBenchDefault() estateBenchProfile {
	return estateBenchProfile{"default", EstateSearchOptions{
		MaxDiskBytes: DefaultEstateDiskBytes, MaxCacheBytes: DefaultEstateCacheBytes,
	}}
}

func estateBenchTight() estateBenchProfile {
	return estateBenchProfile{"tight", EstateSearchOptions{MaxDiskBytes: 256 << 20}}
}

func estateBenchProfiles() [3]estateBenchProfile {
	return [...]estateBenchProfile{{name: "off"}, estateBenchDefault(), estateBenchTight()}
}

func (p estateBenchProfile) enable(b *testing.B, f *estatePerfFixture) EstateInventoryPolicy {
	b.Helper()
	if p.search.MaxDiskBytes == 0 {
		return nil
	}
	f.openDisk(b, p.search)
	return estatePerfPolicy
}

func estateBenchMedium() estatePerfConfig {
	return estatePerfConfig{routes: 8, rowsPerRoute: 2_500, catalogTypes: 256, payloadBytes: 512}
}

func estateBenchLarge() estatePerfConfig {
	return estatePerfConfig{routes: 16, rowsPerRoute: 6_250, catalogTypes: 512, payloadBytes: 512}
}

func estateBenchMatrix(b *testing.B, run func(*testing.B, estatePerfConfig, estateBenchProfile)) {
	b.Helper()
	// The provider materializes only requested pages. No simulated transport
	// delays, network, wire encoding, or frontend runs.
	// Eight recurring short stems, decimal IDs, one namespace, and two rare
	// sentinel names reproduce the baseline's cardinality and text mix.
	corpora := [...]estatePerfConfig{
		{routes: 4, rowsPerRoute: 250, catalogTypes: 128, payloadBytes: 32 << 10},
		estateBenchMedium(),
		estateBenchLarge(),
	}
	for _, cfg := range corpora {
		for _, profile := range estateBenchProfiles() {
			b.Run(fmt.Sprintf("%d-rows/%s", cfg.rows(), profile.name), func(b *testing.B) {
				if b.N != 1 {
					b.Skip("use -benchtime=1x; each trial starts with a fresh controller and index")
				}
				run(b, cfg, profile)
			})
		}
	}
}

// BenchmarkHostEstateInventoryCold measures disk setup through scheduler
// settlement after explicit starts and one passive match per route. Run with
// -cpu=4 -benchtime=1x -count=3 -benchmem. B/op is cumulative allocation;
// retained-delta-B/window is post-GC heap. For peak RSS, run each case as a
// separate precompiled test process under the OS time tool. RSS includes
// file-backed mapped pages; it is not process heap. On macOS set
// OMNIVIEW_ESTATE_BENCH_VMMAP to a new file path and use -count=1 for one
// selected case to capture region sizes and clean/dirty residency after settlement.
func BenchmarkHostEstateInventoryCold(b *testing.B) {
	estateBenchMatrix(b, func(b *testing.B, config estatePerfConfig, profile estateBenchProfile) {
		f := newEstatePerfFixture(b, config)
		b.ReportAllocs()
		b.ResetTimer()
		b.StopTimer()
		estateMeasureCold(b, f, profile)
	})
}

// BenchmarkHostEstateInventoryCapacity checks full 100k ingestion, disk size,
// exhaustive ranking, and exact resolution. Run with -benchtime=1x.
func BenchmarkHostEstateInventoryCapacity(b *testing.B) {
	for _, profile := range [...]estateBenchProfile{estateBenchDefault(), estateBenchTight()} {
		b.Run(profile.name, func(b *testing.B) {
			if b.N != 1 {
				b.Skip("use -benchtime=1x; each trial starts with a fresh controller and index")
			}
			f := newEstatePerfFixture(b, estateBenchLarge())
			f.openDisk(b, profile.search)
			checkEstatePerfColdCoverage(b, f)
			size := f.diskBytes(b)
			require.LessOrEqual(b, size, profile.search.MaxDiskBytes)
			b.ReportMetric(float64(size), "disk-file-B/session")
			b.ReportMetric(float64(f.config.rows()), "inventory-rows/window")
		})
	}
}

func estateMeasureCold(b *testing.B, f *estatePerfFixture, profile estateBenchProfile) {
	search, ctx, retire := f.window(b, true)
	defer retire()
	beforeCalls := f.calls.load()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	b.StartTimer()
	policy := profile.enable(b, f)
	inventory, stop := f.attach(ctx, b, policy)
	defer stop()
	report := estatePerfWait(ctx, b, inventory, estateBenchRoutes(f, policy))
	b.StopTimer()
	runtime.GC()
	runtime.ReadMemStats(&after)
	estateBenchVMSnapshot(b)
	calls := f.calls.load()
	require.Equal(b, beforeCalls.rejected, calls.rejected)
	require.Zero(b, report.Denied)
	if policy == nil {
		require.Equal(b, beforeCalls, calls)
	} else {
		estatePerfComplete(b, f, report, beforeCalls)
		require.LessOrEqual(b, f.diskBytes(b), profile.search.MaxDiskBytes)
	}
	f.clearDiskCache()
	var tails, sampled int
	for _, route := range f.started {
		if len(estatePerfExact(ctx, b, search, estatePerfTail, route, 1)) != 0 {
			tails++
		}
		// Probe each equal-size rank bucket at its midpoint.
		for bucket := range estateBenchProbesPerRoute {
			name := f.name((2*bucket + 1) * f.config.rowsPerRoute / (2 * estateBenchProbesPerRoute))
			if len(estatePerfExact(ctx, b, search, name, route, 1)) != 0 {
				sampled++
			}
		}
	}
	// Keep residency after representative distinct-ID probes separate from
	// the ingestion-only heap measured above.
	postProbes := estateBenchHeap()
	if policy != nil {
		require.Equal(b, f.config.routes, tails)
		require.Equal(b, f.config.routes*estateBenchProbesPerRoute, sampled)
		for _, probe := range []struct{ query, tier string }{
			{"quasar-rel", string(namesearch.NamePrefix)}, {estateBenchRareTail, string(namesearch.Typo)},
		} {
			f.clearDiskCache()
			result := estatePerfQuery(ctx, b, search, probe.query, ObservedResourceScope{}, estateBenchLimit)
			require.False(b, result.Limited)
			require.False(b, result.Incomplete)
			require.False(b, result.CoverageLimited)
			require.Len(b, result.Hits, f.config.routes)
			for _, hit := range result.Hits {
				require.Equal(b, estatePerfTail, hit.ID)
				require.Equal(b, probe.tier, hit.Tier)
			}
		}
	} else {
		require.Zero(b, tails+sampled)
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
	b.ReportMetric(float64(profile.search.MaxDiskBytes), "disk-budget-B/session")
	b.ReportMetric(postProbes-float64(after.HeapAlloc), "post-probes-delta-B/window")
	b.ReportMetric(float64(f.diskBytes(b)), "disk-file-B/session")
	b.ReportMetric(float64(profile.search.MaxCacheBytes), "row-cache-limit-B/session")
	b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)), "retained-delta-B/window")
	b.ReportMetric(float64(tails), "last-row-hits/window")
	b.ReportMetric(float64(sampled), "sample-hits/window")
	b.ReportMetric(float64(report.Exhausted), "exhausted-scopes/window")
	b.ReportMetric(float64(report.Partial), "partial-scopes/window")
	b.ReportMetric(float64(f.config.rows()), "offered-rows/window")
	b.ReportMetric(float64(estateBenchProbesPerRoute*f.config.routes), "sample-probes/window")
}

func estateBenchVMSnapshot(b *testing.B) {
	b.Helper()
	path := os.Getenv("OMNIVIEW_ESTATE_BENCH_VMMAP")
	if path == "" {
		return
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	require.NoError(b, err)
	cmd := exec.CommandContext(b.Context(), "/usr/bin/vmmap", "-wide", strconv.Itoa(os.Getpid()))
	cmd.Stdout, cmd.Stderr = out, out
	runErr := cmd.Run()
	require.NoError(b, out.Close())
	require.NoError(b, runErr)
}

// BenchmarkHostEstateInventoryMixed runs concurrent common, rare and miss
// searches alongside an exact Get. Run with -cpu=4 -benchtime=1x -count=3
// -benchmem. Cold evicts only the userspace row cache before each wave, not the
// OS page cache; warm repeats the same traffic without evicting it.
// The default profile also measures the same loaded database with its cache
// disabled. This control does not contribute to aggregate B/op or ns/op.
func BenchmarkHostEstateInventoryMixed(b *testing.B) {
	estateBenchMatrix(b, func(b *testing.B, config estatePerfConfig, profile estateBenchProfile) {
		f := newEstatePerfFixture(b, config)
		search, ctx, retire := f.window(b, true)
		defer retire()
		policy := profile.enable(b, f)
		beforeScan := f.calls.load()
		inventory, stop := f.attach(ctx, b, policy)
		defer stop()
		report := estatePerfWait(ctx, b, inventory, estateBenchRoutes(f, policy))
		if policy != nil {
			estatePerfComplete(b, f, report, beforeScan)
		}
		traffic := newEstateBenchTraffic(ctx, b, search, f.started[1], estatePerfTail, estateBenchRareTail, policy != nil)
		before := f.calls.load()
		cold, warm := newEstateBenchSamples(estateBenchWaves), newEstateBenchSamples(estateBenchWaves)
		b.ReportAllocs()
		b.ResetTimer()
		estateBenchReadWaves(b, f, traffic, cold, true)
		estateBenchReadWaves(b, f, traffic, warm, false)
		b.StopTimer()
		waves := 2 * estateBenchWaves
		if f.cacheBytes != 0 {
			warmHeap := estateBenchHeap()
			f.disk.SetRowCacheBytes(0)
			b.ReportMetric(warmHeap-estateBenchHeap(), "post-traffic-cache-delta-B/session")
			uncached := newEstateBenchSamples(estateBenchWaves)
			estateBenchReadWaves(b, f, traffic, uncached, false)
			uncached.report(b, "uncached-")
			waves += estateBenchWaves
		}
		after := f.calls.load()
		gets := after.get - before.get
		require.EqualValues(b, waves, gets)
		estateBenchRequireLocalTraffic(b, before, after)
		b.ReportMetric(float64(after.upstream()-before.upstream()), "upstream-calls/trial")
		b.ReportMetric(float64(after.catalog-before.catalog), "catalog-calls/trial")
		b.ReportMetric(float64(gets), "get-calls/trial")
		cold.report(b, "cold-")
		warm.report(b, "warm-")
	})
}

func estateBenchRoutes(f *estatePerfFixture, policy EstateInventoryPolicy) int {
	if policy == nil {
		return 0
	}
	return f.config.routes
}

func estateBenchReadWaves(b *testing.B, f *estatePerfFixture, traffic estateBenchTraffic, samples estateBenchSamples, cold bool) {
	b.Helper()
	var reads sync.WaitGroup
	for wave := range estateBenchWaves {
		if cold {
			f.clearDiskCache()
		}
		traffic.wave(b, &reads, make(chan struct{}), wave, 1, 0, samples)
	}
}

func estateBenchRequireLocalTraffic(b *testing.B, before, after estatePerfCounts) {
	b.Helper()
	// Get admits against the catalog, then validates the returned reference
	// against a fresh catalog. Settled searches must fetch neither.
	const catalogCallsPerGet = 2
	require.Equal(b, catalogCallsPerGet*(after.get-before.get), after.catalog-before.catalog, "only exact Get fetches catalogs")
	require.Equal(b, before.enumerate, after.enumerate)
	require.Equal(b, before.native, after.native)
	require.Equal(b, before.connection, after.connection)
	require.Equal(b, before.scope, after.scope)
	require.Equal(b, before.rejected, after.rejected)
}

const (
	estateBenchCommon = iota
	estateBenchRare
	estateBenchMiss
	estateBenchGet
	estateBenchKinds
)

type estateBenchTraffic struct {
	search                 *ObservedResourceSearch
	ctx                    context.Context
	connection, id, handle string
	rareID, rareQuery      string
	scoped                 ObservedResourceScope
	enabled                bool
	publishing             bool
}

func newEstateBenchTraffic(ctx context.Context, b *testing.B, search *ObservedResourceSearch, connection, rareID, rareQuery string, enabled bool) estateBenchTraffic {
	b.Helper()
	id := rareID
	if !enabled {
		id = estatePerfPassive
	}
	hits := estatePerfExact(ctx, b, search, id, connection, 1)
	require.Len(b, hits, 1)
	scope := ObservedResourceScope{PluginID: estatePerfPlugin, ConnectionID: connection, ResourceKey: estatePerfType}
	return estateBenchTraffic{
		search: search, ctx: ctx, connection: connection, id: id, handle: hits[0].Handle,
		rareID: rareID, rareQuery: rareQuery, scoped: scope, enabled: enabled,
	}
}

func (t estateBenchTraffic) sample(b *testing.B, kind int) time.Duration {
	started := time.Now()
	if kind == estateBenchGet {
		got, err := t.search.ResolveObservedResource(t.ctx, t.handle)
		elapsed := time.Since(started)
		if err != nil || got.Route.Connection != t.connection || got.Reference.Address.ID != t.id ||
			got.Reference.Incarnation == nil || *got.Reference.Incarnation != t.connection+"/"+t.id {
			b.Errorf("exact Get for %s on %s returned %s on %s: %v", t.id, t.connection, got.ID, got.Route.Connection, err)
		}
		return elapsed
	}
	var query string
	var scope ObservedResourceScope
	switch kind {
	case estateBenchCommon:
		query = "payments"
	case estateBenchRare:
		query, scope = t.rareQuery, t.scoped
	default:
		query = "never-present-nonexistent"
	}
	got, err := t.search.SearchObservedResources(t.ctx, query, estateBenchLimit, scope)
	elapsed := time.Since(started)
	if err != nil {
		b.Error(err)
		return elapsed
	}
	if got.Incomplete || !t.publishing && got.CoverageLimited {
		b.Errorf("query %q had incomplete ranking or settled coverage: %+v", query, got)
	}
	switch kind {
	case estateBenchCommon:
		if len(got.Hits) == 0 {
			b.Errorf("common query %q lost all matching rows", query)
		}
	case estateBenchRare:
		if t.enabled && (len(got.Hits) != 1 || got.Hits[0].ID != t.rareID || got.Hits[0].Tier != string(namesearch.Typo)) {
			b.Errorf("rare query %q returned %+v", query, got)
		}
		fallthrough
	case estateBenchMiss:
		if (kind == estateBenchMiss || !t.enabled) && len(got.Hits) != 0 {
			b.Errorf("query %q unexpectedly matched %+v", query, got)
		}
	}
	return elapsed
}

type estateBenchSamples [estateBenchKinds][]time.Duration

func newEstateBenchSamples(groups int) estateBenchSamples {
	var samples estateBenchSamples
	backing := make([]time.Duration, groups*estateBenchKinds)
	for i := range samples {
		samples[i] = backing[i*groups : (i+1)*groups]
	}
	return samples
}

func (s estateBenchSamples) report(b *testing.B, prefix string) {
	query := make([]time.Duration, 0, len(s[estateBenchCommon])*estateBenchGet)
	for _, kind := range [...]int{estateBenchCommon, estateBenchRare, estateBenchMiss} {
		query = append(query, s[kind]...)
	}
	estateReportLatency(b, prefix+"query", query)
	for kind, name := range [...]string{"common", "rare-typo", "miss", "resolve-get"} {
		estateReportLatency(b, prefix+name, s[kind])
	}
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

//go:build darwin || linux

package resource

import (
	"context"
	"os"
	"runtime"
	"runtime/pprof"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// BenchmarkHostEstateInventoryUnchangedRefresh times a second 20k-row pass
// through the regular scheduler. Give one selected trial an unused path
// prefix in OMNIVIEW_ESTATE_REFRESH_PROFILE to compare .before and .after
// heap profiles with go tool pprof -alloc_space -base.
func BenchmarkHostEstateInventoryUnchangedRefresh(b *testing.B) {
	for _, profile := range [...]estateBenchProfile{estateBenchDefault(), estateBenchTight()} {
		b.Run(profile.name, func(b *testing.B) {
			if b.N != 1 {
				b.Skip("use -benchtime=1x; each trial begins with a new inventory")
			}
			estateBenchRefresh(b, profile)
		})
	}
}

func estateBenchRefresh(b *testing.B, profile estateBenchProfile) {
	b.Helper()
	b.StopTimer()
	f := newEstatePerfFixture(b, estateBenchMedium())
	search, ctx, retire := f.window(b, false)
	defer retire()
	policy := profile.enable(b, f)
	initialCalls := f.calls.load()
	initialCPU, started := estateRefreshCPU(b), time.Now()
	inventory, stop := f.attach(ctx, b, policy)
	defer stop()
	initial := estatePerfWait(ctx, b, inventory, f.config.routes)
	initialWall, initialCPU := time.Since(started), estateRefreshCPU(b)-initialCPU
	estatePerfComplete(b, f, initial, initialCalls)
	initialDisk := f.diskBytes(b)
	connection := f.started[0]
	tail := estatePerfExact(ctx, b, search, estatePerfTail, connection, 1)
	require.Len(b, tail, 1)

	repeatCtx, cancel := context.WithTimeout(ctx, estatePerfTimeout)
	defer cancel()
	before := f.calls.load()
	estateRefreshProfile(b, "before")
	b.ReportAllocs()
	b.ResetTimer()
	refreshCPU := estateRefreshCPU(b)
	b.StartTimer()
	estateBenchmarkRefreshDue(inventory)
	wantRefreshes := initial.Refreshes + uint64(f.config.routes)
	refreshed := estatePerfUntil(repeatCtx, b, inventory, func(r EstateInventoryReport) bool {
		return r.Refreshes >= wantRefreshes && r.Pending+r.Running == 0 && r.Exhausted+r.Partial+r.Denied == f.config.routes
	})
	b.StopTimer()
	refreshCPU = estateRefreshCPU(b) - refreshCPU
	estateRefreshProfile(b, "after")
	require.Equal(b, wantRefreshes, refreshed.Refreshes)
	refreshed.Pages -= initial.Pages
	estatePerfComplete(b, f, refreshed, before)
	refreshDisk := f.diskBytes(b)
	const growthDivisor = 4
	require.LessOrEqual(b, refreshDisk-initialDisk, initialDisk/growthDivisor, "unchanged data must reuse index space")
	calls := f.calls.load()
	probeCalls := f.calls.loadForeground()
	f.clearDiskCache()
	freshTail := estatePerfExact(ctx, b, search, estatePerfTail, connection, 1)
	require.Len(b, freshTail, 1)
	require.Equal(b, tail[0].Handle, freshTail[0].Handle, "same incarnation retains its handle")
	estatePerfRequireLocalTraffic(b, probeCalls, f.calls.loadForeground(), 0)

	b.ReportMetric(float64(initialWall)/float64(time.Millisecond), "initial-wall-ms")
	b.ReportMetric(float64(initialCPU)/float64(time.Millisecond), "initial-cpu-ms")
	b.ReportMetric(float64(refreshCPU)/float64(time.Millisecond), "refresh-cpu-ms/op")
	b.ReportMetric(float64(initialDisk), "initial-disk-B")
	b.ReportMetric(float64(refreshDisk), "refresh-disk-B")
	b.ReportMetric(float64(refreshDisk-initialDisk), "disk-growth-B/op")
	b.ReportMetric(float64(refreshed.Pages), "refresh-pages/op")
	b.ReportMetric(float64(calls.catalog-before.catalog), "refresh-catalog-calls/op")
	b.ReportMetric(float64(calls.records-before.records), "refresh-rows/op")
}

func estateBenchmarkRefreshDue(inventory *EstateInventory) {
	// Move only the next deadline. Admission, the provider, continuations,
	// proof replacement and disk commits all run on the normal scheduler.
	inventory.mu.Lock()
	now := time.Now()
	for _, lane := range inventory.lanes {
		for _, batch := range lane.batches {
			batch.refresh = now
		}
	}
	inventory.mu.Unlock()
	signalEstateInventory(inventory.wake)
}

func estateRefreshCPU(b *testing.B) time.Duration {
	b.Helper()
	var usage syscall.Rusage
	require.NoError(b, syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}

func estateRefreshProfile(b *testing.B, stage string) {
	b.Helper()
	prefix := os.Getenv("OMNIVIEW_ESTATE_REFRESH_PROFILE")
	if prefix == "" {
		return
	}
	// Heap profiles may lag two GC cycles; flush outside the measured phase.
	runtime.GC()
	runtime.GC()
	out, err := os.OpenFile(prefix+"."+stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	require.NoError(b, err)
	profileErr := pprof.WriteHeapProfile(out)
	require.NoError(b, out.Close())
	require.NoError(b, profileErr)
}

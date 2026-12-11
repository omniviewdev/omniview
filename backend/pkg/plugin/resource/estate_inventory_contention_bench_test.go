package resource

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	estateScanWaves = 32
	estateScanBeat  = 10 * time.Millisecond
	estateScanSkew  = 500 * time.Microsecond
)

// BenchmarkHostEstateInventoryDuringScan offers 20k rows. Each wave releases
// one real provider page and two staggered batches of three queries and an
// exact Get. The next wave waits for publication, and a continuation stays
// active at the end. Off runs the same traffic and pace over passive receipts.
// Use -benchtime=1x -cpu=4; run off and on in distinct processes to sample peak RSS.
func BenchmarkHostEstateInventoryDuringScan(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		name := "off"
		if enabled {
			name = "on"
		}
		b.Run(name, func(b *testing.B) {
			if b.N != 1 {
				b.Skip("use -benchtime=1x for independent paced scan samples")
			}
			f := newEstatePerfFixture(b, estateBenchMedium)
			baseline := estateBenchHeap()
			b.ReportAllocs()
			b.ResetTimer()
			b.StopTimer()
			live := estateDuringScan(b, f, enabled)
			retired := estateBenchHeap()
			b.ReportMetric(live-baseline, "active-delta-B/window")
			b.ReportMetric(retired-baseline, "retired-delta-B/window")
		})
	}
}

func estateBenchHeap() float64 {
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return float64(stats.HeapAlloc)
}

func estateDuringScan(b *testing.B, f *estatePerfFixture, enabled bool) float64 {
	search, windowCtx, retire := f.window(b, true)
	defer retire()
	ctx, cancel := context.WithTimeout(windowCtx, estatePerfTimeout)
	defer cancel()
	traffic := newEstateBenchTraffic(b, f, search, ctx)
	const readsPerWave = 2 * estateBenchKinds
	samples := newEstateBenchSamples(estateScanWaves * readsPerWave)

	var policy EstateInventoryPolicy
	if enabled {
		policy = estatePerfPolicy
	}
	pages := make(chan chan struct{})
	var waiting atomic.Int32
	f.pageGate = func(ctx context.Context, _ string) error {
		waiting.Add(1)
		defer waiting.Add(-1)
		start := make(chan struct{})
		select {
		case pages <- start:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-start:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	readGate := func() chan struct{} {
		if enabled {
			select {
			case start := <-pages:
				return start
			case <-ctx.Done():
				b.Fatalf("inventory ended before traffic: %v", ctx.Err())
			}
		}
		return make(chan struct{})
	}
	inventory, stop := f.attach(b, ctx, policy)
	defer stop()
	start := readGate()
	before := f.calls.load()
	beat := time.NewTicker(estateScanBeat)
	defer beat.Stop()
	var reads sync.WaitGroup
	overlap := 0
	b.StartTimer()
	for wave := range estateScanWaves {
		select {
		case <-beat.C:
		case <-ctx.Done():
			b.Fatalf("paced scan deadline: %v", ctx.Err())
		}
		for slot := range readsPerWave {
			reads.Go(func() {
				<-start
				if slot >= estateBenchKinds {
					time.Sleep(estateScanSkew)
				}
				samples.record(wave*readsPerWave+slot, traffic.sample(b, slot%estateBenchKinds))
			})
		}
		close(start)
		reads.Wait()
		if enabled {
			if inventory.Report().Pages > uint64(wave) {
				overlap++
			} else {
				estatePerfUntil(b, ctx, inventory, func(report EstateInventoryReport) bool { return report.Pages > uint64(wave) })
			}
		}
		if wave+1 < estateScanWaves {
			start = readGate()
		}
	}
	b.StopTimer()
	published := inventory.Report()
	counts := f.calls.load()
	require.EqualValues(b, estateScanWaves*2, counts.get-before.get)
	require.Zero(b, counts.rejected)
	if enabled {
		require.EqualValues(b, estateScanWaves, published.Pages)
		require.EqualValues(b, estateScanWaves*estatePerfPageSize, published.Retained)
		require.Positive(b, overlap, "publication must overlap the mixed read waves")
		// Leave the next request parked so retirement must cancel actual work.
		readGate()
		require.Positive(b, inventory.Report().Running)
	} else {
		require.Zero(b, counts.enumerate)
	}
	live := estateBenchHeap()
	retire()
	retired := estatePerfUntil(b, ctx, inventory, func(report EstateInventoryReport) bool {
		return report.Windows+report.Pending+report.Running == 0
	})
	require.Zero(b, waiting.Load(), "window retirement must cancel provider work")
	store := &f.ctrl.searchObservations
	store.mu.Lock()
	actors, rows := len(store.actors), store.rows
	store.mu.Unlock()
	require.Zero(b, actors, "retired window must not retain its index")
	require.Zero(b, rows)
	b.ReportMetric(float64(retired.Running), "running-after-retire")
	b.ReportMetric(float64(rows), "rows-after-retire")
	b.ReportMetric(float64(published.Pages), "published-pages/op")
	b.ReportMetric(float64(overlap), "waves-published-by-read-end/op")
	b.ReportMetric(float64(published.Retained), "published-rows/op")
	b.ReportMetric(float64(counts.get-before.get), "get-calls/op")
	b.ReportMetric(float64(counts.enumerate-before.enumerate), "enumerate-entries/op")
	b.ReportMetric(float64(counts.catalog-before.catalog), "catalog-calls/op")
	samples.report(b)
	return live
}

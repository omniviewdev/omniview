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
	estateScanWaves        = 32
	estateScanBeat         = 10 * time.Millisecond
	estateScanSkew         = 500 * time.Microsecond
	estateScanReadsPerWave = 2 * estateBenchKinds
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
			f := newEstatePerfFixture(b, estateBenchMedium())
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
	traffic := newEstateBenchTraffic(ctx, b, f, search)
	samples := newEstateBenchSamples(estateScanWaves * estateScanReadsPerWave)

	var policy EstateInventoryPolicy
	if enabled {
		policy = estatePerfPolicy
	}
	gate := estateScanGate{pages: make(chan chan struct{}), enabled: enabled}
	f.pageGate = gate.hold
	inventory, stop := f.attach(ctx, b, policy)
	defer stop()
	start := gate.next(ctx, b)
	before := f.calls.load()
	overlap := gate.run(ctx, b, inventory, start, traffic, samples)
	published := inventory.Report()
	counts := f.calls.load()
	require.Equal(b, uint64(estateScanWaves*2), counts.get-before.get)
	require.Zero(b, counts.rejected)
	if enabled {
		require.Equal(b, uint64(estateScanWaves), published.Pages)
		require.Equal(b, estateScanWaves*estatePerfPageSize, published.Retained)
		require.Positive(b, overlap, "publication must overlap the mixed read waves")
		// Leave the next request parked so retirement must cancel actual work.
		gate.next(ctx, b)
		require.Positive(b, inventory.Report().Running)
	} else {
		require.Zero(b, counts.enumerate)
	}
	live := estateBenchHeap()
	retire()
	retired := estatePerfUntil(ctx, b, inventory, func(report EstateInventoryReport) bool {
		return report.Windows+report.Pending+report.Running == 0
	})
	require.Zero(b, gate.waiting.Load(), "window retirement must cancel provider work")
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

type estateScanGate struct {
	pages   chan chan struct{}
	waiting atomic.Int32
	enabled bool
}

func (g *estateScanGate) hold(ctx context.Context, _ string) error {
	g.waiting.Add(1)
	defer g.waiting.Add(-1)
	start := make(chan struct{})
	select {
	case g.pages <- start:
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

func (g *estateScanGate) next(ctx context.Context, b *testing.B) chan struct{} {
	b.Helper()
	if !g.enabled {
		return make(chan struct{})
	}
	select {
	case start := <-g.pages:
		return start
	case <-ctx.Done():
		b.Fatalf("inventory ended before traffic: %v", ctx.Err())
		return nil
	}
}

func (g *estateScanGate) run(ctx context.Context, b *testing.B, inventory *EstateInventory, start chan struct{}, traffic estateBenchTraffic, samples estateBenchSamples) int {
	b.Helper()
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
		traffic.wave(b, &reads, start, wave, samples)
		if g.enabled && estateAwaitScanPublication(ctx, b, inventory, uint64(wave+1)) {
			overlap++
		}
		if wave+1 < estateScanWaves {
			start = g.next(ctx, b)
		}
	}
	b.StopTimer()
	return overlap
}

func (t estateBenchTraffic) wave(b *testing.B, reads *sync.WaitGroup, start chan struct{}, wave int, samples estateBenchSamples) {
	for slot := range estateScanReadsPerWave {
		reads.Go(func() {
			<-start
			if slot >= estateBenchKinds {
				time.Sleep(estateScanSkew)
			}
			samples.record(wave*estateScanReadsPerWave+slot, t.sample(b, slot%estateBenchKinds))
		})
	}
	close(start)
	reads.Wait()
}

// Report whether the page published before the foreground batch finished, and
// wait for it if needed so each read wave starts alongside a new publication.
func estateAwaitScanPublication(ctx context.Context, b *testing.B, inventory *EstateInventory, page uint64) bool {
	if inventory.Report().Pages >= page {
		return true
	}
	estatePerfUntil(ctx, b, inventory, func(report EstateInventoryReport) bool { return report.Pages >= page })
	return false
}

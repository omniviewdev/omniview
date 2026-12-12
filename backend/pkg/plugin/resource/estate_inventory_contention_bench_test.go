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

// BenchmarkHostEstateInventoryDuringScan measures reads while the first
// 4,224 of 20,000 offered rows publish. Each wave releases a real page and
// two staggered batches of common, rare and miss queries plus an exact Get.
// A continuation stays active at the end. Off uses the same pace and gets
// a passive receipt instead. Use -benchtime=1x -cpu=4 and fresh processes
// per profile for RSS.
func BenchmarkHostEstateInventoryDuringScan(b *testing.B) {
	estateBenchScan(b, estateBenchMedium(), 0)
}

// BenchmarkHostEstateInventoryLateScan measures the same read waves after
// most of the 100k corpus is already discoverable. The scheduler ingests the
// prefix with production pacing before the timed window starts.
func BenchmarkHostEstateInventoryLateScan(b *testing.B) {
	config := estateBenchLarge()
	estateBenchScan(b, config, config.pages()-estateScanWaves-2)
}

func estateBenchScan(b *testing.B, config estatePerfConfig, prefill int) {
	b.Helper()
	for _, profile := range estateBenchProfiles() {
		b.Run(profile.name, func(b *testing.B) {
			if b.N != 1 {
				b.Skip("use -benchtime=1x for independent paced scan samples")
			}
			f := newEstatePerfFixture(b, config)
			baseline := estateBenchHeap()
			b.ReportAllocs()
			b.ResetTimer()
			b.StopTimer()
			live := estateDuringScan(b, f, profile, prefill)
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

func estateDuringScan(b *testing.B, f *estatePerfFixture, profile estateBenchProfile, prefill int) float64 {
	search, windowCtx, retire := f.window(b, true)
	defer retire()
	ctx, cancel := context.WithTimeout(windowCtx, estatePerfTimeout)
	defer cancel()
	samples := newEstateBenchSamples(estateScanWaves * 2)
	policy := profile.enable(b, f)
	enabled := policy != nil
	gate := estateScanGate{pages: make(chan estateScanPage), enabled: enabled, prefill: int32(prefill)}
	var inventory *EstateInventory
	if enabled {
		f.pageGate = gate.hold
		var stop func()
		inventory, stop = f.attach(ctx, b, policy)
		defer stop()
	}
	start := gate.next(ctx, b)
	connection := f.started[0]
	if enabled {
		if prefill == 0 {
			// Release one page so the selected identity comes from a real
			// commit, not a passive receipt.
			connection = start.connection
			close(start.release)
			prefill = 1
			start = gate.next(ctx, b)
		}
		estateAwaitScanPublication(ctx, b, inventory, uint64(prefill))
	}
	traffic := newEstateBenchTraffic(ctx, b, search, connection, estatePerfFirst, estateBenchRareFirst, enabled)
	traffic.publishing = enabled
	before := f.calls.load()
	var initial, published EstateInventoryReport
	if enabled {
		initial = inventory.Report()
	}
	publishedAtCheck := gate.run(ctx, b, inventory, start, initial.Pages, traffic, samples)
	if enabled {
		published = inventory.Report()
	}
	counts := f.calls.load()
	require.Equal(b, uint64(estateScanWaves*2), counts.get-before.get)
	require.Zero(b, counts.rejected)
	if enabled {
		require.EqualValues(b, prefill, initial.Pages)
		require.Equal(b, initial.Pages+estateScanWaves, published.Pages)
		require.EqualValues(b, counts.records, published.Retained)
		require.Zero(b, published.Omitted+published.Saturations)
		// Leave a real continuation parked so retirement must cancel work.
		gate.next(ctx, b)
		require.Positive(b, inventory.Report().Running)
	} else {
		require.Zero(b, counts.enumerate)
	}
	live := estateBenchHeap()
	retire()
	var retired EstateInventoryReport
	if enabled {
		retired = estatePerfUntil(ctx, b, inventory, func(report EstateInventoryReport) bool {
			return report.Windows+report.Pending+report.Running+report.Retained == 0
		})
	}
	require.Zero(b, gate.waiting.Load(), "window retirement must cancel provider work")
	b.ReportMetric(float64(retired.Running), "running-after-retire")
	b.ReportMetric(float64(retired.Retained), "rows-after-retire")
	b.ReportMetric(float64(published.Pages), "published-pages/op")
	b.ReportMetric(float64(publishedAtCheck), "waves-published-at-post-wave-check/op")
	b.ReportMetric(float64(initial.Retained), "rows-before-waves")
	b.ReportMetric(float64(published.Retained), "published-rows/op")
	b.ReportMetric(float64(counts.get-before.get), "get-calls/op")
	b.ReportMetric(float64(counts.enumerate-before.enumerate), "enumerate-entries/op")
	b.ReportMetric(float64(counts.catalog-before.catalog), "catalog-calls/op")
	samples.report(b, "")
	return live
}

type estateScanPage struct {
	connection string
	release    chan struct{}
}

type estateScanGate struct {
	pages   chan estateScanPage
	entered atomic.Int32
	waiting atomic.Int32
	prefill int32
	enabled bool
}

func (g *estateScanGate) hold(ctx context.Context, connection string) error {
	if g.entered.Add(1) <= g.prefill {
		return nil
	}
	g.waiting.Add(1)
	defer g.waiting.Add(-1)
	page := estateScanPage{connection: connection, release: make(chan struct{})}
	select {
	case g.pages <- page:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-page.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *estateScanGate) next(ctx context.Context, b *testing.B) estateScanPage {
	b.Helper()
	if !g.enabled {
		return estateScanPage{release: make(chan struct{})}
	}
	select {
	case start := <-g.pages:
		return start
	case <-ctx.Done():
		b.Fatalf("inventory ended before traffic: %v", ctx.Err())
		return estateScanPage{}
	}
}

func (g *estateScanGate) run(ctx context.Context, b *testing.B, inventory *EstateInventory, start estateScanPage, initialPages uint64, traffic estateBenchTraffic, samples estateBenchSamples) int {
	b.Helper()
	beat := time.NewTicker(estateScanBeat)
	defer beat.Stop()
	var reads sync.WaitGroup
	publishedAtCheck := 0
	b.StartTimer()
	for wave := range estateScanWaves {
		select {
		case <-beat.C:
		case <-ctx.Done():
			b.Fatalf("paced scan deadline: %v", ctx.Err())
		}
		traffic.wave(b, &reads, start.release, 2*wave, 2, estateScanSkew, samples)
		if g.enabled && estateAwaitScanPublication(ctx, b, inventory, initialPages+uint64(wave+1)) {
			publishedAtCheck++
		}
		if wave+1 < estateScanWaves {
			start = g.next(ctx, b)
		}
	}
	b.StopTimer()
	return publishedAtCheck
}

func (t estateBenchTraffic) wave(b *testing.B, reads *sync.WaitGroup, start chan struct{}, firstGroup, groups int, skew time.Duration, samples estateBenchSamples) {
	for group := range groups {
		for kind := range estateBenchKinds {
			reads.Go(func() {
				<-start
				if group != 0 && skew != 0 {
					time.Sleep(skew)
				}
				samples[kind][firstGroup+group] = t.sample(b, kind)
			})
		}
	}
	close(start)
	reads.Wait()
}

// Sample publication when called, normally after joining all readers in the
// wave. Wait if needed so the next wave only releases one unpublished page.
func estateAwaitScanPublication(ctx context.Context, b *testing.B, inventory *EstateInventory, page uint64) bool {
	if inventory.Report().Pages >= page {
		return true
	}
	estatePerfUntil(ctx, b, inventory, func(report EstateInventoryReport) bool { return report.Pages >= page })
	return false
}

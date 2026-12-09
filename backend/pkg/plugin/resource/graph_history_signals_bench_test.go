package resource

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// What the signals cost the host while windows follow its connections: the comparison of the state of the host that the pump makes, what a hook
// pays to poke it, and what a relist of every type of every connection costs the pump. A window of the settings follows the recording of every
// connection, and each connection a page shows is followed for its data, so these runs have both. Run them with
//
//	go test -run '^$' -bench GraphHistorySignals -benchmem ./backend/pkg/plugin/resource/
//
// The custom metric says how many comparisons the pump made for each second of the storm: the pump compares a connection at most once for every
// interval, whatever the number of pokes, and what every connection shares at most once for every interval too.

// signalBenchSize is how many connections a benchmark holds, and how many types each one observes.
type signalBenchSize struct{ connections, types int }

// signalBenchSizes are the connections a benchmark is run over: a few, and a window with fifty connections of thirty types each.
func signalBenchSizes() []signalBenchSize {
	return []signalBenchSize{{connections: 10, types: 20}, {connections: 50, types: 30}}
}

// signalBench holds the connections of a benchmark with the interests of a settings window and of a window for each connection, on the system's
// clock, and every source the connections observe.
func signalBench(b *testing.B, size signalBenchSize) (*signalRig, []*ingestSource) {
	b.Helper()
	rig := newSignalRigWith(b, ingestSystemClock{})
	var sources []*ingestSource
	for connection := range size.connections {
		observing := make(map[string][]string, size.types)
		for typ := range size.types {
			observing[fmt.Sprintf("type-%d", typ)] = []string{""}
		}
		name := fmt.Sprintf("connection-%d", connection)
		for _, source := range rig.connect(name, observing) {
			sources = append(sources, source)
		}
		_, err := rig.ingest.signals.subscribe(fmt.Sprintf("window-%d", connection), subscribeRequest{
			key: ingestConnectionKey{pluginID: signalPlugin, connection: name}, global: false, data: true, load: "load", replaces: "",
		})
		require.NoError(b, err)
	}
	_, err := rig.ingest.signals.subscribe("settings", subscribeRequest{key: ingestConnectionKey{pluginID: "", connection: ""}, global: true, data: false, load: "load", replaces: ""})
	require.NoError(b, err)
	return rig, sources
}

// BenchmarkGraphHistorySignalsPass times one comparison of the state of the host, over every connection that is followed.
func BenchmarkGraphHistorySignalsPass(b *testing.B) {
	for _, size := range signalBenchSizes() {
		b.Run(fmt.Sprintf("%dx%d", size.connections, size.types), func(b *testing.B) {
			rig, _ := signalBench(b, size)
			rig.ingest.signals.stop()
			rig.ingest.work.Wait()
			now := time.Now()
			b.ResetTimer()
			for range b.N {
				rig.ingest.signals.dirtyAll.Store(true)
				// The interval of every connection has ended since the last pass, so each is compared.
				now = now.Add(graphHistorySignalInterval)
				rig.ingest.signals.reconcileAll(now)
			}
		})
	}
}

// BenchmarkGraphHistorySignalsPassOfAConnection times the comparison of one connection that a source poked: what a relist of a connection costs the
// pump, once for each interval, whatever the number of connections that are followed.
func BenchmarkGraphHistorySignalsPassOfAConnection(b *testing.B) {
	for _, size := range signalBenchSizes() {
		b.Run(fmt.Sprintf("%dx%d", size.connections, size.types), func(b *testing.B) {
			rig, _ := signalBench(b, size)
			signals := rig.ingest.signals
			signals.stop()
			rig.ingest.work.Wait()
			key := ingestConnectionKey{pluginID: signalPlugin, connection: "connection-0"}
			b.ResetTimer()
			for range b.N {
				signals.mu.Lock()
				signals.conns[key].dirty, signals.conns[key].compared = true, time.Time{}
				signals.mu.Unlock()
				signals.reconcileDue(time.Now())
			}
		})
	}
}

// BenchmarkGraphHistorySignalsPoke times what a hook pays to say that something may have changed, while the pump runs: a connection's own hook, and a
// hook of something every connection shares.
func BenchmarkGraphHistorySignalsPoke(b *testing.B) {
	rig, _ := signalBench(b, signalBenchSizes()[0])
	key := ingestConnectionKey{pluginID: signalPlugin, connection: "connection-0"}
	b.Run("a connection", func(b *testing.B) {
		b.ResetTimer()
		for range b.N {
			rig.ingest.stateChangedOf(key)
		}
	})
	b.Run("every connection", func(b *testing.B) {
		b.ResetTimer()
		for range b.N {
			rig.ingest.stateChanged()
		}
	})
}

// BenchmarkGraphHistorySignalsRelistStorm times a relist of every type of every connection: each source observes nothing and then
// observes again, which is two pokes, while the pump runs on the system's clock.
func BenchmarkGraphHistorySignalsRelistStorm(b *testing.B) {
	for _, size := range signalBenchSizes() {
		b.Run(fmt.Sprintf("%dx%d", size.connections, size.types), func(b *testing.B) {
			rig, sources := signalBench(b, size)
			before := rig.ingest.signals.passes.Load()
			b.ResetTimer()
			for range b.N {
				for _, source := range sources {
					source.relistSoon()
					source.listingTaken(source.requested(), []string{""}, true)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(rig.ingest.signals.passes.Load()-before)/b.Elapsed().Seconds(), "passes/s")
			b.ReportMetric(float64(len(sources)*2), "pokes/op")
			require.NoError(b, rig.ingest.Shutdown(context.Background()))
		})
	}
}

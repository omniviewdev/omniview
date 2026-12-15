package resource

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// What the state feed costs the host while windows follow its connections: the comparison of the state of the host that the pump makes, what a hook pays to poke it, and what a relist of every
// type of every connection costs the pump. A window of the settings follows the recording of every connection, and each connection a page shows is followed, so these runs have both. Run them with
//
//	go test -run '^$' -bench GraphWatchState -benchmem ./backend/pkg/plugin/resource/
//
// The custom metric says how many comparisons the pump made for each second of the storm: the pump compares a connection at most once for every interval, whatever the number of pokes, and what
// every connection shares at most once for every interval too.

// stateBenchSize is how many connections a benchmark holds, and how many types each one observes.
type stateBenchSize struct{ connections, types int }

// stateBenchSizes are the connections a benchmark is run over: a few, and a window with fifty connections of thirty types each.
func stateBenchSizes() []stateBenchSize {
	return []stateBenchSize{{connections: 10, types: 20}, {connections: 50, types: 30}}
}

// stateBench holds the connections of a benchmark with the watches of a settings window and of a window for each connection, on the system's clock, and every source the connections observe.
func stateBench(b *testing.B, size stateBenchSize) (*stateRig, []*ingestSource) {
	b.Helper()
	rig := newStateRigWith(b, ingestSystemClock{})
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
		_, err := rig.a.service.Watch(rig.a.ctx, GraphWatchRequest{
			Changes: &graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: statePlugin, Connection: name, Types: nil}}, Root: nil},
			State:   &graphquery.WatchState{PluginID: statePlugin, Connection: name}, Load: "load", Replaces: "", Cursor: "",
		})
		require.NoError(b, err)
	}
	_, err := rig.a.service.Watch(rig.a.ctx, GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: "", Connection: ""}, Load: "load", Replaces: "", Cursor: ""})
	require.NoError(b, err)
	return rig, sources
}

// BenchmarkGraphWatchStatePass times one comparison of the state of the host, over every connection that is followed.
func BenchmarkGraphWatchStatePass(b *testing.B) {
	for _, size := range stateBenchSizes() {
		b.Run(fmt.Sprintf("%dx%d", size.connections, size.types), func(b *testing.B) {
			rig, _ := stateBench(b, size)
			rig.state.stop()
			rig.ingest.work.Wait()
			now := time.Now()
			b.ResetTimer()
			for range b.N {
				rig.state.dirtyAll.Store(true)
				// The interval of every connection has ended since the last pass, so each is compared.
				now = now.Add(graphquery.WatchInterval)
				rig.state.reconcileAll(now)
			}
		})
	}
}

// BenchmarkGraphWatchStatePassOfAConnection times the comparison of one connection that a source poked: what a relist of a connection costs the pump, once for each interval, whatever the number of
// connections that are followed.
func BenchmarkGraphWatchStatePassOfAConnection(b *testing.B) {
	for _, size := range stateBenchSizes() {
		b.Run(fmt.Sprintf("%dx%d", size.connections, size.types), func(b *testing.B) {
			rig, _ := stateBench(b, size)
			state := rig.state
			state.stop()
			rig.ingest.work.Wait()
			key := ingestConnectionKey{pluginID: statePlugin, connection: "connection-0"}
			state.pokeConn(key)
			b.ResetTimer()
			for range b.N {
				state.mu.Lock()
				state.conns[key].dirty, state.conns[key].compared = true, time.Time{}
				state.mu.Unlock()
				state.reconcileDue(time.Now())
			}
		})
	}
}

// BenchmarkGraphWatchStatePoke times what a hook pays to say that something may have changed, while the pump runs: a connection's own hook, and a hook of something every connection shares.
func BenchmarkGraphWatchStatePoke(b *testing.B) {
	rig, _ := stateBench(b, stateBenchSizes()[0])
	key := ingestConnectionKey{pluginID: statePlugin, connection: "connection-0"}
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

// BenchmarkGraphWatchStateRelistStorm times a relist of every type of every connection: each source observes nothing and then observes again, which is two pokes, while the pump runs on the system's clock.
func BenchmarkGraphWatchStateRelistStorm(b *testing.B) {
	for _, size := range stateBenchSizes() {
		b.Run(fmt.Sprintf("%dx%d", size.connections, size.types), func(b *testing.B) {
			rig, sources := stateBench(b, size)
			before := rig.state.passes.Load()
			b.ResetTimer()
			for range b.N {
				for _, source := range sources {
					source.relistSoon()
					source.listingTaken(source.requested(), []string{""}, true)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(rig.state.passes.Load()-before)/b.Elapsed().Seconds(), "passes/s")
			b.ReportMetric(float64(len(sources)*2), "pokes/op")
			require.NoError(b, rig.ingest.Shutdown(context.Background()))
		})
	}
}

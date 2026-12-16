package graphquery

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
)

// The benchmarks of the registry of watches, over the in-memory reference of the seam and the clock of a test. Run them with
//
//	go test -run '^$' -bench BenchmarkWatch -benchmem ./backend/pkg/graphquery/
//
// BenchmarkWatchCommitted is what the sink's goroutine pays for one notice of a commit, which the plan's row bounds at under a millisecond with a thousand idle watches.
// BenchmarkWatchCommitToNudge and BenchmarkWatchCommitToNext are what one commit costs the registry before a window is told, and before a caller that waits has its delta, with the
// registry's real coalescing: the first commit after a quiet interval goes at once. BenchmarkWatchMemory is the memory of a watch, and BenchmarkWatchBurst what a burst of a busy
// connection costs the history in reads, and a window in nudges, for a watch of the connection and for a watch of a neighbourhood that the burst does not touch.

// bulkTypes names n types of one connection.
func bulkTypes(n int) []string {
	types := make([]string, n)
	for i := range types {
		types[i] = fmt.Sprintf("type-%04d", i)
	}
	return types
}

// watchTypes takes a watch of each of the types of the bulk connection, for the host, which may hold the most.
func (r *watchRig) watchTypes(types []string) {
	r.t.Helper()
	host, ctx := r.principal(invocation.KindHost, "")
	for _, typ := range types {
		_, err := r.hub.Watch(ctx, host, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: "bulk", Connection: "b1", Types: []string{typ}}}, Root: nil}, State: nil,
			Notify: false, Load: "", Replaces: "", Cursor: "",
		}, DetailTrimmed)
		if err != nil {
			r.t.Fatal(err)
		}
	}
}

func BenchmarkWatchCommitted(b *testing.B) {
	for _, idle := range []int{0, 1, 100, 1000} {
		b.Run(fmt.Sprintf("idle=%d", idle), func(b *testing.B) {
			rig := newWatchRig(b, true)
			types := bulkTypes(max(idle, 1))
			rig.sources.set(accesstest.Observing("bulk", "b1", rig.env, types...))
			rig.watchTypes(types[:idle])
			event := graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.foreignNodes()}}
			b.ReportAllocs()
			for b.Loop() {
				rig.hub.Committed(event)
			}
		})
	}
	// A notice of a commit that every watch follows, repeated while they are all marked already, which is what a burst costs the sink for each commit after the first of an interval.
	for _, matching := range []int{1, 100, 1000} {
		b.Run(fmt.Sprintf("matching=%d", matching), func(b *testing.B) {
			rig := newWatchRig(b, true)
			rig.followPods(matching)
			event := graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}}
			b.ReportAllocs()
			for b.Loop() {
				rig.hub.Committed(event)
			}
		})
	}
}

// followPods takes a watch of the pods of each of n connections that observe them, so that one commit of pods marks n entries. The nudges are dropped: a benchmark of them is
// the work of the registry and not the log of a test.
func (r *watchRig) followPods(n int) {
	r.t.Helper()
	r.hub.watches.nudge = func(string, Nudge) {}
	host, ctx := r.principal(invocation.KindHost, "")
	for i := range n {
		connection := fmt.Sprintf("b%04d", i)
		r.sources.set(accesstest.Observing("bulk", connection, r.env, "pods"))
		if _, err := r.hub.Watch(ctx, host, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: "bulk", Connection: connection, Types: nil}}, Root: nil}, State: nil,
			Notify: true, Load: "", Replaces: "", Cursor: "",
		}, DetailTrimmed); err != nil {
			r.t.Fatal(err)
		}
	}
}

// BenchmarkWatchFanout is one commit that n watches follow, through the registry and to a nudge of each: the notice, the production of each entry and the watch stage. The
// first commit of an interval is told at once, so the clock is moved a quiet interval on.
func BenchmarkWatchFanout(b *testing.B) {
	for _, watches := range []int{1, 100, 1000} {
		b.Run(fmt.Sprintf("watches=%d", watches), func(b *testing.B) {
			rig := newWatchRig(b, true)
			rig.followPods(watches)
			event := graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}}
			b.ReportAllocs()
			for b.Loop() {
				rig.clock.Advance(WatchInterval)
				rig.hub.Committed(event)
				rig.step()
			}
		})
	}
}

// followLinks takes a watch of the neighbourhood of each of n pods that follows links, for the host, each with an entry of its own: the first reading of them also name the connection b1 of another plugin, which
// the others do not read. The nudges are dropped, as followPods drops them.
func (r *watchRig) followLinks(n, reading int) {
	r.t.Helper()
	r.hub.watches.nudge = func(string, Nudge) {}
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("pod-%04d", i)
	}
	r.listPods(names...)
	r.settle()
	r.sources.set(accesstest.Observing("bulk", "b1", r.env, "pods"))
	host, ctx := r.principal(invocation.KindHost, "")
	for i, name := range names {
		var also []WatchConnection
		if i < reading {
			also = []WatchConnection{{PluginID: "bulk", Connection: "b1", Types: nil}}
		}
		if _, err := r.hub.Watch(ctx, host, WatchRequest{Changes: r.rootOf(name, true, also...), State: nil, Notify: true, Load: "", Replaces: "", Cursor: ""}, DetailTrimmed); err != nil {
			r.t.Fatal(err)
		}
	}
}

// BenchmarkWatchLinksChanged is one change of the host's live key index, told to a registry that holds a thousand watches that follow links, each of a neighbourhood of its own, with eight rules in force of which the
// last joins the kind that changed: the call walks the entries that follow links under the registry's lock and marks those whose reach reads the connection that changed, and "reading" is how many of the watches do.
// "first" is the call that comes after a quiet interval, which marks them and wakes the pump (the turn of the pump that tells them is outside the timer); "marked" is a call that comes while they are marked already, which
// is what each change after the first of an interval costs the goroutine of the source that fed the index; "delivered" is the call and the turn of the pump that tells the watches that read the connection, to the
// nudge handed to the goroutine of their owner.
func BenchmarkWatchLinksChanged(b *testing.B) {
	const watches = 1000
	for _, reading := range []int{10, watches} {
		for _, state := range []string{"first", "marked", "delivered"} {
			b.Run(fmt.Sprintf("watches=%d/reading=%d/%s", watches, reading, state), func(b *testing.B) { benchLinksChanged(b, watches, reading, state) })
		}
	}
}

// benchLinksChanged is a leaf of BenchmarkWatchLinksChanged: it holds the registry to the watches it says, and times the change in the state.
func benchLinksChanged(b *testing.B, watches, reading int, state string) {
	b.Helper()
	rules := make([]graphhistory.KeyLinkRule, 8)
	for i := range rules {
		kind := fmt.Sprintf("bench.kind-%d", i)
		rules[i] = graphhistory.KeyLinkRule{
			Name: "uses-" + kind, Join: graphhistory.JoinReference, Kind: kind, With: "", Agree: nil, Relationship: "uses", Sense: graphhistory.SenseForward, Strength: graphhistory.KeyStrong,
		}
	}
	kinds, changed := []string{rules[len(rules)-1].Kind}, access.Key{Plugin: "bulk", Connection: "b1"}
	rig := newWatchRig(b, true)
	source := &worldSource{Index: links.New(links.DefaultLimits()), rules: rules}
	b.Cleanup(source.Close)
	rig.hub.links = source
	rig.followLinks(watches, reading)
	rig.step()
	if followers, readers := rig.hub.watches.linkReaders(changed); followers != watches || readers != reading {
		b.Fatalf("%d entries follow links, of which %d read the connection: expected %d and %d", followers, readers, watches, reading)
	}
	change := func() { rig.hub.LinksChanged(changed.Plugin, changed.Connection, kinds, false) }
	b.ReportAllocs()
	switch state {
	case "marked":
		change()
		for b.Loop() {
			change()
		}
	case "delivered":
		for b.Loop() {
			rig.clock.Advance(WatchInterval)
			change()
			rig.step()
		}
	default:
		for b.Loop() {
			b.StopTimer()
			rig.clock.Advance(WatchInterval)
			rig.step()
			b.StartTimer()
			change()
		}
	}
}

// linkReaders says how many entries follow links, and how many of them read a connection as far as their links go.
func (r *registry) linkReaders(key access.Key) (int, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	reading := 0
	for _, e := range r.linking {
		if e.reads(key) {
			reading++
		}
	}
	return len(r.linking), reading
}

func BenchmarkWatchCommitToNudge(b *testing.B) {
	rig := newWatchRig(b, false)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	rig.watchConnection(window, ctx, "bench")
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		// A quiet interval has passed: the commit is told at once.
		rig.clock.Advance(WatchInterval)
		told := rig.log.count()
		rig.updatePod("web-0", fmt.Sprintf("rev-%d", i))
		rig.log.wait(told + 1)
	}
}

// BenchmarkWatchCommitToNext is a commit, and the delta that a call of Next that waits for it returns. The reference answers a read from the whole of its history, so the rig is
// built again after every 256 commits: the figure is the registry's and the hub's, and does not grow with the length of the run.
func BenchmarkWatchCommitToNext(b *testing.B) {
	const window = 256
	var (
		rig     *watchRig
		caller  invocation.Principal
		ctx     context.Context
		watched Watch
		cursor  string
	)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if i%window == 0 {
			b.StopTimer()
			rig = newWatchRig(b, false)
			rig.listPods("web-0")
			rig.settle()
			caller, ctx = rig.window()
			watched = rig.watchConnection(caller, ctx, "bench")
			cursor = watched.Cursor
			b.StartTimer()
		}
		rig.clock.Advance(WatchInterval)
		done := make(chan Delta, 1)
		go func(from string) {
			delta, err := rig.hub.Next(ctx, caller, watched.Token, from, MaxWatchWait, DetailTrimmed)
			if err != nil {
				b.Error(err)
			}
			done <- delta
		}(cursor)
		rig.clock.waitArmed(1)
		rig.updatePod("web-0", fmt.Sprintf("rev-%d", i))
		cursor = (<-done).Cursor
	}
}

func BenchmarkWatchMemory(b *testing.B) {
	const watches = 1000
	for _, shared := range []bool{false, true} {
		name := "distinct-entries"
		if shared {
			name = "one-entry"
		}
		b.Run(fmt.Sprintf("watches=%d/%s", watches, name), func(b *testing.B) {
			for b.Loop() {
				b.StopTimer()
				rig := newWatchRig(b, true)
				types := bulkTypes(watches)
				rig.sources.set(accesstest.Observing("bulk", "b1", rig.env, types...))
				runtime.GC()
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				b.StartTimer()
				if shared {
					rig.watchTypes(slices.Repeat(types[:1], watches))
				} else {
					rig.watchTypes(types)
				}
				b.StopTimer()
				runtime.GC()
				runtime.ReadMemStats(&after)
				b.ReportMetric(float64(after.HeapAlloc-before.HeapAlloc)/watches, "B/watch")
				runtime.KeepAlive(rig)
				b.StartTimer()
			}
		})
	}
}

// BenchmarkWatchBurst plays one second of a busy connection: 30 pods commit, 33 ms apart. It reports the reads the registry made of the history, and the nudges it sent, for a
// watch of the connection, and for a watch of the neighbourhood of a pod that the burst does not touch. Time is the clock of the benchmark, so that the figures are counts.
func BenchmarkWatchBurst(b *testing.B) {
	for _, root := range []bool{false, true} {
		name := "connection"
		if root {
			name = "root"
		}
		b.Run(name, func(b *testing.B) {
			var reads, nudges int
			for b.Loop() {
				b.StopTimer()
				rig := newWatchRig(b, true)
				rig.listPods("quiet", "busy")
				rig.settle()
				window, ctx := rig.window()
				if root {
					rig.watchRoot(window, ctx, rig.rootOf("quiet", false))
				} else {
					rig.watchConnection(window, ctx, "bench")
				}
				readsBefore, nudgesBefore := rig.reader.calls("Changes")+rig.reader.calls("PopulationChanges"), rig.log.count()
				b.StartTimer()
				for i := range 30 {
					rig.updatePod("busy", fmt.Sprintf("burst-%d", i))
					rig.settle()
					rig.step()
					rig.clock.Advance(33 * time.Millisecond)
					rig.step()
				}
				rig.advance(WatchInterval)
				reads += rig.reader.calls("Changes") + rig.reader.calls("PopulationChanges") - readsBefore
				nudges += rig.log.count() - nudgesBefore
			}
			b.ReportMetric(float64(reads)/float64(b.N), "reads/burst")
			b.ReportMetric(float64(nudges)/float64(b.N), "nudges/burst")
		})
	}
}

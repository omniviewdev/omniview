package resource

import (
	"context"
	"runtime"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The benchmarks of what the host does between an upstream's frame and the windows that read it (V2): the fan-out of a change to the windows that share a session, what views that read
// something else cost a change, the timers a host with idle views holds, and what 256 bindings hold. Run them with
//
//	go test -run '^$' -bench ViewDataDelivery -benchmem ./backend/pkg/plugin/resource/
//
// They time the host's work and not its waiting: the delivery tells a window at once (the interval between two batches is 0), and a window's budget is so large that it holds nothing
// back. A benchmark sends a change as fast as it is told, for as long as the framework asks, which is far more than 4 MiB in a second and 16 MiB in all: a window with its real budget
// is over it after a few thousand changes and is told the rest at 250 ms and then 1 s, as it should be (backend/pkg/viewdata/budget_test.go), and that is not what these time. Each delta is one record
// of the Pod type, sent to a stream that a fixture provider opened. A leaf that times changes reports one delta as the time from the frame to the last window's dispatch: its p50, p95 and
// p99 and its largest (p50-ns/op, p95-ns/op, p99-ns/op, max-ns/op), and ns/op is the mean of the round, which includes handing the answer to the benchmark.
const (
	// benchIdleWindowViews is how many views each idle window holds: under the cap of views in one window.
	benchIdleWindowViews = 250
	// benchBindingConnections and benchBindingsPerConnection give 256 distinct bindings under the cap of upstream sessions of one connection.
	benchBindingConnections    = 4
	benchBindingsPerConnection = 64
	// benchQuiet is how long a host with idle views is watched for timers.
	benchQuiet = 300 * time.Millisecond
	// benchWait is how long the fixture waits for something the host owes it before it says that the host did not.
	benchWait = 2 * time.Minute
)

// benchWindow is a native window that notes what it is told: the time of each change, and each end of a snapshot.
type benchWindow struct {
	application.Window
	rig *sourceBenchRig
}

func (w *benchWindow) DispatchWailsEvent(event *application.CustomEvent) {
	at := time.Now()
	batch, _ := event.Data.(viewdata.Batch)
	for i := range batch.Events {
		switch batch.Events[i].Kind {
		case viewdata.KindChanges:
			w.rig.changes <- at
		case "snapshotEnd":
			w.rig.ends.Add(1)
		}
	}
}

// sourceBenchRig is a host with one plugin whose Pod type declares a namespace dimension and live updates, so that one list is opened for as many bindings as a benchmark needs, and
// windows that note when they are told.
type sourceBenchRig struct {
	b        *testing.B
	ctrl     *controller
	provider *scriptedSourceProvider
	windows  *deliveryWindows
	// changes is the time each change was told to a window, and ends counts the ends of snapshots that windows were told.
	changes chan time.Time
	ends    atomic.Int64
	// armed counts the timers that the delivery and the coordinator set.
	armed atomic.Int64
}

func newSourceBenchRig(b *testing.B) *sourceBenchRig {
	b.Helper()
	ctrl, _ := newTestControllerWithEmitter(b)
	base := &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog("p1", "native::Pod")
			catalog.Types[0].QueryDimensions = []resourcev2.Dimension{{Name: "namespace"}}
			catalog.Types[0].Capabilities = append(catalog.Types[0].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Guarantee: resourcev2.ContinuityBestEffort})
			for i := range catalog.Types[0].Capabilities {
				catalog.Types[0].Capabilities[i].Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
			}
			return catalog, nil
		},
	}
	r := &sourceBenchRig{
		b: b, ctrl: ctrl, provider: &scriptedSourceProvider{mockProvider: base, opens: make(chan scriptedSourceOpen, 4096)},
		windows: newDeliveryWindows(), changes: make(chan time.Time, 1<<16),
	}
	registerMockPlugin(ctrl, "p1", r.provider)
	// As the fixture of the unit tests does: tell at once, and give a window a budget that nothing uses up. The charge of the budget is still made for every batch.
	ctrl.sources.delivery = viewdata.NewDelivery(ctrl.sources.resyncOwner, ctrl.sources.announceOwner, viewdata.WithInterval(0), viewdata.WithBudget(1<<32, 1<<32),
		viewdata.WithClock(time.Now, func(wait time.Duration, call func()) func() bool {
			r.armed.Add(1)
			return time.AfterFunc(wait, call).Stop
		}))
	ctrl.sources.delivery.SetWindows(r.windows)
	ctrl.sources.after = func(wait time.Duration) <-chan time.Time {
		r.armed.Add(1)
		return time.After(wait)
	}
	return r
}

// target is the binding of the list of a connection to one namespace, or to all of them with none.
func (r *sourceBenchRig) target(connection, namespace string) ResolvedTarget {
	r.b.Helper()
	scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
	if namespace != "" {
		values := []string{namespace}
		scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &values}}
	}
	ctx, route := testInvocationContext(), resourcev2.AccessRoute{Connection: connection}
	catalog, err := r.ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
	if err != nil {
		r.b.Fatal(err)
	}
	target, err := r.ctrl.ResolveTarget(ctx, "p1", ResolveTargetRequest{Route: route, Type: "native::Pod", Representation: catalog.Types[0].Representations[0].ID, Scope: scope})
	if err != nil {
		r.b.Fatal(err)
	}
	return target
}

// window makes a window of the host, which the delivery reaches, and retires it when the benchmark ends.
func (r *sourceBenchRig) window() context.Context {
	scope := invocation.NewScope(invocation.KindWindow)
	r.windows.reach(scope.Principal().Owner(), &benchWindow{Window: nil, rig: r})
	r.b.Cleanup(func() { r.ctrl.RetireSourceOwner(scope.Principal().Owner()) })
	return scope.Context(context.Background())
}

// open opens a view of the binding for the window and syncs it, as a page does.
func (r *sourceBenchRig) open(ctx context.Context, target ResolvedTarget) {
	r.b.Helper()
	opened, err := r.ctrl.OpenSourceView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
	if err != nil {
		r.b.Fatal(err)
	}
	if err = r.ctrl.SyncSourceView(ctx, "p1", opened.ViewID); err != nil {
		r.b.Fatal(err)
	}
}

// settle answers each of the next upstreams that open with an empty snapshot, and waits until the windows have been told that the views that read them have it: views more ends of
// snapshots than before. It returns the last of the upstreams.
func (r *sourceBenchRig) settle(upstreams int, views int64) scriptedSourceOpen {
	r.b.Helper()
	want := r.ends.Load() + views
	var open scriptedSourceOpen
	for range upstreams {
		select {
		case open = <-r.provider.opens:
		case <-time.After(benchWait):
			r.b.Fatal("an upstream did not open")
		}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	}
	for deadline := time.Now().Add(benchWait); r.ends.Load() < want; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			r.b.Fatalf("the windows were told %d of %d ends of snapshots", r.ends.Load(), want)
		}
	}
	return open
}

// deltas sends one change of a new record to the upstream for each time that b.Loop goes round, and times it from the frame to the last of the readers' windows being told. It reports
// the p50 and the p95 of those times.
func (r *sourceBenchRig) deltas(open scriptedSourceOpen, target ResolvedTarget, readers int) {
	r.b.Helper()
	watchdog := time.AfterFunc(benchWait, func() { panic("a change was not told to every window that reads it") })
	defer watchdog.Stop()
	var took []time.Duration
	for r.b.Loop() {
		id := "row-" + strconv.Itoa(len(took))
		sent := time.Now()
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
			Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(target.Target, id, ""))},
		}}}})
		var last time.Time
		for range readers {
			if at := <-r.changes; at.After(last) {
				last = at
			}
		}
		took = append(took, last.Sub(sent))
	}
	slices.Sort(took)
	r.b.ReportMetric(float64(took[len(took)/2]), "p50-ns/op")
	r.b.ReportMetric(float64(took[min(len(took)-1, len(took)*95/100)]), "p95-ns/op")
	r.b.ReportMetric(float64(took[min(len(took)-1, len(took)*99/100)]), "p99-ns/op")
	r.b.ReportMetric(float64(took[len(took)-1]), "max-ns/op")
}

// BenchmarkViewDataDelivery times what the host does for the windows that read a session, and what it holds for them.
//
// fanout: one list in several windows, which is one upstream: a change is told to each window. Its leaf windows=4 is the plan's fan-out of 1,000 deltas to 4 windows.
//
// idle: one window reads a list whose changes are timed, and views of other windows, which are the idle bindings, read another list that does not change. Its leaf views=0 is the same
// without them, and the difference of the two is what idle bindings cost a change. The leaf reports the timers that were set while the host was quiet (idle-timers-armed) and those it
// held then (idle-timers-held): both are 0 in a host that wakes for nothing.
//
// state: 256 bindings, each its own upstream, in one window. The leaf reports the memory that they keep (retained-B, and retained-B/binding: the live heap and the stacks of the
// goroutines that serve them, of which retained-stack-B is the stacks) with no row in any of them, and times one sampling of the counters of the sessions and the deliveries
// (viewState), which is what a collection of the metrics costs.
func BenchmarkViewDataDelivery(b *testing.B) {
	for _, windows := range []int{1, 4} {
		b.Run("fanout/windows="+strconv.Itoa(windows), func(b *testing.B) { benchFanout(b, windows) })
	}
	for _, idle := range []int{0, 1000} {
		b.Run("idle/views="+strconv.Itoa(idle), func(b *testing.B) { benchIdle(b, idle) })
	}
	b.Run("state/bindings=256", benchState)
}

// benchFanout is the leaf of one list that the given number of windows read.
func benchFanout(b *testing.B, windows int) {
	r := newSourceBenchRig(b)
	target := r.target("conn-1", "")
	for range windows {
		r.open(r.window(), target)
	}
	open := r.settle(1, int64(windows))
	b.ReportAllocs()
	r.deltas(open, target, windows)
}

// benchIdle is the leaf of one list that changes in one window, while the given number of views of other windows read another list.
func benchIdle(b *testing.B, idle int) {
	r := newSourceBenchRig(b)
	list := r.target("conn-1", "")
	r.open(r.window(), list)
	open := r.settle(1, 1)
	if idle > 0 {
		other := r.target("conn-2", "")
		for held := 0; held < idle; held += benchIdleWindowViews {
			ctx := r.window()
			for range min(benchIdleWindowViews, idle-held) {
				r.open(ctx, other)
			}
		}
		r.settle(1, int64(idle))
	}
	// The upstreams are open and the windows are told: nothing is owed to anyone. Watch for timers.
	time.Sleep(50 * time.Millisecond)
	armed := r.armed.Load()
	time.Sleep(benchQuiet)
	armed, held := r.armed.Load()-armed, r.ctrl.sources.delivery.Timers()
	b.ReportAllocs()
	r.deltas(open, list, 1)
	// The first round of the loop clears what was reported before it.
	b.ReportMetric(float64(armed), "idle-timers-armed")
	b.ReportMetric(float64(held), "idle-timers-held")
}

// benchState is the leaf of 256 bindings in one window.
func benchState(b *testing.B) {
	r := newSourceBenchRig(b)
	ctx := r.window()
	var targets []ResolvedTarget
	for connection := range benchBindingConnections {
		for namespace := range benchBindingsPerConnection {
			targets = append(targets, r.target("conn-"+strconv.Itoa(connection+1), "ns-"+strconv.Itoa(namespace)))
		}
	}
	// What the bindings keep is the live heap and the stacks of the goroutines that serve them.
	usage := func() (float64, float64) {
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		return float64(stats.HeapAlloc), float64(stats.StackInuse)
	}
	heapBefore, stackBefore := usage()
	for _, target := range targets {
		r.open(ctx, target)
	}
	r.settle(len(targets), int64(len(targets)))
	heapAfter, stackAfter := usage()
	stack := stackAfter - stackBefore
	retained := heapAfter - heapBefore + stack
	b.ReportAllocs()
	for b.Loop() {
		r.ctrl.sources.viewState()
	}
	// The first round of the loop clears what was reported before it.
	b.ReportMetric(retained, "retained-B")
	b.ReportMetric(retained/float64(len(targets)), "retained-B/binding")
	b.ReportMetric(stack, "retained-stack-B")
}

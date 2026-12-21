package resource

import (
	"runtime"
	"testing"
	"time"
)

// BenchmarkViewDataArms measures what the data plane holds for bindings of every arm (resources, object, graph, read and schema) over one controller and one delivery, as the host wires
// them (view_arms_rig_test.go). A plugin is a fixture, and a source session is answered with an empty snapshot, so no binding holds a row. Run it with
//
//	go test -run '^$' -bench ViewDataArms -benchmem ./backend/pkg/plugin/resource/
//
// state/bindings=256: 256 bindings in one window, 60 of each of the resources, object, graph and schema arms and 16 reads (the most that a window may hold for a plugin), each of its own upstream.
// The leaf reports the memory that they keep (retained-B, retained-B/binding and retained-stack-B, as the leaf of BenchmarkViewDataDelivery does) and times one sampling of the counters
// of the sessions and the deliveries.
//
// idle/bindings=1000: 1,000 views of every arm, 250 in each of 4 windows, which read 250 upstreams. Nothing changes while the leaf watches the host for the benchQuiet that the other idle
// leaf watches it. It reports the timers that the delivery, the coordinator and every arm set in that time (idle-timers-armed) and the timers the delivery holds (idle-timers-held): both
// are 0 in a host that wakes for nothing. Its loop times one sampling of the counters, which is what an idle host does on a collection of the metrics.
func BenchmarkViewDataArms(b *testing.B) {
	b.Run("state/bindings=256", benchArmsState)
	b.Run("idle/bindings=1000", benchArmsIdle)
}

// settle waits until every view that the readers opened was told something, and the host has no more to tell.
func (r *armsRig) settle(views int) {
	r.tb.Helper()
	deadline := time.Now().Add(benchWait)
	for r.toldViews() < views {
		if time.Now().After(deadline) {
			r.tb.Fatalf("the windows were told something of %d of %d views", r.toldViews(), views)
		}
		time.Sleep(time.Millisecond)
	}
}

func benchArmsState(b *testing.B) {
	r := newArmsRig(b)
	reader := r.window()
	mix := armsMix{resources: 60, objects: 60, graphs: 60, schemas: 60, reads: armsWindowReads}
	bindings := r.bindings(mix)
	usage := func() (float64, float64) {
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		return float64(stats.HeapAlloc), float64(stats.StackInuse)
	}
	heapBefore, stackBefore := usage()
	r.open(reader, bindings)
	r.settle(len(bindings))
	heapAfter, stackAfter := usage()
	stack := stackAfter - stackBefore
	retained := heapAfter - heapBefore + stack
	b.ReportAllocs()
	for b.Loop() {
		r.ctrl.sources.viewState()
	}
	// The first round of the loop clears what was reported before it.
	b.ReportMetric(retained, "retained-B")
	b.ReportMetric(retained/float64(len(bindings)), "retained-B/binding")
	b.ReportMetric(stack, "retained-stack-B")
}

func benchArmsIdle(b *testing.B) {
	r := newArmsRig(b)
	bindings := r.bindings(armsMix{resources: 60, objects: 59, graphs: 59, schemas: 60, reads: 12})
	views := 0
	for range armsRealmWindows {
		reader := r.window()
		r.open(reader, bindings)
		views += len(reader.views)
	}
	r.settle(views)
	// The upstreams are open and the windows are told: nothing is owed to anyone. Watch for timers.
	time.Sleep(50 * time.Millisecond)
	armed := r.armed.Load()
	time.Sleep(benchQuiet)
	armed, held := r.armed.Load()-armed, r.timers()
	b.ReportAllocs()
	for b.Loop() {
		r.ctrl.sources.viewState()
	}
	// The first round of the loop clears what was reported before it.
	b.ReportMetric(float64(armed), "idle-timers-armed")
	b.ReportMetric(float64(held), "idle-timers-held")
	b.ReportMetric(float64(views), "views")
}

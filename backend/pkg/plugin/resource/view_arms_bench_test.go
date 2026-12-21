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
// idle/bindings=1000: 1,000 views of every arm, 250 in each of 4 windows. They read 427 upstreams: the resources, object, schema and read upstreams are shared by the person's windows (60,
// 59, 60 and 12), and a graph upstream is one for each window and key (4 windows of 59). Nothing changes while the leaf watches the host for the benchQuiet that the other idle
// leaf watches it. It reports the timers that the delivery, the coordinator and every arm set in that time (idle-timers-armed) and the timers the delivery holds (idle-timers-held): both
// are 0 in a host that wakes for nothing. Its loop times one sampling of the counters, which is what an idle host does on a collection of the metrics.
func BenchmarkViewDataArms(b *testing.B) {
	b.Run("state/bindings=256", benchArmsState)
	b.Run("idle/bindings=1000", benchArmsIdle)
}

// settle waits until every view of the readers has been told the phase that it settles in. The first event of a view can come before its snapshot is complete, so memory is sampled
// only once each view is where it ends.
func (r *armsRig) settle(readers ...*armsReader) {
	r.tb.Helper()
	deadline := time.Now().Add(benchWait)
	for !r.allSettled(readers) {
		if time.Now().After(deadline) {
			r.tb.Fatalf("the windows were told the settled phase of %d of %d views", r.toldViews(), r.viewCount(readers))
		}
		time.Sleep(time.Millisecond)
	}
}

func (r *armsRig) viewCount(readers []*armsReader) int {
	views := 0
	for _, reader := range readers {
		views += len(reader.views)
	}
	return views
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
	r.settle(reader)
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
	bindings := r.bindings(idleWindowMix())
	var readers []*armsReader
	for range armsRealmWindows {
		reader := r.window()
		r.open(reader, bindings)
		readers = append(readers, reader)
	}
	r.settle(readers...)
	views := r.viewCount(readers)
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

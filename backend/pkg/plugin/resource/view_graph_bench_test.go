package resource

import (
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// graphBenchDeadline is how long a leaf waits for the arm to tell its window before it says that it never did.
const graphBenchDeadline = 30 * time.Second

// graphBenchWait spins until the condition holds. The leaf times what the arm does, so it waits by looking and not by sleeping: a sleep would be the delay that it measures.
func graphBenchWait(b *testing.B, what string, holds func() bool) {
	b.Helper()
	deadline := time.Now().Add(graphBenchDeadline)
	for !holds() {
		if time.Now().After(deadline) {
			b.Fatalf("%s did not happen within %s", what, graphBenchDeadline)
		}
		runtime.Gosched()
	}
}

func graphBenchPercentile(sorted []time.Duration, p float64) time.Duration {
	return sorted[min(len(sorted)-1, int(float64(len(sorted))*p))]
}

// BenchmarkGraphViewDelivery times the delay the graph arm adds to the delivery of a graph answer: a window holds a view of a find of the pods of a connection, and the history of the
// connection takes one more pod in each round. The find asks for the largest page, so that every round's pod is on it: a page that is full would not change (the hub's cursor to the page after it
// is no part of what the window is told). The hub's nudge wakes the arm, whose read of the hub is held at its gate; the round is timed from the release of the read to the dispatch
// of the answer to the window, which is the arm's work after the nudge: the read of the hub, the comparison with the last answer, the event and the delivery. `hub-ns/op` is the same
// find read straight from the hub's service with nothing held, so the delay that the arm adds is the first less the second. The history is the reference backend in the process: what the
// leaf does not time is the plugin, the ingest that gives the history the change, the Wails bridge and the runtime's store.
func BenchmarkGraphViewDelivery(b *testing.B) {
	rig := newGraphArmRigOver(b, nil)
	reader := rig.reader(1)
	binding := graphBindingText("find", map[string]any{"target": map[string]any{"pluginID": "p1", "route": map[string]any{"connection": "busy"}}, "type": "pods", "limit": graphquery.MaxFindResults})
	opened, err := rig.openOnly(reader, binding)
	if err != nil {
		b.Fatal(err)
	}
	if err = rig.arm.Sync(reader.ctx, opened.ViewID); err != nil {
		b.Fatal(err)
	}
	graphBenchWait(b, "the first answer", func() bool { return len(reader.window.told(opened.ViewID)) > 0 })
	request := rig.findRequest("busy")
	request.Limit = graphquery.MaxFindResults

	arm := make([]time.Duration, 0, b.N)
	hub := make([]time.Duration, 0, b.N)
	b.ResetTimer()
	for i := range b.N {
		before := len(reader.window.told(opened.ViewID))
		reads := rig.reads(graphquery.OperationFind)
		release := rig.hold(graphquery.OperationFind)
		rig.addPod("busy", rig.busy, "bench-"+strconv.Itoa(i))
		// The hub tells a watch at most once in an interval of its own clock, which is a fake one here: the interval passes, and the nudge that the commit made is sent.
		rig.tick()
		graphBenchWait(b, "the read that the nudge makes", func() bool { return rig.reads(graphquery.OperationFind) > reads })

		start := time.Now()
		release()
		graphBenchWait(b, "the answer", func() bool { return len(reader.window.told(opened.ViewID)) > before })
		arm = append(arm, time.Since(start))

		start = time.Now()
		if _, err = rig.a.service.Find(rig.a.ctx, request); err != nil {
			b.Fatal(err)
		}
		hub = append(hub, time.Since(start))
	}
	b.StopTimer()

	slices.Sort(arm)
	slices.Sort(hub)
	b.ReportMetric(float64(graphBenchPercentile(arm, 0.95).Nanoseconds()), "p95-ns/op")
	b.ReportMetric(float64(graphBenchPercentile(arm, 0.5).Nanoseconds()), "p50-ns/op")
	b.ReportMetric(float64(graphBenchPercentile(hub, 0.95).Nanoseconds()), "hub-p95-ns/op")
	b.ReportMetric(float64(graphBenchPercentile(hub, 0.5).Nanoseconds()), "hub-p50-ns/op")
}

package signalbind_test

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/omniview/backend/pkg/checks/signalbind"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// untimed is the fake hub, whose own work is left out of what a benchmark times.
type untimed struct {
	*fakeHub
	b *testing.B
}

func (h untimed) Catalog(ctx context.Context, caller invocation.Principal, request hubsignals.CatalogRequest) (hubsignals.Catalog, error) {
	h.b.StopTimer()
	defer h.b.StartTimer()
	return h.fakeHub.Catalog(ctx, caller, request)
}

func (h untimed) Read(ctx context.Context, caller invocation.Principal, request hubsignals.ReadRequest) (hubsignals.ReadAnswer, error) {
	h.b.StopTimer()
	defer h.b.StartTimer()
	return h.fakeHub.Read(ctx, caller, request)
}

// deaf is a binder that its engine tells of no change, so that it reads only when a benchmark has it read.
type deaf struct{ *signalbind.Binder }

func (deaf) Changed(string) {}

// benched is an engine over the in-memory ports with one check of a metric window on the objects of one connection, and
// its binder, which has read none of them.
type benched struct {
	engine     *checks.Engine
	binder     *signalbind.Binder
	connection checks.Connection
	route      signalbind.Route
	objects    []string
}

func benchOf(b *testing.B, hub signalbind.Hub, objects int) *benched {
	b.Helper()
	inputs := memports.NewInputs()
	host := &fakeHost{
		routes: map[string]signalbind.Route{}, off: map[access.Key]bool{}, silent: map[string]bool{}, retired: map[string]bool{},
		generation: map[string]int{},
	}
	out := &benched{
		engine: nil, binder: nil, connection: checks.Connection{ID: engineID("one"), Provider: plugin}, route: signalbind.Route{},
		objects: keysOf(objects),
	}
	out.route = signalbind.Route{Connection: out.connection, Key: access.Key{Plugin: plugin, Connection: "one"}}
	host.routes[out.connection.ID] = out.route
	out.binder = signalbind.New(b.Context(), signalbind.Config{
		Hub: hub, Inputs: listed{Inputs: inputs, listing: nil}, Clock: checks.SystemClock(), Host: host, Saved: nil, Worded: nil,
	})
	out.engine = checks.New(b.Context(), checks.Ports{
		Inputs: inputs, Settings: memports.NewSettings(), Clock: checks.SystemClock(), Sink: new(memports.Sink),
		Redactor: memports.NewRedactor(), Bindings: deaf{out.binder},
	}, checks.Options{})
	out.binder.Start(out.engine)
	b.Cleanup(func() {
		out.binder.Close()
		if err := out.engine.Close(); err != nil {
			b.Error(err)
		}
	})
	if issues := out.engine.LoadPacks(plugin, []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{highCPU()}}}); len(issues) != 0 {
		b.Fatalf("load errors: %v", issues)
	}
	if err := out.engine.Observe(out.connection); err != nil {
		b.Fatal(err)
	}
	held := make([]memports.Object, len(out.objects))
	for i, key := range out.objects {
		held[i] = memports.Object{Key: key, Durable: true}
	}
	inputs.Put(out.connection, widgets, held...)
	out.engine.Flush()
	out.binder.Hold(out.connection.ID, out.route, out.engine.Reads(out.connection.ID))
	return out
}

// roundSubjects is the most subjects that one round reads.
const roundSubjects = 12_288

// One round of the most subjects: listing them, asking the catalog, and storing what 48 reads bring. The hub's own work
// is not timed.
func BenchmarkRound(b *testing.B) {
	hub := newFakeHub()
	bench := benchOf(b, untimed{fakeHub: hub, b: b}, roundSubjects)
	now := time.Now()
	b.ReportAllocs()
	for b.Loop() {
		now = now.Add(time.Minute)
		bench.binder.RoundNow(now)
		// The judging that the round asks for is BenchmarkRejudgeAfterARound's.
		b.StopTimer()
		bench.engine.Flush()
		hub.set(func() { hub.calls = nil })
		b.StartTimer()
	}
}

// read is a binding read of the first object, which has been read.
func read(b *testing.B, bench *benched) {
	b.Helper()
	subject := &checks.Subject{Key: bench.objects[0], Type: widgets, Connection: bench.connection.ID}
	request := eval.BindingRequest{Binding: highCPU().Bind["cpu"], Window: quarter, Now: time.Now()}
	answer, err := bench.binder.Binding(b.Context(), subject, request)
	if err != nil || answer.Reason != "" {
		b.Fatalf("the object is not read: %q %v", answer.Reason, err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, failed := bench.binder.Binding(b.Context(), subject, request); failed != nil {
			b.Fatal(failed)
		}
	}
}

func BenchmarkBindingReadOfAMetric(b *testing.B) {
	bench := benchOf(b, newFakeHub(), 10_000)
	bench.binder.RoundNow(time.Now())
	bench.engine.Flush()
	read(b, bench)
}

// The check is judged again on 10,000 subjects whose values a round has read.
func BenchmarkRejudgeAfterARound(b *testing.B) {
	bench := benchOf(b, newFakeHub(), 10_000)
	bench.binder.RoundNow(time.Now())
	bench.engine.Flush()
	ids := []string{highCPU().ID}
	b.ReportAllocs()
	for b.Loop() {
		bench.engine.Rejudge(bench.connection.ID, ids)
		bench.engine.Flush()
	}
}

// The heap that a binder keeps for the readings of 10,000 subjects, over what it kept before the round.
func BenchmarkHeldReadings(b *testing.B) {
	const subjects = 10_000
	var held float64
	for b.Loop() {
		hub := newFakeHub()
		bench := benchOf(b, hub, subjects)
		before := heap()
		bench.binder.RoundNow(time.Now())
		bench.engine.Flush()
		// The calls that the fake kept are not the binder's.
		hub.set(func() { hub.calls = nil })
		held = float64(heap() - before)
		runtime.KeepAlive(bench)
		bench.binder.Close()
	}
	b.ReportMetric(held, "B/10000readings")
}

func heap() int64 {
	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return int64(stats.HeapAlloc)
}

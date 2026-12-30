package checks_test

import (
	"cmp"
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The fixture of the engine's benchmarks. The objects are prebuilt and held in memory, as the adapter holds them: a fact is
// a value that was made once, and a lookup copies it. Each object has the facts of a workload: a name, a score and an optional
// number, a list of tags, and the pair of text facts status and statusRole that the status logic gives. One object in
// 340 is unhealthy, and every shape of check is written so that it fires on the unhealthy ones, and almost never on a healthy
// one: 100,000 objects and 20 checks of 6 shapes on each then hold about 5,000 open findings, which is the memory fixture.
const (
	benchConnection = "bench"
	benchProvider   = "bench"
	benchUnhealthy  = 256
	benchKeyBytes   = 300
)

// benchFacts is the facts of one object.
type benchFacts struct {
	name, score, maybe, tags, status, role resourcev2.FactValue
	hasMaybe                               bool
}

// Lookup implements checks.FactReader.
func (f *benchFacts) Lookup(name string) (resourcev2.FactValue, bool) {
	switch name {
	case "name":
		return f.name, true
	case "score":
		return f.score, true
	case "maybe":
		return f.maybe, f.hasMaybe
	case "tags":
		return f.tags, true
	case "status":
		return f.status, true
	case "statusRole":
		return f.role, true
	}
	return resourcev2.FactValue{}, false
}

// benchSubject returns object i of a type. One object in every unhealthy is unhealthy, and none is when unhealthy is zero.
func benchSubject(typ string, i, unhealthy int) checks.Subject {
	failing := unhealthy > 0 && i%unhealthy == unhealthy-1
	facts := &benchFacts{
		name:   resourcev2.StringFact(fmt.Sprintf("obj-%d", i)),
		score:  resourcev2.NumberFact(float64(i % 90)),
		maybe:  resourcev2.NumberFact(float64(i % 90)),
		tags:   resourcev2.StringsFact([]string{"t1", "t2", "t3"}),
		status: resourcev2.StringFact("Running"),
		role:   resourcev2.StringFact("healthy"),
		// Half of the objects have the optional fact.
		hasMaybe: i%2 == 0,
	}
	if failing {
		facts.score = resourcev2.NumberFact(99)
		facts.maybe, facts.hasMaybe = resourcev2.NumberFact(99), true
		facts.status = resourcev2.StringFact("CrashLoopBackOff")
		facts.role = resourcev2.StringFact("error")
	}
	key := fmt.Sprintf("%s/%0*d", typ, benchKeyBytes, i)
	return checks.Subject{
		Connection: benchConnection, Provider: benchProvider, Type: typ, Key: key, Durable: true,
		Reference: resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{Provider: benchProvider, Authority: "", Type: typ, Scope: nil, ID: key},
		},
		Version: 1, BodyRevision: "", Sensitive: false, Facts: facts, Body: nil,
	}
}

// benchPredicate is the predicate of the nth check of a type. There are six shapes, each with a constant of its own so that no
// two checks are alike: a comparison, a string test, a number that may be absent, a modulo with a list test, and the two
// tests of the status logic, statusRole against the roles that matter and status against a word.
func benchPredicate(n int) string {
	switch n % 6 {
	case 0:
		return fmt.Sprintf("self.facts.score > %d", 90+n%9)
	case 1:
		return fmt.Sprintf(`self.facts.name.startsWith("zz-%d")`, n)
	case 2:
		return fmt.Sprintf("has(self.facts.maybe) && self.facts.maybe > %d", 90+n%9)
	case 3:
		return fmt.Sprintf(`self.facts.score %% 97 == %d && self.facts.tags.exists(t, t.contains("t%d"))`, 90+n%7, n%9+4)
	case 4:
		return `self.facts.statusRole in ["error", "attention"]`
	default:
		return fmt.Sprintf(`self.facts.status == "CrashLoopBackOff" && self.facts.score >= %d`, 80+n%10)
	}
}

// benchPack returns perType checks for each of the types, named t0, t1 and so on. With hide set each predicate is written as
// (predicate) == true, which says the same and which the prefilter does not read an anchor in: it is the prefilter off.
func benchPack(types, perType int, hide bool) []check.Check {
	list := make([]check.Check, 0, types*perType)
	for ty := range types {
		for n := range perType {
			c := widgetCheck()
			c.ID = fmt.Sprintf("%s/t%d.c%03d", demo, ty, n)
			c.Target = check.Target{Provider: benchProvider, Type: fmt.Sprintf("t%d", ty)}
			c.When = benchPredicate(n)
			if hide {
				c.When = "(" + c.When + ") == true"
			}
			c.Message = ""
			list = append(list, c)
		}
	}
	return list
}

// benchPacks splits checks into packs of as many as a pack takes.
func benchPacks(list []check.Check) []check.Pack {
	var packs []check.Pack
	for chunk := range slices.Chunk(list, check.MaxChecksPerPack) {
		packs = append(packs, check.Pack{Schema: check.PackSchema, Checks: chunk})
	}
	return packs
}

// benchInputs is an adapter that holds prebuilt subjects, and feeds the engine with the lists as one Snapshot of each type, from
// a goroutine for each, as sources do.
type benchInputs struct {
	types []string
	lists map[string][]checks.Subject
	sink  atomic.Pointer[checks.InputSink]
}

func newBenchInputs(types, perType, unhealthy int) *benchInputs {
	in := &benchInputs{lists: make(map[string][]checks.Subject, types)}
	for ty := range types {
		name := fmt.Sprintf("t%d", ty)
		in.types = append(in.types, name)
		list := make([]checks.Subject, perType)
		for i := range list {
			list[i] = benchSubject(name, i, unhealthy)
		}
		in.lists[name] = list
	}
	return in
}

func (in *benchInputs) Observe(_ context.Context, _ checks.Connection, _ []checks.Want, sink checks.InputSink) (func(), error) {
	in.sink.Store(&sink)
	var wg sync.WaitGroup
	for _, name := range in.types {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sink.Snapshot(name, in.lists[name])
		}()
	}
	wg.Wait()
	return func() {}, nil
}

func (in *benchInputs) Subjects(_ context.Context, _ checks.Connection, typ string, visit func([]checks.Subject) bool) error {
	list := in.lists[typ]
	for len(list) > 0 {
		n := min(256, len(list))
		if !visit(list[:n]) {
			return nil
		}
		list = list[n:]
	}
	return nil
}

func (in *benchInputs) Schema(context.Context, checks.Connection, string) (eval.Env, error) {
	return eval.Env{}, nil
}

// countingSink counts what it is told and keeps nothing.
type countingSink struct {
	transitions atomic.Uint64
}

func (s *countingSink) Transition(context.Context, checks.Transition) { s.transitions.Add(1) }
func (*countingSink) Quarantined(context.Context, checks.Quarantine)  {}
func (*countingSink) Released(context.Context, checks.Release)        {}

// benchEngine is an engine over the benchmark's adapter, with the pack loaded and nothing observed yet.
func benchEngine(b *testing.B, in *benchInputs, pack []check.Check, options checks.Options) (*checks.Engine, *countingSink) {
	b.Helper()
	sink := new(countingSink)
	engine := checks.New(b.Context(), checks.Ports{
		Inputs: in, Settings: memports.NewSettings(), Clock: memports.NewClock(rigEpoch()), Sink: sink, Redactor: memports.NewRedactor(),
	}, options)
	if errs := engine.LoadPacks(demo, benchPacks(pack)); len(errs) != 0 {
		b.Fatal(errs)
	}
	return engine, sink
}

func benchConnectionValue() checks.Connection {
	return checks.Connection{ID: benchConnection, Provider: benchProvider}
}

// BenchmarkFullPass is the first pass over a population: the engine observes a connection whose types are listed at once. The
// mix is 10 types, each with 20 checks of its own, so each object meets 20 of the 200 checks; the stress leg puts all 200 checks
// on one type, which is no target. ms/pass is the time of the pass, and findings the open findings it left.
func BenchmarkFullPass(b *testing.B) {
	for _, leg := range []struct {
		name            string
		objects         int
		workers, turn   int
		types, perType  int
		hide, stressing bool
	}{
		{"objects=50000/workers=1", 50_000, 1, 0, 10, 20, false, false},
		{"objects=50000/workers=1/prefilter=off", 50_000, 1, 0, 10, 20, true, false},
		{"objects=50000/workers=2", 50_000, 2, 0, 10, 20, false, false},
		{"objects=50000/workers=2/prefilter=off", 50_000, 2, 0, 10, 20, true, false},
		{"objects=100000/workers=1", 100_000, 1, 0, 10, 20, false, false},
		{"objects=100000/workers=2", 100_000, 2, 0, 10, 20, false, false},
		{"objects=50000/workers=2/turn=1024", 50_000, 2, 1024, 10, 20, false, false},
		{"objects=50000/workers=2/turn=16384", 50_000, 2, 16384, 10, 20, false, false},
		{"stress-200-checks-on-every-object/objects=50000/workers=2", 50_000, 2, 0, 1, 200, false, true},
	} {
		b.Run(leg.name, func(b *testing.B) {
			if leg.stressing && testing.Short() {
				b.Skip("slow: 10 million evaluations")
			}
			in := newBenchInputs(leg.types, leg.objects/leg.types, benchUnhealthy)
			pack := benchPack(leg.types, leg.perType, leg.hide)
			b.ReportAllocs()
			var findings int
			var evaluations, prefiltered uint64
			for b.Loop() {
				b.StopTimer()
				engine, _ := benchEngine(b, in, pack, checks.Options{Workers: leg.workers, Turn: leg.turn})
				b.StartTimer()
				if err := engine.Observe(benchConnectionValue()); err != nil {
					b.Fatal(err)
				}
				b.StopTimer()
				findings, evaluations, prefiltered = engine.Stats().Open, engine.Evaluations(), engine.Prefiltered()
				_ = engine.Close()
				b.StartTimer()
			}
			b.ReportMetric(float64(b.Elapsed().Milliseconds())/float64(b.N), "ms/pass")
			b.ReportMetric(float64(findings), "findings")
			b.ReportMetric(float64(evaluations), "evaluations")
			b.ReportMetric(float64(prefiltered), "prefiltered")
		})
	}
}

// BenchmarkIncremental is one changed object judged with the checks that target it: the p95 and the median of the time between
// the change reaching the engine and the engine having recorded what it found, over 50,000 objects of one type.
func BenchmarkIncremental(b *testing.B) {
	for _, leg := range []struct {
		perType int
		hide    bool
	}{{1, false}, {1, true}, {10, false}, {10, true}, {50, false}, {50, true}} {
		name := fmt.Sprintf("checks=%d", leg.perType)
		if leg.hide {
			name += "/prefilter=off"
		}
		b.Run(name, func(b *testing.B) {
			const objects = 50_000
			in := newBenchInputs(1, objects, benchUnhealthy)
			engine, _ := benchEngine(b, in, benchPack(1, leg.perType, leg.hide), checks.Options{Workers: 2, Turn: 0})
			defer func() { _ = engine.Close() }()
			if err := engine.Observe(benchConnectionValue()); err != nil {
				b.Fatal(err)
			}
			sink := *in.sink.Load()
			list := in.lists["t0"]
			durations := make([]time.Duration, 0, b.N)
			b.ReportAllocs()
			version := uint64(1)
			var i int
			for b.Loop() {
				i = (i + 7919) % objects
				version++
				changed := list[i]
				changed.Version = version
				start := time.Now()
				sink.Upsert("t0", []checks.Subject{changed})
				durations = append(durations, time.Since(start))
			}
			slices.SortFunc(durations, cmp.Compare[time.Duration])
			b.ReportMetric(float64(durations[len(durations)*95/100].Nanoseconds()), "p95-ns/object")
			b.ReportMetric(float64(durations[len(durations)/2].Nanoseconds()), "p50-ns/object")
		})
	}
}

// BenchmarkRelist is a relist (BASELINE idea 7): the source loses its place and lists 50,000 objects again, one in a hundred of
// them changed. The engine judges the changed objects and the unchanged ones that have a finding to confirm, and no other:
// evaluations is what it judged, against the 1,000,000 of a pass over everything.
func BenchmarkRelist(b *testing.B) {
	const types, objects = 10, 50_000
	in := newBenchInputs(types, objects/types, benchUnhealthy)
	pack := benchPack(types, 20, false)
	b.ReportAllocs()
	var evaluations uint64
	for b.Loop() {
		b.StopTimer()
		engine, _ := benchEngine(b, in, pack, checks.Options{Workers: 2, Turn: 0})
		if err := engine.Observe(benchConnectionValue()); err != nil {
			b.Fatal(err)
		}
		sink := *in.sink.Load()
		relisted := make(map[string][]checks.Subject, types)
		for _, name := range in.types {
			list := slices.Clone(in.lists[name])
			for i := 0; i < len(list); i += 100 {
				list[i].Version++
			}
			relisted[name] = list
		}
		before := engine.Evaluations()
		b.StartTimer()
		for _, name := range in.types {
			sink.Reset(name)
		}
		for _, name := range in.types {
			sink.Snapshot(name, relisted[name])
		}
		b.StopTimer()
		evaluations = engine.Evaluations() - before
		_ = engine.Close()
		in.sink.Store(nil)
		b.StartTimer()
	}
	b.ReportMetric(float64(evaluations), "evaluations")
	b.ReportMetric(float64(b.Elapsed().Milliseconds())/float64(b.N), "ms/relist")
}

// BenchmarkMemory is what the engine holds after a pass over 100,000 objects that leaves about 5,000 open findings: the heap after a
// collection, with the engine and without, so that the fixture of the adapter is not in the number. It reports bytes and asserts
// nothing.
func BenchmarkMemory(b *testing.B) {
	const types, objects = 10, 100_000
	heap := func() uint64 {
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		return stats.HeapAlloc
	}
	for _, leg := range []struct {
		name      string
		unhealthy int
	}{{"5000-findings", benchUnhealthy}, {"no-findings", 0}} {
		b.Run(leg.name, func(b *testing.B) {
			in := newBenchInputs(types, objects/types, leg.unhealthy)
			pack := benchPack(types, 20, false)
			for b.Loop() {
				b.StopTimer()
				before := heap()
				engine, sink := benchEngine(b, in, pack, checks.Options{Workers: 2, Turn: 0})
				if err := engine.Observe(benchConnectionValue()); err != nil {
					b.Fatal(err)
				}
				engine.Flush()
				after := heap()
				stats := engine.Stats()
				b.ReportMetric(float64(after-before), "heap-bytes")
				b.ReportMetric(float64(stats.Open), "findings")
				b.ReportMetric(float64(after-before)/float64(objects), "bytes/subject")
				b.ReportMetric(float64(stats.Queued), "queue-depth")
				b.ReportMetric(float64(sink.transitions.Load()), "transitions")
				runtime.KeepAlive(engine)
				_ = engine.Close()
				// The adapter still holds the sink of the engine, which holds the engine: let go of it, so that the next run
				// starts from the fixture alone.
				in.sink.Store(nil)
				b.StartTimer()
			}
		})
	}
}

// BenchmarkCompilePackLoad is the load of 1,000 checks into an engine, the whole of LoadPacks.
func BenchmarkCompilePackLoad(b *testing.B) {
	pack := make([]check.Check, 0, 1000)
	for n := range 1000 {
		c := widgetCheck()
		c.ID = fmt.Sprintf("%s/c%04d", demo, n)
		c.When = strings.ReplaceAll(benchPredicate(n), "self.facts.score >", "self.facts.score > 0 &&  self.facts.score >")
		pack = append(pack, c)
	}
	b.ReportAllocs()
	for b.Loop() {
		engine := checks.New(b.Context(), checks.Ports{
			Inputs: nil, Settings: memports.NewSettings(), Clock: memports.NewClock(rigEpoch()), Sink: nil, Redactor: memports.NewRedactor(),
		}, checks.Options{})
		if errs := engine.LoadPacks(demo, benchPacks(pack)); len(errs) != 0 {
			b.Fatal(errs[0])
		}
		_ = engine.Close()
	}
}

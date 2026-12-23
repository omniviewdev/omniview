package signals_test

import (
	"context"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func benchHub(b *testing.B, ids ...string) (*hub.Hub, *hubtest.Fake) {
	b.Helper()
	f := hubtest.NewFake()
	f.SetCatalog(catalogOf(hubtest.Alpha, ids...))
	f.OnQuery(echo)
	h, err := hub.New(hub.Config{
		Providers: hubtest.Providers{hubtest.Alpha: f},
		Policy:    hubtest.Policy(nil, route(hubtest.Alpha, connection)),
	})
	if err != nil {
		b.Fatal(err)
	}
	return h, f
}

// BenchmarkHubQuery uses a window reading CPU and memory for one resource or a full viewport.
// The provider returns two prebuilt numeric frames. Only the requested instant changes on a miss;
// both paths include reach, discovery from a warm catalog, admission, projection and delivery.
func BenchmarkHubQuery(b *testing.B) {
	for _, subjects := range []int{1, signals.MaxSubjects} {
		name := "subjects=" + strconv.Itoa(subjects)
		b.Run(name+"/cache-hit", func(b *testing.B) { benchQuery(b, subjects, true) })
		b.Run(name+"/uncached", func(b *testing.B) { benchQuery(b, subjects, false) })
	}
}

// BenchmarkHubRecipeQuery is BenchmarkHubQuery's uncached read where the values are a recipe of one plugin that another
// evaluates on a connection bound to it: the claim is derived and the recipe handed to the evaluator on every read.
func BenchmarkHubRecipeQuery(b *testing.B) {
	b.Run("subjects="+strconv.Itoa(signals.MaxSubjects)+"/uncached", func(b *testing.B) {
		q := pageOfCurrent(signals.MaxSubjects)
		owner, evaluator := plain(owned(recipeDescriptor("cpu", "a"), recipeDescriptor("memory", "b"))), evaluating()
		config := withSources(owner, evaluator)
		config.Policy = hubtest.Policy(nil, route(hubtest.Alpha, connection), route(hubtest.Beta, "provider-route"))
		h, err := hub.New(config)
		if err != nil {
			b.Fatal(err)
		}
		defer h.Close()
		// The claim is derived from what both providers said of themselves, which the first answer of the catalog waits for.
		if _, err = h.Catalog(b.Context(), host(), catalogRequest(connection)); err != nil {
			b.Fatal(err)
		}
		time.Sleep(hub.DispatchInterval)
		var built sync.Once
		var response signals.QueryResponse
		evaluator.OnQuery(func(_ context.Context, asked signals.QueryRequest) (signals.QueryResponse, error) {
			built.Do(func() {
				response = respond(numeric(evaluated(), "cpu", asked.Subjects, micro(0)), numeric(evaluated(), "memory", asked.Subjects, micro(0)))
			})
			return response, nil
		})
		measureQuery(b, h, evaluator, q, false)
	})
}

// pageOfCurrent is a current read of CPU and memory for that many resources.
func pageOfCurrent(subjects int) hub.QueryRequest {
	q := current("a", "cpu", "memory")
	q.Subjects = make([]signals.QuerySubject, subjects)
	for i := range q.Subjects {
		id := "pod-" + strconv.Itoa(100_000+i)
		q.Subjects[i] = hubtest.Subject(hubtest.Alpha, connection, "pods", id)
		ref := q.Subjects[i].Subject.Reference
		ref.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}
		ref.Incarnation = new("uid-" + id)
	}
	return q
}

func benchQuery(b *testing.B, subjects int, hit bool) {
	q := pageOfCurrent(subjects)
	h, f := benchHub(b, q.Signals...)
	defer h.Close()
	source := hubtest.Source(hubtest.Alpha)
	response := respond(numeric(source, "cpu", q.Subjects, micro(0)), numeric(source, "memory", q.Subjects, micro(0)))
	f.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) { return response, nil })
	measureQuery(b, h, f, q, hit)
}

// measureQuery reads q again and again from the hub, whose reads of the source are served by f.
func measureQuery(b *testing.B, h *hub.Hub, f *hubtest.Fake, q hub.QueryRequest, hit bool) {
	caller := invocation.NewScope(invocation.KindWindow).Principal()
	ctx := b.Context()
	query := func() {
		answer, err := h.Query(ctx, caller, q)
		if err != nil || len(answer.NoData) != 0 || len(answer.Frames) != len(q.Signals) {
			b.Fatalf("incomplete query: %v, no data: %v", err, answer.NoData)
		}
	}
	query()
	samples := make([]time.Duration, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range samples {
		if !hit {
			b.StopTimer()
			// The next job can start immediately after coalescing. Do not measure contention
			// with a previous provider start or the time spent pacing these independent reads.
			time.Sleep(hub.DispatchInterval)
			q.Window.Current.At++
			b.StartTimer()
		}
		start := time.Now()
		query()
		samples[i] = time.Since(start)
	}
	b.StopTimer()
	calls := 1
	if !hit {
		calls += b.N
		over := b.Elapsed()/time.Duration(b.N) - hub.CoalesceDelay
		b.ReportMetric(float64(over.Nanoseconds()), "over-coalesce-ns")
	}
	if got := len(f.Queries()); got != calls {
		b.Fatalf("workload changed: %d provider reads, want %d including warmup", got, calls)
	}
	slices.Sort(samples)
	const percentile = 95
	b.ReportMetric(float64(samples[(len(samples)*percentile-1)/100].Nanoseconds()), "p95-ns")
}

// BenchmarkHubPollTick measures a real recurring tick, not the initial registrations. Each sink
// reports when it got the answer. The first delivery starts the interval; the last ends the tick.
// Hand run with -benchtime=1x. The standard ns/op includes the wait; tick-ns excludes it.
func BenchmarkHubPollTick(b *testing.B) {
	before := runtime.NumGoroutine()
	h, _ := benchHub(b, "cpu")
	defer h.Close()
	idleGoroutines := runtime.NumGoroutine() - before
	idleTimers := 0
	if !h.Diagnostics().NextWake.IsZero() {
		idleTimers++
	}
	updates := make(chan time.Time, hub.MaxInterests)
	sink := func(_ context.Context, answer hub.Answer) {
		if len(answer.Frames) != 1 || answer.Frames[0].Meta.Status != signals.StatusOK {
			b.Error("poll did not deliver a sample")
		}
		updates <- time.Now()
	}
	caller := loadCallers()
	for i := range hub.MaxInterests {
		q := current(strconv.Itoa(i/2), "cpu")
		if _, err := h.Observe(caller(i), hub.ObserveRequest{QueryRequest: q}, sink); err != nil {
			b.Fatal(err)
		}
	}
	first := <-updates
	for range hub.MaxInterests - 1 {
		first = minTime(first, <-updates)
	}
	var elapsed time.Duration
	for b.Loop() {
		next := <-updates
		last := next
		for range hub.MaxInterests - 1 {
			delivered := <-updates
			next = minTime(next, delivered)
			if delivered.After(last) {
				last = delivered
			}
		}
		elapsed += last.Sub(first) - hub.PollFloor
		first = next
	}
	b.ReportMetric(float64(elapsed.Nanoseconds())/float64(b.N), "tick-ns")
	b.ReportMetric(float64(idleGoroutines), "idle-goroutines")
	b.ReportMetric(float64(idleTimers), "idle-timers")
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// BenchmarkHubCacheCapacity compares the cache charge with the live heap released by closing
// the full hub. Retain the provider and its request log on both sides of the sample. Hand run
// with -benchtime=1x, once for short IDs and once for wide IDs.
func BenchmarkHubCacheCapacity(b *testing.B) {
	b.Run("short-id", func(b *testing.B) { benchCache(b, "") })
	b.Run("wide-id", func(b *testing.B) { benchCache(b, strings.Repeat("x", 512)) })
}

func benchCache(b *testing.B, prefix string) {
	const signalsPerPage = 8
	ids := make([]string, signalsPerPage)
	for i := range ids {
		ids[i] = "id" + strconv.Itoa(i)
	}
	var pairs, bytes int
	var freed int64
	for b.Loop() {
		h, _ := benchHub(b, ids...)
		for i := 0; i <= hub.CacheEntries/len(ids); i += signals.MaxSubjects {
			q := numericPage(i, prefix, ids)
			answer, err := h.Query(b.Context(), host(), q)
			if err != nil || len(answer.NoData) != 0 || len(answer.Frames) != len(ids) {
				b.Fatalf("incomplete cache fill: %v, no data: %v", err, answer.NoData)
			}
			d := h.Diagnostics()
			if d.CacheEntries < (i+signals.MaxSubjects)*len(ids) {
				pairs += d.CacheEntries
				bytes += d.CacheBytes
				break
			}
		}
		var full, empty runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&full)
		h.Close()
		runtime.GC()
		runtime.ReadMemStats(&empty)
		runtime.KeepAlive(h)
		freed += int64(full.HeapAlloc) - int64(empty.HeapAlloc)
	}
	b.ReportMetric(float64(pairs)/float64(b.N), "pairs")
	b.ReportMetric(float64(bytes)/float64(b.N), "charged-B")
	b.ReportMetric(float64(freed)/float64(b.N), "heap-B")
}

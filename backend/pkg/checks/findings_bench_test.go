package checks_test

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// podSubject is an object as a Kubernetes pod is seen through a connection with a strong environment: its key is a
// durable subject key, about 321 bytes.
func podSubject(tb testing.TB, n int) *checks.Subject {
	tb.Helper()
	environment := []resourcev2.EnvironmentIdentity{
		{Scheme: "kubernetes.cluster-uid", ID: "5f0c9a2e-61d4-4b7b-9a3e-0c1f2d3a4b5c", Strength: resourcev2.EnvironmentStrong, Exclusive: true},
		{Scheme: "kubernetes.system-namespace-uid", ID: "0d3c1b7a-8e24-4f5a-b6c9-7a1e2d3f4b5c", Strength: resourcev2.EnvironmentStrong, Exclusive: false},
	}
	scope := []resourcev2.ScopeEntry{{Dimension: "namespace", Value: fmt.Sprintf("namespace-%03d", n%100)}}
	name := fmt.Sprintf("workload-%06d-6f9c7d8b5-x%04d", n, n%10000)
	key, durable, err := check.DurableSubjectKey("kubernetes", environment, resourcev2.DurableAddress{
		Provider: "kubernetes", Type: "core::v1::Pod", Scope: scope, ID: name,
	})
	if err != nil || !durable {
		tb.Fatalf("durable key: %v, %v", durable, err)
	}
	incarnation := fmt.Sprintf("uid-%08d", n)
	return &checks.Subject{
		Connection: "conn-a",
		Provider:   "kubernetes",
		Type:       "core::v1::Pod",
		Key:        key,
		Durable:    true,
		Reference: resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{
				Provider: "kubernetes", Authority: "local:7c1f2d3a-4b5c-4d6e-8f90-a1b2c3d4e5f6",
				Type: "core::v1::Pod", Scope: scope, ID: name,
			},
			Incarnation: &incarnation,
		},
		Version:      uint64(n),
		BodyRevision: "",
		Sensitive:    false,
		Facts:        nil,
		Body:         nil,
	}
}

// benchCheck is the check number n of twenty that a pod type has.
func benchCheck(n int) checks.FindingCheck { return storeCheck(fmt.Sprintf("rule-%02d", n)) }

// heapAfterCollection returns the bytes of live heap once everything that can be collected has been.
func heapAfterCollection() uint64 {
	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc
}

// buildStore returns a store that holds one finding of each of the first perSubject checks on each of subjects pods. The
// verdicts it was fed are unreachable when it returns, so a measurement of the heap sees the store and nothing of them.
func buildStore(tb testing.TB, subjects, perSubject int, evidence bool) *checks.Store {
	tb.Helper()
	store := checks.NewStore(tb.Context(), memports.NewClock(storeEpoch()), nil)
	const turn = 4096
	batch := make([]checks.Verdict, 0, turn)
	flush := func() {
		store.Apply(batch)
		batch = batch[:0]
	}
	for n := range subjects {
		subject := podSubject(tb, n)
		for c := range perSubject {
			v := fireOn(subject, benchCheck(c), "container has no memory limit")
			if evidence {
				v.Evaluations[0].Result.Evidence = []check.EvidenceItem{
					{Name: "container", Value: []byte(`"app"`), Reason: ""},
					{Name: "limit", Value: []byte(`null`), Reason: ""},
					{Name: "request", Value: []byte(`"128Mi"`), Reason: ""},
				}
			}
			batch = append(batch, v)
			if len(batch) == turn {
				flush()
			}
		}
	}
	flush()
	return store
}

// BenchmarkStoreMemory reports what the store holds, in bytes of heap after a collection, for findings on pods whose
// durable key is about 321 bytes. The store has no entry for a subject with no finding, so the 100,000 pods of the
// engine's memory row cost the store only the pods that have a finding: the first row is that row's 5,000 findings.
func BenchmarkStoreMemory(b *testing.B) {
	for _, shape := range []struct {
		name       string
		subjects   int
		perSubject int
		evidence   bool
	}{
		{"5000-findings-on-5000-subjects", 5000, 1, false},
		{"5000-findings-on-5000-subjects-with-evidence", 5000, 1, true},
		{"100000-findings-on-100000-subjects", 100000, 1, false},
		{"100000-findings-on-20000-subjects", 20000, 5, false},
	} {
		b.Run(shape.name, func(b *testing.B) {
			b.ReportAllocs()
			b.Logf("durable key of a pod: %d bytes", len(podSubject(b, 1).Key))
			for range b.N {
				before := heapAfterCollection()
				store := buildStore(b, shape.subjects, shape.perSubject, shape.evidence)
				held := heapAfterCollection() - before
				// The store takes MaxPluginFindings of a plugin on a connection and no more, so the shapes of 100,000 findings hold that
				// many: what it holds is what the metrics divide by.
				findings := store.Stats().Open
				b.ReportMetric(float64(held), "heap-bytes")
				b.ReportMetric(float64(held)/float64(findings), "B/finding")
				b.ReportMetric(float64(held)/float64(findings/shape.perSubject), "B/subject")
				runtime.KeepAlive(store)
			}
		})
	}
}

// BenchmarkStoreQueue reports what a sink that is slower than the engine costs: the events that wait for it.
func BenchmarkStoreQueue(b *testing.B) {
	b.ReportAllocs()
	const findings = 5000
	for range b.N {
		sink := &gateSink{started: make(chan struct{}), release: make(chan struct{})}
		before := heapAfterCollection()
		store := checks.NewStore(b.Context(), memports.NewClock(storeEpoch()), sink)
		batch := make([]checks.Verdict, 0, findings)
		for n := range findings {
			batch = append(batch, fireOn(podSubject(b, n), benchCheck(0), "container has no memory limit"))
		}
		store.Apply(batch)
		<-sink.started
		queued := store.Stats().Queued
		held := heapAfterCollection() - before
		b.ReportMetric(float64(queued), "queued-events")
		b.ReportMetric(float64(held), "heap-bytes")
		close(sink.release)
		store.Flush()
		store.Close()
	}
}

// BenchmarkStoreApply is the cost of one verdict by what it does to the store, in nanoseconds for each verdict, over a
// turn of the worker's size and a store that holds 5,000 findings among 50,000 pods.
func BenchmarkStoreApply(b *testing.B) {
	const (
		pods  = 50000
		turn  = 4096
		holds = 5000
	)
	subjects := make([]*checks.Subject, pods)
	for n := range subjects {
		subjects[n] = podSubject(b, n)
	}
	prepare := func() *checks.Store {
		store := checks.NewStore(b.Context(), memports.NewClock(storeEpoch()), nil)
		opened := make([]checks.Verdict, 0, holds)
		for n := range holds {
			opened = append(opened, fireOn(subjects[n], benchCheck(0), "container has no memory limit"))
		}
		store.Apply(opened)
		return store
	}
	build := func(verdictOf func(subject *checks.Subject) checks.Verdict, first int) []checks.Verdict {
		batch := make([]checks.Verdict, 0, turn)
		for n := range turn {
			batch = append(batch, verdictOf(subjects[first+n]))
		}
		return batch
	}
	run := func(b *testing.B, batch []checks.Verdict) {
		store := prepare()
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			store.Apply(batch)
		}
		b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*len(batch)), "ns/verdict")
	}
	b.Run("clear-of-a-subject-with-no-finding", func(b *testing.B) {
		run(b, build(func(s *checks.Subject) checks.Verdict { return clearOn(s, benchCheck(1)) }, holds))
	})
	b.Run("fire-confirms-a-finding", func(b *testing.B) {
		run(b, build(func(s *checks.Subject) checks.Verdict {
			return fireOn(s, benchCheck(0), "container has no memory limit")
		}, 0))
	})
	// A list that changes all the time: objects that come without the fact a check reads and have it next, ones that stay without it and change, and, last but one, ones that are deleted.
	b.Run("unknown-then-clear", func(b *testing.B) {
		unknowns := build(func(s *checks.Subject) checks.Verdict {
			return unknownOn(s, benchCheck(1), check.ReasonMissing, "fact-a")
		}, holds)
		clears := build(func(s *checks.Subject) checks.Verdict { return clearOn(s, benchCheck(1)) }, holds)
		batch := make([]checks.Verdict, 0, 2*turn)
		batch = append(append(batch, unknowns...), clears...)
		run(b, batch)
	})
	b.Run("unknown-again", func(b *testing.B) {
		run(b, build(func(s *checks.Subject) checks.Verdict {
			return unknownOn(s, benchCheck(1), check.ReasonMissing, "fact-a")
		}, holds))
	})
	b.Run("gone-with-no-finding-among-200-rows", func(b *testing.B) {
		store := prepare()
		for n := range 200 {
			store.Apply([]checks.Verdict{clearOn(subjects[holds], benchCheck(n))})
		}
		b.ReportAllocs()
		for n := 0; b.Loop(); n++ {
			store.Gone(storeConnection, subjects[holds+n%turn].Key)
		}
	})
	b.Run("fire-then-clear-of-a-resolved-finding", func(b *testing.B) {
		fires := build(func(s *checks.Subject) checks.Verdict {
			return fireOn(s, benchCheck(2), "container has no memory limit")
		}, holds)
		clears := build(func(s *checks.Subject) checks.Verdict { return clearOn(s, benchCheck(2)) }, holds)
		batch := make([]checks.Verdict, 0, 2*turn)
		batch = append(append(batch, fires...), clears...)
		run(b, batch)
	})
}

// BenchmarkStoreFindings is the cost of reading all of 5,000 findings from one connection: after the store changed, and
// again with nothing changed since.
func BenchmarkStoreFindings(b *testing.B) {
	store := buildStore(b, 5000, 1, false)
	b.Run("after-a-change", func(b *testing.B) {
		b.ReportAllocs()
		subject := podSubject(b, 0)
		for range b.N {
			store.Apply([]checks.Verdict{fireOn(subject, benchCheck(0), "container has no memory limit")})
			if store.Findings(checks.Query{}).Len() != 5000 {
				b.Fatal("findings lost")
			}
		}
	})
	b.Run("nothing-changed", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if store.Findings(checks.Query{}).Len() != 5000 {
				b.Fatal("findings lost")
			}
		}
	})
}

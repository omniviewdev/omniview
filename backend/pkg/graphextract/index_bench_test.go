package graphextract

import (
	"fmt"
	"testing"
)

const (
	benchServices   = 500
	benchPods       = 5000
	benchPerService = benchPods / benchServices
	// benchTarget is the service whose pods are relabelled.
	benchTarget = 7
)

// selectorBench is one namespace: 500 services, each selecting the 10 of its 5,000 pods that carry its label, and a pod that is
// relabelled again and again between two services.
type selectorBench struct {
	index  *Index
	scope  string
	movers [2]Candidate
}

// newSelectorBench keeps 5,000 pods and the selections of 500 services in an index. Each service selects by its own value of
// "app" when shared is false, and every service selects by one value of "tier" when it is true: the change of one label then
// touches all of them.
func newSelectorBench(shared bool) *selectorBench {
	bench := &selectorBench{index: NewIndex(), scope: "namespace=shop", movers: [2]Candidate{}}
	for i := range benchPods {
		bench.index.Put(Candidate{Type: "widgets", Scope: bench.scope, Name: fmt.Sprintf("widget-%04d", i), Labels: map[string]string{
			"app": fmt.Sprintf("app-%03d", i%benchServices), "tier": benchTier(i), "pod-template-hash": fmt.Sprintf("%010d", i/benchPerService),
		}})
	}
	bench.index.Cover("widgets", Coverage{All: true, Scopes: nil})
	for i := range benchServices {
		labels := map[string]string{"app": fmt.Sprintf("app-%03d", i)}
		if shared {
			labels = map[string]string{"tier": "front"}
		}
		bench.index.Select(Holder{Type: "gizmos", Key: fmt.Sprintf("gizmo-%03d", i)}, "origin", Selection{Type: "widgets", Scope: bench.scope, Selector: MatchLabels(labels)}, 256)
	}
	bench.index.Drain()
	for i, labels := range [2]map[string]string{
		{"app": "app-007", "tier": "front", "pod-template-hash": "0000000007"},
		{"app": "app-008", "tier": "back", "pod-template-hash": "0000000007"},
	} {
		bench.movers[i] = Candidate{Type: "widgets", Scope: bench.scope, Name: "widget-0007", Labels: labels}
	}
	return bench
}

// benchTier is "front" for the 10 pods that carry the label of the first service and "back" for the others, so that the label every
// service selects by in the worst case selects 10 pods, as the label of each service in the other does.
func benchTier(pod int) string {
	if pod%benchServices == benchTarget {
		return "front"
	}
	return "back"
}

// BenchmarkSelectorChange times what one change of the labels of a pod costs the index when 500 services of its namespace hold
// selections: finding the holders that must be recorded again. "indexed" is the index; "scan" is the same answer from a list of
// the selections that every change walks, as the cache of the live graph did before the index replaced it, for comparison.
// "shared" is the worst case, where 500 services select by one label and a change of it touches every one of them.
func BenchmarkSelectorChange(b *testing.B) {
	for name, shared := range map[string]bool{"distinct": false, "shared": true} {
		b.Run("indexed/"+name, func(b *testing.B) { benchIndexedChange(b, shared) })
		b.Run("scan/"+name, func(b *testing.B) { benchScannedChange(b, shared) })
	}
}

func benchIndexedChange(b *testing.B, shared bool) {
	bench := newSelectorBench(shared)
	b.ReportAllocs()
	touched := 0
	for i := range b.N {
		bench.index.Put(bench.movers[i%2])
		touched = len(bench.index.Drain())
	}
	b.ReportMetric(float64(touched), "holders")
}

func benchScannedChange(b *testing.B, shared bool) {
	selectors := make([]Selector, benchServices)
	for i := range selectors {
		selectors[i] = MatchLabels(map[string]string{"app": fmt.Sprintf("app-%03d", i)})
		if shared {
			selectors[i] = MatchLabels(map[string]string{"tier": "front"})
		}
	}
	before, after := LabelMap(selectorBenchLabels(0)), LabelMap(selectorBenchLabels(1))
	b.ReportAllocs()
	touched := 0
	for range b.N {
		touched = 0
		for i := range selectors {
			if selectors[i].Matches(before) != selectors[i].Matches(after) {
				touched++
			}
		}
	}
	b.ReportMetric(float64(touched), "holders")
}

func selectorBenchLabels(i int) map[string]string {
	return [2]map[string]string{
		{"app": "app-007", "tier": "front", "pod-template-hash": "0000000007"},
		{"app": "app-008", "tier": "back", "pod-template-hash": "0000000007"},
	}[i]
}

// BenchmarkSelectorRelease times the removal of 500 holders while the index holds 5,000 selections of them, as a namespace that is
// deleted does: each removal must find the selections of its holder and read none of the others. "of=500" holds as many holders as
// it removes, and "of=5000" ten times more, so a removal that reads every selection costs ten times more per holder in the second.
func BenchmarkSelectorRelease(b *testing.B) {
	for _, total := range []int{500, 5000} {
		b.Run(fmt.Sprintf("remove=500/of=%d", total), func(b *testing.B) { benchRelease(b, total) })
	}
}

func benchRelease(b *testing.B, total int) {
	const removed = 500
	holders := make([]Holder, total)
	selections := make([]Selection, total)
	for i := range total {
		holders[i] = Holder{Type: "gizmos", Key: fmt.Sprintf("gizmo-%04d", i)}
		selections[i] = Selection{Type: "widgets", Scope: "namespace=shop", Selector: MatchLabels(map[string]string{"app": fmt.Sprintf("app-%04d", i)})}
	}
	index := NewIndex()
	index.Cover("widgets", Coverage{All: true, Scopes: nil})
	hold := func(i int) { index.Select(holders[i], "origin", selections[i], 256) }
	for i := range total {
		hold(i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for i := range removed {
			index.Release(holders[i])
		}
		b.StopTimer()
		for i := range removed {
			hold(i)
		}
		b.StartTimer()
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*removed), "ns/holder")
}

// BenchmarkSelectorSelect times the answer to one selection that selects 10 of 5,000 pods: the shortest posting of its pair, and
// the pods in it, and not every pod of the namespace.
func BenchmarkSelectorSelect(b *testing.B) {
	bench := newSelectorBench(false)
	selection := Selection{Type: "widgets", Scope: bench.scope, Selector: MatchLabels(map[string]string{"app": "app-007"})}
	b.ReportAllocs()
	for range b.N {
		names, total, answered := bench.index.Select(Holder{Type: "gizmos", Key: "gizmo-007"}, "origin", selection, 256)
		if !answered || total != benchPerService || len(names) != benchPerService {
			b.Fatal("the selection did not select the pods that carry its label")
		}
	}
}

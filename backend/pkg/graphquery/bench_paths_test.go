package graphquery

import (
	"context"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The leaves of the reads that relate two resources, compare two instants and find by labels or a name: a path of two relationships and the search that ends at the bound on the
// resources it examines, an explanation of two resources that are related and of two that are not, a diff of a day and of a week of the busiest node, and a find that names labels or
// a name. Each has the leaves seam and hub, as the leaves of BenchmarkGraphRead do.

// pathBetween is the shortest path between two resources from the seam and through the hub, as it is asked of the dataset.
func (e *estate) pathBetween(b *testing.B, name string, from, to graphhistory.Ref, hops int, found bool) {
	b.Helper()
	b.Run(name, func(b *testing.B) {
		both(b, func() {
			result, err := e.ref.Path(context.Background(), graphhistory.PathQuery{From: from, To: to, Direction: graphhistory.PathAny, At: "", MaxHops: hops, Relationships: nil, Allow: e.allow})
			if err != nil || result.Found != found {
				b.Fatalf("a path of %q is found: %t, and it is meant to be %t: %v", name, result.Found, found, err)
			}
		}, func() {
			result, err := e.hub.Path(e.ctx, e.principal, PathRequest{From: e.resource(from, ""), To: e.resource(to, ""), Direction: PathAny, At: "", Hops: hops, Relationships: nil})
			if err != nil || result.Found != found {
				b.Fatalf("a path of %q is found: %t, and it is meant to be %t: %v", name, result.Found, found, err)
			}
		})
	})
}

// benchPath reads the path between two pods that run on the same node, which are two relationships apart, and the search for a path to a resource that holds no relationship, which
// examines as many resources as a search may before it says that it found none.
func (e *estate) benchPath(b *testing.B) {
	first, second := e.ref0("pods", scopeOfNamespace(0), podName(1)), e.ref0("pods", scopeOfNamespace(0), podName(1+benchNodes))
	e.pathBetween(b, "2-hops", first, second, 0, true)
	e.pathBetween(b, "6-hops-none", first, e.hot, 0, false)
}

// benchExplain asks whether a pod is related to the node it runs on, and whether it is related to a resource that holds no relationship.
func (e *estate) benchExplain(b *testing.B) {
	pod, node := e.ref0("pods", scopeOfNamespace(0), podName(1)), e.ref0("nodes", "", "node-01")
	for name, end := range map[string]struct {
		to      graphhistory.Ref
		related bool
	}{"related": {node, true}, "unrelated": {e.hot, false}} {
		b.Run(name, func(b *testing.B) {
			both(b, func() {
				result, err := e.ref.Path(context.Background(), graphhistory.PathQuery{From: pod, To: end.to, Direction: graphhistory.PathAny, At: "", MaxHops: DefaultExplainHops, Relationships: nil, Allow: e.allow})
				if err != nil || result.Found != end.related {
					b.Fatalf("an explanation of %q is related: %t, and it is meant to be %t: %v", name, result.Found, end.related, err)
				}
			}, func() {
				result, err := e.hub.Explain(e.ctx, e.principal, ExplainRequest{From: e.resource(pod, ""), To: e.resource(end.to, ""), At: "", Hops: 0})
				if err != nil || result.Related != end.related {
					b.Fatalf("an explanation of %q is related: %t, and it is meant to be %t: %v", name, result.Related, end.related, err)
				}
			})
		})
	}
}

// benchDiff compares the busiest node and the resources up to two relationships above it as they were a day ago and as they are, and as they were a week ago.
func (e *estate) benchDiff(b *testing.B) {
	for name, from := range map[string]graphhistory.Instant{
		"24h": graphhistory.InstantFromMicros(micros64(b, e.windowEnd) - 24*time.Hour.Microseconds()),
		"7d":  e.weekAgo,
	} {
		b.Run(name, func(b *testing.B) {
			both(b, func() {
				result, err := e.ref.Diff(context.Background(), graphhistory.DiffQuery{Root: e.node, Up: 2, Down: 0, Relationships: nil, From: from, To: e.windowEnd, Allow: e.allow})
				if err != nil || len(result.Nodes) == 0 {
					b.Fatalf("a diff of %q holds %d entries: %v", name, len(result.Nodes), err)
				}
			}, func() {
				result, err := e.hub.Diff(e.ctx, e.principal, DiffRequest{Target: e.resource(e.node, ""), Up: 2, Down: 0, Relationships: nil, From: Instant(from), To: Instant(e.windowEnd)})
				if err != nil || len(result.Nodes) == 0 {
					b.Fatalf("a diff of %q holds %d entries: %v", name, len(result.Nodes), err)
				}
			})
		})
	}
}

// benchFindBy finds the pods that carry a label, and the one resource of any type that has a name.
func (e *estate) benchFindBy(b *testing.B) {
	b.Run("labels", func(b *testing.B) {
		both(b, func() {
			page, err := e.ref.Find(context.Background(), graphhistory.FindQuery{Type: "pods", Labels: map[string]string{"rev": "1"}, Allow: e.allow})
			if err != nil || len(page.Matches) != graphhistory.DefaultFindResults || page.Next == "" {
				b.Fatalf("a find by labels holds %d matches, and more: %v", len(page.Matches), err)
			}
		}, func() {
			page, err := e.hub.Find(e.ctx, e.principal, FindRequest{Target: e.connection(), Type: "pods", Labels: map[string]string{"rev": "1"}})
			if err != nil || len(page.Matches) != graphhistory.DefaultFindResults || page.Next == "" {
				b.Fatalf("a find by labels holds %d matches, and more: %v", len(page.Matches), err)
			}
		})
	})
	b.Run("name", func(b *testing.B) {
		both(b, func() {
			page, err := e.ref.Find(context.Background(), graphhistory.FindQuery{Name: podName(1), Allow: e.allow})
			if err != nil || len(page.Matches) != 1 {
				b.Fatalf("a find by a name holds %d matches: %v", len(page.Matches), err)
			}
		}, func() {
			page, err := e.hub.Find(e.ctx, e.principal, FindRequest{Target: e.connection(), Name: podName(1)})
			if err != nil || len(page.Matches) != 1 {
				b.Fatalf("a find by a name holds %d matches: %v", len(page.Matches), err)
			}
		})
	})
}

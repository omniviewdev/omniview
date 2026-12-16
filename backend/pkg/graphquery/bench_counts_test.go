package graphquery

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The leaves of the reads that count and list the links of many resources: the links of fifty resources in one read, the counts of twenty types in a scope and in every scope (the
// read of the sidebar of a plugin), a neighbourhood with the facts of its nodes and the counts of its first hop against the same read without them, a history of a thousand versions
// with a projection, and the dependents of a node and of a replica set. Each has the leaves seam and hub, as the leaves of BenchmarkGraphRead do, except the neighbourhoods, which have
// the three forms of one read. They are registered after the leaves of the other reads, because they record more of the dataset: facts on some of the pods, versions of one more config
// map and fifteen more types.

const (
	// benchLinkedRoots is how many resources the linked leaves read together.
	benchLinkedRoots = graphhistory.MaxLinkedRoots
	// benchExtraTypes and benchPerExtraType are the types the count leaves add to the five of the dataset, so that they count twenty, and how many resources each holds.
	benchExtraTypes   = 15
	benchPerExtraType = 20
	// benchFactVersions is how many versions the config map that the projection leaf reads has.
	benchFactVersions = graphhistory.MaxHistoryVersions
)

func (e *estate) references(refs []graphhistory.Ref) []resourcev2.ResourceReference {
	references := make([]resourcev2.ResourceReference, len(refs))
	for i := range refs {
		references[i] = *e.resource(refs[i], "").Reference
	}
	return references
}

// podRefs are the first pods of the dataset that its week of churn left alone: it replaced the pods of the busiest node, which are the ones that run on node-00.
func (e *estate) podRefs(count int) []graphhistory.Ref {
	refs := make([]graphhistory.Ref, 0, count)
	for i := 1; len(refs) < count; i++ {
		if i%benchNodes == 0 {
			continue
		}
		namespace := scopeOfNamespace(i / benchPodsPerSet / benchDeploys % benchNamespaces)
		refs = append(refs, e.ref0("pods", namespace, podName(i)))
	}
	return refs
}

// setRefs are the first replica sets of the dataset.
func (e *estate) setRefs(count int) []graphhistory.Ref {
	refs := make([]graphhistory.Ref, count)
	for i := range refs {
		refs[i] = e.ref0("replicasets", scopeOfNamespace(i/benchDeploys%benchNamespaces), "set-"+fmt.Sprintf("%03d", i))
	}
	return refs
}

// benchLinkedRead reads the first hop of fifty resources of one type, listing the first ten of each, from the seam and through the hub.
func (e *estate) benchLinkedRead(b *testing.B) {
	for name, read := range map[string]struct {
		roots []graphhistory.Ref
		types []string
	}{
		"50-replicasets": {e.setRefs(benchLinkedRoots), []string{"pods", "deployments"}},
		"50-pods":        {e.podRefs(benchLinkedRoots), []string{"nodes", "replicasets"}},
	} {
		b.Run(name, func(b *testing.B) {
			both(b, func() {
				result, err := e.ref.Linked(context.Background(), graphhistory.LinkedQuery{Roots: read.roots, At: "", Kinds: read.types, Relationships: nil, Attributes: nil, PerRoot: 0, Allow: e.allow})
				if err != nil || len(result.Roots) != benchLinkedRoots || !result.Roots[0].Found {
					b.Fatalf("a linked read of %d roots answers %d: %v", benchLinkedRoots, len(result.Roots), err)
				}
			}, func() {
				result, err := e.hub.Linked(e.ctx, e.principal, LinkedRequest{Target: e.connection(), Roots: e.references(read.roots), At: "", Types: read.types, Relationships: nil, Attributes: nil, PerRoot: 0})
				if err != nil || len(result.Roots) != benchLinkedRoots || !result.Roots[0].Found {
					b.Fatalf("a linked read of %d roots answers %d: %v", benchLinkedRoots, len(result.Roots), err)
				}
			})
		})
	}
}

// withTwentyTypes adds fifteen types of twenty resources each to the five of the dataset, in the namespace ns-00, and lets the connection read them: the sidebar of a plugin counts about twenty.
func (e *estate) withTwentyTypes(tb testing.TB) []string {
	tb.Helper()
	types := []string{"nodes", "deployments", "replicasets", "pods", "configmaps"}
	for i := range benchExtraTypes {
		typ := fmt.Sprintf("kind-%02d", i)
		upserts := make([]graphhistory.Upsert, benchPerExtraType)
		for j := range upserts {
			upserts[j] = benchUpsert(scopeOfNamespace(0), "r-"+fmt.Sprintf("%03d", j), "1")
		}
		e.ref.Advance(time.Second)
		e.listing(tb, e.population(typ), upserts)
		e.allow = append(e.allow, e.population(typ))
		types = append(types, typ)
	}
	e.source.allow = e.allow
	return types
}

// benchFindCount counts twenty types in one namespace and in every namespace, from the seam and through the hub.
func (e *estate) benchFindCount(b *testing.B) {
	types := e.withTwentyTypes(b)
	for name, scope := range map[string]string{"20-types/scope": scopeOfNamespace(0), "20-types/every-scope": ""} {
		entries := []resourcev2.ScopeEntry{}
		if scope != "" {
			entries = append(entries, resourcev2.ScopeEntry{Dimension: "namespace", Value: "ns-00"})
		}
		b.Run(name, func(b *testing.B) {
			both(b, func() {
				asked := make([]graphhistory.Population, len(types))
				for i, typ := range types {
					asked[i] = graphhistory.Population{Environment: e.env, Type: typ, Scope: scope}
				}
				result, err := e.ref.Count(context.Background(), graphhistory.CountQuery{Allow: asked, At: ""})
				if err != nil || len(result.Populations) < benchExtraTypes {
					b.Fatalf("a count of %d types holds %d rows: %v", len(types), len(result.Populations), err)
				}
			}, func() {
				result, err := e.hub.Find(e.ctx, e.principal, FindRequest{Target: e.connection(), Scope: entries, Count: &FindCount{Types: types}})
				if err != nil || len(result.Counts) != len(types) {
					b.Fatalf("a count of %d types holds %d rows: %v", len(types), len(result.Counts), err)
				}
			})
		})
	}
}

// benchNeighbourhoodFacts reads the neighbourhood of a replica set, which holds its pods and its deployment, as it is, with the facts of its nodes, and with the facts and the counts of its first
// hop. The pods hold two facts each.
func (e *estate) benchNeighbourhoodFacts(b *testing.B) {
	set := e.ref0("replicasets", scopeOfNamespace(0), "set-001")
	e.ref.Advance(time.Second)
	pods := make([]graphhistory.Upsert, benchPodsPerSet)
	for i := range pods {
		pods[i] = withFacts(e.podOf(benchPodsPerSet+i, "2"), `{"phase":"Running","restarts":`+strconv.Itoa(i)+`}`)
	}
	require.NoError(b, e.ref.Update(e.population("pods"), pods, nil))
	request := NeighbourhoodRequest{Target: e.resource(set, ""), Up: 1, Down: 1}
	seam := func(attributes []string, counts bool) func() {
		return func() {
			result, err := e.ref.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{Root: set, Up: 1, Down: 1, Attributes: attributes, Allow: e.allow})
			if err != nil || len(result.Nodes) < benchPodsPerSet {
				b.Fatalf("the neighbourhood of a replica set holds %d nodes: %v", len(result.Nodes), err)
			}
			if counts {
				if _, err = e.ref.Tally(context.Background(), graphhistory.TallyQuery{Root: set, Up: 1, Down: 1, Attribute: "phase", Allow: e.allow}); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
	hub := func(attributes []string, counts bool) func() {
		asked := request
		asked.Attributes, asked.Counts = attributes, counts
		if counts {
			asked.CountBy = "phase"
		}
		return func() {
			result, err := e.hub.Neighbourhood(e.ctx, e.principal, asked)
			if err != nil || len(result.Nodes) < benchPodsPerSet || (counts && result.Counts == nil) {
				b.Fatalf("the neighbourhood of a replica set holds %d nodes: %v", len(result.Nodes), err)
			}
		}
	}
	b.Run("plain", func(b *testing.B) { both(b, seam(nil, false), hub(nil, false)) })
	b.Run("facts", func(b *testing.B) {
		both(b, seam([]string{"phase", "restarts"}, false), hub([]string{"phase", "restarts"}, false))
	})
	b.Run("facts-and-counts", func(b *testing.B) {
		both(b, seam([]string{"phase", "restarts"}, true), hub([]string{"phase", "restarts"}, true))
	})
}

// benchHistoryProjection reads a page of a thousand versions of a config map that holds two facts in each, whole and with one of them, from the seam and through the hub.
func (e *estate) benchHistoryProjection(b *testing.B) {
	for revision := 1; revision <= benchFactVersions; revision++ {
		e.ref.Advance(time.Second)
		facts := `{"phase":"Running","restarts":` + strconv.Itoa(revision) + `}`
		require.NoError(b, e.ref.Update(e.population("configmaps"), []graphhistory.Upsert{withFacts(benchUpsert("", "hot-facts", strconv.Itoa(revision)), facts)}, nil))
	}
	node := e.ref0("configmaps", "", "hot-facts")
	for name, attributes := range map[string][]string{"page=1000/whole": nil, "page=1000/projection": {"phase"}} {
		b.Run(name, func(b *testing.B) {
			both(b, func() {
				page, err := e.ref.History(context.Background(), graphhistory.HistoryQuery{Node: node, Attributes: attributes, Limit: graphhistory.MaxHistoryVersions, Allow: e.allow})
				if err != nil || len(page.Versions) != graphhistory.MaxHistoryVersions {
					b.Fatalf("a page of versions holds %d: %v", len(page.Versions), err)
				}
			}, func() {
				page, err := e.hub.History(e.ctx, e.principal, HistoryRequest{Target: e.resource(node, ""), Attributes: attributes, Limit: graphhistory.MaxHistoryVersions})
				if err != nil || len(page.Versions) != graphhistory.MaxHistoryVersions {
					b.Fatalf("a page of versions holds %d: %v", len(page.Versions), err)
				}
			})
		})
	}
}

// benchDependents counts what depends on the busiest node, which 192 pods run on, and on a replica set, which owns 48 pods, from the seam (the two walks of the table) and through the hub.
func (e *estate) benchDependents(b *testing.B) {
	for name, root := range map[string]graphhistory.Ref{"node": e.node, "replicaset": e.setRefs(1)[0]} {
		b.Run(name, func(b *testing.B) {
			both(b, func() {
				for _, walk := range [...]graphhistory.TallyQuery{
					{Root: root, Up: 3, Relationships: dependentRelationships(), Allow: e.allow},
					{Root: root, Down: 3, Relationships: ownedRelationships(), Allow: e.allow},
				} {
					if _, err := e.ref.Tally(context.Background(), walk); err != nil {
						b.Fatal(err)
					}
				}
			}, func() {
				result, err := e.hub.Dependents(e.ctx, e.principal, DependentsRequest{Target: e.resource(root, "")})
				if err != nil || result.Total == nil || result.Total.N == 0 {
					b.Fatalf("what depends on a resource of the dataset is %v: %v", result.Total, err)
				}
			})
		})
	}
}

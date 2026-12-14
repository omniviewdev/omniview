package graphhistorytest

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The benchmarks of the reads of the seam, against the reference: the history of a resource, the neighbourhood of one, the changes of a window,
// a find, a statement and the action runs of a resource. They are what a read of the seam costs a caller with a history that does nothing but
// answer, which is the floor of every number that a store, and the hub that is built over the seam, adds to. The dataset is the same for all of
// them, and the leaves of BenchmarkGraphRead are the rows of docs/graph/budgets.md that today's seam can measure. Run them with
//
//	go test -run '^$' -bench GraphRead -benchmem ./backend/pkg/graphhistory/graphhistorytest/
//
// Each leaf reports the p95 of one read as p95-ns/op, beside the mean that ns/op is: the budgets are p95.
const (
	benchNodes      = 50
	benchNamespaces = 20
	benchDeploys    = 10
	benchPodsPerSet = 48
	// benchBusy is how many pods of the busiest node are replaced each day of the week that comes before the window of changes.
	benchBusy = 20
	// benchDays is how many days of churn the history holds before the day of the window.
	benchDays = 8
	// benchRounds is how many hours of the window of changes are busy, and benchTouched how many pods change in each of them.
	benchRounds  = 24
	benchTouched = 100
	// benchVersions is how many versions the resource that the history reads has, and benchRuns how many runs of actions the history holds
	// for benchTargets resources.
	benchVersions = 1000
	benchRuns     = 2000
	benchTargets  = 20
	// benchBatch is how many resources one part of a listing holds.
	benchBatch = 1000
)

// estate is the dataset of the benchmarks: a cluster of 50 nodes, and 200 deployments with a replica set each, and 48 pods for each replica set,
// which are 9,600 pods that run on the nodes. A pod holds the relationship that its replica set owns it, which reads from the owner and is stored
// from the pod, and the one that says which node it runs on. The pods of the busiest node are replaced every day, and the pods of a node change
// every hour of the last day.
type estate struct {
	ref       *Reference
	environ   graphhistory.Environment
	allow     []graphhistory.Population
	node      graphhistory.Ref
	hot       graphhistory.Ref
	target    graphhistory.Ref
	weekAgo   graphhistory.Instant
	windowEnd graphhistory.Instant
}

func scopeOfNamespace(i int) string { return scopeOf("ns-" + fmt.Sprintf("%02d", i)) }

func podName(i int) string { return "pod-" + fmt.Sprintf("%05d", i) }

// newEstate records the dataset to a new reference.
func newEstate(tb testing.TB) *estate {
	tb.Helper()
	ctx := context.Background()
	ref := NewReference()
	tb.Cleanup(func() { _ = ref.Close(ctx); ref.wait() })
	env, err := ref.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "bench.target", Value: "estate", Strong: true, Exclusive: false}}, DisplayName: "estate",
	})
	require.NoError(tb, err)
	e := &estate{ref: ref, environ: env, allow: nil, node: graphhistory.Ref{}, hot: graphhistory.Ref{}, target: graphhistory.Ref{}, weekAgo: "", windowEnd: ""}
	for _, typ := range []string{"nodes", "deployments", "replicasets", "pods", "configmaps"} {
		e.allow = append(e.allow, graphhistory.Population{Environment: env, Type: typ, Scope: ""})
	}
	e.record(tb)
	return e
}

func (e *estate) population(typ string) graphhistory.Population {
	return graphhistory.Population{Environment: e.environ, Type: typ, Scope: ""}
}

func (e *estate) ref0(typ, scope, name string) graphhistory.Ref {
	return graphhistory.Ref{Environment: e.environ, Type: typ, Scope: scope, Name: name}
}

// listing sends an exhaustive listing of a population in parts of benchBatch resources.
func (e *estate) listing(tb testing.TB, population graphhistory.Population, upserts []graphhistory.Upsert) {
	tb.Helper()
	require.NoError(tb, e.ref.BeginSnapshot(population))
	for from := 0; from < len(upserts); from += benchBatch {
		require.NoError(tb, e.ref.SnapshotPart(population, upserts[from:min(from+benchBatch, len(upserts))]))
	}
	require.NoError(tb, e.ref.EndSnapshot(population, true))
}

// podOf is pod i: owned by its replica set, and running on a node.
func (e *estate) podOf(i int, revision string) graphhistory.Upsert {
	set := i / benchPodsPerSet
	namespace := scopeOfNamespace(set / benchDeploys % benchNamespaces)
	node := e.ref0("nodes", "", "node-"+fmt.Sprintf("%02d", i%benchNodes))
	owner := e.ref0("replicasets", namespace, "set-"+fmt.Sprintf("%03d", set))
	pod := upsert(namespace, podName(i), revision)
	pod.Edges = []graphhistory.Edge{edgeTo(owner, "owns", graphhistory.SenseInverse), edgeTo(node, "runs_on", graphhistory.SenseForward)}
	pod.EdgeOrigins = []string{kitOrigin}
	return pod
}

// record gives the reference the whole of the dataset, with its churn.
func (e *estate) record(tb testing.TB) {
	tb.Helper()
	const sets = benchNamespaces * benchDeploys
	nodes := make([]graphhistory.Upsert, benchNodes)
	for i := range nodes {
		nodes[i] = upsert("", "node-"+fmt.Sprintf("%02d", i), "1")
	}
	deployments := make([]graphhistory.Upsert, sets)
	replicaSets := make([]graphhistory.Upsert, sets)
	for i := range sets {
		namespace := scopeOfNamespace(i / benchDeploys % benchNamespaces)
		deployments[i] = upsert(namespace, "deploy-"+fmt.Sprintf("%03d", i), "1")
		replicaSets[i] = linked(namespace, "set-"+fmt.Sprintf("%03d", i), "1", edgeTo(e.ref0("deployments", namespace, "deploy-"+fmt.Sprintf("%03d", i)), "owns", graphhistory.SenseInverse))
	}
	pods := make([]graphhistory.Upsert, sets*benchPodsPerSet)
	for i := range pods {
		pods[i] = e.podOf(i, "1")
	}
	e.listing(tb, e.population("nodes"), nodes)
	e.listing(tb, e.population("deployments"), deployments)
	e.listing(tb, e.population("replicasets"), replicaSets)
	e.listing(tb, e.population("pods"), pods)
	e.hot = e.ref0("configmaps", "", "hot")
	e.target = e.ref0("nodes", "", "node-00")
	e.node = e.target
	e.listing(tb, e.population("configmaps"), []graphhistory.Upsert{upsert("", "hot", "1")})
	e.history(tb)
	e.runs(tb)
	live := e.week(tb, len(pods))
	e.day(tb, live)
}

// history gives the resource that the history reads its versions.
func (e *estate) history(tb testing.TB) {
	tb.Helper()
	for revision := 2; revision <= benchVersions; revision++ {
		e.ref.Advance(time.Second)
		require.NoError(tb, e.ref.Update(e.population("configmaps"), []graphhistory.Upsert{upsert("", "hot", strconv.Itoa(revision))}, nil))
	}
}

// week replaces benchBusy pods of the busiest node every day, as a node that is busy does, and returns the pods that run on it at the end.
func (e *estate) week(tb testing.TB, pods int) []graphhistory.Upsert {
	tb.Helper()
	var live []graphhistory.Upsert
	for i := 0; i < pods; i += benchNodes {
		live = append(live, e.podOf(i, "1"))
	}
	next := pods
	for range benchDays {
		e.ref.Advance(24 * time.Hour)
		gone := live[:benchBusy]
		live = slices.Clone(live[benchBusy:])
		removes := make([]graphhistory.Remove, 0, benchBusy)
		adds := make([]graphhistory.Upsert, 0, benchBusy)
		for _, pod := range gone {
			removes = append(removes, remove(pod.Scope, pod.Name))
			replacement := upsert(pod.Scope, podName(next), "1")
			replacement.Edges, replacement.EdgeOrigins, next = pod.Edges, pod.EdgeOrigins, next+1
			adds = append(adds, replacement)
		}
		require.NoError(tb, e.ref.Update(e.population("pods"), adds, removes))
		live = append(live, adds...)
	}
	return live
}

func micros64(tb testing.TB, at graphhistory.Instant) int64 {
	tb.Helper()
	value, err := at.Micros()
	require.NoError(tb, err)
	return value
}

// day changes benchTouched of the pods of the busiest node in each hour of the last day, and takes the instant seven days before its end.
func (e *estate) day(tb testing.TB, live []graphhistory.Upsert) {
	tb.Helper()
	e.ref.Advance(time.Hour)
	for round := range benchRounds {
		e.ref.Advance(time.Hour)
		changed := make([]graphhistory.Upsert, 0, benchTouched)
		for _, pod := range live[:benchTouched] {
			touched := upsert(pod.Scope, pod.Name, strconv.Itoa(round+2))
			touched.Edges, touched.EdgeOrigins = pod.Edges, pod.EdgeOrigins
			changed = append(changed, touched)
		}
		require.NoError(tb, e.ref.Update(e.population("pods"), changed, nil))
	}
	e.windowEnd = e.ref.Clock()
	e.weekAgo = instant(micros64(tb, e.windowEnd) - 7*24*time.Hour.Microseconds())
}

// runs records benchRuns runs of actions that are linked to benchTargets resources.
func (e *estate) runs(tb testing.TB) {
	tb.Helper()
	digest := strings.Repeat("a", 2*32)
	for i := range benchRuns {
		e.ref.Advance(time.Second)
		stamp := e.ref.Clock()
		target := e.ref0("nodes", "", "node-"+fmt.Sprintf("%02d", i%benchTargets))
		run := graphhistory.ActionRun{
			Environment: e.environ, RunID: "run-" + fmt.Sprintf("%05d", i), PluginID: "kubernetes", ActionID: "drain", DescriptorDigest: digest,
			ParamsHash: digest, ActorKind: "person", SessionLabel: "", Outcome: "succeeded", RetryOf: "", ParentID: "", Started: stamp, Finished: stamp,
			Admitted: "", Incomplete: false,
			Links: []graphhistory.ActionLink{{Node: target, Incarnation: "uid-" + target.Name, Role: graphhistory.ActionRoleTarget, Disposition: ""}},
		}
		require.NoError(tb, e.ref.RecordActionRun(context.Background(), run))
	}
}

// measure runs a read b.N times, and reports the p95 of one of them beside the mean.
func measure(b *testing.B, read func()) {
	b.Helper()
	read()
	took := make([]int64, 0, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		began := time.Now()
		read()
		took = append(took, time.Since(began).Nanoseconds())
	}
	b.StopTimer()
	slices.Sort(took)
	b.ReportMetric(float64(took[min(len(took)-1, len(took)*95/100)]), "p95-ns/op")
}

// BenchmarkGraphRead reads the dataset: a page of the history of a resource, the neighbourhood of the busiest node now and as of a week ago, a
// find of a type of 9,600 resources, a page of the changes of a day, a statement and a page of the action runs of a resource.
func BenchmarkGraphRead(b *testing.B) {
	e := newEstate(b)
	b.Run("History", e.benchHistory)
	b.Run("Neighbourhood", e.benchNeighbourhood)
	b.Run("Find", e.benchFind)
	b.Run("Changes", e.benchChanges)
	b.Run("Statement", e.benchStatement)
	b.Run("ActionRuns", e.benchActionRuns)
}

func (e *estate) benchHistory(b *testing.B) {
	for _, limit := range []int{graphhistory.DefaultHistoryVersions, graphhistory.MaxHistoryVersions} {
		b.Run("page="+strconv.Itoa(limit), func(b *testing.B) {
			measure(b, func() {
				page, err := e.ref.History(context.Background(), graphhistory.HistoryQuery{Node: e.hot, From: "", To: "", Limit: limit, Cursor: "", Allow: e.allow})
				if err != nil || len(page.Versions) != limit {
					b.Fatalf("a page of %d versions holds %d: %v", limit, len(page.Versions), err)
				}
			})
		})
	}
}

func (e *estate) benchNeighbourhood(b *testing.B) {
	hood := func(at graphhistory.Instant, up, down int) func() {
		return func() {
			result, err := e.ref.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{
				Root: e.node, At: at, Up: up, Down: down, Relationships: nil, MaxNodes: 0, Allow: e.allow,
			})
			if err != nil || len(result.Nodes) < 2 {
				b.Fatalf("the neighbourhood of the busiest node holds %d nodes: %v", len(result.Nodes), err)
			}
		}
	}
	b.Run("now/depth=1", func(b *testing.B) { measure(b, hood("", 1, 1)) })
	b.Run("now/depth=2", func(b *testing.B) { measure(b, hood("", 2, 2)) })
	b.Run("at-7d/depth=2", func(b *testing.B) { measure(b, hood(e.weekAgo, 2, 2)) })
}

func (e *estate) benchFind(b *testing.B) {
	for _, leaf := range []struct {
		name    string
		removed bool
	}{{"live", false}, {"with-removed", true}} {
		b.Run(leaf.name, func(b *testing.B) {
			measure(b, func() {
				page, err := e.ref.Find(context.Background(), graphhistory.FindQuery{
					Environment: e.environ, Type: "pods", Scope: "", Prefix: "pod-0", At: "", Limit: 0, Cursor: "", Allow: e.allow, IncludeRemoved: leaf.removed,
				})
				if err != nil || len(page.Matches) != graphhistory.DefaultFindResults || page.Next == "" {
					b.Fatalf("a find of pods holds %d matches, and more: %v", len(page.Matches), err)
				}
			})
		})
	}
}

func (e *estate) benchChanges(b *testing.B) {
	from := instant(micros64(b, e.windowEnd) - 24*time.Hour.Microseconds())
	page := func(cursor string) graphhistory.ChangesResult {
		result, err := e.ref.Changes(context.Background(), graphhistory.ChangesQuery{
			Root: e.node, Up: 2, Down: 0, Relationships: nil, From: from, To: e.windowEnd, Limit: 0, Cursor: cursor, Allow: e.allow,
		})
		require.NoError(b, err)
		return result
	}
	first := page("")
	require.NotEmpty(b, first.Next, "the changes of a day of the busiest node hold more than a page")
	next := first.Next
	for range 4 {
		next = page(next).Next
	}
	require.NotEmpty(b, next)
	b.Run("first-page", func(b *testing.B) { measure(b, func() { page("") }) })
	b.Run("next-page", func(b *testing.B) { measure(b, func() { page(next) }) })
}

func (e *estate) benchStatement(b *testing.B) {
	params := []byte(`{"env":"` + string(e.environ) + `"}`)
	statement := func(text string) func() {
		return func() {
			result, err := e.ref.Statement(context.Background(), graphhistory.StatementQuery{Text: text, Params: params, At: "", Links: false, Explain: false, MaxRows: 0, Allow: e.allow})
			if err != nil || len(result.Envelope) == 0 {
				b.Fatalf("a statement answered %d bytes: %v", len(result.Envelope), err)
			}
		}
	}
	b.Run("names", func(b *testing.B) {
		measure(b, statement("MATCH (p:pods {env: $env}) RETURN p.name ORDER BY p.name"))
	})
	b.Run("relationships", func(b *testing.B) {
		measure(b, statement("MATCH (s:replicasets {env: $env})-[r]->(d) RETURN s.name, r, d.name ORDER BY s.name"))
	})
}

func (e *estate) benchActionRuns(b *testing.B) {
	b.Run("page=50", func(b *testing.B) {
		measure(b, func() {
			page, err := e.ref.ActionRuns(context.Background(), graphhistory.ActionRunsQuery{
				Node: e.target, Incarnation: "uid-" + e.target.Name, From: "", To: "", Limit: 0, Cursor: "", Allow: e.allow,
			})
			if err != nil || len(page.Runs) != graphhistory.DefaultActionRuns {
				b.Fatalf("a page of action runs holds %d: %v", len(page.Runs), err)
			}
		})
	})
}

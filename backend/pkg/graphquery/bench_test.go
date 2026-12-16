package graphquery

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The benchmarks of the reads of the graph, against the in-memory reference of the seam: the history of a resource, the neighbourhood of one, the changes of a
// window, a find, a statement and the action runs of a resource. Each leaf is read twice over the same dataset, from the seam itself (the floor: a history that
// does nothing but answer) and through the hub, which asks the reach, translates the answer into the caller's terms and admits what it returns. The difference of
// the two is what the hub adds to a read, which is the row "Hub overhead per read" of docs/graph/budgets.md. Run them with
//
//	go test -run '^$' -bench GraphRead -benchmem ./backend/pkg/graphquery/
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
	// benchVersions is how many versions the resource that the history reads has, and benchRuns how many runs of actions the history holds for benchTargets resources.
	benchVersions = 1000
	benchRuns     = 2000
	benchTargets  = 20
	// benchBatch is how many resources one part of a listing holds.
	benchBatch  = 1000
	benchOrigin = "bench"
)

// estate is the dataset of the benchmarks: a cluster of 50 nodes, and 200 deployments with a replica set each, and 48 pods for each replica set, which are 9,600
// pods that run on the nodes. A pod holds the relationship that its replica set owns it, which reads from the owner and is stored from the pod, and the one that
// says which node it runs on. The pods of the busiest node are replaced every day, and the pods of a node change every hour of the last day.
type estate struct {
	ref       *graphhistorytest.Reference
	env       graphhistory.Environment
	allow     []graphhistory.Population
	hub       *Hub
	ctx       context.Context
	principal invocation.Principal
	node      graphhistory.Ref
	hot       graphhistory.Ref
	target    graphhistory.Ref
	weekAgo   graphhistory.Instant
	windowEnd graphhistory.Instant
	// windows is the transport that authenticates the person's own window, person is its principal and personCtx the context of its calls: the statements of the benchmarks are the
	// person's, who runs them under no budget of the hub's, and the leaves that read as a guest read through principal and ctx, which no transport authenticates.
	windows   *accesstest.Windows
	person    invocation.Principal
	personCtx context.Context
	// source is what the connection of the dataset observes, which a leaf that adds types to the dataset says so to.
	source *fixture
}

func benchScope(namespace string) string {
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: namespace}})
}

func scopeOfNamespace(i int) string { return benchScope("ns-" + fmt.Sprintf("%02d", i)) }

func podName(i int) string { return "pod-" + fmt.Sprintf("%05d", i) }

func benchUpsert(scope, name, revision string) graphhistory.Upsert {
	return graphhistory.Upsert{
		Scope: scope, Name: name, Incarnation: "", Labels: map[string]string{"rev": revision}, WithheldLabels: nil, Attributes: nil, SourceRevision: "", EventTime: "",
		Edges: nil, EdgeOrigins: nil,
	}
}

func benchEdge(target graphhistory.Ref, relationship string, sense graphhistory.Sense) graphhistory.Edge {
	return graphhistory.Edge{Relationship: relationship, Sense: sense, Label: "", Target: target, Origin: benchOrigin}
}

func benchLinked(scope, name, revision string, edges ...graphhistory.Edge) graphhistory.Upsert {
	resource := benchUpsert(scope, name, revision)
	resource.Edges, resource.EdgeOrigins = edges, []string{benchOrigin}
	return resource
}

// fixedInfo answers Info from what it said once, as a store does whose Info is cheap. The reference scans the whole dataset to say how large it is, and a read of the
// hub, which asks Info once, is not to be charged for that: the leaf Info measures it on its own.
type fixedInfo struct {
	Reader
	info graphhistory.Info
}

func (f fixedInfo) Info(context.Context) (graphhistory.Info, error) { return f.info, nil }

// newEstate records the dataset to a new reference, and builds the hub over it as the host does: the reach is the connection `c1` of the plugin `kubernetes`, which may
// read every type of the dataset, and every resource a read returns is admitted.
func newEstate(tb testing.TB) *estate {
	tb.Helper()
	ctx := context.Background()
	ref := graphhistorytest.NewReference()
	tb.Cleanup(func() { _ = ref.Close(ctx) })
	env, err := ref.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "bench.target", Value: "estate", Strong: true, Exclusive: false}}, DisplayName: "estate",
	})
	require.NoError(tb, err)
	e := &estate{
		ref: ref, env: env, allow: nil, hub: nil, ctx: nil, principal: invocation.Principal{}, node: graphhistory.Ref{}, hot: graphhistory.Ref{}, target: graphhistory.Ref{}, weekAgo: "", windowEnd: "",
		windows: nil, person: invocation.Principal{}, personCtx: nil,
	}
	var transport context.Context
	var personScope *invocation.Scope
	e.windows, personScope, transport = authenticatedWindow(tb)
	e.person = personScope.Principal()
	for _, typ := range []string{"nodes", "deployments", "replicasets", "pods", "configmaps"} {
		e.allow = append(e.allow, graphhistory.Population{Environment: env, Type: typ, Scope: ""})
	}
	e.record(tb)
	info, err := ref.Info(ctx)
	require.NoError(tb, err)
	f := &fixture{env: env, allow: e.allow, gate: &scriptedGate{}, reporter: &recordedFailures{}, denied: map[string]bool{}}
	e.source = f
	e.hub, _ = New(Config{
		Reader: fixedInfo{Reader: ref, info: info}, Policy: e.policyOf(f), Admit: func(context.Context, string, access.Location) error { return nil }, Gate: f.gate, Depth: func() int { return 2 }, Report: f.reporter,
		WholePopulation: everyMember,
	})
	scope := invocation.NewScope(invocation.KindWindow)
	e.principal = scope.Principal()
	e.ctx, err = invocation.NewBoundary(nil).Admit(scope.Context(ctx), OperationActionRuns, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(tb, err)
	e.personCtx, err = invocation.NewBoundary(nil).Admit(personScope.Context(transport), OperationStatement, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(tb, err)
	return e
}

// policyOf is the policy of a hub over the sources of the benchmarks: the window that the transport authenticates is the person's own, which the host created, and the window of principal
// is neither.
func (e *estate) policyOf(sources access.Sources) *access.Policy {
	return access.New(sources, access.WithWindows(e.windows), access.WithHostWindows(stateHostWindow{native: e.person}))
}

func (e *estate) population(typ string) graphhistory.Population {
	return graphhistory.Population{Environment: e.env, Type: typ, Scope: ""}
}

func (e *estate) ref0(typ, scope, name string) graphhistory.Ref {
	return graphhistory.Ref{Environment: e.env, Type: typ, Scope: scope, Name: name}
}

// connection names the connection of the dataset as a window does, and of one resource when it names its reference.
func (e *estate) connection() Target {
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}
}

func (e *estate) resource(ref graphhistory.Ref, incarnation string) Target {
	entries, err := graphhistory.ParseScopeKey(ref.Scope)
	if err != nil {
		panic(err)
	}
	scope := make([]resourcev2.ScopeEntry, len(entries))
	for i, entry := range entries {
		scope[i] = resourcev2.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "kubernetes", Authority: "authority:c1", Type: ref.Type, Scope: scope, ID: ref.Name}, Incarnation: nil}
	if incarnation != "" {
		reference.Incarnation = &incarnation
	}
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &reference}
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
	pod := benchUpsert(namespace, podName(i), revision)
	pod.Edges = []graphhistory.Edge{benchEdge(owner, "owns", graphhistory.SenseInverse), benchEdge(node, "runs_on", graphhistory.SenseForward)}
	pod.EdgeOrigins = []string{benchOrigin}
	return pod
}

// record gives the reference the whole of the dataset, with its churn.
func (e *estate) record(tb testing.TB) {
	tb.Helper()
	const sets = benchNamespaces * benchDeploys
	nodes := make([]graphhistory.Upsert, benchNodes)
	for i := range nodes {
		nodes[i] = benchUpsert("", "node-"+fmt.Sprintf("%02d", i), "1")
	}
	deployments := make([]graphhistory.Upsert, sets)
	replicaSets := make([]graphhistory.Upsert, sets)
	for i := range sets {
		namespace := scopeOfNamespace(i / benchDeploys % benchNamespaces)
		deployments[i] = benchUpsert(namespace, "deploy-"+fmt.Sprintf("%03d", i), "1")
		replicaSets[i] = benchLinked(namespace, "set-"+fmt.Sprintf("%03d", i), "1", benchEdge(e.ref0("deployments", namespace, "deploy-"+fmt.Sprintf("%03d", i)), "owns", graphhistory.SenseInverse))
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
	e.listing(tb, e.population("configmaps"), []graphhistory.Upsert{benchUpsert("", "hot", "1")})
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
		require.NoError(tb, e.ref.Update(e.population("configmaps"), []graphhistory.Upsert{benchUpsert("", "hot", strconv.Itoa(revision))}, nil))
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
			removes = append(removes, graphhistory.Remove{Scope: pod.Scope, Name: pod.Name, Incarnation: "", EventTime: ""})
			replacement := benchUpsert(pod.Scope, podName(next), "1")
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
			touched := benchUpsert(pod.Scope, pod.Name, strconv.Itoa(round+2))
			touched.Edges, touched.EdgeOrigins = pod.Edges, pod.EdgeOrigins
			changed = append(changed, touched)
		}
		require.NoError(tb, e.ref.Update(e.population("pods"), changed, nil))
	}
	e.windowEnd = e.ref.Clock()
	e.weekAgo = graphhistory.InstantFromMicros(micros64(tb, e.windowEnd) - 7*24*time.Hour.Microseconds())
}

// runs records benchRuns runs of actions that are linked to benchTargets resources.
func (e *estate) runs(tb testing.TB) { e.recordRuns(tb, 0, benchRuns) }

// recordRuns records count runs of actions, one second apart, that are linked to the benchTargets resources in turn. They are named from the number first.
func (e *estate) recordRuns(tb testing.TB, first, count int) {
	tb.Helper()
	digest := strings.Repeat("a", 2*32)
	for i := first; i < first+count; i++ {
		e.ref.Advance(time.Second)
		stamp := e.ref.Clock()
		target := e.ref0("nodes", "", "node-"+fmt.Sprintf("%02d", i%benchTargets))
		run := graphhistory.ActionRun{
			Environment: e.env, RunID: "run-" + fmt.Sprintf("%05d", i), PluginID: "kubernetes", ActionID: "drain", DescriptorDigest: digest,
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

// both measures the same read from the seam and through the hub, as the two leaves of one row.
func both(b *testing.B, seam, hub func()) {
	b.Helper()
	b.Run("seam", func(b *testing.B) { measure(b, seam) })
	b.Run("hub", func(b *testing.B) { measure(b, hub) })
}

// BenchmarkGraphRead reads the dataset: a page of the history of a resource, the neighbourhood of the busiest node now and as of a week ago, a find of a type of
// 9,600 resources, a page of the changes of a day, a statement and a page of the action runs of a resource. Each leaf has the leaves seam and hub.
func BenchmarkGraphRead(b *testing.B) {
	e := newEstate(b)
	b.Run("Info", func(b *testing.B) {
		b.Run("seam", func(b *testing.B) {
			measure(b, func() {
				if _, err := e.ref.Info(context.Background()); err != nil {
					b.Fatal(err)
				}
			})
		})
	})
	b.Run("History", e.benchHistory)
	b.Run("Neighbourhood", e.benchNeighbourhood)
	b.Run("Find", e.benchFind)
	b.Run("FindBy", e.benchFindBy)
	b.Run("Path", e.benchPath)
	b.Run("Explain", e.benchExplain)
	b.Run("Diff", e.benchDiff)
	b.Run("Changes", e.benchChanges)
	b.Run("Statement", e.benchStatement)
	b.Run("ActionRuns", e.benchActionRuns)
	b.Run("ChangesWindow", e.benchChangesWindow)
	b.Run("ActionRunsOfPopulations", e.benchRunsOfPopulations)
	b.Run("Wide", e.benchWide)
	b.Run("Connections", e.benchConnections)
	// These record more of the dataset (facts, versions and types), so they come last.
	b.Run("Linked", e.benchLinkedRead)
	b.Run("Dependents", e.benchDependents)
	b.Run("NeighbourhoodFacts", e.benchNeighbourhoodFacts)
	b.Run("HistoryProjection", e.benchHistoryProjection)
	b.Run("FindCount", e.benchFindCount)
}

// benchConnections reads the neighbourhood of the busiest node through one connection and through four: the connection of the dataset, and three that observe the five types of
// three other environments, each holding a few resources of every type. The read of four is rooted in the first, as a window's would be, and the others are in its reach: it reads
// the component of the root and nothing of the others. The budget is that four connections cost at most 1.5 times one.
func (e *estate) benchConnections(b *testing.B) {
	types := []string{"nodes", "deployments", "replicasets", "pods", "configmaps"}
	connections := []accesstest.Connection{accesstest.Observing("kubernetes", "c1", e.env, types...)}
	for i := 2; i <= 4; i++ {
		environment, err := e.ref.EnsureEnvironment(context.Background(), graphhistory.EnvironmentSpec{
			Fingerprints: []graphhistory.Fingerprint{{Scheme: "bench.target", Value: "estate-" + strconv.Itoa(i), Strong: true, Exclusive: false}}, DisplayName: "estate-" + strconv.Itoa(i),
		})
		require.NoError(b, err)
		for _, typ := range types {
			e.listing(b, graphhistory.Population{Environment: environment, Type: typ, Scope: ""}, []graphhistory.Upsert{benchUpsert("", typ+"-0", "1"), benchUpsert("", typ+"-1", "1")})
		}
		connections = append(connections, accesstest.Observing("kubernetes", "c"+strconv.Itoa(i), environment, types...))
	}
	info, err := e.ref.Info(context.Background())
	require.NoError(b, err)
	gate := &scriptedGate{}
	hub, _ := New(Config{
		Reader: fixedInfo{Reader: e.ref, info: info}, Policy: access.New(accesstest.NewSources(connections...)), Admit: func(context.Context, string, access.Location) error { return nil },
		Gate: gate, Depth: func() int { return 2 }, Report: &recordedFailures{},
	})
	request := NeighbourhoodRequest{Target: e.resource(e.node, ""), At: "", Up: 2, Down: 2, Relationships: nil, MaxNodes: 0}
	read := func(b *testing.B, opts ...Option) {
		result, readErr := hub.Neighbourhood(e.ctx, e.principal, request, opts...)
		if readErr != nil || len(result.Nodes) < 2 || len(result.Coverage.Skipped) != 0 {
			b.Fatalf("the neighbourhood of the busiest node holds %d nodes and skips %d connections: %v", len(result.Nodes), len(result.Coverage.Skipped), readErr)
		}
	}
	others := WithTargets(alsoTarget("c2", ""), alsoTarget("c3", ""), alsoTarget("c4", ""))
	b.Run("Neighbourhood/now/depth=2/connections=1", func(b *testing.B) { measure(b, func() { read(b) }) })
	b.Run("Neighbourhood/now/depth=2/connections=4", func(b *testing.B) { measure(b, func() { read(b, others) }) })
}

// widened is the estate as read by a caller whose reach holds width populations: the ones of the dataset, behind a type that holds nothing for each of the others, as the types of a
// connection that observes a great many of them are listed. The seam reads the same resources for it, and the hub names the same ones; what differs is how many populations each is told of.
func (e *estate) widened(tb testing.TB, width int) *estate {
	tb.Helper()
	wide := *e
	wide.allow = make([]graphhistory.Population, 0, width)
	for i := 0; len(wide.allow) < width-len(e.allow); i++ {
		wide.allow = append(wide.allow, graphhistory.Population{Environment: e.env, Type: fmt.Sprintf("kind-%04d", i), Scope: ""})
	}
	wide.allow = append(wide.allow, e.allow...)
	info, err := e.ref.Info(context.Background())
	require.NoError(tb, err)
	f := &fixture{env: e.env, allow: wide.allow, gate: &scriptedGate{}, reporter: &recordedFailures{}, denied: map[string]bool{}}
	wide.hub, _ = New(Config{
		Reader: fixedInfo{Reader: e.ref, info: info}, Policy: e.policyOf(f), Admit: func(context.Context, string, access.Location) error { return nil }, Gate: f.gate, Depth: func() int { return 2 }, Report: f.reporter,
		WholePopulation: everyMember,
	})
	return &wide
}

// benchWide reads the dataset as a caller with the widest reach reads it: one with graphhistory.MaxAllow populations, the width the plan gives a reach. It reads the neighbourhood of the
// busiest node, a find of the pods and the statement of the relationships, which name a resource, or a reference, for every one of a few hundred answers.
func (e *estate) benchWide(b *testing.B) {
	wide := e.widened(b, graphhistory.MaxAllow)
	b.Run("Neighbourhood", func(b *testing.B) { wide.hood(b, "now/depth=2", "", 2, 2) })
	b.Run("Find", func(b *testing.B) { wide.find(b, "live", false) })
	b.Run("Statement", func(b *testing.B) {
		wide.statement(b, "relationships", benchRelationships)
	})
}

func (e *estate) benchHistory(b *testing.B) {
	for _, limit := range []int{graphhistory.DefaultHistoryVersions, graphhistory.MaxHistoryVersions} {
		b.Run("page="+strconv.Itoa(limit), func(b *testing.B) {
			both(b, func() {
				page, err := e.ref.History(context.Background(), graphhistory.HistoryQuery{Node: e.hot, From: "", To: "", Limit: limit, Cursor: "", Allow: e.allow})
				if err != nil || len(page.Versions) != limit {
					b.Fatalf("a page of %d versions holds %d: %v", limit, len(page.Versions), err)
				}
			}, func() {
				page, err := e.hub.History(e.ctx, e.principal, HistoryRequest{Target: e.resource(e.hot, ""), From: "", To: "", Limit: limit, Cursor: ""})
				if err != nil || len(page.Versions) != limit {
					b.Fatalf("a page of %d versions holds %d: %v", limit, len(page.Versions), err)
				}
			})
		})
	}
}

func (e *estate) benchNeighbourhood(b *testing.B) {
	e.hood(b, "now/depth=1", "", 1, 1)
	e.hood(b, "now/depth=2", "", 2, 2)
	e.hood(b, "at-7d/depth=2", e.weekAgo, 2, 2)
}

// hood reads the neighbourhood of the busiest node as of an instant, from the seam and through the hub.
func (e *estate) hood(b *testing.B, name string, at graphhistory.Instant, up, down int) {
	b.Run(name, func(b *testing.B) {
		both(b, func() {
			result, err := e.ref.Neighbourhood(context.Background(), graphhistory.NeighbourhoodQuery{
				Root: e.node, At: at, Up: up, Down: down, Relationships: nil, MaxNodes: 0, Allow: e.allow,
			})
			if err != nil || len(result.Nodes) < 2 {
				b.Fatalf("the neighbourhood of the busiest node holds %d nodes: %v", len(result.Nodes), err)
			}
		}, func() {
			result, err := e.hub.Neighbourhood(e.ctx, e.principal, NeighbourhoodRequest{Target: e.resource(e.node, ""), At: Instant(at), Up: up, Down: down, Relationships: nil, MaxNodes: 0})
			if err != nil || len(result.Nodes) < 2 {
				b.Fatalf("the neighbourhood of the busiest node holds %d nodes: %v", len(result.Nodes), err)
			}
		})
	})
}

func (e *estate) benchFind(b *testing.B) {
	e.find(b, "live", false)
	e.find(b, "with-removed", true)
}

// find reads the first page of the pods whose name begins with pod-0, from the seam and through the hub.
func (e *estate) find(b *testing.B, name string, removed bool) {
	b.Run(name, func(b *testing.B) {
		both(b, func() {
			page, err := e.ref.Find(context.Background(), graphhistory.FindQuery{
				Environment: e.env, Type: "pods", Scope: "", Prefix: "pod-0", At: "", Limit: 0, Cursor: "", Allow: e.allow, IncludeRemoved: removed,
			})
			if err != nil || len(page.Matches) != graphhistory.DefaultFindResults || page.Next == "" {
				b.Fatalf("a find of pods holds %d matches, and more: %v", len(page.Matches), err)
			}
		}, func() {
			page, err := e.hub.Find(e.ctx, e.principal, FindRequest{Target: e.connection(), Type: "pods", Scope: nil, Prefix: "pod-0", At: "", Limit: 0, Cursor: "", IncludeRemoved: removed})
			if err != nil || len(page.Matches) != graphhistory.DefaultFindResults || page.Next == "" {
				b.Fatalf("a find of pods holds %d matches, and more: %v", len(page.Matches), err)
			}
		})
	})
}

func (e *estate) benchChanges(b *testing.B) {
	from := graphhistory.InstantFromMicros(micros64(b, e.windowEnd) - 24*time.Hour.Microseconds())
	seam := func(cursor string) graphhistory.ChangesResult {
		result, err := e.ref.Changes(context.Background(), graphhistory.ChangesQuery{
			Root: e.node, Up: 2, Down: 0, Relationships: nil, From: from, To: e.windowEnd, Limit: 0, Cursor: cursor, Allow: e.allow,
		})
		require.NoError(b, err)
		return result
	}
	hub := func(cursor string) Changes {
		result, err := e.hub.Changes(e.ctx, e.principal, ChangesRequest{
			Target: e.resource(e.node, ""), Up: 2, Down: 0, Relationships: nil, From: Instant(from), To: Instant(e.windowEnd), Limit: 0, Cursor: cursor,
		})
		require.NoError(b, err)
		return result
	}
	seamNext, hubNext := seam("").Next, hub("").Next
	require.NotEmpty(b, seamNext, "the changes of a day of the busiest node hold more than a page")
	require.NotEmpty(b, hubNext)
	for range 4 {
		seamNext, hubNext = seam(seamNext).Next, hub(hubNext).Next
	}
	require.NotEmpty(b, seamNext)
	require.NotEmpty(b, hubNext)
	b.Run("first-page", func(b *testing.B) { both(b, func() { seam("") }, func() { hub("") }) })
	b.Run("next-page", func(b *testing.B) { both(b, func() { seam(seamNext) }, func() { hub(hubNext) }) })
}

// The statements of the benchmarks: the names of the pods, which starts from every one of them and so searches for its start, and the relationships of the replica sets, which has one
// more round.
const (
	benchNames         = "MATCH (p:pods) RETURN p.name ORDER BY p.name"
	benchRelationships = "MATCH (s:replicasets)-[r]->(d) RETURN s.name, r, d.name ORDER BY s.name"
)

func (e *estate) benchStatement(b *testing.B) {
	e.statement(b, "names", benchNames)
	e.statement(b, "relationships", benchRelationships)
	e.explainStatement(b, "explain/names", benchNames)
	e.explainStatement(b, "explain/relationships", benchRelationships)
	e.guestStatement(b)
}

// statement runs a statement of the dataset as the person does, from the seam and through the hub. The hub asks for the plan of a statement before it runs it, so the seam leaf makes both reads
// of the history that the hub makes, and the difference of the two leaves is what the hub adds to them.
func (e *estate) statement(b *testing.B, name, text string) {
	b.Run(name, func(b *testing.B) {
		both(b, func() {
			for _, explain := range []bool{true, false} {
				result, err := e.ref.Statement(context.Background(), graphhistory.StatementQuery{Text: text, Params: nil, At: "", Links: false, Explain: explain, MaxRows: 0, Allow: e.allow})
				if err != nil || len(result.Envelope) == 0 {
					b.Fatalf("a statement answered %d bytes: %v", len(result.Envelope), err)
				}
			}
		}, func() {
			result, err := e.hub.Statement(e.personCtx, e.person, StatementRequest{Target: e.connection(), Text: text, Params: nil, At: "", Explain: false, MaxRows: 0})
			if err != nil || len(result.Envelope) == 0 {
				b.Fatalf("a statement answered %d bytes: %v", len(result.Envelope), err)
			}
		})
	})
}

// explainStatement asks for the plan of a statement of the dataset, from the seam and through the hub, which answers with the plan, its cost and the budget of its caller.
func (e *estate) explainStatement(b *testing.B, name, text string) {
	b.Run(name, func(b *testing.B) {
		both(b, func() {
			result, err := e.ref.Statement(context.Background(), graphhistory.StatementQuery{Text: text, Params: nil, At: "", Links: false, Explain: true, MaxRows: 0, Allow: e.allow})
			if err != nil || len(result.Envelope) == 0 {
				b.Fatalf("the plan of a statement answered %d bytes: %v", len(result.Envelope), err)
			}
		}, func() {
			result, err := e.hub.Statement(e.personCtx, e.person, StatementRequest{Target: e.connection(), Text: text, Params: nil, At: "", Explain: true, MaxRows: 0})
			if err != nil || len(result.Envelope) == 0 || result.Cost.Rounds == 0 {
				b.Fatalf("the plan of a statement answered %d bytes and a cost of %d rounds: %v", len(result.Envelope), result.Cost.Rounds, err)
			}
		})
	})
}

// guestStatement runs a statement that fits the budget of a guest, as a caller that is not the person's own window runs it: it names the pod it starts from, so that its plan has one anchor,
// and asks for no more rows than the budget allows.
func (e *estate) guestStatement(b *testing.B) {
	pod := e.ref0("pods", scopeOfNamespace(0), podName(0))
	text := "MATCH (p:pods {scope: '" + pod.Scope + "', name: '" + pod.Name + "'})-[r]->(d) RETURN p.name, r, d.name ORDER BY d.name"
	b.Run("guest", func(b *testing.B) {
		both(b, func() {
			for _, explain := range []bool{true, false} {
				result, err := e.ref.Statement(context.Background(), graphhistory.StatementQuery{Text: text, Params: nil, At: "", Links: false, Explain: explain, MaxRows: GuestStatementRows, Allow: e.allow})
				if err != nil || len(result.Envelope) == 0 {
					b.Fatalf("a statement answered %d bytes: %v", len(result.Envelope), err)
				}
			}
		}, func() {
			result, err := e.hub.Statement(e.ctx, e.principal, StatementRequest{Target: e.connection(), Text: text, Params: nil, At: "", Explain: false, MaxRows: GuestStatementRows})
			if err != nil || len(result.Envelope) == 0 || result.Budget != GuestStatementBudget() {
				b.Fatalf("a statement of a guest answered %d bytes under a budget of %+v: %v", len(result.Envelope), result.Budget, err)
			}
		})
	})
}

func (e *estate) benchActionRuns(b *testing.B) {
	b.Run("page=50", func(b *testing.B) {
		both(b, func() {
			page, err := e.ref.ActionRuns(context.Background(), graphhistory.ActionRunsQuery{
				Node: e.target, Incarnation: "uid-" + e.target.Name, From: "", To: "", Limit: 0, Cursor: "", Allow: e.allow,
			})
			if err != nil || len(page.Runs) != graphhistory.DefaultActionRuns {
				b.Fatalf("a page of action runs holds %d: %v", len(page.Runs), err)
			}
		}, func() {
			page, err := e.hub.ActionRuns(e.ctx, e.principal, ActionRunsRequest{Target: e.resource(e.target, "uid-"+e.target.Name), Units: nil, From: "", To: "", Limit: 0, Cursor: "", TrimRuns: false}, DetailTrimmed)
			if err != nil || len(page.Runs) != graphhistory.DefaultActionRuns {
				b.Fatalf("a page of action runs holds %d: %v", len(page.Runs), err)
			}
		})
	})
}

package graphquery

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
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

// The fingerprints the environments of the fixture are named by. The handles the history issues for them are not these: the reference issues its own, which a test reads
// from the fixture (fixture.env and fixture.other).
const (
	handleOwn   = "ENV-HANDLE-OWN"
	handleOther = "ENV-HANDLE-OTHER"
)

//nolint:gochecknoglobals // A value computed once by the seam's own function, which the tests only read.
var namespaceDefault = graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "default"}})

// countingReader counts the reads that reach the history, so that a test can say that a call never did. The reads of the data and the asks of Info are counted apart: the hub
// asks Info of every call that reaches the history, so that a test of how many reads a call makes counts the first, and a test that says a call never reached the history at all
// counts both.
type countingReader struct {
	Reader
	mu    sync.Mutex
	reads int
	infos int
}

func (r *countingReader) count() {
	r.mu.Lock()
	r.reads++
	r.mu.Unlock()
}

// readCount is how many reads of data the history was asked for, and none of Info.
func (r *countingReader) readCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads
}

// callCount is every call that reached the history, Info included.
func (r *countingReader) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads + r.infos
}

func (r *countingReader) Info(ctx context.Context) (graphhistory.Info, error) {
	r.mu.Lock()
	r.infos++
	r.mu.Unlock()
	return r.Reader.Info(ctx)
}

func (r *countingReader) History(ctx context.Context, query graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
	r.count()
	return r.Reader.History(ctx, query)
}

func (r *countingReader) ActionRuns(ctx context.Context, query graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	r.count()
	return r.Reader.ActionRuns(ctx, query)
}

func (r *countingReader) PopulationChanges(ctx context.Context, query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
	r.count()
	return r.Reader.PopulationChanges(ctx, query)
}

func (r *countingReader) PopulationActionRuns(ctx context.Context, query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
	r.count()
	return r.Reader.PopulationActionRuns(ctx, query)
}

func (r *countingReader) Neighbourhood(ctx context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	r.count()
	return r.Reader.Neighbourhood(ctx, query)
}

func (r *countingReader) Find(ctx context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error) {
	r.count()
	return r.Reader.Find(ctx, query)
}

func (r *countingReader) Count(ctx context.Context, query graphhistory.CountQuery) (graphhistory.CountResult, error) {
	r.count()
	return r.Reader.Count(ctx, query)
}

func (r *countingReader) Tally(ctx context.Context, query graphhistory.TallyQuery) (graphhistory.TallyResult, error) {
	r.count()
	return r.Reader.Tally(ctx, query)
}

func (r *countingReader) Linked(ctx context.Context, query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
	r.count()
	return r.Reader.Linked(ctx, query)
}

func (r *countingReader) Path(ctx context.Context, query graphhistory.PathQuery) (graphhistory.PathResult, error) {
	r.count()
	return r.Reader.Path(ctx, query)
}

func (r *countingReader) Diff(ctx context.Context, query graphhistory.DiffQuery) (graphhistory.DiffResult, error) {
	r.count()
	return r.Reader.Diff(ctx, query)
}

func (r *countingReader) Changes(ctx context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	r.count()
	return r.Reader.Changes(ctx, query)
}

func (r *countingReader) Coverage(ctx context.Context, query graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
	r.count()
	return r.Reader.Coverage(ctx, query)
}

func (r *countingReader) Statement(ctx context.Context, query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	r.count()
	return r.Reader.Statement(ctx, query)
}

func (r *countingReader) Catalog(ctx context.Context, query graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
	r.count()
	return r.Reader.Catalog(ctx, query)
}

// scriptedGate is a gate a test sets.
type scriptedGate struct {
	mu       sync.Mutex
	off      bool
	disabled bool
	cleared  graphhistory.Instant
	clearing bool
	// onClearedIn runs once, at the next time the hub asks when what it reads was cleared, outside the lock of the gate: a test uses it to make something happen at a moment of a
	// call that no other call of the hub marks.
	onClearedIn func()
}

func (g *scriptedGate) Active() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.off
}

func (g *scriptedGate) Enabled(string, string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.disabled
}

func (g *scriptedGate) ClearedIn([]graphhistory.Environment) graphhistory.Instant {
	g.mu.Lock()
	hook, cleared := g.onClearedIn, g.cleared
	g.onClearedIn = nil
	g.mu.Unlock()
	if hook != nil {
		hook()
	}
	return cleared
}

func (g *scriptedGate) ClearingIn(graphhistory.Environment) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.clearing
}

func (g *scriptedGate) set(change func(*scriptedGate)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	change(g)
}

// recordedFailures is a reporter that keeps what it was told.
type recordedFailures struct {
	mu     sync.Mutex
	failed []error
	broke  []error
}

func (r *recordedFailures) Failed(_ context.Context, _ string, err error) {
	r.mu.Lock()
	r.failed = append(r.failed, err)
	r.mu.Unlock()
}

func (r *recordedFailures) Broke(_ context.Context, _ string, err error) {
	r.mu.Lock()
	r.broke = append(r.broke, err)
	r.mu.Unlock()
}

// fixture is a hub over the reference history of the kit and a connection a test scripts: one environment holds a cluster of one node, one replica set and two pods, and
// the connection c1 of the plugin kubernetes observes the populations of allow, which the caller reads through the policy: the types of the cluster and none other.
type fixture struct {
	t         *testing.T
	ref       *graphhistorytest.Reference
	env       graphhistory.Environment
	other     graphhistory.Environment
	reader    *countingReader
	gate      *scriptedGate
	reporter  *recordedFailures
	hub       *Hub
	principal invocation.Principal
	ctx       context.Context
	allow     []graphhistory.Population
	reaches   int
	admitted  []string
	denied    map[string]bool
	reachErr  error
	// outside is the type that the caller may not read, when the fixture has one.
	outside string
	// unobserved are the types of the plan of the connection that it does not observe now, which Observe says with their reasons.
	unobserved []access.Unobserved
	// stall makes the host wait for the end of the call when it is asked what the connection observes, as it does for a connection whose catalog does not answer.
	stall bool
	// began is the instant after the first listing of the cluster, before any pod changed: the instant that a difference of the fixture is read from.
	began graphhistory.Instant
}

func podRef(env graphhistory.Environment, name string) graphhistory.Ref {
	return graphhistory.Ref{Environment: env, Type: "pods", Scope: namespaceDefault, Name: name}
}

// withFacts is an upsert that records the facts of a resource: a JSON object, as its plugin declares them.
func withFacts(upsert graphhistory.Upsert, facts string) graphhistory.Upsert {
	upsert.Attributes = json.RawMessage(facts)
	return upsert
}

func upsertOf(scope, name, revision, incarnation string, edges ...graphhistory.Edge) graphhistory.Upsert {
	return graphhistory.Upsert{
		Scope: scope, Name: name, Incarnation: incarnation, Labels: map[string]string{"rev": revision}, WithheldLabels: nil, Attributes: nil, SourceRevision: "",
		EventTime: "", Edges: edges, EdgeOrigins: []string{"test"},
	}
}

func edgeOf(target graphhistory.Ref, relationship string, sense graphhistory.Sense) graphhistory.Edge {
	return graphhistory.Edge{Relationship: relationship, Sense: sense, Label: "", Target: target, Origin: "test"}
}

func listing(t *testing.T, ref *graphhistorytest.Reference, population graphhistory.Population, upserts ...graphhistory.Upsert) {
	t.Helper()
	require.NoError(t, ref.BeginSnapshot(population))
	require.NoError(t, ref.SnapshotPart(population, upserts))
	require.NoError(t, ref.EndSnapshot(population, true))
}

func authenticatedWindow(t testing.TB) (*accesstest.Windows, *invocation.Scope, context.Context) {
	t.Helper()
	windows := accesstest.NewWindows()
	ctx := windows.Authenticate(t.Context())
	_, scope, err := windows.AdmitCaller(ctx)
	require.NoError(t, err)
	return windows, scope, ctx
}

// newFixture records the cluster and, when outside is set, a type of the same environment that the caller may not read, which the pods hold a relationship to and
// which has history, changes and runs of its own, recorded after everything the caller may read.
func newFixture(t *testing.T, withOutside bool) *fixture {
	t.Helper()
	ctx := context.Background()
	ref := graphhistorytest.NewReference()
	t.Cleanup(func() { require.NoError(t, ref.Close(ctx)) })
	env, err := ref.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: handleOwn, Strong: true, Exclusive: false}}, DisplayName: "own"})
	require.NoError(t, err)
	other, err := ref.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: handleOther, Strong: true, Exclusive: false}}, DisplayName: "other"})
	require.NoError(t, err)
	f := &fixture{t: t, ref: ref, env: env, other: other, gate: &scriptedGate{}, reporter: &recordedFailures{}, denied: map[string]bool{}}
	windows, scope, transport := authenticatedWindow(t)
	f.principal = scope.Principal()
	f.ctx, err = invocation.NewBoundary(nil).Admit(scope.Context(transport), OperationActionRuns, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(t, err)
	population := func(typ string) graphhistory.Population {
		return graphhistory.Population{Environment: env, Type: typ, Scope: ""}
	}
	f.allow = []graphhistory.Population{population("nodes"), population("replicasets"), population("pods")}
	node, set := graphhistory.Ref{Environment: env, Type: "nodes", Scope: "", Name: "node-1"}, graphhistory.Ref{Environment: env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"}
	listing(t, ref, population("nodes"), withFacts(upsertOf("", "node-1", "1", ""), `{"ready":true,"zone":"a"}`))
	listing(t, ref, population("replicasets"), withFacts(upsertOf(namespaceDefault, "rs-1", "1", ""), `{"replicas":2}`))
	// Keep the visible population's frames at identical instants in both worlds. Only the hidden population advances later.
	second := upsertOf(namespaceDefault, "web-1", "1", "uid-web-1", edgeOf(set, "owns", graphhistory.SenseInverse), edgeOf(node, "runs_on", graphhistory.SenseForward))
	if withOutside {
		secret := graphhistory.Ref{Environment: env, Type: "secrets", Scope: namespaceDefault, Name: "token"}
		second.Edges = append(second.Edges, edgeOf(secret, "mounts", graphhistory.SenseForward))
	}
	listing(t, ref, population("pods"),
		upsertOf(namespaceDefault, "web-0", "1", "uid-web-0", edgeOf(set, "owns", graphhistory.SenseInverse), edgeOf(node, "runs_on", graphhistory.SenseForward)),
		second,
	)
	for revision := 2; revision <= 4; revision++ {
		ref.Advance(time.Second)
		require.NoError(t, ref.Update(population("pods"), []graphhistory.Upsert{upsertOf(namespaceDefault, "web-0", string(rune('0'+revision)), "uid-web-0", edgeOf(set, "owns", graphhistory.SenseInverse), edgeOf(node, "runs_on", graphhistory.SenseForward))}, nil))
	}
	// The first pod began at the first listing, before any change of it: a difference of the fixture is read from there. Reading the history does not move its clock.
	first, err := ref.History(ctx, graphhistory.HistoryQuery{Node: podRef(env, "web-0"), Limit: graphhistory.MaxHistoryVersions, Allow: f.allow})
	require.NoError(t, err)
	f.began = first.Versions[len(first.Versions)-1].From
	ref.Advance(time.Second)
	stamp := ref.Clock()
	digest := strings.Repeat("a", 64)
	require.NoError(t, ref.RecordActionRun(ctx, graphhistory.ActionRun{
		Environment: env, RunID: "run-1", PluginID: "kubernetes", ActionID: "restart", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "agent", SessionLabel: "a1b2c3d4",
		Outcome: "succeeded", Started: stamp, Finished: stamp, Links: []graphhistory.ActionLink{{Node: podRef(env, "web-0"), Incarnation: "uid-web-0", Role: graphhistory.ActionRoleTarget, Disposition: ""}},
	}))
	if withOutside {
		f.outside = "secrets"
		f.recordOutside(t)
	}
	// The other environment holds a listing too, as one the history lists among its environments does: the hub knows the handles of the environments the history says it holds,
	// and the tests look for them in everything a window is sent. It is recorded last, so that nothing the caller reads is moved by it.
	ref.Advance(time.Second)
	listing(t, ref, graphhistory.Population{Environment: other, Type: "nodes", Scope: ""}, upsertOf("", "node-9", "1", ""))
	f.reader = &countingReader{Reader: ref}
	policy := access.New(f, access.WithWindows(windows), access.WithHostWindows(stateHostWindow{native: f.principal}))
	f.hub, _ = New(Config{Reader: f.reader, Policy: policy, Admit: f.admit, WholePopulation: f.wholePopulation, Gate: f.gate, Depth: func() int { return 2 }, Report: f.reporter})
	return f
}

// newAgentFixture is newFixture for an agent: the hub reads for the session of an agent that the policy for agents lets read the connection of the fixture, through the same populations and the
// same history, and every read is made as a call of that session.
func newAgentFixture(t *testing.T, withOutside bool) *fixture {
	t.Helper()
	f := newFixture(t, withOutside)
	scope := invocation.ForAgent("session-1")
	f.principal = scope.Principal()
	admitAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	var err error
	f.ctx, err = invocation.NewBoundary(admitAll).Admit(scope.Context(context.Background()), OperationActionRuns, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(t, err)
	policy := access.New(f, access.WithAgents(accesstest.NewAgents("session-1", access.Key{Plugin: "kubernetes", Connection: "c1"})))
	f.hub, _ = New(Config{Reader: f.reader, Policy: policy, Admit: f.admit, WholePopulation: f.wholePopulation, Gate: f.gate, Depth: func() int { return 2 }, Report: f.reporter})
	return f
}

// recordOutside records the population of the secret that the second pod mounts. The secret holds a relationship of its own, into the first pod: a holder that the caller may not read, of a
// resource that it may.
func (f *fixture) recordOutside(t *testing.T) {
	t.Helper()
	population := graphhistory.Population{Environment: f.env, Type: "secrets", Scope: ""}
	secret := graphhistory.Ref{Environment: f.env, Type: "secrets", Scope: namespaceDefault, Name: "token"}
	f.ref.Advance(time.Second)
	listing(t, f.ref, population, upsertOf(namespaceDefault, "token", "1", "uid-token", edgeOf(podRef(f.env, "web-0"), "protects", graphhistory.SenseForward)))
	// A run of an action touched the secret and nothing the caller may read: no read of runs tells of it.
	f.ref.Advance(time.Second)
	stamp, digest := f.ref.Clock(), strings.Repeat("a", 64)
	require.NoError(t, f.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
		Environment: f.env, RunID: "run-secret", PluginID: "kubernetes", ActionID: "rotate", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "person", Outcome: "succeeded",
		Started: stamp, Finished: stamp, Links: []graphhistory.ActionLink{{Node: secret, Incarnation: "uid-token", Role: graphhistory.ActionRoleTarget, Disposition: ""}},
	}))
}

// Connected says that the host has the connection of the fixture open: the one connection there is.
func (f *fixture) Connected() []access.Key {
	return []access.Key{{Plugin: "kubernetes", Connection: "c1"}}
}

// Observe says what the connection of the fixture observes: the types of the populations of allow, each in the environment of its population and in the scopes the
// populations list, and every time it is asked, the count of f.reaches is one more. A test that sets reachErr makes the connection fail to say.
func (f *fixture) Observe(ctx context.Context, plugin, connection string) (access.Observation, error) {
	f.reaches++
	if f.stall {
		<-ctx.Done()
		return access.Observation{}, ctx.Err()
	}
	if f.reachErr != nil {
		return access.Observation{}, f.reachErr
	}
	if plugin != "kubernetes" || connection != "c1" {
		return access.Observation{}, access.ErrNotConnected
	}
	// Group on every observation, preserving first appearance and scope order.
	// A linear search per population charged the wide benchmarks for a quadratic
	// fixture operation that the host's already grouped source does not perform.
	var types []access.Observed
	byType := make(map[string]int)
	for _, population := range f.allow {
		i, exists := byType[population.Type]
		if !exists {
			i = len(types)
			byType[population.Type] = i
			types = append(types, access.Observed{Type: population.Type, Authority: "authority:c1", Environment: population.Environment})
		}
		types[i].Scopes = append(types[i].Scopes, population.Scope)
	}
	return access.Observation{Provider: "kubernetes", Types: types, Unobserved: f.unobserved}, nil
}

// reachOfTypes is what a window reads of the connection c1 of the plugin kubernetes, which observes the types in the environment, each in every scope.
func reachOfTypes(environment graphhistory.Environment, types ...string) access.Reach {
	observed := make([]access.Observed, len(types))
	for i, typ := range types {
		observed[i] = access.Observed{Type: typ, Authority: "authority:c1", Environment: environment, Scopes: []string{""}}
	}
	sources := accesstest.NewSources(accesstest.Connection{Key: access.Key{Plugin: "kubernetes", Connection: "c1"}, Provider: "kubernetes", Observed: observed, Unobserved: nil})
	reach, err := access.New(sources).Reach(context.Background(), invocation.NewScope(invocation.KindWindow).Principal(), nil)
	if err != nil {
		panic(err) // A window is a kind that has a rule: it is never refused.
	}
	return reach
}

func (f *fixture) wholePopulation(context.Context, string, access.Location) bool {
	return len(f.denied) == 0
}

func everyMember(context.Context, string, access.Location) bool { return true }

func (f *fixture) admit(_ context.Context, _ string, location access.Location) error {
	f.admitted = append(f.admitted, location.Reference.Address.ID)
	if f.denied[location.Reference.Address.ID] {
		return resourcev2.NewError("FORBIDDEN", "denied")
	}
	return nil
}

func (f *fixture) pod(name string) Target {
	address := resourcev2.ResourceAddress{Provider: "kubernetes", Authority: "authority:c1", Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}, ID: name}
	uid := "uid-" + name
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &resourcev2.ResourceReference{Address: address, Incarnation: &uid}}
}

// linkedRoots are the roots of the linked read that the golden file of the fixture is: a replica set, the node, a pod and a pod that holds a relationship the caller may not read when
// the fixture records one, a pod that was never recorded, and a secret, which the caller may not read.
func (f *fixture) linkedRoots() []resourcev2.ResourceReference {
	return []resourcev2.ResourceReference{
		*f.set().Reference, *f.node().Reference, *f.pod("web-0").Reference, *f.pod("web-1").Reference, *f.pod("ghost").Reference, *f.secret("token").Reference,
	}
}

func (f *fixture) connection() Target {
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}
}

// Reuse the caller in multi-read fixtures, not a grant for another operation.
func agentRead(ctx context.Context, t *testing.T, operation string) context.Context {
	t.Helper()
	request, _ := invocation.FromContext(ctx)
	if request.Principal().Kind() != invocation.KindAgent || request.Operation() == operation {
		return ctx
	}
	allow := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	admitted, err := invocation.NewBoundary(allow).Admit(ctx, operation, request.Target())
	require.NoError(t, err)
	return admitted
}

// answers reads everything the hub answers for the connection and the first pod, as the JSON a window would be sent, so that two worlds can be compared and a
// test can look for what must never be there.
func (f *fixture) answers() map[string]string {
	f.t.Helper()
	answers := make(map[string]string)
	put := func(name string, value any, err error) {
		f.t.Helper()
		require.NoError(f.t, err, name)
		encoded, marshalErr := json.Marshal(value)
		require.NoError(f.t, marshalErr, name)
		answers[name] = string(encoded)
	}
	p := f.principal
	ctx := func(op string) context.Context { return agentRead(f.ctx, f.t, op) }
	info, err := f.hub.Info(ctx(OperationInfo), p, InfoRequest{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}})
	put("info", info, err)
	history, err := f.hub.History(ctx(OperationHistory), p, HistoryRequest{Target: f.pod("web-0")})
	put("history", history, err)
	runs, err := f.hub.ActionRuns(ctx(OperationActionRuns), p, ActionRunsRequest{Target: f.pod("web-0")}, DetailFull)
	put("actionRuns", runs, err)
	hood, err := f.hub.Neighbourhood(ctx(OperationNeighbourhood), p, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})
	put("neighbourhood", hood, err)
	found, err := f.hub.Find(ctx(OperationFind), p, FindRequest{Target: f.connection(), Type: "pods", IncludeRemoved: true})
	put("find", found, err)
	// The runs are told whole to the person's own window, so that the answer is the same on every run: the name a trimmed run gets is a digest with a key that is random for the hub.
	changes, err := f.hub.Changes(ctx(OperationChanges), p, ChangesRequest{Target: f.pod("web-0"), Up: 1, Down: 1, Runs: true}, WithDetail(DetailFull))
	put("changes", changes, err)
	path, err := f.hub.Path(ctx(OperationPath), p, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Hops: 2})
	put("path", path, err)
	explanation, err := f.hub.Explain(ctx(OperationExplain), p, ExplainRequest{From: f.pod("web-0"), To: f.pod("web-1"), Hops: 2})
	put("explain", explanation, err)
	unexplained, err := f.hub.Explain(ctx(OperationExplain), p, ExplainRequest{From: f.pod("web-0"), To: f.secret("token")})
	if p.Kind() == invocation.KindPlugin {
		require.Equal(f.t, "UNAVAILABLE", codeOf(err))
		put("explainOutOfReach", messageOf(f.t, err), nil)
	} else {
		put("explainOutOfReach", unexplained, err)
	}
	diff, err := f.hub.Diff(ctx(OperationDiff), p, DiffRequest{Target: f.pod("web-0"), Up: 1, Down: 1, From: Instant(f.began), Runs: true}, WithDetail(DetailFull))
	put("diff", diff, err)
	filtered, err := f.hub.Find(ctx(OperationFind), p, FindRequest{Target: f.connection(), Labels: map[string]string{"rev": "1"}})
	put("findFiltered", filtered, err)
	named, err := f.hub.Find(ctx(OperationFind), p, FindRequest{Target: f.connection(), Name: "web-1"})
	put("findNamed", named, err)
	populationChanges, err := f.hub.Changes(ctx(OperationChanges), p, ChangesRequest{Connections: []WatchConnection{{PluginID: "kubernetes", Connection: "c1", Types: nil}}, Runs: true}, WithDetail(DetailFull))
	put("changesPopulations", populationChanges, err)
	populationRuns, err := f.hub.ActionRuns(ctx(OperationActionRuns), p, ActionRunsRequest{Target: f.connection()}, DetailFull)
	put("actionRunsPopulations", populationRuns, err)
	coverage, err := f.hub.Coverage(ctx(OperationCoverage), p, CoverageRequest{Target: f.connection()})
	put("coverage", coverage, err)
	statement, err := f.hub.Statement(ctx(OperationStatement), p, StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: guestRows})
	if refusesStatements(p) {
		// These kinds of caller are refused a statement before their reach is read, in the same words whatever lies outside it.
		require.Equal(f.t, "FORBIDDEN", codeOf(err), "statement")
		put("statement", messageOf(f.t, err), nil)
	} else {
		put("statement", statement, err)
	}
	// A statement that returns its nodes, and one whose answer says it was cut and says which populations it did not read, over a history that says what it says of an answer that was.
	listed, err := f.hub.Statement(ctx(OperationStatement), p, StatementRequest{
		Target: f.connection(), Text: "MATCH (p:pods {scope: '" + namespaceDefault + "', name: 'web-0'})-[r]->(d) RETURN p, r, d ORDER BY d.name", MaxRows: guestRows,
	})
	cutOf := statementOf(f, func(document map[string]any) {
		meta := objectOf(document, "meta")
		meta["truncated"] = []any{"fan_out", "rows"}
		meta["cuts"] = []any{map[string]any{"op": "o1", "causes": []any{"rows"}, "effect": "incomplete", "note": "the words of the history"}}
		meta["limit_reached"] = true
		meta["partial"] = true
		meta["unobserved"] = []any{map[string]any{"env": string(f.env), "kind": "pods", "scope": "namespace=default"}}
		meta["unobserved_total"] = 4
	})
	f.hub.reader = &liar{Reader: f.reader, statement: func(query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
		out, cutFailure := cutOf(query)
		out.Cost = graphhistory.StatementCost{Rounds: 2, Operations: 2, Anchors: 1, Rows: guestRows}
		return out, cutFailure
	}}
	cut, cutErr := f.hub.Statement(ctx(OperationStatement), p, StatementRequest{Target: f.connection(), Text: podStatement(), MaxRows: guestRows})
	f.hub.reader = f.reader
	if refusesStatements(p) {
		require.Equal(f.t, "FORBIDDEN", codeOf(err), "statementNodes")
		put("statementNodes", messageOf(f.t, err), nil)
		put("statementCut", messageOf(f.t, cutErr), nil)
	} else {
		put("statementNodes", listed, err)
		put("statementCut", cut, cutErr)
	}
	catalog, err := f.hub.Catalog(ctx(OperationCatalog), p, CatalogRequest{Target: f.connection()})
	put("catalog", catalog, err)
	if p.Kind() == invocation.KindHost || p.Kind() == invocation.KindWindow || p.Kind() == invocation.KindAgent {
		linked, linkedErr := f.hub.Linked(ctx(OperationLinked), p, LinkedRequest{Target: f.connection(), Roots: f.linkedRoots(), Types: []string{"nodes", "pods", "replicasets", "secrets"}, Attributes: []string{"ready", "replicas"}})
		put("linked", linked, linkedErr)
	}
	if p.Kind() == invocation.KindHost || p.Kind() == invocation.KindWindow {
		dependents, depsErr := f.hub.Dependents(ctx(OperationDependents), p, DependentsRequest{Target: f.node()})
		put("dependents", dependents, depsErr)
	}
	counted, err := f.hub.Find(ctx(OperationFind), p, FindRequest{Target: f.connection(), Count: &FindCount{Types: []string{"pods", "nodes", "secrets"}}})
	put("findCounts", counted, err)
	counts, err := f.hub.Neighbourhood(ctx(OperationNeighbourhood), p, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1, Attributes: []string{"ready", "replicas"}, Counts: true, CountBy: "ready"})
	put("neighbourhoodCounts", counts, err)
	versions, err := f.hub.History(ctx(OperationHistory), p, HistoryRequest{Target: f.pod("web-0"), Count: true})
	put("historyCount", versions, err)
	return answers
}

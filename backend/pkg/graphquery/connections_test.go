package graphquery

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a read does when it reaches several connections: it reads what the caller may read of each, names every resource through the connection that observes it, and says in
// its coverage which connection it left out. The history is the in-memory reference of the kit, with two environments that two clusters are recorded in.

// seamAllows is a history that holds every read to what the host owes it: a read that reaches it names a list of populations, and the list is never empty and never longer
// than the history reads. It keeps the lists it was asked with.
type seamAllows struct {
	Reader
	t      *testing.T
	mu     sync.Mutex
	allows [][]graphhistory.Population
	// calls counts every call that reached the history, Info included.
	calls int
}

func (s *seamAllows) Info(ctx context.Context) (graphhistory.Info, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.Reader.Info(ctx)
}

func (s *seamAllows) seen(allow []graphhistory.Population) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	assert.NotEmpty(s.t, allow, "no read reaches the history with an empty list")
	assert.LessOrEqual(s.t, len(allow), graphhistory.MaxAllow, "and none with a list over what the history reads")
	require.NoError(s.t, graphhistory.ValidateAllow(allow))
	s.allows = append(s.allows, slices.Clone(allow))
}

func (s *seamAllows) History(ctx context.Context, q graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
	s.seen(q.Allow)
	return s.Reader.History(ctx, q)
}

func (s *seamAllows) ActionRuns(ctx context.Context, q graphhistory.ActionRunsQuery) (graphhistory.ActionRunsResult, error) {
	s.seen(q.Allow)
	return s.Reader.ActionRuns(ctx, q)
}

func (s *seamAllows) Neighbourhood(ctx context.Context, q graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	s.seen(q.Allow)
	return s.Reader.Neighbourhood(ctx, q)
}

func (s *seamAllows) Path(ctx context.Context, q graphhistory.PathQuery) (graphhistory.PathResult, error) {
	s.seen(q.Allow)
	assert.False(s.t, q.Links || q.Weak, "paths and explanations follow only stored relationships")
	return s.Reader.Path(ctx, q)
}

func (s *seamAllows) Diff(ctx context.Context, q graphhistory.DiffQuery) (graphhistory.DiffResult, error) {
	s.seen(q.Allow)
	assert.False(s.t, q.Links || q.Weak, "diffs follow only stored relationships")
	return s.Reader.Diff(ctx, q)
}

func (s *seamAllows) Find(ctx context.Context, q graphhistory.FindQuery) (graphhistory.FindResult, error) {
	s.seen(q.Allow)
	return s.Reader.Find(ctx, q)
}

func (s *seamAllows) Changes(ctx context.Context, q graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	s.seen(q.Allow)
	assert.False(s.t, q.Weak, "reading changes must not opt the caller into weak links")
	return s.Reader.Changes(ctx, q)
}

func (s *seamAllows) Coverage(ctx context.Context, q graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
	s.seen(q.Allow)
	return s.Reader.Coverage(ctx, q)
}

func (s *seamAllows) Statement(ctx context.Context, q graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	s.seen(q.Allow)
	assert.False(s.t, q.Weak, "submitting a statement must not opt the caller into weak links")
	return s.Reader.Statement(ctx, q)
}

func (s *seamAllows) Count(ctx context.Context, q graphhistory.CountQuery) (graphhistory.CountResult, error) {
	s.seen(q.Allow)
	return s.Reader.Count(ctx, q)
}

func (s *seamAllows) Tally(ctx context.Context, q graphhistory.TallyQuery) (graphhistory.TallyResult, error) {
	s.seen(q.Allow)
	return s.Reader.Tally(ctx, q)
}

func (s *seamAllows) Linked(ctx context.Context, q graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
	s.seen(q.Allow)
	return s.Reader.Linked(ctx, q)
}

func (s *seamAllows) Catalog(ctx context.Context, q graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
	s.seen(q.Allow)
	return s.Reader.Catalog(ctx, q)
}

// clusters are two clusters recorded in two environments, and the hub that reads them through the connections that observe them.
type clusters struct {
	t       *testing.T
	ref     *graphhistorytest.Reference
	seam    *seamAllows
	east    graphhistory.Environment
	west    graphhistory.Environment
	hub     *Hub
	gate    *scriptedGate
	sources []accesstest.Connection
	agents  access.AgentPolicy
	// off holds the connections the person does not record.
	off      map[string]bool
	ctx      context.Context
	caller   invocation.Principal
	callerIn invocation.ContextScope
	// windows is the transport that authenticates the window of the caller, when the caller is the person's own (see asPerson), and transport is the context of its calls.
	windows   *accesstest.Windows
	transport context.Context
}

func clusterTarget(connection string) Target {
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: connection}, Reference: nil}
}

func clusterPod(connection, name string) Target {
	address := resourcev2.ResourceAddress{Provider: "kubernetes", Authority: "authority-of-" + connection, Type: "pods", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}, ID: name}
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: connection}, Reference: &resourcev2.ResourceReference{Address: address, Incarnation: nil}}
}

func alsoTarget(connection string, typ string) invocation.Target {
	return invocation.Target{Provider: "kubernetes", Connection: connection, ResourceType: typ, Object: "", Action: "", Scope: nil}
}

// newClusters records the east cluster (a pod web-0 that runs on a node and uses a pod of the west cluster) and the west cluster (the pod it uses, and one it does not), and
// opens the connections e1 and e2 to the east cluster and w1 to the west one, as the host would. It reads as a window unless a test says another caller.
func newClusters(t *testing.T) *clusters {
	t.Helper()
	return clusterWorld(t, true)
}

// Without the west cluster there is no connection, environment, history or edge into it.
func clusterWorld(t *testing.T, west bool) *clusters {
	t.Helper()
	ctx := context.Background()
	ref := graphhistorytest.NewReference()
	t.Cleanup(func() { require.NoError(t, ref.Close(ctx)) })
	environment := func(name string) graphhistory.Environment {
		env, err := ref.EnsureEnvironment(ctx, graphhistory.EnvironmentSpec{
			Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: name, Strong: true, Exclusive: false}}, DisplayName: name,
		})
		require.NoError(t, err)
		return env
	}
	c := &clusters{t: t, ref: ref, east: environment("east"), off: map[string]bool{}, transport: ctx}
	population := func(env graphhistory.Environment, typ string) graphhistory.Population {
		return graphhistory.Population{Environment: env, Type: typ, Scope: ""}
	}
	node := graphhistory.Ref{Environment: c.east, Type: "nodes", Scope: "", Name: "node-1"}
	edges := []graphhistory.Edge{edgeOf(node, "runs_on", graphhistory.SenseForward)}
	c.sources = []accesstest.Connection{
		accesstest.Observing("kubernetes", "e1", c.east, "nodes", "pods"),
		accesstest.Observing("kubernetes", "e2", c.east, "nodes", "pods"),
	}
	if west {
		c.west = environment("west")
		edges = append(edges, edgeOf(podRef(c.west, "db-0"), "uses", graphhistory.SenseForward))
		c.sources = append(c.sources, accesstest.Observing("kubernetes", "w1", c.west, "pods"))
	}
	listing(t, ref, population(c.east, "nodes"), upsertOf("", "node-1", "1", ""))
	ref.Advance(time.Second)
	listing(t, ref, population(c.east, "pods"), upsertOf(namespaceDefault, "web-0", "1", "uid-web-0", edges...))
	ref.Advance(time.Second)
	if west {
		listing(t, ref, population(c.west, "pods"), upsertOf(namespaceDefault, "db-0", "1", "uid-db-0"), upsertOf(namespaceDefault, "other-1", "1", "uid-other-1"))
	}
	ref.Advance(time.Second)
	scope := invocation.NewScope(invocation.KindWindow)
	c.callerIn, c.caller = scope, scope.Principal()
	return c
}

// open builds the hub over the connections of the clusters, and admits a call of the caller.
func (c *clusters) open() *clusters {
	c.t.Helper()
	options := []access.Option{access.WithRecording(func(_, connection string) bool { return !c.off[connection] })}
	if c.agents != nil {
		options = append(options, access.WithAgents(c.agents))
	}
	if c.windows != nil {
		options = append(options, access.WithWindows(c.windows), access.WithHostWindows(stateHostWindow{native: c.caller}))
	}
	c.seam = &seamAllows{Reader: c.ref, t: c.t}
	c.gate = &scriptedGate{}
	var upkeep *Upkeep
	c.hub, upkeep = New(Config{
		Reader: c.seam, Policy: access.New(accesstest.NewSources(c.sources...), options...), Admit: func(context.Context, string, access.Location) error { return nil },
		WholePopulation: everyMember,
		Gate:            c.gate, Depth: func() int { return 2 }, Report: &recordedFailures{},
	})
	c.t.Cleanup(upkeep.Close)
	var err error
	admitAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	c.ctx, err = invocation.NewBoundary(admitAll).Admit(c.callerIn.Context(c.transport), OperationFind, invocation.Target{Provider: "kubernetes", Connection: "e1"})
	require.NoError(c.t, err)
	return c
}

func TestStatementUnobservedPopulationsKeepTheirScopeOwner(t *testing.T) {
	c := clusterWorld(t, false)
	for i, scope := range []string{"namespace=a", "namespace=b"} {
		c.sources[i].Observed = []access.Observed{{Type: "pods", Authority: "authority-of-" + c.sources[i].Key.Connection, Environment: c.east, Scopes: []string{scope}}}
	}
	c.open()
	answer := scriptedStatementOf("[]", 0)
	answer.Envelope = seamEnvelope(`"meta":{"unobserved":[{"env":"` + string(c.east) + `","kind":"pods","scope":"namespace=a"},{"env":"` + string(c.east) + `","kind":"pods","scope":"namespace=b"}]}`)
	c.seam.Reader = scriptedAnswer{Reader: c.ref, result: answer, environments: []graphhistory.Environment{c.east}}

	got, err := c.hub.Statement(c.ctx, c.caller, StatementRequest{Target: clusterTarget("e1"), Text: "MATCH (p:pods) RETURN p.name"}, WithTargets(alsoTarget("e2", "pods")))
	require.NoError(t, err)
	envelope, err := ReadEnvelope(got.Envelope)
	require.NoError(t, err)
	assert.Equal(t, []Population{
		{Connection: "e1", Type: "pods", Scope: "namespace=a"},
		{Connection: "e2", Type: "pods", Scope: "namespace=b"},
	}, envelope.Meta.Unobserved)
}

func connectionsOf(matches []Match) map[string]string {
	named := make(map[string]string, len(matches))
	for _, match := range matches {
		named[match.Resource.Reference.Address.ID] = match.Resource.Route.Connection
	}
	return named
}

// Two connections that are both targets are one read: a find returns the resources of both clusters, each named through its own connection, a neighbourhood reads the
// component of its root and no other resource of either cluster, and the changes of a window hold the resources of both and the relationship that joins them.
func TestTwoConnectionsThatAreBothTargetsAreReadTogether(t *testing.T) {
	c := newClusters(t).open()
	both := WithTargets(alsoTarget("w1", ""))

	found, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods"}, both)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"web-0": "e1", "db-0": "w1", "other-1": "w1"}, connectionsOf(found.Matches), "the pods of both clusters, each through the connection that observes it")
	assert.Empty(t, found.Coverage.Skipped)
	assert.Empty(t, found.Next)

	hood, err := c.hub.Neighbourhood(agentRead(c.ctx, c.t, OperationNeighbourhood), c.caller, NeighbourhoodRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1}, both)
	require.NoError(t, err)
	var names []string
	for _, node := range hood.Nodes {
		names = append(names, node.Resource.Reference.Address.ID)
	}
	assert.ElementsMatch(t, []string{"web-0", "node-1", "db-0"}, names, "the component of the root, whichever cluster it reaches into, and not the other pod of the west cluster")
	assert.Len(t, hood.Edges, 2)
	assert.Equal(t, "web-0", hood.Nodes[0].Resource.Reference.Address.ID, "the root is the first node")

	changes, err := c.hub.Changes(agentRead(c.ctx, c.t, OperationChanges), c.caller, ChangesRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1}, both)
	require.NoError(t, err)
	changed := map[string]string{}
	for _, change := range changes.Nodes {
		changed[change.Resource.Reference.Address.ID] = change.Resource.Route.Connection
	}
	assert.Equal(t, map[string]string{"web-0": "e1", "node-1": "e1", "db-0": "w1"}, changed, "the resources of both clusters that changed in the window")
	var relationships []string
	for _, change := range changes.Edges {
		relationships = append(relationships, change.Type)
	}
	assert.ElementsMatch(t, []string{"runs_on", "uses"}, relationships, "and the edge of each, the one between the clusters included")

	alone, err := c.hub.Neighbourhood(agentRead(c.ctx, c.t, OperationNeighbourhood), c.caller, NeighbourhoodRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1})
	require.NoError(t, err)
	assert.Len(t, alone.Nodes, 2, "the connection of the east cluster alone does not reach the pod of the west cluster that web-0 uses")
	for _, allow := range c.seam.allows {
		assert.NotEmpty(t, allow)
	}
}

// Two connections to one cluster share its environment, so that what both observe is one copy of each resource, named through the first connection of the call that observes
// it, whatever order the call names them in.
func TestTwoConnectionsToOneClusterAreOneCopyOfEachResource(t *testing.T) {
	c := newClusters(t).open()

	forward, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods"}, WithTargets(alsoTarget("e2", "")))
	require.NoError(t, err)
	reversed, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e2"), Type: "pods"}, WithTargets(alsoTarget("e1", "")))
	require.NoError(t, err)

	assert.Equal(t, map[string]string{"web-0": "e1"}, connectionsOf(forward.Matches), "one copy of the pod, through the first of the two")
	assert.Len(t, forward.Matches, 1)
	assert.Equal(t, map[string]string{"web-0": "e2"}, connectionsOf(reversed.Matches), "and through the other when the call names the other first")
	assert.Len(t, reversed.Matches, 1)
	for _, allow := range c.seam.allows {
		assert.Len(t, allow, 2, "the populations of the cluster are in the list once: the nodes and the pods")
	}
}

// A connection that a call names and the caller may not read is read as nothing and shown as not permitted, and one that it may read and the host does not have open is
// shown as not connected: the answer holds what the rest read, and says what it left out.
func TestAConnectionTheCallerMayNotReadOrThatIsNotConnectedIsSkippedAndSaid(t *testing.T) {
	c := newClusters(t)
	c.agents = accesstest.NewAgents("session-1", access.Key{Plugin: "kubernetes", Connection: "e1"}, access.Key{Plugin: "kubernetes", Connection: "gone"})
	agent := invocation.ForAgent("session-1")
	c.callerIn, c.caller = agent, agent.Principal()
	c.open()

	found, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods"}, WithTargets(alsoTarget("w1", ""), alsoTarget("gone", "")))

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"web-0": "e1"}, connectionsOf(found.Matches), "only what the agent may read is read")
	assert.Equal(t, []Skipped{
		{Plugin: "kubernetes", Connection: "w1", Reason: SkipNotPermitted},
		{Plugin: "kubernetes", Connection: "gone", Reason: SkipNotPermitted},
	}, found.Coverage.Skipped)
	assert.NotContains(t, string(mustJSON(t, found)), `"db-0"`, "nothing of the connection the agent may not read")

	_, err = c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("w1"), Type: "pods"})
	assert.Equal(t, "FORBIDDEN", codeOf(err), "a request that names only a connection that the caller may not read is refused")
	_, err = c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("gone"), Type: "pods"})
	assert.Equal(t, "FORBIDDEN", codeOf(err), "an agent cannot distinguish a disconnected connection from a blocked one")
}

// A caller that may not read the connection a call names is refused, whatever else the call reaches and whatever the history says of the recording of that connection: what the
// history says of a connection, that nothing is recorded of it included, is for the callers that may read it.
func TestAConnectionTheCallerMayNotReadIsRefusedBeforeItsRecordingIsConsulted(t *testing.T) {
	c := newClusters(t)
	c.agents = accesstest.NewAgents("session-1", access.Key{Plugin: "kubernetes", Connection: "w1"})
	agent := invocation.ForAgent("session-1")
	c.callerIn, c.caller = agent, agent.Principal()
	c.open()
	c.gate.set(func(g *scriptedGate) { g.disabled = true })

	_, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods"}, WithTargets(alsoTarget("w1", "")))
	assert.Equal(t, "FORBIDDEN", codeOf(err), "the connection the call names is not the caller's, and the one it also reaches does not change that")

	_, err = c.hub.Neighbourhood(agentRead(c.ctx, c.t, OperationNeighbourhood), c.caller, NeighbourhoodRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1}, WithTargets(alsoTarget("w1", "")))
	assert.Equal(t, "FORBIDDEN", codeOf(err), "nor does a read of a resource of it")
	for _, disabled := range []bool{true, false} {
		c.gate.set(func(g *scriptedGate) { g.disabled = disabled })
		info, infoErr := c.hub.Info(agentRead(c.ctx, c.t, OperationInfo), c.caller, InfoRequest{PluginID: "kubernetes", Route: connectionRoute("e1")}, WithTargets(alsoTarget("w1", "")))
		require.EqualError(t, infoErr, err.Error(), "the extra must not reveal the primary's recording switch")
		assert.Empty(t, info)
	}
	assert.Zero(t, c.seam.calls)
}

func TestInfoOfNoConnectionAnswersStartupStateBeforeReach(t *testing.T) {
	f := newFixture(t, false)
	// A browser has a transport stamp but is not a window the host created. Its
	// connection is starting up and does not yet have a readable population.
	windows, browser, transport := authenticatedWindow(t)
	f.hub.policy = access.New(f, access.WithWindows(windows))
	f.reachErr = access.ErrNotConnected
	ctx, err := invocation.NewBoundary(nil).Admit(browser.Context(transport), OperationInfo, invocation.Target{})
	require.NoError(t, err)
	f.reader.Reader = graphhistory.NewUnavailable(graphhistory.ReasonNotInBuild)
	f.gate.set(func(g *scriptedGate) { g.off = true })
	info, err := f.hub.Info(ctx, browser.Principal(), InfoRequest{})
	require.NoError(t, err)
	assert.Equal(t, unavailableInfo(ReasonOff), info)
	assert.Zero(t, f.reader.callCount())
	assert.Zero(t, f.reaches)

	f.gate.set(func(g *scriptedGate) { g.off = false })
	info, err = f.hub.Info(ctx, browser.Principal(), InfoRequest{})
	require.NoError(t, err)
	assert.Equal(t, unavailableInfo(ReasonNotInBuild), info)
	assert.Zero(t, f.reaches, "neither build status nor the global switch needs an observation")

	f.reader.Reader = graphhistory.NewUnavailable(graphhistory.ReasonFile)
	info, err = f.hub.Info(ctx, browser.Principal(), InfoRequest{})
	require.Error(t, err)
	assert.Equal(t, "FORBIDDEN", codeOf(err), "failure of the actual history still requires a reach")
	assert.Empty(t, info)
	assert.Equal(t, 1, f.reaches)
}

func TestInfoOfNoConnectionRequiresReachUnlessTheHostWindowIsAuthenticated(t *testing.T) {
	windows, native, _ := authenticatedWindow(t)
	for _, tc := range []struct {
		name  string
		scope *invocation.Scope
		stamp bool
	}{
		{"unknown session", invocation.ForAgent("unknown"), false},
		{"ended session", invocation.ForAgent("ended"), false},
		{"plugin", invocation.ForPlugin("kubernetes"), false},
		{"plugin UI", invocation.ForPluginUI("kubernetes", invocation.ForWindow(nil, "", nil).Principal()), false},
		{"automation", invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "kubernetes", "e1")), false},
		{"unstamped window", native, false},
		{"another window", invocation.NewScope(invocation.KindWindow), true},
		{"authenticated host window", native, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newClusters(t)
			c.callerIn, c.caller = tc.scope, tc.scope.Principal()
			c.open()
			c.hub.policy = access.New(accesstest.NewSources(), access.WithWindows(windows), access.WithHostWindows(stateHostWindow{native: native.Principal()}), access.WithAgents(accesstest.NewAgents("active")))
			if tc.stamp {
				c.ctx = windows.Authenticate(c.ctx)
			}
			c.gate.set(func(g *scriptedGate) { g.off = true })
			info, err := c.hub.Info(agentRead(c.ctx, c.t, OperationInfo), c.caller, InfoRequest{}, WithSize())
			require.NoError(t, err)
			assert.Equal(t, unavailableInfo(ReasonOff), info)
			assert.Zero(t, c.seam.calls)

			c.gate.set(func(g *scriptedGate) { g.off = false })
			info, err = c.hub.Info(agentRead(c.ctx, c.t, OperationInfo), c.caller, InfoRequest{}, WithSize())
			if tc.scope == native && tc.stamp {
				require.NoError(t, err)
				assert.True(t, info.Available)
				return
			}
			require.Error(t, err)
			assert.Equal(t, "FORBIDDEN", codeOf(err))
			assert.Empty(t, info)
			assert.Equal(t, 1, c.seam.calls, "only the build availability check")
			assert.Empty(t, c.seam.allows)
		})
	}
}

// answersOf compares the wire answers and the words of refusals, including watches. A watch token
// is random, so exercise each token and compare the entire positions inside the sealed cursors.
func (c *clusters) answersOf(named ...invocation.Target) map[string]string {
	c.t.Helper()
	answers := make(map[string]string)
	put := func(read string, value any, err error) {
		c.t.Helper()
		if err != nil {
			value = map[string]string{"code": codeOf(err), "refused": err.Error()}
		}
		answers[read] = string(mustJSON(c.t, value))
	}
	opts := []Option{WithTargets(named...), WithSize(), WithPerson(), WithStubs()}
	east, pod := clusterTarget("e1"), clusterPod("e1", "web-0")
	changes := &WatchChanges{Connections: []WatchConnection{{PluginID: east.PluginID, Connection: east.Route.Connection}}}
	for _, target := range named {
		connection := WatchConnection{PluginID: target.Provider, Connection: target.Connection}
		if target.ResourceType != "" {
			connection.Types = []string{target.ResourceType}
		}
		changes.Connections = append(changes.Connections, connection)
	}
	watches := map[string]*WatchChanges{"watch": changes, "watch every connection": {}}
	names := []string{"watch", "watch every connection"}
	started := make(map[string]Watch)
	for _, name := range names {
		request := watches[name]
		w, err := c.hub.Watch(agentRead(c.ctx, c.t, OperationWatch), c.caller, WatchRequest{Changes: request}, DetailFull)
		if err != nil {
			put(name, w, err)
			continue
		}
		require.NotEmpty(c.t, w.Token)
		started[name] = w
		put(name, c.watchPosition(request, w.Cursor), nil)
	}
	c.ref.Advance(time.Second)
	stamp := c.ref.Clock()
	digest := strings.Repeat("b", 64)
	require.NoError(c.t, c.ref.RecordActionRun(c.ctx, graphhistory.ActionRun{
		Environment: c.east, RunID: "run-1", PluginID: "kubernetes", ActionID: "restart", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "agent", SessionLabel: "a1b2c3d4",
		Outcome: "succeeded", Started: stamp, Finished: stamp,
		Links: []graphhistory.ActionLink{{Node: podRef(c.east, "web-0"), Incarnation: "uid-web-0", Role: graphhistory.ActionRoleTarget}},
	}))
	for _, name := range names {
		if w, ok := started[name]; ok {
			delta, err := c.hub.Next(agentRead(c.ctx, c.t, OperationWatch), c.caller, w.Token, w.Cursor, 0, DetailFull)
			require.NoError(c.t, err)
			delta.Cursor = c.watchPosition(watches[name], delta.Cursor)
			put(name+" next", delta, nil)
			require.NoError(c.t, c.hub.Unwatch(agentRead(c.ctx, c.t, OperationWatch), c.caller, w.Token))
		}
	}
	info, err := c.hub.Info(agentRead(c.ctx, c.t, OperationInfo), c.caller, InfoRequest{PluginID: east.PluginID, Route: east.Route}, opts...)
	put("info", info, err)
	allInfo, err := c.hub.Info(agentRead(c.ctx, c.t, OperationInfo), c.caller, InfoRequest{}, WithSize())
	put("info of every connection", allInfo, err)
	runs, err := c.hub.ActionRuns(agentRead(c.ctx, c.t, OperationActionRuns), c.caller, ActionRunsRequest{Target: withIncarnation(pod, "uid-web-0")}, DetailFull, opts...)
	put("action runs", runs, err)
	history, err := c.hub.History(agentRead(c.ctx, c.t, OperationHistory), c.caller, HistoryRequest{Target: pod}, opts...)
	put("history", history, err)
	hood, err := c.hub.Neighbourhood(agentRead(c.ctx, c.t, OperationNeighbourhood), c.caller, NeighbourhoodRequest{Target: pod, Up: 1, Down: 1}, opts...)
	put("neighbourhood", hood, err)
	node := clusterPod("e1", "node-1")
	node.Reference.Address.Type, node.Reference.Address.Scope = "nodes", nil
	path, err := c.hub.Path(agentRead(c.ctx, c.t, OperationPath), c.caller, PathRequest{From: pod, To: node, Direction: PathAny}, opts...)
	put("path", path, err)
	explanation, err := c.hub.Explain(agentRead(c.ctx, c.t, OperationExplain), c.caller, ExplainRequest{From: pod, To: node}, opts...)
	put("explain", explanation, err)
	diff, err := c.hub.Diff(agentRead(c.ctx, c.t, OperationDiff), c.caller, DiffRequest{Target: pod, From: "1", Down: 1}, opts...)
	put("diff", diff, err)
	filtered, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: east, Labels: map[string]string{"rev": "1"}}, opts...)
	put("find filtered", filtered, err)
	found, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: east, Type: "pods"}, opts...)
	put("find", found, err)
	page, err := c.hub.Changes(agentRead(c.ctx, c.t, OperationChanges), c.caller, ChangesRequest{Target: pod, Up: 1, Down: 1}, opts...)
	put("changes", page, err)
	coverage, err := c.hub.Coverage(agentRead(c.ctx, c.t, OperationCoverage), c.caller, CoverageRequest{Target: east}, opts...)
	put("coverage", coverage, err)
	statement, err := c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: east, Text: podStatement(), MaxRows: guestRows}, opts...)
	put("statement", statement, err)
	catalog, err := c.hub.Catalog(agentRead(c.ctx, c.t, OperationCatalog), c.caller, CatalogRequest{Target: east}, opts...)
	put("catalog", catalog, err)
	everyStatement, err := c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: Target{}, Text: podStatement(), MaxRows: guestRows})
	put("statement of every connection", everyStatement, err)
	everyCatalog, err := c.hub.Catalog(agentRead(c.ctx, c.t, OperationCatalog), c.caller, CatalogRequest{Target: Target{}})
	put("catalog of every connection", everyCatalog, err)
	return answers
}

func (c *clusters) watchPosition(request *WatchChanges, cursor string) string {
	c.t.Helper()
	position, err := c.hub.watchCall(c.caller, request, request.targets()).openPosition(cursor)
	require.NoError(c.t, err)
	return position.text()
}

func TestAnAgentIsAnsweredTheSameWhetherOrNotAConnectionItsSessionMayNotReadExists(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		allowed []access.Key
	}{
		{"connection blocked", []access.Key{{Plugin: "kubernetes", Connection: "e1"}, {Plugin: "kubernetes", Connection: "e2"}}},
		{"plugin switched off", nil},
	} {
		for name, named := range map[string][]invocation.Target{
			"naming no connection besides the one of the call": nil,
			"also naming the connection it may not read":       {alsoTarget("w1", "")},
			"also naming another east connection":              {alsoTarget("e2", "")},
			"also naming both":                                 {alsoTarget("e2", ""), alsoTarget("w1", "")},
			"also naming one of a type of it":                  {alsoTarget("w1", "pods")},
			"also naming one that does not exist":              {alsoTarget("gone", "")},
		} {
			t.Run(scenario.name+"/"+name, func(t *testing.T) {
				world := func(west bool) *clusters {
					c := clusterWorld(t, west)
					c.agents = accesstest.NewAgents("session-1", scenario.allowed...)
					agent := invocation.ForAgent("session-1")
					c.callerIn, c.caller = agent, agent.Principal()
					return c.open()
				}
				with, without := world(true), world(false)
				// The same clock, row key and reach signature seed make even settled times and opaque names comparable.
				presentAt, _ := with.ref.Clock().Micros()
				absentAt, _ := without.ref.Clock().Micros()
				without.ref.Advance(time.Duration(presentAt-absentAt) * time.Microsecond)
				without.hub.rows, without.hub.watches.seed = with.hub.rows, with.hub.watches.seed
				present, absent := with.answersOf(named...), without.answersOf(named...)
				assert.Equal(t, absent, present)
				if len(scenario.allowed) == 0 {
					for _, c := range []*clusters{with, without} {
						assert.Equal(t, 1, c.seam.calls, "only unnamed Info checks build availability")
						assert.Empty(t, c.seam.allows)
					}
					return
				}
				assert.Contains(t, present["find"], `"web-0"`)
				assert.Contains(t, present["action runs"], `"restart"`)
				assert.Contains(t, present["action runs"], `"trimmed":true`)
				assert.NotContains(t, present["action runs"], "a1b2c3d4")
				assert.Contains(t, present["path"], `"found":true`)
				assert.Contains(t, present["explain"], `"related":true`)
				assert.Contains(t, present["diff"], `"web-0"`)
				assert.Contains(t, present["find filtered"], `"web-0"`)
				for _, read := range []string{"path", "explain", "diff", "find filtered"} {
					assert.NotContains(t, present[read], "db-0")
					assert.NotContains(t, present[read], `"origin":"keys"`)
				}
				assert.Contains(t, present["watch every connection next"], `"restart"`)
				assert.NotContains(t, present["neighbourhood"], "db-0")
				assert.NotContains(t, present["statement of every connection"], "db-0")
			})
		}
	}
}

func TestAgentRevocationFencesPathsExplanationsDiffsAndFilteredFinds(t *testing.T) {
	f := newAgentFixture(t, true)
	f.ctx = agentRead(f.ctx, t, OperationFind)
	request := FindRequest{Target: f.connection(), Labels: map[string]string{"rev": "1"}, Limit: 1}
	page, err := f.hub.Find(f.ctx, f.principal, request)
	require.NoError(t, err)
	require.NotEmpty(t, page.Next)
	request.Cursor = page.Next
	reads := map[string]func(*fixture) error{
		"path":      askPath(PathRequest{Direction: PathAny}),
		"explain":   askExplain(ExplainRequest{}),
		"diff":      askDiff(DiffRequest{Up: 1, Down: 1}),
		"labels":    askFindBy(request),
		"name":      askFindBy(FindRequest{Name: "web-0"}),
		"key":       askFindBy(FindRequest{Key: &FindKey{Kind: "dns.name", Value: "pod.example"}}),
		"statement": askPodStatement,
	}
	for name, read := range reads {
		require.NoError(t, read(f), name)
	}
	f.hub.policy = access.New(f, access.WithAgents(accesstest.NewAgents("session-1")))
	before := f.reader.callCount()
	for name, read := range reads {
		require.EqualError(t, read(f), historyForbidden().Error(), name)
	}
	assert.Equal(t, before, f.reader.callCount(), "even a valid continuation must not reach the history after revocation")
}

// Every kind of caller reads through the hub the connections that the rules of access give its kind, and no more: the host and a window read every connection, a plugin and the UI of a plugin
// the connections of their own plugin, an agent the connections that the policy for agents lets its session read, and an automation the one connection of its grant. A call that names a connection
// its caller may not read is refused when it names only that one, and says it left the other out when it names it besides; a caller that no rule admits (an agent that has no session, or one the
// policy does not know) is refused for its kind or for every connection. The table is written from the rules of the access package, and the same call is made as each.
func TestEveryKindOfCallerReadsThroughTheHubWhatTheRulesOfAccessAllowItsKind(t *testing.T) {
	window := invocation.ForWindow(nil, "", nil)
	grant := invocation.NewGrantHandle("grant-0001", "kubernetes", "e1")
	everything := map[string]string{"web-0": "e1", "db-0": "w1", "other-1": "w1"}
	east := map[string]string{"web-0": "e1"}
	for _, tc := range []struct {
		name   string
		caller func() *invocation.Scope
		// reads is what a find of the pods of e1 and w1 shows, none when the caller reads neither; skipped is what the find says it left out.
		reads   map[string]string
		skipped []Skipped
	}{
		{"the host", func() *invocation.Scope { return invocation.NewScope(invocation.KindHost) }, everything, nil},
		{"a window", func() *invocation.Scope { return invocation.NewScope(invocation.KindWindow) }, everything, nil},
		{"the UI of the plugin the connections are of", func() *invocation.Scope { return invocation.ForPluginUI("kubernetes", window.Principal()) }, everything, nil},
		{"the plugin the connections are of", func() *invocation.Scope { return invocation.ForPlugin("kubernetes") }, everything, nil},
		{"another plugin", func() *invocation.Scope { return invocation.ForPlugin("globex") }, nil, nil},
		{"the UI of another plugin", func() *invocation.Scope { return invocation.ForPluginUI("globex", window.Principal()) }, nil, nil},
		{"an agent whose session may read e1", func() *invocation.Scope { return invocation.ForAgent("session-1") }, east, []Skipped{{Plugin: "kubernetes", Connection: "w1", Reason: SkipNotPermitted}}},
		{"an agent whose session may read none", func() *invocation.Scope { return invocation.ForAgent("session-2") }, nil, nil},
		{"an agent that has no session", func() *invocation.Scope { return invocation.ForAgent("") }, nil, nil},
		{"an automation whose grant is e1", func() *invocation.Scope { return invocation.ForAutomation(grant) }, east, []Skipped{{Plugin: "kubernetes", Connection: "w1", Reason: SkipNotPermitted}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newClusters(t)
			c.agents = accesstest.NewAgents("session-1", access.Key{Plugin: "kubernetes", Connection: "e1"})
			scope := tc.caller()
			c.callerIn, c.caller = scope, scope.Principal()
			c.open()

			found, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods"}, WithTargets(alsoTarget("w1", "")))

			if tc.reads == nil {
				require.Error(t, err, "a caller whose rule reads neither connection is refused")
				assert.Equal(t, "FORBIDDEN", codeOf(err))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.reads, connectionsOf(found.Matches))
			assert.ElementsMatch(t, tc.skipped, found.Coverage.Skipped, "what the caller may not read is said once, as not permitted")
			only, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("w1"), Type: "pods"})
			if tc.skipped == nil {
				require.NoError(t, err, "a caller that may read the connection reads it alone")
				assert.NotEmpty(t, only.Matches)
				return
			}
			require.Error(t, err)
			assert.Equal(t, "FORBIDDEN", codeOf(err), "a call that names only a connection the caller may not read is refused, whether or not the host has it")
		})
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return encoded
}

// A find of a type that two environments hold goes on from one to the other, a page at a time, and every pod is returned once; a cursor is bound to the position it was given
// for, so that it cannot be moved to another environment.
func TestAFindPagesFromOneEnvironmentToTheNextAndABoundCursorCannotBeMoved(t *testing.T) {
	c := newClusters(t).open()
	both := WithTargets(alsoTarget("w1", ""))
	var pods []string
	cursor, pages := "", 0
	var cursors []string
	for {
		page, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods", Limit: 2, Cursor: cursor}, both)
		require.NoError(t, err)
		pages++
		require.LessOrEqual(t, len(page.Matches), 2)
		for _, match := range page.Matches {
			pods = append(pods, match.Resource.Reference.Address.ID)
		}
		if page.Next == "" {
			break
		}
		cursors = append(cursors, page.Next)
		cursor = page.Next
		require.Less(t, pages, 10)
	}
	assert.Equal(t, []string{"web-0", "db-0", "other-1"}, pods, "every pod once, in the order of the environments")
	assert.Greater(t, pages, 1)

	require.NotEmpty(t, cursors)
	last := cursors[len(cursors)-1]
	sealed := last[tagChars:]
	for name, forged := range map[string]string{
		"the tag of another environment": c.hub.cursors.tagOf(new(binding), "another-environment") + sealed,
		"a tag that is not canonical":    "!" + last[1:tagChars] + sealed,
		"no tag":                         sealed,
		"a cursor too short for a tag":   last[:tagChars-1],
	} {
		_, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods", Limit: 2, Cursor: forged}, both)
		require.Error(t, err, name)
		assert.Equal(t, "INVALID_REQUEST", codeOf(err), name)
	}
	_, err := c.hub.History(agentRead(c.ctx, c.t, OperationHistory), c.caller, HistoryRequest{Target: clusterPod("e1", "web-0"), Cursor: last}, both)
	assert.Equal(t, "INVALID_REQUEST", codeOf(err), "a read that does not span environments does not open a cursor that names one")
}

// A cursor is the answer's of the connections the call reads: it is not one for another set of connections, and a page cannot go on in an environment that the reach no longer
// holds.
func TestACursorIsNotReplayedUnderAnotherSetOfConnectionsNorAfterTheReachChanged(t *testing.T) {
	c := newClusters(t).open()
	both := WithTargets(alsoTarget("w1", ""))
	request := FindRequest{Target: clusterTarget("e1"), Type: "pods", Limit: 2}
	first, err := c.hub.Find(c.ctx, c.caller, request, both)
	require.NoError(t, err)
	require.NotEmpty(t, first.Next)
	request.Cursor = first.Next
	calls := c.seam.calls

	for name, opts := range map[string][]Option{
		"no other connection":      nil,
		"another other connection": {WithTargets(alsoTarget("e2", ""))},
		"the same and one more":    {WithTargets(alsoTarget("w1", ""), alsoTarget("e2", ""))},
	} {
		_, err = c.hub.Find(c.ctx, c.caller, request, opts...)
		require.Error(t, err, name)
		assert.Equal(t, "INVALID_REQUEST", codeOf(err), name)
	}
	assert.Equal(t, calls, c.seam.calls, "a cursor of another call opens for nothing, and costs no read of the history")
	_, err = c.hub.Find(c.ctx, c.caller, request, both)
	require.NoError(t, err, "the same call goes on")

	c.off["w1"] = true
	_, err = c.hub.Find(c.ctx, c.caller, request, both)
	require.Error(t, err)
	assert.Equal(t, "RESET_REQUIRED", codeOf(err), "the environment the page goes on in is no longer read")
}

// The tag that names the environment a page goes on in is the call's own: two requests whose pages go on in one environment carry two tags, so that no window can tell from its
// cursors that they do, and the same request carries the same tag.
func TestTheCursorsOfTwoRequestsDoNotTellThatTheyGoOnInOneEnvironment(t *testing.T) {
	c := newClusters(t).open()
	both := WithTargets(alsoTarget("w1", ""))
	page := func(prefix string) string {
		found, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods", Prefix: prefix, Limit: 1}, both)
		require.NoError(t, err)
		require.Greater(t, len(found.Next), tagChars, "the page goes on in the second environment")
		return found.Next[:tagChars]
	}

	first, other, again := page(""), page("w"), page("")
	assert.NotEqual(t, first, other, "two requests that go on in the same environment do not say so")
	assert.Equal(t, first, again, "and the tag of one request is its own")
}

// What Info says of the connections it asked about is every one that was not read, the one it names included.
func TestInfoSaysEveryConnectionItAskedAboutThatWasNotReadTheNamedOneIncluded(t *testing.T) {
	c := newClusters(t).open()

	info, err := c.hub.Info(agentRead(c.ctx, c.t, OperationInfo), c.caller, InfoRequest{PluginID: "kubernetes", Route: clusterTarget("gone").Route}, WithTargets(alsoTarget("w1", "")))

	require.NoError(t, err)
	assert.Equal(t, []Skipped{{Plugin: "kubernetes", Connection: "gone", Reason: SkipNotConnected}}, info.Skipped, "the one it names was not read, and the one it also asks about was")
}

// withIncarnation is the target of a resource at one incarnation of it, which is what the runs of actions are linked to.
func withIncarnation(target Target, incarnation string) Target {
	reference := *target.Reference
	reference.Incarnation = &incarnation
	target.Reference = &reference
	return target
}

// everyRead is the nine reads of the hub about a connection and one of its pods, and a statement and a catalog that name no connection, by name.
func (c *clusters) everyRead(connection, pod Target, opts ...Option) map[string]func() error {
	info := InfoRequest{PluginID: connection.PluginID, Route: connection.Route}
	statement := "MATCH (n) RETURN n"
	return map[string]func() error{
		"Info": func() error {
			_, err := c.hub.Info(agentRead(c.ctx, c.t, OperationInfo), c.caller, info, opts...)
			return err
		},
		"History": func() error {
			_, err := c.hub.History(agentRead(c.ctx, c.t, OperationHistory), c.caller, HistoryRequest{Target: pod}, opts...)
			return err
		},
		"ActionRuns": func() error {
			_, err := c.hub.ActionRuns(agentRead(c.ctx, c.t, OperationActionRuns), c.caller, ActionRunsRequest{Target: withIncarnation(pod, "uid-web-0")}, DetailTrimmed, opts...)
			return err
		},
		"Neighbourhood": func() error {
			_, err := c.hub.Neighbourhood(agentRead(c.ctx, c.t, OperationNeighbourhood), c.caller, NeighbourhoodRequest{Target: pod, Up: 1, Down: 1}, opts...)
			return err
		},
		"Find": func() error {
			_, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: connection, Type: "pods"}, opts...)
			return err
		},
		"Changes": func() error {
			_, err := c.hub.Changes(agentRead(c.ctx, c.t, OperationChanges), c.caller, ChangesRequest{Target: pod, Up: 1, Down: 1}, opts...)
			return err
		},
		"Find by labels": func() error {
			_, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: connection, Labels: map[string]string{"rev": "1"}}, opts...)
			return err
		},
		"Path": func() error {
			_, err := c.hub.Path(agentRead(c.ctx, c.t, OperationPath), c.caller, PathRequest{From: pod, To: sibling(pod, "web-1"), Direction: PathAny}, opts...)
			return err
		},
		"Explain": func() error {
			_, err := c.hub.Explain(agentRead(c.ctx, c.t, OperationExplain), c.caller, ExplainRequest{From: pod, To: sibling(pod, "web-1")}, opts...)
			return err
		},
		"Diff": func() error {
			_, err := c.hub.Diff(agentRead(c.ctx, c.t, OperationDiff), c.caller, DiffRequest{Target: pod, Up: 1, Down: 1, From: "1"}, opts...)
			return err
		},
		"Coverage": func() error {
			_, err := c.hub.Coverage(agentRead(c.ctx, c.t, OperationCoverage), c.caller, CoverageRequest{Target: connection}, opts...)
			return err
		},
		"Statement": func() error {
			_, err := c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: connection, Text: statement}, opts...)
			return err
		},
		"Catalog": func() error {
			_, err := c.hub.Catalog(agentRead(c.ctx, c.t, OperationCatalog), c.caller, CatalogRequest{Target: connection}, opts...)
			return err
		},
		"Statement of every connection": func() error {
			_, err := c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: Target{}, Text: statement}, opts...)
			return err
		},
		"Catalog of every connection": func() error {
			_, err := c.hub.Catalog(agentRead(c.ctx, c.t, OperationCatalog), c.caller, CatalogRequest{Target: Target{}}, opts...)
			return err
		},
	}
}

// An agent reads nothing of the graph while the host gives the policy no policy for agents: every read refuses it, before the host or the history is asked anything.
func TestAnAgentIsRefusedEveryReadWhileTheHostGivesItNoPolicy(t *testing.T) {
	c := newClusters(t)
	agent := invocation.ForAgent("session-1")
	c.callerIn, c.caller = agent, agent.Principal()
	c.open()
	c.gate.set(func(g *scriptedGate) { g.off = true })

	for name, read := range c.everyRead(clusterTarget("e1"), clusterPod("e1", "web-0")) {
		err := read()
		require.Error(t, err, name)
		assert.Equal(t, "FORBIDDEN", codeOf(err), name)
	}
	assert.Zero(t, c.seam.calls, "no read reaches the history, Info included, and the refusal does not say that the history is off")
}

// A caller that may not read a connection is refused before it is told the state of the history: not by the answer of Info, and not by the refusal of a read.
func TestACallerThatMayNotReadAConnectionIsRefusedBeforeItIsToldWhetherTheHistoryIsOn(t *testing.T) {
	c := newClusters(t)
	c.agents = accesstest.NewAgents("session-1", access.Key{Plugin: "kubernetes", Connection: "e1"})
	agent := invocation.ForAgent("session-1")
	c.callerIn, c.caller = agent, agent.Principal()
	c.open()
	c.gate.set(func(g *scriptedGate) { g.off = true })

	for name, read := range c.everyRead(clusterTarget("e2"), clusterPod("e2", "web-0")) {
		if name == "Statement of every connection" || name == "Catalog of every connection" {
			continue
		}
		err := read()
		require.Error(t, err, name)
		assert.Equal(t, "FORBIDDEN", codeOf(err), name)
	}
	assert.Zero(t, c.seam.calls)

	info, err := c.hub.Info(agentRead(c.ctx, c.t, OperationInfo), c.caller, InfoRequest{PluginID: "kubernetes", Route: clusterTarget("e1").Route})
	require.NoError(t, err)
	assert.False(t, info.Available, "a caller that may read the connection is told the history is off")
}

// A connection that the person does not record is read by no call, whether the call names it or expands to it, and every answer says that it was left out.
func TestAConnectionThatIsNotRecordedIsLeftOutOfEveryReadAndSaid(t *testing.T) {
	c := newClusters(t).asPerson().open()
	c.off["w1"] = true
	left := []Skipped{{Plugin: "kubernetes", Connection: "w1", Reason: SkipNotObserved}}
	named := WithTargets(alsoTarget("w1", ""))
	web := clusterPod("e1", "web-0")

	found, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods"}, named)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"web-0": "e1"}, connectionsOf(found.Matches), "nothing of the west cluster is read")
	assert.Equal(t, left, found.Coverage.Skipped)

	statement, err := c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: Target{}, Text: "MATCH (n) RETURN n"})
	require.NoError(t, err)
	assert.Equal(t, left, statement.Skipped, "a statement that names no connection says which it did not read")

	catalog, err := c.hub.Catalog(agentRead(c.ctx, c.t, OperationCatalog), c.caller, CatalogRequest{Target: Target{}})
	require.NoError(t, err)
	assert.Equal(t, left, catalog.Coverage.Skipped)

	runs, err := c.hub.ActionRuns(agentRead(c.ctx, c.t, OperationActionRuns), c.caller, ActionRunsRequest{Target: withIncarnation(web, "uid-web-0")}, DetailTrimmed, named)
	require.NoError(t, err)
	assert.Equal(t, left, runs.Skipped)

	info, err := c.hub.Info(agentRead(c.ctx, c.t, OperationInfo), c.caller, InfoRequest{PluginID: "kubernetes", Route: clusterTarget("e1").Route}, named)
	require.NoError(t, err)
	assert.Equal(t, left, info.Skipped)

	for _, allow := range c.seam.allows {
		for _, population := range allow {
			assert.NotEqual(t, c.west, population.Environment, "no read asks the history for a population of a connection that is not recorded")
		}
	}
}

// A statement and a catalog that name no connection read the union of what the caller may read of every connection, and the union is cut at the most connections and the
// most populations that one read covers: the connections it cut are told, and the history is never asked with more.
func TestAStatementAndACatalogThatNameNoConnectionReadTheUnionAndRespectTheCaps(t *testing.T) {
	t.Run("the most connections", func(t *testing.T) {
		c := newClusters(t)
		c.sources = nil
		for i := range access.MaxConnections + 3 {
			c.sources = append(c.sources, accesstest.Observing("kubernetes", fmt.Sprintf("c%02d", i), c.east, "nodes"))
		}
		c.asPerson().open()

		catalog, err := c.hub.Catalog(agentRead(c.ctx, c.t, OperationCatalog), c.caller, CatalogRequest{Target: Target{}})

		require.NoError(t, err)
		require.Len(t, catalog.Coverage.Skipped, 3, "the connections over the most one read covers are told")
		for i, skipped := range catalog.Coverage.Skipped {
			assert.Equal(t, Skipped{Plugin: "kubernetes", Connection: fmt.Sprintf("c%02d", access.MaxConnections+i), Reason: SkipCapped}, skipped)
		}
		_, err = c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: Target{}, Text: "MATCH (n) RETURN n"})
		require.NoError(t, err)
		for _, allow := range c.seam.allows {
			assert.Equal(t, []graphhistory.Population{{Environment: c.east, Type: "nodes", Scope: ""}}, allow, "the connections to one cluster read one environment: a population once")
		}
	})
	t.Run("the most populations", func(t *testing.T) {
		c := newClusters(t)
		c.sources = nil
		for i := range 3 {
			connection := accesstest.Observing("kubernetes", fmt.Sprintf("c%d", i), c.east)
			scopes := make([]string, 0, 600)
			for j := range 600 {
				scopes = append(scopes, graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: fmt.Sprintf("ns-%d-%03d", i, j)}}))
			}
			connection.Observed = []access.Observed{{Type: "pods", Authority: "authority-of-c", Environment: c.east, Scopes: scopes}}
			c.sources = append(c.sources, connection)
		}
		c.open()

		catalog, err := c.hub.Catalog(agentRead(c.ctx, c.t, OperationCatalog), c.caller, CatalogRequest{Target: Target{}})

		require.NoError(t, err)
		assert.Equal(t, []Skipped{{Plugin: "kubernetes", Connection: "c1", Reason: SkipCapped}, {Plugin: "kubernetes", Connection: "c2", Reason: SkipCapped}}, catalog.Coverage.Skipped,
			"the first connection reads 600 populations, and the second would pass the 1,024 that a read covers: it is cut, and so is every one after it")
		require.Len(t, c.seam.allows, 1)
		assert.Len(t, c.seam.allows[0], 600)
	})
	t.Run("no connection at all", func(t *testing.T) {
		c := newClusters(t)
		c.sources = nil
		c.asPerson().open()

		_, err := c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: Target{}, Text: "MATCH (n) RETURN n"})

		assert.Equal(t, "UNAVAILABLE", codeOf(err), "a call that reaches no connection is told that none is connected")
		assert.Empty(t, c.seam.allows, "and the history is asked nothing")
	})
}

// What a window is sent does not depend on what the history holds outside what the caller may read: the same reads over the same connections, with and without a resource of a
// type that neither connection observes, that the pods hold a relationship to, answer the same.
func TestAnswersOfTwoConnectionsAreTheSameWithAndWithoutWhatTheyMayNotRead(t *testing.T) {
	answers := func(withSecret bool) map[string]string {
		c := newClusters(t).asPerson()
		// Both worlds record a listing of a type that neither connection observes, and the same change of the pod, so that the history's clock is the same in both: in the one the
		// pod holds a relationship to the resource of that type, and in the other it does not.
		kind := "configmaps"
		if withSecret {
			kind = "secrets"
		}
		outside := graphhistory.Ref{Environment: c.east, Type: kind, Scope: namespaceDefault, Name: "token"}
		listing(t, c.ref, graphhistory.Population{Environment: c.east, Type: kind, Scope: ""}, upsertOf(namespaceDefault, "token", "1", "uid-token"))
		c.ref.Advance(time.Second)
		node := graphhistory.Ref{Environment: c.east, Type: "nodes", Scope: "", Name: "node-1"}
		database := graphhistory.Ref{Environment: c.west, Type: "pods", Scope: namespaceDefault, Name: "db-0"}
		edges := []graphhistory.Edge{edgeOf(node, "runs_on", graphhistory.SenseForward), edgeOf(database, "uses", graphhistory.SenseForward)}
		if withSecret {
			edges = append(edges, edgeOf(outside, "mounts", graphhistory.SenseForward))
		}
		require.NoError(t, c.ref.Update(graphhistory.Population{Environment: c.east, Type: "pods", Scope: ""}, []graphhistory.Upsert{upsertOf(namespaceDefault, "web-0", "1", "uid-web-0", edges...)}, nil))
		c.open()
		both := WithTargets(alsoTarget("w1", ""))
		read := map[string]string{}
		put := func(name string, value any, err error) {
			t.Helper()
			require.NoError(t, err, name)
			read[name] = string(mustJSON(t, value))
		}
		found, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods"}, both)
		put("find", found, err)
		hood, err := c.hub.Neighbourhood(agentRead(c.ctx, c.t, OperationNeighbourhood), c.caller, NeighbourhoodRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1}, both)
		put("neighbourhood", hood, err)
		changes, err := c.hub.Changes(agentRead(c.ctx, c.t, OperationChanges), c.caller, ChangesRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1}, both)
		put("changes", changes, err)
		diff, err := c.hub.Diff(agentRead(c.ctx, c.t, OperationDiff), c.caller, DiffRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1, From: "1"}, both)
		put("diff", diff, err)
		nodeTarget := clusterPod("e1", "web-0")
		nodeTarget.Reference.Address.Type, nodeTarget.Reference.Address.Scope, nodeTarget.Reference.Address.ID = "nodes", nil, "node-1"
		path, err := c.hub.Path(agentRead(c.ctx, c.t, OperationPath), c.caller, PathRequest{From: clusterPod("e1", "web-0"), To: nodeTarget, Direction: PathAny}, both)
		put("path", path, err)
		explained, err := c.hub.Explain(agentRead(c.ctx, c.t, OperationExplain), c.caller, ExplainRequest{From: clusterPod("e1", "web-0"), To: nodeTarget}, both)
		put("explain", explained, err)
		labelled, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Labels: map[string]string{"rev": "1"}}, both)
		put("find by labels", labelled, err)
		history, err := c.hub.History(agentRead(c.ctx, c.t, OperationHistory), c.caller, HistoryRequest{Target: clusterPod("e1", "web-0")}, both)
		put("history", history, err)
		coverage, err := c.hub.Coverage(agentRead(c.ctx, c.t, OperationCoverage), c.caller, CoverageRequest{Target: clusterTarget("e1")}, both)
		put("coverage", coverage, err)
		catalog, err := c.hub.Catalog(agentRead(c.ctx, c.t, OperationCatalog), c.caller, CatalogRequest{Target: Target{}})
		put("catalog", catalog, err)
		statement, err := c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: Target{}, Text: "MATCH (p:pods)-[r]->(d) RETURN p.name, r, d.name ORDER BY p.name"})
		put("statement", statement, err)
		return read
	}

	without, with := answers(false), answers(true)

	for name, answer := range without {
		assert.JSONEq(t, answer, with[name], name)
	}
}

// A statement names no environment, so the connections of the call are what select one. A node that a statement names by its type, its scope and its name is one resource: two clusters
// that hold it make a call that reaches both ambiguous, which the history refuses with the place of the node, and a call that names one connection reads the one of its cluster. A node that is
// named in part names no resource, and matches it in every cluster the call reaches.
func TestAStatementThatNamesAResourceTwoClustersHoldIsAmbiguousUntilTheCallNamesOneConnection(t *testing.T) {
	c := newClusters(t)
	require.NoError(t, c.ref.Update(graphhistory.Population{Environment: c.west, Type: "pods", Scope: ""}, []graphhistory.Upsert{upsertOf(namespaceDefault, "web-0", "1", "uid-west-web-0")}, nil))
	c.asPerson().open()
	named := "MATCH (p:pods {scope: '" + namespaceDefault + "', name: 'web-0'}) RETURN p.name"

	ambiguous, err := c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: Target{}, Text: named})

	require.NoError(t, err)
	require.NotNil(t, ambiguous.Diagnostic, "a node that two clusters hold does not say which one it means")
	assert.Equal(t, "AMBIGUOUS_ENDPOINT", ambiguous.Diagnostic.Code)
	assert.Positive(t, ambiguous.Diagnostic.Column)
	assert.Positive(t, ambiguous.Diagnostic.EndColumn)
	assert.Nil(t, ambiguous.Envelope)
	for _, connection := range []string{"e1", "w1"} {
		one, oneErr := c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: clusterTarget(connection), Text: named})

		require.NoError(t, oneErr, connection)
		require.Nil(t, one.Diagnostic, connection)
		assert.Len(t, rowsOf(t, one), 1, "the pod of the cluster that the connection %s observes", connection)
	}
	partly, err := c.hub.Statement(agentRead(c.ctx, c.t, OperationStatement), c.caller, StatementRequest{Target: Target{}, Text: "MATCH (p:pods {name: 'web-0'}) RETURN p.name"})
	require.NoError(t, err)
	require.Nil(t, partly.Diagnostic)
	assert.Len(t, rowsOf(t, partly), 2, "a node that is named in part matches it in both clusters")
}

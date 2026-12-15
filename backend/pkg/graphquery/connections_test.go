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
}

func (s *seamAllows) seen(allow []graphhistory.Population) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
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

func (s *seamAllows) Find(ctx context.Context, q graphhistory.FindQuery) (graphhistory.FindResult, error) {
	s.seen(q.Allow)
	return s.Reader.Find(ctx, q)
}

func (s *seamAllows) Changes(ctx context.Context, q graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	s.seen(q.Allow)
	return s.Reader.Changes(ctx, q)
}

func (s *seamAllows) Coverage(ctx context.Context, q graphhistory.CoverageQuery) (graphhistory.CoverageResult, error) {
	s.seen(q.Allow)
	return s.Reader.Coverage(ctx, q)
}

func (s *seamAllows) Statement(ctx context.Context, q graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	s.seen(q.Allow)
	return s.Reader.Statement(ctx, q)
}

func (s *seamAllows) Catalog(ctx context.Context, q graphhistory.CatalogQuery) (graphhistory.CatalogResult, error) {
	s.seen(q.Allow)
	return s.Reader.Catalog(ctx, q)
}

// clusters are two clusters recorded in two environments, and the hub that reads them through the connections that observe them.
type clusters struct {
	t        *testing.T
	ref      *graphhistorytest.Reference
	seam     *seamAllows
	east     graphhistory.Environment
	west     graphhistory.Environment
	hub      *Hub
	sources  []accesstest.Connection
	agents   access.AgentPolicy
	ctx      context.Context
	caller   invocation.Principal
	callerIn invocation.ContextScope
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
	c := &clusters{t: t, ref: ref, east: environment("east"), west: environment("west")}
	population := func(env graphhistory.Environment, typ string) graphhistory.Population {
		return graphhistory.Population{Environment: env, Type: typ, Scope: ""}
	}
	node := graphhistory.Ref{Environment: c.east, Type: "nodes", Scope: "", Name: "node-1"}
	database := graphhistory.Ref{Environment: c.west, Type: "pods", Scope: namespaceDefault, Name: "db-0"}
	listing(t, ref, population(c.east, "nodes"), upsertOf("", "node-1", "1", ""))
	ref.Advance(time.Second)
	listing(t, ref, population(c.east, "pods"), upsertOf(namespaceDefault, "web-0", "1", "uid-web-0", edgeOf(node, "runs_on", graphhistory.SenseForward), edgeOf(database, "uses", graphhistory.SenseForward)))
	ref.Advance(time.Second)
	listing(t, ref, population(c.west, "pods"), upsertOf(namespaceDefault, "db-0", "1", "uid-db-0"), upsertOf(namespaceDefault, "other-1", "1", "uid-other-1"))
	ref.Advance(time.Second)
	c.sources = []accesstest.Connection{
		accesstest.Observing("kubernetes", "e1", c.east, "nodes", "pods"),
		accesstest.Observing("kubernetes", "e2", c.east, "nodes", "pods"),
		accesstest.Observing("kubernetes", "w1", c.west, "pods"),
	}
	scope := invocation.NewScope(invocation.KindWindow)
	c.callerIn, c.caller = scope, scope.Principal()
	return c
}

// open builds the hub over the connections of the clusters, and admits a call of the caller.
func (c *clusters) open() *clusters {
	c.t.Helper()
	options := []access.Option{}
	if c.agents != nil {
		options = append(options, access.WithAgents(c.agents))
	}
	c.seam = &seamAllows{Reader: c.ref, t: c.t}
	c.hub = New(Config{
		Reader: c.seam, Policy: access.New(accesstest.NewSources(c.sources...), options...), Admit: func(context.Context, string, access.Location) error { return nil },
		Gate: &scriptedGate{}, Depth: func() int { return 2 }, Report: &recordedFailures{},
	})
	var err error
	admitAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	c.ctx, err = invocation.NewBoundary(admitAll).Admit(c.callerIn.Context(context.Background()), OperationFind, invocation.Target{Provider: "kubernetes", Connection: "e1"})
	require.NoError(c.t, err)
	return c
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

	hood, err := c.hub.Neighbourhood(c.ctx, c.caller, NeighbourhoodRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1}, both)
	require.NoError(t, err)
	var names []string
	for _, node := range hood.Nodes {
		names = append(names, node.Resource.Reference.Address.ID)
	}
	assert.ElementsMatch(t, []string{"web-0", "node-1", "db-0"}, names, "the component of the root, whichever cluster it reaches into, and not the other pod of the west cluster")
	assert.Len(t, hood.Edges, 2)
	assert.Equal(t, "web-0", hood.Nodes[0].Resource.Reference.Address.ID, "the root is the first node")

	changes, err := c.hub.Changes(c.ctx, c.caller, ChangesRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1}, both)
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

	alone, err := c.hub.Neighbourhood(c.ctx, c.caller, NeighbourhoodRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1})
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
	c.agents = accesstest.NewAgents(access.Key{Plugin: "kubernetes", Connection: "e1"}, access.Key{Plugin: "kubernetes", Connection: "gone"})
	agent := invocation.ForAgent("session-1")
	c.callerIn, c.caller = agent, agent.Principal()
	c.open()

	found, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods"}, WithTargets(alsoTarget("w1", ""), alsoTarget("gone", "")))

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"web-0": "e1"}, connectionsOf(found.Matches), "only what the agent may read is read")
	assert.Equal(t, []Skipped{
		{Plugin: "kubernetes", Connection: "w1", Reason: SkipNotPermitted},
		{Plugin: "kubernetes", Connection: "gone", Reason: SkipNotConnected},
	}, found.Coverage.Skipped)
	assert.NotContains(t, string(mustJSON(t, found)), `"db-0"`, "nothing of the connection the agent may not read")

	_, err = c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("w1"), Type: "pods"})
	assert.Equal(t, "FORBIDDEN", codeOf(err), "a request that names only a connection that the caller may not read is refused")
	_, err = c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("gone"), Type: "pods"})
	assert.Equal(t, "UNAVAILABLE", codeOf(err), "and one that names only a connection that is not connected is told so")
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
	position, sealed, named := strings.Cut(cursors[len(cursors)-1], ".")
	require.True(t, named, "the page that goes on in the second environment says so")
	other := "2"
	if position == "2" {
		other = "1"
	}
	for name, forged := range map[string]string{
		"another position":                 other + "." + sealed,
		"a position of no environment":     "9." + sealed,
		"a position that is not canonical": "0" + position + "." + sealed,
	} {
		_, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Type: "pods", Limit: 2, Cursor: forged}, both)
		require.Error(t, err, name)
		assert.Equal(t, "INVALID_REQUEST", codeOf(err), name)
	}
	_, err := c.hub.History(c.ctx, c.caller, HistoryRequest{Target: clusterPod("e1", "web-0"), Cursor: "1.x"}, both)
	assert.Equal(t, "INVALID_REQUEST", codeOf(err), "a read that does not span environments refuses a cursor that names a position")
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
		c.open()

		catalog, err := c.hub.Catalog(c.ctx, c.caller, CatalogRequest{Target: Target{}})

		require.NoError(t, err)
		require.Len(t, catalog.Coverage.Skipped, 3, "the connections over the most one read covers are told")
		for i, skipped := range catalog.Coverage.Skipped {
			assert.Equal(t, Skipped{Plugin: "kubernetes", Connection: fmt.Sprintf("c%02d", access.MaxConnections+i), Reason: SkipCapped}, skipped)
		}
		_, err = c.hub.Statement(c.ctx, c.caller, StatementRequest{Target: Target{}, Text: "MATCH (n) RETURN n"})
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

		catalog, err := c.hub.Catalog(c.ctx, c.caller, CatalogRequest{Target: Target{}})

		require.NoError(t, err)
		assert.Equal(t, []Skipped{{Plugin: "kubernetes", Connection: "c1", Reason: SkipCapped}, {Plugin: "kubernetes", Connection: "c2", Reason: SkipCapped}}, catalog.Coverage.Skipped,
			"the first connection reads 600 populations, and the second would pass the 1,024 that a read covers: it is cut, and so is every one after it")
		require.Len(t, c.seam.allows, 1)
		assert.Len(t, c.seam.allows[0], 600)
	})
	t.Run("no connection at all", func(t *testing.T) {
		c := newClusters(t)
		c.sources = nil
		c.open()

		_, err := c.hub.Statement(c.ctx, c.caller, StatementRequest{Target: Target{}, Text: "MATCH (n) RETURN n"})

		assert.Equal(t, "UNAVAILABLE", codeOf(err), "a call that reaches no connection is told that none is connected")
		assert.Empty(t, c.seam.allows, "and the history is asked nothing")
	})
}

// What a window is sent does not depend on what the history holds outside what the caller may read: the same reads over the same connections, with and without a resource of a
// type that neither connection observes, that the pods hold a relationship to, answer the same.
func TestAnswersOfTwoConnectionsAreTheSameWithAndWithoutWhatTheyMayNotRead(t *testing.T) {
	answers := func(withSecret bool) map[string]string {
		c := newClusters(t)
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
		hood, err := c.hub.Neighbourhood(c.ctx, c.caller, NeighbourhoodRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1}, both)
		put("neighbourhood", hood, err)
		changes, err := c.hub.Changes(c.ctx, c.caller, ChangesRequest{Target: clusterPod("e1", "web-0"), Up: 1, Down: 1}, both)
		put("changes", changes, err)
		history, err := c.hub.History(c.ctx, c.caller, HistoryRequest{Target: clusterPod("e1", "web-0")}, both)
		put("history", history, err)
		coverage, err := c.hub.Coverage(c.ctx, c.caller, CoverageRequest{Target: clusterTarget("e1")}, both)
		put("coverage", coverage, err)
		catalog, err := c.hub.Catalog(c.ctx, c.caller, CatalogRequest{Target: Target{}})
		put("catalog", catalog, err)
		statement, err := c.hub.Statement(c.ctx, c.caller, StatementRequest{Target: Target{}, Text: "MATCH (p:pods)-[r]->(d) RETURN p.name, r, d.name ORDER BY p.name"})
		put("statement", statement, err)
		return read
	}

	without, with := answers(false), answers(true)

	for name, answer := range without {
		assert.JSONEq(t, answer, with[name], name)
	}
}

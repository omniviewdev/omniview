package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/graphtools"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The counts of the graph through the service that a window calls, as the host builds it: the one boundary of the host over the authority of the relay, the realm that created the window, the policy
// over that realm's windows, and the hub that asks the boundary whether the caller may read every member of a population before it counts one. The tests of the hub give it a stand-in for that
// question and the tests of the boundary ask it directly; this is the one place that the answer of the real authority reaches a count that a window is told.

// recordedEverywhere is the settings of a person who has the history on and records every connection.
type recordedEverywhere struct{}

func (recordedEverywhere) Active() bool                { return true }
func (recordedEverywhere) Enabled(string, string) bool { return true }
func (recordedEverywhere) Recording() func(string, string) bool {
	return func(string, string) bool { return true }
}
func (recordedEverywhere) NeighbourhoodDepth() int             { return 2 }
func (recordedEverywhere) RetentionDays() int                  { return 30 }
func (recordedEverywhere) MaxSizeBytes() int64                 { return 1 << 30 }
func (recordedEverywhere) Promptness() graphhistory.Promptness { return graphhistory.PromptnessLive }

type countedGraphReads struct {
	graphquery.Reader
	infos      atomic.Int32
	statements atomic.Int32
}

func (r *countedGraphReads) Info(ctx context.Context) (graphhistory.Info, error) {
	r.infos.Add(1)
	return r.Reader.Info(ctx)
}

func (r *countedGraphReads) Statement(ctx context.Context, query graphhistory.StatementQuery) (graphhistory.StatementResult, error) {
	r.statements.Add(1)
	return r.Reader.Statement(ctx, query)
}

// countedEstate is a cluster of one connection of the plugin kubernetes: a node, a replica set that owns two pods, and the pods, which run on the node.
type countedEstate struct {
	service  *resource.GraphQueryService
	hub      *graphquery.Hub
	boundary *invocation.Boundary
	reads    *countedGraphReads
	// window is the context of a call of a window that the realm of the host created.
	window context.Context
}

func countedScope() []resourcev2.ScopeEntry {
	return []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}
}

func countedReference(typ, name string, scope []resourcev2.ScopeEntry) resourcev2.ResourceReference {
	return resourcev2.ResourceReference{
		Address:     resourcev2.ResourceAddress{Provider: "kubernetes", Authority: "authority-of-c1", Type: typ, Scope: scope, ID: name},
		Incarnation: nil,
	}
}

func countedPod(name string) resourcev2.ResourceReference {
	return countedReference("pods", name, countedScope())
}

func countedNode() resourcev2.ResourceReference {
	return countedReference("nodes", "node-1", []resourcev2.ScopeEntry{})
}

func countedConnection() graphquery.Target {
	return graphquery.Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: nil}
}

func countedTarget(reference resourcev2.ResourceReference) graphquery.Target {
	target := countedConnection()
	target.Reference = &reference
	return target
}

func countedListing(t *testing.T, history *graphhistorytest.Reference, population graphhistory.Population, upserts ...graphhistory.Upsert) {
	t.Helper()
	require.NoError(t, history.BeginSnapshot(population))
	require.NoError(t, history.SnapshotPart(population, upserts))
	require.NoError(t, history.EndSnapshot(population, true))
}

// newCountedEstate builds the service over a boundary of the authority it is given, the way the host builds it over the relay's own.
func newCountedEstate(t *testing.T, authority invocation.Authorizer) countedEstate {
	t.Helper()
	return newCrowdedEstate(t, authority, 0)
}

// newCrowdedEstate is newCountedEstate with crowd more pods, which the replica set owns and the node runs, named crowd-000 and on, and with one more pod for each of named.
func newCrowdedEstate(t *testing.T, authority invocation.Authorizer, crowd int, named ...string) countedEstate {
	t.Helper()
	history := graphhistorytest.NewReference()
	t.Cleanup(func() { require.NoError(t, history.Close(context.WithoutCancel(t.Context()))) })
	env, err := history.EnsureEnvironment(t.Context(), graphhistory.EnvironmentSpec{
		Fingerprints: []graphhistory.Fingerprint{{Scheme: "test.target", Value: "counted", Strong: true, Exclusive: false}}, DisplayName: "counted",
	})
	require.NoError(t, err)
	scope := graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "default"}})
	node := graphhistory.Ref{Environment: env, Type: "nodes", Scope: "", Name: "node-1"}
	set := graphhistory.Ref{Environment: env, Type: "replicasets", Scope: scope, Name: "rs-1"}
	upsert := func(scope, name string, edges ...graphhistory.Edge) graphhistory.Upsert {
		return graphhistory.Upsert{
			Scope: scope, Name: name, Incarnation: "uid-" + name, Labels: map[string]string{"rev": "1"}, WithheldLabels: nil, Attributes: nil, SourceRevision: "",
			EventTime: "", Edges: edges, EdgeOrigins: []string{"test"},
		}
	}
	pod := func(name string) graphhistory.Upsert {
		return upsert(scope, name,
			graphhistory.Edge{Relationship: "owns", Sense: graphhistory.SenseInverse, Label: "", Target: set, Origin: "test"},
			graphhistory.Edge{Relationship: "runs_on", Sense: graphhistory.SenseForward, Label: "", Target: node, Origin: "test"},
		)
	}
	countedListing(t, history, graphhistory.Population{Environment: env, Type: "nodes", Scope: ""}, upsert("", "node-1"))
	countedListing(t, history, graphhistory.Population{Environment: env, Type: "replicasets", Scope: ""}, upsert(scope, "rs-1"))
	pods := []graphhistory.Upsert{pod("web-0"), pod("web-1")}
	for i := range crowd {
		pods = append(pods, pod(fmt.Sprintf("crowd-%03d", i)))
	}
	for _, name := range named {
		pods = append(pods, pod(name))
	}
	countedListing(t, history, graphhistory.Population{Environment: env, Type: "pods", Scope: ""}, pods...)

	var onCreate func(application.Window)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(register func(application.Window)) { onCreate = register }))
	window := &settingsTestWindow{Window: nil, onClose: nil}
	onCreate(window)
	t.Cleanup(func() { window.onClose(nil) })
	caller := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())

	windows := invocation.NewAuthenticatedWindows(realm)
	validate := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }
	boundary := invocation.NewBoundary(authority)
	admission := resource.NewGraphHistoryAdmission(validate, realm, boundary, recordedEverywhere{}, nil, logging.NewNop())
	sources := accesstest.NewSources(accesstest.Observing("kubernetes", "c1", env, "nodes", "pods", "replicasets"))
	agents, _ := authority.(access.AgentPolicy)
	policy := access.New(sources, access.WithWindows(windows), access.WithHostWindows(windows), access.WithAgents(agents))
	reads := &countedGraphReads{Reader: history}
	hub := resource.NewGraphHub(reads, admission, policy, nil)
	return countedEstate{service: resource.NewGraphQueryService(admission, hub, policy, nil), hub: hub, boundary: boundary, window: caller, reads: reads}
}

func TestGraphStatementWholePopulationUnderTheRealAuthority(t *testing.T) {
	estate := newCountedEstate(t, NewAuthority())
	host := invocation.NewScope(invocation.KindHost)
	ctx, admitErr := estate.boundary.Admit(host.Context(t.Context()), graphquery.OperationStatement, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(t, admitErr)
	for _, text := range []string{"MATCH (p:pods) RETURN p ORDER BY p.name", "MATCH (p:pods) RETURN p.name ORDER BY p.name"} {
		request := graphquery.StatementRequest{Target: countedConnection(), Text: text}
		window, err := estate.service.Statement(estate.window, request)
		require.NoError(t, err)
		require.Nil(t, window.Diagnostic)
		require.Contains(t, string(window.Envelope), "web-1")
		answer, err := estate.hub.Statement(ctx, host.Principal(), request)
		require.NoError(t, err)
		assert.Equal(t, window, answer)
	}
}

func TestRelayGraphStatementAdmitsOnlyReadableConnectionsBeforeInfo(t *testing.T) {
	a := NewAuthority()
	estate := newCountedEstate(t, a)
	family := graphtools.New(graphtools.Config{Hub: estate.hub, Reads: idleReads{}, Boundary: estate.boundary})
	h := hostHarness(t, family, nil, func(options *Options) { options.Authority = a })
	require.NoError(t, h.service.SetGraphReads(h.settingsCtx, true))
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "c1", actions.AccessBlocked))
	// The person allows the other one: a connection that no read listed would answer as c1 does.
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "unknown", actions.AccessAllowed))
	rediscover(h.relay)
	session := h.connect(t, nil)
	events := captureRelayAudit(h.relay)
	const tool = "omniview_graph_statement"
	const statement = "MATCH (p:pods {scope: 'namespace=default', name: 'web-0'}) RETURN p.name"
	const procedure = "CALL graph.catalog({facet:'edgeTypes'}) YIELD src_kind, dst_kind RETURN src_kind, dst_kind"
	var sessionID string
	ask := func(connection, text string, want sdkaction.Outcome, audited string) string {
		t.Helper()
		reply, failed := callText(t, session, tool, map[string]any{
			"text": text, "connections": []any{map[string]any{"plugin": "kubernetes", "connection_id": connection}},
		})
		require.Equal(t, want == sdkaction.OutcomeDenied || text == procedure, failed, reply)
		require.Len(t, events, 3)
		var invocationID string
		for _, outcome := range []string{auditAdmitted, "dispatched", string(want)} {
			event := <-events
			require.Equal(t, outcome, event.Outcome)
			require.Equal(t, tool, event.Tool)
			require.Equal(t, graphquery.OperationStatement, event.Operation)
			if sessionID == "" {
				require.NotEmpty(t, event.SessionID)
				sessionID = event.SessionID
			}
			if invocationID == "" {
				require.NotEmpty(t, event.InvocationID)
				invocationID = event.InvocationID
			}
			require.Equal(t, sessionID, event.SessionID)
			require.Equal(t, invocationID, event.InvocationID)
			wire, err := json.Marshal(event)
			require.NoError(t, err)
			require.NotContains(t, string(wire), text)
			require.NotContains(t, string(wire), "web-0")
			if outcome == string(want) && audited != "" {
				require.Equal(t, "kubernetes", event.PluginID)
				require.Equal(t, audited, event.ConnectionID)
			} else {
				require.Equal(t, ident.HostPlugin, event.PluginID)
				require.Empty(t, event.ConnectionID)
			}
		}
		return reply
	}

	blocked := ask("c1", statement, sdkaction.OutcomeDenied, "")
	require.Equal(t, "FORBIDDEN: "+apperror.ResourceSentence("FORBIDDEN"), blocked)
	require.Equal(t, blocked, ask("unknown", statement, sdkaction.OutcomeDenied, "unknown"))
	require.Contains(t, ask("c1", procedure, sdkaction.OutcomeFailed, ""), "INVALID_REQUEST")
	require.Zero(t, estate.reads.infos.Load())
	require.Zero(t, estate.reads.statements.Load())

	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "c1", actions.AccessAllowed))
	rediscover(h.relay)
	require.Contains(t, ask("c1", statement, sdkaction.OutcomeSucceeded, "c1"), `"rows":[[{"string":"web-0"}]]`)
	require.Equal(t, int32(1), estate.reads.infos.Load())
	require.Equal(t, int32(2), estate.reads.statements.Load(), "plan and run")
	require.Contains(t, ask("c1", "MATCH (", sdkaction.OutcomeFailed, "c1"), `"diagnostic"`)
	require.Equal(t, int32(3), estate.reads.statements.Load(), "the language refused the plan")

	// A window still reaches the language for procedures, even when the reference does not support one.
	window, err := estate.service.Statement(estate.window, graphquery.StatementRequest{Target: countedConnection(), Text: procedure})
	require.NoError(t, err)
	require.NotNil(t, window.Diagnostic)
	require.Equal(t, int32(4), estate.reads.statements.Load())
}

// The reads that count, each as a window asks it, and what the history holds: two pods, one node and one replica set.
func (e countedEstate) counts(t *testing.T) ([]graphquery.CountRow, graphquery.Dependents, graphquery.Neighbourhood, graphquery.Linked) {
	t.Helper()
	found, err := e.service.Find(e.window, graphquery.FindRequest{Target: countedConnection(), Count: &graphquery.FindCount{Types: []string{"pods", "nodes", "replicasets"}}})
	require.NoError(t, err)
	dependents, err := e.service.Dependents(e.window, graphquery.DependentsRequest{Target: countedTarget(countedNode())})
	require.NoError(t, err)
	hood, err := e.service.Neighbourhood(e.window, graphquery.NeighbourhoodRequest{Target: countedTarget(countedPod("web-0")), Up: 1, Down: 1, Counts: true})
	require.NoError(t, err)
	linked, err := e.service.Linked(e.window, graphquery.LinkedRequest{
		Target: countedConnection(), Roots: []resourcev2.ResourceReference{countedPod("web-0"), countedPod("web-1")}, Types: []string{"nodes", "replicasets"},
	})
	require.NoError(t, err)
	return found.Counts, dependents, hood, linked
}

// A window of the host that asks the counts of its own cluster is told them. The relay's authority authorizes a window for every resource of every connection, which is what the hub needs to
// know of a population before it counts it, and nothing but the authority can say so: when the service is built without that proof, the same window is told that nothing was counted, and a
// count that the history made of what the window may not read is never told as the whole.
func TestAWindowIsToldTheCountsOfItsClusterThroughTheServiceUnderTheRealAuthority(t *testing.T) {
	rows, dependents, hood, linked := newCountedEstate(t, NewAuthority()).counts(t)

	assert.Equal(t, []graphquery.CountRow{
		{Plugin: "kubernetes", Connection: "c1", Type: "pods", Count: &graphquery.Count{N: 2, AtLeast: false}, Reason: ""},
		{Plugin: "kubernetes", Connection: "c1", Type: "nodes", Count: &graphquery.Count{N: 1, AtLeast: false}, Reason: ""},
		{Plugin: "kubernetes", Connection: "c1", Type: "replicasets", Count: &graphquery.Count{N: 1, AtLeast: false}, Reason: ""},
	}, rows, "each type of the connection is counted exactly, and none is answered as one that was not counted")

	assert.Empty(t, dependents.Reason)
	assert.Equal(t, &graphquery.Count{N: 2, AtLeast: false}, dependents.Total, "the two pods run on the node")
	assert.Equal(t, []graphquery.TypeCount{{Type: "pods", Count: graphquery.Count{N: 2, AtLeast: false}}}, dependents.ByType)

	require.NotNil(t, hood.Counts)
	assert.Empty(t, hood.Counts.Reason)
	assert.Equal(t, &graphquery.Count{N: 2, AtLeast: false}, hood.Counts.Total, "the node it runs on and the replica set that owns it")
	assert.Len(t, hood.Counts.ByRelationship, 2)

	require.Len(t, linked.Roots, 2)
	for i, root := range linked.Roots {
		assert.True(t, root.Found, "root %d", i)
		assert.Len(t, root.Nodes, 2, "root %d", i)
		assert.Equal(t, graphquery.Count{N: 2, AtLeast: false}, root.Count, "root %d: a count that nothing narrowed is exact", i)
	}
}

func TestAWindowIsToldNothingWasCountedWhenTheServiceIsBuiltOverAnAuthorityThatSaysNothingOfAPopulation(t *testing.T) {
	allowed := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	rows, dependents, hood, linked := newCountedEstate(t, allowed).counts(t)

	require.Len(t, rows, 3)
	for _, row := range rows {
		assert.Nil(t, row.Count, row.Type)
		assert.Equal(t, graphquery.CountNotCounted, row.Reason, row.Type)
	}
	assert.Nil(t, dependents.Total)
	assert.Equal(t, graphquery.CountNotCounted, dependents.Reason)
	require.NotNil(t, hood.Counts)
	assert.Nil(t, hood.Counts.Total)
	assert.Equal(t, graphquery.CountNotCounted, hood.Counts.Reason)
	require.Len(t, linked.Roots, 2)
	for i, root := range linked.Roots {
		assert.Equal(t, graphquery.Count{N: 2, AtLeast: true}, root.Count, "root %d: what was listed is a lower bound of what it links to, and never told as all of it", i)
	}
}

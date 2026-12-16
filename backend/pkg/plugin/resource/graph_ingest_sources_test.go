package resource

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func ingestWindow() invocation.Principal { return invocation.ForWindow(nil, "", nil).Principal() }

func ingestNamed(connections ...string) []invocation.Target {
	named := make([]invocation.Target, len(connections))
	for i, connection := range connections {
		named[i] = invocation.Target{Provider: "p1", Connection: connection, ResourceType: "", Object: "", Action: "", Scope: nil}
	}
	return named
}

// requireTheNamesOf holds the policy over the ingest to what a connection names: a resource of the populations it observes is named through the connection, with the
// provider and the authority of its route, and a resource outside them is named by none.
func requireTheNamesOf(t *testing.T, ingest *GraphIngest, connection string, named []graphhistory.Ref, unnamed ...graphhistory.Ref) {
	t.Helper()
	reach, err := access.New(ingest).Reach(testInvocationContext(), ingestWindow(), ingestNamed(connection))
	require.NoError(t, err)
	for _, ref := range named {
		located, isLocated := reach.Locate(ref)
		require.True(t, isLocated, "%v", ref)
		assert.Equal(t, "p1", located.PluginID)
		assert.Equal(t, connection, located.Route.Connection)
		assert.Equal(t, "p1", located.Reference.Address.Provider)
		assert.NotEmpty(t, located.Reference.Address.Authority)
		assert.Equal(t, ref.Type, located.Reference.Address.Type)
		assert.Equal(t, ref.Name, located.Reference.Address.ID)
	}
	for _, ref := range unnamed {
		_, isLocated := reach.Locate(ref)
		assert.False(t, isLocated, "%v is outside the populations it reads", ref)
	}
}

func TestIngestSourcesListsTheConnectionsTheHostHasOpenInOrder(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	assert.Empty(t, rig.ingest.Connected())

	rig.ingest.connectionReady("p1", "conn-2")
	rig.ingest.connectionReady("p1", "conn-1")

	assert.Equal(t, []access.Key{{Plugin: "p1", Connection: "conn-1"}, {Plugin: "p1", Connection: "conn-2"}}, rig.ingest.Connected())
	var inert *GraphIngest
	assert.Empty(t, inert.Connected(), "a host without an ingest has no connection that is recorded")
}

func TestIngestSourcesSaysWhatAConnectionObservesNowAndNamesTheResourcesOfIt(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	ingestBaselineOfBoth(t, rig)

	observation, err := rig.ingest.Observe(context.Background(), "p1", "conn-1")

	require.NoError(t, err)
	assert.Equal(t, "p1", observation.Provider)
	require.Len(t, observation.Types, 2)
	for i, typ := range []string{"nodes", "pods"} {
		assert.Equal(t, typ, observation.Types[i].Type, "the types are sorted")
		assert.Equal(t, graphhistory.Environment("env-1"), observation.Types[i].Environment)
		assert.NotEmpty(t, observation.Types[i].Authority, "the authority of the connection's own session names the resource")
		assert.Equal(t, []string{""}, observation.Types[i].Scopes, "a type that is listed in every scope is read in every scope")
	}
	assert.Empty(t, observation.Unobserved)

	reach, err := access.New(rig.ingest).Reach(testInvocationContext(), ingestWindow(), nil)
	require.NoError(t, err)
	assert.Equal(t, []graphhistory.Population{{Environment: "env-1", Type: "nodes", Scope: ""}, {Environment: "env-1", Type: "pods", Scope: ""}}, reach.Allow())
	located, found := reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "", Name: "pod-1"})
	require.True(t, found)
	assert.Equal(t, "p1", located.PluginID)
	assert.Equal(t, "conn-1", located.Route.Connection)
	assert.Equal(t, "pod-1", located.Reference.Address.ID)
	assert.Equal(t, "p1", located.Reference.Address.Provider)
	_, found = reach.Locate(graphhistory.Ref{Environment: "env-other", Type: "pods", Scope: "", Name: "pod-1"})
	assert.False(t, found, "a resource of another environment is not named")
	_, found = reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "events", Scope: "", Name: "e"})
	assert.False(t, found, "nor one of a type that is not observed")
	_, found = reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: "not a scope key=%zz", Name: "pod-1"})
	assert.False(t, found)

	requireTheNamesOf(t, rig.ingest, "conn-1", []graphhistory.Ref{{Environment: "env-1", Type: "pods", Scope: "", Name: "pod-1"}, {Environment: "env-1", Type: "nodes", Scope: "", Name: "node-1"}},
		graphhistory.Ref{Environment: "env-other", Type: "pods", Scope: "", Name: "pod-1"})
}

func TestIngestSourcesSaysWhyAConnectionReadsNothing(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	policy := access.New(rig.ingest)
	ask := func(typ string) access.Reason {
		target := ingestNamed("conn-1")[0]
		target.ResourceType = typ
		reach, err := policy.Reach(testInvocationContext(), ingestWindow(), []invocation.Target{target})
		require.NoError(t, err)
		require.Len(t, reach.Connections(), 1)
		return reach.Connections()[0].Reason
	}
	_, err := rig.ingest.Observe(context.Background(), "p1", "conn-1")
	require.ErrorIs(t, err, access.ErrNotConnected)
	assert.Equal(t, access.NotConnected, ask(""), "a connection that is not connected is read by nobody")

	rig.ingest.connectionReady("p1", "conn-1")
	require.Eventually(t, func() bool {
		observation, observeErr := rig.ingest.Observe(context.Background(), "p1", "conn-1")
		return observeErr == nil && len(observation.Unobserved) == 2
	}, 10*time.Second, time.Millisecond, "the plan names the types that the connection does not observe yet")
	observation, err := rig.ingest.Observe(context.Background(), "p1", "conn-1")
	require.NoError(t, err)
	assert.Empty(t, observation.Types)
	assert.ElementsMatch(t, []access.Unobserved{{Type: "nodes", Reason: access.Pending}, {Type: "pods", Reason: access.Pending}}, observation.Unobserved,
		"a type whose listing is not taken yet is pending")
	assert.Equal(t, access.NotObserved, ask("pods"), "a kind of the plan that is not listed yet is to be asked again")
	assert.Equal(t, access.NeverRecorded, ask("events"), "a kind that is in no plan was never recorded")
	assert.Equal(t, access.NeverRecorded, ask(""), "and so is a connection that observes none of its kinds")

	var inert *GraphIngest
	reach, err := access.New(inert).Reach(testInvocationContext(), ingestWindow(), ingestNamed("conn-1"))
	require.NoError(t, err)
	assert.Equal(t, access.NeverRecorded, reach.Connections()[0].Reason, "a host without an ingest records nothing")
}

func TestIngestSourcesNamesTheTypesAConnectionDoesNotObserveNow(t *testing.T) {
	rig := newReachRig(t, resourcev2.QueryScope{})
	rig.refuseFor(reachRestricted, "nodes")
	rig.recordFull(t)
	rig.ingest.connectionReady("p1", reachRestricted)
	pods := rig.session(t, reachRestricted, "pods")
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-p1", ingestNodeName("node-1"), nil))
	rig.observes(t, reachRestricted, "pods")

	observation, err := rig.ingest.Observe(context.Background(), "p1", reachRestricted)

	require.NoError(t, err)
	require.Len(t, observation.Types, 1)
	assert.Equal(t, "pods", observation.Types[0].Type, "the pods its credential reads")
	require.Eventually(t, func() bool {
		observation, err = rig.ingest.Observe(context.Background(), "p1", reachRestricted)
		return err == nil && slices.Contains(observation.Unobserved, access.Unobserved{Type: "nodes", Reason: access.Refused})
	}, 10*time.Second, time.Millisecond, "the nodes it was refused are of its plan, and it does not observe them: the plugin answered FORBIDDEN, which is told as refused")
	assert.Len(t, observation.Unobserved, 1)
	reach, err := access.New(rig.ingest).Reach(testInvocationContext(), ingestWindow(), ingestNamed(reachFull, reachRestricted))
	require.NoError(t, err)
	assert.Equal(t, []graphhistory.Population{{Environment: "env-1", Type: "nodes", Scope: ""}, {Environment: "env-1", Type: "pods", Scope: ""}}, reach.Allow(),
		"two connections to one cluster are one copy of each population")
	requireTheNamesOf(t, rig.ingest, reachRestricted, []graphhistory.Ref{{Environment: "env-1", Type: "pods", Scope: "", Name: "pod-1"}},
		graphhistory.Ref{Environment: "env-1", Type: "nodes", Scope: "", Name: "node-1"})
}

func TestUnobservedTypesPreservesGapsAndRefusalsAcrossThePlan(t *testing.T) {
	plan := ingestPlan{types: []ingestType{{typ: "a"}, {typ: "b"}, {typ: "c"}, {typ: "d"}, {typ: "e"}}}
	observed := []ingestReached{{typ: "b"}, {typ: "d"}}
	sources := map[string]*ingestSource{"c": {}}
	sources["c"].refused.Store(true)

	assert.Equal(t, []access.Unobserved{
		{Type: "a", Reason: access.Pending},
		{Type: "c", Reason: access.Refused},
		{Type: "e", Reason: access.Pending},
	}, unobservedTypes(plan, observed, sources))
}

func TestIngestSourcesNamesTheScopesATypeListed(t *testing.T) {
	selected := []string{"a", "b"}
	scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &selected}, {Dimension: "zone", Match: resourcev2.ScopeAny, Values: nil}}
	rig := newReachRig(t, scope, "namespace", "zone")
	rig.refuseFor(reachRestricted, "nodes")
	podIn := func(open scriptedSourceOpen, namespace, name string) resourcev2.SourceObservation {
		observation := ingestObservation(open, name, "uid-"+name, ingestNodeName("node-1"), nil)
		observation.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}, {Dimension: "zone", Value: "z"}}
		return observation
	}
	rig.ingest.connectionReady("p1", reachRestricted)
	restricted := rig.session(t, reachRestricted, "pods")
	ingestSnapshot(restricted, resourcev2.EnumerationExhausted, podIn(restricted, "a", "pod-a"))
	rig.observes(t, reachRestricted, "pods")
	inA := graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "a"}, {Dimension: "zone", Value: "z"}})
	inB := graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "b"}, {Dimension: "zone", Value: "z"}})

	observation, err := rig.ingest.Observe(context.Background(), "p1", reachRestricted)

	require.NoError(t, err)
	require.Len(t, observation.Types, 1)
	assert.Equal(t, []string{inA}, observation.Types[0].Scopes, "a type written by the scopes its members name is observed in the scopes that were listed")
	reach, err := access.New(rig.ingest).Reach(testInvocationContext(), ingestWindow(), ingestNamed(reachRestricted))
	require.NoError(t, err)
	assert.Equal(t, []graphhistory.Population{{Environment: "env-1", Type: "pods", Scope: inA}}, reach.Allow())
	_, found := reach.Locate(graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: inB, Name: "pod-b"})
	assert.False(t, found, "a scope the connection did not list is not named, though another connection may have recorded it")
	requireTheNamesOf(t, rig.ingest, reachRestricted, []graphhistory.Ref{{Environment: "env-1", Type: "pods", Scope: inA, Name: "pod-a"}},
		graphhistory.Ref{Environment: "env-1", Type: "pods", Scope: inB, Name: "pod-b"})
}

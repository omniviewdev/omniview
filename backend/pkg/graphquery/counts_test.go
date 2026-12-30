package graphquery

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Counts, facts and dependents. What a read counts is not what it lists: the history keeps the count of each population and walks what a walk reaches without a bound on its nodes, so a
// count is not cut by the nodes an answer holds. Every count is the history's, held to what the caller may read.

func asJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

func TestNeighbourhoodCountsTheFirstHopWhateverTheWalkReachedAndNamesTheFactsAsked(t *testing.T) {
	f := newFixture(t, false)

	got, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), MaxNodes: 1, Counts: true, CountBy: "ready"})

	require.NoError(t, err)
	assert.Len(t, got.Nodes, 1, "the walk holds the root alone")
	require.NotNil(t, got.Counts)
	assert.Equal(t, &Count{N: 2, AtLeast: false}, got.Counts.Total, "and the count of the first hop is not cut by it")
	assert.ElementsMatch(t, []RelationshipCount{
		{Relationship: "owns", Sense: SenseInverse, Direction: CountUp, Type: "replicasets", Count: Count{N: 1}},
		{Relationship: "runs_on", Sense: SenseForward, Direction: CountDown, Type: "nodes", Count: Count{N: 1}},
	}, got.Counts.ByRelationship)
	var groups []map[string]any
	require.NoError(t, json.Unmarshal([]byte(asJSON(t, got.Counts.ByAttribute)), &groups))
	assert.ElementsMatch(t, []map[string]any{
		{"value": true, "count": map[string]any{"n": 1.0, "atLeast": false}},
		{"count": map[string]any{"n": 1.0, "atLeast": false}},
	}, groups, "by the value of the fact, and the resources that hold none in a group of their own")

	plain, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1, Attributes: []string{"ready", "replicas", "nothing"}})
	require.NoError(t, err)
	assert.Nil(t, plain.Counts, "an answer that was not asked to count has no counts")
	facts := map[string]string{}
	for _, node := range plain.Nodes {
		facts[node.Resource.Reference.Address.ID] = string(node.Attributes)
	}
	assert.JSONEq(t, `{}`, facts["web-0"], "a name that nothing holds is absent, never a null")
	assert.JSONEq(t, `{"replicas":2}`, facts["rs-1"])
	assert.JSONEq(t, `{"ready":true}`, facts["node-1"])
}

func TestFirstHopCannotCountAReplacementBetweenReads(t *testing.T) {
	for _, scenario := range []string{"pinned", "no watermark", "no watermark or named incarnation", "absent"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFixture(t, false)
			target := f.pod("web-0")
			if scenario == "no watermark or named incarnation" {
				target = withoutIncarnation(target)
			}
			if scenario == "absent" {
				target = f.pod("ghost")
			}
			f.hub.reader = &liar{
				Reader: f.reader,
				neighbourhood: func(q graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
					walk, err := f.reader.Neighbourhood(f.ctx, q)
					if scenario != "pinned" {
						walk.Settled = ""
					}
					return walk, err
				},
				tally: func(q graphhistory.TallyQuery) (graphhistory.TallyResult, error) {
					replacement := upsertOf(namespaceDefault, q.Root.Name, "6", "replacement")
					require.NoError(t, f.ref.Update(graphhistory.Population{Environment: f.env, Type: "pods"}, []graphhistory.Upsert{replacement}, nil))
					return f.reader.Tally(f.ctx, q)
				},
			}
			got, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: target, Counts: true})
			require.NoError(t, err)
			if scenario == "pinned" {
				require.NotNil(t, got.Counts)
				require.Equal(t, &Count{N: 2}, got.Counts.Total, "the original pod has two links and its replacement has none")
			} else {
				require.Nil(t, got.Counts, "no tally of a different incarnation may fill the slot")
			}
		})
	}
}

func TestFirstHopCannotCountThePreviousRootWhenTheWalkIsNewerThanSettlement(t *testing.T) {
	f := newFixture(t, false)
	f.hub.reader = &liar{
		Reader: f.reader,
		neighbourhood: func(q graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
			// A current read can see a commit made after it took its watermark.
			settled := f.ref.Clock()
			replacement := upsertOf(namespaceDefault, q.Root.Name, "6", "replacement")
			require.NoError(t, f.ref.Update(graphhistory.Population{Environment: f.env, Type: "pods"}, []graphhistory.Upsert{replacement}, nil))
			walk, err := f.reader.Neighbourhood(f.ctx, q)
			walk.Settled = settled
			return walk, err
		},
	}

	got, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: withoutIncarnation(f.pod("web-0")), Counts: true})
	require.NoError(t, err)
	require.Len(t, got.Nodes, 1)
	require.Equal(t, "replacement", *got.Nodes[0].Resource.Reference.Incarnation)
	require.Nil(t, got.Counts, "a tally pinned to the previous pod must not fill the new pod's count slot")
}

func TestFirstHopIncludesCoverageAndSettlementOutsideTheWalk(t *testing.T) {
	f := newFixture(t, false)
	f.hub.reader = &liar{Reader: f.reader, tally: func(q graphhistory.TallyQuery) (graphhistory.TallyResult, error) {
		out, err := f.reader.Tally(f.ctx, q)
		out.Coverage = unobserved(graphhistory.Population{Environment: f.env, Type: "nodes"})
		out.Settled = f.began
		return out, err
	}}
	got, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), MaxNodes: 1, Counts: true})
	require.NoError(t, err)
	require.Len(t, got.Nodes, 1)
	require.Equal(t, &Count{N: 2}, got.Counts.Total)
	assert.True(t, got.Coverage.Partial)
	assert.Equal(t, []Population{{Connection: "c1", Type: "nodes"}}, got.Coverage.Unobserved)
	assert.Equal(t, 1, got.Coverage.UnobservedTotal)
	assert.Equal(t, Instant(f.began), got.Settled)
}

func TestNeighbourhoodHasNoCountsForAResourceThatHasNoStateAtTheInstant(t *testing.T) {
	f := newFixture(t, false)

	got, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), At: "1", Counts: true})

	require.NoError(t, err)
	assert.Empty(t, got.Nodes)
	assert.Nil(t, got.Counts, "nothing is counted of a resource that did not exist")
}

func TestCountsAndFactsAreTheAnswerOfACallerThatReadsNoneOfWhatItMayNotRead(t *testing.T) {
	without, with := newFixture(t, false), newFixture(t, true)
	reads := map[string]func(*fixture) (any, error){
		"neighbourhood": func(f *fixture) (any, error) {
			return f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.pod("web-1"), Up: 1, Down: 1, Attributes: []string{"ready"}, Counts: true, CountBy: "ready"})
		},
		"linked": func(f *fixture) (any, error) {
			return f.hub.Linked(f.ctx, f.principal, LinkedRequest{Target: f.connection(), Roots: f.linkedRoots(), Types: []string{"nodes", "pods", "replicasets", "secrets"}})
		},
		"dependents": func(f *fixture) (any, error) {
			return f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.node()})
		},
		"find": func(f *fixture) (any, error) {
			return f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Count: &FindCount{Types: []string{"pods", "secrets"}}})
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			left, err := read(without)
			require.NoError(t, err)
			right, err := read(with)
			require.NoError(t, err)

			assert.Equal(t, left, right, "a population the caller may not read changes nothing of what it is told, exact or not")
		})
	}
	_, hidden := with.hub.Dependents(with.ctx, with.principal, DependentsRequest{Target: with.secret("token")})
	_, absent := with.hub.Dependents(with.ctx, with.principal, DependentsRequest{Target: with.secret("ghost")})
	_, never := without.hub.Dependents(without.ctx, without.principal, DependentsRequest{Target: without.secret("token")})
	require.Error(t, hidden)
	assert.Equal(t, absent.Error(), hidden.Error(), "a resource of a type that the caller may not read is answered as one that was never recorded")
	assert.Equal(t, never.Error(), hidden.Error(), "whether or not the type is recorded at all")
}

func TestNarrowAdmissionWithholdsWholePopulationCounts(t *testing.T) {
	without, with := newFixture(t, false), newFixture(t, false)
	hidden := withFacts(upsertOf(namespaceDefault, "hidden", "1", "uid-hidden", edgeOf(nodeRef(with), "runs_on", graphhistory.SenseForward)), `{"phase":"private"}`)
	require.NoError(t, with.ref.Update(graphhistory.Population{Environment: with.env, Type: "pods"}, []graphhistory.Upsert{hidden}, nil))
	for _, f := range []*fixture{without, with} {
		f.denied["hidden"] = true
		f.hub.wholePopulation = func(_ context.Context, _ string, location access.Location) bool {
			return location.Reference.Address.Type != "pods"
		}
	}
	read := func(f *fixture) (Matches, Neighbourhood, Dependents) {
		rows, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Count: &FindCount{Types: []string{"pods", "nodes"}}})
		require.NoError(t, err)
		require.Len(t, rows.Counts, 2)
		assert.Nil(t, rows.Counts[0].Count)
		assert.Equal(t, CountNotCounted, rows.Counts[0].Reason)
		assert.Equal(t, &Count{N: 1}, rows.Counts[1].Count)

		hood, err := f.hub.Neighbourhood(f.ctx, f.principal, NeighbourhoodRequest{Target: f.node(), Up: 1, MaxNodes: 3, Counts: true, CountBy: "phase"})
		require.NoError(t, err)
		require.NotNil(t, hood.Counts)
		assert.JSONEq(t, `{"reason":"notCounted","byRelationship":[]}`, asJSON(t, hood.Counts))
		assert.Equal(t, []string{"node-1", "web-0", "web-1"}, anchoredNames(hood))
		assert.False(t, hood.Truncation.Truncated)

		deps, err := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.node()})
		require.NoError(t, err)
		assert.Equal(t, CountNotCounted, deps.Reason)
		assert.Nil(t, deps.Total)
		assert.Empty(t, deps.ByType)
		assert.NotContains(t, asJSON(t, deps), `"total"`)
		return rows, hood, deps
	}
	left, walk, dependents := read(without)
	right, otherWalk, otherDependents := read(with)
	assert.Equal(t, left, right)
	assert.Equal(t, walk, otherWalk)
	assert.Equal(t, dependents, otherDependents)
}

func TestUnknownPopulationAdmissionCannotCertifyCounts(t *testing.T) {
	f := newFixture(t, false)
	f.hub.wholePopulation = nil
	got, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Count: &FindCount{Types: []string{"pods"}}})
	require.NoError(t, err)
	assert.Equal(t, []CountRow{{Plugin: "kubernetes", Connection: "c1", Type: "pods", Reason: CountNotCounted}}, got.Counts)
	assert.Empty(t, got.Settled)
	assert.Zero(t, f.reader.readCount(), "a count the caller cannot use must not spend scan capacity")
}

func TestDependentsCountsWhatDependsOnAResourceAndNeverListsIt(t *testing.T) {
	f := newFixture(t, false)
	ask := func(request DependentsRequest) Dependents {
		got, err := f.hub.Dependents(f.ctx, f.principal, request)
		require.NoError(t, err)
		return got
	}

	node := ask(DependentsRequest{Target: f.node()})
	owner := ask(DependentsRequest{Target: f.set()})
	pod := ask(DependentsRequest{Target: f.pod("web-0")})

	assert.Equal(t, Dependents{Page: node.Page, Total: &Count{N: 2}, ByType: []TypeCount{{Type: "pods", Count: Count{N: 2}}}}, node, "the pods run on the node: they read to it, and depend on it")
	assert.Equal(t, &Count{N: 2}, owner.Total, "what a resource owns goes with it: the pods depend on the replica set that owns them")
	assert.Equal(t, []TypeCount{{Type: "pods", Count: Count{N: 2}}}, owner.ByType)
	assert.Equal(t, &Count{N: 0}, pod.Total, "nothing depends on a pod here")
	assert.Equal(t, []TypeCount{}, pod.ByType, "and the list is an array on the wire, never null")
	assert.Equal(t, &Count{N: 0}, ask(DependentsRequest{Target: f.node(), Relationships: []string{"owns"}}).Total, "the caller's own relationships replace the table: the node owns nothing")
	assert.Equal(t, &Count{N: 2}, ask(DependentsRequest{Target: f.node(), Relationships: []string{"runs_on"}, Depth: 1}).Total)
	assert.Equal(t, &Count{N: 0}, ask(DependentsRequest{Target: f.node(), Relationships: []string{"consumes"}}).Total, "a relationship the table does not know is followed up, and nothing reads to the node by it")
}

func TestStoppedDependentSweepMarksTypesFromBothSweeps(t *testing.T) {
	for _, stopUp := range []bool{true, false} {
		f := newFixture(t, false)
		f.hub.reader = &liar{Reader: f.reader, tally: func(q graphhistory.TallyQuery) (graphhistory.TallyResult, error) {
			kind, direction := "replicasets", graphhistory.TallyDown
			if q.Up > 0 {
				kind, direction = "pods", graphhistory.TallyUp
			}
			n := graphhistory.Count{N: 1, AtLeast: (q.Up > 0) == stopUp}
			out := graphhistory.TallyResult{Total: n, ByRelationship: []graphhistory.RelationshipCount{{
				Kind: kind, Direction: direction, Relationship: q.Relationships[0], Sense: graphhistory.SenseForward, Count: n,
			}}}
			if n.AtLeast {
				out.Truncation = graphhistory.Cut(graphhistory.CauseScan)
			}
			return out, nil
		}}
		got, err := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.node()})
		require.NoError(t, err)
		assert.Equal(t, &Count{N: 2, AtLeast: true}, got.Total)
		assert.Equal(t, []TypeCount{
			{Type: "pods", Count: Count{N: 1, AtLeast: true}},
			{Type: "replicasets", Count: Count{N: 1, AtLeast: true}},
		}, got.ByType)
	}
}

func TestDependentsOfAResourceThatNamesAnotherIncarnationIsAnsweredAsOneNeverRecorded(t *testing.T) {
	f := newFixture(t, false)
	stale, other := f.pod("web-0"), "uid-another"
	stale.Reference.Incarnation = &other

	_, err := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: stale})
	_, absent := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.pod("ghost")})

	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(err))
	assert.Equal(t, absent.Error(), err.Error())
	_, current := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.pod("web-0")})
	require.NoError(t, current)
}

func TestHistoryCountsTheVersionsOfAWindowAndProjectsTheFactsAsked(t *testing.T) {
	f := newFixture(t, false)
	counted, err := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: f.pod("web-0"), Count: true})
	require.NoError(t, err)
	stale, other := f.pod("web-0"), "uid-another"
	stale.Reference.Incarnation = &other

	assert.Equal(t, &Count{N: 4, AtLeast: false}, counted.Count)
	assert.Empty(t, counted.Versions)
	assert.NotNil(t, counted.Versions, "an array on the wire, never null")
	assert.Empty(t, counted.Next, "a count has no page")
	_, staleErr := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: stale, Count: true})
	_, absentErr := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: f.pod("ghost"), Count: true})
	require.Error(t, staleErr)
	assert.Equal(t, absentErr.Error(), staleErr.Error(), "a count is not an oracle for a resource that is not the one named")

	require.NoError(t, f.ref.Update(graphhistory.Population{Environment: f.env, Type: "pods", Scope: ""}, []graphhistory.Upsert{
		withFacts(upsertOf(namespaceDefault, "web-0", "5", "uid-web-0", edgeOf(setRef(f), "owns", graphhistory.SenseInverse), edgeOf(nodeRef(f), "runs_on", graphhistory.SenseForward)), `{"phase":"Running","restarts":3}`),
	}, nil))
	projected, err := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: f.pod("web-0"), Attributes: []string{"phase", "nothing"}})
	require.NoError(t, err)
	require.Len(t, projected.Versions, 5)
	assert.JSONEq(t, `{"phase":"Running"}`, string(projected.Versions[0].Attributes), "the facts that were named, and none of the others")
	for _, version := range projected.Versions[1:] {
		assert.NotContains(t, string(version.Attributes), "restarts")
	}
	whole, err := f.hub.History(f.ctx, f.principal, HistoryRequest{Target: f.pod("web-0"), Limit: 1})
	require.NoError(t, err)
	assert.JSONEq(t, `{"phase":"Running","restarts":3}`, string(whole.Versions[0].Attributes), "a history that names no facts holds every recorded fact")
}

func TestAFindReturnsTheFactsAskedForAndItsCursorIsBoundToThem(t *testing.T) {
	f := newFixture(t, false)

	nodes, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "nodes", Attributes: []string{"ready", "nothing"}})
	require.NoError(t, err)
	filtered, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Labels: map[string]string{"rev": "1"}, Type: "replicasets", Attributes: []string{"replicas"}})
	require.NoError(t, err)
	first, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "pods", Limit: 1, Attributes: []string{"ready"}})
	require.NoError(t, err)
	require.NotEmpty(t, first.Next)
	_, wrongFacts := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "pods", Limit: 1, Attributes: []string{"zone"}, Cursor: first.Next})
	next, same := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "pods", Limit: 1, Attributes: []string{"ready"}, Cursor: first.Next})

	require.Len(t, nodes.Matches, 1)
	assert.JSONEq(t, `{"ready":true}`, string(nodes.Matches[0].Attributes))
	require.Len(t, filtered.Matches, 1)
	assert.JSONEq(t, `{"replicas":2}`, string(filtered.Matches[0].Attributes))
	assert.Equal(t, "INVALID_REQUEST", codeOf(wrongFacts), "a cursor is the cursor of one request: the facts are part of it")
	require.NoError(t, same)
	assert.Len(t, next.Matches, 1)
}

// sidebar is the world of the Kubernetes sidebar: twenty types of one connection, in two namespaces, with five hundred resources of each, and three types that the connection does not read
// (one that the plugin refused to list, one that is not read yet and one that nothing recorded).
const (
	sidebarTypes   = 20
	sidebarPerType = 500
)

func sidebarWorld(t *testing.T) *clusters {
	t.Helper()
	c := clusterWorld(t, false)
	observed := make([]access.Observed, 0, sidebarTypes)
	for i := range sidebarTypes {
		typ := fmt.Sprintf("kind-%02d", i)
		upserts := make([]graphhistory.Upsert, 0, sidebarPerType)
		for j := range sidebarPerType {
			scope := sidebarScope("ns-a")
			if j%2 == 1 {
				scope = sidebarScope("ns-b")
			}
			upserts = append(upserts, upsertOf(scope, fmt.Sprintf("r-%04d", j), "1", ""))
		}
		listing(t, c.ref, graphhistory.Population{Environment: c.east, Type: typ, Scope: ""}, upserts...)
		observed = append(observed, access.Observed{Type: typ, Authority: "authority:e1", Environment: c.east, Scopes: []string{""}})
	}
	c.sources = []accesstest.Connection{{
		Key: access.Key{Plugin: "kubernetes", Connection: "e1"}, Provider: "kubernetes", Observed: observed,
		Unobserved: []access.Unobserved{{Type: "vaults", Reason: access.Refused}, {Type: "jobs", Reason: access.Pending}},
	}}
	return c.open()
}

func sidebarScope(namespace string) string {
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: namespace}})
}

func sidebarTypeNames() []string {
	types := make([]string, 0, sidebarTypes+3)
	for i := range sidebarTypes {
		types = append(types, fmt.Sprintf("kind-%02d", i))
	}
	return append(types, "vaults", "jobs", "ghosts")
}

func countRowsOf(rows []CountRow) map[string]CountRow {
	byType := make(map[string]CountRow, len(rows))
	for _, row := range rows {
		byType[row.Type] = row
	}
	return byType
}

func TestAFindThatCountsAnswersTheRowsTheSidebarDrawsOfOneScopeAndOfEveryScope(t *testing.T) {
	c := sidebarWorld(t)
	scope := []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "ns-a"}}
	ask := func(scope []resourcev2.ScopeEntry) Matches {
		before := c.seam.calls
		got, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Scope: scope, Count: &FindCount{Types: sidebarTypeNames()}})
		require.NoError(t, err)
		assert.Equal(t, 2, c.seam.calls-before, "the types of the sidebar are counted in one read of the history, and the host asks it whether it can serve the call")
		assert.Empty(t, got.Matches, "a find that counts lists nothing")
		assert.NotNil(t, got.Matches)
		return got
	}

	one, every := ask(scope), ask(nil)

	require.Len(t, one.Counts, sidebarTypes+3, "one row for each type that was asked for, in the order it was asked for")
	require.Len(t, every.Counts, sidebarTypes+3)
	for i, typ := range sidebarTypeNames()[:sidebarTypes] {
		assert.Equal(t, CountRow{Plugin: "kubernetes", Connection: "e1", Type: typ, Count: &Count{N: sidebarPerType / 2}}, one.Counts[i], "the resources of the type in the namespace, exact")
		assert.Equal(t, CountRow{Plugin: "kubernetes", Connection: "e1", Type: typ, Count: &Count{N: sidebarPerType}}, every.Counts[i], "and in every namespace the caller reads")
	}
	for _, answer := range []Matches{one, every} {
		rows := countRowsOf(answer.Counts)
		assert.Equal(t, CountRow{Plugin: "kubernetes", Connection: "e1", Type: "vaults", Count: nil, Reason: CountRefused}, rows["vaults"], "a type that the plugin refused to list is not counted as zero")
		assert.Equal(t, CountRow{Plugin: "kubernetes", Connection: "e1", Type: "jobs", Count: nil, Reason: CountPending}, rows["jobs"], "one that is not read yet says so")
		assert.Equal(t, CountRow{Plugin: "kubernetes", Connection: "e1", Type: "ghosts", Count: nil, Reason: CountNeverRecorded}, rows["ghosts"])
	}
}

func TestAFindThatCountsSaysAtLeastForACountThatABoundStoppedAndNeverForAnythingElse(t *testing.T) {
	c := sidebarWorld(t)
	asked := FindRequest{Target: clusterTarget("e1"), Count: &FindCount{Types: []string{"kind-00", "kind-01"}}}
	stopped := func(truncation graphhistory.Truncation) *liar {
		return &liar{Reader: c.seam, count: func(query graphhistory.CountQuery) (graphhistory.CountResult, error) {
			return graphhistory.CountResult{
				Populations: []graphhistory.PopulationCount{{Population: query.Allow[0], Count: graphhistory.Count{N: graphhistory.MaxCount, AtLeast: true}}},
				Truncation:  truncation,
			}, nil
		}}
	}

	c.hub.reader = stopped(graphhistory.Cut(graphhistory.CauseScan))
	got, err := c.hub.Find(c.ctx, c.caller, asked)
	require.NoError(t, err)
	assert.Equal(t, &Count{N: MaxCount, AtLeast: true}, got.Counts[0].Count, "at least the bound, and not the number of resources")
	assert.Equal(t, &Count{N: 0, AtLeast: false}, got.Counts[1].Count, "a population that the history lists no resource of is an exact zero")
	assert.Equal(t, Truncation{Truncated: true, Causes: []Cause{CauseScan}}, got.Truncation, "the answer names the bound")

	c.hub.reader = stopped(graphhistory.Truncation{})
	_, err = c.hub.Find(c.ctx, c.caller, asked)
	assert.Equal(t, "INTERNAL", codeOf(err), "a count that was stopped and does not say that a bound did it is the fault of the history")
}

func TestAFindThatCountsCountsTwoConnectionsToOneClusterOnceAndNeverSumsEnvironments(t *testing.T) {
	c := newClusters(t).open()

	got, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Count: &FindCount{Types: []string{"nodes", "pods"}}}, WithTargets(alsoTarget("e2", ""), alsoTarget("w1", "")))

	require.NoError(t, err)
	assert.Equal(t, []CountRow{
		{Plugin: "kubernetes", Connection: "e1", Type: "nodes", Count: &Count{N: 1}},
		{Plugin: "kubernetes", Connection: "e1", Type: "pods", Count: &Count{N: 1}},
		{Plugin: "kubernetes", Connection: "w1", Type: "nodes", Count: nil, Reason: CountNeverRecorded},
		{Plugin: "kubernetes", Connection: "w1", Type: "pods", Count: &Count{N: 2}},
	}, got.Counts, "the connection e2 reads what e1 reads, which is counted once through the first of them, and another cluster is a count of its own")
}

func TestFindCountPartitionsWildcardByFirstOwner(t *testing.T) {
	c := newClusters(t)
	other := upsertOf(sidebarScope("other"), "another", "1", "another-uid")
	require.NoError(t, c.ref.Update(graphhistory.Population{Environment: c.east, Type: "pods"}, []graphhistory.Upsert{other}, nil))
	c.sources[0].Observed = []access.Observed{{Type: "pods", Authority: "authority-of-e1", Environment: c.east, Scopes: []string{namespaceDefault}}}
	c.open()
	count := func(first, second string) []CountRow {
		got, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget(first), Count: &FindCount{Types: []string{"pods"}}}, WithTargets(alsoTarget(second, "")))
		require.NoError(t, err)
		return got.Counts
	}
	assert.Equal(t, []CountRow{
		{Plugin: "kubernetes", Connection: "e1", Type: "pods", Count: &Count{N: 1}},
		{Plugin: "kubernetes", Connection: "e2", Type: "pods", Count: &Count{N: 1}},
	}, count("e1", "e2"))
	assert.Equal(t, []CountRow{
		{Plugin: "kubernetes", Connection: "e2", Type: "pods", Count: &Count{N: 2}},
	}, count("e2", "e1"))
	c.hub.wholePopulation = func(_ context.Context, _ string, loc access.Location) bool { return loc.Route.Connection != "e1" }
	assert.Equal(t, []CountRow{
		{Plugin: "kubernetes", Connection: "e1", Type: "pods", Reason: CountNotCounted},
		{Plugin: "kubernetes", Connection: "e2", Type: "pods", Reason: CountNotCounted},
	}, count("e1", "e2"), "a wildcard must not recover a restricted earlier population")
}

func TestFindCountNeverSubtractsAnUnknownPrefixAsExact(t *testing.T) {
	c := newClusters(t)
	c.sources[0].Observed = []access.Observed{{Type: "pods", Authority: "authority-of-e1", Environment: c.east, Scopes: []string{namespaceDefault}}}
	c.open()
	c.hub.reader = &liar{Reader: c.seam, count: func(q graphhistory.CountQuery) (graphhistory.CountResult, error) {
		return graphhistory.CountResult{
			Populations: []graphhistory.PopulationCount{
				{Population: q.Allow[0], Count: graphhistory.Count{N: 6, AtLeast: true}},
				{Population: q.Allow[1], Count: graphhistory.Count{N: 8, AtLeast: true}},
			},
			Truncation: graphhistory.Cut(graphhistory.CauseScan),
		}, nil
	}}
	got, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Count: &FindCount{Types: []string{"pods"}}}, WithTargets(alsoTarget("e2", "")))
	require.NoError(t, err)
	assert.Equal(t, &Count{N: 6, AtLeast: true}, got.Counts[0].Count)
	assert.Equal(t, &Count{N: 0, AtLeast: true}, got.Counts[1].Count)
}

func TestAFindThatCountsReachesNothingTheCallerMayNotRead(t *testing.T) {
	c := newClusters(t).open()

	_, err := c.hub.Find(c.ctx, c.caller, FindRequest{Target: clusterTarget("e1"), Count: &FindCount{Types: []string{"pods"}}}, WithTargets(alsoTarget("w1", "")))
	require.NoError(t, err)

	for _, allow := range c.seam.allows {
		for _, population := range allow {
			assert.Contains(t, []graphhistory.Environment{c.east, c.west}, population.Environment)
			assert.Equal(t, "pods", population.Type, "the history is asked about the populations of the types that were asked for, and no others")
		}
	}
}

func askHood(request NeighbourhoodRequest) func(*fixture) error {
	return func(f *fixture) error {
		request.Target = f.pod("web-0")
		_, err := f.hub.Neighbourhood(f.ctx, f.principal, request)
		return err
	}
}

func askCounts(types ...string) func(*fixture) error {
	return func(f *fixture) error {
		_, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Count: &FindCount{Types: types}})
		return err
	}
}

func askDependents(f *fixture) error {
	_, err := f.hub.Dependents(f.ctx, f.principal, DependentsRequest{Target: f.node()})
	return err
}

func askVersions(request HistoryRequest) func(*fixture) error {
	return func(f *fixture) error {
		request.Target = f.pod("web-0")
		_, err := f.hub.History(f.ctx, f.principal, request)
		return err
	}
}

// Each answer is made from what the real history answers, with one thing changed.

func hoodAnswer(change func(*graphhistory.NeighbourhoodResult)) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.neighbourhood = func(q graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
			out, err := f.ref.Neighbourhood(context.Background(), q)
			change(&out)
			return out, err
		}
	}
}

func tallyAnswer(change func(*fixture, *graphhistory.TallyResult)) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.tally = func(q graphhistory.TallyQuery) (graphhistory.TallyResult, error) {
			out, err := f.ref.Tally(context.Background(), q)
			change(f, &out)
			return out, err
		}
	}
}

func countAnswer(change func(*fixture, *graphhistory.CountResult)) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.count = func(q graphhistory.CountQuery) (graphhistory.CountResult, error) {
			out, err := f.ref.Count(context.Background(), q)
			change(f, &out)
			return out, err
		}
	}
}

func findAnswer(change func(*graphhistory.FindResult)) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.find = func(q graphhistory.FindQuery) (graphhistory.FindResult, error) {
			out, err := f.ref.Find(context.Background(), q)
			change(&out)
			return out, err
		}
	}
}

func historyAnswer(change func(*graphhistory.HistoryResult)) func(*fixture, *liar) {
	return func(f *fixture, l *liar) {
		l.history = func(q graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
			out, err := f.ref.History(context.Background(), q)
			change(&out)
			return out, err
		}
	}
}

func counting(name string, answer func(*fixture, *liar), call func(*fixture) error, code string) lie {
	return lie{name: name, answer: answer, call: call, code: code}
}

func countLies() []lie {
	hood := askHood(NeighbourhoodRequest{Up: 1, Down: 1, Counts: true})
	byFact := askHood(NeighbourhoodRequest{Up: 1, Down: 1, Counts: true, CountBy: "ready"})
	owns := askHood(NeighbourhoodRequest{Counts: true, Relationships: []string{"owns"}})
	pods := askCounts("pods", "nodes")
	return []lie{
		counting("counts that are within what was asked", tallyAnswer(func(*fixture, *graphhistory.TallyResult) {}), hood, showsAnswer),
		counting("a total over the bound of a count of the first hop", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) {
			out.Total = graphhistory.Count{N: graphhistory.MaxCount + 1}
		}), hood, internalFault),
		counting("a total over the bound of a count that reads facts", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) {
			out.Total = graphhistory.Count{N: graphhistory.MaxTally + 1, AtLeast: true}
			out.Truncation = graphhistory.Cut(graphhistory.CauseScan)
		}), byFact, internalFault),
		counting("a total that was stopped and does not say that a bound did it", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) { out.Total.AtLeast = true }), hood, internalFault),
		counting("a total that was stopped by a bound that it names", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) {
			out.Total.AtLeast, out.Truncation = true, graphhistory.Cut(graphhistory.CauseScan)
		}), hood, showsAnswer),
		counting("a group of a type that no population the caller may read holds", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) {
			out.ByRelationship[0].Kind = "secrets"
		}), hood, internalFault),
		counting("a group of a direction that the walk did not take", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) {
			out.ByRelationship[0].Direction = "sideways"
		}), hood, internalFault),
		counting("a group of a relationship that was not asked for", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) {
			out.ByRelationship = append(out.ByRelationship, graphhistory.RelationshipCount{
				Relationship: "runs_on", Sense: graphhistory.SenseForward, Direction: graphhistory.TallyDown, Kind: "nodes", Count: graphhistory.Count{N: 1},
			})
		}), owns, internalFault),
		counting("a group of a sense that is none", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) { out.ByRelationship[0].Sense = "sideways" }), hood, internalFault),
		counting("a breakdown by a fact that was not asked for", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) {
			out.ByAttribute = []graphhistory.AttributeCount{{Count: graphhistory.Count{N: 2}}}
		}), hood, internalFault),
		counting("a breakdown by the fact that was asked for", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) {
			out.ByAttribute = []graphhistory.AttributeCount{{Count: graphhistory.Count{N: 2}}}
		}), byFact, showsAnswer),
		counting("a count with a population the caller may not read in the coverage", tallyAnswer(func(f *fixture, out *graphhistory.TallyResult) {
			out.Coverage = unobserved(secretsPopulation(f))
		}), hood, internalFault),
		counting("dependents of a type that no population the caller may read holds", tallyAnswer(func(_ *fixture, out *graphhistory.TallyResult) {
			out.ByRelationship = append(out.ByRelationship, graphhistory.RelationshipCount{
				Relationship: "uses", Sense: graphhistory.SenseForward, Direction: graphhistory.TallyUp, Kind: "secrets", Count: graphhistory.Count{N: 1},
			})
		}), askDependents, internalFault),
		counting("counts of populations that are within what was asked", countAnswer(func(*fixture, *graphhistory.CountResult) {}), pods, showsAnswer),
		counting("a count of a population that was not asked about", countAnswer(func(f *fixture, out *graphhistory.CountResult) {
			out.Populations = append(out.Populations, graphhistory.PopulationCount{Population: secretsPopulation(f), Count: graphhistory.Count{N: 1}})
		}), pods, internalFault),
		counting("a population that is counted twice", countAnswer(func(_ *fixture, out *graphhistory.CountResult) {
			out.Populations = append(out.Populations, out.Populations[0])
		}), pods, internalFault),
		counting("a count of a population over the bound of the history", countAnswer(func(_ *fixture, out *graphhistory.CountResult) {
			out.Populations[0].Count = graphhistory.Count{N: graphhistory.MaxCount + 1}
		}), pods, internalFault),
		counting("a count of a population that was stopped and does not say that a bound did it", countAnswer(func(_ *fixture, out *graphhistory.CountResult) {
			out.Populations[0].Count.AtLeast = true
		}), pods, internalFault),
		counting("a count that names a population the caller may not read in its coverage", countAnswer(func(f *fixture, out *graphhistory.CountResult) {
			out.Coverage = unobserved(secretsPopulation(f))
		}), pods, internalFault),
		{
			name: "a history that was asked to count and lists",
			answer: func(f *fixture, l *liar) {
				l.history = func(q graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
					q.CountOnly = false
					return f.ref.History(context.Background(), q)
				}
			},
			call: askVersions(HistoryRequest{Count: true}),
			code: internalFault,
		},
		counting("versions that were counted when they were to be listed", historyAnswer(func(out *graphhistory.HistoryResult) { out.Count = &graphhistory.Count{N: 4} }), askVersions(HistoryRequest{}), internalFault),
		counting("a count of versions that was stopped and does not say that a bound did it", historyAnswer(func(out *graphhistory.HistoryResult) {
			out.Versions, out.Count = nil, &graphhistory.Count{N: 4, AtLeast: true}
		}), askVersions(HistoryRequest{Count: true}), internalFault),
		counting("a count of versions over the bound of the history", historyAnswer(func(out *graphhistory.HistoryResult) {
			out.Versions, out.Count = nil, &graphhistory.Count{N: graphhistory.MaxCount + 1}
		}), askVersions(HistoryRequest{Count: true}), internalFault),
		counting("a count of versions with a cursor", historyAnswer(func(out *graphhistory.HistoryResult) {
			out.Versions, out.Count, out.Next = nil, &graphhistory.Count{N: 4}, "next"
		}), askVersions(HistoryRequest{Count: true}), internalFault),
		counting("a count of versions that is within what was asked", historyAnswer(func(*graphhistory.HistoryResult) {}), askVersions(HistoryRequest{Count: true}), showsAnswer),
	}
}

func factLies() []lie {
	facts := func(text string) func(*graphhistory.NeighbourhoodResult) {
		return func(out *graphhistory.NeighbourhoodResult) { out.Nodes[0].Attributes = json.RawMessage(text) }
	}
	return []lie{
		counting("facts of a node when none were asked for", hoodAnswer(facts(`{"ready":true}`)), askHood(NeighbourhoodRequest{Down: 1}), internalFault),
		counting("a fact of a node that was not among the ones asked for", hoodAnswer(facts(`{"ready":true,"zone":"a"}`)), askHood(NeighbourhoodRequest{Down: 1, Attributes: []string{"ready"}}), internalFault),
		counting("facts of a node that are not an object", hoodAnswer(facts(`["ready"]`)), askHood(NeighbourhoodRequest{Down: 1, Attributes: []string{"ready"}}), internalFault),
		counting("the facts of a node that were asked for", hoodAnswer(facts(`{"ready":true}`)), askHood(NeighbourhoodRequest{Down: 1, Attributes: []string{"ready"}}), showsAnswer),
		counting("facts of a match when none were asked for", findAnswer(func(out *graphhistory.FindResult) { out.Matches[0].Attributes = json.RawMessage(`{"phase":"x"}`) }),
			askFindBy(FindRequest{Type: "pods"}), internalFault),
		counting("a fact of a match that was not among the ones asked for", findAnswer(func(out *graphhistory.FindResult) {
			out.Matches[0].Attributes = json.RawMessage(`{"phase":"x","zone":"a"}`)
		}), askFindBy(FindRequest{Type: "pods", Attributes: []string{"phase"}}), internalFault),
		counting("a fact of a match of a find that names a filter and was not asked for", findAnswer(func(out *graphhistory.FindResult) {
			out.Matches[0].Attributes = json.RawMessage(`{"phase":"x"}`)
		}), askFindBy(FindRequest{Labels: map[string]string{"rev": "1"}, Attributes: []string{"zone"}}), internalFault),
		counting("a fact of a version that was not among the ones asked for", historyAnswer(func(out *graphhistory.HistoryResult) {
			out.Versions[0].Attributes = json.RawMessage(`{"phase":"x","zone":"a"}`)
		}), askVersions(HistoryRequest{Attributes: []string{"phase"}}), internalFault),
		counting("the facts of a version that were asked for", historyAnswer(func(out *graphhistory.HistoryResult) {
			out.Versions[0].Attributes = json.RawMessage(`{"phase":"x"}`)
		}), askVersions(HistoryRequest{Attributes: []string{"phase"}}), showsAnswer),
	}
}

func TestTheFactsOfAResourceAreHeldToTheNamesThatWereAsked(t *testing.T) {
	for _, test := range []struct {
		name  string
		facts string
		names []string
		want  bool
	}{
		{"an empty object", `{}`, nil, true},
		{"one name", `{"a":1}`, []string{"a"}, true},
		{"a name that was not asked", `{"a":1,"b":2}`, []string{"a"}, false},
		{"no names asked", `{"a":1}`, nil, false},
		{"nested keys are not names", `{"a":{"b":[1,"}",{"c":2}]},"d":"x\"y"}`, []string{"a", "d"}, true},
		{"a brace in a string", `{"a":"}{\"b\":1"}`, []string{"a"}, true},
		{"white space", " { \"a\" : 1 , \"b\" : [ ] } ", []string{"a", "b"}, true},
		{"a key written with an escape", `{"\u0061":1}`, []string{"a"}, false},
		{"not an object", `["a"]`, []string{"a"}, false},
		{"text after the object", `{"a":1}x`, []string{"a"}, false},
		{"an object that does not end", `{"a":1`, []string{"a"}, false},
		{"a key without a value", `{"a"}`, []string{"a"}, false},
		{"a colon without a value", `{"a":}`, []string{"a"}, false},
		{"a value that does not end", `{"a":[1,2}`, []string{"a"}, false},
		{"a string that does not end", `{"a":"x}`, []string{"a"}, false},
		{"a trailing comma", `{"a":1,}`, []string{"a"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, factsWithin([]byte(test.facts), test.names))
		})
	}
}

// Every one of the new reads, read by the session of an agent, answers what a window is answered, and is fenced by the revocation of the session: once the policy for agents no longer
// lets it read the connection, no read reaches the history, not even one that continues an answer.
func TestAgentsReadTheCountingReadsAsAWindowDoesAndAreFencedByRevocation(t *testing.T) {
	window, agent := newFixture(t, true), newAgentFixture(t, true)
	agent.hub.rows = window.hub.rows
	// An agent reads as the tool of an operation does: its call is admitted for that operation and no other, so that the reads that are not tools are not its to make.
	as := func(f *fixture, operation string) context.Context { return agentRead(f.ctx, t, operation) }
	reads := map[string]func(*fixture) (any, error){
		"counts": func(f *fixture) (any, error) {
			return f.hub.Find(as(f, OperationFind), f.principal, FindRequest{Target: f.connection(), Count: &FindCount{Types: []string{"pods", "secrets"}}})
		},
		"neighbourhood": func(f *fixture) (any, error) {
			return f.hub.Neighbourhood(as(f, OperationNeighbourhood), f.principal, NeighbourhoodRequest{Target: f.pod("web-1"), Up: 1, Down: 1, Attributes: []string{"ready"}, Counts: true, CountBy: "ready"})
		},
		"history count": func(f *fixture) (any, error) {
			return f.hub.History(as(f, OperationHistory), f.principal, HistoryRequest{Target: f.pod("web-0"), Count: true})
		},
		"facts": func(f *fixture) (any, error) {
			return f.hub.Find(as(f, OperationFind), f.principal, FindRequest{Target: f.connection(), Type: "nodes", Attributes: []string{"ready"}})
		},
	}
	for name, read := range reads {
		want, err := read(window)
		require.NoError(t, err, name)
		got, err := read(agent)
		require.NoError(t, err, name)
		assert.Equal(t, want, got, name)
	}

	agent.hub.policy = access.New(agent, access.WithAgents(accesstest.NewAgents("session-1")))
	before := agent.reader.callCount()
	for name, read := range reads {
		_, err := read(agent)
		require.EqualError(t, err, historyForbidden().Error(), name)
	}
	assert.Equal(t, before, agent.reader.callCount(), "after the revocation, no read reaches the history")
}

// An agent's call is admitted for the operation of one tool, and the hub holds it to that operation at its door, before the history is asked anything. The linked list is read by the tool that
// declares its operation and by no other, and that tool reads nothing else of the hub: not the dependents of a resource, which no tool declares and no agent is admitted to read whatever it was
// admitted for, and not the read of any other tool.
func TestOnlyTheLinkedToolOfAnAgentReadsALinkedListAndNoToolItsDependents(t *testing.T) {
	f := newAgentFixture(t, true)
	others := []string{OperationActionRuns, OperationCatalog, OperationCoverage, OperationDiff, OperationExplain, OperationFind, OperationHistory, OperationNeighbourhood, OperationPath}
	before := f.reader.callCount()
	for _, operation := range others {
		ctx := agentRead(f.ctx, t, operation)
		_, err := f.hub.Linked(ctx, f.principal, LinkedRequest{Target: f.connection(), Roots: f.linkedRoots(), Types: []string{"pods"}})
		require.EqualError(t, err, historyForbidden().Error(), "a linked read admitted as %s", operation)
	}
	for _, operation := range append(others, OperationLinked) {
		ctx := agentRead(f.ctx, t, operation)
		_, err := f.hub.Dependents(ctx, f.principal, DependentsRequest{Target: f.node()})
		require.EqualError(t, err, historyForbidden().Error(), "a dependents read admitted as %s", operation)
	}
	// A call admitted for the dependents is a call of its own operation, and the kind of caller is what is refused it, before the host is asked what the caller may read.
	reaches := f.reaches
	_, dependents := f.hub.Dependents(agentRead(f.ctx, t, OperationDependents), f.principal, DependentsRequest{Target: f.node()})
	require.EqualError(t, dependents, kindForbidden().Error())
	assert.Equal(t, reaches, f.reaches, "a refused kind costs the host nothing")
	linked := agentRead(f.ctx, t, OperationLinked)
	reads := map[string]func() error{
		"actionRuns": func() error {
			_, err := f.hub.ActionRuns(linked, f.principal, ActionRunsRequest{Target: f.pod("web-0"), TrimRuns: true}, DetailTrimmed)
			return err
		},
		"find": func() error {
			_, err := f.hub.Find(linked, f.principal, FindRequest{Target: f.connection(), Type: "pods"})
			return err
		},
		"history": func() error {
			_, err := f.hub.History(linked, f.principal, HistoryRequest{Target: f.pod("web-0")})
			return err
		},
		"neighbourhood": func() error {
			_, err := f.hub.Neighbourhood(linked, f.principal, NeighbourhoodRequest{Target: f.pod("web-0"), Up: 1, Down: 1})
			return err
		},
		"path": func() error {
			_, err := f.hub.Path(linked, f.principal, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Hops: 2})
			return err
		},
		"coverage": func() error {
			_, err := f.hub.Coverage(linked, f.principal, CoverageRequest{Target: f.connection(), Units: []Unit{{Type: "pods"}}})
			return err
		},
		"catalog": func() error {
			_, err := f.hub.Catalog(linked, f.principal, CatalogRequest{Target: f.connection()})
			return err
		},
	}
	for name, read := range reads {
		require.EqualError(t, read(), historyForbidden().Error(), "a %s read admitted as the linked tool", name)
	}
	assert.Equal(t, before, f.reader.callCount(), "an agent that is refused reads nothing")
	_, listed := f.hub.Linked(linked, f.principal, LinkedRequest{Target: f.connection(), Roots: f.linkedRoots(), Types: []string{"pods"}})
	require.NoError(t, listed, "the linked tool reads the list")
}

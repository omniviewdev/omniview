package graphquery

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// member names a resource of the connection of the fixture, of any type, in the namespace of the pods or in none.
func (f *fixture) member(typ, name string, namespaced bool) Target {
	address := resourcev2.ResourceAddress{Provider: "kubernetes", Authority: "authority:c1", Type: typ, ID: name}
	if namespaced {
		address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}
	}
	return Target{PluginID: "kubernetes", Route: resourcev2.AccessRoute{Connection: "c1"}, Reference: &resourcev2.ResourceReference{Address: address}}
}

// sibling names another resource of the type and scope of a pod, through the connection of the pod.
func sibling(pod Target, name string) Target {
	reference := *pod.Reference
	reference.Address.ID, reference.Incarnation = name, nil
	pod.Reference = &reference
	return pod
}

// secret names a secret, a type of the cluster that the caller may not read.
func (f *fixture) secret(name string) Target { return f.member("secrets", name, true) }

func (f *fixture) set() Target { return f.member("replicasets", "rs-1", true) }

func (f *fixture) node() Target { return f.member("nodes", "node-1", false) }

func namesOf(nodes []Node) []string {
	names := make([]string, len(nodes))
	for i, node := range nodes {
		names[i] = node.Resource.Reference.Address.ID
	}
	return names
}

func depthsOf(nodes []Node) []int {
	depths := make([]int, len(nodes))
	for i, node := range nodes {
		depths[i] = node.Depth
	}
	return depths
}

// asSent is the answer as a window is sent it.
func asSent(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

// Two pods of one replica set are two relationships apart, through the set that owns them or the node they run on, and the chain is the shortest the history knows.
func TestAPathIsTheShortestChainAndEachEdgeReadsInTheSenseOfItsRelationship(t *testing.T) {
	f := newFixture(t, false)

	owned, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Relationships: []string{"owns"}})
	require.NoError(t, err)
	hosted, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Relationships: []string{"runs_on"}})
	require.NoError(t, err)

	require.True(t, owned.Found)
	assert.Equal(t, []string{"web-0", "rs-1", "web-1"}, namesOf(owned.Nodes))
	assert.Equal(t, []int{0, 1, 2}, depthsOf(owned.Nodes), "a node says how many relationships were crossed to reach it")
	require.Len(t, owned.Edges, 2)
	// The pods hold "owns" in the inverse sense: it reads from the replica set, the second node, so each edge has its ends swapped.
	assert.Equal(t, 1, owned.Edges[0].Source)
	assert.Equal(t, 0, owned.Edges[0].Target)
	assert.Equal(t, 1, owned.Edges[1].Source)
	assert.Equal(t, 2, owned.Edges[1].Target)
	for _, edge := range owned.Edges {
		assert.Equal(t, "owns", edge.Type)
		assert.Equal(t, SenseInverse, edge.Sense)
		assert.Equal(t, OriginStored, edge.Origin, "a path crosses the relationships that resources declared and no link that keys make")
		assert.NotEmpty(t, edge.From)
	}
	require.True(t, hosted.Found)
	assert.Equal(t, []string{"web-0", "node-1", "web-1"}, namesOf(hosted.Nodes), "a list of relationships limits the relationships that are crossed")
	assert.Equal(t, SenseForward, hosted.Edges[0].Sense)
	assert.Equal(t, 0, hosted.Edges[0].Source, "'runs_on' reads from the pod that holds it")
}

func TestAPathGoingDownCrossesARelationshipInItsSenseAndNotAgainstIt(t *testing.T) {
	f := newFixture(t, false)

	against, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: f.set(), Direction: PathDown})
	require.NoError(t, err)
	inSense, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.set(), To: f.pod("web-0"), Direction: PathDown})
	require.NoError(t, err)
	either, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: f.set(), Direction: PathAny})
	require.NoError(t, err)

	assert.False(t, against.Found, "a path from what is owned does not reach its owner when it goes down")
	assert.NotNil(t, against.Nodes, "and its lists are arrays on the wire, never null")
	assert.NotNil(t, against.Edges)
	assert.Empty(t, against.Nodes)
	assert.True(t, inSense.Found, "a path from the owner reaches what it owns")
	assert.Equal(t, []string{"rs-1", "web-0"}, namesOf(inSense.Nodes))
	assert.Equal(t, 0, inSense.Edges[0].Source, "the edge reads from the owner")
	assert.True(t, either.Found, "and either way it reaches the owner")
}

func TestAPathIsBoundedInItsHopsAndReadAsOfAnInstant(t *testing.T) {
	f := newFixture(t, false)

	itself, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: f.pod("web-0"), Direction: PathDown})
	require.NoError(t, err)
	short, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Hops: 1})
	require.NoError(t, err)
	then, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, At: Instant(f.began)})
	require.NoError(t, err)

	assert.True(t, itself.Found, "a path from a resource to itself holds that resource alone")
	assert.Equal(t, []string{"web-0"}, namesOf(itself.Nodes))
	assert.Empty(t, itself.Edges)
	assert.False(t, short.Found, "two relationships are not one")
	assert.True(t, short.Truncation.Truncated, "and the search says that a longer path may exist")
	assert.Contains(t, short.Truncation.Causes, CauseDepth)
	assert.True(t, then.Found)
	assert.Len(t, then.Nodes, 3, "the relationships of the instant joined the two as they do now")
}

func TestAPathOfAnEndOutOfReachOrNeverRecordedIsAnsweredAsOneThatWasNeverRecordedAndAsksNothing(t *testing.T) {
	readable := newFixture(t, false)
	_, missing := readable.hub.Path(readable.ctx, readable.principal, PathRequest{From: readable.pod("web-0"), To: readable.pod("ghost"), Direction: PathAny})
	require.Equal(t, "NOT_FOUND", codeOf(missing))
	for name, end := range map[string]func(*fixture) Target{
		"a type the caller may not read": func(f *fixture) Target { return f.secret("token") },
		"a type the connection has none of": func(f *fixture) Target {
			return f.member("widgets", "w-1", true)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, true)

			_, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: end(f), Direction: PathAny})
			_, reversed := f.hub.Path(f.ctx, f.principal, PathRequest{From: end(f), To: f.pod("web-0"), Direction: PathAny})

			assert.Equal(t, "NOT_FOUND", codeOf(err))
			assert.Equal(t, "NOT_FOUND", codeOf(reversed))
			require.EqualError(t, err, missing.Error())
			require.EqualError(t, reversed, missing.Error())
			assert.Zero(t, f.reader.readCount(), "the history is not asked about a resource the caller may not read")
			assert.Equal(t, 2, f.reaches, "what the caller may read is computed for each call, once")
		})
	}
}

func TestAPathNeverCrossesAResourceTheCallerMayNotRead(t *testing.T) {
	f := newFixture(t, true)
	// Both pods mount the secret, which the caller may not read: it is the one thing that joins them by "mounts".
	secret := graphhistory.Ref{Environment: f.env, Type: "secrets", Scope: namespaceDefault, Name: "token"}
	set := graphhistory.Ref{Environment: f.env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"}
	node := graphhistory.Ref{Environment: f.env, Type: "nodes", Scope: "", Name: "node-1"}
	f.ref.Advance(time.Second)
	require.NoError(t, f.ref.Update(graphhistory.Population{Environment: f.env, Type: "pods", Scope: ""}, []graphhistory.Upsert{
		upsertOf(namespaceDefault, "web-0", "5", "uid-web-0", edgeOf(set, "owns", graphhistory.SenseInverse), edgeOf(node, "runs_on", graphhistory.SenseForward), edgeOf(secret, "mounts", graphhistory.SenseForward)),
	}, nil))

	path, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Hops: 2, Relationships: []string{"mounts"}})
	around, aroundErr := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Hops: 2})

	require.NoError(t, err)
	assert.False(t, path.Found, "a chain never crosses what the caller may not read")
	require.NoError(t, aroundErr)
	assert.True(t, around.Found, "and the pods are as near as they were by what the caller may read")
	assert.NotContains(t, asSent(t, path)+asSent(t, around), "secrets", "the answers hold nothing of it")
}

func TestTheTwoResourcesOfAPathAreReadThroughOneConnection(t *testing.T) {
	f := newFixture(t, false)
	elsewhere := f.pod("web-1")
	elsewhere.Route.Connection = "c2"
	otherPlugin := f.pod("web-1")
	otherPlugin.PluginID = "other"

	for name, to := range map[string]Target{"another connection": elsewhere, "another plugin": otherPlugin} {
		_, err := f.hub.Path(f.ctx, f.principal, PathRequest{From: f.pod("web-0"), To: to, Direction: PathAny})
		_, explained := f.hub.Explain(f.ctx, f.principal, ExplainRequest{From: f.pod("web-0"), To: to})

		assert.Equal(t, "INVALID_REQUEST", codeOf(err), name)
		assert.Equal(t, "INVALID_REQUEST", codeOf(explained), name)
	}
	assert.Zero(t, f.reader.callCount(), "and the history is not asked before the request is one")
	assert.Zero(t, f.reaches)
}

// Two pods of a set are joined by two relationships and no one: an explanation across one is told as it is, and its answer says the truncation that made it so.
func TestAnExplanationSaysThatTwoResourcesAreRelatedAndByWhichChain(t *testing.T) {
	f := newFixture(t, false)

	explained, err := f.hub.Explain(f.ctx, f.principal, ExplainRequest{From: f.pod("web-0"), To: f.node()})
	require.NoError(t, err)
	chain, err := f.hub.Explain(f.ctx, f.principal, ExplainRequest{From: f.pod("web-0"), To: f.pod("web-1"), Hops: 2})
	require.NoError(t, err)

	assert.True(t, explained.Related, "a pod and the node it runs on are related directly, which is what an explanation asks without hops")
	assert.Empty(t, explained.Reason)
	require.Len(t, explained.Edges, 1)
	assert.Equal(t, "runs_on", explained.Edges[0].Type)
	assert.Equal(t, OriginStored, explained.Edges[0].Origin)
	assert.NotEmpty(t, explained.Edges[0].From, "an edge says since when it held")
	assert.True(t, chain.Related)
	assert.Len(t, chain.Nodes, 3)
	assert.Len(t, chain.Edges, 2)
	assert.NotContains(t, asSent(t, explained), `"reason"`, "an explanation of two resources that are related names no reason")
}

func TestAnExplanationSaysThatTwoResourcesThatWereRecordedAreNotRelated(t *testing.T) {
	f := newFixture(t, false)

	explained, err := f.hub.Explain(f.ctx, f.principal, ExplainRequest{From: f.pod("web-0"), To: f.pod("web-1")})

	require.NoError(t, err)
	assert.False(t, explained.Related)
	assert.Equal(t, ExplainUnrelated, explained.Reason, "two pods of a set are not related directly")
	assert.NotNil(t, explained.Nodes)
	assert.NotNil(t, explained.Edges)
	assert.Empty(t, explained.Nodes)
	assert.False(t, explained.Coverage.Partial)
}

// A resource that the caller may not read and one that was never recorded are told alike: the whole answer is the same, so that an explanation is no way to learn what exists.
func TestAnExplanationOfAResourceOutOfReachIsTheAnswerForOneThatWasNeverRecorded(t *testing.T) {
	f := newFixture(t, true)
	ask := func(from, to Target) string {
		t.Helper()
		explained, err := f.hub.Explain(f.ctx, f.principal, ExplainRequest{From: from, To: to})
		require.NoError(t, err)
		assert.False(t, explained.Related)
		assert.Equal(t, ExplainOutOfReach, explained.Reason)
		return asSent(t, explained)
	}

	hidden := ask(f.pod("web-0"), f.secret("token"))

	assert.JSONEq(t, hidden, ask(f.pod("web-0"), f.pod("ghost")), "a resource of a type the caller reads, that nothing was recorded of")
	assert.JSONEq(t, hidden, ask(f.pod("web-0"), f.member("widgets", "w-1", true)), "a resource of a type that the connection has none of")
	assert.JSONEq(t, hidden, ask(f.secret("token"), f.pod("web-0")), "and the order of the two changes nothing")
	assert.JSONEq(t, hidden, ask(f.secret("token"), f.pod("ghost")), "nor does what the other is")
	assert.NotContains(t, hidden, `"settled"`, "the answer says nothing that the history knows")
}

func TestAnExplanationOfATypeThatIsNotReadJustNowSaysThatItWasNotRecorded(t *testing.T) {
	f := newFixture(t, false)
	f.unobserved = []access.Unobserved{{Type: "deployments", Reason: access.Pending}}

	explained, err := f.hub.Explain(f.ctx, f.principal, ExplainRequest{From: f.pod("web-0"), To: f.member("deployments", "api", true)})

	require.NoError(t, err)
	assert.False(t, explained.Related)
	assert.Equal(t, ExplainNotRecorded, explained.Reason)
	assert.True(t, explained.Coverage.Partial)
	assert.Equal(t, []Population{{Connection: "c1", Type: "deployments", Scope: ""}}, explained.Coverage.Unobserved)
	assert.Zero(t, f.reader.readCount(), "and the history is not asked")
	outOfReach, err := f.hub.Explain(f.ctx, f.principal, ExplainRequest{From: f.member("deployments", "api", true), To: f.secret("token")})
	require.NoError(t, err)
	assert.Equal(t, ExplainOutOfReach, outOfReach.Reason, "a resource out of reach comes before the one that is not read just now, whichever is first")
}

// The history says that it cannot tell, and the answer to an explanation of what it could not see is never that two resources are not related.
func TestAnExplanationOfWhatTheHistoryCouldNotSeeSaysThatItWasNotRecorded(t *testing.T) {
	for name, coverage := range map[string]func(*fixture) graphhistory.Coverage{
		"a population that was not observed at the instant": func(f *fixture) graphhistory.Coverage {
			return unobserved(graphhistory.Population{Environment: f.env, Type: "pods", Scope: ""})
		},
		"an instant before the history starts": func(*fixture) graphhistory.Coverage {
			return graphhistory.Coverage{BeforeHistoryStart: true, HistoryStart: "1700000000000009"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, false)
			f.hub.reader = &liar{Reader: f.reader, path: func(graphhistory.PathQuery) (graphhistory.PathResult, error) {
				return graphhistory.PathResult{Coverage: coverage(f)}, nil
			}}

			explained, err := f.hub.Explain(f.ctx, f.principal, ExplainRequest{From: f.pod("web-0"), To: f.pod("web-1")})

			require.NoError(t, err)
			assert.False(t, explained.Related)
			assert.Equal(t, ExplainNotRecorded, explained.Reason)
		})
	}
}

func TestADiffIsTheNetOfTheChangesBetweenTwoInstantsWithTheDepthOfEachEntry(t *testing.T) {
	f := newFixture(t, false)
	node, set := graphhistory.Population{Environment: f.env, Type: "nodes", Scope: ""}, graphhistory.Population{Environment: f.env, Type: "replicasets", Scope: ""}
	f.ref.Advance(time.Second)
	require.NoError(t, f.ref.Update(node, []graphhistory.Upsert{upsertOf("", "node-1", "2", "")}, nil))
	require.NoError(t, f.ref.Update(set, []graphhistory.Upsert{upsertOf(namespaceDefault, "rs-1", "2", "")}, nil))

	around, err := f.hub.Diff(f.ctx, f.principal, DiffRequest{Target: f.pod("web-0"), Up: 1, Down: 1, From: Instant(f.began)})
	require.NoError(t, err)
	alone, err := f.hub.Diff(f.ctx, f.principal, DiffRequest{Target: f.pod("web-0"), From: Instant(f.began)})
	require.NoError(t, err)

	depths := map[string]int{}
	for _, entry := range around.Nodes {
		assert.Equal(t, ChangeModified, entry.Kind)
		depths[entry.Resource.Reference.Address.ID] = entry.Depth
	}
	assert.Equal(t, map[string]int{"web-0": 0, "rs-1": -1, "node-1": 1}, depths, "the owner is reached by Up and the node by Down, and the resource itself is at zero")
	require.Len(t, alone.Nodes, 1, "a diff of no depth is the resource alone")
	assert.Equal(t, "web-0", alone.Nodes[0].Resource.Reference.Address.ID)
	assert.Empty(t, alone.Next, "a diff has no page after it")
	assert.NotNil(t, alone.Edges)
	assert.Empty(t, alone.Edges)
}

func TestADiffTellsTheRelationshipsThatBeganAndEnded(t *testing.T) {
	f := newFixture(t, false)
	pods := graphhistory.Population{Environment: f.env, Type: "pods", Scope: ""}
	set := graphhistory.Ref{Environment: f.env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"}
	// web-0 stops running on its node, and runs on no other.
	f.ref.Advance(time.Second)
	require.NoError(t, f.ref.Update(pods, []graphhistory.Upsert{upsertOf(namespaceDefault, "web-0", "4", "uid-web-0", edgeOf(set, "owns", graphhistory.SenseInverse))}, nil))

	diff, err := f.hub.Diff(f.ctx, f.principal, DiffRequest{Target: f.pod("web-0"), Up: 1, Down: 1, From: Instant(f.began)})

	require.NoError(t, err)
	require.Len(t, diff.Edges, 1)
	assert.Equal(t, ChangeRemoved, diff.Edges[0].Kind)
	assert.Equal(t, "runs_on", diff.Edges[0].Type)
	assert.Equal(t, SenseForward, diff.Edges[0].Sense)
	assert.Equal(t, "web-0", diff.Edges[0].Source.Reference.Address.ID, "it reads from the pod, as an edge of a neighbourhood does")
	assert.Equal(t, OriginStored, diff.Edges[0].Origin)
}

func TestADiffAdmitsEachResourceOnceForTheCall(t *testing.T) {
	f := newFixture(t, false)

	_, err := f.hub.Diff(f.ctx, f.principal, DiffRequest{Target: f.pod("web-0"), Up: 1, Down: 1, From: Instant(f.began)})

	require.NoError(t, err)
	seen := map[string]int{}
	for _, id := range f.admitted {
		seen[id]++
	}
	for id, times := range seen {
		assert.Equal(t, 1, times, "%s is admitted once for the call", id)
	}
}

func TestAChangeSaysHowFarItIsFromTheResourceTheReadIsAbout(t *testing.T) {
	f := newFixture(t, false)

	changes, err := f.hub.Changes(f.ctx, f.principal, ChangesRequest{Target: f.pod("web-0"), Up: 1, Down: 1})

	require.NoError(t, err)
	depths := map[string]map[int]bool{}
	for _, entry := range changes.Nodes {
		id := entry.Resource.Reference.Address.ID
		if depths[id] == nil {
			depths[id] = map[int]bool{}
		}
		depths[id][entry.Depth] = true
	}
	assert.Equal(t, map[int]bool{0: true}, depths["web-0"], "the resource is at zero")
	assert.Equal(t, map[int]bool{-1: true}, depths["rs-1"], "the resource that owns it is reached by Up")
	assert.Equal(t, map[int]bool{1: true}, depths["node-1"], "and the node it runs on by Down")
	for _, entry := range changes.Edges {
		assert.LessOrEqual(t, entry.Depth, 1)
		assert.GreaterOrEqual(t, entry.Depth, -1)
	}
}

func TestARequestThatBreaksABoundOfAPathADiffOrAFilteredFindNeverReachesTheHistory(t *testing.T) {
	f := newFixture(t, false)
	p, ctx := f.principal, f.ctx
	tooManyLabels := map[string]string{}
	for i := range MaxFindLabels + 1 {
		tooManyLabels[strings.Repeat("k", i+1)] = "v"
	}
	for name, call := range map[string]func() error{
		"a path without a direction": func() error {
			_, err := f.hub.Path(ctx, p, PathRequest{From: f.pod("web-0"), To: f.pod("web-1")})
			return err
		},
		"a path of more hops than the history crosses": func() error {
			_, err := f.hub.Path(ctx, p, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Hops: MaxPathHops + 1})
			return err
		},
		"a path of negative hops": func() error {
			_, err := f.hub.Path(ctx, p, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, Hops: -1})
			return err
		},
		"a path to no resource": func() error {
			_, err := f.hub.Path(ctx, p, PathRequest{From: f.pod("web-0"), To: f.connection(), Direction: PathAny})
			return err
		},
		"a path as of an instant that is not canonical": func() error {
			_, err := f.hub.Path(ctx, p, PathRequest{From: f.pod("web-0"), To: f.pod("web-1"), Direction: PathAny, At: "0123"})
			return err
		},
		"an explanation of more hops than the history crosses": func() error {
			_, err := f.hub.Explain(ctx, p, ExplainRequest{From: f.pod("web-0"), To: f.pod("web-1"), Hops: MaxPathHops + 1})
			return err
		},
		"a diff that names no instant to compare from": func() error {
			_, err := f.hub.Diff(ctx, p, DiffRequest{Target: f.pod("web-0")})
			return err
		},
		"a diff that begins after it ends": func() error {
			_, err := f.hub.Diff(ctx, p, DiffRequest{Target: f.pod("web-0"), From: "20", To: "10"})
			return err
		},
		"a diff over the depth": func() error {
			_, err := f.hub.Diff(ctx, p, DiffRequest{Target: f.pod("web-0"), From: Instant(f.began), Down: MaxNeighbourhoodDepth + 1})
			return err
		},
		"a find of more labels than it may name": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Labels: tooManyLabels})
			return err
		},
		"a find of a label with a value the history cannot hold": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Labels: map[string]string{"rev": "a\nb"}})
			return err
		},
		"a find of a key without a value": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Key: &FindKey{Kind: "id"}})
			return err
		},
		"a find of a key that refers under a relationship with a slash": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Key: &FindKey{Kind: "id", Value: "v", Relationship: "a/b"}})
			return err
		},
		"a find of a name that is not text": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Name: "a\x00b"})
			return err
		},
		"a find of a scope without a type": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Name: "web-1", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}})
			return err
		},
		"a find of a type and no filter that names no type": func() error {
			_, err := f.hub.Find(ctx, p, FindRequest{Target: f.connection(), Prefix: "web"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, "INVALID_REQUEST", codeOf(call()))
		})
	}
	assert.Zero(t, f.reader.callCount())
	assert.Zero(t, f.reaches)
}

func TestAFindByLabelsANameOrAKeyReadsEveryTypeTheCallerMayRead(t *testing.T) {
	f := newFixture(t, true)

	labelled, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Labels: map[string]string{"rev": "1"}})
	require.NoError(t, err)
	named, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Name: "web-1"})
	require.NoError(t, err)
	typed, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "pods", Labels: map[string]string{"rev": "1"}})
	require.NoError(t, err)
	prefixed, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Name: "web-1", Prefix: "db-"})
	require.NoError(t, err)

	idsOf := func(matches Matches) []string {
		ids := make([]string, len(matches.Matches))
		for i, match := range matches.Matches {
			ids[i] = match.Resource.Reference.Address.Type + "/" + match.Resource.Reference.Address.ID
		}
		return ids
	}
	assert.Equal(t, []string{"nodes/node-1", "pods/web-1", "replicasets/rs-1"}, idsOf(labelled), "the matches of every type come in order of type, and name no type the caller may not read")
	assert.Equal(t, []string{"pods/web-1"}, idsOf(named))
	assert.Equal(t, []string{"pods/web-1"}, idsOf(typed))
	assert.Empty(t, prefixed.Matches, "a name and a prefix are both held")
	assert.NotNil(t, prefixed.Matches)
	assert.NotContains(t, asSent(t, labelled), "token", "a resource of a type the caller may not read is not found, whatever labels it carries")
	assert.Equal(t, 4, f.reader.readCount(), "each find asks the history once, whatever the number of environments the reach holds")
}

func TestAFindByANameThatOnlyAnotherEnvironmentHoldsFindsNothingAndSaysNothingOfIt(t *testing.T) {
	f := newFixture(t, false)

	found, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Name: "node-9"})
	require.NoError(t, err)
	_, noType := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Type: "secrets", Name: "token"})

	assert.Empty(t, found.Matches, "the connection does not read the environment that holds it")
	assert.Equal(t, "NOT_FOUND", codeOf(noType), "and a type the caller may not read is not found, as for every find")
}

func TestAFindByAKeyFindsTheResourcesThatHoldItAndTheOnesThatReferToIt(t *testing.T) {
	f := newFixture(t, false)
	pods := graphhistory.Population{Environment: f.env, Type: "pods", Scope: ""}
	set := graphhistory.Ref{Environment: f.env, Type: "replicasets", Scope: namespaceDefault, Name: "rs-1"}
	keyed := func(name string, key graphhistory.Key) graphhistory.Upsert {
		upsert := upsertOf(namespaceDefault, name, "9", "uid-"+name, edgeOf(set, "owns", graphhistory.SenseInverse))
		upsert.Keys = []graphhistory.Key{key}
		return upsert
	}
	f.ref.Advance(time.Second)
	require.NoError(t, f.ref.Update(pods, []graphhistory.Upsert{
		keyed("web-0", graphhistory.Key{Kind: link.KindDNSName, Value: "first.example"}),
		keyed("web-1", graphhistory.Key{Kind: link.KindDNSName, Value: "second.example", Relationship: "uses"}),
	}, nil))
	holders, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Key: &FindKey{Kind: link.KindDNSName, Value: "First.Example."}})
	require.NoError(t, err)
	referrers, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Key: &FindKey{Kind: link.KindDNSName, Value: "SECOND.example", Relationship: "uses"}})
	require.NoError(t, err)
	none, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Key: &FindKey{Kind: link.KindDNSName, Value: "second.example"}})
	require.NoError(t, err)

	assert.Equal(t, []string{"web-0"}, namesOfMatches(holders), "a key without a relationship is held")
	assert.Equal(t, []string{"web-1"}, namesOfMatches(referrers), "a key with one is referred to under it")
	assert.Empty(t, namesOfMatches(none), "a resource that refers to a value does not hold it")
}

func TestFindRejectsUnknownKindsAndInvalidKeyValuesBeforeSearching(t *testing.T) {
	f := newFixture(t, false)
	for _, kind := range []string{"unknown.kind", link.KindIPAddress} {
		key := &FindKey{Kind: kind, Value: "private-value"}
		_, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Key: key})
		require.Error(t, err)
		require.Equal(t, "INVALID_REQUEST", codeOf(err))
		assert.NotContains(t, err.Error(), key.Value)
	}
	assert.Zero(t, f.reader.readCount())
	assert.Empty(t, f.reporter.failed)
	assert.Empty(t, f.reporter.broke)
}

func namesOfMatches(matches Matches) []string {
	names := make([]string, len(matches.Matches))
	for i, match := range matches.Matches {
		names[i] = match.Resource.Reference.Address.ID
	}
	return names
}

func TestAFindByLabelsPagesThroughEveryMatchOnceAndItsCursorIsTheCursorOfThatRequest(t *testing.T) {
	f := newFixture(t, false)
	request := FindRequest{Target: f.connection(), Labels: map[string]string{"rev": "1"}, Limit: 1}

	var seen []string
	for pages := 0; ; pages++ {
		require.Less(t, pages, 10, "a find that never ends")
		page, err := f.hub.Find(f.ctx, f.principal, request)
		require.NoError(t, err)
		assert.LessOrEqual(t, len(page.Matches), 1)
		seen = append(seen, namesOfMatches(page)...)
		if page.Next == "" {
			break
		}
		request.Cursor = page.Next
	}
	assert.Equal(t, []string{"node-1", "web-1", "rs-1"}, seen, "every match once, in order of type")

	// The cursor belongs to the filters that were asked: it is not the cursor of another label, of a name, of a key, of another type, of another instant, or of a find by the type alone.
	page, err := f.hub.Find(f.ctx, f.principal, FindRequest{Target: f.connection(), Labels: map[string]string{"rev": "1"}, Limit: 1})
	require.NoError(t, err)
	require.NotEmpty(t, page.Next)
	for name, other := range map[string]FindRequest{
		"another label":        {Target: f.connection(), Labels: map[string]string{"rev": "2"}, Limit: 1},
		"a label more":         {Target: f.connection(), Labels: map[string]string{"rev": "1", "x": "y"}, Limit: 1},
		"a name besides":       {Target: f.connection(), Labels: map[string]string{"rev": "1"}, Name: "web-1", Limit: 1},
		"a key besides":        {Target: f.connection(), Labels: map[string]string{"rev": "1"}, Key: &FindKey{Kind: link.KindDNSName, Value: "a.example"}, Limit: 1},
		"a type besides":       {Target: f.connection(), Type: "pods", Labels: map[string]string{"rev": "1"}, Limit: 1},
		"a find of the type":   {Target: f.connection(), Type: "pods", Limit: 1},
		"an instant besides":   {Target: f.connection(), Labels: map[string]string{"rev": "1"}, At: Instant(f.began), Limit: 1},
		"removed ones besides": {Target: f.connection(), Labels: map[string]string{"rev": "1"}, IncludeRemoved: true, Limit: 1},
		"a prefix besides":     {Target: f.connection(), Labels: map[string]string{"rev": "1"}, Prefix: "n", Limit: 1},
	} {
		other.Cursor = page.Next
		_, err = f.hub.Find(f.ctx, f.principal, other)
		assert.Equal(t, "INVALID_REQUEST", codeOf(err), name)
	}
}

func TestFindCursorsAreBoundToPageSize(t *testing.T) {
	f := newFixture(t, false)
	for _, request := range []FindRequest{
		{Target: f.connection(), Type: "pods", Limit: 1},
		{Target: f.connection(), Labels: map[string]string{"rev": "1"}, Limit: 1},
	} {
		first, err := f.hub.Find(f.ctx, f.principal, request)
		require.NoError(t, err)
		require.NotEmpty(t, first.Next)
		before := f.reader.callCount()
		request.Cursor, request.Limit = first.Next, MaxFindResults
		_, err = f.hub.Find(f.ctx, f.principal, request)
		require.Error(t, err)
		assert.Equal(t, "INVALID_REQUEST", codeOf(err))
		assert.Equal(t, before, f.reader.callCount(), "another page size cannot open the cursor")
	}
}

func TestTheLabelsOfAFindAreBoundToItsCursorsInTheOrderOfTheirKeys(t *testing.T) {
	f := newFixture(t, false)
	digest := func(labels map[string]string) binding {
		request := FindRequest{Target: f.connection(), Labels: labels}
		return request.bindBy(f.hub.begin(OperationFind, f.principal, f.connection(), options{}).request()).digest()
	}

	assert.Equal(t, digest(map[string]string{"rev": "1", "x": "y"}), digest(map[string]string{"x": "y", "rev": "1"}), "a map has no order, and a cursor is of one request")
	assert.NotEqual(t, digest(map[string]string{"rev": "1", "x": "y"}), digest(map[string]string{"rev": "1y", "x": ""}), "and no two requests write the same bytes")
}

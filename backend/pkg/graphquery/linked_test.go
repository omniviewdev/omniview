package graphquery

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// linkedNames is the identifiers of the resources a root links to, in the order they are listed.
func linkedNames(root LinkedRoot) []string {
	names := make([]string, len(root.Nodes))
	for i := range root.Nodes {
		names[i] = root.Nodes[i].Resource.Reference.Address.ID
	}
	return names
}

func TestLinkedListsTheFirstHopOfEveryRootAndCountsItWithOneReadOfTheHistory(t *testing.T) {
	f := newFixture(t, false)
	roots := f.linkedRoots()
	for i := range roots {
		roots[i].Incarnation = nil
	}

	got, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{
		Target: f.connection(), Roots: roots, Types: []string{"nodes", "pods", "replicasets"}, Attributes: []string{"ready", "replicas"},
	})

	require.NoError(t, err)
	assert.Equal(t, 1, f.reader.readCount(), "the roots of a list are read together, in one read of the history")
	require.Len(t, got.Roots, 6, "one answer for each root, in the order of the request")
	set, node, web0, web1, ghost, secret := got.Roots[0], got.Roots[1], got.Roots[2], got.Roots[3], got.Roots[4], got.Roots[5]
	assert.Equal(t, []string{"web-0", "web-1"}, linkedNames(set), "the replica set owns the pods: it reads down to them")
	assert.Equal(t, Count{N: 2, AtLeast: false}, set.Count)
	assert.Equal(t, []string{"web-0", "web-1"}, linkedNames(node), "the pods run on the node: they read to it, and it is listed with what reads to it")
	assert.Equal(t, []string{"node-1", "rs-1"}, linkedNames(web0), "down first, then up")
	assert.Equal(t, Count{N: 2, AtLeast: false}, web0.Count)
	assert.Equal(t, []int{1, -1}, []int{web0.Nodes[0].Depth, web0.Nodes[1].Depth}, "a resource the root reads to is at depth 1, and one that reads to the root at depth -1")
	assert.Equal(t, []string{"node-1", "rs-1"}, linkedNames(web1))
	assert.JSONEq(t, `{"ready":true}`, string(web0.Nodes[0].Attributes), "the facts that were asked, as they were recorded, and none of the others")
	assert.JSONEq(t, `{"replicas":2}`, string(web0.Nodes[1].Attributes))
	assert.JSONEq(t, `{}`, string(set.Nodes[0].Attributes), "a resource that holds none of the facts holds an empty object")
	assert.Equal(t, []Edge{
		{Source: 0, Target: 1, Type: "runs_on", Label: "", Sense: SenseForward, Origin: OriginStored, From: web0.Edges[0].From},
		{Source: 2, Target: 0, Type: "owns", Label: "", Sense: SenseInverse, Origin: OriginStored, From: web0.Edges[1].From},
	}, web0.Edges, "an edge reads from its source to its target in the sense it has; 0 is the root and i+1 is Nodes[i]")
	for _, unread := range []LinkedRoot{ghost, secret} {
		assert.Equal(t, LinkedRoot{Found: false, Nodes: []Node{}, Edges: []Edge{}, Count: Count{N: 0, AtLeast: false}}, unread)
	}
	assert.True(t, set.Found && node.Found && web0.Found && web1.Found)
}

func TestLinkedLimitsTheListOfARootAndNeverItsCount(t *testing.T) {
	f := newFixture(t, false)

	got, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{Target: f.connection(), Roots: f.linkedRoots()[:1], Types: []string{"pods"}, PerRoot: 1})

	require.NoError(t, err)
	assert.Equal(t, []string{"web-0"}, linkedNames(got.Roots[0]), "the list is cut at the bound of the request")
	assert.Equal(t, Count{N: 2, AtLeast: false}, got.Roots[0].Count, "and the count is not")
	assert.Equal(t, Truncation{Truncated: true, Causes: []Cause{CauseNodes}}, got.Truncation, "the answer says that a list was cut, and by what")
}

func TestLinkedAnswersARootTheCallerMayNotReadAsOneThatWasNeverRecorded(t *testing.T) {
	f := newFixture(t, true)
	hidden, absent := f.secret("token").Reference, f.pod("ghost").Reference
	elsewhere := *f.pod("web-0").Reference
	elsewhere.Address.Type = "widgets"
	asked := func(roots ...resourcev2.ResourceReference) Linked {
		got, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{Target: f.connection(), Roots: roots, Types: []string{"pods", "secrets"}})
		require.NoError(t, err)
		return got
	}

	reads := f.reader.readCount()
	hiddenAnswer := asked(*hidden)
	assert.Equal(t, reads, f.reader.readCount(), "a root that the reach cannot name is never sent to the history")
	assert.Equal(t, hiddenAnswer, asked(elsewhere), "a root of a type that nothing observes is answered as a hidden one")
	assert.Equal(t, hiddenAnswer, asked(*absent), "an absent root must not disclose whether a scan ran")
	mixed := asked(*hidden, *f.pod("web-1").Reference, *absent)
	assert.Equal(t, hiddenAnswer.Roots[0], mixed.Roots[0])
	assert.Equal(t, hiddenAnswer.Roots[0], mixed.Roots[2])
	for _, name := range linkedNames(mixed.Roots[1]) {
		assert.NotEqual(t, "token", name, "what the caller may not read is not linked, listed or counted: web-1 mounts the secret, and the answer is the one of a caller that has none")
	}
	assert.Equal(t, Count{N: 0, AtLeast: false}, mixed.Roots[0].Count)
}

func TestLinkedAdmitsNeighboursBeforeCountingOrCutting(t *testing.T) {
	without, with := newFixture(t, false), newFixture(t, false)
	hidden := make([]graphhistory.Upsert, MaxLinkedPerRoot+1)
	for i := range hidden {
		name := fmt.Sprintf("zz-%03d", i)
		if i == 0 {
			name = "aaa"
		}
		without.denied[name], with.denied[name] = true, true
		hidden[i] = upsertOf(namespaceDefault, name, "1", name, edgeOf(nodeRef(with), "runs_on", graphhistory.SenseForward))
	}
	require.NoError(t, with.ref.Update(graphhistory.Population{Environment: with.env, Type: "pods"}, hidden, nil))
	for _, limit := range []int{1, 2, MaxLinkedPerRoot} {
		read := func(f *fixture) Linked {
			answer, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{
				Target: f.connection(), Roots: []resourcev2.ResourceReference{*f.node().Reference}, Types: []string{"pods"}, PerRoot: limit,
			})
			require.NoError(t, err)
			return answer
		}
		got := read(with)
		assert.Equal(t, read(without), got)
		assert.Equal(t, []string{"web-0", "web-1"}[:min(2, limit)], linkedNames(got.Roots[0]))
		assert.Equal(t, Count{N: 2, AtLeast: true}, got.Roots[0].Count)
		assert.Empty(t, got.Settled)
		if limit == 1 {
			assert.Equal(t, Truncation{Truncated: true, Causes: []Cause{CauseNodes}}, got.Truncation)
		} else {
			assert.False(t, got.Truncation.Truncated)
		}
	}
}

func TestLinkedSkipsStaleRootBeforeScanningItsReplacement(t *testing.T) {
	f := newFixture(t, false)
	before := Instant(f.ref.Clock())
	f.recreatePod("web-0", "new-object")
	var scanned []graphhistory.Ref
	f.hub.reader = &liar{Reader: f.reader, linked: func(q graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
		scanned = q.Roots
		return f.reader.Linked(f.ctx, q)
	}}
	ask := func(first Target, at Instant) Linked {
		got, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{
			Target: f.connection(), Roots: []resourcev2.ResourceReference{*first.Reference, *f.pod("web-1").Reference}, Types: []string{"nodes"}, At: at,
		})
		require.NoError(t, err)
		return got
	}
	stale := ask(f.pod("web-0"), "")
	assert.Equal(t, []graphhistory.Ref{podOf(f, "web-1")}, scanned)
	assert.Equal(t, ask(f.pod("ghost"), ""), stale)
	assert.True(t, stale.Roots[1].Found)
	assert.True(t, ask(f.pod("web-0"), before).Roots[0].Found)
	assert.True(t, ask(withIncarnation(f.pod("web-0"), "new-object"), "").Roots[0].Found)
}

func TestLinkedPinsNamedRootToItsCheckedSnapshot(t *testing.T) {
	f := newFixture(t, false)
	f.hub.reader = &liar{Reader: f.reader, linked: func(q graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
		replacement := upsertOf(namespaceDefault, "web-0", "6", "new-object")
		require.NoError(t, f.ref.Update(graphhistory.Population{Environment: f.env, Type: "pods"}, []graphhistory.Upsert{replacement}, nil))
		return f.reader.Linked(f.ctx, q)
	}}
	got, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{
		Target: f.connection(), Roots: []resourcev2.ResourceReference{*f.pod("web-0").Reference}, Types: []string{"nodes"},
	})
	require.NoError(t, err)
	require.True(t, got.Roots[0].Found)
	assert.Equal(t, []string{"node-1"}, linkedNames(got.Roots[0]))
}

func TestLinkedRechecksUnpinnedRootAtScanSnapshot(t *testing.T) {
	f := newFixture(t, false)
	f.hub.reader = &liar{
		Reader: f.reader,
		history: func(q graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
			got, err := f.reader.History(f.ctx, q)
			got.Settled = "" // This provider cannot pin the scan from a history page.
			return got, err
		},
		linked: func(q graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
			f.recreatePod("web-0", "replacement")
			return f.reader.Linked(f.ctx, q)
		},
	}
	read := func(name string) Linked {
		got, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{
			Target: f.connection(), Roots: []resourcev2.ResourceReference{*f.pod(name).Reference}, Types: []string{"nodes"},
		})
		require.NoError(t, err)
		return got
	}
	assert.Equal(t, read("ghost"), read("web-0"))
	assert.NotContains(t, f.admitted, "node-1", "never map the replacement's neighbours")
}

func TestLinkedDistinguishesUnknownRootsFromAbsentOnes(t *testing.T) {
	for _, scenario := range []string{"pending", "only pending", "capped"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFixture(t, false)
			switch scenario {
			case "pending":
				f.allow = f.allow[:2]
			case "only pending":
				f.allow = nil
			case "capped":
				for i := range graphhistory.MaxAllow + 1 {
					f.allow = append(f.allow, graphhistory.Population{Environment: f.env, Type: fmt.Sprintf("more-%d", i)})
				}
			}
			f.unobserved = []access.Unobserved{{Type: "pods", Reason: access.Pending}}
			roots := []resourcev2.ResourceReference{*f.pod("web-0").Reference, *f.pod("web-1").Reference}
			got, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{Target: f.connection(), Roots: roots, Types: []string{"nodes"}})
			require.NoError(t, err)
			require.Len(t, got.Roots, 2)
			for _, root := range got.Roots {
				assert.Equal(t, LinkedRoot{Nodes: []Node{}, Edges: []Edge{}, Count: Count{AtLeast: true}}, root)
			}
			assert.True(t, got.Coverage.Partial)
			assert.Equal(t, []Population{{Connection: "c1", Type: "pods", Scope: namespaceDefault}}, got.Coverage.Unobserved)
			assert.Equal(t, 1, got.Coverage.UnobservedTotal)
			assert.Zero(t, f.reader.readCount())
		})
	}
}

func TestLinkedReadsTheInstantItIsAskedFor(t *testing.T) {
	f := newFixture(t, false)

	before, err := f.hub.Linked(f.ctx, f.principal, LinkedRequest{Target: f.connection(), Roots: f.linkedRoots()[2:3], Types: []string{"nodes"}, At: "1"})
	require.NoError(t, err)

	assert.False(t, before.Roots[0].Found, "a root that began after the instant is answered as one that was never recorded")
	assert.Empty(t, before.Roots[0].Nodes)
}

func askLinked(request LinkedRequest) func(*fixture) error {
	return func(f *fixture) error {
		request.Target = f.connection()
		request.Roots = []resourcev2.ResourceReference{*f.pod("web-0").Reference}
		_, err := f.hub.Linked(f.ctx, f.principal, request)
		return err
	}
}

// webZero is the first hop of the first pod as the history answers it: down to the node, and up to the replica set.
func webZero(f *fixture) graphhistory.LinkedResult {
	return graphhistory.LinkedResult{
		Roots: []graphhistory.LinkedRoot{{
			Found: true,
			Nodes: []graphhistory.Node{liveNode(nodeRef(f), 1), liveNode(setRef(f), -1)},
			Links: []graphhistory.Link{
				storedOn(podOf(f, "web-0"), nodeRef(f), "runs_on", graphhistory.SenseForward),
				storedOn(podOf(f, "web-0"), setRef(f), "owns", graphhistory.SenseInverse),
			},
			Count: graphhistory.Count{N: 2},
		}},
	}
}

func linkedCase(name string, request LinkedRequest, code string, change func(*fixture, *graphhistory.LinkedResult)) lie {
	if request.Types == nil {
		request.Types = []string{"nodes", "replicasets"}
	}
	return lie{
		name: name,
		answer: func(f *fixture, l *liar) {
			l.linked = func(graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
				answered := webZero(f)
				change(f, &answered)
				return answered, nil
			}
		},
		call: askLinked(request),
		code: code,
	}
}

func linkedLies() []lie {
	return []lie{
		linkedCase("a linked answer that is within what was asked", LinkedRequest{}, showsAnswer, func(*fixture, *graphhistory.LinkedResult) {}),
		linkedCase("a linked answer for fewer roots than were asked", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) { out.Roots = nil }),
		linkedCase("a list longer than the bound of the root", LinkedRequest{PerRoot: 1}, internalFault, func(*fixture, *graphhistory.LinkedResult) {}),
		linkedCase("an exact count past a list that is not full", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Count = graphhistory.Count{N: 42, AtLeast: false}
		}),
		linkedCase("an exact count past a full list that says no cut", LinkedRequest{PerRoot: 2}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Count = graphhistory.Count{N: 3, AtLeast: false}
		}),
		linkedCase("a list that holds a resource of a type that was not asked for", LinkedRequest{Types: []string{"nodes"}}, internalFault, func(*fixture, *graphhistory.LinkedResult) {}),
		linkedCase("a link of a relationship that was not asked for", LinkedRequest{Relationships: []string{"runs_on"}}, internalFault, func(*fixture, *graphhistory.LinkedResult) {}),
		linkedCase("a link that does not join the root and the resource", LinkedRequest{}, internalFault, func(f *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Links[0] = storedOn(podOf(f, "web-1"), nodeRef(f), "runs_on", graphhistory.SenseForward)
		}),
		linkedCase("a list with fewer links than resources", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Links = out.Roots[0].Links[:1]
		}),
		linkedCase("a link of a sense that is none", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Links[0].Sense = "sideways"
		}),
		linkedCase("a link that keys made", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Links[0].Via = &graphhistory.LinkVia{Kind: "id", Rule: "rule", Strength: graphhistory.KeyStrong}
		}),
		linkedCase("a count that is lower than the list", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Count = graphhistory.Count{N: 1}
		}),
		linkedCase("a count over the bound of the history", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Count = graphhistory.Count{N: graphhistory.MaxCount + 1}
		}),
		linkedCase("a count that was stopped and does not say that a bound did it", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Count = graphhistory.Count{N: 2, AtLeast: true}
		}),
		linkedCase("a count that was stopped by a bound that it names", LinkedRequest{}, showsAnswer, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Count = graphhistory.Count{N: 2, AtLeast: true}
			out.Truncation = graphhistory.Cut(graphhistory.CauseScan)
		}),
		linkedCase("a root that was not found and lists resources", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Found = false
		}),
		linkedCase("a root that was not found and counts", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0] = graphhistory.LinkedRoot{Count: graphhistory.Count{N: 1}}
		}),
		linkedCase("a root that was not found and holds nothing", LinkedRequest{}, showsAnswer, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0] = graphhistory.LinkedRoot{}
		}),
		linkedCase("a resource the caller may not read", LinkedRequest{Types: []string{"nodes", "secrets"}}, internalFault, func(f *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Nodes[1] = liveNode(outsideRef(f), -1)
			out.Roots[0].Links[1] = storedOn(podOf(f, "web-0"), outsideRef(f), "mounts", graphhistory.SenseForward)
		}),
		linkedCase("a resource of another environment", LinkedRequest{}, internalFault, func(f *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Nodes[0] = liveNode(elsewhereRef(f), 1)
			out.Roots[0].Links[0] = storedOn(podOf(f, "web-0"), elsewhereRef(f), "runs_on", graphhistory.SenseForward)
		}),
		linkedCase("a population the caller may not read in the coverage", LinkedRequest{}, internalFault, func(f *fixture, out *graphhistory.LinkedResult) {
			out.Coverage = unobserved(secretsPopulation(f))
		}),
		linkedCase("a resource that is not recorded and holds a state", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Nodes[0].Unresolved, out.Roots[0].Nodes[0].Incarnation = true, "uid"
		}),
		linkedCase("a resource with a link beyond the reach that was not asked for", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Nodes[0].Beyond = []graphhistory.BeyondLink{{Kind: "id", Rule: "rule", Strength: graphhistory.KeyStrong, Environment: "", Type: "secrets"}}
		}),
		linkedCase("facts that were not asked for", LinkedRequest{}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Nodes[0].Attributes = json.RawMessage(`{"ready":true}`)
		}),
		linkedCase("a fact that was not named among the ones asked for", LinkedRequest{Attributes: []string{"ready"}}, internalFault, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Nodes[0].Attributes = json.RawMessage(`{"ready":true,"zone":"a"}`)
		}),
		linkedCase("the facts that were asked for", LinkedRequest{Attributes: []string{"ready", "zone"}}, showsAnswer, func(_ *fixture, out *graphhistory.LinkedResult) {
			out.Roots[0].Nodes[0].Attributes = json.RawMessage(`{"ready":true,"zone":"a"}`)
		}),
	}
}

// A history reads no more than fifty roots, and only the host may name more, of what no history holds.
func TestLinkedRefusesMoreThanFiftyRootsOfWhatIsRecorded(t *testing.T) {
	f := newFixture(t, false)
	roots := make([]resourcev2.ResourceReference, MaxLinkedRoots+1)
	for i := range roots {
		roots[i] = *f.pod("web-0").Reference
	}
	request := LinkedRequest{Target: f.connection(), Roots: roots, Types: []string{"nodes"}}

	_, err := f.hub.Linked(f.ctx, f.principal, request)
	require.ErrorContains(t, err, "from one to 50 resources")

	host := invocation.HostContext(t.Context())
	admitted, err := invocation.NewBoundary(nil).Admit(host, OperationLinked, invocation.Target{Provider: f.connection().PluginID, Connection: f.connection().Route.Connection})
	require.NoError(t, err)
	principal, _ := invocation.PrincipalOf(admitted)
	_, err = f.hub.Linked(admitted, principal, request)
	require.ErrorIs(t, err, ErrManyRootsRecorded)
}

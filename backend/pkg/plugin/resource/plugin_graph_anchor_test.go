package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a view of a contributor reads of the graph around the subject of its page: the window's read of it, narrowed by the host to the subject and the contributor's own resources.

// anchorNode is a node of a window's answer: a resource of a plugin, with its address.
func anchorNode(plugin, name string, depth int) graphquery.Node {
	address := resourcev2.ResourceAddress{Provider: plugin, Authority: "a", Type: "widgets", Scope: nil, ID: name}
	var node graphquery.Node
	node.Resource.PluginID, node.Resource.Route.Connection, node.Resource.AddressKey = plugin, "c-"+plugin, "key-"+name
	node.Resource.Reference = &resourcev2.ResourceReference{Address: address, Incarnation: nil}
	node.Depth, node.State = depth, graphquery.NodeLive
	return node
}

func anchorEdge(source, target int) graphquery.Edge {
	var edge graphquery.Edge
	edge.Source, edge.Target, edge.Type, edge.Label = source, target, "uses", "secret label"
	edge.Via = &graphquery.Via{Kind: "k", Value: "the value", Rule: "r", Strength: "strong", With: &graphquery.ViaKey{Kind: "k2", Value: "other"}}
	edge.Attributes = []byte(`{"mount":"/x"}`)
	return edge
}

// anchorHood is the neighbourhood of a subject of "owner": one resource of "own" next to it, and, with others, one of "third" and a resource of "own" that only the third reaches.
func anchorHood(others bool) graphquery.Neighbourhood {
	var hood graphquery.Neighbourhood
	hood.Nodes = []graphquery.Node{anchorNode("owner", "subject", 0), anchorNode("own", "mine", 1)}
	hood.Edges = []graphquery.Edge{anchorEdge(0, 1)}
	hood.Coverage.Skipped, hood.Coverage.Unobserved = []graphquery.Skipped{{Plugin: "own", Connection: "c-own", Reason: graphquery.SkipNotObserved}}, []graphquery.Population{}
	if others {
		hood.Nodes = append(hood.Nodes, anchorNode("third", "theirs", 1), anchorNode("own", "behind", 2))
		hood.Edges = append(hood.Edges, anchorEdge(0, 2), anchorEdge(2, 3))
		hood.Coverage.Skipped = append(hood.Coverage.Skipped, graphquery.Skipped{Plugin: "third", Connection: "c-third", Reason: graphquery.SkipNotPermitted})
		hood.Coverage.Unobserved = []graphquery.Population{{Connection: "c-third", Type: "gadgets", Scope: ""}}
		hood.Coverage.UnobservedTotal = 1
		hood.LinkCuts = []graphquery.LinkCut{{}}
	}
	return hood
}

func TestAnAnchoredNeighbourhoodIsTheSubjectAndTheContributorsOwn(t *testing.T) {
	got := narrowedHood(anchorHood(true), "own", 0)

	require.Len(t, got.Nodes, 2)
	root := got.Nodes[0].Resource
	assert.Equal(t, "owner", root.PluginID)
	assert.Nil(t, root.Reference, "the plugin is told no address of the subject")
	assert.Empty(t, root.AddressKey)
	assert.Empty(t, root.Route.Connection)
	assert.Equal(t, "mine", got.Nodes[1].Resource.Reference.Address.ID)
	require.Len(t, got.Edges, 1)
	edge := got.Edges[0]
	assert.Empty(t, edge.Label)
	assert.Nil(t, edge.Attributes)
	assert.Empty(t, edge.Via.Value)
	assert.Nil(t, edge.Via.With)

	// Nothing of another plugin, however much of it there is, changes the answer.
	assert.Equal(t, narrowedHood(anchorHood(false), "own", 0), got)

	// The caller's budget counts what it is told, and says that it cut.
	cut := narrowedHood(anchorHood(true), "own", 1)
	assert.Len(t, cut.Nodes, 1)
	assert.Empty(t, cut.Edges)
	assert.True(t, cut.Truncation.Truncated)
}

func TestAnAnchoredLinkedReadListsTheContributorsOwnAndCountsThoseAlone(t *testing.T) {
	linked := func(foreign int) graphquery.Linked {
		var root graphquery.LinkedRoot
		root.Found = true
		for i := range foreign {
			root.Nodes = append(root.Nodes, anchorNode("third", "theirs", 1))
			root.Edges = append(root.Edges, anchorEdge(0, i+1))
		}
		for _, name := range []string{"a", "b"} {
			root.Nodes = append(root.Nodes, anchorNode("own", name, 1))
			root.Edges = append(root.Edges, anchorEdge(0, len(root.Nodes)))
		}
		root.Count = graphquery.Count{N: foreign + 2, AtLeast: false}
		var out graphquery.Linked
		out.Roots = []graphquery.LinkedRoot{root}
		out.Coverage.Skipped, out.Coverage.Unobserved = []graphquery.Skipped{}, []graphquery.Population{}
		return out
	}

	got := narrowedLinked(linked(7), "own", 1)

	require.Len(t, got.Roots, 1)
	require.Len(t, got.Roots[0].Nodes, 1)
	assert.Equal(t, "a", got.Roots[0].Nodes[0].Resource.Reference.Address.ID)
	require.Len(t, got.Roots[0].Edges, 1)
	assert.Equal(t, 1, got.Roots[0].Edges[0].Target)
	assert.Empty(t, got.Roots[0].Edges[0].Via.Value)
	assert.Equal(t, graphquery.Count{N: 2, AtLeast: false}, got.Roots[0].Count)
	assert.Equal(t, narrowedLinked(linked(0), "own", 1), got)
}

func TestAnAnchoredExplanationCrossesNoResourceOfAnotherPlugin(t *testing.T) {
	chain := func(middle string) graphquery.Explanation {
		var out graphquery.Explanation
		out.Related = true
		out.Nodes = []graphquery.Node{anchorNode("owner", "subject", 0), anchorNode(middle, "middle", 1), anchorNode("own", "mine", 2)}
		out.Edges = []graphquery.Edge{anchorEdge(0, 1), anchorEdge(1, 2)}
		out.Coverage.Skipped, out.Coverage.Unobserved = []graphquery.Skipped{}, []graphquery.Population{}
		out.Keys = []graphquery.KeyReason{{}}
		return out
	}

	got := narrowedExplanation(chain("own"), "own")
	assert.True(t, got.Related)
	require.Len(t, got.Nodes, 3)
	assert.Nil(t, got.Nodes[0].Resource.Reference)
	assert.Nil(t, got.Keys)

	got = narrowedExplanation(chain("third"), "own")
	assert.False(t, got.Related)
	assert.Equal(t, graphquery.ExplainUnrelated, got.Reason)
	assert.Empty(t, got.Nodes)
	assert.Empty(t, got.Edges)
}

func TestPluginGraphReadsFromTheSubjectOfThePageAndFromNoOtherResourceOfAnotherPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, own, reads := pluginGraphRig(t)
		subject := reads.busy
		caller := PluginGraphCaller{Plugin: "p2", Subject: &subject}

		var request graphquery.NeighbourhoodRequest
		request.Target, request.Up, request.Down = subject, 1, 1
		hood, err := reads.service.Neighbourhood(own.ctx, caller, request)
		require.NoError(t, err)
		require.Len(t, hood.Nodes, 1, "the subject alone: the contributor has nothing beside it")
		assert.Equal(t, "p1", hood.Nodes[0].Resource.PluginID)
		assert.Nil(t, hood.Nodes[0].Resource.Reference)

		linked, err := reads.service.Linked(own.ctx, caller, graphquery.LinkedRequest{Target: subject, Types: []string{"pods"}})
		require.NoError(t, err)
		require.Len(t, linked.Roots, 1)
		assert.Empty(t, linked.Roots[0].Nodes)

		// Another resource of the owner is no anchor, and no read but the three takes one.
		other := subject
		reference := *subject.Reference
		reference.Address.ID = "pod-other"
		other.Reference = &reference
		request.Target = other
		_, err = reads.service.Neighbourhood(own.ctx, caller, request)
		assert.Equal(t, "INVALID_REQUEST", classOf(err), "not the subject: %v", err)
		_, err = reads.service.History(own.ctx, caller, graphquery.HistoryRequest{Target: subject})
		assert.Equal(t, "INVALID_REQUEST", classOf(err), "a history of the subject: %v", err)

		request.Target = subject
		_, err = reads.service.Neighbourhood(rig.reader(11).ctx, caller, request)
		assert.Equal(t, "FORBIDDEN", classOf(err), "not the person's own window: %v", err)
		request.Counts = true
		_, err = reads.service.Neighbourhood(own.ctx, caller, request)
		assert.Equal(t, "INVALID_REQUEST", classOf(err), "counts would say what is left out: %v", err)
	})
}

package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a page's binding says it follows is what the host follows: the watch of a count names the types it counts and no others, the watch of a neighbourhood names the types of the resources
// the answer holds, and a page is told its read is live only when the hub holds every population the watch names (recorded, or held live within the window's and the hub's limits).

func countBinding(connection string, types ...string) string {
	return graphBindingText("find", map[string]any{"target": map[string]any{"pluginID": "p1", "route": map[string]any{"connection": connection}}, "count": map[string]any{"types": types}})
}

func TestTheWatchOfACountNamesTheTypesItCountsAndNoOthers(t *testing.T) {
	read := findRead{request: graphquery.FindRequest{Count: &graphquery.FindCount{Types: []string{"pods", "nodes", "pods"}}, Type: "ignored"}}
	request := read.follow(nil)
	require.NotNil(t, request.Changes)
	require.Len(t, request.Changes.Connections, 1)
	assert.Equal(t, []string{"pods", "nodes"}, request.Changes.Connections[0].Types, "each counted type once, and nothing that the count does not name")
	assert.Nil(t, request.Changes.Root)
}

func TestTheWatchOfAPagesNeighbourhoodNamesTheTypesOfItsNodes(t *testing.T) {
	root := graphquery.Target{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: "busy"}, Reference: nil}
	var result graphquery.Neighbourhood
	for _, typ := range []string{"pods", "nodes", "pods"} {
		var node graphquery.Node
		node.Resource.PluginID, node.Resource.Route = "p1", root.Route
		node.Resource.Reference = &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Type: typ}}
		result.Nodes = append(result.Nodes, node)
	}
	var foreign graphquery.Node
	foreign.Resource.PluginID, foreign.Resource.Route = "p1", resourcev2.AccessRoute{Connection: "quiet"}
	foreign.Resource.Reference = &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Type: "secrets"}}
	result.Nodes = append(result.Nodes, foreign)

	linked := neighbourTypes(result, root)
	require.Len(t, linked, 1)
	assert.Equal(t, []string{"nodes", "pods"}, linked[0].Types, "sorted, once each, of the root's connection only")
}

// A count over a type that is recorded is followed: a pod that appears is told. A count that names a type that nothing records or holds live is read, and says that it is not followed.
func TestACountOfAPageIsFollowedForRecordedTypesAndSaysSoWhenItIsNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		reader := rig.hostReader(host)
		recorded := rig.open(reader, asPage(countBinding("busy", "pods"), "p1"))
		first := firstTold(reader, recorded)
		assert.Equal(t, viewdata.FreshnessLive, first.State.Freshness)
		reads := rig.reads(graphquery.OperationFind)

		// The rig's policy proves no whole population, so the count itself is `notCounted` and the answer does not change: what is shown is that the watch wakes the read.
		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		assert.Greater(t, rig.reads(graphquery.OperationFind), reads, "a pod that appears wakes the count")

		other := rig.reader(12)
		unrecorded := rig.open(other, asPage(countBinding("busy", "pods", "ghosts"), "p1"))
		_ = host
		told := firstTold(other, unrecorded)
		assert.Equal(t, viewdata.PhaseReady, told.State.Phase, "it is read")
		assert.Equal(t, viewdata.FreshnessStale, told.State.Freshness, "and not said to be live: no population of ghosts is held")
		assert.Empty(t, rig.upstreamOf(other).token(), "no watch is held that would not tell a change of ghosts")
	})
}

// Nothing that a count does not name wakes it.
func TestACountOfAPageIsNotWokenByAConnectionItDoesNotName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newGraphArmRig(t)
		reader := rig.reader(11)
		opened := rig.open(reader, asPage(countBinding("busy", "pods"), "p1"))
		reads := rig.reads(graphquery.OperationFind)
		rig.changePod(t, "quiet", rig.quiet)
		rig.settle()
		assert.Equal(t, reads, rig.reads(graphquery.OperationFind))
		assert.Len(t, reader.window.told(opened.ViewID), 1)
	})
}

// A neighbourhood of a page follows its neighbours: the watch names the types of the answer's nodes, and a neighbour that changes is told.
func TestANeighbourhoodOfAPageIsToldWhenANeighbourChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		host := newHostWindowRealm()
		rig := newGraphArmRigOver(t, &host)
		reader := rig.hostReader(host)
		target := rig.podTarget("busy")
		binding := graphBindingText("neighbourhood", map[string]any{"target": target, "up": 2, "down": 2})
		opened := rig.open(reader, asPage(binding, "p1"))
		first := firstTold(reader, opened)
		require.Equal(t, viewdata.FreshnessLive, first.State.Freshness)
		reads := rig.reads(graphquery.OperationNeighbourhood)

		rig.addPod("busy", rig.busy, "pod-busy-2")
		rig.settle()
		assert.Greater(t, rig.reads(graphquery.OperationNeighbourhood), reads, "a neighbour that appears wakes the read")
	})
}

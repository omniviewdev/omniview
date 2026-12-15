package resource

import (
	"cmp"
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// An edge is stored on the resource that holds it, pointing at its target, and reads from the holder to the target unless
// it is inverse: "owns" is held by the owned resource and reads from its owner. Up and Down follow an edge in the sense of
// its relationship, not in the direction it is stored in, and the service presents each edge in that sense too.

// historyEdge is an edge as the history stores it.
type historyEdge struct {
	holder, target string
	relationship   string
	inverse        bool
	from           graphhistory.Instant
}

func (e historyEdge) readsFrom() string {
	if e.inverse {
		return e.target
	}
	return e.holder
}

func (e historyEdge) readsTo() string {
	if e.inverse {
		return e.holder
	}
	return e.target
}

// historyGraph is a history that keeps edges and answers the neighbourhood and the changes of a resource by following them
// as the seam says: Down from the resource a relationship reads from to the one it reads to, and Up the other way, whatever
// the direction an edge is stored in. A fake that returned what a test scripted, or followed the stored direction, would
// prove nothing about the direction a read follows.
type historyGraph struct{ edges []historyEdge }

func (g historyGraph) allowed(edge historyEdge, relationships []string) bool {
	return len(relationships) == 0 || slices.Contains(relationships, edge.relationship)
}

// reach returns the depth of every resource within up and down steps of root: negative for the ones reached by Up.
func (g historyGraph) reach(query graphhistory.NeighbourhoodQuery) map[string]int {
	depths := map[string]int{query.Root.Name: 0}
	walk := func(limit, sign int, from, to func(historyEdge) string) {
		frontier := []string{query.Root.Name}
		for step := 1; step <= limit; step++ {
			var next []string
			for _, name := range frontier {
				for _, edge := range g.edges {
					if !g.allowed(edge, query.Relationships) || from(edge) != name {
						continue
					}
					if _, seen := depths[to(edge)]; !seen {
						depths[to(edge)] = sign * step
						next = append(next, to(edge))
					}
				}
			}
			frontier = next
		}
	}
	walk(query.Down, 1, historyEdge.readsFrom, historyEdge.readsTo)
	walk(query.Up, -1, historyEdge.readsTo, historyEdge.readsFrom)
	return depths
}

// scope returns the resources a query reaches, nearest first and the root before every other, and the links between them.
func (g historyGraph) scope(query graphhistory.NeighbourhoodQuery) ([]graphhistory.Node, []graphhistory.Link, error) {
	if query.Up < 0 || query.Down < 0 || query.Up > graphhistory.MaxNeighbourhoodDepth || query.Down > graphhistory.MaxNeighbourhoodDepth {
		return nil, nil, graphhistory.ErrInvalid
	}
	depths := g.reach(query)
	names := make([]string, 0, len(depths))
	for name := range depths {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(max(depths[a], -depths[a]), max(depths[b], -depths[b])), cmp.Compare(depths[b], depths[a]), cmp.Compare(a, b))
	})
	nodes := make([]graphhistory.Node, 0, len(names))
	for _, name := range names {
		nodes = append(nodes, graphhistory.Node{Ref: historyRef(name), Depth: depths[name], State: graphhistory.NodeLive})
	}
	var links []graphhistory.Link
	for _, edge := range g.edges {
		_, holds := depths[edge.holder]
		_, reaches := depths[edge.target]
		if holds && reaches && g.allowed(edge, query.Relationships) {
			links = append(links, graphhistory.Link{
				Source: historyRef(edge.holder), Target: historyRef(edge.target), Relationship: edge.relationship, Sense: graphEdgeSense(edge.inverse), From: edge.from,
			})
		}
	}
	return nodes, links, nil
}

func (g historyGraph) neighbourhood(query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	nodes, links, err := g.scope(query)
	return graphhistory.NeighbourhoodResult{Nodes: nodes, Links: links}, err
}

func (g historyGraph) changes(query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	nodes, links, err := g.scope(graphhistory.NeighbourhoodQuery{Root: query.Root, Up: query.Up, Down: query.Down, Relationships: query.Relationships})
	var result graphhistory.ChangesResult
	for _, node := range nodes {
		result.Nodes = append(result.Nodes, graphhistory.NodeChange{Kind: graphhistory.ChangeAdded, At: "1700000000000001", Ref: node.Ref})
	}
	for _, link := range links {
		result.Links = append(result.Links, graphhistory.LinkChange{Kind: graphhistory.ChangeAdded, At: link.From, Link: link})
	}
	return result, err
}

// historyFamily is three generations of owners and a disk: a pod names its owner and its disk, and the owner names its own.
func historyFamily() historyGraph {
	return historyGraph{edges: []historyEdge{
		{holder: "web-0", target: "owner-0", relationship: "owns", inverse: true, from: "1700000000000001"},
		{holder: "owner-0", target: "root-0", relationship: "owns", inverse: true, from: "1700000000000002"},
		{holder: "web-0", target: "disk-0", relationship: "mounts", from: "1700000000000003"},
	}}
}

func familyFixture(t *testing.T) historyFixture {
	t.Helper()
	fixture := newHistoryFixture(t, fixtureOptions{located: []string{"web-0", "owner-0", "root-0", "disk-0"}})
	graph := historyFamily()
	fixture.backend.neighbourhood = graph.neighbourhood
	fixture.backend.changes = graph.changes
	return fixture
}

// depthsOf maps the name of each resource of a neighbourhood to its depth, and edgesOf names each edge as it is presented:
// from the resource it reads from to the one it reads to.
func depthsOf(neighbourhood GraphHistoryNeighbourhood) map[string]int {
	depths := make(map[string]int, len(neighbourhood.Nodes))
	for _, node := range neighbourhood.Nodes {
		depths[node.Resource.Reference.Address.ID] = node.Depth
	}
	return depths
}

func edgesOf(neighbourhood GraphHistoryNeighbourhood) []string {
	edges := make([]string, 0, len(neighbourhood.Edges))
	for _, edge := range neighbourhood.Edges {
		edges = append(edges, neighbourhood.Nodes[edge.Source].Resource.Reference.Address.ID+" "+edge.Type+" "+neighbourhood.Nodes[edge.Target].Resource.Reference.Address.ID)
	}
	slices.Sort(edges)
	return edges
}

func TestGraphHistoryFollowsEachRelationshipInItsOwnSense(t *testing.T) {
	fixture := familyFixture(t)
	ask := func(name string, up, down int, relationships ...string) GraphHistoryNeighbourhood {
		result, err := fixture.service.Neighbourhood(context.Background(), GraphHistoryNeighbourhoodRequest{Target: historyTarget(name), Up: up, Down: down, Relationships: relationships})
		require.NoError(t, err)
		return result
	}

	up := ask("web-0", 1, 0)
	assert.Equal(t, map[string]int{"web-0": 0, "owner-0": -1}, depthsOf(up), "from a pod, Up reaches its owner, which an edge stored on the pod points at")
	assert.Equal(t, []string{"owner-0 owns web-0"}, edgesOf(up), "and the owner is the source of owns, though the edge is stored on the owned resource")

	down := ask("web-0", 0, 1)
	assert.Equal(t, map[string]int{"web-0": 0, "disk-0": 1}, depthsOf(down), "from a pod, Down reaches what it mounts and not its owner")
	assert.Equal(t, []string{"web-0 mounts disk-0"}, edgesOf(down), "an edge that is not inverse reads in the direction it is stored in")

	both := ask("web-0", 1, 1)
	assert.Equal(t, map[string]int{"web-0": 0, "owner-0": -1, "disk-0": 1}, depthsOf(both))
	assert.Equal(t, []string{"owner-0 owns web-0", "web-0 mounts disk-0"}, edgesOf(both))
	assert.Equal(t, "web-0", both.Nodes[0].Resource.Reference.Address.ID, "the resource that was asked about comes first")

	owned := ask("owner-0", 0, 1)
	assert.Equal(t, map[string]int{"owner-0": 0, "web-0": 1}, depthsOf(owned), "from an owner, Down reaches what it owns: the edge is stored on the pod and points at the owner")
	assert.Equal(t, []string{"owner-0 owns web-0"}, edgesOf(owned))

	disk := ask("disk-0", 1, 0)
	assert.Equal(t, map[string]int{"disk-0": 0, "web-0": -1}, depthsOf(disk), "Up from the end an edge points at reaches the resource that holds it")

	generations := ask("web-0", 2, 0)
	assert.Equal(t, map[string]int{"web-0": 0, "owner-0": -1, "root-0": -2}, depthsOf(generations), "each step Up reaches the owner of the one before")
	below := ask("root-0", 0, 2)
	assert.Equal(t, map[string]int{"root-0": 0, "owner-0": 1, "web-0": 2}, depthsOf(below))

	only := ask("web-0", 1, 1, "mounts")
	assert.Equal(t, map[string]int{"web-0": 0, "disk-0": 1}, depthsOf(only), "a relationship that is not asked for is not followed in either sense")
}

func TestGraphHistoryChangesAreScopedByTheSameSense(t *testing.T) {
	fixture := familyFixture(t)
	ask := func(up, down int) GraphHistoryChanges {
		result, err := fixture.service.Changes(context.Background(), GraphHistoryChangesRequest{Target: historyTarget("web-0"), Up: up, Down: down})
		require.NoError(t, err)
		return result
	}
	names := func(changes GraphHistoryChanges) []string {
		var found []string
		for _, node := range changes.Nodes {
			found = append(found, node.Resource.Reference.Address.ID)
		}
		slices.Sort(found)
		return found
	}

	up := ask(1, 0)
	assert.Equal(t, []string{"owner-0", "web-0"}, names(up), "Up from a pod is its owner")
	require.Len(t, up.Edges, 1)
	assert.Equal(t, "owner-0", up.Edges[0].Source.Reference.Address.ID, "and the edge is presented from the owner to the pod")
	assert.Equal(t, "web-0", up.Edges[0].Target.Reference.Address.ID)

	down := ask(0, 1)
	assert.Equal(t, []string{"disk-0", "web-0"}, names(down), "Down from a pod is what it mounts")
	require.Len(t, down.Edges, 1)
	assert.Equal(t, "web-0", down.Edges[0].Source.Reference.Address.ID)
	assert.Equal(t, "disk-0", down.Edges[0].Target.Reference.Address.ID)

	alone := ask(0, 0)
	assert.Equal(t, []string{"web-0"}, names(alone), "zero and zero is the resource alone")
	assert.Empty(t, alone.Edges)
}

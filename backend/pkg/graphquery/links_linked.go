package graphquery

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// How a linked read follows links. The history joins the pairs that both ends of are recorded, in the first hop it counts and lists; the hub joins the ends that are live only, one root at a
// time with the joiner of a neighbourhood, and appends them to the list of the root after what the history, or the live walk, listed.

// followLinked has a linked read of recorded roots follow the links that keys make, for a caller that follows them and reads every member of its reach: the history caps the holders of a
// reference before the host admits any of them, so that one it refused would take the place of one that the caller reads. Every other caller is given the plain read.
func (c *call) followLinked(ctx context.Context, request *LinkedRequest) error {
	c.beginLinks(ctx, request.Links, request.Relationships)
	if c.link != nil && !c.wholeReach(ctx) {
		c.link = nil
	}
	if c.link == nil {
		return nil
	}
	return c.reachLinked(ctx)
}

// linkedJoiner joins the live ends of the roots of a linked read, one root at a time. seam says that the history made the list of the roots, so that a pair that both ends of are recorded is
// not joined again. It places every end it finds, up to the most a count holds.
func (c *call) linkedJoiner(at Instant, seam bool) *joiner {
	return newJoiner(c, &NeighbourhoodRequest{
		Target: c.target, At: at, Up: 1, Down: 1, Relationships: nil, Attributes: nil, Counts: false, CountBy: "", MaxNodes: MaxCount + 1, Links: c.link.mode,
	}, seam)
}

// linkedEnd is a live end that a key joins a root to, and the link that joins them.
type linkedEnd struct {
	node Node
	edge Edge
}

// endsOf joins the keys of one root and returns the live ends of the types that were asked for, in order of plugin, type, scope and name. One link stands for an end, as in a neighbourhood.
// The second result is true when there were more ends than a count holds.
func (j *joiner) endsOf(ctx context.Context, root Resource, keys []graphhistory.Key, matched map[matchKey]int, types []string) ([]linkedEnd, bool, error) {
	// Only the nodes, the root first, and the edges the join appends are read of it.
	j.hood = new(Neighbourhood)
	j.hood.Nodes = []Node{{Resource: root, Depth: 0, State: NodeLive, Unresolved: false, Stub: nil, Attributes: nil, Findings: nil}}
	j.near, j.edges, j.causes = 1, j.edges[:0], j.causes[:0]
	clear(j.ids)
	clear(j.stubs)
	clear(j.cuts)
	clear(j.matched)
	maps.Copy(j.matched, matched)
	j.ids[nodeID{plugin: root.PluginID, connection: root.Route.Connection, key: root.AddressKey}] = 0
	j.live = nil
	if len(keys) > 0 {
		j.live = map[int][]graphhistory.Key{0: keys}
	}
	if err := j.node(ctx, 0); err != nil {
		return nil, false, err
	}
	slices.SortStableFunc(j.edges, func(a, b Edge) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Target, b.Target), cmp.Compare(a.Via.Rule, b.Via.Rule))
	})
	kept := keepLeast(j.edges)
	ends := make([]linkedEnd, 0, len(kept))
	for _, edge := range kept {
		// The root is the node 0 and no live end is another resource's near node, so the other end of the edge is the sum of the two.
		node := j.hood.Nodes[edge.Source+edge.Target]
		if !slices.Contains(types, node.Resource.Reference.Address.Type) {
			continue
		}
		node.Depth = 1
		if edge.Source != 0 && edge.Sense != SenseSymmetric {
			node.Depth = -1
		}
		ends = append(ends, linkedEnd{node: node, edge: edge})
	}
	slices.SortFunc(ends, func(a, b linkedEnd) int { return compareListed(&a.node.Resource, &b.node.Resource) })
	return ends, slices.Contains(j.causes, CauseNodes), nil
}

// compareListed is the order in which the live ends of a root are listed: by plugin, type, scope key and name, and by connection when those are the same.
func compareListed(a, b *Resource) int {
	first, second := &a.Reference.Address, &b.Reference.Address
	return cmp.Or(
		cmp.Compare(a.PluginID, b.PluginID), cmp.Compare(first.Type, second.Type), cmp.Compare(access.ScopeKey(first.Scope), access.ScopeKey(second.Scope)),
		cmp.Compare(first.ID, second.ID), cmp.Compare(a.Route.Connection, b.Route.Connection),
	)
}

// appendEnds lists the live ends of a root after what it lists, counts them, cuts the list at the limit and names in the truncation what cut it. A far resource is listed and counted once:
// one that the list already holds is left out. disjoint says that what is listed holds no live resource, as the list of the history does; a live walk can list one, and when it did not list
// all that it counted, whether an end is among the others is unknown, so that the count is then a lower bound. more says that there were ends past what a count holds.
func appendEnds(truncation *Truncation, root *LinkedRoot, ends []linkedEnd, more bool, limit int, disjoint bool) {
	held := make(map[nodeID]bool, len(root.Nodes))
	for i := range root.Nodes {
		resource := &root.Nodes[i].Resource
		held[nodeID{plugin: resource.PluginID, connection: resource.Route.Connection, key: resource.AddressKey}] = true
	}
	whole := disjoint || root.Count.N == len(root.Nodes)
	added := 0
	for i := range ends {
		resource := &ends[i].node.Resource
		if held[nodeID{plugin: resource.PluginID, connection: resource.Route.Connection, key: resource.AddressKey}] {
			continue
		}
		added++
		if len(root.Nodes) >= limit {
			continue
		}
		position := len(root.Nodes) + 1
		edge := ends[i].edge
		if edge.Source == 0 {
			edge.Target = position
		} else {
			edge.Source = position
		}
		root.Nodes, root.Edges = append(root.Nodes, ends[i].node), append(root.Edges, edge)
	}
	bounded := more
	switch {
	case added == 0:
	case whole:
		root.Count.N += added
	default:
		// The ones listed and the ones added are all counted, and so are those that the walk counted.
		root.Count.N, bounded = max(root.Count.N, len(held)+added), true
	}
	if root.Count.N > MaxCount {
		root.Count.N, bounded = MaxCount, true
	}
	if len(root.Nodes) > limit {
		root.Nodes, root.Edges = root.Nodes[:limit], root.Edges[:limit]
	}
	if bounded {
		root.Count.AtLeast = true
		cutBy(truncation, CauseScan)
	}
	if root.Count.N > len(root.Nodes) {
		cutBy(truncation, CauseNodes)
	}
}

// cutBy names a bound that cut an answer, once.
func cutBy(truncation *Truncation, cause Cause) {
	if !slices.Contains(truncation.Causes, cause) {
		truncation.Causes = append(truncation.Causes, cause)
	}
	truncation.Truncated = true
}

// completeLinked appends to the list of each found root of a recorded read the resources that keys join it to and that are live only, which no history holds, when the read is of now, and
// says how far to trust the links of the answer. A read of another instant has no live end to join: what the history does not record is told as left out.
func (c *call) completeLinked(ctx context.Context, request *LinkedRequest, asked *graphhistory.LinkedQuery, batch *linkedBatch, answer *Linked) error {
	atNow := request.At == ""
	if atNow {
		join := c.linkedJoiner(request.At, true)
		limit := cmp.Or(request.PerRoot, DefaultLinkedPerRoot)
		for i, position := range batch.positions {
			root := &answer.Roots[position]
			if !root.Found {
				continue
			}
			named, err := c.namedOf(ctx, asked.Roots[i], "")
			if err != nil {
				return err
			}
			var matched map[matchKey]int
			if batch.matched != nil {
				matched = batch.matched[i]
			}
			ends, more, err := join.endsOf(ctx, named, nil, matched, asked.Kinds)
			if err != nil {
				return err
			}
			appendEnds(&answer.Truncation, root, ends, more, limit, true)
		}
	}
	c.linkCoverage(&answer.Coverage, atNow, true)
	return ctx.Err()
}

// liveJoin is what a live walk of a linked read found, as the hub joins it: the roots the walk was given, where each is answered, the keys it read of them and the types of far ends and the
// list limit of the request.
type liveJoin struct {
	roots     []resourcev2.ResourceReference
	positions []int
	keys      []LiveKeys
	types     []string
	limit     int
}

// completeLive joins the keys of the roots of a live walk, whose values the walk read, to what the live index and the other connections hold: no history lists any of them, so every pair is
// the hub's to join.
func (c *call) completeLive(ctx context.Context, walked *liveJoin, answer *Linked) error {
	if err := c.reachLinked(ctx); err != nil {
		return err
	}
	read := make(map[int][]graphhistory.Key, len(walked.keys))
	for _, held := range walked.keys {
		if held.Node < 0 || held.Node >= len(walked.roots) || len(held.Keys) > graphhistory.MaxKeys || slices.ContainsFunc(held.Keys, func(key graphhistory.Key) bool { return key.Validate() != nil }) {
			return brokenLive()
		}
		read[held.Node] = held.Keys
	}
	join := c.linkedJoiner("", false)
	for i := range walked.roots {
		root := &answer.Roots[walked.positions[i]]
		if !root.Found {
			continue
		}
		key, err := resourcev2.AddressKey(walked.roots[i].Address)
		if err != nil {
			return brokenLive()
		}
		named := Resource{
			PluginID: c.target.PluginID, Subject: resourcev2.Subject{Route: c.target.Route, Reference: &walked.roots[i], Part: nil}, AddressKey: key, Handle: "",
		}
		ends, more, err := join.endsOf(ctx, named, read[i], nil, walked.types)
		if err != nil {
			return err
		}
		appendEnds(&answer.Truncation, root, ends, more, walked.limit, false)
	}
	c.linkCoverage(&answer.Coverage, true, false)
	return ctx.Err()
}

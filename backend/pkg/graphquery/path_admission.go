package graphquery

import (
	"cmp"
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// PathQuery.Allow cannot describe a policy that admits only some members of a population.
// Filtering a completed shortest path would let a refused shortcut erase a longer visible path.
// In that case advance one hop at a time, checking each candidate before it enters the frontier.
func (c *call) readPath(ctx context.Context, query graphhistory.PathQuery) (graphhistory.PathResult, error) {
	if !query.Links || c.wholeReach(ctx) {
		return c.hub.reader.Path(ctx, query)
	}
	var search pathSearch
	search.limit = cmp.Or(query.MaxHops, MaxPathHops)
	search.seen = map[graphhistory.Ref]bool{query.From: true}
	search.queue = make([]pathStep, 1)
	search.queue[0].node.Ref = query.From
	for i := 0; i < len(search.queue); i++ {
		root := &search.queue[i].node
		if root.Unresolved {
			continue
		}
		hood, err := c.pathHop(ctx, &query, root.Ref)
		if err != nil {
			return graphhistory.PathResult{}, err
		}
		search.said.add(hood.Coverage, hood.Truncation, hood.Settled)
		if i == 0 {
			if len(hood.Nodes) == 0 {
				break
			}
			query.At = cmp.Or(query.At, graphhistory.Instant(settledOf(hood.Settled)))
			*root = hood.Nodes[0]
			if root.Ref == query.To {
				return search.result(true), ctx.Err()
			}
		}
		found, err := search.advance(ctx, c, &query, i, &hood)
		if err != nil {
			return graphhistory.PathResult{}, err
		}
		if found {
			return search.result(true), ctx.Err()
		}
	}
	return search.result(false), ctx.Err()
}

type pathSearch struct {
	limit int
	queue []pathStep
	seen  map[graphhistory.Ref]bool
	said  trust
}

func (s *pathSearch) advance(ctx context.Context, c *call, query *graphhistory.PathQuery, parent int, hood *graphhistory.NeighbourhoodResult) (bool, error) {
	from := &s.queue[parent].node
	for i := range hood.Links {
		edge := &hood.Links[i]
		ref := edge.Target
		if ref == from.Ref {
			ref = edge.Source
		}
		if s.seen[ref] || !crossesFrom(edge, from.Ref, ref, query.Direction) {
			continue
		}
		ok, err := c.admitEnd(ctx, ref, true)
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		if from.Depth == s.limit {
			s.said.truncation = joinTruncation(s.said.truncation, graphhistory.Cut(graphhistory.CauseDepth))
			break
		}
		if len(s.queue) == graphhistory.MaxPathNodes {
			s.said.truncation = joinTruncation(s.said.truncation, graphhistory.Cut(graphhistory.CauseNodes))
			break
		}
		at := slices.IndexFunc(hood.Nodes, func(node graphhistory.Node) bool { return node.Ref == ref })
		if at < 0 {
			return false, answeredWrongly("Graph history returned a path step with a missing end.")
		}
		node := hood.Nodes[at]
		node.Depth = from.Depth + 1
		s.seen[ref] = true
		s.queue = append(s.queue, pathStep{node: node, edge: *edge, parent: parent})
		if ref == query.To {
			return true, nil
		}
	}
	return false, nil
}

func (s *pathSearch) result(found bool) graphhistory.PathResult {
	var out graphhistory.PathResult
	out.Coverage, out.Truncation, out.Settled = s.said.coverage, s.said.truncation, s.said.settled
	if found {
		out.Found = true
		i := len(s.queue) - 1
		depth := s.queue[i].node.Depth
		out.Nodes, out.Links = make([]graphhistory.Node, depth+1), make([]graphhistory.Link, depth)
		for ; depth > 0; depth-- {
			out.Nodes[depth], out.Links[depth-1] = s.queue[i].node, s.queue[i].edge
			i = s.queue[i].parent
		}
		out.Nodes[0] = s.queue[0].node
	}
	return out
}

type pathStep struct {
	node   graphhistory.Node
	edge   graphhistory.Link
	parent int
}

func (c *call) pathHop(ctx context.Context, query *graphhistory.PathQuery, root graphhistory.Ref) (graphhistory.NeighbourhoodResult, error) {
	ask := graphhistory.NeighbourhoodQuery{
		Root: root, At: query.At, Up: 0, Down: 1, Relationships: query.Relationships, Links: true, Weak: query.Weak,
		Beyond: false, MaxNodes: MaxNeighbourhoodNodes, Allow: query.Allow, Attributes: nil,
	}
	if query.Direction == graphhistory.PathAny {
		ask.Up = 1
	}
	hood, err := c.checkedHop(ctx, &ask)
	if err != nil {
		return hood, err
	}
	// One-hop depth limits belong to the internal read, not the requested path.
	cut := &hood.Truncation
	cut.Causes = slices.DeleteFunc(cut.Causes, func(cause graphhistory.Cause) bool { return cause == graphhistory.CauseDepth })
	cut.Truncated = len(cut.Causes) != 0
	if len(hood.LinkCuts) != 0 && slices.Contains(cut.Causes, graphhistory.CauseFanOut) {
		ask.Links, ask.Weak = false, false
		ask.At = cmp.Or(ask.At, graphhistory.Instant(settledOf(hood.Settled)))
		plain, plainErr := c.checkedHop(ctx, &ask)
		if plainErr != nil {
			return hood, plainErr
		}
		if !slices.Contains(plain.Truncation.Causes, graphhistory.CauseFanOut) {
			withholdFanOut(cut)
		}
	}
	return hood, nil
}

func (c *call) checkedHop(ctx context.Context, ask *graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	hood, err := c.hub.reader.Neighbourhood(ctx, *ask)
	if err != nil {
		return hood, err
	}
	if err = checkBounds(len(hood.Nodes), MaxNeighbourhoodNodes, hood.Coverage, ask.Allow); err != nil {
		return hood, err
	}
	if err = checkNodes(hood.Nodes); err != nil {
		return hood, err
	}
	if err = c.checkLinkCuts(hood.LinkCuts); err != nil {
		return hood, err
	}
	if len(hood.Nodes) != 0 && (hood.Nodes[0].Ref != ask.Root || hood.Nodes[0].Depth != 0) {
		return hood, answeredWrongly("Graph history returned a different root for a path step.")
	}
	for i := range hood.Links {
		edge := &hood.Links[i]
		if !c.within(edge.Source) || !c.within(edge.Target) || len(ask.Relationships) != 0 && !slices.Contains(ask.Relationships, edge.Relationship) {
			return hood, answeredWrongly("Graph history returned an edge outside the requested walk.")
		}
		if edge.Via != nil {
			if _, err = c.link.rules.check(edge); err != nil {
				return hood, err
			}
		}
	}
	return hood, nil
}

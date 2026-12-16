package graphquery

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Neighbourhood returns the resources around one resource as of an instant, or now, and the edges between them. The first node is the resource itself. Every
// resource of the answer is admitted again for the caller before it is returned. A resource of a type, or of a scope, that the connection does not observe is not
// returned, and nor is a relationship that reaches one: a view draws no line to a resource it cannot be shown. A resource of a type that the connection does not
// observe is answered as a resource of a type that was never recorded.
//
// A connection that the history holds nothing of (recording is off for it, nothing of it was recorded, or this build has no history) is walked live, as the connection shows it
// now, when the host has a way to: every edge of such an answer says so (see [OriginLive]). Without one, and for an instant, it is answered as every other read of such a
// connection is, that nothing is recorded for it. A type of the connection that can hold the relationships asked for into the resource and is not read is named in the coverage of
// the answer, whichever way it was read.
//
// A request that follows links (its mode is not off, and the host has rules that join keys) crosses the links that keys make as it crosses the edges that resources declare. The history
// joins the keys of the resources it records; the hub joins the pairs that have an end that is live only, from the host's live key index, and never a pair that both ends of are recorded.
// What the caller may not read is not a link, a count or a place in an order: the person's own windows and the host are told, for a link that reaches it, a stub that names the plugin and the
// type and nothing else, and no other kind of caller is told anything. The first node is still the resource, and the walk reads the connections the caller may read that bear keys as well as the
// one it names, for the far ends of its links. A far end that is live only ends the walk there: its own edges and links are not followed.
func (h *Hub) Neighbourhood(ctx context.Context, principal invocation.Principal, request NeighbourhoodRequest, opts ...Option) (Neighbourhood, error) {
	if err := ValidateTarget(request.Target, TargetResource); err != nil {
		return Neighbourhood{}, err
	}
	if err := validateNeighbourhood(request); err != nil {
		return Neighbourhood{}, err
	}
	c, err := h.openFor(ctx, OperationNeighbourhood, principal, request.Target, opts)
	var none noRecordError
	if errors.As(err, &none) {
		return h.liveNeighbourhood(ctx, c, request)
	}
	if err != nil {
		return Neighbourhood{}, err
	}
	c.beginLinks(request.Links, request.Relationships)
	if c.link != nil {
		if err = c.reachLinked(ctx); err != nil {
			return Neighbourhood{}, err
		}
	}
	root := c.root
	out, err := h.reader.Neighbourhood(ctx, graphhistory.NeighbourhoodQuery{
		Root: root, At: graphhistory.Instant(request.At), Up: request.Up, Down: request.Down,
		Relationships: request.Relationships, Links: c.link != nil, Weak: c.link.weak(), Beyond: c.link.stubsTold(), MaxNodes: request.MaxNodes, Allow: c.reach.Allow(),
	})
	if err != nil {
		return Neighbourhood{}, c.words(ctx, err)
	}
	if err = checkBounds(len(out.Nodes), MaxNeighbourhoodNodes, out.Coverage, c.reach.Allow()); err != nil {
		return Neighbourhood{}, err
	}
	if err = checkNodes(out.Nodes); err != nil {
		return Neighbourhood{}, err
	}
	if len(out.Nodes) > 0 && out.Nodes[0].Ref != root {
		return Neighbourhood{}, resourcev2.NewError("INTERNAL", "Graph history did not answer with the resource first.")
	}
	answer, join, err := c.neighbourhoodOf(ctx, &request, out)
	if err != nil {
		return Neighbourhood{}, err
	}
	if join != nil {
		join.start(&answer)
		if err = c.completeLinks(ctx, join); err != nil {
			return Neighbourhood{}, c.words(ctx, err)
		}
	}
	if unread := c.unreadOf(request); len(unread) > 0 {
		answer.Coverage.Unread, answer.Coverage.Partial = unread, true
	}
	return answer, nil
}

func validateNeighbourhood(request NeighbourhoodRequest) error {
	if err := validateInstant(request.At); err != nil {
		return err
	}
	if err := validateWalk(request.Up, request.Down, request.Relationships); err != nil {
		return err
	}
	if !request.Links.Valid() {
		return Invalid("A neighbourhood follows links in the mode off, strong or all.")
	}
	if request.MaxNodes < 0 || request.MaxNodes > MaxNeighbourhoodNodes {
		return Invalid(fmt.Sprintf("A neighbourhood holds at most %d nodes.", MaxNeighbourhoodNodes))
	}
	return nil
}

// checkNodes refuses an answer with a node that is unresolved and holds a state: a resource of which the history holds no state at the instant has no
// incarnation, and is not compared with an earlier state, so it is not historical.
func checkNodes(nodes []graphhistory.Node) error {
	for _, node := range nodes {
		if node.Unresolved && (node.Incarnation != "" || node.State == graphhistory.NodeHistorical) {
			return resourcev2.NewError("INTERNAL", "Graph history returned a resource that is not recorded as if it were.")
		}
	}
	return nil
}

// neighbourhoodOf names every node of the answer in the caller's terms and admits it again, then points each edge at its nodes. An edge whose end is not among
// the nodes breaks the contract of the history and fails the call. The position of a node is the one record of what was named: a node that the answer holds twice is named
// from the first, and admitted once. A call that follows links gets the joiner that holds what the history said of them.
func (c *call) neighbourhoodOf(ctx context.Context, request *NeighbourhoodRequest, out graphhistory.NeighbourhoodResult) (Neighbourhood, *joiner, error) {
	var join *joiner
	if c.link != nil {
		join = newJoiner(c, request, true)
		if err := join.admitRecorded(ctx, &out); err != nil {
			return Neighbourhood{}, nil, err
		}
	} else if len(out.LinkCuts) > 0 || len(out.Coverage.Dangling) > 0 {
		return Neighbourhood{}, nil, resourcev2.NewError("INTERNAL", "Graph history counted links that were not asked for.")
	}
	nodes, position, err := c.nodesOf(ctx, out.Nodes, join)
	if err != nil {
		return Neighbourhood{}, nil, err
	}
	edges, err := edgesOf(out.Links, position, join)
	if err != nil {
		return Neighbourhood{}, nil, err
	}
	if join != nil {
		if err = join.takeSeam(ctx, out.LinkCuts, out.Coverage.Dangling); err != nil {
			return Neighbourhood{}, nil, err
		}
	}
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return Neighbourhood{}, nil, err
	}
	return Neighbourhood{Page: page, Nodes: nodes, Edges: edges, LinkCuts: nil}, join, nil
}

// admitRecorded checks both orientations of a key link before assigning positions, counting matches or making stubs.
// An out-of-reach reference is still a broken history answer. Only a subsequent resource refusal is silent.
func (j *joiner) admitRecorded(ctx context.Context, out *graphhistory.NeighbourhoodResult) error {
	denied := make(map[graphhistory.Ref]bool)
	for i := range out.Links {
		link := &out.Links[i]
		if link.Via == nil {
			continue
		}
		if _, err := j.l.rules.check(link); err != nil {
			return err
		}
		for _, ref := range [...]graphhistory.Ref{link.Source, link.Target} {
			if denied[ref] {
				continue
			}
			ok, err := j.c.admitEnd(ctx, ref)
			if err != nil {
				return err
			}
			if !ok {
				denied[ref] = true
			}
		}
	}
	if len(denied) > 0 {
		j.dropDenied(out, denied)
	}
	return ctx.Err()
}

// dropDenied keeps only nodes reachable without a refused resource. The history already capped its walk; it cannot say
// which cuts came from a discarded branch, so those marks are withheld.
func (j *joiner) dropDenied(out *graphhistory.NeighbourhoodResult, denied map[graphhistory.Ref]bool) {
	kept := map[graphhistory.Ref]bool{j.c.root: true}
	for changed := true; changed; {
		changed = false
		for i := range out.Links {
			a, b := out.Links[i].Source, out.Links[i].Target
			if !denied[a] && !denied[b] && kept[a] != kept[b] {
				kept[a], kept[b], changed = true, true, true
			}
		}
	}
	j.restoreReferences(out.Links, kept)
	out.Nodes = slices.DeleteFunc(out.Nodes, func(node graphhistory.Node) bool { return !kept[node.Ref] })
	out.Links = slices.DeleteFunc(out.Links, func(link graphhistory.Link) bool { return !kept[link.Source] || !kept[link.Target] })
	out.LinkCuts = nil
	out.Truncation = graphhistory.Cut()
	j.retainedCoverage(&out.Coverage, kept)
}

// restoreReferences puts back one dangling reference for each value whose last recorded holder was refused.
// A live holder can still resolve that same reference in the join.
func (j *joiner) restoreReferences(edges []graphhistory.Link, kept map[graphhistory.Ref]bool) {
	type reference struct {
		source      graphhistory.Ref
		rule, value string
	}
	resolved := make(map[reference]bool)
	for i := range edges {
		edge := &edges[i]
		if edge.Via == nil || !kept[edge.Source] || j.l.rules.byName[edge.Via.Rule].Join != graphhistory.JoinReference {
			continue
		}
		key := reference{source: edge.Source, rule: edge.Via.Rule, value: edge.Via.Value}
		resolved[key] = resolved[key] || kept[edge.Target]
	}
	for key, held := range resolved {
		if !held {
			j.adjust[key.rule]++
		}
	}
}

func (j *joiner) retainedCoverage(coverage *graphhistory.Coverage, kept map[graphhistory.Ref]bool) {
	visible := make([]graphhistory.Population, 0, len(kept))
	for ref := range kept {
		visible = append(visible, graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ref.Scope})
	}
	coverage.HistoryStart = graphhistory.Instant(historyStartOf(j.c.horizons, visible))
	coverage.BeforeHistoryStart = !j.atNow && graphhistory.Instant(j.request.At) < coverage.HistoryStart
	coverage.Unobserved = slices.DeleteFunc(coverage.Unobserved, func(pop graphhistory.Population) bool {
		return !slices.ContainsFunc(visible, func(one graphhistory.Population) bool {
			return one.Environment == pop.Environment && one.Type == pop.Type && (pop.Scope == "" || one.Scope == pop.Scope)
		})
	})
	coverage.UnobservedTotal = len(coverage.Unobserved)
	coverage.Partial = len(coverage.Unobserved) != 0
	// An aggregate over discarded nodes cannot be attributed to the nodes that remain.
	coverage.Dangling = nil
}

// nodesOf names the nodes of an answer, and tells the joiner the links beyond the reach that the history says of each. It returns the position of each resource among them.
func (c *call) nodesOf(ctx context.Context, in []graphhistory.Node, join *joiner) ([]Node, map[graphhistory.Ref]int, error) {
	nodes := make([]Node, 0, len(in))
	position := make(map[graphhistory.Ref]int, len(in))
	for i := range in {
		node := &in[i]
		var resource Resource
		if first, again := position[node.Ref]; again {
			resource = nodes[first].Resource
			// The reference is shared with the node named first: this node gets its own.
			reference := *resource.Reference
			reference.Incarnation = nil
			resource.Reference = &reference
		} else {
			var err error
			if resource, err = c.resourceOf(ctx, node.Ref, ""); err != nil {
				return nil, nil, err
			}
		}
		if node.Incarnation != "" {
			resource.Reference.Incarnation = &node.Incarnation // its own reference: made by nameOf or copied above
		}
		position[node.Ref] = len(nodes)
		nodes = append(nodes, Node{Resource: resource, Depth: node.Depth, State: NodeState(node.State), Unresolved: node.Unresolved, Stub: nil})
		if err := join.takeBeyond(ctx, i, node.Beyond); err != nil {
			return nil, nil, err
		}
	}
	return nodes, position, nil
}

// edgesOf points each link of an answer at its nodes. A link that keys made is an edge only for a call that follows links, and the joiner holds it to the rules.
func edgesOf(in []graphhistory.Link, position map[graphhistory.Ref]int, join *joiner) ([]Edge, error) {
	edges := make([]Edge, 0, len(in))
	for i := range in {
		link := &in[i]
		held, hasHeld := position[link.Source]
		target, hasTarget := position[link.Target]
		if !hasHeld || !hasTarget {
			return nil, resourcev2.NewError("INTERNAL", "Graph history returned an edge between resources it did not return.")
		}
		if join != nil && link.Via != nil {
			edge, err := join.seamEdge(link, held, target)
			if err != nil {
				return nil, err
			}
			edges = append(edges, edge)
			continue
		}
		sense, err := storedLink(link)
		if err != nil {
			return nil, err
		}
		source, end := edgeEnds(sense, held, target)
		edges = append(edges, Edge{
			Source: source, Target: end, Type: link.Relationship, Label: link.Label, Sense: sense, Origin: OriginStored, Via: nil, Conflict: false,
			From: Instant(link.From), To: Instant(link.To),
		})
	}
	return edges, nil
}

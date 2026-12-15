package graphquery

import (
	"context"
	"errors"
	"fmt"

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
	root := c.root
	out, err := h.reader.Neighbourhood(ctx, graphhistory.NeighbourhoodQuery{
		Root: root, At: graphhistory.Instant(request.At), Up: request.Up, Down: request.Down,
		Relationships: request.Relationships, Links: false, Weak: false, Beyond: false, MaxNodes: request.MaxNodes, Allow: c.reach.Allow(),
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
	answer, err := c.neighbourhoodOf(ctx, out)
	if err != nil {
		return Neighbourhood{}, err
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
// from the first, and admitted once.
func (c *call) neighbourhoodOf(ctx context.Context, out graphhistory.NeighbourhoodResult) (Neighbourhood, error) {
	nodes := make([]Node, 0, len(out.Nodes))
	position := make(map[graphhistory.Ref]int, len(out.Nodes))
	for i := range out.Nodes {
		node := &out.Nodes[i]
		var resource Resource
		if first, again := position[node.Ref]; again {
			resource = nodes[first].Resource
			// The reference is shared with the node named first: this node gets its own.
			reference := *resource.Reference
			reference.Incarnation = nil
			resource.Reference = &reference
		} else {
			var err error
			if resource, err = c.nameOf(ctx, node.Ref); err != nil {
				return Neighbourhood{}, err
			}
		}
		if node.Incarnation != "" {
			resource.Reference.Incarnation = &node.Incarnation // its own reference: made by nameOf or copied above
		}
		position[node.Ref] = len(nodes)
		nodes = append(nodes, Node{Resource: resource, Depth: node.Depth, State: NodeState(node.State), Unresolved: node.Unresolved})
	}
	edges := make([]Edge, 0, len(out.Links))
	for i := range out.Links {
		link := &out.Links[i]
		held, hasHeld := position[link.Source]
		target, hasTarget := position[link.Target]
		if !hasHeld || !hasTarget {
			return Neighbourhood{}, resourcev2.NewError("INTERNAL", "Graph history returned an edge between resources it did not return.")
		}
		sense, err := storedLink(link)
		if err != nil {
			return Neighbourhood{}, err
		}
		source, end := edgeEnds(sense, held, target)
		edges = append(edges, Edge{
			Source: source, Target: end, Type: link.Relationship, Label: link.Label, Sense: sense, Origin: OriginStored, Via: nil,
			From: Instant(link.From), To: Instant(link.To),
		})
	}
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return Neighbourhood{}, err
	}
	return Neighbourhood{Page: page, Nodes: nodes, Edges: edges}, nil
}

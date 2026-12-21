package graphquery

import (
	"context"
	"encoding/json"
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
// observe is answered as a resource of a type that was never recorded, and so is one whose reference names an incarnation that is not the one recorded at its address at the instant (see
// [staleIncarnation]).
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
	c, err := h.openFor(ctx, OperationNeighbourhood, principal, request.Target, anchoring(OperationNeighbourhood, principal, &request.Target, opts))
	var none noRecordError
	if errors.As(err, &none) {
		return h.liveNeighbourhood(ctx, c, request)
	}
	if err != nil {
		return Neighbourhood{}, err
	}
	if c.anchored != nil && request.Counts {
		return Neighbourhood{}, Invalid("A neighbourhood that the page of a plugin reads holds no counts.")
	}
	c.beginLinks(ctx, request.Links, request.Relationships)
	if c.link != nil {
		if err = c.reachLinked(ctx); err != nil {
			return Neighbourhood{}, err
		}
	}
	projected := request.Counts || len(request.Attributes) > 0
	restricted := c.anchored == nil && (projected || c.link != nil) && !c.wholeReach(ctx)
	narrow := projected && restricted
	limit := c.maxNodesAsked(request.MaxNodes)
	if narrow {
		limit = 0 // Apply the caller's node budget only after member admission.
	}
	root := c.root
	out, err := h.reader.Neighbourhood(ctx, graphhistory.NeighbourhoodQuery{
		Root: root, At: graphhistory.Instant(request.At), Up: request.Up, Down: request.Down,
		Relationships: request.Relationships, Links: c.link != nil, Weak: c.link.weak(), Beyond: c.link.stubsTold(), Attributes: request.Attributes, MaxNodes: limit, Allow: c.allow(),
	})
	if err = c.walkError(ctx, err, out.Truncation, out.Coverage); err != nil {
		return Neighbourhood{}, err
	}
	if err = checkBounds(len(out.Nodes), MaxNeighbourhoodNodes, out.Coverage, c.allow()); err != nil {
		return Neighbourhood{}, err
	}
	if err = checkNodes(out.Nodes); err != nil {
		return Neighbourhood{}, err
	}
	if len(out.Nodes) > 0 && out.Nodes[0].Ref != root {
		return Neighbourhood{}, resourcev2.NewError("INTERNAL", "Graph history did not answer with the resource first.")
	}
	if len(out.Nodes) > 0 {
		if err = c.checkIncarnation(ctx, request.Target.Reference, out.Nodes[0].Incarnation); err != nil {
			return Neighbourhood{}, err
		}
	}
	if c.anchored != nil || narrow {
		if err = c.admitWalk(ctx, &out, &request); err != nil {
			return Neighbourhood{}, err
		}
	}
	if restricted {
		out.Settled = "" // A population watermark can include updates to refused holders.
	}
	var counts Counts
	var counted bool
	if request.Counts {
		if counts, counted, err = c.firstHop(ctx, &request, &out, narrow); err != nil {
			return Neighbourhood{}, err
		}
	}
	answer, join, err := c.neighbourhoodOf(ctx, &request, out)
	if err != nil {
		return Neighbourhood{}, err
	}
	if counted {
		answer.Counts = &counts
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
	if request.CountBy != "" {
		if !request.Counts {
			return Invalid("Counts by a fact are counts: ask for them.")
		}
		if err := validateAttributes([]string{request.CountBy}); err != nil {
			return err
		}
	}
	return validateAttributes(request.Attributes)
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
	nodes, position, err := c.nodesOf(ctx, out.Nodes, join, request.Attributes)
	if err != nil {
		return Neighbourhood{}, nil, err
	}
	edges, err := c.edgesOf(out.Links, position, join)
	if err != nil {
		return Neighbourhood{}, nil, err
	}
	if join != nil {
		if err = join.checkSeam(ctx, &out); err != nil {
			return Neighbourhood{}, nil, err
		}
	}
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return Neighbourhood{}, nil, err
	}
	return Neighbourhood{Page: page, Nodes: nodes, Edges: edges, LinkCuts: nil, Counts: nil}, join, nil
}

// admitRecorded checks key ends in both orientations and every node reached in an added connection, even through
// declared edges. The admitted names are reused when assigning positions, counting matches and making stubs.
func (j *joiner) admitRecorded(ctx context.Context, out *graphhistory.NeighbourhoodResult) error {
	ends := make(map[graphhistory.Ref]bool)
	for i := range out.Links {
		link := &out.Links[i]
		if link.Via == nil {
			continue
		}
		if _, err := j.l.rules.check(link); err != nil {
			return err
		}
		ends[link.Source], ends[link.Target] = true, true
	}
	if len(ends) == 0 && !j.l.widened {
		// All neighbours are declared and in the original reach. nodesOf already admits them.
		return ctx.Err()
	}
	denied := make(map[graphhistory.Ref]bool)
	for i := range out.Nodes {
		ref := out.Nodes[i].Ref
		keyEnd := ends[ref]
		if (!keyEnd && !j.l.widened) || denied[ref] {
			continue
		}
		ok, err := j.c.admitEnd(ctx, ref, keyEnd)
		if err != nil {
			return err
		}
		if !ok {
			denied[ref] = true
		}
	}
	if len(denied) > 0 {
		j.dropDenied(out, denied)
	}
	return ctx.Err()
}

// dropDenied keeps only nodes reachable without a refused resource. A refusal never changes how cuts are reported.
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
	out.Nodes = slices.DeleteFunc(out.Nodes, func(node graphhistory.Node) bool { return !kept[node.Ref] })
	out.Links = slices.DeleteFunc(out.Links, func(link graphhistory.Link) bool { return !kept[link.Source] || !kept[link.Target] })
	j.retainedCoverage(&out.Coverage, kept)
}

func (j *joiner) retainedCoverage(coverage *graphhistory.Coverage, kept map[graphhistory.Ref]bool) {
	visible := make([]graphhistory.Population, 0, len(kept))
	for ref := range kept {
		visible = append(visible, graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ref.Scope})
	}
	j.c.restrictCoverage(coverage, visible, j.request.At)
}

// restrictCoverage reports gaps and the history horizon only for populations still in the answer.
func (c *call) restrictCoverage(coverage *graphhistory.Coverage, visible []graphhistory.Population, at Instant) {
	coverage.HistoryStart = graphhistory.Instant(historyStartOf(c.horizons, visible))
	coverage.BeforeHistoryStart = at != "" && latest(graphhistory.Instant(at), coverage.HistoryStart) != graphhistory.Instant(at)
	coverage.Unobserved = slices.DeleteFunc(coverage.Unobserved, func(pop graphhistory.Population) bool {
		return !slices.ContainsFunc(visible, func(one graphhistory.Population) bool {
			return one.Environment == pop.Environment && one.Type == pop.Type && (pop.Scope == "" || one.Scope == pop.Scope)
		})
	})
	coverage.UnobservedTotal = len(coverage.Unobserved)
	coverage.Partial = len(coverage.Unobserved) != 0
}

// nodesOf names the nodes of an answer, and tells the joiner the links beyond the reach that the history says of each. It returns the position of each resource among them. The facts of a node
// are the ones that the request named, and a node that holds a name that was not asked for fails the call: a read that names none is answered nodes without facts.
func (c *call) nodesOf(ctx context.Context, in []graphhistory.Node, join *joiner, asked []string) ([]Node, map[graphhistory.Ref]int, error) {
	nodes := make([]Node, 0, len(in))
	position := make(map[graphhistory.Ref]int, len(in))
	for i := range in {
		node := &in[i]
		if err := checkFacts(node.Attributes, asked); err != nil {
			return nil, nil, err
		}
		var resource Resource
		if first, again := position[node.Ref]; again {
			resource = nodes[first].Resource
			// The reference is shared with the node named first: this node gets its own.
			reference := *resource.Reference
			reference.Incarnation = nil
			resource.Reference = &reference
		} else {
			var err error
			if resource, err = c.namedOf(ctx, node.Ref, ""); err != nil {
				return nil, nil, err
			}
		}
		if node.Incarnation != "" {
			resource.Reference.Incarnation = &node.Incarnation // its own reference: made by nameOf or copied above
		}
		position[node.Ref] = len(nodes)
		nodes = append(nodes, Node{Resource: resource, Depth: node.Depth, State: NodeState(node.State), Unresolved: node.Unresolved, Stub: nil, Attributes: node.Attributes})
		if err := join.takeBeyond(ctx, i, node.Beyond); err != nil {
			return nil, nil, err
		}
	}
	if err := c.showNodes(nodes, in); err != nil {
		return nil, nil, err
	}
	return nodes, position, nil
}

// showNodes gives the nodes of an answer what the caller is told of them. A caller that is told handles gets the resource of each sealed afresh with its handle, and a node that stands for a resource of another
// plugin than the caller's own, which is the anchor of the call and no other, is a stub of that plugin and its type and carries no reference. Every other caller is told the nodes as they were named.
func (c *call) showNodes(nodes []Node, in []graphhistory.Node) error {
	if !handlesFor(c.principal.Kind()) {
		return nil
	}
	for i := range nodes {
		resource, err := c.shown(nodes[i].Resource)
		if err != nil {
			return err
		}
		nodes[i].Resource = resource
		if resource.Reference == nil {
			nodes[i].Stub = &Stub{Plugin: resource.PluginID, Type: in[i].Ref.Type}
			nodes[i].Attributes = nil
		}
	}
	return nil
}

// edgesOf points each link of an answer at its nodes. A link that keys made is an edge only for a call that follows links, and the rules it follows hold it: a neighbourhood has a joiner that
// also counts what the history joined, and a path has none.
func (c *call) edgesOf(in []graphhistory.Link, position map[graphhistory.Ref]int, join *joiner) ([]Edge, error) {
	edges := make([]Edge, 0, len(in))
	for i := range in {
		link := &in[i]
		held, hasHeld := position[link.Source]
		target, hasTarget := position[link.Target]
		if !hasHeld || !hasTarget {
			return nil, resourcev2.NewError("INTERNAL", "Graph history returned an edge between resources it did not return.")
		}
		attributes, err := c.factsOfEdge(link)
		if err != nil {
			return nil, err
		}
		if link.Via != nil && c.link != nil {
			var edge Edge
			if join != nil {
				edge, err = join.seamEdge(link, held, target)
			} else {
				edge, _, err = c.keyedEdge(link, held, target)
			}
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
			Attributes: attributes, From: Instant(link.From), To: Instant(link.To),
		})
	}
	return edges, nil
}

// The only foreign resource admitted in a plugin's walk is its page anchor.
// Check the stored holder before reversing an edge, even for a self-link.
// Neither a fact nor a failure to validate it may reveal details of that holder.
func (c *call) factsOfEdge(link *graphhistory.Link) (json.RawMessage, error) {
	if len(link.Attributes) == 0 || !c.edgeAttributes || (c.anchored != nil && link.Source == c.anchored.Root) {
		return nil, nil
	}
	if link.Via != nil || graphhistory.ValidateEdgeAttributes(link.Attributes) != nil {
		return nil, resourcev2.NewError("INTERNAL", "Graph history returned attributes of an edge that it does not hold.")
	}
	return link.Attributes, nil
}

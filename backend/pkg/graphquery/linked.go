package graphquery

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Linked returns, for each of up to fifty resources of one connection, the resources linked to it one relationship away in either direction, as of an instant or now: the first PerRoot of
// them, with the relationship that links each, and how many there are in all. It follows the relationships that resources declare and no link that keys make. The history is asked once, for
// every root at the same state of the history, so that the roots of a list are read together and the reach is laid out once.
//
// A request names its roots, through a connection, or names one resource as its target and no roots. A root that the caller may not read, one that was never recorded, one that was removed before the
// instant and one that began after it are answered alike: Found is false, and nothing of the root is told. A root that the reach cannot name, or that the host refuses, is not sent to the history at
// all. What the caller may not read is not linked, listed, counted or placed in an order: the history is asked for the reach, and every resource of the answer is admitted again for the caller before it is
// returned. The answer is held to what was asked: a list longer than PerRoot, a resource of a type that was not asked for, a relationship that was not asked for, a link that does not join the root and the
// resource it is listed with, facts that were not asked for, and a count that is lower than the list or was stopped without a word of the bound that did it fail the whole read.
//
// A call about one resource is a call about it as every other read about one resource is: a resource that was not found, or that is another object than its reference names, is answered as one that was
// never recorded. It is also the call that takes an anchor (see [takesAnchor]): the UI of a plugin reads the resource its page is about, and what of its own plugin is linked to it, and the answer is the
// one the caller would be given if the rest of the population that holds the resource held nothing. The history is asked for all it lists for the root, the resources that the caller may not read are
// dropped, and what is left is cut to what the caller asked for and counted; a list that the history cut refuses the whole read.
func (h *Hub) Linked(ctx context.Context, principal invocation.Principal, request LinkedRequest, opts ...Option) (Linked, error) {
	if err := validateLinked(&request); err != nil {
		return Linked{}, err
	}
	c, err := h.open(ctx, OperationLinked, principal, request.Target, anchoring(OperationLinked, principal, &request.Target, opts))
	if err != nil {
		return Linked{}, err
	}
	refs, positions, err := c.linkedRoots(ctx, &request)
	if err != nil {
		return Linked{}, err
	}
	asked := graphhistory.LinkedQuery{
		Roots: refs, At: graphhistory.Instant(request.At), Kinds: request.Types, Relationships: request.Relationships, Attributes: request.Attributes, PerRoot: c.perRootAsked(request.PerRoot),
		Allow: c.allow(),
	}
	var out graphhistory.LinkedResult
	if len(refs) > 0 {
		if out, err = c.readLinked(ctx, &request, &asked); err != nil {
			return Linked{}, err
		}
	}
	return c.linkedOf(ctx, max(len(request.Roots), 1), positions, &asked, &out)
}

// readLinked asks the history for the lists of the roots and holds its answer to what was asked and to the root of a call about one resource.
func (c *call) readLinked(ctx context.Context, request *LinkedRequest, asked *graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
	out, err := c.hub.reader.Linked(ctx, *asked)
	if err = c.walkError(ctx, err, out.Truncation, out.Coverage); err != nil {
		return out, err
	}
	if err = checkLinked(asked, &out); err != nil {
		return out, err
	}
	if request.Target.Reference == nil {
		return out, nil
	}
	return out, c.aboutRoot(ctx, request, asked, &out)
}

// aboutRoot holds the answer to a read about one resource to the resource: the history must have found it, which is answered as a resource that was never recorded when it did not, it must be the object that
// the reference names when it names one, and the list of a call that has an anchor is what the caller may read of it.
func (c *call) aboutRoot(ctx context.Context, request *LinkedRequest, asked *graphhistory.LinkedQuery, out *graphhistory.LinkedResult) error {
	if !out.Roots[0].Found {
		return c.words(ctx, graphhistory.ErrNotFound)
	}
	if err := c.hub.checkRoot(ctx, c.root, request.Target.Reference, asked.Allow, graphhistory.Instant(request.At), out.Settled); err != nil {
		return c.words(ctx, err)
	}
	if c.anchored == nil {
		return nil
	}
	return c.keepVisibleLinked(request, &out.Roots[0], &out.Coverage)
}

// keepVisibleLinked is keepVisible for the list of the root of a linked read: it drops the resources of the list that the caller may not read, which are the rest of the population that holds the anchor,
// before anything of the list is named or counted, and cuts what is left to what the caller asked for. The list is all that is linked to the root, or the read is refused: a list that the history cut may have
// held the resources that the caller may not read in the place of ones that it may, and what was dropped cannot be recovered.
func (c *call) keepVisibleLinked(request *LinkedRequest, got *graphhistory.LinkedRoot, coverage *graphhistory.Coverage) error {
	if got.Count.AtLeast || got.Count.N > len(got.Nodes) {
		return anchoredTooLarge()
	}
	nodes, links := got.Nodes[:0], got.Links[:0]
	for i := range got.Nodes {
		if c.within(got.Nodes[i].Ref) {
			nodes, links = append(nodes, got.Nodes[i]), append(links, got.Links[i])
		}
	}
	total := len(nodes)
	if limit := cmp.Or(request.PerRoot, DefaultLinkedPerRoot); total > limit {
		nodes, links = nodes[:limit], links[:limit]
	}
	got.Nodes, got.Links, got.Count = nodes, links, graphhistory.Count{N: total, AtLeast: false}
	visible := make([]graphhistory.Population, len(nodes))
	for i := range nodes {
		ref := nodes[i].Ref
		visible[i] = graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ref.Scope}
	}
	c.restrictCoverage(coverage, visible, request.At)
	return nil
}

// ValidateRoots checks the roots of a read about resources of one connection before the host is asked about any of them: the call is about a connection, it names from one to MaxLinkedRoots resources, and
// each is named by a type and an identifier that the history can keep, in a scope that is written once for each dimension. A call about one resource names it as its target and names no roots.
func ValidateRoots(target Target, roots []resourcev2.ResourceReference) error {
	if target.Reference != nil {
		if len(roots) != 0 {
			return Invalid("A linked read names its roots, or one resource as its target, and not both.")
		}
		return ValidateTarget(target, TargetResource)
	}
	if err := ValidateTarget(target, TargetConnection); err != nil {
		return err
	}
	if n := len(roots); n == 0 || n > MaxLinkedRoots {
		return Invalid(fmt.Sprintf("A linked read names from one to %d resources.", MaxLinkedRoots))
	}
	for i := range roots {
		address := &roots[i].Address
		if address.Type == "" || address.ID == "" || !ValidText(address.Type) || !ValidText(address.ID) {
			return Invalid(fmt.Sprintf("A resource is named by a type and an identifier, valid text of at most %d bytes.", MaxText))
		}
		if _, err := unitsOf([]Unit{{Type: address.Type, Scope: address.Scope}}); err != nil {
			return err
		}
	}
	return nil
}

// validateLinked checks what a linked read asks before the host is asked about it.
func validateLinked(request *LinkedRequest) error {
	if err := ValidateRoots(request.Target, request.Roots); err != nil {
		return err
	}
	if err := validateInstant(request.At); err != nil {
		return err
	}
	if n := len(request.Types); n == 0 || n > MaxCountTypes || slices.ContainsFunc(request.Types, func(typ string) bool { return typ == "" || !ValidText(typ) }) {
		return Invalid(fmt.Sprintf("A linked read names from one to %d types, each valid text of at most %d bytes.", MaxCountTypes, MaxText))
	}
	if request.PerRoot < 0 || request.PerRoot > MaxLinkedPerRoot {
		return Invalid(fmt.Sprintf("A linked read lists at most %d resources for each root.", MaxLinkedPerRoot))
	}
	if err := validateWalk(0, 0, request.Relationships); err != nil {
		return err
	}
	return validateAttributes(request.Attributes)
}

// linkedRoots names the roots the reach can name, in the history's terms, in the order of the request, with the position each has in it, and admits each before the history is asked anything. A root that
// the reach cannot name, or that the host refuses, is never sent to the history: the caller may not read it, or nothing of its type or scope is observed, and the answer for it is the answer for a root
// that was never recorded. The root of a call about one resource is the resource: the reach and the host refuse it as they refuse every read about one.
func (c *call) linkedRoots(ctx context.Context, request *LinkedRequest) ([]graphhistory.Ref, []int, error) {
	if request.Target.Reference != nil {
		if _, err := c.nameOf(ctx, c.root); err != nil {
			return nil, nil, err
		}
		return []graphhistory.Ref{c.root}, []int{0}, nil
	}
	refs := make([]graphhistory.Ref, 0, len(request.Roots))
	positions := make([]int, 0, len(request.Roots))
	for i := range request.Roots {
		ref, why := c.reach.Ref(request.Target.PluginID, request.Target.Route, request.Roots[i])
		if why != access.Reads {
			continue
		}
		admitted, err := c.admitEnd(ctx, ref, true)
		if err != nil {
			return nil, nil, err
		}
		if admitted {
			refs, positions = append(refs, ref), append(positions, i)
		}
	}
	return refs, positions, nil
}

// checkLinked refuses the answer of the history to a linked read that holds what was not asked for. The history is not trusted to have kept to the reach or to what the request named.
func checkLinked(asked *graphhistory.LinkedQuery, out *graphhistory.LinkedResult) error {
	if len(out.Roots) != len(asked.Roots) {
		return answeredWrongly("Graph history answered for other resources than it was asked about.")
	}
	if err := checkBounds(len(out.Roots), MaxLinkedRoots, out.Coverage, asked.Allow); err != nil {
		return err
	}
	limit := cmp.Or(asked.PerRoot, DefaultLinkedPerRoot)
	stopped := false
	for i := range out.Roots {
		if err := checkLinkedRoot(asked, &out.Roots[i], limit); err != nil {
			return err
		}
		stopped = stopped || out.Roots[i].Count.AtLeast
	}
	return checkStopped(stopped, out.Truncation)
}

// checkLinkedRoot refuses the answer for one root that lists more than a root lists, counts fewer than it lists, lists a resource that is not of a type that was asked for, or links it
// to the root by a relationship that was not asked for or in a way that does not join the two, or holds facts that were not asked for, or lists anything of a root that was not found.
func checkLinkedRoot(asked *graphhistory.LinkedQuery, got *graphhistory.LinkedRoot, limit int) error {
	if !got.Found {
		if len(got.Nodes) != 0 || len(got.Links) != 0 || got.Count != (graphhistory.Count{N: 0, AtLeast: false}) {
			return answeredWrongly("Graph history listed what a resource that it did not find links to.")
		}
		return nil
	}
	if len(got.Nodes) > limit || len(got.Links) != len(got.Nodes) || got.Count.N > MaxCount || got.Count.N < 0 || (len(got.Nodes) > got.Count.N && !got.Count.AtLeast) {
		return answeredWrongly("Graph history listed more resources for a root than a root lists, or counted fewer than it listed.")
	}
	if err := checkNodes(got.Nodes); err != nil {
		return err
	}
	for i := range got.Nodes {
		far, link := &got.Nodes[i], &got.Links[i]
		if !slices.Contains(asked.Kinds, far.Ref.Type) || len(far.Beyond) > 0 {
			return answeredWrongly("Graph history listed a resource of a type that was not asked for.")
		}
		if len(asked.Relationships) > 0 && !slices.Contains(asked.Relationships, link.Relationship) {
			return answeredWrongly("Graph history returned a relationship that was not asked for.")
		}
		if err := checkFacts(far.Attributes, asked.Attributes); err != nil {
			return err
		}
	}
	return nil
}

// linkedOf names what the history answered in the caller's terms: every resource of the lists is admitted again for the caller and named, and each is given the edge that links it to its root.
// An entry that was not sent to the history, and one of a root that was not found, is the answer for a root that is not found.
func (c *call) linkedOf(ctx context.Context, roots int, positions []int, asked *graphhistory.LinkedQuery, out *graphhistory.LinkedResult) (Linked, error) {
	answers := make([]LinkedRoot, roots)
	for i := range answers {
		answers[i] = LinkedRoot{Found: false, Nodes: []Node{}, Edges: []Edge{}, Count: Count{N: 0, AtLeast: false}}
	}
	for i := range out.Roots {
		answer, err := c.linkedRootOf(ctx, asked.Roots[i], &out.Roots[i])
		if err != nil {
			return Linked{}, err
		}
		answers[positions[i]] = answer
	}
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return Linked{}, err
	}
	return Linked{Page: page, Roots: answers}, nil
}

// linkedRootOf names the resources of the list of one root, and the edge of each.
func (c *call) linkedRootOf(ctx context.Context, root graphhistory.Ref, got *graphhistory.LinkedRoot) (LinkedRoot, error) {
	answer := LinkedRoot{Found: got.Found, Nodes: make([]Node, 0, len(got.Nodes)), Edges: make([]Edge, 0, len(got.Nodes)), Count: countOf(got.Count)}
	for i := range got.Nodes {
		far := &got.Nodes[i]
		resource, err := c.resourceOf(ctx, far.Ref, far.Incarnation)
		if err != nil {
			return LinkedRoot{}, err
		}
		edge, err := linkedEdge(&got.Links[i], root, far.Ref, i+1)
		if err != nil {
			return LinkedRoot{}, err
		}
		answer.Nodes = append(answer.Nodes, Node{Resource: resource, Depth: far.Depth, State: NodeState(far.State), Unresolved: far.Unresolved, Stub: nil, Attributes: far.Attributes})
		answer.Edges = append(answer.Edges, edge)
	}
	return answer, nil
}

// linkedEdge is the edge that links a resource to the root it is listed under, at the position the resource has in the list after the root: the link must join the two, and reads from its
// Source to its Target in the sense its relationship has, whichever of the two ends the history stored it on.
func linkedEdge(link *graphhistory.Link, root, far graphhistory.Ref, position int) (Edge, error) {
	var held, target int
	switch {
	case link.Source == root && link.Target == far:
		held, target = 0, position
	case link.Source == far && link.Target == root:
		held, target = position, 0
	default:
		return Edge{}, answeredWrongly("Graph history returned a link that does not join a root and the resource it was listed with.")
	}
	sense, err := storedLink(link)
	if err != nil {
		return Edge{}, err
	}
	source, end := edgeEnds(sense, held, target)
	return Edge{
		Source: source, Target: end, Type: link.Relationship, Label: link.Label, Sense: sense, Origin: OriginStored, Via: nil, Conflict: false, From: Instant(link.From), To: Instant(link.To),
	}, nil
}

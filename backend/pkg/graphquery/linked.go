package graphquery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// OmitRoot keeps a refused slot in a validated batch without sending its resource to the history.
// MaxLinkedRoots is fifty. Only the host can set this mask; it can only narrow a request.
func (r *LinkedRequest) OmitRoot(index int) { r.omitted |= 1 << index }

// MaxHostRoots is the most resources one linked read of the host itself names, and only of a connection that the history
// holds nothing of: such a read lists what it walks once for all its roots, so that fifty at a time would list it again
// for each fifty. What is recorded is read [MaxLinkedRoots] at a time.
const MaxHostRoots = 2000

// ErrManyRootsRecorded refuses a read of the host that names more than [MaxLinkedRoots] resources of a connection that
// the history records.
var ErrManyRootsRecorded = errors.New("graphquery: a recorded linked read names no more than fifty resources")

// Linked lists one hop in either direction for each admitted root. Named incarnations are checked
// before the shared scan. An absent batch root retains its position; an absent single target fails.
func (h *Hub) Linked(ctx context.Context, principal invocation.Principal, request LinkedRequest, opts ...Option) (Linked, error) {
	most := MaxLinkedRoots
	if principal.Kind() == invocation.KindHost {
		most = MaxHostRoots
	}
	if err := validateLinked(&request, most); err != nil {
		return Linked{}, err
	}
	c, err := h.openFor(ctx, OperationLinked, principal, request.Target, anchoring(OperationLinked, principal, &request.Target, opts))
	live, err := c.useLive(request.At, err)
	if err != nil {
		return Linked{}, err
	}
	if live {
		return c.liveLinked(ctx, &request)
	}
	if len(request.Roots) > MaxLinkedRoots {
		return Linked{}, ErrManyRootsRecorded
	}
	if request.exact != nil && !request.exact.narrow(c.reach, &request) {
		var nothing Linked
		return nothing, nil
	}
	if err = c.followLinked(ctx, &request); err != nil {
		return Linked{}, err
	}
	kinds, err := c.linkedKinds(request.Types)
	if err != nil {
		return Linked{}, err
	}
	asked := graphhistory.LinkedQuery{
		Roots: nil, At: graphhistory.Instant(request.At), Kinds: kinds, Relationships: request.Relationships,
		Attributes: request.Attributes, PerRoot: request.PerRoot, Links: c.link.hasRules(), Weak: c.link.weak(), Allow: c.allow(),
	}
	batch, err := c.linkedRoots(ctx, &request, &asked)
	if err != nil {
		return Linked{}, err
	}
	var out graphhistory.LinkedResult
	if len(asked.Roots) != 0 {
		if out, err = c.readLinked(ctx, &request, &asked, &batch); err != nil {
			return Linked{}, err
		}
	}
	answer, err := c.linkedOf(ctx, &batch, &asked, &out)
	if err != nil || c.link == nil {
		return answer, err
	}
	if err = c.completeLinked(ctx, &request, &asked, &batch, &answer); err != nil {
		return Linked{}, c.words(ctx, err)
	}
	return answer, nil
}

// The history needs the whole anchor population to locate one resource. It must not spend a place
// on another member. A type shared with the caller cannot be separated before that limit.
func (c *call) linkedKinds(types []string) ([]string, error) {
	if c.anchored == nil {
		return types, nil
	}
	kinds := make([]string, 0, len(types))
	for _, kind := range types {
		if !c.holdsType(kind) {
			continue
		}
		if kind == c.anchored.Root.Type {
			return nil, anchoredTooLarge()
		}
		kinds = append(kinds, kind)
	}
	return kinds, nil
}

func (c *call) readLinked(ctx context.Context, request *LinkedRequest, asked *graphhistory.LinkedQuery, batch *linkedBatch) (graphhistory.LinkedResult, error) {
	narrow := !c.wholeReach(ctx)
	// A read that follows links counts the holders the history listed a root with against the cap, and so lists as many as it can.
	if narrow || c.anchored != nil || c.link != nil {
		asked.PerRoot = MaxLinkedPerRoot
	}
	out, err := c.hub.reader.Linked(ctx, *asked)
	if err != nil {
		return out, c.words(ctx, err)
	}
	if err = checkLinked(asked, &out); err != nil {
		return out, err
	}
	// Before what follows narrows what is said of the list.
	if request.exact != nil {
		request.exact.listed(&out)
	}
	if err = c.checkLinkedRules(&out); err != nil {
		return out, err
	}
	if err = c.checkUnpinned(ctx, batch, asked, &out); err != nil {
		return out, err
	}
	if request.Target.Reference != nil && !out.Roots[0].Found {
		return out, notFound()
	}
	if c.link != nil {
		batch.listed = make([]map[matchKey][]graphhistory.Ref, len(out.Roots))
		for i := range batch.listed {
			batch.listed[i] = make(map[matchKey][]graphhistory.Ref)
		}
		withholdFanOut(&out.Truncation)
	}
	// A partial list from a narrowed population cannot certify a total or a cut, even if
	// every resource that happened to fit was admitted. Rebuild both from visible nodes only.
	if narrow {
		out.Settled, out.Truncation = "", graphhistory.Cut()
	}
	limit := cmp.Or(request.PerRoot, DefaultLinkedPerRoot)
	for i := range out.Roots {
		var listed map[matchKey][]graphhistory.Ref
		if c.link != nil {
			listed = batch.listed[i]
		}
		cut, admitErr := c.admitLinked(ctx, asked.Roots[i], &out.Roots[i], listed, narrow, limit)
		if admitErr != nil {
			return out, admitErr
		}
		if cut {
			out.Truncation = joinTruncation(out.Truncation, graphhistory.Cut(graphhistory.CauseNodes))
		}
	}
	if narrow || c.anchored != nil {
		c.visibleLinkedCoverage(asked, &out, request.At)
	}
	return out, nil
}

// admitLinked keeps of the list of a root what the caller may be shown, and counts it. For a read that follows links, listed is given the holders that the caller reads of each value that
// the history listed the root with.
func (c *call) admitLinked(ctx context.Context, root graphhistory.Ref, got *graphhistory.LinkedRoot, listed map[matchKey][]graphhistory.Ref, narrow bool, limit int) (bool, error) {
	if !got.Found {
		return false, nil
	}
	visible, refusedDeclared := 0, false
	for i := range got.Nodes {
		ok, err := c.admitEnd(ctx, got.Nodes[i].Ref, true)
		if err != nil {
			return false, err
		}
		if !ok {
			refusedDeclared = refusedDeclared || got.Links[i].Via == nil
			continue
		}
		if listed != nil && got.Links[i].Via != nil {
			c.noteListed(listed, root, got.Nodes[i].Ref, &got.Links[i])
		}
		if visible < limit && visible != i {
			got.Nodes[visible], got.Links[visible] = got.Nodes[i], got.Links[i]
		}
		visible++
	}
	switch {
	// A holder that keys join and that is refused leaves the count as if the history had not held it, when the history listed all that it counted.
	case narrow || (visible < len(got.Nodes) && (refusedDeclared || got.Count.N != len(got.Nodes))):
		got.Count = graphhistory.Count{N: visible, AtLeast: true}
	case visible < len(got.Nodes):
		got.Count.N = visible
	}
	shown := min(visible, limit)
	got.Nodes, got.Links = got.Nodes[:shown], got.Links[:shown]
	return visible > limit, nil
}

func (c *call) visibleLinkedCoverage(asked *graphhistory.LinkedQuery, out *graphhistory.LinkedResult, at Instant) {
	var visible []graphhistory.Population
	add := func(ref graphhistory.Ref) {
		visible = append(visible, graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ref.Scope})
	}
	for i := range out.Roots {
		root := &out.Roots[i]
		if root.Found && c.anchored == nil {
			add(asked.Roots[i])
		}
		for j := range root.Nodes {
			add(root.Nodes[j].Ref)
		}
	}
	c.restrictCoverage(&out.Coverage, visible, at)
}

// ValidateRoots checks the roots of a read about resources of one connection before the host is asked about any of them: the call is about a connection, it names from one to MaxLinkedRoots resources, and
// each is named by a type and an identifier that the history can keep, in a scope that is written once for each dimension. A call about one resource names it as its target and names no roots.
func ValidateRoots(target Target, roots []resourcev2.ResourceReference) error {
	return validateRoots(target, roots, MaxLinkedRoots)
}

func validateRoots(target Target, roots []resourcev2.ResourceReference, most int) error {
	if target.Reference != nil {
		if len(roots) != 0 {
			return Invalid("A linked read names its roots, or one resource as its target, and not both.")
		}
		return ValidateTarget(target, TargetResource)
	}
	if err := ValidateTarget(target, TargetConnection); err != nil {
		return err
	}
	if n := len(roots); n == 0 || n > most {
		return Invalid(fmt.Sprintf("A linked read names from one to %d resources.", most))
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
func validateLinked(request *LinkedRequest, most int) error {
	if err := validateRoots(request.Target, request.Roots, most); err != nil {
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
	if !request.Links.Valid() {
		return Invalid("A linked read follows links in the mode off, strong or all.")
	}
	return validateAttributes(request.Attributes)
}

type linkedBatch struct {
	answers   []LinkedRoot
	positions []int
	unknown   []Population
	unpinned  []unpinnedRoot
	// listed holds, for each root that was asked of the history by its place there, the holders it listed the root with, by value, for a read that follows links.
	listed []map[matchKey][]graphhistory.Ref
}

type unpinnedRoot struct {
	index int
	root  *resourcev2.ResourceReference
}

// A provider can omit the watermark. In that case the preflight still excludes stale names before
// the scan, but a replacement in between must also be excluded at the scan's own snapshot.
func (c *call) checkUnpinned(ctx context.Context, batch *linkedBatch, asked *graphhistory.LinkedQuery, out *graphhistory.LinkedResult) error {
	for _, check := range batch.unpinned {
		if !out.Roots[check.index].Found {
			continue
		}
		err := c.hub.checkRoot(ctx, asked.Roots[check.index], check.root, asked.Allow, asked.At, out.Settled)
		if errors.Is(err, errRootReplaced) {
			var absent graphhistory.LinkedRoot
			out.Roots[check.index] = absent
		} else if err != nil {
			return c.words(ctx, err)
		}
	}
	return nil
}

// Admit each end before the scan. Only an observed and admitted root can spend scan capacity.
func (c *call) linkedRoots(ctx context.Context, request *LinkedRequest, asked *graphhistory.LinkedQuery) (linkedBatch, error) {
	n := max(1, len(request.Roots))
	batch := linkedBatch{answers: make([]LinkedRoot, n), positions: make([]int, 0, n), unknown: nil, unpinned: nil, listed: nil}
	asked.Roots = make([]graphhistory.Ref, 0, n)
	for i := range batch.answers {
		batch.answers[i] = LinkedRoot{Found: false, Nodes: []Node{}, Edges: []Edge{}, Count: Count{N: 0, AtLeast: false}}
	}
	if request.Target.Reference != nil {
		err := c.singleLinkedRoot(ctx, &batch, asked, request.Target.Reference)
		return batch, err
	}
	for i := range request.Roots {
		if request.omitted&(1<<i) != 0 {
			continue
		}
		root := &request.Roots[i]
		ref, why := c.reach.Ref(request.Target.PluginID, request.Target.Route, *root)
		if why == access.NotObserved || why == access.Capped {
			batch.answers[i].Count.AtLeast = true
			pop := Population{Connection: request.Target.Route.Connection, Type: root.Address.Type, Scope: access.ScopeKey(root.Address.Scope)}
			if !containsPopulation(batch.unknown, pop) {
				batch.unknown = append(batch.unknown, pop)
			}
		}
		if why == access.Reads {
			if err := c.addLinkedRoot(ctx, &batch, asked, ref, root, i); err != nil {
				return batch, err
			}
		}
	}
	return batch, nil
}

func (c *call) singleLinkedRoot(ctx context.Context, batch *linkedBatch, asked *graphhistory.LinkedQuery, target *resourcev2.ResourceReference) error {
	if _, err := c.nameOf(ctx, c.root); err != nil {
		return err
	}
	if len(asked.Kinds) == 0 {
		batch.answers[0].Found = true
		return c.requireRoot(ctx, target, Instant(asked.At))
	}
	if err := c.addLinkedRoot(ctx, batch, asked, c.root, target, 0); err != nil {
		return err
	}
	if len(asked.Roots) == 0 {
		return notFound()
	}
	return nil
}

func (c *call) addLinkedRoot(ctx context.Context, batch *linkedBatch, asked *graphhistory.LinkedQuery, ref graphhistory.Ref, root *resourcev2.ResourceReference, index int) error {
	// A root is admitted with the call's own context, as the root of a neighbourhood is: the bound on how long a connection that a link reaches may take is not one on the resource that was
	// asked about.
	ok, err := c.admitWithin(ctx, ref, true, false)
	if err != nil || !ok {
		return err
	}
	if namesIncarnation(root) {
		// Pin subsequent checks and the scan to the first snapshot. A replacement installed
		// between the check and the scan must never supply this root's neighbours.
		at, found, checkErr := c.hub.checkedRoot(ctx, ref, root, asked.Allow, asked.At)
		if errors.Is(checkErr, errRootReplaced) {
			return nil
		}
		if checkErr != nil || !found {
			return c.words(ctx, checkErr)
		}
		asked.At = at
		if at == "" {
			batch.unpinned = append(batch.unpinned, unpinnedRoot{index: len(asked.Roots), root: root})
		}
	}
	asked.Roots = append(asked.Roots, ref)
	batch.positions = append(batch.positions, index)
	return nil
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
		root := &out.Roots[i]
		if err := checkLinkedRoot(asked, asked.Roots[i], root, limit); err != nil {
			return err
		}
		// A count past the list is of a full list that was cut, or one that stopped.
		if !root.Count.AtLeast && root.Count.N > len(root.Nodes) && (len(root.Nodes) < limit || !slices.Contains(out.Truncation.Causes, graphhistory.CauseNodes)) {
			return answeredWrongly("Graph history counted more resources for a root than it listed, and did not cut the list.")
		}
		stopped = stopped || root.Count.AtLeast
	}
	return checkStopped(stopped, out.Truncation)
}

// checkLinkedRoot refuses the answer for one root that lists more than a root lists, counts fewer than it lists, lists a resource that is not of a type that was asked for, or links it
// to the root by a relationship that was not asked for or in a way that does not join the two, or holds facts that were not asked for, or lists anything of a root that was not found.
// Every pair that was returned is held to it, past what the list of the answer keeps.
func checkLinkedRoot(asked *graphhistory.LinkedQuery, root graphhistory.Ref, got *graphhistory.LinkedRoot, limit int) error {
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
	listed := make(map[graphhistory.Ref]bool, len(got.Nodes))
	for i := range got.Nodes {
		far, link := &got.Nodes[i], &got.Links[i]
		if listed[far.Ref] {
			return answeredWrongly("Graph history listed one resource twice for a root.")
		}
		listed[far.Ref] = true
		if err := checkLinkedPair(asked, root, far, link); err != nil {
			return err
		}
	}
	return nil
}

// checkLinkedPair holds one resource that the history lists for a root, and the link it lists it with, to what was asked.
func checkLinkedPair(asked *graphhistory.LinkedQuery, root graphhistory.Ref, far *graphhistory.Node, link *graphhistory.Link) error {
	// A link that keys made joins recorded resources, is in an answer only when it was asked for, and has no label and no facts of its own.
	if link.Via != nil && (!asked.Links || far.Unresolved) {
		return answeredWrongly("Graph history returned a link that keys made where none was asked for, or to a resource that is not recorded.")
	}
	if link.Via != nil && (link.Label != "" || len(link.Attributes) != 0) {
		return answeredWrongly("Graph history returned a link that keys made with a label or facts.")
	}
	if err := checkFirstHop(root, far, link); err != nil {
		return err
	}
	if !slices.Contains(asked.Kinds, far.Ref.Type) || len(far.Beyond) > 0 {
		return answeredWrongly("Graph history listed a resource of a type that was not asked for.")
	}
	if len(asked.Relationships) > 0 && !slices.Contains(asked.Relationships, link.Relationship) {
		return answeredWrongly("Graph history returned a relationship that was not asked for.")
	}
	return checkFacts(far.Attributes, asked.Attributes)
}

// checkFirstHop refuses a resource listed for a root that the link listed with it does not join to the root, or that is told as further or nearer than one hop, on the other side of the root
// than the link reads to, or as standing in no known way.
func checkFirstHop(root graphhistory.Ref, far *graphhistory.Node, link *graphhistory.Link) error {
	held, target := 0, 1
	switch {
	case far.Ref == root:
		return answeredWrongly("Graph history listed a root as linked to itself.")
	case link.Source == root && link.Target == far.Ref:
	case link.Source == far.Ref && link.Target == root:
		held, target = target, held
	default:
		return answeredWrongly("Graph history returned a link that does not join a root and the resource it was listed with.")
	}
	sense, _ := edgeSense(link.Sense)
	source, _ := edgeEnds(sense, held, target)
	if (far.Depth != 1 && far.Depth != -1) || (sense != SenseSymmetric && (source == 0) != (far.Depth == 1)) {
		return answeredWrongly("Graph history listed a resource at a depth that the first hop does not have.")
	}
	switch far.State {
	case graphhistory.NodeLive, graphhistory.NodeHistorical, graphhistory.NodeRemoved:
		return nil
	}
	return answeredWrongly("Graph history listed a resource in a state that is none.")
}

// checkLinkedRules holds every link that the history says keys made to the rules that the read follows, listed or not.
func (c *call) checkLinkedRules(out *graphhistory.LinkedResult) error {
	for i := range out.Roots {
		for k := range out.Roots[i].Links {
			link := &out.Roots[i].Links[k]
			if link.Via == nil {
				continue
			}
			if c.link == nil {
				return answeredWrongly("Graph history returned a link that keys made when none was asked for.")
			}
			if _, err := c.link.rules.check(link); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *call) linkedOf(ctx context.Context, batch *linkedBatch, asked *graphhistory.LinkedQuery, out *graphhistory.LinkedResult) (Linked, error) {
	found := false
	for i := range out.Roots {
		if !out.Roots[i].Found {
			continue
		}
		found = true
		answer, err := c.linkedRootOf(ctx, asked.Roots[i], &out.Roots[i])
		if err != nil {
			return Linked{}, err
		}
		batch.answers[batch.positions[i]] = answer
	}
	if !found {
		// Do not say whether any absent root reached the history.
		var empty graphhistory.Coverage
		out.Coverage, out.Truncation, out.Settled = empty, graphhistory.Cut(), ""
	}
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return Linked{}, err
	}
	for _, pop := range batch.unknown {
		if containsPopulation(page.Coverage.Unobserved, pop) {
			continue
		}
		page.Coverage.Partial = true
		page.Coverage.UnobservedTotal++
		if len(page.Coverage.Unobserved) < MaxUnobserved {
			page.Coverage.Unobserved = append(page.Coverage.Unobserved, pop)
		}
	}
	return Linked{Page: page, Roots: batch.answers}, nil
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
		edge, err := c.linkedEdge(&got.Links[i], root, far.Ref, i+1)
		if err != nil {
			return LinkedRoot{}, err
		}
		answer.Nodes = append(answer.Nodes, Node{Resource: resource, Depth: far.Depth, State: NodeState(far.State), Unresolved: far.Unresolved, Stub: nil, Attributes: far.Attributes})
		answer.Edges = append(answer.Edges, edge)
	}
	return answer, nil
}

// linkedEdge is the edge that links a resource to the root it is listed under, at the position the resource has in the list after the root: the link must join the two, and reads from its
// Source to its Target in the sense its relationship has, whichever of the two ends the history stored it on. It holds the attributes the history recorded it with, as every edge that is stored does.
func (c *call) linkedEdge(link *graphhistory.Link, root, far graphhistory.Ref, position int) (Edge, error) {
	var held, target int
	switch {
	case link.Source == root && link.Target == far:
		held, target = 0, position
	case link.Source == far && link.Target == root:
		held, target = position, 0
	default:
		return Edge{}, answeredWrongly("Graph history returned a link that does not join a root and the resource it was listed with.")
	}
	attributes, err := c.factsOfEdge(link)
	if err != nil {
		return Edge{}, err
	}
	if link.Via != nil {
		edge, _, keyErr := c.keyedEdge(link, held, target)
		return edge, keyErr
	}
	sense, err := storedLink(link)
	if err != nil {
		return Edge{}, err
	}
	source, end := edgeEnds(sense, held, target)
	return Edge{
		Source: source, Target: end, Type: link.Relationship, Label: link.Label, Sense: sense, Origin: OriginStored, Via: nil, Conflict: false, Attributes: attributes, From: Instant(link.From), To: Instant(link.To),
	}, nil
}

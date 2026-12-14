package graphhistorytest

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// causeSet is the bounds that cut an answer, as bits.
type causeSet uint8

const (
	causeDepth causeSet = 1 << iota
	causeNodes
	causeEdges
	causeFanOut
	causeRows
	causeScan
)

// maxLinks bounds the links of a neighbourhood: four for each node it may hold. A neighbourhood that has more says so with the cause of
// edges.
const maxLinks = 4 * graphhistory.MaxNeighbourhoodNodes

// truncation returns the truncation of the seam for the causes in the set, in the order the seam lists them.
func (s causeSet) truncation() graphhistory.Truncation {
	var causes []graphhistory.Cause
	for _, pair := range [...]struct {
		bit   causeSet
		cause graphhistory.Cause
	}{
		{causeDepth, graphhistory.CauseDepth}, {causeNodes, graphhistory.CauseNodes}, {causeEdges, graphhistory.CauseEdges},
		{causeFanOut, graphhistory.CauseFanOut}, {causeRows, graphhistory.CauseRows}, {causeScan, graphhistory.CauseScan},
	} {
		if s&pair.bit != 0 {
			causes = append(causes, pair.cause)
		}
	}
	return graphhistory.Cut(causes...)
}

// walkSpec is what a walk around a resource is asked.
type walkSpec struct {
	root          graphhistory.Ref
	at            int64
	up, down      int
	relationships []string
	capNodes      int
	allow         []graphhistory.Population
}

func checkNeighbourhood(q *graphhistory.NeighbourhoodQuery) (walkSpec, error) {
	var spec walkSpec
	at, err := q.At.Micros()
	if err != nil {
		return spec, err
	}
	if err = q.Root.Validate(); err != nil {
		return spec, err
	}
	if err = graphhistory.ValidateAllow(q.Allow); err != nil {
		return spec, err
	}
	if q.MaxNodes < 0 {
		return spec, invalid("a neighbourhood holds at least no nodes")
	}
	if err = checkScope(q.Up, q.Down, q.Relationships); err != nil {
		return spec, err
	}
	capNodes := q.MaxNodes
	if capNodes == 0 || capNodes > graphhistory.MaxNeighbourhoodNodes {
		capNodes = graphhistory.MaxNeighbourhoodNodes
	}
	return walkSpec{root: q.Root, at: at, up: q.Up, down: q.Down, relationships: q.Relationships, capNodes: capNodes, allow: q.Allow}, nil
}

// checkScope refuses how far to walk and which relationships to follow when they break the bounds of the seam.
func checkScope(up, down int, relationships []string) error {
	if up < 0 || up > graphhistory.MaxNeighbourhoodDepth || down < 0 || down > graphhistory.MaxNeighbourhoodDepth {
		return invalid("a walk goes at most five levels in each direction")
	}
	if len(relationships) > graphhistory.MaxRelationshipFilters {
		return invalid("a walk is limited to at most 64 relationships")
	}
	for _, relationship := range relationships {
		if relationship == "" || !graphhistory.ValidText(relationship) {
			return invalid("a relationship is valid text of at most 512 bytes")
		}
	}
	return nil
}

// hood is what the sweeps of a walk found, merged: the resources with their distance from the root, and the edges between them.
type hood struct {
	nodes  map[graphhistory.Ref]int
	links  map[*edge]struct{}
	causes causeSet
	// beyond are the resources that a sweep did not reach for its depth: the depth cut the answer when one of them is not among the nodes that the sweeps
	// reached together.
	beyond []graphhistory.Ref
}

// step is a relationship that a sweep follows from a resource: the edge, and the resource at the far end of it.
type step struct {
	far  graphhistory.Ref
	edge *edge
}

// sweep is one direction of a walk: down follows each relationship from the end it reads from, and up from the end it reads to. It goes a
// level at a time.
type sweep struct {
	sign, depth int
	level       map[graphhistory.Ref]int
	front       []graphhistory.Ref
	links       int
}

// walkLocked reads the resources around the root, up and down, as of an instant. The two directions are separate sweeps from the root, and
// a walk never goes up and then down.
func (r *Reference) walkLocked(spec *walkSpec) *hood {
	found := &hood{nodes: map[graphhistory.Ref]int{spec.root: 0}, links: make(map[*edge]struct{}), causes: 0, beyond: nil}
	for _, s := range [...]*sweep{
		{sign: 1, depth: spec.down, level: map[graphhistory.Ref]int{spec.root: 0}, front: []graphhistory.Ref{spec.root}, links: 0},
		{sign: -1, depth: spec.up, level: map[graphhistory.Ref]int{spec.root: 0}, front: []graphhistory.Ref{spec.root}, links: 0},
	} {
		if s.depth > 0 {
			r.sweepLocked(spec, s, found)
		}
	}
	for _, ref := range found.beyond {
		if _, reached := found.nodes[ref]; !reached {
			found.causes |= causeDepth
			break
		}
	}
	return found
}

func (r *Reference) sweepLocked(spec *walkSpec, s *sweep, found *hood) {
	for round := 0; len(s.front) > 0; round++ {
		chosen := make([]step, 0, len(s.front))
		for _, here := range s.front {
			steps := r.stepsLocked(spec, here, s.sign)
			if len(steps) > spec.capNodes {
				steps, found.causes = steps[:spec.capNodes], found.causes|causeFanOut
			}
			chosen = append(chosen, steps...)
		}
		fresh := freshRefs(chosen, s.level)
		room := max(0, spec.capNodes-len(s.level))
		cut := false
		switch {
		case round >= s.depth:
			if len(fresh) > 0 && r.is(mutNeighbourhoodDepthPerSweep) {
				found.causes |= causeDepth
			}
			found.beyond = append(found.beyond, fresh...)
			fresh = nil
		case len(fresh) > room:
			fresh, found.causes, cut = fresh[:room], found.causes|causeNodes, true
		}
		for _, ref := range fresh {
			s.level[ref] = round + 1
			found.add(ref, s.sign*(round+1))
		}
		s.front = fresh
		s.keep(chosen, found)
		if cut {
			s.front = nil
		}
	}
}

// keep adds the links of the steps whose far end the sweep has, up to the bound on links.
func (s *sweep) keep(chosen []step, found *hood) {
	for _, taken := range chosen {
		if _, has := s.level[taken.far]; !has {
			continue
		}
		if _, known := found.links[taken.edge]; known {
			continue
		}
		if s.links == maxLinks {
			found.causes |= causeEdges
			s.front = nil
			return
		}
		s.links++
		found.links[taken.edge] = struct{}{}
	}
}

// add folds a resource in. One that both sweeps reached stands at the distance that is shorter, down when the two are equal.
func (h *hood) add(ref graphhistory.Ref, depth int) {
	known, ok := h.nodes[ref]
	if !ok || nearer(depth, known) {
		h.nodes[ref] = depth
	}
}

// nearer reports whether depth a is nearer the root than b, and down rather than up when they are as near.
func nearer(a, b int) bool {
	if abs(a) != abs(b) {
		return abs(a) < abs(b)
	}
	return a > b
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// freshRefs returns the resources at the far end of the steps that the sweep has not reached, each once, in order.
func freshRefs(chosen []step, level map[graphhistory.Ref]int) []graphhistory.Ref {
	var fresh []graphhistory.Ref
	for _, taken := range chosen {
		if _, known := level[taken.far]; !known {
			fresh = append(fresh, taken.far)
		}
	}
	slices.SortFunc(fresh, compareRefs)
	return slices.Compact(fresh)
}

// stepsLocked returns the relationships that a sweep follows from a resource, in the order of the resource at the far end, and then of the
// relationship, the label and the instant the edge began. An edge is followed in the sense of its relationship: down from the end it reads
// from, up from the end it reads to.
func (r *Reference) stepsLocked(spec *walkSpec, here graphhistory.Ref, sign int) []step {
	var steps []step
	consider := func(e *edge) {
		if !e.current(spec.at) || !r.wantedLocked(spec.relationships, e.relationship) {
			return
		}
		from, to := e.holder, e.target
		if e.inverse && !r.is(mutNeighbourhoodStoredDirection) {
			from, to = to, from
		}
		near, far := from, to
		if sign < 0 {
			near, far = to, from
		}
		if near == here && (r.is(mutLeakNeighbourhood) || admits(spec.allow, far)) {
			steps = append(steps, step{far: far, edge: e})
		}
	}
	if set := r.graph.out[here]; set != nil {
		for _, e := range set.all {
			consider(e)
		}
	}
	for _, e := range r.graph.in[here] {
		if e.holder != here {
			consider(e)
		}
	}
	slices.SortFunc(steps, func(a, b step) int {
		return cmp.Or(
			compareRefs(a.far, b.far), strings.Compare(a.edge.relationship, b.edge.relationship), strings.Compare(a.edge.label, b.edge.label),
			cmp.Compare(a.edge.from, b.edge.from),
		)
	})
	return steps
}

// wantedLocked reports whether a walk follows a relationship.
func (r *Reference) wantedLocked(relationships []string, relationship string) bool {
	return len(relationships) == 0 || r.is(mutNeighbourhoodIgnoresRelationships) || slices.Contains(relationships, relationship)
}

// finish orders the resources, the root first and then by distance, keeps the first capNodes of them and the links between the resources
// that remain, and says which bounds withheld something.
func (h *hood) finish(root graphhistory.Ref, capNodes int) ([]graphhistory.Ref, []*edge, causeSet) {
	var cut causeSet
	refs := make([]graphhistory.Ref, 0, len(h.nodes))
	for ref := range h.nodes {
		refs = append(refs, ref)
	}
	slices.SortFunc(refs, func(a, b graphhistory.Ref) int {
		return cmp.Or(
			boolCompare(a == root, b == root), cmp.Compare(abs(h.nodes[a]), abs(h.nodes[b])), cmp.Compare(h.nodes[b], h.nodes[a]),
			compareRefs(a, b),
		)
	})
	if len(refs) > capNodes {
		refs, cut = refs[:capNodes], cut|causeNodes
	}
	kept := make(map[graphhistory.Ref]int, len(refs))
	for _, ref := range refs {
		kept[ref] = abs(h.nodes[ref])
	}
	links := make([]*edge, 0, len(h.links))
	for e := range h.links {
		_, holder := kept[e.holder]
		_, target := kept[e.target]
		if holder && target {
			links = append(links, e)
		}
	}
	slices.SortFunc(links, func(a, b *edge) int {
		return cmp.Or(
			cmp.Compare(min(kept[a.holder], kept[a.target]), min(kept[b.holder], kept[b.target])), compareRefs(a.holder, b.holder),
			compareRefs(a.target, b.target), strings.Compare(a.relationship, b.relationship), strings.Compare(a.label, b.label),
			cmp.Compare(a.from, b.from),
		)
	})
	if len(links) > maxLinks {
		links, cut = links[:maxLinks], cut|causeEdges
	}
	return refs, links, cut
}

// boolCompare orders true before false.
func boolCompare(a, b bool) int {
	if a == b {
		return 0
	}
	if a {
		return -1
	}
	return 1
}

// emptyNeighbourhood is the answer for a root that was not there: no node, and what the history says of its population.
func emptyNeighbourhood(settled graphhistory.Instant, coverage graphhistory.Coverage) graphhistory.NeighbourhoodResult {
	return graphhistory.NeighbourhoodResult{
		Nodes: []graphhistory.Node{}, Links: []graphhistory.Link{}, Coverage: coverage, Truncation: graphhistory.Cut(), Settled: settled,
	}
}

func (r *Reference) Neighbourhood(ctx context.Context, query graphhistory.NeighbourhoodQuery) (graphhistory.NeighbourhoodResult, error) {
	spec, err := checkNeighbourhood(&query)
	if err != nil {
		return emptyNeighbourhood("", emptyCoverage(0, false)), err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyNeighbourhood("", emptyCoverage(0, false)), err
	}
	spec.allow = allow
	environment := r.graph.environments[query.Root.Environment]
	if environment == nil || (!r.is(mutLeakNeighbourhood) && !admits(allow, query.Root)) {
		if environment != nil && r.is(mutOutsideRootIsEmpty) {
			return emptyNeighbourhood(settled, emptyCoverage(0, false)), nil
		}
		return emptyNeighbourhood("", emptyCoverage(0, false)), graphhistory.ErrNotFound
	}
	if spec.at != 0 && spec.at < environment.start {
		return emptyNeighbourhood(settled, emptyCoverage(environment.start, true)), nil
	}
	return r.neighbourhoodLocked(&spec, environment.start, settled), nil
}

// neighbourhoodLocked reads the neighbourhood of a root that the caller may read.
func (r *Reference) neighbourhoodLocked(spec *walkSpec, start int64, settled graphhistory.Instant) graphhistory.NeighbourhoodResult {
	found := r.walkLocked(spec)
	refs, links, cut := found.finish(spec.root, spec.capNodes)
	judging := judged{first: spec.at, after: r.past(spec.at), named: true, now: spec.at == 0}
	root := r.rootLocked(spec)
	if root == nil {
		depends := []graphhistory.Population{r.dependsLocked(spec.allow, spec.root)}
		return emptyNeighbourhood(settled, r.coverageLocked(spec.allow, depends, judging, start, false))
	}
	nodes := make([]graphhistory.Node, 0, len(refs))
	depends := make([]graphhistory.Population, 0, len(refs))
	for _, ref := range refs {
		node := r.nodeLocked(spec, ref, found.nodes[ref], root)
		nodes = append(nodes, node)
		depends = append(depends, r.dependsLocked(spec.allow, ref))
	}
	seamLinks := make([]graphhistory.Link, len(links))
	for i, e := range links {
		seamLinks[i] = linkOf(e)
	}
	causes := (found.causes | cut).truncation()
	if r.is(mutNeighbourhoodNoCauses) {
		causes = graphhistory.Cut()
	}
	return graphhistory.NeighbourhoodResult{
		Nodes: nodes, Links: seamLinks, Coverage: r.coverageLocked(spec.allow, depends, judging, start, false), Truncation: causes,
		Settled: settled,
	}
}

// rootedState is how a root stands: the version it is returned as, and whether it is returned at all.
type rootedState struct {
	then *version
}

// rootLocked tells whether the root of a walk was there at the instant, as far as the history knows. A root that has a version then is
// returned as that. One that has none is returned as the last state it had when it was removed before the instant, or as an unresolved
// target when a relationship names it then; any other root was not there, and the answer holds no node.
func (r *Reference) rootLocked(spec *walkSpec) *rootedState {
	res := r.graph.resources[spec.root]
	if res != nil {
		if then := res.at(spec.at); then != nil {
			return &rootedState{then: then}
		}
		if last := res.last(spec.at); last != nil {
			return &rootedState{then: last}
		}
	}
	if r.namedLocked(spec) {
		return &rootedState{then: nil}
	}
	return nil
}

// namedLocked reports whether a relationship that the caller may read names the root at the instant of a walk, in either direction.
func (r *Reference) namedLocked(spec *walkSpec) bool {
	if set := r.graph.out[spec.root]; set != nil {
		for _, e := range set.all {
			if e.current(spec.at) && (r.is(mutLeakNeighbourhood) || admits(spec.allow, e.target)) {
				return true
			}
		}
	}
	for _, e := range r.graph.in[spec.root] {
		if e.current(spec.at) && (r.is(mutLeakNeighbourhood) || admits(spec.allow, e.holder)) {
			return true
		}
	}
	return false
}

// nodeLocked returns a resource of a neighbourhood: how far it is from the root, what it was at the instant of the read, and how its name
// stands now.
func (r *Reference) nodeLocked(spec *walkSpec, ref graphhistory.Ref, depth int, root *rootedState) graphhistory.Node {
	res := r.graph.resources[ref]
	var then *version
	switch {
	case ref == spec.root:
		then = root.then
	case res != nil:
		then = res.at(spec.at)
	}
	if r.is(mutNeighbourhoodAlwaysLive) {
		incarnation := ""
		if then != nil {
			incarnation = then.incarnation
		}
		return graphhistory.Node{Ref: ref, Depth: depth, State: graphhistory.NodeLive, Incarnation: incarnation, Unresolved: false}
	}
	node := graphhistory.Node{Ref: ref, Depth: depth, State: standing(res, then), Incarnation: "", Unresolved: then == nil}
	if then != nil {
		node.Incarnation = then.incarnation
	}
	return node
}

// standing says how a resource stands now, compared with the state that was returned of it: removed when it is gone, historical when its
// name holds another object, live otherwise. An object that has no incarnation on either side is taken for the same.
func standing(res *resource, then *version) graphhistory.NodeState {
	var now *version
	if res != nil {
		now = res.live()
	}
	if now == nil {
		return graphhistory.NodeRemoved
	}
	if then != nil && then.incarnation != "" && now.incarnation != "" && then.incarnation != now.incarnation {
		return graphhistory.NodeHistorical
	}
	return graphhistory.NodeLive
}

func populationOfRef(ref graphhistory.Ref) graphhistory.Population {
	return graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ref.Scope}
}

// populationOfLocked is the population a resource belongs to: the one whose frame wrote it, or the one it would be written by when the
// history holds no state of it.
func (r *Reference) populationOfLocked(ref graphhistory.Ref) graphhistory.Population {
	if res := r.graph.resources[ref]; res != nil {
		return res.population
	}
	return populationOfRef(ref)
}

// linkOf returns an edge as the seam names it, in the orientation it was stored.
func linkOf(e *edge) graphhistory.Link {
	return graphhistory.Link{
		Source: e.holder, Target: e.target, Relationship: e.relationship, Inverse: e.inverse, Label: e.label, From: instant(e.from), To: instant(e.to),
	}
}

package resource

import (
	"bytes"
	"cmp"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// The walk of a live graph follows the edges of the members a connection shows in the sense of their relationships, as the history's does: an edge is held by one member and
// points at another, and reads from its holder to its target when its sense is forward, from its target to its holder when it is inverse, and both ways when it is
// symmetric. Down crosses an edge from the end it reads from, Up from the end it reads to. The two directions are separate sweeps from the resource, a level at a time, and
// a walk never goes up and then down.

// maxLiveEdges is the most edges a walk answers with: four for each node it may hold, as the history's walk does.
const maxLiveEdges = 4 * graphquery.MaxNeighbourhoodNodes

// liveEdge is an edge a member holds, as the extractor read it.
type liveEdge struct {
	holder, target graphhistory.Ref
	relationship   string
	sense          graphhistory.Sense
	label          string
	attributes     []byte
}

// liveGraph is the edges that the members of a walk hold, by the member that holds each and by the resource it points at.
type liveGraph struct {
	held map[graphhistory.Ref][]*liveEdge
	into map[graphhistory.Ref][]*liveEdge
}

func newLiveGraph() liveGraph {
	return liveGraph{held: make(map[graphhistory.Ref][]*liveEdge), into: make(map[graphhistory.Ref][]*liveEdge)}
}

// replace sets the edges a member holds to the ones it holds now.
func (g *liveGraph) replace(holder graphhistory.Ref, edges []graphhistory.Edge) {
	g.drop(holder)
	if len(edges) == 0 {
		return
	}
	held := make([]*liveEdge, 0, len(edges))
	for i := range edges {
		edge := &liveEdge{holder: holder, target: edges[i].Target, relationship: edges[i].Relationship, sense: edges[i].Sense, label: edges[i].Label, attributes: edges[i].Attributes}
		// A field-path name can borrow an entire JSON array. Retain only the bytes
		// charged for this extracted edge, after admission and the member limit.
		edge.target.Name = strings.Clone(edge.target.Name)
		held = append(held, edge)
		g.into[edge.target] = append(g.into[edge.target], edge)
	}
	g.held[holder] = held
}

// drop forgets the edges a member holds.
func (g *liveGraph) drop(holder graphhistory.Ref) {
	for _, edge := range g.held[holder] {
		pointed := slices.DeleteFunc(g.into[edge.target], func(other *liveEdge) bool { return other == edge })
		if len(pointed) == 0 {
			delete(g.into, edge.target)
		} else {
			g.into[edge.target] = pointed
		}
	}
	delete(g.held, holder)
}

// reading is one way that a relationship reads: from one end of an edge to the other.
type reading struct{ from, to graphhistory.Ref }

// readings returns the ways that an edge reads.
func (e *liveEdge) readings() []reading {
	forward, backward := reading{from: e.holder, to: e.target}, reading{from: e.target, to: e.holder}
	switch {
	case e.sense == graphhistory.SenseInverse:
		return []reading{backward}
	case e.sense == graphhistory.SenseSymmetric && e.holder != e.target:
		return []reading{forward, backward}
	default:
		return []reading{forward}
	}
}

// liveStep is an edge that a sweep follows from a resource, and the resource at the far end of it.
type liveStep struct {
	far  graphhistory.Ref
	edge *liveEdge
}

// steps returns the edges that a sweep follows from a resource, in the order of the resource at the far end and then of the relationship and the label: down (sign one)
// from the end an edge reads from, up (sign minus one) from the end it reads to, and an edge that reads both ways from either of its ends in either direction.
func (g *liveGraph) steps(here graphhistory.Ref, sign int, relationships []string) []liveStep {
	var steps []liveStep
	g.visitSteps(here, sign, func(step liveStep) bool {
		if len(relationships) == 0 || slices.Contains(relationships, step.edge.relationship) {
			steps = append(steps, step)
		}
		return true
	})
	orderLiveSteps(steps)
	return steps
}

// visitSteps exposes directed adjacency without allocating or sorting a list. In
// particular a scan at its ceiling needs only the first further admitted edge.
func (g *liveGraph) visitSteps(here graphhistory.Ref, sign int, visit func(liveStep) bool) {
	consider := func(e *liveEdge) bool {
		for _, way := range e.readings() {
			near, far := way.from, way.to
			if sign < 0 {
				near, far = way.to, way.from
			}
			if near == here && !visit(liveStep{far: far, edge: e}) {
				return false
			}
		}
		return true
	}
	for _, e := range g.held[here] {
		if !consider(e) {
			return
		}
	}
	for _, e := range g.into[here] {
		if e.holder != here && !consider(e) {
			return
		}
	}
}

func orderLiveSteps(steps []liveStep) {
	slices.SortFunc(steps, func(a, b liveStep) int {
		return cmp.Or(compareLiveRefs(a.far, b.far), strings.Compare(a.edge.relationship, b.edge.relationship), strings.Compare(a.edge.label, b.edge.label),
			cmp.Compare(a.edge.sense, b.edge.sense), compareLiveRefs(a.edge.holder, b.edge.holder), bytes.Compare(a.edge.attributes, b.edge.attributes))
	})
}

func compareLiveRefs(a, b graphhistory.Ref) int {
	return cmp.Or(cmp.Compare(a.Environment, b.Environment), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Name, b.Name))
}

// liveCauses is the bounds that cut a walk, as bits.
type liveCauses uint8

const (
	liveCutDepth liveCauses = 1 << iota
	liveCutNodes
	liveCutEdges
	liveCutFanOut
	liveCutScan
)

// truncation returns the truncation of the hub for the causes in the set, in the order the hub lists them.
func (c liveCauses) truncation() graphquery.Truncation {
	causes := []graphquery.Cause{}
	for _, pair := range [...]struct {
		bit   liveCauses
		cause graphquery.Cause
	}{{liveCutDepth, graphquery.CauseDepth}, {liveCutNodes, graphquery.CauseNodes}, {liveCutEdges, graphquery.CauseEdges}, {liveCutFanOut, graphquery.CauseFanOut}, {liveCutScan, graphquery.CauseScan}} {
		if c&pair.bit != 0 {
			causes = append(causes, pair.cause)
		}
	}
	return graphquery.Truncation{Truncated: len(causes) > 0, Causes: causes}
}

// liveKind is what the room of a walk is shared between (see [graphhistory.ShareRoom]): the types, and in the answer the two directions as well.
type liveKind struct {
	environment graphhistory.Environment
	typ         string
	up          bool
}

func kindOfRef(ref graphhistory.Ref) liveKind {
	return liveKind{environment: ref.Environment, typ: ref.Type, up: false}
}

// liveHood is what the sweeps of a walk found, merged: the resources with their distance from the root, and the edges between them.
type liveHood struct {
	nodes  map[graphhistory.Ref]int
	links  map[*liveEdge]struct{}
	causes liveCauses
	// beyond are the resources that a sweep did not reach for its depth: the depth cut the answer when one of them is not among the nodes that the sweeps reached together.
	beyond []graphhistory.Ref
}

// liveSweep is one direction of a walk.
type liveSweep struct {
	sign, depth int
	level       map[graphhistory.Ref]int
	front       []graphhistory.Ref
	links       int
}

// liveWalked is the answer of a walk, in the order the hub gives it: the resources, the root first and then by distance, with their depths, and the edges between them.
type liveWalked struct {
	refs   []graphhistory.Ref
	depths map[graphhistory.Ref]int
	edges  []*liveEdge
	causes liveCauses
}

// walk reads the resources around the root, up and down, in at most capNodes nodes. visible says which resources are part of the graph for the caller: one that is not is followed
// to nothing and counted toward nothing.
func (g *liveGraph) walk(root graphhistory.Ref, up, down int, relationships []string, capNodes int, visible func(graphhistory.Ref) bool) liveWalked {
	found := &liveHood{nodes: map[graphhistory.Ref]int{root: 0}, links: make(map[*liveEdge]struct{}), causes: 0, beyond: nil}
	for _, s := range [...]*liveSweep{
		{sign: 1, depth: down, level: map[graphhistory.Ref]int{root: 0}, front: []graphhistory.Ref{root}, links: 0},
		{sign: -1, depth: up, level: map[graphhistory.Ref]int{root: 0}, front: []graphhistory.Ref{root}, links: 0},
	} {
		if s.depth > 0 {
			g.sweep(s, found, relationships, capNodes, visible)
		}
	}
	for _, ref := range found.beyond {
		if _, reached := found.nodes[ref]; !reached {
			found.causes |= liveCutDepth
			break
		}
	}
	return found.finish(root, capNodes)
}

func (g *liveGraph) sweep(s *liveSweep, found *liveHood, relationships []string, capNodes int, visible func(graphhistory.Ref) bool) {
	for round := 0; len(s.front) > 0; round++ {
		chosen := make([]liveStep, 0, len(s.front))
		for _, here := range s.front {
			steps := slices.DeleteFunc(g.steps(here, s.sign, relationships), func(step liveStep) bool { return !visible(step.far) })
			if len(steps) > capNodes {
				steps = graphhistory.ShareRoom(steps, capNodes, func(step liveStep) liveKind { return kindOfRef(step.far) })
				found.causes |= liveCutFanOut
			}
			chosen = append(chosen, steps...)
		}
		fresh := freshLiveRefs(chosen, s.level)
		room := max(0, capNodes-len(s.level))
		cut := false
		switch {
		case round >= s.depth:
			found.beyond = append(found.beyond, fresh...)
			fresh = nil
		case len(fresh) > room:
			fresh, found.causes, cut = graphhistory.ShareRoom(fresh, room, kindOfRef), found.causes|liveCutNodes, true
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

// keep adds the edges of the steps whose far end the sweep has, up to the bound on edges.
func (s *liveSweep) keep(chosen []liveStep, found *liveHood) {
	for _, taken := range chosen {
		if _, has := s.level[taken.far]; !has {
			continue
		}
		if _, known := found.links[taken.edge]; known {
			continue
		}
		if s.links == maxLiveEdges {
			found.causes |= liveCutEdges
			s.front = nil
			return
		}
		s.links++
		found.links[taken.edge] = struct{}{}
	}
}

// add folds a resource in. One that both sweeps reached stands at the distance that is shorter, down when the two are equal.
func (h *liveHood) add(ref graphhistory.Ref, depth int) {
	known, ok := h.nodes[ref]
	if !ok || nearerLive(depth, known) {
		h.nodes[ref] = depth
	}
}

// nearerLive reports whether depth a is nearer the root than b, and down rather than up when they are as near.
func nearerLive(a, b int) bool {
	if absLive(a) != absLive(b) {
		return absLive(a) < absLive(b)
	}
	return a > b
}

func absLive(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// freshLiveRefs returns the resources at the far end of the steps that the sweep has not reached, each once, in order.
func freshLiveRefs(chosen []liveStep, level map[graphhistory.Ref]int) []graphhistory.Ref {
	var fresh []graphhistory.Ref
	for _, taken := range chosen {
		if _, known := level[taken.far]; !known {
			fresh = append(fresh, taken.far)
		}
	}
	slices.SortFunc(fresh, compareLiveRefs)
	return slices.Compact(fresh)
}

// finish orders the resources, the root first and then by distance, keeps the first capNodes of them and the edges between the resources that remain.
func (h *liveHood) finish(root graphhistory.Ref, capNodes int) liveWalked {
	causes := h.causes
	refs := make([]graphhistory.Ref, 0, len(h.nodes))
	for ref := range h.nodes {
		refs = append(refs, ref)
	}
	slices.SortFunc(refs, func(a, b graphhistory.Ref) int {
		return cmp.Or(boolLiveCompare(a == root, b == root), cmp.Compare(absLive(h.nodes[a]), absLive(h.nodes[b])), cmp.Compare(h.nodes[b], h.nodes[a]), compareLiveRefs(a, b))
	})
	if len(refs) > capNodes {
		// The nearest level that does not fit shares what room is left between the kinds of its two directions.
		level := func(ref graphhistory.Ref, depth int) int { return cmp.Compare(absLive(h.nodes[ref]), depth) }
		last := absLive(h.nodes[refs[capNodes]])
		from, _ := slices.BinarySearchFunc(refs, last, level)
		to, _ := slices.BinarySearchFunc(refs, last+1, level)
		shared := graphhistory.ShareRoom(refs[from:to], capNodes-from, func(ref graphhistory.Ref) liveKind {
			kind := kindOfRef(ref)
			kind.up = h.nodes[ref] < 0
			return kind
		})
		refs, causes = append(refs[:from:from], shared...), causes|liveCutNodes
	}
	kept := make(map[graphhistory.Ref]int, len(refs))
	for _, ref := range refs {
		kept[ref] = absLive(h.nodes[ref])
	}
	edges := make([]*liveEdge, 0, len(h.links))
	for e := range h.links {
		_, holder := kept[e.holder]
		_, target := kept[e.target]
		if holder && target {
			edges = append(edges, e)
		}
	}
	slices.SortFunc(edges, func(a, b *liveEdge) int {
		return cmp.Or(
			cmp.Compare(min(kept[a.holder], kept[a.target]), min(kept[b.holder], kept[b.target])), compareLiveRefs(a.holder, b.holder), compareLiveRefs(a.target, b.target),
			strings.Compare(a.relationship, b.relationship), strings.Compare(a.label, b.label), cmp.Compare(a.sense, b.sense), bytes.Compare(a.attributes, b.attributes),
		)
	})
	if len(edges) > maxLiveEdges {
		edges, causes = edges[:maxLiveEdges], causes|liveCutEdges
	}
	depths := make(map[graphhistory.Ref]int, len(refs))
	for _, ref := range refs {
		depths[ref] = h.nodes[ref]
	}
	return liveWalked{refs: refs, depths: depths, edges: edges, causes: causes}
}

// boolLiveCompare orders true before false.
func boolLiveCompare(a, b bool) int {
	if a == b {
		return 0
	}
	if a {
		return -1
	}
	return 1
}

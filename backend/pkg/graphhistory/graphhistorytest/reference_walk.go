package graphhistorytest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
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
	// links says that the walk crosses the links that keys make, which cache holds as edges for the one read. beyond says that it tells the links to what the list leaves out,
	// and report is where the walks of the read tell them, and the holders that the cap on a reference left out.
	links    bool
	beyond   bool
	cache    *linkCache
	report   *linkReport
	capNodes int
	allow    []graphhistory.Population
	// peek is set while a sweep looks at the resources at the last level of the walk to see whether the depth cut it: what it finds there is no part of the answer, so that the links
	// it finds are not told, and nor are the holders that the cap leaves out of them.
	peek bool
}

func checkNeighbourhood(q *graphhistory.NeighbourhoodQuery) (walkSpec, error) {
	var spec walkSpec
	if err := q.Validate(); err != nil {
		return spec, err
	}
	at, _ := q.At.Micros()
	capNodes := q.MaxNodes
	if capNodes == 0 || capNodes > graphhistory.MaxNeighbourhoodNodes {
		capNodes = graphhistory.MaxNeighbourhoodNodes
	}
	return walkSpec{
		root: q.Root, at: at, up: q.Up, down: q.Down, relationships: q.Relationships, links: q.Links, beyond: q.Links && q.Beyond, cache: newLinkCache(q.Weak), report: newLinkReport(),
		capNodes: capNodes, allow: q.Allow, peek: false,
	}, nil
}

// checkScope refuses how far to walk and which relationships to follow when they break the bounds of the seam.
func checkScope(up, down int, relationships []string) error {
	return graphhistory.ValidateWalk(up, down, relationships)
}

// hood is what the sweeps of a walk found, merged: the resources with their distance from the root, and the edges between them.
type hood struct {
	nodes  map[graphhistory.Ref]int
	links  map[*edge]struct{}
	causes causeSet
	// beyond are the resources that a sweep did not reach for its depth: the depth cut the answer when one of them is not among the nodes that the sweeps
	// reached together.
	beyond []graphhistory.Ref
	// reverse is set for a reference that is broken to list edges that differ in their attributes alone in the reverse of the order of their bytes.
	reverse bool
	// firstCome is set for a reference that is broken to cut the answer in its order, without sharing the room.
	firstCome bool
}

// kindOf is the kind of a resource where a sweep shares its room, and kindAround where the answer does, whose two directions share it too.
type (
	kindOf struct {
		environment graphhistory.Environment
		typ         string
	}
	kindAround struct {
		kindOf
		up bool
	}
)

func kindOfRef(ref graphhistory.Ref) kindOf {
	return kindOf{environment: ref.Environment, typ: ref.Type}
}

func (r *Reference) sharedSteps(steps []step, room int) []step {
	if r.is(mutNeighbourhoodCutInOrder) {
		return steps[:room]
	}
	return graphhistory.ShareRoom(steps, room, func(taken step) kindOf { return kindOfRef(taken.far) })
}

func (r *Reference) sharedRefs(refs []graphhistory.Ref, room int) []graphhistory.Ref {
	if r.is(mutNeighbourhoodCutInOrder) {
		return refs[:room]
	}
	return graphhistory.ShareRoom(refs, room, kindOfRef)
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
	found := &hood{nodes: map[graphhistory.Ref]int{spec.root: 0}, links: make(map[*edge]struct{}), causes: 0, beyond: nil, reverse: r.is(mutEdgeAttributesUnordered), firstCome: r.is(mutNeighbourhoodCutInOrder)}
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
	found.causes |= spec.report.cause(r)
	return found
}

func (r *Reference) sweepLocked(spec *walkSpec, s *sweep, found *hood) {
	for round := 0; len(s.front) > 0; round++ {
		chosen := make([]step, 0, len(s.front))
		spec.peek = round >= s.depth
		for _, here := range s.front {
			steps := r.stepsLocked(spec, here, s.sign)
			if len(steps) > spec.capNodes {
				steps, found.causes = r.sharedSteps(steps, spec.capNodes), found.causes|causeFanOut
			}
			chosen = append(chosen, steps...)
		}
		spec.peek = false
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
			fresh, found.causes, cut = r.sharedRefs(fresh, room), found.causes|causeNodes, true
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

// reading is one way that a relationship reads: from one end of an edge to the other.
type reading struct{ from, to graphhistory.Ref }

// readingsOf returns the ways that an edge reads: from its holder to its target when its sense is forward, from its target to its holder when it is inverse,
// and both ways when it is symmetric. A reference that is broken to follow the direction an edge is stored in reads every edge from its holder, and one that
// is broken to take a symmetric edge for a forward one reads it so.
func (r *Reference) readingsOf(e *edge) []reading {
	forward, backward := reading{from: e.holder, to: e.target}, reading{from: e.target, to: e.holder}
	sense := r.readingSense(e.sense)
	if sense == graphhistory.SenseInverse {
		return []reading{backward}
	}
	if sense == graphhistory.SenseSymmetric && e.holder != e.target {
		return []reading{forward, backward}
	}
	return []reading{forward}
}

func (r *Reference) readingSense(sense graphhistory.Sense) graphhistory.Sense {
	if r.is(mutNeighbourhoodStoredDirection) || sense == graphhistory.SenseSymmetric && r.is(mutSenseSymmetricIsForward) {
		return graphhistory.SenseForward
	}
	return sense
}

// stepsLocked returns the relationships that a sweep follows from a resource, in the order of the resource at the far end, and then of the
// relationship, the label and the instant the edge began. An edge is followed in the sense of its relationship: down from the end it reads
// from, up from the end it reads to, and a relationship that reads both ways from either of its ends in either direction.
func (r *Reference) stepsLocked(spec *walkSpec, here graphhistory.Ref, sign int) []step {
	var steps []step
	consider := func(e *edge) {
		if !e.current(spec.at) || !r.wantedLocked(spec.relationships, e.relationship) {
			return
		}
		leaky := r.is(mutLeakNeighbourhood) || (e.via != nil && r.is(mutLeakKeyLinks))
		for _, way := range r.readingsOf(e) {
			near, far := way.from, way.to
			if sign < 0 {
				near, far = way.to, way.from
			}
			switch {
			case near != here:
			case leaky || admits(spec.allow, far):
				steps = append(steps, step{far: far, edge: e})
			default:
				r.noteBeyondLocked(spec, e, near, far)
			}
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
	if spec.links {
		scope := linkScope{at: spec.at, allow: spec.allow, relationships: spec.relationships, report: spec.report, beyond: spec.beyond, sign: sign}
		if spec.peek {
			scope.report = nil
		}
		for _, e := range r.keyLinksLocked(spec.cache, &scope, here) {
			consider(e)
		}
	}
	slices.SortFunc(steps, compareSteps)
	return steps
}

// attributeOrder reverses the final tie only for the ordering mutation.
func attributeOrder(a, b *edge, reverse bool) int {
	order := bytes.Compare(a.attributes, b.attributes)
	if reverse {
		return -order
	}
	return order
}

func compareSteps(a, b step) int {
	if order := compareRefs(a.far, b.far); order != 0 {
		return order
	}
	return cmp.Or(
		strings.Compare(a.edge.relationship, b.edge.relationship), strings.Compare(a.edge.label, b.edge.label),
		cmp.Compare(a.edge.from, b.edge.from), cmp.Compare(a.edge.sense, b.edge.sense), compareRefs(a.edge.holder, b.edge.holder),
		bytes.Compare(a.edge.attributes, b.edge.attributes), cmp.Compare(a.edge.to, b.edge.to),
	)
}

// Partition each index by sense so that a bounded walk can seek past the opposite direction.
func compareOutgoing(a, b *edge) int {
	if a.sense != b.sense {
		return cmp.Compare(a.sense, b.sense)
	}
	return compareSteps(step{far: a.target, edge: a}, step{far: b.target, edge: b})
}

func compareIncoming(a, b *edge) int {
	if a.sense != b.sense {
		return cmp.Compare(a.sense, b.sense)
	}
	return compareSteps(step{far: a.holder, edge: a}, step{far: b.holder, edge: b})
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
		cut |= causeNodes
		if h.firstCome {
			refs = refs[:capNodes]
		} else {
			// The nearest level that does not fit shares what room is left.
			last := abs(h.nodes[refs[capNodes]])
			from, _ := slices.BinarySearchFunc(refs, last, func(ref graphhistory.Ref, level int) int { return cmp.Compare(abs(h.nodes[ref]), level) })
			to, _ := slices.BinarySearchFunc(refs, last+1, func(ref graphhistory.Ref, level int) int { return cmp.Compare(abs(h.nodes[ref]), level) })
			shared := graphhistory.ShareRoom(refs[from:to], capNodes-from, func(ref graphhistory.Ref) kindAround { return kindAround{kindOf: kindOfRef(ref), up: h.nodes[ref] < 0} })
			refs = append(refs[:from:from], shared...)
		}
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
			cmp.Compare(a.from, b.from), cmp.Compare(a.sense, b.sense), attributeOrder(a, b, h.reverse), cmp.Compare(a.to, b.to),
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
		Nodes: []graphhistory.Node{}, Links: []graphhistory.Link{}, Coverage: coverage, Truncation: graphhistory.Cut(), LinkCuts: nil, Settled: settled,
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
	return r.neighbourhoodLocked(&spec, environment.start, settled, query.Attributes), nil
}

// linkStartLocked is where the history starts for a read that crosses the links that keys make, and whether its instant lies before it. A link may join a resource to one
// of any environment that the list holds, and a key that expired with the history of one of them makes no link, so the read depends on the start of each of those
// environments and not on the one of its root alone: its answer holds no link that the history of another environment lost, and says that it reaches before the start of
// that history. A read that crosses none depends on its root's. A reference that is broken to go by the environment of the root alone says nothing of the others, and
// one that is broken to go by every environment that the history holds tells the start of those that the list leaves out.
func (r *Reference) linkStartLocked(links bool, allow []graphhistory.Population, start, at int64) (int64, bool) {
	switch {
	case !links || r.is(mutLinksStartOfRootOnly):
		return start, false
	case r.is(mutLinksStartOfEveryEnvironment):
		start = max(start, r.startOfLocked(r.everythingLocked()))
	default:
		start = max(start, r.startOfLocked(allow))
	}
	return start, at != 0 && at < start
}

// neighbourhoodLocked reads the neighbourhood of a root that the caller may read.
func (r *Reference) neighbourhoodLocked(spec *walkSpec, start int64, settled graphhistory.Instant, names []string) graphhistory.NeighbourhoodResult {
	found := r.walkLocked(spec)
	refs, links, cut := found.finish(spec.root, spec.capNodes)
	judging := judged{first: spec.at, after: r.past(spec.at), named: true, now: spec.at == 0}
	start, reached := r.linkStartLocked(spec.links, spec.allow, start, spec.at)
	root := r.rootLocked(spec)
	if root == nil {
		depends := []graphhistory.Population{r.dependsLocked(spec.allow, spec.root)}
		return emptyNeighbourhood(settled, r.coverageLocked(spec.allow, depends, judging, start, reached))
	}
	nodes := make([]graphhistory.Node, 0, len(refs))
	depends := make([]graphhistory.Population, 0, len(refs))
	for _, ref := range refs {
		node := r.nodeLocked(spec, ref, found.nodes[ref], root, names)
		nodes = append(nodes, node)
		depends = append(depends, r.dependsLocked(spec.allow, ref))
	}
	seamLinks := make([]graphhistory.Link, len(links))
	for i, e := range links {
		seamLinks[i] = r.linkOf(e)
	}
	beyondCut := spec.report.attachBeyond(nodes)
	causes := (found.causes | cut | beyondCut).truncation()
	if r.is(mutNeighbourhoodNoCauses) {
		causes = graphhistory.Cut()
	}
	coverage := r.coverageLocked(spec.allow, depends, judging, start, reached)
	coverage.Dangling = r.danglingLocked(spec, refs)
	return graphhistory.NeighbourhoodResult{
		Nodes: nodes, Links: seamLinks, Coverage: coverage, Truncation: causes, LinkCuts: spec.report.linkCuts(r), Settled: settled,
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
func (r *Reference) nodeLocked(spec *walkSpec, ref graphhistory.Ref, depth int, root *rootedState, names []string) graphhistory.Node {
	res := r.graph.resources[ref]
	var then *version
	switch {
	case ref == spec.root:
		then = root.then
	case res != nil:
		then = res.at(spec.at)
	}
	node := graphhistory.Node{Ref: ref, Depth: depth, State: standing(res, then), Incarnation: "", Unresolved: then == nil, Attributes: nil, Beyond: nil}
	if then != nil {
		node.Incarnation = then.incarnation
	}
	if r.is(mutNeighbourhoodAlwaysLive) {
		node.State, node.Unresolved = graphhistory.NodeLive, false
	}
	if r.is(mutNeighbourhoodLatestFacts) {
		then = r.stateAtLocked(ref, 0)
	}
	node.Attributes = r.project(then, names)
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

// slimLink is the link of a change, diff or feed. These reads never copy edge facts.
func slimLink(e *edge) graphhistory.Link {
	return graphhistory.Link{
		Source: e.holder, Target: e.target, Relationship: e.relationship, Sense: e.sense, Label: e.label, Attributes: nil, From: instant(e.from), To: instant(e.to),
		Via: e.via, Conflict: e.conflict,
	}
}

func (r *Reference) linkOf(e *edge) graphhistory.Link {
	link := slimLink(e)
	if !r.is(mutEdgeAttributesDropped) {
		link.Attributes = slices.Clone(e.attributes)
	}
	if r.is(mutEdgeAttributesInvented) && len(link.Attributes) == 0 {
		link.Attributes = json.RawMessage(`{}`)
	}
	return link
}

package graphhistorytest

import (
	"context"
	"maps"
	"slices"
	"sort"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The roots of a batch share their scan and coverage, not visited sets or result limits.
type walkRead struct {
	allow   []graphhistory.Population
	at      int64
	scan    countScan
	depends map[graphhistory.Population]bool
}

func (r *Reference) newWalkRead(allow []graphhistory.Population, at int64, unbounded mutation) walkRead {
	return walkRead{allow: allow, at: at, scan: r.scan(unbounded), depends: make(map[graphhistory.Population]bool)}
}

func (r *Reference) walkCoverageLocked(read *walkRead) graphhistory.Coverage {
	depends := slices.Collect(maps.Keys(read.depends))
	if r.is(mutWalkAllCoverage) {
		depends = read.allow
	}
	return r.countedCoverageLocked(read.allow, depends, read.at)
}

func (r *Reference) countedRootLocked(read *walkRead, root graphhistory.Ref) bool {
	if !admits(read.allow, root) && !r.is(mutLeakLinkedRoot) {
		return false
	}
	if r.stateAtLocked(root, read.at) == nil || read.at != 0 && read.at < r.graph.environments[root.Environment].start {
		return false
	}
	if !r.is(mutWalkSkipsRootCoverage) {
		read.depends[r.dependsLocked(read.allow, root)] = true
	}
	if r.is(mutWalkIncidentCoverage) && r.graph.out[root] != nil {
		for _, edge := range r.graph.out[root].all {
			if admits(read.allow, edge.target) {
				read.depends[r.dependsLocked(read.allow, edge.target)] = true
			}
		}
	}
	return true
}

// Each incident index has one run per sense, each in step order. Seek past entire runs
// in the opposite direction; scanning them and only charging the wanted steps is unbounded.
const (
	indexSides  = 2
	indexSenses = 3
)

type incident struct {
	runs [indexSides * indexSenses][]*edge
	n    int
	here graphhistory.Ref
	// links are the links that keys make from here in the direction of the sweep that are not taken yet, in the order of the walk.
	links []step
}

func (r *Reference) incidentLocked(here graphhistory.Ref, depth int) incident {
	var it incident
	it.here = here
	if set := r.graph.out[here]; set != nil {
		r.addRuns(&it, set.all, depth)
	}
	r.addRuns(&it, r.graph.in[here], -depth)
	return it
}

func (r *Reference) addRuns(it *incident, edges []*edge, direction int) {
	for len(edges) > 0 {
		sense := edges[0].sense
		end := sort.Search(len(edges), func(i int) bool { return edges[i].sense != sense })
		read := r.readingSense(sense)
		if read == graphhistory.SenseSymmetric || (read == graphhistory.SenseForward) == (direction > 0) || r.is(mutTallyTurns) && abs(direction) > 1 {
			it.runs[it.n] = edges[:end]
			it.n++
		}
		edges = edges[end:]
	}
}

// Merge only the runs a sweep follows. The head of a run is the next candidate,
// not necessarily a current edge, a requested kind or a new neighbour.
func (it *incident) next() (step, bool) {
	var first step
	for i := range it.n {
		e := it.runs[i][0]
		next := step{far: e.target, edge: e}
		if e.target == it.here {
			next.far = e.holder
		}
		if first.edge == nil || compareSteps(next, first) < 0 {
			first = next
		}
	}
	if len(it.links) > 0 && (first.edge == nil || compareLinkToEdge(it.links[0], first) < 0) {
		first, it.links = it.links[0], it.links[1:]
		return first, true
	}
	if first.edge == nil {
		return first, false
	}
	// The same symmetric self-loop heads both indexes.
	for i := it.n - 1; i >= 0; i-- {
		if it.runs[i][0] == first.edge {
			it.runs[i] = it.runs[i][1:]
			if len(it.runs[i]) == 0 {
				it.n--
				it.runs[i] = it.runs[it.n]
			}
		}
	}
	return first, true
}

// A counted walk follows a breadth-first frontier in each direction. The sign of the first visit
// marks a resource in seen; zero marks one reached in both directions, expanded once in each.
type countedWalk struct {
	spec  walkSpec
	kinds []string
	bound int
	read  *walkRead
	seen  map[graphhistory.Ref]int
	n     int
	visit func(step, int, bool)
	// links, for a walk that crosses the links that keys make, returns those from a resource in one direction, in the order of the walk.
	links func(here graphhistory.Ref, sign int) []step
}

func (read *walkRead) walk(root graphhistory.Ref, up, down int, relationships, kinds []string) countedWalk {
	var walk countedWalk
	walk.spec.root, walk.spec.allow, walk.spec.at = root, read.allow, read.at
	walk.spec.up, walk.spec.down, walk.spec.relationships = up, down, relationships
	walk.read, walk.kinds, walk.bound = read, kinds, graphhistory.MaxCount
	return walk
}

type countFront struct {
	sign, depth int
	refs        []graphhistory.Ref
}

func (r *Reference) walkCountedLocked(ctx context.Context, walk *countedWalk) (graphhistory.Count, error) {
	if walk.read.scan.left == 0 {
		return graphhistory.Count{N: 0, AtLeast: true}, nil
	}
	root := []graphhistory.Ref{walk.spec.root}
	down := countFront{sign: 1, depth: walk.spec.down, refs: root}
	up := countFront{sign: -1, depth: walk.spec.up, refs: root}
	fronts := [...]*countFront{&down, &up}
	if r.is(mutTallyUpWins) {
		slices.Reverse(fronts[:])
	}
	walk.seen = make(map[graphhistory.Ref]int)
	for level := 1; level <= max(up.depth, down.depth); level++ {
		for _, front := range fronts {
			if level <= front.depth {
				if err := r.countLevelLocked(ctx, walk, front, level); err != nil {
					return graphhistory.Count{}, err
				}
				if walk.n > walk.bound || walk.read.scan.cut {
					return graphhistory.Count{N: min(walk.n, walk.bound), AtLeast: true}, nil
				}
			}
		}
	}
	return graphhistory.Count{N: walk.n, AtLeast: false}, nil
}

func (r *Reference) countLevelLocked(ctx context.Context, walk *countedWalk, front *countFront, level int) error {
	next := countFront{sign: front.sign, depth: front.depth, refs: nil}
	for _, here := range front.refs {
		edges := r.incidentLocked(here, front.sign*level)
		if walk.links != nil {
			edges.links = walk.links(here, front.sign)
		}
		for taken, ok := edges.next(); ok; taken, ok = edges.next() {
			if err := ctx.Err(); err != nil {
				return err
			}
			if r.countStepLocked(walk, taken, front.sign*level) && level < front.depth {
				if err := r.queueNextLocked(ctx, walk, &next, level+1, taken.far); err != nil {
					return err
				}
			}
			if walk.n > walk.bound || walk.read.scan.cut {
				return nil
			}
		}
	}
	front.refs = next.refs
	return nil
}

func (r *Reference) queueNextLocked(ctx context.Context, walk *countedWalk, next *countFront, level int, far graphhistory.Ref) error {
	next.refs = append(next.refs, far)
	if r.is(mutTallyEarlyFrontier) {
		return r.countLevelLocked(ctx, walk, next, level)
	}
	return nil
}

// A link that keys made is a step only while it holds: the history keeps no closed intervals of links.
func (r *Reference) countStepLocked(walk *countedWalk, taken step, depth int) bool {
	if !admits(walk.spec.allow, taken.far) {
		return false
	}
	free := taken.edge.join != "" && r.is(mutLinkedFreeLinks)
	if !free && !r.chargeStep(walk, taken) || !taken.edge.current(walk.spec.at) || !r.wantedLocked(walk.spec.relationships, taken.edge.relationship) {
		return false
	}
	far := taken.far
	if far == walk.spec.root || len(walk.kinds) != 0 && !slices.Contains(walk.kinds, far.Type) {
		return false
	}
	if r.is(mutWalkSkipsUnresolved) && r.stateAtLocked(far, walk.spec.at) == nil {
		return false
	}
	sign := depth / abs(depth)
	prior, known := walk.seen[far]
	if !known || r.is(mutTallyCountsPaths) {
		walk.n++
		if walk.n > walk.bound {
			return false
		}
		if !r.is(mutWalkSkipsFarCoverage) {
			walk.read.depends[r.dependsLocked(walk.spec.allow, far)] = true
		}
	}
	walk.visit(taken, depth, !known || r.is(mutTallyCountsPaths))
	if known && prior != -sign {
		return false
	}
	walk.seen[far] = prior + sign
	return true
}

func (r *Reference) chargeStep(walk *countedWalk, taken step) bool {
	switch {
	case r.is(mutWalkFreeClosed) && !taken.edge.current(walk.spec.at):
		return false
	case r.is(mutWalkFreeFiltered) && len(walk.kinds) > 0 && !slices.Contains(walk.kinds, taken.far.Type):
		return false
	case r.is(mutWalkForgetsPage) && walk.read.scan.left%fanoutPage == 0:
		clear(walk.seen)
	}
	return walk.read.scan.take()
}

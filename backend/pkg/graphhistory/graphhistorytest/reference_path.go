package graphhistorytest

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// emptyPath is the answer for a path that was not found: no node, no link, and what the history says of the populations it depends on.
func emptyPath(settled graphhistory.Instant, coverage graphhistory.Coverage, causes causeSet) graphhistory.PathResult {
	return graphhistory.PathResult{Found: false, Nodes: []graphhistory.Node{}, Links: []graphhistory.Link{}, Coverage: coverage, Truncation: causes.truncation(), Settled: settled}
}

// reach is how a resource was reached by a search for a path: the resource before it on the path, and the relationship between them.
type reach struct {
	from graphhistory.Ref
	via  *edge
}

// pathSearch is a search of the relationships that lead from one resource, level by level.
type pathSearch struct {
	spec    *walkSpec
	either  bool
	maxHops int
	reached map[graphhistory.Ref]reach
	causes  causeSet
}

func (r *Reference) Path(ctx context.Context, query graphhistory.PathQuery) (graphhistory.PathResult, error) {
	if err := query.Validate(); err != nil {
		return emptyPath("", emptyCoverage(0, false), 0), err
	}
	at, _ := query.At.Micros()
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyPath("", emptyCoverage(0, false), 0), err
	}
	for _, end := range [...]graphhistory.Ref{query.From, query.To} {
		known := r.graph.resources[end]
		if known == nil || len(known.versions) == 0 || (!r.is(mutLeakPath) && !admits(allow, end)) {
			return emptyPath("", emptyCoverage(0, false), 0), graphhistory.ErrNotFound
		}
	}
	if r.is(mutPathIgnoresInstant) {
		at = 0
	}
	start := r.graph.environments[query.From.Environment].start
	if at != 0 && at < start {
		return emptyPath(settled, emptyCoverage(start, true), 0), nil
	}
	spec := &walkSpec{
		root: query.From, at: at, up: 0, down: 0, relationships: query.Relationships, links: query.Links && !r.is(mutPathIgnoresLinks), beyond: false,
		cache: newLinkCache(query.Weak), report: newLinkReport(), capNodes: graphhistory.MaxNeighbourhoodNodes, allow: allow, peek: false, window: false,
	}
	if r.is(mutPathIgnoresRelationships) {
		spec.relationships = nil
	}
	maxHops := query.MaxHops
	if maxHops == 0 {
		maxHops = graphhistory.MaxPathHops
	}
	if r.is(mutPathNoHopBound) {
		maxHops = unboundedHops
	}
	search := &pathSearch{
		spec: spec, either: query.Direction == graphhistory.PathAny || r.is(mutPathIgnoresSense), maxHops: maxHops, reached: make(map[graphhistory.Ref]reach), causes: 0,
	}
	result := r.pathLocked(search, &query, settled, start)
	result.LinkCuts = spec.report.linkCuts(r)
	return result, nil
}

// unboundedHops is the number of relationships that a reference that is broken to ignore the bound on a path lets it cross.
const unboundedHops = 1 << 10

// pathLocked searches for the shortest path, and tells it with the coverage of the populations it crosses.
func (r *Reference) pathLocked(search *pathSearch, query *graphhistory.PathQuery, settled graphhistory.Instant, start int64) graphhistory.PathResult {
	spec := search.spec
	judging := judged{first: spec.at, after: r.past(spec.at), named: true, now: spec.at == 0}
	start, reached := r.linkStartLocked(spec.links, spec.allow, start, spec.at)
	endsThen := r.stateAtLocked(query.From, spec.at) != nil && r.stateAtLocked(query.To, spec.at) != nil
	if !endsThen {
		depends := []graphhistory.Population{r.populationOfLocked(query.From), r.populationOfLocked(query.To)}
		return emptyPath(settled, r.coverageLocked(spec.allow, depends, judging, start, reached), 0)
	}
	chain, found := r.searchLocked(search, query.From, query.To)
	search.causes |= spec.report.cause(r)
	if !found {
		depends := []graphhistory.Population{r.populationOfLocked(query.From), r.populationOfLocked(query.To)}
		for ref := range search.reached {
			depends = append(depends, r.populationOfLocked(ref))
		}
		return emptyPath(settled, r.coverageLocked(spec.allow, depends, judging, start, reached), search.causes)
	}
	nodes := make([]graphhistory.Node, len(chain.nodes))
	depends := make([]graphhistory.Population, len(chain.nodes))
	for i, ref := range chain.nodes {
		nodes[i] = r.pathNodeLocked(spec.at, ref, i)
		depends[i] = r.populationOfLocked(ref)
	}
	links := make([]graphhistory.Link, len(chain.links))
	for i, e := range chain.links {
		links[i] = r.linkOf(e)
	}
	return graphhistory.PathResult{
		Found: true, Nodes: nodes, Links: links, Coverage: r.coverageLocked(spec.allow, depends, judging, start, reached),
		Truncation: search.causes.truncation(), Settled: settled,
	}
}

// stateAtLocked is the version a resource had at an instant, and nil when it had none.
func (r *Reference) stateAtLocked(ref graphhistory.Ref, at int64) *version {
	if res := r.graph.resources[ref]; res != nil {
		return res.at(at)
	}
	return nil
}

// pathNodeLocked is a resource of a path: how far along it is, what it was at the instant, and how its name stands now.
func (r *Reference) pathNodeLocked(at int64, ref graphhistory.Ref, hops int) graphhistory.Node {
	res := r.graph.resources[ref]
	var then *version
	if res != nil {
		then = res.at(at)
	}
	node := graphhistory.Node{Ref: ref, Depth: hops, State: standing(res, then), Incarnation: "", Unresolved: then == nil, Beyond: nil}
	if then != nil {
		node.Incarnation = then.incarnation
	}
	return node
}

// chain is a path: its resources, From first, and the relationships between them.
type chain struct {
	nodes []graphhistory.Ref
	links []*edge
}

// searchLocked looks for the path that crosses the fewest relationships, a level at a time, from one resource to another. The resources of a level
// are taken in order, and so are the relationships from each, so that the path it finds is always the same. A search ends at the hops it is allowed
// and at the resources it may examine.
func (r *Reference) searchLocked(search *pathSearch, from, to graphhistory.Ref) (chain, bool) {
	if from == to {
		return chain{nodes: []graphhistory.Ref{from}, links: nil}, true
	}
	if r.is(mutPathNotShortest) {
		return r.depthFirstLocked(search, to, 0, chain{nodes: []graphhistory.Ref{from}, links: nil})
	}
	search.reached[from] = reach{from: from, via: nil}
	front := []graphhistory.Ref{from}
	for hop := 1; hop <= search.maxHops && len(front) > 0; hop++ {
		next, found, capped := r.levelLocked(search, front, to)
		if found {
			return search.chainTo(to), true
		}
		if capped {
			return chain{nodes: nil, links: nil}, false
		}
		front = next
	}
	if len(front) > 0 && r.pathBeyondLocked(search, front) {
		search.causes |= causeDepth
	}
	return chain{nodes: nil, links: nil}, false
}

// levelLocked takes one level of a search: the resources that the relationships from the front reach and the search had not reached, in order, and whether
// the end of the path is one of them or the search has examined as many resources as it may.
func (r *Reference) levelLocked(search *pathSearch, front []graphhistory.Ref, to graphhistory.Ref) ([]graphhistory.Ref, bool, bool) {
	var next []graphhistory.Ref
	for _, here := range front {
		for _, taken := range r.pathStepsLocked(search, here) {
			if _, known := search.reached[taken.far]; known {
				continue
			}
			if len(search.reached) >= graphhistory.MaxPathNodes {
				search.causes |= causeNodes
				return nil, false, true
			}
			search.reached[taken.far] = reach{from: here, via: taken.edge}
			if taken.far == to {
				return nil, true, false
			}
			next = append(next, taken.far)
		}
	}
	return next, false, false
}

// pathBeyondLocked reports whether a resource of the last level that was searched has a relationship to a resource the search did not reach: a longer
// path may exist.
func (r *Reference) pathBeyondLocked(search *pathSearch, front []graphhistory.Ref) bool {
	search.spec.peek = true
	for _, here := range front {
		for _, taken := range r.pathStepsLocked(search, here) {
			if _, known := search.reached[taken.far]; !known {
				return true
			}
		}
	}
	return false
}

// pathStepsLocked returns the relationships that a search follows from a resource, in order: in the sense they read in, and when the search may go
// either way, against it too. A relationship that reads both ways is one step however the search goes. A resource with more than the walk follows says so. A
// reference that is broken to cross what the list leaves out holds the two ends of the path to the list, and follows the relationships of every resource between them.
func (r *Reference) pathStepsLocked(search *pathSearch, here graphhistory.Ref) []step {
	spec := search.spec
	if r.is(mutLeakPathThrough) {
		through := *spec
		through.allow = r.everythingLocked()
		spec = &through
	}
	steps := r.stepsLocked(spec, here, 1)
	if search.either {
		steps = append(steps, r.stepsLocked(spec, here, -1)...)
		slices.SortStableFunc(steps, func(a, b step) int { return compareRefs(a.far, b.far) })
		seen := make(map[step]struct{}, len(steps))
		steps = slices.DeleteFunc(steps, func(taken step) bool {
			_, repeated := seen[taken]
			seen[taken] = struct{}{}
			return repeated
		})
	}
	if len(steps) > search.spec.capNodes {
		steps, search.causes = steps[:search.spec.capNodes], search.causes|causeFanOut
	}
	return steps
}

// depthFirstLocked is the search of a reference that is broken to take the first path it finds, whichever is shorter: it follows each relationship as
// far as the hops allow before it tries the next.
func (r *Reference) depthFirstLocked(search *pathSearch, to graphhistory.Ref, hops int, path chain) (chain, bool) {
	here := path.nodes[len(path.nodes)-1]
	if here == to {
		return path, true
	}
	if hops == search.maxHops {
		return chain{nodes: nil, links: nil}, false
	}
	for _, taken := range r.pathStepsLocked(search, here) {
		if slices.Contains(path.nodes, taken.far) {
			continue
		}
		next := chain{nodes: append(slices.Clone(path.nodes), taken.far), links: append(slices.Clone(path.links), taken.edge)}
		if found, ok := r.depthFirstLocked(search, to, hops+1, next); ok {
			return found, true
		}
	}
	return chain{nodes: nil, links: nil}, false
}

// chainTo is the path that the search followed to a resource.
func (s *pathSearch) chainTo(end graphhistory.Ref) chain {
	var path chain
	for ref := end; ; {
		path.nodes = append(path.nodes, ref)
		came := s.reached[ref]
		if came.via == nil {
			break
		}
		path.links = append(path.links, came.via)
		ref = came.from
	}
	slices.Reverse(path.nodes)
	slices.Reverse(path.links)
	return path
}

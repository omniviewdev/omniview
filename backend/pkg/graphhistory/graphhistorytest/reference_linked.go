package graphhistorytest

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func (r *Reference) Tally(ctx context.Context, query graphhistory.TallyQuery) (graphhistory.TallyResult, error) {
	if r.is(mutTallyInvalidAttribute) {
		query.Attribute = ""
	}
	if err := query.Validate(); err != nil {
		return graphhistory.TallyResult{}, err
	}
	at, _ := query.At.Micros()
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return graphhistory.TallyResult{}, err
	}
	if r.is(mutLeakTally) {
		allow = r.everythingLocked()
	}
	if !admits(allow, query.Root) {
		return graphhistory.TallyResult{}, graphhistory.ErrNotFound
	}
	res := r.graph.resources[query.Root]
	if res == nil || len(res.versions) == 0 {
		return graphhistory.TallyResult{}, graphhistory.ErrNotFound
	}
	if r.is(mutTallyNow) {
		at = 0
	}
	result := graphhistory.TallyResult{
		Total: graphhistory.Count{N: 0, AtLeast: false}, ByRelationship: []graphhistory.RelationshipCount{}, ByAttribute: []graphhistory.AttributeCount{},
		Coverage: r.countedCoverageLocked(allow, at), Truncation: graphhistory.Cut(), Settled: settled,
	}
	if at != 0 && at < r.graph.environments[query.Root.Environment].start || res.at(at) == nil {
		return result, nil
	}
	walk := countWalk(query.Root, allow, at, query.Up, query.Down, query.Relationships, query.Kinds)
	if query.Attribute != "" || query.Up > 1 || query.Down > 1 {
		walk.bound = graphhistory.MaxTally
	}
	switch {
	case r.is(mutTallyFirstHop):
		walk.spec.up, walk.spec.down = min(query.Up, 1), min(query.Down, 1)
	case r.is(mutTallyNodeLimit):
		walk.bound = graphhistory.MaxNeighbourhoodNodes
	case r.is(mutTallyUnbounded):
		walk.bound = graphhistory.MaxCount
	case r.is(mutTallyAllKinds):
		walk.kinds = nil
	}
	if err = r.groupTallyLocked(ctx, &walk, query.Attribute, &result); err != nil {
		return graphhistory.TallyResult{}, err
	}
	return result, nil
}

// Group on the step that first reaches each resource. A missing value has the empty key, which no JSON value has.
func (r *Reference) groupTallyLocked(ctx context.Context, walk *countedWalk, attribute string, result *graphhistory.TallyResult) error {
	relationships := make(map[graphhistory.RelationshipCount]int)
	values := make(map[string]int)
	total, err := r.walkCountedLocked(ctx, walk, func(taken step, depth int) {
		group := graphhistory.RelationshipCount{
			Relationship: taken.edge.relationship, Sense: taken.edge.sense, Direction: graphhistory.TallyDown, Kind: taken.far.Type, Count: graphhistory.Count{N: 0, AtLeast: false},
		}
		if depth < 0 {
			group.Direction = graphhistory.TallyUp
		}
		i, found := relationships[group]
		if !found {
			i = len(result.ByRelationship)
			relationships[group] = i
			result.ByRelationship = append(result.ByRelationship, group)
		}
		result.ByRelationship[i].Count.N++
		if attribute == "" {
			return
		}
		value := facts(r.stateAtLocked(taken.far, walk.spec.at))[attribute]
		if len(value) == 0 && r.is(mutTallyDropsMissing) {
			return
		}
		j, held := values[string(value)]
		if !held {
			j = len(result.ByAttribute)
			values[string(value)] = j
			result.ByAttribute = append(result.ByAttribute, graphhistory.AttributeCount{Value: value, Count: graphhistory.Count{N: 0, AtLeast: false}})
		}
		result.ByAttribute[j].Count.N++
	})
	if r.is(mutTallyEdgesExact) {
		total.AtLeast = false
	}
	result.Total = total
	if total.AtLeast {
		result.Truncation = graphhistory.Cut(graphhistory.CauseScan)
		for i := range result.ByRelationship {
			result.ByRelationship[i].Count.AtLeast = true
		}
		for i := range result.ByAttribute {
			result.ByAttribute[i].Count.AtLeast = true
		}
	}
	return err
}

func (r *Reference) readCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads
}

func (r *Reference) checkLinked(query *graphhistory.LinkedQuery) error {
	if r.is(mutLinkedNeedsNoKinds) && len(query.Kinds) == 0 ||
		r.is(mutLinkedTooManyRoots) && len(query.Roots) > graphhistory.MaxLinkedRoots ||
		r.is(mutLinkedTooManyNodes) && query.PerRoot > graphhistory.MaxLinkedPerRoot {
		return nil
	}
	return query.Validate()
}

func (r *Reference) Linked(ctx context.Context, query graphhistory.LinkedQuery) (graphhistory.LinkedResult, error) {
	if err := r.checkLinked(&query); err != nil {
		return graphhistory.LinkedResult{}, err
	}
	at, _ := query.At.Micros()
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return graphhistory.LinkedResult{}, err
	}
	if r.is(mutLinkedNow) {
		at = 0
	}
	if query.PerRoot == 0 {
		query.PerRoot = graphhistory.DefaultLinkedPerRoot
	}
	if r.is(mutLinkedIgnoresLimit) {
		query.PerRoot = graphhistory.MaxLinkedPerRoot
	}
	roots := make([]graphhistory.LinkedRoot, len(query.Roots))
	var causes causeSet
	for i, root := range query.Roots {
		if r.is(mutLinkedSeparateReads) && i != 0 {
			settled, allow, err = r.readLocked(ctx, query.Allow)
			if err != nil {
				return graphhistory.LinkedResult{}, err
			}
		}
		roots[i], err = r.linkedRootLocked(ctx, &query, allow, root, at)
		if err != nil {
			return graphhistory.LinkedResult{}, err
		}
		if roots[i].Count.N > len(roots[i].Nodes) {
			causes |= causeNodes
		}
		if roots[i].Count.AtLeast {
			causes |= causeScan
		}
	}
	return graphhistory.LinkedResult{Roots: roots, Coverage: r.countedCoverageLocked(allow, at), Truncation: causes.truncation(), Settled: settled}, nil
}

func (r *Reference) linkedRootLocked(ctx context.Context, q *graphhistory.LinkedQuery, allow []graphhistory.Population, root graphhistory.Ref, at int64) (graphhistory.LinkedRoot, error) {
	answer := graphhistory.LinkedRoot{Found: false, Nodes: []graphhistory.Node{}, Links: []graphhistory.Link{}, Count: graphhistory.Count{N: 0, AtLeast: false}}
	if !admits(allow, root) && !r.is(mutLeakLinkedRoot) {
		return answer, nil
	}
	if r.stateAtLocked(root, at) == nil || at != 0 && at < r.graph.environments[root.Environment].start {
		return answer, nil
	}
	answer.Found = true
	walk := countWalk(root, allow, at, 1, 1, q.Relationships, q.Kinds)
	if r.is(mutLeakLinkedFar) {
		walk.spec.allow = r.everythingLocked()
	}
	if r.is(mutLinkedAllKinds) {
		walk.kinds = nil
	}
	count, err := r.walkCountedLocked(ctx, &walk, func(taken step, depth int) {
		if len(answer.Nodes) < q.PerRoot {
			node := r.nodeLocked(&walk.spec, taken.far, depth, nil, q.Attributes)
			answer.Nodes = append(answer.Nodes, node)
			answer.Links = append(answer.Links, linkOf(taken.edge))
		}
	})
	answer.Count = count
	if r.is(mutLinkedEdgesExact) {
		answer.Count.AtLeast = false
	}
	if r.is(mutLinkedCountsListed) {
		answer.Count.N = len(answer.Nodes)
	}
	return answer, err
}

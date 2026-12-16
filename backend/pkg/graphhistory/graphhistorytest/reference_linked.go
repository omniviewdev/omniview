package graphhistorytest

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func (r *Reference) Tally(ctx context.Context, query graphhistory.TallyQuery) (graphhistory.TallyResult, error) {
	if r.is(mutTallyInvalidAttribute) {
		query.Attribute = ""
	}
	if r.is(mutTallyTooManyKinds) && len(query.Kinds) > graphhistory.MaxKindFilters {
		query.Kinds = nil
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
	if r.is(mutTallyNow) {
		at = 0
	}
	read := r.newWalkRead(allow, at, mutTallyUnboundedScan)
	var result graphhistory.TallyResult
	if !r.countedRootLocked(&read, query.Root) {
		if r.is(mutTallyEmptyRoot) && r.graph.resources[query.Root] != nil {
			return result, nil
		}
		return graphhistory.TallyResult{}, graphhistory.ErrNotFound
	}
	walk := r.tallyWalk(&read, &query)
	result.Settled, result.Truncation = settled, graphhistory.Cut()
	result.ByRelationship, result.ByAttribute = []graphhistory.RelationshipCount{}, []graphhistory.AttributeCount{}
	if err = r.groupTallyLocked(ctx, &walk, query.Attribute, &result); err != nil {
		return graphhistory.TallyResult{}, err
	}
	result.Coverage = r.walkCoverageLocked(&read)
	return result, nil
}

func (r *Reference) tallyWalk(read *walkRead, query *graphhistory.TallyQuery) countedWalk {
	walk := read.walk(query.Root, query.Up, query.Down, query.Relationships, query.Kinds)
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
	return walk
}

// A missing value has the empty key, which no JSON value has. In particular null has four bytes.
func (r *Reference) tallyFact(v *version, attribute string) json.RawMessage {
	value := facts(v)[attribute]
	if r.is(mutTallyNullMissing) && string(value) == "null" {
		return nil
	}
	if r.is(mutTallyCompactsFact) && len(value) > 0 {
		compact, err := json.Marshal(value)
		if err != nil {
			panic(err)
		}
		return compact
	}
	if r.is(mutTallyReencodes) && len(value) > 0 {
		var decoded any
		if err := json.Unmarshal(value, &decoded); err != nil {
			panic(err)
		}
		encoded, err := json.Marshal(decoded)
		if err != nil {
			panic(err)
		}
		return encoded
	}
	return value
}

// Group on the step that first reaches each resource. Append a group when first encountered, not in map order.
func (r *Reference) groupTallyLocked(ctx context.Context, walk *countedWalk, attribute string, result *graphhistory.TallyResult) error {
	relationships := make(map[graphhistory.RelationshipCount]int)
	values := make(map[string]int)
	walk.visit = func(taken step, depth int, first bool) {
		if !first {
			return
		}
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
		value := r.tallyFact(r.stateAtLocked(taken.far, walk.spec.at), attribute)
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
	}
	total, err := r.walkCountedLocked(ctx, walk)
	if err != nil {
		return err
	}
	r.finishTally(result, total, walk.bound)
	return nil
}

func (r *Reference) finishTally(result *graphhistory.TallyResult, total graphhistory.Count, bound int) {
	switch {
	case r.is(mutTallyEdgesExact):
		total.AtLeast = false
	case r.is(mutTallyEarly):
		total.AtLeast = total.N >= bound
	case r.is(mutTallyRelationshipOrder):
		slices.Reverse(result.ByRelationship)
	case r.is(mutTallyAttributeOrder):
		slices.Reverse(result.ByAttribute)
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
	read := r.newWalkRead(allow, at, mutLinkedUnboundedScan)
	roots := make([]graphhistory.LinkedRoot, len(query.Roots))
	var causes causeSet
	for i, root := range query.Roots {
		if r.is(mutLinkedSeparateReads) && i != 0 {
			settled, read.allow, err = r.readLocked(ctx, query.Allow)
			if err != nil {
				return graphhistory.LinkedResult{}, err
			}
		}
		roots[i], err = r.linkedRootLocked(ctx, &query, &read, root)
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
	return graphhistory.LinkedResult{Roots: roots, Coverage: r.walkCoverageLocked(&read), Truncation: causes.truncation(), Settled: settled}, nil
}

func (r *Reference) linkedRootLocked(ctx context.Context, q *graphhistory.LinkedQuery, read *walkRead, root graphhistory.Ref) (graphhistory.LinkedRoot, error) {
	answer := graphhistory.LinkedRoot{Found: false, Nodes: []graphhistory.Node{}, Links: []graphhistory.Link{}, Count: graphhistory.Count{N: 0, AtLeast: false}}
	if !r.countedRootLocked(read, root) {
		answer.Found = r.is(mutLinkedNoState) && r.graph.resources[root] != nil
		return answer, nil
	}
	answer.Found = true
	if r.is(mutLinkedSplitSnapshot) {
		// Model a concurrent removal that a second snapshot sees after the first found the root.
		gone := remove(root.Scope, root.Name)
		r.graph.remove(populationOfRef(root), &gone, r.tickLocked())
	}
	walk := read.walk(root, 1, 1, q.Relationships, q.Kinds)
	switch {
	case r.is(mutLeakLinkedFar):
		walk.spec.allow = r.everythingLocked()
	case r.is(mutLinkedAllKinds):
		walk.kinds = nil
	case r.is(mutLinkedPerRootScan):
		read.scan = r.scan(mutLinkedUnboundedScan)
	}
	walk.visit = func(taken step, depth int, first bool) {
		if first && len(answer.Nodes) < q.PerRoot {
			node := r.nodeLocked(&walk.spec, taken.far, depth, nil, q.Attributes)
			answer.Nodes = append(answer.Nodes, node)
			answer.Links = append(answer.Links, r.linkOf(taken.edge))
		} else if !first && r.is(mutLinkedExtraLink) {
			answer.Links = append(answer.Links, r.linkOf(taken.edge))
		}
	}
	count, err := r.walkCountedLocked(ctx, &walk)
	answer.Count = count
	switch {
	case r.is(mutLinkedEdgesExact):
		answer.Count.AtLeast = false
	case r.is(mutLinkedEarly):
		answer.Count.AtLeast = count.N >= walk.bound
	case r.is(mutLinkedCountsListed):
		answer.Count.N = len(answer.Nodes)
	}
	return answer, err
}

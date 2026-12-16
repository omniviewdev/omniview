package graphhistorytest

import (
	"bytes"
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func emptyDiff(settled graphhistory.Instant, coverage graphhistory.Coverage) graphhistory.DiffResult {
	return graphhistory.DiffResult{
		Nodes: []graphhistory.NodeChange{}, Links: []graphhistory.LinkChange{}, Keys: []graphhistory.KeyChange{}, Coverage: coverage,
		Truncation: graphhistory.Cut(), Settled: settled,
	}
}

func (r *Reference) Diff(ctx context.Context, query graphhistory.DiffQuery) (graphhistory.DiffResult, error) {
	if err := query.Validate(); err != nil {
		return emptyDiff("", emptyCoverage(0, false)), err
	}
	from, _ := query.From.Micros()
	to, _ := query.To.Micros()
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyDiff("", emptyCoverage(0, false)), err
	}
	environment := r.graph.environments[query.Root.Environment]
	if environment == nil || (!r.is(mutLeakDiff) && !admits(allow, query.Root)) {
		return emptyDiff("", emptyCoverage(0, false)), graphhistory.ErrNotFound
	}
	start := environment.start
	if to != 0 && to <= start {
		return emptyDiff(settled, emptyCoverage(start, true)), nil
	}
	reached, asked := from < start, from
	if reached {
		from = start
	}
	farStart, farReached := r.linkStartLocked(query.Links, allow, start, asked)
	request := &changesRequest{
		root: query.Root, up: query.Up, down: query.Down, relationships: query.Relationships, links: query.Links, cache: newLinkCache(query.Weak), report: newLinkReport(),
		from: from, to: to, floor: environment.cut, limit: graphhistory.MaxChangeEntries, after: changeKey{at: 0, class: 0, kind: 0, tie: 0}, cursorEnd: 0,
		allow: allow, depths: nil, inclusive: false,
	}
	if r.is(mutLeakDiff) {
		request.allow = r.everythingLocked()
	}
	members, causes := r.membersLocked(request, start)
	entries := r.netLocked(request, members)
	if r.is(mutDiffReportsTransient) {
		request.from = from
		entries = r.gatherLocked(request, members)
	}
	slices.SortFunc(entries, func(a, b changeEntry) int { return a.key.compare(b.key) })
	if len(entries) > graphhistory.MaxChangeEntries {
		entries, causes = entries[:graphhistory.MaxChangeEntries], causes|causeRows
	}
	result := emptyDiff(settled, emptyCoverage(0, false))
	for i := range entries {
		switch entries[i].key.class {
		case classLink:
			result.Links = append(result.Links, entries[i].link)
		case classKey:
			result.Keys = append(result.Keys, entries[i].keyChange)
		default:
			result.Nodes = append(result.Nodes, entries[i].node)
		}
	}
	if r.is(mutDiffSwapped) {
		swapDiff(&result)
	}
	result.Truncation = causes.truncation()
	result.LinkCuts = request.report.linkCuts(r)
	depends := make([]graphhistory.Population, 0, len(members))
	for ref := range members {
		depends = append(depends, r.populationOfLocked(ref))
	}
	result.Coverage = r.coverageLocked(
		allow, depends, judged{first: r.following(from), after: r.windowEnd(to), named: true, now: false}, farStart, (reached || farReached) && !r.is(mutDiffNoBeforeStart),
	)
	return result, nil
}

// swapDiff tells every difference the other way round: what a reference that is broken to read the two instants in the wrong order answers.
func swapDiff(result *graphhistory.DiffResult) {
	flip := func(kind graphhistory.ChangeKind) graphhistory.ChangeKind {
		switch kind {
		case graphhistory.ChangeAdded:
			return graphhistory.ChangeRemoved
		case graphhistory.ChangeRemoved:
			return graphhistory.ChangeAdded
		case graphhistory.ChangeModified:
			return kind
		}
		return kind
	}
	for i := range result.Nodes {
		result.Nodes[i].Kind = flip(result.Nodes[i].Kind)
	}
	for i := range result.Links {
		result.Links[i].Kind = flip(result.Links[i].Kind)
	}
	for i := range result.Keys {
		result.Keys[i].Kind = flip(result.Keys[i].Kind)
	}
}

// netLocked returns the differences between the two instants of a request for the members of its scope: what holds at one and not at the other, and
// what holds at both in another form.
func (r *Reference) netLocked(request *changesRequest, members map[graphhistory.Ref]int) []changeEntry {
	var entries []changeEntry
	for ref := range members {
		if res := r.graph.resources[ref]; res != nil {
			entries = r.nodeDiffLocked(entries, res, request)
		}
		entries = r.linkDiffLocked(entries, ref, request, members)
		if !r.is(mutDiffNoKeys) {
			entries = r.keyDiffLocked(entries, ref, request)
		}
	}
	return entries
}

// equalVersions reports whether two versions of a resource say the same: the object they are of, their labels, their withheld keys and their attributes.
func equalVersions(a, b *version) bool {
	return a.incarnation == b.incarnation && maps.Equal(a.labels, b.labels) && slices.Equal(a.withheld, b.withheld) && bytes.Equal(a.attributes, b.attributes)
}

// nodeDiffLocked adds the difference of one resource between the two instants, if it has one.
func (r *Reference) nodeDiffLocked(entries []changeEntry, res *resource, request *changesRequest) []changeEntry {
	before, after := res.at(request.from), res.at(request.to)
	switch {
	case before == nil && after != nil:
		return append(entries, r.nodeEntryLocked(res, after.from, graphhistory.ChangeAdded, after.incarnation, request))
	case before != nil && after == nil:
		return append(entries, r.nodeEntryLocked(res, before.to, graphhistory.ChangeRemoved, before.incarnation, request))
	case before != nil && after != nil && !equalVersions(before, after):
		return append(entries, r.nodeEntryLocked(res, after.from, graphhistory.ChangeModified, after.incarnation, request))
	}
	return entries
}

// linkIdentity is what makes two relationships between the same two resources one: where it points, its relationship, its label, its sense, its attributes and, for a
// link that keys made, the rule, both values and the verdict on agreement.
type linkIdentity struct {
	target                      graphhistory.Ref
	relationship, label, origin string
	rule, value, with           string
	conflict                    bool
	sense                       graphhistory.Sense
	attributes                  string
}

func (r *Reference) identityOf(e *edge) linkIdentity {
	identity := linkIdentity{
		target: e.target, relationship: e.relationship, label: e.label, origin: "", rule: "", value: "", with: "", conflict: e.conflict, sense: e.sense, attributes: string(e.attributes),
	}
	if r.is(mutDiffIgnoresEdgeAttributes) {
		identity.attributes = ""
	}
	if e.via != nil {
		identity.origin, identity.rule, identity.value = linkOrigin, e.via.Rule, e.via.Value
		if e.via.With != nil {
			identity.with = e.via.With.Value
		}
	}
	return identity
}

// linkDiffLocked adds the differences of the relationships that a resource holds, and the links that keys made that it holds as the resource that
// refers, between two of the members: one that held at only one of the two instants.
func (r *Reference) linkDiffLocked(entries []changeEntry, ref graphhistory.Ref, request *changesRequest, members map[graphhistory.Ref]int) []changeEntry {
	var candidates []*edge
	if set := r.graph.out[ref]; set != nil {
		candidates = append(candidates, set.all...)
	}
	if request.links {
		if request.cache.window == nil {
			r.windowKeysLocked(request.cache, members)
		}
		for _, e := range r.keyLinksLocked(request.cache, nil, ref) {
			if e.holder == ref {
				candidates = append(candidates, e)
			}
		}
	}
	byIdentity := make(map[linkIdentity][]*edge)
	for _, e := range candidates {
		if _, among := members[e.target]; !among || !r.wantedLocked(request.relationships, e.relationship) {
			continue
		}
		if !r.is(mutLeakDiff) && (!admits(request.allow, e.holder) || !admits(request.allow, e.target)) {
			continue
		}
		if e.current(request.from) == e.current(request.to) {
			continue // The same interval at both instants, or absent at both.
		}
		identity := r.identityOf(e)
		byIdentity[identity] = append(byIdentity[identity], e)
	}
	for _, held := range byIdentity {
		entries = r.netLinks(entries, held, request)
	}
	return entries
}

// Redaction can leave several bare intervals with one identity. Each interval
// here is current at exactly one end. Pair oldest first and report the surplus.
func (r *Reference) netLinks(entries []changeEntry, held []*edge, request *changesRequest) []changeEntry {
	delta := 0
	for _, e := range held {
		if e.current(request.to) {
			delta++
		} else {
			delta--
		}
	}
	for _, e := range slices.Backward(held) {
		if delta == 0 {
			break
		}
		if delta > 0 && e.current(request.to) {
			entries = append(entries, r.linkEntryLocked(e, e.from, graphhistory.ChangeAdded, request))
			delta--
		} else if delta < 0 && e.current(request.from) {
			entries = append(entries, r.linkEntryLocked(e, e.to, graphhistory.ChangeRemoved, request))
			delta++
		}
	}
	return entries
}

// keyDiffLocked adds the keys that a resource carried at only one of the two instants.
func (r *Reference) keyDiffLocked(entries []changeEntry, ref graphhistory.Ref, request *changesRequest) []changeEntry {
	set := r.graph.keys[ref]
	if set == nil {
		return entries
	}
	byKey := make(map[graphhistory.Key][]*keyInterval)
	for _, held := range set.all {
		byKey[held.key] = append(byKey[held.key], held)
	}
	population := r.populationOfLocked(ref)
	for _, held := range byKey {
		before := slices.IndexFunc(held, func(k *keyInterval) bool { return k.current(request.from) })
		after := slices.IndexFunc(held, func(k *keyInterval) bool { return k.current(request.to) })
		switch {
		case before < 0 && after >= 0:
			entries = append(entries, r.keyEntryLocked(held[after], held[after].from, graphhistory.ChangeAdded, population, request))
		case before >= 0 && after < 0:
			entries = append(entries, r.keyEntryLocked(held[before], held[before].to, graphhistory.ChangeRemoved, population, request))
		}
	}
	return entries
}

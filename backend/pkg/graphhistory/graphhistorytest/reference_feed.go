package graphhistorytest

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func (r *Reference) PopulationChanges(ctx context.Context, query graphhistory.PopulationChangesQuery) (graphhistory.ChangesResult, error) {
	if err := query.Validate(); err != nil {
		return emptyChanges("", emptyCoverage(0, false)), err
	}
	from, to, _ := window(query.From, query.To)
	after, cursorEnd, err := parseChangeKey(query.Cursor)
	if err != nil {
		return emptyChanges("", emptyCoverage(0, false)), err
	}
	limit, _ := pageLimit(query.Limit, graphhistory.DefaultChangeEntries, graphhistory.MaxChangeEntries)
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyChanges("", emptyCoverage(0, false)), err
	}
	populations := slices.Clone(query.Populations)
	if r.is(mutFeedIgnoresPopulations) {
		populations = slices.Clone(allow)
	}
	for _, population := range populations {
		if r.graph.environments[population.Environment] == nil || (!r.is(mutLeakFeed) && !covered(allow, population)) {
			return emptyChanges("", emptyCoverage(0, false)), graphhistory.ErrNotFound
		}
	}
	request := &changesRequest{
		root: graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, up: 0, down: 0, relationships: nil, links: false, cache: nil,
		from: from, to: to, floor: 0, limit: limit, after: after, cursorEnd: cursorEnd, allow: allow, depths: nil, inclusive: r.is(mutFeedFromInclusive),
	}
	if err = r.fixEndLocked(request, settled); err != nil {
		return emptyChanges("", emptyCoverage(0, false)), err
	}
	if r.is(mutLeakFeed) {
		request.allow = r.everythingLocked()
	}
	entries := r.feedLocked(request, populations)
	slices.SortFunc(entries, func(a, b changeEntry) int { return a.key.compare(b.key) })
	result := r.pageLocked(request, entries, 0)
	start := r.startOfLocked(populations)
	result.Coverage = r.coverageLocked(
		allow, populations, judged{first: r.following(from), after: r.windowEnd(request.to), named: from != 0, now: false}, start, from != 0 && from < start,
	)
	result.Settled = settled
	return result, nil
}

// windowEnd is the end, exclusive, of the period that a window judges: the instant after its last instant, and the instant after the clock when it has none, which is
// the window of a read that was not given an end and fixed none.
func (r *Reference) windowEnd(to int64) int64 {
	if to == 0 {
		return r.now + 1
	}
	return r.past(to)
}

// startOfLocked is the latest start of the history of the environments of populations: the first instant from which every one of them has a history.
func (r *Reference) startOfLocked(populations []graphhistory.Population) int64 {
	var start int64
	for _, population := range populations {
		if environment := r.graph.environments[population.Environment]; environment != nil {
			start = max(start, environment.start)
		}
	}
	return start
}

// feedLocked returns the changes of the window for the resources of the populations: those of each resource, the relationships that each holds, and the keys
// that each carries.
func (r *Reference) feedLocked(request *changesRequest, populations []graphhistory.Population) []changeEntry {
	var entries []changeEntry
	for ref, res := range r.graph.resources {
		if !slices.ContainsFunc(populations, func(population graphhistory.Population) bool { return population.Covers(ref) }) {
			continue
		}
		if !r.is(mutLeakFeed) && !admits(request.allow, ref) {
			continue
		}
		local := *request
		local.floor = r.graph.environments[ref.Environment].cut
		entries = r.nodeChangesLocked(entries, res, &local)
		entries = r.keyChangesLocked(entries, ref, &local)
		if set := r.graph.out[ref]; set != nil {
			entries = r.heldChangesLocked(entries, set, &local)
		}
	}
	return entries
}

// heldChangesLocked adds the changes in the window of the relationships that one resource holds, when the caller may read both of its ends.
func (r *Reference) heldChangesLocked(entries []changeEntry, set *edgeSet, request *changesRequest) []changeEntry {
	for _, e := range set.all {
		if !r.is(mutLeakFeed) && (!admits(request.allow, e.holder) || !admits(request.allow, e.target)) {
			continue
		}
		if r.inWindow(e.from, request) {
			entries = append(entries, r.linkEntryLocked(e, e.from, graphhistory.ChangeAdded, request))
		}
		if e.to != 0 && r.inWindow(e.to, request) {
			entries = append(entries, r.linkEntryLocked(e, e.to, graphhistory.ChangeRemoved, request))
		}
	}
	return entries
}

func emptyKeyChanges(coverage graphhistory.Coverage) graphhistory.KeyChangesResult {
	return graphhistory.KeyChangesResult{Keys: []graphhistory.KeyChange{}, Next: "", Coverage: coverage, Truncation: graphhistory.Cut(), Settled: ""}
}

func (r *Reference) KeyChanges(ctx context.Context, query graphhistory.KeyChangesQuery) (graphhistory.KeyChangesResult, error) {
	if err := query.Validate(); err != nil {
		return emptyKeyChanges(emptyCoverage(0, false)), err
	}
	from, to, _ := window(query.From, query.To)
	after, cursorEnd, err := parseChangeKey(query.Cursor)
	if err != nil {
		return emptyKeyChanges(emptyCoverage(0, false)), err
	}
	limit, _ := pageLimit(query.Limit, graphhistory.DefaultChangeEntries, graphhistory.MaxChangeEntries)
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyKeyChanges(emptyCoverage(0, false)), err
	}
	request := &changesRequest{
		root: graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, up: 0, down: 0, relationships: nil, links: false, cache: nil,
		from: from, to: to, floor: 0, limit: limit, after: after, cursorEnd: cursorEnd, allow: allow, depths: nil, inclusive: false,
	}
	if err = r.fixEndLocked(request, settled); err != nil {
		return emptyKeyChanges(emptyCoverage(0, false)), err
	}
	entries := r.keyFeedLocked(request)
	slices.SortFunc(entries, func(a, b changeEntry) int { return a.key.compare(b.key) })
	keys, next, causes := r.pageKeysLocked(request, query.Kinds, entries)
	depends := r.populationsOfLocked(allow)
	if r.is(mutKeyFeedDependsOnReturnedKeys) {
		depends = depends[:0]
		for i := range keys {
			depends = append(depends, r.populationOfLocked(keys[i].Ref))
		}
	}
	start := r.startOfLocked(depends)
	coverage := r.coverageLocked(
		allow, depends, judged{first: r.following(from), after: r.windowEnd(request.to), named: from != 0, now: false}, start, from != 0 && from < start,
	)
	return graphhistory.KeyChangesResult{Keys: keys, Next: next, Coverage: coverage, Truncation: causes.truncation(), Settled: settled}, nil
}

// populationsOfLocked returns the populations that a read of everything a list holds depends on, once each: every population that was recorded and that the list
// holds, and, for a type that was recorded for every scope when the list holds some of its scopes only, those scopes, whose observation is that of the whole. A
// population that the list does not hold is none of them, whichever environment it is of: where its history starts is no concern of the read. See
// [Reference.listedPopulationsLocked] for the references that are broken to depend on others.
func (r *Reference) populationsOfLocked(allow []graphhistory.Population) []graphhistory.Population {
	var depends []graphhistory.Population
	for id := range r.graph.populations {
		depends = append(depends, r.listedPopulationsLocked(allow, "", id)...)
	}
	slices.SortFunc(depends, comparePopulations)
	return slices.Compact(depends)
}

// keyFeedLocked returns the keys that began or ended in the window, of every kind, of the resources the caller may read.
func (r *Reference) keyFeedLocked(request *changesRequest) []changeEntry {
	var entries []changeEntry
	for holder, set := range r.graph.keys {
		if !r.is(mutLeakKeyFeed) && !admits(request.allow, holder) {
			continue
		}
		local := *request
		local.floor = r.graph.environments[holder.Environment].cut
		population := r.populationOfLocked(holder)
		for _, held := range set.all {
			if r.inWindow(held.from, &local) {
				entries = append(entries, r.keyEntryLocked(held, held.from, graphhistory.ChangeAdded, population, request))
			}
			if held.to != 0 && r.inWindow(held.to, &local) && !r.is(mutKeyFeedMissesRemovals) {
				entries = append(entries, r.keyEntryLocked(held, held.to, graphhistory.ChangeRemoved, population, request))
			}
		}
	}
	return entries
}

// referenceKeyScan is how many of the changes of keys that a window holds a page of the feed of keys looks at, whatever kinds the read names: the most work
// of a page, which the history does not go beyond to find the keys of a kind that few resources carry.
const referenceKeyScan = 64

// pageKeysLocked cuts the page that follows the cursor from the changes of keys of the window, which are in order and of every kind, and keeps those of the kinds
// that the read names. It looks at no more than referenceKeyScan of them: a page that has done so before it is full is short, or empty, names the cause of scan, and
// has a cursor that goes on after the last change it looked at. A reference that is broken to name no cause for it names none, and one that is broken to end the list
// there gives no cursor.
func (r *Reference) pageKeysLocked(request *changesRequest, kinds []string, entries []changeEntry) ([]graphhistory.KeyChange, string, causeSet) {
	if request.after.at > 0 {
		position, _ := slices.BinarySearchFunc(entries, request.after, func(e changeEntry, key changeKey) int {
			if byOrder := e.key.compare(key); byOrder != 0 {
				return byOrder
			}
			return -1
		})
		entries = entries[position:]
	}
	keys := make([]graphhistory.KeyChange, 0, min(request.limit, len(entries)))
	for i := range entries {
		if i == referenceKeyScan {
			return keys, r.keyCursor(request, entries[i-1].key, mutKeyFeedScanEndsTheList), r.scanCause()
		}
		if len(kinds) > 0 && !slices.Contains(kinds, entries[i].keyChange.Key.Kind) && !r.is(mutKeyFeedIgnoresKinds) {
			continue
		}
		if len(keys) == request.limit {
			return keys, r.keyCursor(request, entries[i-1].key, mutNone), causeRows
		}
		keys = append(keys, entries[i].keyChange)
	}
	return keys, "", 0
}

// keyCursor is the cursor that goes on after the change that a page looked at last, and none for a reference that is broken in the way the mutation says.
func (r *Reference) keyCursor(request *changesRequest, last changeKey, broken mutation) string {
	if broken != mutNone && r.is(broken) {
		return ""
	}
	return last.text(request.to)
}

// scanCause is the cause that a page names when the bound on its work ended it: scan, unless the reference is broken to name none.
func (r *Reference) scanCause() causeSet {
	if r.is(mutKeyFeedScanUnnamed) {
		return 0
	}
	return causeScan
}

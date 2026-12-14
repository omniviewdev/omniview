package graphhistorytest

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	// findCursor begins the cursor of a page of a find. The rest says where the order was left: the scope key and the name of the last
	// resource that the page before returned, with findSplit between them. No valid text holds a NUL byte, so no scope key or name can be
	// cut wrong.
	findCursor = "f1."
	findSplit  = "\x00"
)

// findPosition is where the order of a find was left.
type findPosition struct{ scope, name string }

// findRequest is what a find asks, held to the bounds of the seam.
type findRequest struct {
	environment    graphhistory.Environment
	typ, scope     string
	prefix         string
	at             int64
	limit          int
	after          *findPosition
	includeRemoved bool
	allow          []graphhistory.Population
}

func checkFind(q *graphhistory.FindQuery) (findRequest, error) {
	var request findRequest
	limit, err := pageLimit(q.Limit, graphhistory.DefaultFindResults, graphhistory.MaxFindResults)
	if err != nil {
		return request, err
	}
	at, err := q.At.Micros()
	if err != nil {
		return request, err
	}
	if q.Type == "" || !graphhistory.ValidText(q.Type) || !graphhistory.ValidText(q.Scope) || !graphhistory.ValidText(q.Prefix) {
		return request, invalid("a find reads one type, and a scope and a prefix are valid text of at most 512 bytes")
	}
	if err = graphhistory.ValidateAllow(q.Allow); err != nil {
		return request, err
	}
	if err = checkCursor(q.Cursor); err != nil {
		return request, err
	}
	request = findRequest{
		environment: q.Environment, typ: q.Type, scope: q.Scope, prefix: q.Prefix, at: at, limit: limit, after: nil,
		includeRemoved: q.IncludeRemoved, allow: q.Allow,
	}
	if q.Cursor != "" {
		rest, ok := strings.CutPrefix(q.Cursor, findCursor)
		scope, name, split := strings.Cut(rest, findSplit)
		if !ok || !split || name == "" {
			return request, invalid("the cursor is not one this call gave")
		}
		request.after = &findPosition{scope: scope, name: name}
	}
	return request, nil
}

// admitsUnit reports whether the list admits the unit a find reads: the type in the scope the query names, or in some scope when it names
// none, in which case the find leaves out the scopes that the list does not admit.
func admitsUnit(allow []graphhistory.Population, environment graphhistory.Environment, typ, scope string) bool {
	if scope == "" {
		return slices.ContainsFunc(allow, func(admitted graphhistory.Population) bool {
			return admitted.Environment == environment && admitted.Type == typ
		})
	}
	return covered(allow, graphhistory.Population{Environment: environment, Type: typ, Scope: scope})
}

func emptyFind(settled graphhistory.Instant, coverage graphhistory.Coverage) graphhistory.FindResult {
	return graphhistory.FindResult{Matches: []graphhistory.Match{}, Next: "", Coverage: coverage, Truncation: graphhistory.Cut(), Settled: settled}
}

func (r *Reference) Find(ctx context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error) {
	request, err := checkFind(&query)
	if err != nil {
		return emptyFind("", emptyCoverage(0, false)), err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyFind("", emptyCoverage(0, false)), err
	}
	request.allow = allow
	environment := r.graph.environments[query.Environment]
	if environment == nil || (!r.is(mutLeakFind) && !admitsUnit(allow, query.Environment, query.Type, query.Scope)) {
		return emptyFind("", emptyCoverage(0, false)), graphhistory.ErrNotFound
	}
	if request.at != 0 && request.at < environment.start {
		return emptyFind(settled, emptyCoverage(environment.start, true)), nil
	}
	matches, more := r.matchesLocked(&request)
	if r.is(mutFindFreezes) && request.after != nil {
		matches = r.frozenLocked(matches, &request)
	}
	result := emptyFind(settled, emptyCoverage(0, false))
	result.Matches = matches
	if more {
		result.Next = r.nextFindCursor(matches)
		result.Truncation = graphhistory.Cut(graphhistory.CauseRows)
	}
	if r.is(mutFindNeverEnds) && !more {
		result.Next = r.endlessFindCursor(matches, query.Cursor)
	}
	judging := judged{first: request.at, after: r.past(request.at), named: true, now: request.at == 0}
	result.Coverage = r.coverageLocked(allow, r.typePopulationsLocked(&request), judging, environment.start, false)
	if request.includeRemoved && !r.is(mutFindRemovedKeepsQuiet) && retained(environment) {
		// A find that asks for what was removed reaches back without a bound, so it says that it does once history was deleted, whether or not a resource was left out.
		result.Coverage.BeforeHistoryStart = true
	}
	return result, nil
}

// nextFindCursor is the cursor that continues after a page that was cut: the scope key and the name of its last match. A reference that is
// broken to repeat a match names the one before it.
func (r *Reference) nextFindCursor(matches []graphhistory.Match) string {
	last := len(matches) - 1
	if r.is(mutFindPageRepeats) && last > 0 {
		last--
	}
	return findCursor + matches[last].Ref.Scope + findSplit + matches[last].Ref.Name
}

// endlessFindCursor is the cursor that a reference broken to page without end gives after the last page: the one that follows the last match of a page,
// and the cursor that a page that holds none was asked for.
func (r *Reference) endlessFindCursor(matches []graphhistory.Match, asked string) string {
	if len(matches) == 0 {
		return asked
	}
	return r.nextFindCursor(matches)
}

// frozenLocked leaves out of a page the resources that began after the one its cursor names, as a find does that goes on with the list that its first page read.
func (r *Reference) frozenLocked(matches []graphhistory.Match, request *findRequest) []graphhistory.Match {
	named := r.graph.resources[graphhistory.Ref{Environment: request.environment, Type: request.typ, Scope: request.after.scope, Name: request.after.name}]
	if named == nil || len(named.versions) == 0 {
		return matches
	}
	read := named.versions[0].from
	return slices.DeleteFunc(matches, func(found graphhistory.Match) bool {
		res := r.graph.resources[found.Ref]
		return res != nil && len(res.versions) > 0 && res.versions[0].from > read
	})
}

// typePopulationsLocked lists the populations that a find depends on: those of its type, in the scope it names or in every scope, that the
// caller may read.
func (r *Reference) typePopulationsLocked(request *findRequest) []graphhistory.Population {
	var depends []graphhistory.Population
	for id := range r.graph.populations {
		if id.Environment == request.environment && id.Type == request.typ && (request.scope == "" || id.Scope == "" || id.Scope == request.scope) {
			if id.Scope == "" && !covered(request.allow, id) && !r.is(mutScopedAllowLosesWideGap) {
				// A population that was recorded for every scope has its observation in each scope that the list admits, and the list names those.
				depends = append(depends, admittedScopes(request)...)
				continue
			}
			depends = append(depends, id)
		}
	}
	return depends
}

// admittedScopes are the populations of the type of a find that its list admits scope by scope: the scope that the find names, or every scope that the list
// names for the type.
func admittedScopes(request *findRequest) []graphhistory.Population {
	if request.scope != "" {
		return []graphhistory.Population{{Environment: request.environment, Type: request.typ, Scope: request.scope}}
	}
	var scopes []graphhistory.Population
	for _, admitted := range request.allow {
		if admitted.Environment == request.environment && admitted.Type == request.typ && admitted.Scope != "" {
			scopes = append(scopes, admitted)
		}
	}
	return scopes
}

// matchesLocked returns the page of resources that a find asks for, and whether more follow it.
func (r *Reference) matchesLocked(request *findRequest) ([]graphhistory.Match, bool) {
	resources := r.findScopeLocked(request)
	first := 0
	if request.after != nil {
		first, _ = slices.BinarySearchFunc(resources, *request.after, func(res *resource, position findPosition) int {
			if cmp.Or(strings.Compare(res.ref.Scope, position.scope), strings.Compare(res.ref.Name, position.name)) <= 0 {
				return -1
			}
			return 1
		})
	}
	matches := make([]graphhistory.Match, 0, min(request.limit, len(resources)-first))
	for _, res := range resources[first:] {
		if !r.nameMatches(res.ref.Name, request.prefix) || (request.scope != "" && res.ref.Scope != request.scope) {
			continue
		}
		if !r.is(mutLeakFind) && !admits(request.allow, res.ref) {
			continue
		}
		found, ok := r.matchLocked(res, request)
		if !ok {
			continue
		}
		if len(matches) == request.limit {
			return matches, true
		}
		matches = append(matches, found)
	}
	return matches, false
}

// findScopeLocked is the resources a find looks at in order of scope key and name: those of its type, or those of every type when the
// reference is broken to ignore it.
func (r *Reference) findScopeLocked(request *findRequest) []*resource {
	if !r.is(mutFindIgnoresType) {
		if index := r.graph.types[typeKey{environment: request.environment, typ: request.typ}]; index != nil {
			return index.inOrder()
		}
		return nil
	}
	var every []*resource
	for key, index := range r.graph.types {
		if key.environment == request.environment {
			every = append(every, index.resources...)
		}
	}
	slices.SortFunc(every, func(a, b *resource) int {
		return cmp.Or(strings.Compare(a.ref.Scope, b.ref.Scope), strings.Compare(a.ref.Name, b.ref.Name))
	})
	return every
}

// nameMatches reports whether a name begins with a prefix, byte for byte: no wildcard, and no folding of case.
func (r *Reference) nameMatches(name, prefix string) bool {
	if r.is(mutFindFoldsCase) {
		return strings.HasPrefix(strings.ToLower(name), strings.ToLower(prefix))
	}
	return strings.HasPrefix(name, prefix)
}

// matchLocked says whether a resource is found by a find, and how: as it was at the instant, or as the last state it had when it was
// removed before the instant and the find asks for the resources that were removed.
func (r *Reference) matchLocked(res *resource, request *findRequest) (graphhistory.Match, bool) {
	if then := res.at(request.at); then != nil {
		return graphhistory.Match{Ref: res.ref, State: standing(res, then), Removed: false, RemovedAt: "", RemovedGap: ""}, true
	}
	includeRemoved := request.includeRemoved
	if r.is(mutFindHidesRemoved) {
		includeRemoved = false
	}
	if r.is(mutFindShowsRemoved) {
		includeRemoved = true
	}
	if !includeRemoved {
		return graphhistory.Match{Ref: res.ref, State: "", Removed: false, RemovedAt: "", RemovedGap: ""}, false
	}
	last := res.last(request.at)
	if last == nil {
		return graphhistory.Match{Ref: res.ref, State: "", Removed: false, RemovedAt: "", RemovedGap: ""}, false
	}
	return graphhistory.Match{
		Ref: res.ref, State: standing(res, last), Removed: true, RemovedAt: instant(last.to),
		RemovedGap: instant(r.markLocked(res.population, last.to)),
	}, true
}

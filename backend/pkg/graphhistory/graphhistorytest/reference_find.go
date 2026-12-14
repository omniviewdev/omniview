package graphhistorytest

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

const (
	// findCursor begins the cursor of a page of a find. The rest says where the order was left: the environment, the type, the scope key and the name of
	// the last resource that the page before returned, each followed by findSplit. No valid text holds a NUL byte, so no part can be cut wrong.
	findCursor = "f1."
	findSplit  = "\x00"
)

// findPosition is where the order of a find was left.
type findPosition struct {
	environment      graphhistory.Environment
	typ, scope, name string
}

// findRequest is what a find asks, held to the bounds of the seam.
type findRequest struct {
	environment    graphhistory.Environment
	typ, scope     string
	prefix, name   string
	labels         map[string]string
	key            graphhistory.Key
	at             int64
	limit          int
	after          *findPosition
	includeRemoved bool
	allow          []graphhistory.Population
}

// keyNamed reports whether a query of a find names a key.
func keyNamed(key graphhistory.Key) bool {
	return key.Kind != "" || key.Value != "" || key.Relationship != ""
}

func (r *Reference) checkFind(q *graphhistory.FindQuery) (findRequest, error) {
	var request findRequest
	limit, err := pageLimit(q.Limit, graphhistory.DefaultFindResults, graphhistory.MaxFindResults)
	if err != nil {
		return request, err
	}
	at, err := q.At.Micros()
	if err != nil {
		return request, err
	}
	if !graphhistory.ValidText(string(q.Environment)) || !graphhistory.ValidText(q.Type) || !graphhistory.ValidText(q.Scope) ||
		!graphhistory.ValidText(q.Prefix) || !graphhistory.ValidText(q.Name) {
		return request, invalid("a find reads names that are valid text of at most 512 bytes")
	}
	if err = r.checkFindFilters(q); err != nil {
		return request, err
	}
	if err = graphhistory.ValidateAllow(q.Allow); err != nil {
		return request, err
	}
	if err = checkCursor(q.Cursor); err != nil {
		return request, err
	}
	request = findRequest{
		environment: q.Environment, typ: q.Type, scope: q.Scope, prefix: q.Prefix, name: q.Name, labels: q.Labels, key: q.Key, at: at, limit: limit,
		after: nil, includeRemoved: q.IncludeRemoved, allow: q.Allow,
	}
	if q.Cursor != "" {
		rest, ok := strings.CutPrefix(q.Cursor, findCursor)
		parts := strings.Split(rest, findSplit)
		if !ok || len(parts) != findCursorParts || parts[findCursorParts-1] == "" {
			return request, invalid("the cursor is not one this call gave")
		}
		request.after = &findPosition{environment: graphhistory.Environment(parts[0]), typ: parts[1], scope: parts[2], name: parts[3]}
	}
	return request, nil
}

// findCursorParts is how many parts the position of a cursor of a find has.
const findCursorParts = 4

// checkFindFilters refuses the filters of a find that break the bounds of the seam, and a find that has no scope that can be answered exactly: it names
// a key, labels or a name, or it names the one type of the one environment that it reads. A reference that is broken to answer a find that names no scope
// answers one that names none, and one that is broken to take a scope for the scope of no type answers a scope with no type.
func (r *Reference) checkFindFilters(q *graphhistory.FindQuery) error {
	if len(q.Labels) > graphhistory.MaxFindLabels {
		return invalid("a find names at most 16 labels")
	}
	for key, value := range q.Labels {
		if key == "" || !graphhistory.ValidText(key) || !graphhistory.ValidLabelValue(value) {
			return invalid("a label of a find is a key and a value that the history can hold")
		}
	}
	if keyNamed(q.Key) {
		if err := q.Key.Validate(); err != nil {
			return err
		}
	}
	selective := keyNamed(q.Key) || q.Name != "" || len(q.Labels) > 0
	if !selective && (q.Environment == "" || q.Type == "") && !r.is(mutFindNeedsNoScope) {
		return invalid("a find reads one type of one environment, unless it names a key, labels or a name")
	}
	if q.Scope != "" && q.Type == "" && !r.is(mutFindScopeNeedsNoType) {
		return invalid("a scope is the scope of a type")
	}
	return nil
}

// admitsFind reports whether the list admits what a find reads: the type in the scope the query names, or in some scope when it names none, in which case
// the find leaves out the scopes that the list does not admit. A find that names no environment or no type is admitted by any entry of the rest.
func admitsFind(allow []graphhistory.Population, environment graphhistory.Environment, typ, scope string) bool {
	return slices.ContainsFunc(allow, func(admitted graphhistory.Population) bool {
		return (environment == "" || admitted.Environment == environment) && (typ == "" || admitted.Type == typ) &&
			(scope == "" || admitted.Scope == "" || admitted.Scope == scope)
	})
}

func emptyFind(settled graphhistory.Instant, coverage graphhistory.Coverage) graphhistory.FindResult {
	return graphhistory.FindResult{Matches: []graphhistory.Match{}, Next: "", Coverage: coverage, Truncation: graphhistory.Cut(), Settled: settled}
}

func (r *Reference) Find(ctx context.Context, query graphhistory.FindQuery) (graphhistory.FindResult, error) {
	request, err := r.checkFind(&query)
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
	leaky := r.leaksFind(&request)
	if (query.Environment != "" && environment == nil) || (!leaky && !admitsFind(allow, query.Environment, query.Type, query.Scope)) {
		return emptyFind("", emptyCoverage(0, false)), graphhistory.ErrNotFound
	}
	if environment != nil && request.at != 0 && request.at < environment.start {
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
	depends := r.typePopulationsLocked(&request)
	start := r.startOfLocked(depends)
	if environment != nil {
		start = environment.start
	}
	result.Coverage = r.coverageLocked(allow, depends, judging, start, false)
	if request.includeRemoved && !r.is(mutFindRemovedKeepsQuiet) && r.retainedLocked(environment, allow, depends) {
		// A find that asks for what was removed reaches back without a bound, so it says that it does once history was deleted, whether or not a resource was left out.
		result.Coverage.BeforeHistoryStart = true
	}
	return result, nil
}

// leaksFind reports whether a reference that is broken to read what the list leaves out reads it for a find: for every find, for the finds that name a key, or for
// the finds that name labels or a name.
func (r *Reference) leaksFind(request *findRequest) bool {
	return r.is(mutLeakFind) || (r.is(mutLeakFindKeys) && keyNamed(request.key)) ||
		(r.is(mutLeakFindByLabelsAndName) && (len(request.labels) > 0 || request.name != ""))
}

// nextFindCursor is the cursor that continues after a page that was cut: the environment, the type, the scope key and the name of its last match. A
// reference that is broken to repeat a match names the one before it, and one that is broken to forget the type leaves it out.
func (r *Reference) nextFindCursor(matches []graphhistory.Match) string {
	last := len(matches) - 1
	if r.is(mutFindPageRepeats) && last > 0 {
		last--
	}
	ref := matches[last].Ref
	typ := ref.Type
	if r.is(mutFindCursorLosesType) {
		typ = ""
	}
	return findCursor + string(ref.Environment) + findSplit + typ + findSplit + ref.Scope + findSplit + ref.Name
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
	named := r.graph.resources[graphhistory.Ref{Environment: request.after.environment, Type: request.after.typ, Scope: request.after.scope, Name: request.after.name}]
	if named == nil || len(named.versions) == 0 {
		return matches
	}
	read := named.versions[0].from
	return slices.DeleteFunc(matches, func(found graphhistory.Match) bool {
		res := r.graph.resources[found.Ref]
		return res != nil && len(res.versions) > 0 && res.versions[0].from > read
	})
}

// typePopulationsLocked lists the populations that a find depends on: those of its type, in the scope it names or in every scope, in its environment
// or in every one, that the caller may read.
func (r *Reference) typePopulationsLocked(request *findRequest) []graphhistory.Population {
	var depends []graphhistory.Population
	for id := range r.graph.populations {
		if (request.environment == "" || id.Environment == request.environment) && (request.typ == "" || id.Type == request.typ) &&
			(request.scope == "" || id.Scope == "" || id.Scope == request.scope) {
			if id.Scope == "" && !covered(request.allow, id) && !r.is(mutScopedAllowLosesWideGap) {
				// A population that was recorded for every scope has its observation in each scope that the list admits, and the list names those.
				depends = append(depends, admittedScopes(request.allow, request.scope, id)...)
				continue
			}
			depends = append(depends, id)
		}
	}
	return depends
}

// admittedScopes are the populations that a read depends on in place of one population that was recorded for every scope, when its list admits the type scope by
// scope: the scope that the read names, or every scope that the list names for that type.
func admittedScopes(allow []graphhistory.Population, scope string, wide graphhistory.Population) []graphhistory.Population {
	if scope != "" {
		return []graphhistory.Population{{Environment: wide.Environment, Type: wide.Type, Scope: scope}}
	}
	var scopes []graphhistory.Population
	for _, admitted := range allow {
		if admitted.Environment == wide.Environment && admitted.Type == wide.Type && admitted.Scope != "" {
			scopes = append(scopes, admitted)
		}
	}
	return scopes
}

// retainedLocked reports whether the environments that a find reads lost history to an expiry or a clear: the one it names, or, when it names none, any of the
// environments whose populations it depends on that the caller may read.
func (r *Reference) retainedLocked(named *environment, allow, depends []graphhistory.Population) bool {
	if named != nil {
		return retained(named)
	}
	return slices.ContainsFunc(depends, func(id graphhistory.Population) bool {
		held := r.graph.environments[id.Environment]
		return held != nil && covered(allow, id) && retained(held)
	})
}

// comparePosition orders a resource against the place where a find was left.
func comparePosition(res *resource, position *findPosition) int {
	return cmp.Or(
		strings.Compare(string(res.ref.Environment), string(position.environment)), strings.Compare(res.ref.Type, position.typ),
		strings.Compare(res.ref.Scope, position.scope), strings.Compare(res.ref.Name, position.name),
	)
}

// matchesLocked returns the page of resources that a find asks for, and whether more follow it.
func (r *Reference) matchesLocked(request *findRequest) ([]graphhistory.Match, bool) {
	resources := r.findScopeLocked(request)
	first := 0
	if request.after != nil {
		first, _ = slices.BinarySearchFunc(resources, request.after, func(res *resource, position *findPosition) int {
			if comparePosition(res, position) <= 0 {
				return -1
			}
			return 1
		})
	}
	leaky := r.leaksFind(request)
	matches := make([]graphhistory.Match, 0, min(request.limit, len(resources)-first))
	for _, res := range resources[first:] {
		if !r.nameMatches(res.ref.Name, request.prefix) || (request.scope != "" && res.ref.Scope != request.scope) {
			continue
		}
		if request.name != "" && res.ref.Name != request.name && !r.is(mutFindIgnoresName) {
			continue
		}
		if !leaky && !admits(request.allow, res.ref) {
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

// findScopeLocked is the resources a find looks at in order of environment, type, scope key and name: those of its type when it names its environment
// and its type, and those of the environment or of the history otherwise. A reference that is broken to ignore the type looks at those of every type.
func (r *Reference) findScopeLocked(request *findRequest) []*resource {
	if request.environment != "" && request.typ != "" && !r.is(mutFindIgnoresType) {
		if index := r.graph.types[typeKey{environment: request.environment, typ: request.typ}]; index != nil {
			return index.inOrder()
		}
		return nil
	}
	var every []*resource
	for key, index := range r.graph.types {
		if (request.environment == "" || key.environment == request.environment) && (request.typ == "" || r.is(mutFindIgnoresType) || key.typ == request.typ) {
			every = append(every, index.resources...)
		}
	}
	slices.SortFunc(every, func(a, b *resource) int { return compareRefs(a.ref, b.ref) })
	return every
}

// nameMatches reports whether a name begins with a prefix, byte for byte: no wildcard, and no folding of case.
func (r *Reference) nameMatches(name, prefix string) bool {
	if r.is(mutFindFoldsCase) {
		return strings.HasPrefix(strings.ToLower(name), strings.ToLower(prefix))
	}
	return strings.HasPrefix(name, prefix)
}

// holdsFilters reports whether a state of a resource carries what a find asks of its labels and its key: every label it names, unless the reference is
// broken to take one, and the key at the instant, which a removed resource is read at the last moment of its last state.
func (r *Reference) holdsFilters(res *resource, state *version, request *findRequest, removed bool) bool {
	if len(request.labels) > 0 {
		held := 0
		for key, value := range request.labels {
			if got, ok := state.labels[key]; ok && got == value {
				held++
			}
		}
		if held == 0 || (held < len(request.labels) && !r.is(mutFindLabelsAny)) {
			return false
		}
	}
	if keyNamed(request.key) && !r.is(mutFindIgnoresKey) {
		at := request.at
		if r.is(mutFindKeyIgnoresInstant) {
			at = 0
		}
		if removed {
			if r.is(mutFindRemovedLosesKeys) {
				return false
			}
			at = state.to - 1
		}
		return r.graph.carriedAt(res.ref, request.key, at)
	}
	return true
}

// matchLocked says whether a resource is found by a find, and how: as it was at the instant, or as the last state it had when it was
// removed before the instant and the find asks for the resources that were removed.
func (r *Reference) matchLocked(res *resource, request *findRequest) (graphhistory.Match, bool) {
	none := graphhistory.Match{Ref: res.ref, State: "", Removed: false, RemovedAt: "", RemovedGap: ""}
	if then := res.at(request.at); then != nil {
		if !r.holdsFilters(res, then, request, false) {
			return none, false
		}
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
		return none, false
	}
	last := res.last(request.at)
	if last == nil || !r.holdsFilters(res, last, request, true) {
		return none, false
	}
	return graphhistory.Match{
		Ref: res.ref, State: standing(res, last), Removed: true, RemovedAt: instant(last.to),
		RemovedGap: instant(r.markLocked(res.population, last.to)),
	}, true
}

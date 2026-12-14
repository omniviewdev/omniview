package graphhistorytest

import (
	"cmp"
	"context"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// changeCursor begins the cursor of a page of changes. The rest names the last change of the page before it.
const changeCursor = "r1."

// The classes of a change, in the order they are told in when they happen at one instant: resources before relationships.
const (
	classNode = iota
	classLink
)

// The kinds of change, in the order they are told in when they happen at one instant.
const (
	kindAdded = iota
	kindRemoved
	kindModified
)

// changeKey puts the changes of a window in one total order, so that a page can say where the next begins even when many changes share an
// instant, as the changes of one batch do: by instant, resources before relationships, kind, and a hash of what changed.
type changeKey struct {
	at    int64
	class int
	kind  int
	tie   uint64
}

func (k changeKey) compare(other changeKey) int {
	return cmp.Or(cmp.Compare(k.at, other.at), cmp.Compare(k.class, other.class), cmp.Compare(k.kind, other.kind), cmp.Compare(k.tie, other.tie))
}

// text writes the key as the cursor of the page that ends with it.
func (k changeKey) text() string {
	return changeCursor + strconv.FormatInt(k.at, 10) + "." + strconv.Itoa(k.class) + "." + strconv.Itoa(k.kind) + "." +
		strconv.FormatUint(k.tie, 16)
}

// parseChangeKey reads a cursor. An empty one is the beginning.
func parseChangeKey(cursor string) (changeKey, error) {
	if cursor == "" {
		return changeKey{at: 0, class: 0, kind: 0, tie: 0}, nil
	}
	refused := changeKey{at: 0, class: 0, kind: 0, tie: 0}
	rest, ok := strings.CutPrefix(cursor, changeCursor)
	parts := strings.Split(rest, ".")
	if !ok || len(parts) != 4 {
		return refused, invalid("the cursor is not one this call gave")
	}
	at, atErr := strconv.ParseInt(parts[0], 10, 64)
	class, classErr := strconv.Atoi(parts[1])
	kind, kindErr := strconv.Atoi(parts[2])
	tie, tieErr := strconv.ParseUint(parts[3], 16, 64)
	if atErr != nil || classErr != nil || kindErr != nil || tieErr != nil || at <= 0 || class < 0 || class > classLink || kind < 0 || kind > kindModified {
		return refused, invalid("the cursor is not one this call gave")
	}
	return changeKey{at: at, class: class, kind: kind, tie: tie}, nil
}

// hashOf returns the hash of the parts of an identity, for the tie of a key.
func hashOf(parts ...string) uint64 {
	sum := fnv.New64a()
	for _, part := range parts {
		_, _ = sum.Write([]byte(part))
		_, _ = sum.Write([]byte{0})
	}
	return sum.Sum64()
}

// changeEntry is one entry of a page: a change of a resource or of a relationship, and the population of the resource that holds it.
type changeEntry struct {
	key        changeKey
	node       graphhistory.NodeChange
	link       graphhistory.LinkChange
	population graphhistory.Population
}

// changesRequest is what a read of changes asks, held to the bounds of the seam.
type changesRequest struct {
	root          graphhistory.Ref
	up, down      int
	relationships []string
	from, to      int64
	floor         int64
	limit         int
	after         changeKey
	allow         []graphhistory.Population
}

func checkChanges(q *graphhistory.ChangesQuery) (changesRequest, error) {
	var request changesRequest
	limit, err := pageLimit(q.Limit, graphhistory.DefaultChangeEntries, graphhistory.MaxChangeEntries)
	if err != nil {
		return request, err
	}
	from, to, err := window(q.From, q.To)
	if err != nil {
		return request, err
	}
	if err = q.Root.Validate(); err != nil {
		return request, err
	}
	if err = graphhistory.ValidateAllow(q.Allow); err != nil {
		return request, err
	}
	if err = checkScope(q.Up, q.Down, q.Relationships); err != nil {
		return request, err
	}
	if err = checkCursor(q.Cursor); err != nil {
		return request, err
	}
	after, err := parseChangeKey(q.Cursor)
	return changesRequest{
		root: q.Root, up: q.Up, down: q.Down, relationships: q.Relationships, from: from, to: to, floor: 0, limit: limit, after: after, allow: q.Allow,
	}, err
}

func emptyChanges(settled graphhistory.Instant, coverage graphhistory.Coverage) graphhistory.ChangesResult {
	return graphhistory.ChangesResult{
		Nodes: []graphhistory.NodeChange{}, Links: []graphhistory.LinkChange{}, Next: "", Coverage: coverage, Truncation: graphhistory.Cut(),
		Settled: settled,
	}
}

func (r *Reference) Changes(ctx context.Context, query graphhistory.ChangesQuery) (graphhistory.ChangesResult, error) {
	request, err := checkChanges(&query)
	if err != nil {
		return emptyChanges("", emptyCoverage(0, false)), err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	settled, allow, err := r.readLocked(ctx, query.Allow)
	if err != nil {
		return emptyChanges("", emptyCoverage(0, false)), err
	}
	request.allow = allow
	environment := r.graph.environments[query.Root.Environment]
	if environment == nil || (!r.is(mutLeakChanges) && !admits(allow, query.Root)) {
		if environment != nil && r.is(mutOutsideRootIsEmpty) {
			return emptyChanges(settled, emptyCoverage(0, false)), nil
		}
		return emptyChanges("", emptyCoverage(0, false)), graphhistory.ErrNotFound
	}
	start := environment.start
	if request.to != 0 && (request.to < start || (request.to == start && r.is(mutChangesEndAtStartIsEmpty))) {
		return emptyChanges(settled, emptyCoverage(start, true)), nil
	}
	request.floor = environment.cut
	if r.is(mutLeakChanges) {
		request.allow = r.everythingLocked()
	}
	members, causes := r.membersLocked(&request, start)
	entries := r.gatherLocked(&request, members)
	if r.is(mutChangesRepeatsInWindow) && request.from != 0 {
		// A window that has a start tells each of its changes twice, which a window that reaches back to the start of the history does not.
		entries = append(entries, slices.Clone(entries)...)
	}
	slices.SortFunc(entries, func(a, b changeEntry) int { return a.key.compare(b.key) })
	result := r.pageLocked(&request, entries, causes)
	depends := make([]graphhistory.Population, 0, len(members))
	for ref := range members {
		depends = append(depends, r.dependsLocked(allow, ref))
	}
	after := r.past(request.to)
	if request.to == 0 {
		after = r.now + 1
	}
	result.Coverage = r.coverageLocked(
		allow, depends, judged{first: r.judgedFrom(request.from+1, start), after: after, named: request.from != 0, now: false}, start,
		request.from != 0 && request.from < start,
	)
	result.Settled = settled
	return result, nil
}

// membersLocked returns the resources a window looks at: the root, and the resources around it as they were at the start of the window
// (at the start of the history when it has none) and at its end. It also returns the bounds that cut either neighbourhood. The depth is
// what the caller chose as the scope, and no bound that cut it, so it is not among them.
func (r *Reference) membersLocked(request *changesRequest, start int64) (map[graphhistory.Ref]struct{}, causeSet) {
	members := map[graphhistory.Ref]struct{}{request.root: {}}
	var causes causeSet
	if request.up == 0 && request.down == 0 {
		return members, causes
	}
	instants := []int64{request.to}
	if lower := max(request.from, start); lower != 0 {
		instants = append(instants, lower)
	}
	for _, at := range instants {
		spec := &walkSpec{
			root: request.root, at: at, up: request.up, down: request.down, relationships: request.relationships,
			capNodes: graphhistory.MaxNeighbourhoodNodes, allow: request.allow,
		}
		found := r.walkLocked(spec)
		refs, _, cut := found.finish(request.root, spec.capNodes)
		causes |= (found.causes | cut) &^ causeDepth
		for _, ref := range refs {
			members[ref] = struct{}{}
		}
	}
	return members, causes
}

// inWindow reports whether an instant is after the start of a window and no later than its end, which is now when it is zero. A window that
// reaches before the history of the environment of its root, after an expiry or a clear moved it, holds the changes after it and none at or
// before: what the history holds of an earlier instant is a state that straddles it, and not a change.
func (r *Reference) inWindow(at int64, request *changesRequest) bool {
	after := at > request.from
	if r.is(mutChangesFromInclusive) {
		after = at >= request.from
	}
	return after && at > request.floor && (request.to == 0 || at <= request.to)
}

// gatherLocked returns the changes of the window for the resources of the scope: those of each resource, and those of each relationship
// between two of them.
func (r *Reference) gatherLocked(request *changesRequest, members map[graphhistory.Ref]struct{}) []changeEntry {
	var entries []changeEntry
	for ref := range members {
		if res := r.graph.resources[ref]; res != nil {
			entries = r.nodeChangesLocked(entries, res, request)
		}
		if set := r.graph.out[ref]; set != nil {
			entries = r.linkChangesLocked(entries, set, request, members)
		}
	}
	return entries
}

// nodeChangesLocked adds the changes of one resource in the window: a version that began is an addition when nothing stood before it, and
// a modification when it replaced a version that changed; a version that ended in any other way is a removal.
func (r *Reference) nodeChangesLocked(entries []changeEntry, res *resource, request *changesRequest) []changeEntry {
	for i, v := range res.versions {
		if r.inWindow(v.from, request) {
			kind := graphhistory.ChangeAdded
			if i > 0 && res.versions[i-1].reason == graphhistory.EndChanged && !r.is(mutChangesKindsBlurred) {
				kind = graphhistory.ChangeModified
			}
			entries = append(entries, r.nodeEntryLocked(res, v.from, kind, v.incarnation))
		}
		if v.to != 0 && v.reason != graphhistory.EndChanged && r.inWindow(v.to, request) {
			entries = append(entries, r.nodeEntryLocked(res, v.to, graphhistory.ChangeRemoved, v.incarnation))
		}
	}
	return entries
}

func (r *Reference) nodeEntryLocked(res *resource, at int64, kind graphhistory.ChangeKind, incarnation string) changeEntry {
	return changeEntry{
		key: changeKey{at: at, class: classNode, kind: kindOrder(kind), tie: hashOf(res.ref.Type, res.ref.Scope, res.ref.Name)},
		node: graphhistory.NodeChange{
			Kind: kind, At: instant(at), AtGap: instant(r.markLocked(res.population, at)), Ref: res.ref, Incarnation: incarnation,
		},
		link: emptyLinkChange(), population: res.population,
	}
}

// kindOrder is the place of a kind of change among the kinds that happen at one instant.
func kindOrder(kind graphhistory.ChangeKind) int {
	if kind == graphhistory.ChangeRemoved {
		return kindRemoved
	}
	if kind == graphhistory.ChangeModified {
		return kindModified
	}
	return kindAdded
}

func emptyLinkChange() graphhistory.LinkChange {
	return graphhistory.LinkChange{
		Kind: "", At: "", AtGap: "", Link: graphhistory.Link{
			Source: graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, Target: graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""},
			Relationship: "", Inverse: false, Label: "", From: "", To: "",
		},
	}
}

// linkChangesLocked adds the changes in the window of the relationships that one resource holds, when the other end is among the members
// too and the caller may read it.
func (r *Reference) linkChangesLocked(entries []changeEntry, set *edgeSet, request *changesRequest, members map[graphhistory.Ref]struct{}) []changeEntry {
	for _, e := range set.all {
		if _, among := members[e.target]; !among || !r.wantedLocked(request.relationships, e.relationship) {
			continue
		}
		if !r.is(mutLeakChanges) && (!admits(request.allow, e.holder) || !admits(request.allow, e.target)) {
			continue
		}
		if r.inWindow(e.from, request) {
			entries = append(entries, r.linkEntryLocked(e, e.from, graphhistory.ChangeAdded))
		}
		if e.to != 0 && r.inWindow(e.to, request) {
			entries = append(entries, r.linkEntryLocked(e, e.to, graphhistory.ChangeRemoved))
		}
	}
	return entries
}

func (r *Reference) linkEntryLocked(e *edge, at int64, kind graphhistory.ChangeKind) changeEntry {
	link := linkOf(e)
	parts := []string{
		link.Source.Type, link.Source.Scope, link.Source.Name, link.Target.Type, link.Target.Scope, link.Target.Name, link.Relationship, link.Label,
		e.origin,
	}
	if link.Inverse {
		parts = append(parts, "inverse")
	}
	if link.Source.Environment != link.Target.Environment {
		parts = append(parts, string(link.Source.Environment), string(link.Target.Environment))
	}
	population := r.populationOfLocked(e.holder)
	return changeEntry{
		key:  changeKey{at: at, class: classLink, kind: kindOrder(kind), tie: hashOf(parts...)},
		node: graphhistory.NodeChange{Kind: "", At: "", AtGap: "", Ref: graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, Incarnation: ""},
		link: graphhistory.LinkChange{Kind: kind, At: instant(at), AtGap: instant(r.markLocked(population, at)), Link: link}, population: population,
	}
}

// pageLocked cuts the page that follows the cursor from the changes of the window, which are in order, and says what withheld the rest.
func (r *Reference) pageLocked(request *changesRequest, entries []changeEntry, causes causeSet) graphhistory.ChangesResult {
	if request.after.at > 0 {
		position, _ := slices.BinarySearchFunc(entries, request.after, func(e changeEntry, key changeKey) int {
			if byOrder := e.key.compare(key); byOrder != 0 {
				return byOrder
			}
			return -1
		})
		entries = entries[position:]
	}
	more := len(entries) > request.limit
	page := entries[:min(len(entries), request.limit)]
	result := emptyChanges("", emptyCoverage(0, false))
	if more {
		causes |= causeRows
		result.Next = r.nextChangeKey(entries, request.limit).text()
	}
	for i := range page {
		if page[i].key.class == classLink {
			result.Links = append(result.Links, page[i].link)
		} else {
			result.Nodes = append(result.Nodes, page[i].node)
		}
	}
	result.Truncation = causes.truncation()
	return result
}

// nextChangeKey is the key that the cursor of a page names: the change after which the next page begins. A reference that is broken to
// repeat a change names the one before the last of the page, and one that is broken to skip a change names the one after it.
func (r *Reference) nextChangeKey(entries []changeEntry, limit int) changeKey {
	last := limit - 1
	if r.is(mutChangesPageRepeats) && last > 0 {
		last--
	}
	if r.is(mutChangesPageSkips) {
		last++
	}
	return entries[last].key
}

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

// changeCursor begins the cursor of a page of changes. The rest names the last change of the page before it, and the end of the window that the page was read
// for.
const changeCursor = "r1."

// changeCursorParts is how many parts the rest of the cursor of a page of changes has: the instant, the class, the kind and the tie of the last change, and the end
// of the window.
const changeCursorParts = 5

// The classes of a change, in the order they are told in when they happen at one instant: resources before relationships before keys.
const (
	classNode = iota
	classLink
	classKey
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

// text writes the key as the cursor of the page that ends with it, in the window that ends at an instant: the end that the first page of the read fixed, which
// the pages that follow hold to. A window with no end is written with zero.
func (k changeKey) text(end int64) string {
	return changeCursor + strconv.FormatInt(k.at, 10) + "." + strconv.Itoa(k.class) + "." + strconv.Itoa(k.kind) + "." +
		strconv.FormatUint(k.tie, 16) + "." + strconv.FormatInt(end, 10)
}

// parseChangeKey reads a cursor: where it leaves the order of its window, and the end of that window. An empty one is the beginning, with no end.
func parseChangeKey(cursor string) (changeKey, int64, error) {
	if cursor == "" {
		return changeKey{at: 0, class: 0, kind: 0, tie: 0}, 0, nil
	}
	refused := changeKey{at: 0, class: 0, kind: 0, tie: 0}
	rest, ok := strings.CutPrefix(cursor, changeCursor)
	parts := strings.Split(rest, ".")
	if !ok || len(parts) != changeCursorParts {
		return refused, 0, invalid("the cursor is not one this call gave")
	}
	at, atErr := strconv.ParseInt(parts[0], 10, 64)
	class, classErr := strconv.Atoi(parts[1])
	kind, kindErr := strconv.Atoi(parts[2])
	tie, tieErr := strconv.ParseUint(parts[3], 16, 64)
	end, endErr := strconv.ParseInt(parts[4], 10, 64)
	if atErr != nil || classErr != nil || kindErr != nil || tieErr != nil || endErr != nil || at <= 0 || class < 0 || class > classKey || kind < 0 || kind > kindModified || end < 0 {
		return refused, 0, invalid("the cursor is not one this call gave")
	}
	return changeKey{at: at, class: class, kind: kind, tie: tie}, end, nil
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
	keyChange  graphhistory.KeyChange
	population graphhistory.Population
}

// changesRequest is what a read of changes asks, held to the bounds of the seam.
type changesRequest struct {
	root          graphhistory.Ref
	up, down      int
	relationships []string
	// links says that the scope crosses the links that keys make and the result holds their changes, which cache holds as edges for the one read, and report is where the
	// walks that scope it tell what the cap on a reference left out.
	links    bool
	cache    *linkCache
	report   *linkReport
	from, to int64
	floor    int64
	limit    int
	after    changeKey
	// cursorEnd is the end of the window that the cursor of the page before this one was given for, and zero when it has none.
	cursorEnd int64
	allow     []graphhistory.Population
	// depths are the resources of the scope of a read around a resource, each with how far it is from the root of the read: see [graphhistory.NodeChange.Depth].
	// A read that has no root has none.
	depths map[graphhistory.Ref]int
	// inclusive is set by a reference that is broken to hold the change at the start of a window, which is no part of it.
	inclusive bool
}

// depthOf is how far a resource is from the root of a read, with the sign that a node of a neighbourhood has, and zero for a read that has no root. A reference
// that is broken to tell no distance says zero for every resource.
func (q *changesRequest) depthOf(ref graphhistory.Ref) int { return q.depths[ref] }

// linkDepthOf is how far the nearer of the two ends of a relationship is from the root of a read.
func (q *changesRequest) linkDepthOf(e *edge) int {
	holder, target := q.depths[e.holder], q.depths[e.target]
	if nearer(target, holder) {
		return target
	}
	return holder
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
	after, end, err := parseChangeKey(q.Cursor)
	return changesRequest{
		root: q.Root, up: q.Up, down: q.Down, relationships: q.Relationships, links: q.Links, cache: newLinkCache(q.Weak), report: newLinkReport(), from: from, to: to, floor: 0,
		limit: limit, after: after, cursorEnd: end, allow: q.Allow, depths: nil, inclusive: false,
	}, err
}

// fixEndLocked fixes the end of the window of a read. A read that names one keeps it. One that names none gets, on its first page, the instant that its answer is
// complete up to, and the cursor of every page carries it, so that the pages of a window hold the changes up to one instant: a change that commits late, stamped
// before the place a page left the order at, belongs to the window that follows and is not skipped by the one that is being read, and no change is told by both. A
// page that follows reads the end its cursor carries, and a cursor that was given for another end is refused. A reference that is broken to read now again on every
// page fixes none, and an answer that says no instant fixes none either.
func (r *Reference) fixEndLocked(request *changesRequest, settled graphhistory.Instant) error {
	if request.after.at > 0 {
		if request.to != 0 && request.cursorEnd != 0 && request.to != request.cursorEnd {
			return invalid("the cursor was given for another window")
		}
		if request.to == 0 {
			request.to = request.cursorEnd
		}
		return nil
	}
	if request.to == 0 && !r.is(mutFeedEndFollowsClock) {
		request.to, _ = settled.Micros()
	}
	return nil
}

func emptyChanges(settled graphhistory.Instant, coverage graphhistory.Coverage) graphhistory.ChangesResult {
	return graphhistory.ChangesResult{
		Nodes: []graphhistory.NodeChange{}, Links: []graphhistory.LinkChange{}, Keys: []graphhistory.KeyChange{}, Next: "", Coverage: coverage,
		Truncation: graphhistory.Cut(), Settled: settled,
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
	if err = r.fixEndLocked(&request, settled); err != nil {
		return emptyChanges("", emptyCoverage(0, false)), err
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
	farStart, reached := r.linkStartLocked(request.links, allow, start, request.from)
	result.Coverage = r.coverageLocked(
		allow, depends, judged{first: r.judgedFrom(r.following(request.from), start), after: r.windowEnd(request.to), named: request.from != 0, now: false}, farStart,
		reached || (request.from != 0 && request.from < start),
	)
	result.Settled = settled
	result.LinkCuts = request.report.linkCuts(r)
	return result, nil
}

// membersLocked returns the resources a window looks at, each with how far it is from the root: the root, and the resources around it as they were at
// the start of the window (at the start of the history when it has none) and at its end, a resource that both walks reach at the nearer of its two distances. It
// also returns the bounds that cut either neighbourhood. The depth is what the caller chose as the scope, and no bound that cut it, so it is not among them. The
// distances are those that the changes of the window tell.
func (r *Reference) membersLocked(request *changesRequest, start int64) (map[graphhistory.Ref]int, causeSet) {
	members := map[graphhistory.Ref]int{request.root: 0}
	request.depths = members
	var causes causeSet
	if request.up == 0 && request.down == 0 {
		return members, causes
	}
	instants := []int64{request.to}
	if lower := max(request.from, start); lower != 0 {
		instants = append(instants, lower)
	}
	for _, at := range instants {
		if r.is(mutFanOutOneEndpoint) {
			request.report = newLinkReport()
		}
		spec := &walkSpec{
			root: request.root, at: at, up: request.up, down: request.down, relationships: request.relationships,
			links: request.links && !r.is(mutChangesLinksIgnored), beyond: false, cache: request.cache, report: request.report, capNodes: graphhistory.MaxNeighbourhoodNodes,
			allow: request.allow, peek: false, window: true,
		}
		found := r.walkLocked(spec)
		refs, _, cut := found.finish(request.root, spec.capNodes)
		causes |= (found.causes | cut) &^ causeDepth
		for _, ref := range refs {
			r.noteDepthLocked(members, ref, found.nodes[ref])
		}
	}
	return members, causes
}

// noteDepthLocked folds into the members of a window a resource that a walk reached at a distance: it stands at the nearer of the distances that the walks gave
// it. A reference that is broken to stand at the farther takes that one, one that is broken to tell no sign takes the size of it, and one that is broken to
// tell no distance takes none.
func (r *Reference) noteDepthLocked(members map[graphhistory.Ref]int, ref graphhistory.Ref, depth int) {
	if r.is(mutChangesDepthUnsigned) {
		depth = abs(depth)
	}
	known, ok := members[ref]
	switch {
	case !ok:
		members[ref] = depth
	case r.is(mutChangesDepthFarthest):
		if nearer(known, depth) {
			members[ref] = depth
		}
	case nearer(depth, known):
		members[ref] = depth
	}
}

// inWindow reports whether an instant is after the start of a window and no later than its end, which is now when it is zero. A window that
// reaches before the history of the environment of its root, after an expiry or a clear moved it, holds the changes after it and none at or
// before: what the history holds of an earlier instant is a state that straddles it, and not a change.
func (r *Reference) inWindow(at int64, request *changesRequest) bool {
	after := at > request.from
	if r.is(mutChangesFromInclusive) || request.inclusive {
		after = at >= request.from
	}
	return after && at > request.floor && (request.to == 0 || at <= request.to)
}

// gatherLocked returns the changes of the window for the resources of the scope: those of each resource, and those of each relationship
// between two of them.
func (r *Reference) gatherLocked(request *changesRequest, members map[graphhistory.Ref]int) []changeEntry {
	var entries []changeEntry
	for ref := range members {
		if res := r.graph.resources[ref]; res != nil {
			entries = r.nodeChangesLocked(entries, res, request)
		}
		if set := r.graph.out[ref]; set != nil {
			entries = r.linkChangesLocked(entries, set, request, members)
		}
		entries = r.keyChangesLocked(entries, ref, request)
		if request.links || r.is(mutChangesKeyLinksUnasked) {
			entries = r.keyLinkChangesLocked(entries, ref, request, members)
		}
	}
	return entries
}

// keyChangesLocked adds the keys of one resource that began or ended in the window.
func (r *Reference) keyChangesLocked(entries []changeEntry, ref graphhistory.Ref, request *changesRequest) []changeEntry {
	set := r.graph.keys[ref]
	if set == nil || r.is(mutChangesNoKeys) {
		return entries
	}
	population := r.populationOfLocked(ref)
	for _, held := range set.all {
		if r.inWindow(held.from, request) {
			entries = append(entries, r.keyEntryLocked(held, held.from, graphhistory.ChangeAdded, population, request))
		}
		if held.to != 0 && r.inWindow(held.to, request) {
			entries = append(entries, r.keyEntryLocked(held, held.to, graphhistory.ChangeRemoved, population, request))
		}
	}
	return entries
}

func (r *Reference) keyEntryLocked(
	held *keyInterval, at int64, kind graphhistory.ChangeKind, population graphhistory.Population, request *changesRequest,
) changeEntry {
	return changeEntry{
		key: changeKey{
			at: at, class: classKey, kind: kindOrder(kind),
			tie: hashOf(held.holder.Type, held.holder.Scope, held.holder.Name, held.key.Kind, held.key.Value, held.key.Relationship),
		},
		node: emptyNodeChange(), link: emptyLinkChange(),
		keyChange: graphhistory.KeyChange{
			Kind: kind, At: instant(at), AtGap: instant(r.markLocked(population, at)), Ref: held.holder, Key: held.key, Depth: r.depth(request.depthOf(held.holder)),
		},
		population: population,
	}
}

func emptyNodeChange() graphhistory.NodeChange {
	return graphhistory.NodeChange{Kind: "", At: "", AtGap: "", Ref: graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""}, Incarnation: "", Depth: 0}
}

func emptyKeyChange() graphhistory.KeyChange {
	return graphhistory.KeyChange{
		Kind: "", At: "", AtGap: "", Ref: graphhistory.Ref{Environment: "", Type: "", Scope: "", Name: ""},
		Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""}, Depth: 0,
	}
}

// keyLinkChangesLocked adds the changes in the window of the links that keys made between a resource that refers and the resources that hold what it refers
// to, when the other end is among the members too and the caller may read both ends.
func (r *Reference) keyLinkChangesLocked(entries []changeEntry, ref graphhistory.Ref, request *changesRequest, members map[graphhistory.Ref]int) []changeEntry {
	if request.cache.window == nil {
		r.windowKeysLocked(request.cache, members)
	}
	for _, e := range r.keyLinksLocked(request.cache, nil, ref) {
		if e.holder != ref || !r.wantedLocked(request.relationships, e.relationship) {
			continue
		}
		if _, among := members[e.target]; !among {
			continue
		}
		if !r.is(mutLeakKeyLinks) && (!admits(request.allow, e.holder) || !admits(request.allow, e.target)) {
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

// nodeChangesLocked adds the changes of one resource in the window: a version that began is an addition when nothing stood before it, and
// a modification when it replaced a version that changed; a version that ended in any other way is a removal.
func (r *Reference) nodeChangesLocked(entries []changeEntry, res *resource, request *changesRequest) []changeEntry {
	for i, v := range res.versions {
		if r.inWindow(v.from, request) {
			kind := graphhistory.ChangeAdded
			if i > 0 && res.versions[i-1].reason == graphhistory.EndChanged && !r.is(mutChangesKindsBlurred) {
				kind = graphhistory.ChangeModified
			}
			entries = append(entries, r.nodeEntryLocked(res, v.from, kind, v.incarnation, request))
		}
		if v.to != 0 && v.reason != graphhistory.EndChanged && r.inWindow(v.to, request) {
			entries = append(entries, r.nodeEntryLocked(res, v.to, graphhistory.ChangeRemoved, v.incarnation, request))
		}
	}
	return entries
}

// depth is the distance that an entry of a read tells for a distance of the scope: the one of the scope, unless the reference is broken to tell none.
func (r *Reference) depth(of int) int {
	if r.is(mutChangesNoDepth) {
		return 0
	}
	return of
}

func (r *Reference) nodeEntryLocked(res *resource, at int64, kind graphhistory.ChangeKind, incarnation string, request *changesRequest) changeEntry {
	return changeEntry{
		key: changeKey{at: at, class: classNode, kind: kindOrder(kind), tie: hashOf(res.ref.Type, res.ref.Scope, res.ref.Name)},
		node: graphhistory.NodeChange{
			Kind: kind, At: instant(at), AtGap: instant(r.markLocked(res.population, at)), Ref: res.ref, Incarnation: incarnation, Depth: r.depth(request.depthOf(res.ref)),
		},
		link: emptyLinkChange(), keyChange: emptyKeyChange(), population: res.population,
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
			Relationship: "", Sense: "", Label: "", Attributes: nil, From: "", To: "", Via: nil,
		},
		Depth: 0,
	}
}

// linkChangesLocked adds the changes in the window of the relationships that one resource holds, when the other end is among the members
// too and the caller may read it.
func (r *Reference) linkChangesLocked(entries []changeEntry, set *edgeSet, request *changesRequest, members map[graphhistory.Ref]int) []changeEntry {
	for _, e := range set.all {
		if _, among := members[e.target]; !among || !r.wantedLocked(request.relationships, e.relationship) {
			continue
		}
		if !r.is(mutLeakChanges) && (!admits(request.allow, e.holder) || !admits(request.allow, e.target)) {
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

func (r *Reference) linkEntryLocked(e *edge, at int64, kind graphhistory.ChangeKind, request *changesRequest) changeEntry {
	link := slimLink(e)
	if r.is(mutEdgeAttributesInChanges) {
		link.Attributes = slices.Clone(e.attributes)
	}
	if r.is(mutChangesDropSense) {
		link.Sense = graphhistory.SenseForward
	}
	parts := []string{
		link.Source.Type, link.Source.Scope, link.Source.Name, link.Target.Type, link.Target.Scope, link.Target.Name, link.Relationship, link.Label,
		e.origin,
	}
	if e.via != nil {
		parts = append(parts, e.via.Rule, e.via.Value)
	}
	if e.sense != graphhistory.SenseForward {
		parts = append(parts, string(e.sense))
	}
	if e.serial != 0 && !r.is(mutEdgeAttributesTieIgnored) {
		// A private interval number keeps both changes pageable, even across
		// redaction, without retaining the facts or including them in a cursor.
		parts = append(parts, strconv.FormatUint(e.serial, 10))
	}
	if link.Source.Environment != link.Target.Environment {
		parts = append(parts, string(link.Source.Environment), string(link.Target.Environment))
	}
	population := r.populationOfLocked(e.holder)
	return changeEntry{
		key:  changeKey{at: at, class: classLink, kind: kindOrder(kind), tie: hashOf(parts...)},
		node: emptyNodeChange(), keyChange: emptyKeyChange(),
		link: graphhistory.LinkChange{
			Kind: kind, At: instant(at), AtGap: instant(r.markLocked(population, at)), Link: link, Depth: r.depth(request.linkDepthOf(e)),
		},
		population: population,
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
		result.Next = r.nextChangeKey(entries, request.limit).text(request.to)
	}
	for i := range page {
		switch page[i].key.class {
		case classLink:
			result.Links = append(result.Links, page[i].link)
		case classKey:
			result.Keys = append(result.Keys, page[i].keyChange)
		default:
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

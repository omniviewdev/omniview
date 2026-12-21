package graphquery

import (
	"cmp"
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// DiffRequest asks what differs between the state of one resource and its neighbours at one instant and their state at a later one.
type DiffRequest struct {
	// Target names the connection and the resource. The resource is required.
	Target Target `json:"target"`
	// Up and Down are how far to follow the edges around the resource, as a neighbourhood follows them: zero and zero is the resource alone.
	Up   int `json:"up"`
	Down int `json:"down"`
	// Relationships limits the edges followed. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// From is the earlier instant, and is required. To is the later, and now when empty. From is before To.
	From Instant `json:"from"`
	To   Instant `json:"to"`
	// Links says which of the links that keys make the diff follows: see [LinkMode] and [ChangesRequest.Links]. The default is strong. A link is in the diff as an edge is, added or removed by the same measure,
	// and says what made it; a resource that is live only has no history, so its links are left out and the coverage says which types were (see [Coverage.Left]). Only a window or the host follows links.
	Links LinkMode `json:"links,omitempty"`
	// Runs includes action runs that touched the resource or an admitted neighbour. Off by default.
	Runs bool `json:"runs,omitempty"`
	// TrimRuns requires keyed names and no private details even in a host window.
	TrimRuns bool `json:"trimRuns,omitempty"`
}

// Diff returns what differs between the state of a resource and its neighbours at one instant and their state at a later one: the net of the changes between them, as the entries
// of [Changes], without a page to follow. A resource is added when it exists at the later instant and did not at the earlier, removed when it existed at the earlier and does not at the later,
// and modified when it exists at both and differs; a relationship is added or removed by the same measure. A resource, or a relationship, that began and ended between the two instants is in
// no entry, and nor is one that changed and changed back. The neighbours are those of the resource at either instant, as for a read of changes. The entries hold the first of the differences in order of time,
// at most MaxChangeEntries, and the truncation says when more were left out. Every resource of the answer is admitted again for the caller before it is returned, and the answer is held
// to what was asked: an entry outside the window, or further from the resource than the request goes, or the change of a link that keys made that no rule in force makes or that was not asked for,
// fails the whole call. A request that follows links is answered as [Hub.Changes] answers one: the reach is widened to the connections that bear keys that the caller may read, each end of a link is admitted
// for the caller again (a refused difference is left out), the history's counts of the holders it cut are withheld, and the coverage names the types that are live only, whose links were left out.
//
// If requested, the answer carries up to MaxActionRuns recorded between the two instants, oldest first.
// RunTruncation reports any cuts of those runs or their links, separately from the differences.
func (h *Hub) Diff(ctx context.Context, principal invocation.Principal, request DiffRequest, opts ...Option) (Changes, error) {
	if err := validateDiff(&request); err != nil {
		return Changes{}, err
	}
	c, err := h.open(ctx, OperationDiff, principal, request.Target, opts)
	if err != nil {
		return Changes{}, err
	}
	if c.beginLinks(ctx, request.Links, request.Relationships); c.link != nil {
		if err = c.reachLinked(ctx); err != nil {
			return Changes{}, err
		}
	}
	var guard runGuard
	if request.Runs {
		if guard, err = c.beginRunRead(); err != nil {
			return Changes{}, err
		}
	}
	query := graphhistory.DiffQuery{
		Root: c.root, Up: request.Up, Down: request.Down, Relationships: request.Relationships, Links: c.link != nil, Weak: c.link.weak(),
		From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Allow: c.reach.Allow(),
	}
	scope := c.changeScope(nil)
	walk := graphhistory.ChangesQuery{
		Root: query.Root, Up: query.Up, Down: query.Down, Relationships: query.Relationships, Links: query.Links, Weak: query.Weak,
		From: query.From, To: query.To, Limit: 0, Cursor: "", Allow: query.Allow,
	}
	// DiffQuery can exclude populations before its fan-out and row limits, but not individual
	// members. Walk the two snapshots independently first and ask only for admitted populations.
	if query.Links && !c.wholeReach(ctx) {
		scope.depth = map[graphhistory.Ref]int{query.Root: 0}
		var bounds graphhistory.ChangesResult
		if err = scope.prepare(ctx, &walk, &bounds, true); err != nil {
			return Changes{}, err
		}
		query.Allow = scope.runPopulations()
		if !emptyWindow(query.From, walk.To) {
			query.To = walk.To
		}
	}
	out, err := h.reader.Diff(ctx, query)
	if err != nil {
		return Changes{}, c.words(ctx, err)
	}
	if err = checkDiff(&query, &out); err != nil {
		return Changes{}, err
	}
	for _, at := range [...]graphhistory.Instant{query.From, query.To} {
		if err = h.checkRoot(ctx, query.Root, request.Target.Reference, query.Allow, at, out.Settled); err != nil {
			return Changes{}, c.words(ctx, err)
		}
	}
	end := cmp.Or(query.To, graphhistory.Instant(settledOf(out.Settled)))
	withRuns := request.Runs && !emptyWindow(query.From, end)
	changes := graphhistory.ChangesResult{
		Nodes: out.Nodes, Links: out.Links, Keys: nil, Next: "", Coverage: out.Coverage, Truncation: out.Truncation, LinkCuts: out.LinkCuts, Settled: out.Settled,
	}
	walk.To = end
	if err = scope.prepare(ctx, &walk, &changes, withRuns); err != nil {
		return Changes{}, err
	}
	if err = scope.admit(ctx, &changes); err != nil {
		return Changes{}, err
	}
	if scope.depth != nil {
		scope.visibleDiff(&changes)
	}
	var answer Changes
	if answer.Nodes, err = c.nodeChangesOf(ctx, changes.Nodes); err != nil {
		return Changes{}, err
	}
	if answer.Edges, err = c.edgeChangesOf(ctx, changes.Links, c.link != nil); err != nil {
		return Changes{}, err
	}
	if answer.Page, err = c.pageOf("", changes.Coverage, changes.Truncation, changes.Settled); err != nil {
		return Changes{}, err
	}
	if c.link != nil {
		c.linkCoverage(&answer.Coverage, false, true)
	}
	if withRuns {
		feed, readErr := scope.runPage(ctx, graphhistory.PopulationActionRunsQuery{
			Populations: scope.runPopulations(), From: query.From, To: end, Limit: MaxActionRuns, Cursor: "", Allow: query.Allow,
		}, 0)
		if readErr != nil {
			return Changes{}, readErr
		}
		detail := DetailTrimmed
		if !request.TrimRuns {
			detail = h.actionDetail(ctx, principal, optionsOf(opts).detail)
		}
		if err = c.addRuns(ctx, &answer, &feed, detail); err != nil {
			return Changes{}, err
		}
	}
	if request.Runs {
		if err = guard.finish(ctx); err != nil {
			return Changes{}, err
		}
	}
	return answer, nil
}

// An unpageable difference may already have lost rows to refused members of a retained
// population. Do not promise completeness, report a hidden cut or use a refused shortcut.
func (s *changeScope) visibleDiff(changes *graphhistory.ChangesResult) {
	changes.Coverage.Partial = true
	changes.Settled = ""
	changes.Truncation.Causes = slices.DeleteFunc(changes.Truncation.Causes, func(cause graphhistory.Cause) bool {
		return cause == graphhistory.CauseRows || cause == graphhistory.CauseDepth
	})
	changes.Truncation.Truncated = len(changes.Truncation.Causes) != 0
	for i := range changes.Nodes {
		change := &changes.Nodes[i]
		change.Depth = s.depth[change.Ref]
	}
	for i := range changes.Links {
		change := &changes.Links[i]
		change.Depth = nearerDepth(s.depth[change.Link.Source], s.depth[change.Link.Target])
	}
}

// Distances are signed; a tie goes to the downward walk.
func nearerDepth(a, b int) int {
	if max(a, -a) < max(b, -b) {
		return a
	}
	if max(a, -a) == max(b, -b) {
		return max(a, b)
	}
	return b
}

// validateDiff checks what a diff asks before the host is asked about it: a resource, how far around it, and two instants of which the earlier is named.
func validateDiff(request *DiffRequest) error {
	if err := ValidateTarget(request.Target, TargetResource); err != nil {
		return err
	}
	if !request.Links.Valid() {
		return Invalid("A diff follows links in the mode off, strong or all.")
	}
	if err := validateWalk(request.Up, request.Down, request.Relationships); err != nil {
		return err
	}
	if from, err := graphhistory.Instant(request.From).Micros(); err != nil || from == 0 {
		return Invalid("A diff compares an instant, in microseconds since the epoch, with a later one.")
	}
	return validateWindow(request.From, request.To)
}

// checkDiff refuses an answer to a diff that holds what was not asked: an entry at an instant outside the window it was asked about, or at a distance from the resource that the walk it
// was asked for does not reach, a change of a resource or of a link that is none of the kinds of a difference, the change of a link that keys made, or more than the page holds. The
// history is not trusted to have kept to what it was asked. A resource outside the list is refused where it is named.
func checkDiff(asked *graphhistory.DiffQuery, out *graphhistory.DiffResult) error {
	if err := checkBounds(len(out.Nodes)+len(out.Links)+len(out.Keys), MaxChangeEntries, out.Coverage, asked.Allow); err != nil {
		return err
	}
	if !asked.Links && len(out.LinkCuts) != 0 {
		return answeredWrongly("Graph history counted links that were not asked for.")
	}
	from, _ := asked.From.Micros()
	to, _ := asked.To.Micros()
	for i := range out.Nodes {
		entry := &out.Nodes[i]
		if !inWindow(entry.At, from, to) || !diffDepth(asked, entry.Depth, entry.Ref == asked.Root) || !isDifference(entry.Kind, true) {
			return answeredWrongly("Graph history returned a difference that was not asked for.")
		}
	}
	for i := range out.Links {
		entry := &out.Links[i]
		if !inWindow(entry.At, from, to) || !diffLink(asked, entry) || !isDifference(entry.Kind, false) {
			return answeredWrongly("Graph history returned a difference that was not asked for.")
		}
	}
	for i := range out.Keys {
		entry := &out.Keys[i]
		if !inWindow(entry.At, from, to) || !diffDepth(asked, entry.Depth, entry.Ref == asked.Root) || !isDifference(entry.Kind, false) {
			return answeredWrongly("Graph history returned a difference that was not asked for.")
		}
	}
	return nil
}

// inWindow says whether the instant of a difference lies after the earlier instant of a diff and, when the diff names a later one, no later than it: the state at the earlier instant ended,
// or the state at the later one began, after the earlier instant and not after the later.
func inWindow(at graphhistory.Instant, from, to int64) bool {
	micros, err := at.Micros()
	return err == nil && micros > from && (to == 0 || micros <= to)
}

// diffDepth binds depth zero to the root. Links take the depth of their nearer end.
func diffDepth(asked *graphhistory.DiffQuery, depth int, atRoot bool) bool {
	return (depth == 0) == atRoot && withinWalk(depth, asked.Up, asked.Down)
}

func diffLink(asked *graphhistory.DiffQuery, entry *graphhistory.LinkChange) bool {
	source, target := entry.Link.Source == asked.Root, entry.Link.Target == asked.Root
	if asked.Up == 0 && asked.Down == 0 && (!source || !target) {
		return false
	}
	return diffDepth(asked, entry.Depth, source || target) &&
		(len(asked.Relationships) == 0 || slices.Contains(asked.Relationships, entry.Link.Relationship))
}

// isDifference says whether a kind is one that a difference has: a resource is added, removed or modified, and a relationship is added or removed, and has no other form.
func isDifference(kind graphhistory.ChangeKind, resource bool) bool {
	switch kind {
	case graphhistory.ChangeAdded, graphhistory.ChangeRemoved:
		return true
	case graphhistory.ChangeModified:
		return resource
	}
	return false
}

package graphquery

import (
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
}

// Diff returns what differs between the state of a resource and its neighbours at one instant and their state at a later one: the net of the changes between them, as the entries
// of [Changes], without a page to follow. A resource is added when it exists at the later instant and did not at the earlier, removed when it existed at the earlier and does not at the later,
// and modified when it exists at both and differs; a relationship is added or removed by the same measure. A resource, or a relationship, that began and ended between the two instants is in
// no entry, and nor is one that changed and changed back. The neighbours are those of the resource at either instant, as for a read of changes. The entries hold the first of the differences in order of time,
// at most MaxChangeEntries, and the truncation says when more were left out. Every resource of the answer is admitted again for the caller before it is returned, and the answer is held
// to what was asked: an entry outside the window, or further from the resource than the request goes, or the change of a link that keys made, fails the whole call.
//
// The answer carries the runs of actions recorded between the two instants that touched the resource or a neighbour it has at either, the first MaxActionRuns of them, oldest first, told as
// a read of changes tells them: the truncation says when more were left out, and only a person at a window of the host, asking for it, is told the whole of a run (see [WithDetail]).
func (h *Hub) Diff(ctx context.Context, principal invocation.Principal, request DiffRequest, opts ...Option) (Changes, error) {
	if err := validateDiff(&request); err != nil {
		return Changes{}, err
	}
	c, err := h.open(ctx, OperationDiff, principal, request.Target, opts)
	if err != nil {
		return Changes{}, err
	}
	query := graphhistory.DiffQuery{
		Root: c.root, Up: request.Up, Down: request.Down, Relationships: request.Relationships, Links: false, Weak: false,
		From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Allow: c.reach.Allow(),
	}
	out, err := h.reader.Diff(ctx, query)
	if err != nil {
		return Changes{}, c.words(ctx, err)
	}
	if err = checkDiff(&query, &out); err != nil {
		return Changes{}, err
	}
	nodes, err := c.nodeChangesOf(ctx, out.Nodes)
	if err != nil {
		return Changes{}, err
	}
	edges, err := c.edgeChangesOf(ctx, out.Links, false)
	if err != nil {
		return Changes{}, err
	}
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return Changes{}, err
	}
	runs, err := c.diffRuns(ctx, &query, out.Settled, h.actionDetail(ctx, principal, optionsOf(opts).detail), &page.Truncation)
	if err != nil {
		return Changes{}, err
	}
	return Changes{Page: page, Nodes: nodes, Edges: edges, Runs: runs}, nil
}

// validateDiff checks what a diff asks before the host is asked about it: a resource, how far around it, and two instants of which the earlier is named.
func validateDiff(request *DiffRequest) error {
	if err := ValidateTarget(request.Target, TargetResource); err != nil {
		return err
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
	if len(out.LinkCuts) != 0 {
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

package graphquery

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The window of a read of changes. A read of changes returns two kinds of change in one order: the changes of resources, which the history keeps as a feed of its own, and the runs of
// the actions that touched those resources, which it keeps as another, each with a cursor of its own. A page of the read is a stretch of the order of the window, set by the instant of each
// entry and, among the entries of one instant, by the changes in the history's cursor order before the runs in order of their identifiers,
// so that a window read page by page, to the last, holds every entry once and in order. The cursor of a page binds
// both cursors of the history, with the end of the window that the first page fixed and the reach the window began under, and it is the hub's own, sealed for the caller and the request it
// continues, like every other.
//
// What the caller is told is held to what the caller may read before anything is cut, counted or paged: the changes of a read around one resource come from the same page as a read of
// changes always was (see [changeScope.visiblePage]), and any requested runs are held to the same resources (see [changeScope.runPage]).

// WithDetail says how much of an action run the host asks the runs of a read of changes, or of a diff, to tell. The whole of it is for a person at a window of the host, which the hub
// holds every read to (see [Hub.actionDetail]) whatever is asked; without this option a run is told trimmed.
func WithDetail(detail Detail) Option {
	return func(o *options) { o.detail = detail }
}

// populations says that the request reads the populations of connections, and not the neighbourhood of one resource.
func (r *ChangesRequest) populations() bool { return r.Target.Reference == nil }

// validate refuses a request that names a resource and connections, or neither of the two, a walk that is too deep, a mode of links that is none, a window that does not start before it
// ends and a page that is over the bounds of the call.
func (r *ChangesRequest) validate() error {
	scope := r.validateAround
	if r.populations() {
		scope = r.validatePopulations
	}
	if err := scope(); err != nil {
		return err
	}
	if err := validateWindow(r.From, r.To); err != nil {
		return err
	}
	return validateChangesPage(r.Limit, r.Cursor)
}

// ValidateChanges applies the hub's request checks before a view admits any of the named connections or takes a watch.
func ValidateChanges(request ChangesRequest) error { return request.validate() }

// validatePopulations checks a request of populations: it names its connections, and no resource, depth, relationship or links, which only a read around a resource has.
func (r *ChangesRequest) validatePopulations() error {
	if r.Target.PluginID != "" || r.Target.Route.Connection != "" || r.Up != 0 || r.Down != 0 || len(r.Relationships) != 0 || r.Links != "" {
		return Invalid("A read of populations names its connections in Connections, and no resource, depth, relationship or links.")
	}
	return (&WatchChanges{Connections: r.Connections, Root: nil}).validate()
}

// validateAround checks a request around one resource: it names the resource and no connections, a walk that is not too deep and a mode of links that is one.
func (r *ChangesRequest) validateAround() error {
	if len(r.Connections) != 0 {
		return Invalid("A read of changes names one resource or connections, and not both.")
	}
	if err := ValidateTarget(r.Target, TargetResource); err != nil {
		return err
	}
	if err := validateWalk(r.Up, r.Down, r.Relationships); err != nil {
		return err
	}
	if !r.Links.Valid() {
		return Invalid("Changes follow links in the mode off, strong or all.")
	}
	return nil
}

// validateChangesPage checks the size of a page of changes and its cursor, which holds the cursors of two feeds of the history.
func validateChangesPage(limit int, cursor string) error {
	if limit < 0 || limit > MaxChangeEntries {
		return Invalid("The page size is over the limit of the call.")
	}
	if len(cursor) > MaxWatchCursorBytes || !utf8.ValidString(cursor) {
		return Invalid("The cursor is not one this call gave.")
	}
	return nil
}

// bindChanges includes the page size and the choice of feeds and detail in the cursor.
func (r *ChangesRequest) bindChanges(f *fields) *fields {
	f.flag(r.populations())
	if r.populations() {
		f.selections(r.Connections)
	} else {
		f.target(&r.Target).count(r.Up).count(r.Down).list(r.Relationships)
	}
	return f.text(string(r.From), string(r.To), string(r.Links)).count(r.Limit).flag(r.Runs).flag(r.TrimRuns)
}

// changesWindow is the state of one page of a read of changes.
type changesWindow struct {
	c       *call
	request *ChangesRequest
	// position is where the window stands: the cursors of its two feeds, and the end its first page fixed.
	position watchPosition
	scope    changeScope
	detail   Detail
}

// An agent must be able to read something before it can learn whether its cursor
// opens. Every other caller still opens the cursor before computing a reach.
func (h *Hub) openWindow(ctx context.Context, principal invocation.Principal, request *ChangesRequest, opts []Option) (*changesWindow, error) {
	if err := h.admits(ctx, principal, OperationChanges); err != nil {
		return nil, err
	}
	chosen := optionsOf(opts)
	if request.populations() {
		chosen.targets = append(chosen.targets, (&WatchChanges{Connections: request.Connections, Root: nil}).targets()...)
	}
	if !request.populations() && !h.linkCaller(ctx, principal) {
		request.Links = LinksOff
	}
	c := h.begin(OperationChanges, principal, request.Target, chosen)
	c.bound = request.bindChanges(c.request()).digest()
	position := positionAfter(graphhistory.Instant(request.From), 0)
	agent := principal.Kind() == invocation.KindAgent
	var err error
	if !agent && request.Cursor != "" {
		if position, err = c.openPosition(request.Cursor); err != nil {
			return nil, err
		}
	}
	why, err := c.admitReach(ctx)
	if err != nil {
		return nil, err
	}
	if request.populations() {
		selection := WatchChanges{Connections: request.Connections, Root: nil}
		reach, narrowErr := selection.narrowed(c.reach)
		if narrowErr != nil {
			return nil, c.words(ctx, narrowErr)
		}
		if why == access.Reads && len(reach.Allow()) == 0 {
			if agent {
				return nil, historyForbidden()
			}
			why = access.NeverRecorded
		}
		c.useReach(reach)
	}
	if agent && request.Cursor != "" {
		if position, err = c.openPosition(request.Cursor); err != nil {
			return nil, err
		}
	}
	if err = c.serveReach(ctx, why); err != nil {
		var none noRecordError
		if errors.As(err, &none) {
			return nil, none.words
		}
		return nil, err
	}
	// A read that names connections and finds recording off for every one of them has nothing the history can serve, as a read of one connection with recording off has none.
	recording := func(connection WatchConnection) bool {
		return h.gate.Enabled(connection.PluginID, connection.Connection)
	}
	if !agent && request.populations() && len(request.Connections) > 0 && !slices.ContainsFunc(request.Connections, recording) {
		return nil, c.words(ctx, graphhistory.Unavailable(graphhistory.ReasonOff))
	}
	if !request.populations() {
		c.beginLinks(ctx, request.Links, request.Relationships)
		if c.link != nil {
			if err := c.reachLinked(ctx); err != nil {
				return nil, err
			}
		}
	}
	signature := h.watches.signatureOf(c.reach.Allow())
	switch {
	case request.Cursor == "":
		position.reach = signature
	case position.reach != signature:
		return nil, connectionChanged()
	}
	w := &changesWindow{c: c, request: request, position: position, scope: c.changeScope(nil), detail: DetailTrimmed}
	if !request.Runs {
		w.position.runs = feedAfter("")
	} else if !request.TrimRuns {
		w.detail = h.actionDetail(ctx, principal, chosen.detail)
	}
	return w, nil
}

// end is the end of the window: the one the request names, and, when it names none, the one its first page fixed.
func (w *changesWindow) end() graphhistory.Instant {
	return graphhistory.Instant(cmp.Or(w.request.To, Instant(w.position.end)))
}

// changeFeed is a page of the feed of the changes of resources, with the instant of each of its entries.
type changeFeed struct {
	read bool
	out  graphhistory.ChangesResult
	// times are the instants of visible entries in microseconds; last is the latest of them.
	times []int64
	last  int64
}

// runFeed ends at the page limit, the scan budget, or the instant where changes must go first.
type runFeed struct {
	read     bool
	out      graphhistory.PopulationActionRunsResult
	last     int64
	deferred bool
	scanned  bool
}

// stamp reads the instant of each entry of the page. An entry with no instant is the history's fault.
func (f *changeFeed) stamp() error {
	f.times, f.last = make([]int64, 0, changeCount(&f.out)), 0
	add := func(at graphhistory.Instant) error {
		micros, err := at.Micros()
		if err != nil || micros == 0 {
			return errInvalidChanges()
		}
		f.times = append(f.times, micros)
		f.last = max(f.last, micros)
		return nil
	}
	for i := range f.out.Nodes {
		if err := add(f.out.Nodes[i].At); err != nil {
			return err
		}
	}
	for i := range f.out.Links {
		if err := add(f.out.Links[i].At); err != nil {
			return err
		}
	}
	return nil
}

func errInvalidChanges() error {
	return resourcev2.NewError("INTERNAL", "Graph history returned changes that cannot be placed in order.")
}

// countThrough says how many of the instants are at or before an instant.
func countThrough(times []int64, at int64) int {
	count := 0
	for _, time := range times {
		if time <= at {
			count++
		}
	}
	return count
}

func (w *changesWindow) query(limit int, cursor string) graphhistory.ChangesQuery {
	return graphhistory.ChangesQuery{
		Root: w.c.root, Up: w.request.Up, Down: w.request.Down, Relationships: w.request.Relationships, Links: w.c.link != nil, Weak: w.c.link.weak(),
		From: graphhistory.Instant(w.request.From), To: w.end(), Limit: limit, Cursor: cursor, Allow: w.c.reach.Allow(),
	}
}

func (w *changesWindow) readChangeFeed(ctx context.Context, limit int, first bool) (changeFeed, error) {
	query := w.query(limit, w.position.nodes.cursor)
	out, err := w.c.readChanges(ctx, query)
	if err != nil {
		return changeFeed{}, err
	}
	if first && query.To == "" {
		if out, err = w.pinEnd(ctx, query, out); err != nil {
			return changeFeed{}, err
		}
		query.To = w.end()
	}
	// Only the first window page chooses a snapshot. A prefix reread and a page
	// containing runs alone may both have an empty change cursor without being first.
	if first && !w.request.populations() {
		if err = w.c.hub.checkRoot(ctx, query.Root, w.c.target.Reference, query.Allow, query.To, out.Settled); err != nil {
			return changeFeed{}, w.c.changeError(ctx, err)
		}
	}
	out, err = w.scope.visiblePage(ctx, query, out, w.request.Runs && !emptyWindow(query.From, query.To))
	if err != nil {
		return changeFeed{}, err
	}
	feed := changeFeed{read: true, out: out, times: nil, last: 0}
	if w.position.runs.state != feedDone {
		err = feed.stamp()
	}
	return feed, err
}

// Only the first page may choose an end. If it lacks a watermark, get one for this
// reach and restart the read at that explicit end before issuing either feed's cursor.
func (w *changesWindow) pinEnd(ctx context.Context, query graphhistory.ChangesQuery, out graphhistory.ChangesResult) (graphhistory.ChangesResult, error) {
	w.position.end = graphhistory.Instant(settledOf(out.Settled))
	if w.position.end != "" || !w.request.Runs {
		return out, nil
	}
	end, err := w.c.hub.settledFor(ctx, query.Allow)
	if err != nil {
		return graphhistory.ChangesResult{}, err
	}
	if end == "" {
		if end, err = w.c.runWatermark(ctx, query.Allow); err != nil {
			return graphhistory.ChangesResult{}, err
		}
	}
	if end == "" {
		return graphhistory.ChangesResult{}, resourcev2.NewError("UNAVAILABLE", "Graph history cannot fix the end of this window.")
	}
	w.position.end = end
	if emptyWindow(query.From, end) {
		out.Settled = end
		return out, nil
	}
	query.To = end
	return w.c.readChanges(ctx, query)
}

// A change at the instant of the last change of a non-final page may still follow it.
// Hold back runs at that instant until the changes are complete. Conversely, if runs
// fill their page first, keep changes only through the last run we can return.
func (w *changesWindow) page(ctx context.Context) (Changes, error) {
	pos := &w.position
	limit := cmp.Or(w.request.Limit, graphhistory.DefaultChangeEntries)
	var changes changeFeed
	var runs runFeed
	var err error
	if pos.nodes.state != feedDone {
		if changes, err = w.readChangeFeed(ctx, limit, w.request.Cursor == ""); err != nil {
			return Changes{}, err
		}
	}
	if pos.runs.state != feedDone && emptyWindow(pos.after, w.end()) {
		pos.runs = feedAfter("")
	}
	if pos.runs.state == feedDone {
		w.advanceChanges(&changes)
		return w.answer(ctx, &changes, &runs)
	}
	query := w.query(limit, pos.nodes.cursor)
	if err = w.scope.prepare(ctx, &query, &changes.out, true); err != nil {
		return Changes{}, err
	}
	before := int64(0)
	if changes.out.Next != "" {
		if changes.last == 0 {
			// The scan found no visible change. Advance it before placing any runs.
			w.advanceChanges(&changes)
			return w.answer(ctx, &changes, &runs)
		}
		before = changes.last
	}
	runs, err = w.scope.runPage(ctx, graphhistory.PopulationActionRunsQuery{
		Populations: w.scope.runPopulations(), From: query.From, To: query.To, Limit: min(limit, MaxActionRuns), Cursor: pos.runs.cursor, Allow: query.Allow,
	}, before)
	if err != nil {
		return Changes{}, err
	}
	if !runs.deferred || runs.out.Next != "" {
		pos.runs = feedAfter(runs.out.Next)
	}
	keep := len(changes.times)
	if !runs.deferred && runs.out.Next != "" {
		keep = countThrough(changes.times, runs.last)
	}
	if changes, err = w.keepChanges(ctx, changes, keep, limit); err != nil {
		return Changes{}, err
	}
	return w.answer(ctx, &changes, &runs)
}

// keepChanges reduces the page of changes to its first keep entries by reading it again with that limit: the history gives the cursor that goes on after them. A page of which none is
// kept is not taken at all, and the window goes on from where the page was read.
func (w *changesWindow) keepChanges(ctx context.Context, feed changeFeed, keep, limit int) (changeFeed, error) {
	switch {
	case !feed.read || keep == len(feed.times):
		w.advanceChanges(&feed)
		return feed, nil
	case keep == 0:
		// Nothing of the page is kept: the window goes on from where the page was read, which is where it stands.
		var empty graphhistory.ChangesResult
		empty.Settled = feed.out.Settled
		feed.out = empty
		return feed, nil
	}
	again, err := w.readChangeFeed(ctx, min(keep, limit), false)
	if err != nil {
		return changeFeed{}, err
	}
	if len(again.times) != keep || again.out.Next == "" {
		return changeFeed{}, resourcev2.NewError("INTERNAL", "Graph history returned a page that is not the one it returned before.")
	}
	w.advanceChanges(&again)
	return again, nil
}

// feedAfter is where a feed stands after a page that was kept whole: at the cursor that goes on, or at its end.
func feedAfter(next string) feedPosition {
	if next == "" {
		return feedPosition{state: feedDone, cursor: ""}
	}
	return feedPosition{state: feedMore, cursor: next}
}

func (w *changesWindow) advanceChanges(feed *changeFeed) {
	if feed.read {
		w.position.nodes = feedAfter(feed.out.Next)
	}
}

// settled is the instant a page is complete up to: the end of its window and, for a window that has none of its own, the least of what the feeds that the page read say, so that the window
// that follows begins at it whichever page it is told by. The history saying none, or a window with no end, says none.
func (w *changesWindow) settled(changes *changeFeed, runs *runFeed) graphhistory.Instant {
	var said []graphhistory.Instant
	if w.request.To == "" {
		said = append(said, w.end())
	}
	if changes.read {
		said = append(said, changes.out.Settled)
	}
	if runs.read {
		said = append(said, runs.out.Settled)
	}
	if len(said) == 0 {
		return ""
	}
	settled := said[0]
	for _, one := range said[1:] {
		settled = earliest(settled, one)
	}
	return settled
}

// answer names what the page holds in the caller's terms, admitting each resource again, and seals the cursor that goes on.
func (w *changesWindow) answer(ctx context.Context, changes *changeFeed, runs *runFeed) (Changes, error) {
	c := w.c
	next := ""
	if w.position.nodes.state != feedDone || w.position.runs.state != feedDone {
		next = c.sealPosition(&w.position)
	}
	page, err := c.pageOfSealed(next, changes.out.Coverage, changes.out.Truncation, w.settled(changes, runs))
	if err != nil {
		return Changes{}, err
	}
	nodes, err := c.nodeChangesOf(ctx, changes.out.Nodes)
	if err != nil {
		return Changes{}, err
	}
	edges, err := c.edgeChangesOf(ctx, changes.out.Links, c.link != nil)
	if err != nil {
		return Changes{}, err
	}
	if c.link != nil && changes.read {
		c.linkCoverage(&page.Coverage, false, true)
	}
	var answer Changes
	answer.Page, answer.Nodes, answer.Edges = page, nodes, edges
	if c.principal.Kind() == invocation.KindAgent && next == "" && w.request.To == "" {
		request := w.request
		changes := WatchChanges{Connections: request.Connections, Root: nil}
		if !request.populations() {
			changes.Root = &WatchRoot{Target: request.Target, Up: request.Up, Down: request.Down, Relationships: request.Relationships, Links: false}
		}
		watch := c.hub.watchCall(c.principal, &changes, changes.targets())
		answer.Position = FollowPosition{bound: watch.bound, op: OperationChanges, start: w.position, paged: false}
		answer.Position.start.grants = c.grants
	}
	if runs.read {
		if err = c.addRuns(ctx, &answer, runs, w.detail); err != nil {
			return Changes{}, err
		}
	}
	return answer, nil
}

package graphquery

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The window of a read of changes. A read of changes returns two kinds of change in one order: the changes of resources, which the history keeps as a feed of its own, and the runs of
// the actions that touched those resources, which it keeps as another, each with a cursor of its own. A page of the read is a stretch of the order of the window, set by the instant of each
// entry and, among the entries of one instant, by the changes before the runs (the changes of resources, then those of relationships, as the history orders them, and the changes of the
// links that keys make among them) and then by the identifier of the run, so that a window read page by page, to the last, holds every entry once and in order. The cursor of a page binds
// both cursors of the history, with the end of the window that the first page fixed and the reach the window began under, and it is the hub's own, sealed for the caller and the request it
// continues, like every other.
//
// What the caller is told is held to what the caller may read before anything is cut, counted or paged: the changes of a read around one resource come from the same page as a read of
// changes always was (admission before paging, the links that keys make, the check of every depth: see [call.changePage]), and the runs are held to the resources the changes are of and to
// no others (see [runsRead]). A page is cut by what it holds and never by what it leaves out, so that a resource the caller may not read changes nothing of what a page holds or where it ends.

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

// bindChanges adds the fields of the request that the cursors of the read are bound to: the form of the read, what it is of, the links it follows and its window. The size of a page is no
// part of it, so that a window may read the next page with another.
func (r *ChangesRequest) bindChanges(f *fields) *fields {
	f.flag(r.populations())
	if r.populations() {
		f.count(len(r.Connections))
		for i := range r.Connections {
			f.text(r.Connections[i].PluginID, r.Connections[i].Connection).list(r.Connections[i].Types)
		}
	} else {
		f.target(&r.Target).count(r.Up).count(r.Down).list(r.Relationships)
	}
	return f.text(string(r.From), string(r.To), string(r.Links))
}

// changesWindow is the state of one page of a read of changes.
type changesWindow struct {
	c       *call
	request *ChangesRequest
	// position is where the window stands: the cursors of its two feeds, and the end its first page fixed.
	position watchPosition
	// runs reads the runs of the window.
	runs runsRead
}

// openWindow starts a read of changes: the call must be the caller's and the cursor it sends is opened first, before the history or the host is asked anything, then the reach of the call
// is computed and checked, widened to the connections that bear keys when the read follows links, and a window that goes on under another reach than the one it began under is told
// that the connection changed.
func (h *Hub) openWindow(ctx context.Context, principal invocation.Principal, request *ChangesRequest, opts []Option) (*changesWindow, error) {
	if err := h.admits(ctx, principal); err != nil {
		return nil, err
	}
	chosen := optionsOf(opts)
	if request.populations() {
		chosen.targets = append(chosen.targets, (&WatchChanges{Connections: request.Connections, Root: nil}).targets()...)
	}
	c := h.begin(OperationChanges, principal, request.Target, chosen)
	c.bound = request.bindChanges(c.request()).digest()
	position := positionAfter(graphhistory.Instant(request.From), 0)
	if request.Cursor != "" {
		var err error
		if position, err = c.openPosition(request.Cursor); err != nil {
			return nil, err
		}
	}
	if err := c.reachable(ctx); err != nil {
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
	if request.populations() && len(request.Connections) > 0 && !slices.ContainsFunc(request.Connections, recording) {
		return nil, c.words(ctx, graphhistory.Unavailable(graphhistory.ReasonOff))
	}
	if !request.populations() {
		c.beginLinks(request.Links, request.Relationships)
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
	w := &changesWindow{c: c, request: request, position: position, runs: runsRead{c: c, around: nil, from: graphhistory.Instant(request.From), detail: h.actionDetail(ctx, principal, chosen.detail), scope: nil}}
	if !request.populations() {
		w.runs.around = &runsAround{root: c.root, up: request.Up, down: request.Down, relationships: request.Relationships}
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
	// times are the instants of the entries, in microseconds, the nodes then the links and then the keys, and last is the latest of them: zero for a page with none.
	times []int64
	last  int64
}

// runFeed is a page of the feed of runs, with the instant each was recorded at.
type runFeed struct {
	read  bool
	out   graphhistory.PopulationActionRunsResult
	times []int64
	last  int64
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
	for i := range f.out.Keys {
		if err := add(f.out.Keys[i].At); err != nil {
			return err
		}
	}
	return nil
}

func (f *runFeed) stamp() error {
	f.times, f.last = make([]int64, 0, len(f.out.Runs)), 0
	for i := range f.out.Runs {
		micros, err := f.out.Runs[i].Recorded.Micros()
		if err != nil || micros == 0 {
			return errInvalidChanges()
		}
		f.times = append(f.times, micros)
		f.last = max(f.last, micros)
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

// readChangeFeed reads a page of the feed of the changes of resources, at most limit of them after the place a cursor names: those around the resource, through the page that every read
// of them is made through (admission before paging, the links that keys make and the depth of each entry), or those of the populations of the call. What comes back is held to the bounds the
// history was asked to keep to, and a cursor that goes nowhere or cannot be shown is its fault.
func (w *changesWindow) readChangeFeed(ctx context.Context, limit int, cursor string) (changeFeed, error) {
	c := w.c
	allow := c.reach.Allow()
	from, to := graphhistory.Instant(w.request.From), w.end()
	var out graphhistory.ChangesResult
	var err error
	if w.request.populations() {
		out, err = c.hub.reader.PopulationChanges(ctx, graphhistory.PopulationChangesQuery{Populations: allow, From: from, To: to, Limit: limit, Cursor: cursor, Allow: allow})
		if err != nil {
			return changeFeed{}, c.words(ctx, err)
		}
		if out.Next != "" && (out.Next == cursor || len(out.Next) > graphhistory.MaxCursorBytes || !utf8.ValidString(out.Next)) {
			return changeFeed{}, resourcev2.NewError("INTERNAL", "Graph history returned an invalid change cursor.")
		}
		err = checkChangePage(&out, limit, allow, 0, 0)
	} else {
		out, err = c.changePage(ctx, graphhistory.ChangesQuery{
			Root: c.root, Up: w.request.Up, Down: w.request.Down, Relationships: w.request.Relationships, Links: c.link != nil, Weak: c.link.weak(),
			From: from, To: to, Limit: limit, Cursor: cursor, Allow: allow,
		}, nil)
	}
	if err != nil {
		return changeFeed{}, err
	}
	feed := changeFeed{read: true, out: out, times: nil, last: 0}
	return feed, feed.stamp()
}

// page reads one page of the window. It reads a page of each feed that is not read to its end, and keeps of them the stretch of the order that both are complete for: the changes of the
// page are all of those the history returned, and the runs are those before the instant of its last change, for a change at that instant may be followed by others, which come before
// every run of it; when the feed of runs has more, the changes are those up to the instant of its last run. What is not kept is read again by the page that follows, from the cursor the
// feed was read from, with a page of just what was kept to get the cursor that goes on after it.
func (w *changesWindow) page(ctx context.Context) (Changes, error) {
	pos := &w.position
	limit := cmp.Or(w.request.Limit, graphhistory.DefaultChangeEntries)
	var changes changeFeed
	var runs runFeed
	var err error
	if pos.nodes.state != feedDone {
		if changes, err = w.readChangeFeed(ctx, limit, pos.nodes.cursor); err != nil {
			return Changes{}, err
		}
		// A window with no end of its own ends where the history says its first page is complete up to, and both feeds are read up to it from here on.
		if w.request.To == "" && pos.end == "" {
			pos.end = graphhistory.Instant(settledOf(changes.out.Settled))
		}
	}
	if pos.runs.state != feedDone {
		if runs, err = w.runs.page(ctx, w.end(), min(limit, MaxActionRuns), pos.runs.cursor); err != nil {
			return Changes{}, err
		}
	}
	changesKept, runsKept := w.cut(&changes, &runs)
	if changes, err = w.keepChanges(ctx, changes, changesKept, limit); err != nil {
		return Changes{}, err
	}
	if runs, err = w.keepRuns(ctx, runs, runsKept); err != nil {
		return Changes{}, err
	}
	return w.answer(ctx, &changes, &runs)
}

// cut says how many entries of each page belong to this one.
func (w *changesWindow) cut(changes *changeFeed, runs *runFeed) (int, int) {
	changesKept, runsKept := len(changes.times), len(runs.times)
	if changes.read && changes.out.Next != "" {
		// The microsecond before the last change: a run recorded at the instant of the last change comes after the changes that are yet to come at it.
		runsKept = countThrough(runs.times, changes.last-1)
	}
	if runs.read && runs.out.Next != "" && runsKept == len(runs.times) {
		changesKept = countThrough(changes.times, runs.last)
	}
	return changesKept, runsKept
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
		feed.out.Nodes, feed.out.Links, feed.out.Keys, feed.out.Next = nil, nil, nil, ""
		return feed, nil
	}
	again, err := w.readChangeFeed(ctx, min(keep, limit), w.position.nodes.cursor)
	if err != nil {
		return changeFeed{}, err
	}
	if len(again.times) != keep || again.out.Next == "" {
		return changeFeed{}, resourcev2.NewError("INTERNAL", "Graph history returned a page that is not the one it returned before.")
	}
	w.advanceChanges(&again)
	return again, nil
}

// keepRuns is keepChanges for the runs.
func (w *changesWindow) keepRuns(ctx context.Context, feed runFeed, keep int) (runFeed, error) {
	switch {
	case !feed.read || keep == len(feed.times):
		w.advanceRuns(&feed)
		return feed, nil
	case keep == 0:
		feed.out.Runs, feed.out.Next = nil, ""
		return feed, nil
	}
	again, err := w.runs.page(ctx, w.end(), keep, w.position.runs.cursor)
	if err != nil {
		return runFeed{}, err
	}
	if len(again.times) != keep || again.out.Next == "" {
		return runFeed{}, resourcev2.NewError("INTERNAL", "Graph history returned a page that is not the one it returned before.")
	}
	w.advanceRuns(&again)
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

func (w *changesWindow) advanceRuns(feed *runFeed) {
	if feed.read {
		w.position.runs = feedAfter(feed.out.Next)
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
	taken, err := w.runs.changeRuns(ctx, runs.out.Runs, &page.Truncation)
	if err != nil {
		return Changes{}, err
	}
	if c.link != nil && changes.read {
		c.linkCoverage(&page.Coverage, false, true)
	}
	return Changes{Page: page, Nodes: nodes, Edges: edges, Runs: taken}, nil
}

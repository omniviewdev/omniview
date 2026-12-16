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
// the actions that touched those resources, which it keeps as another, each with a cursor of its own. A page of the read is a stretch of the order of the window, set by the
// instant of each entry and, among the entries of one instant, by the changes before the runs and then by the identifier of the run, so that a window read page by page, to the last, holds
// every entry once and in order. The cursor of a page binds both cursors of the history, with the end of the window that the first page fixed and the reach the window began under, and
// it is the hub's own, sealed for the caller and the request it continues, like every other.

// WithDetail says how much of an action run the host asks the runs of a read of changes to tell. The whole of it is for a person at a window of the host, which the hub holds every
// read to (see [Hub.actionDetail]) whatever is asked; without this option a run is told trimmed.
func WithDetail(detail Detail) Option {
	return func(o *options) { o.detail = detail }
}

// populations says that the request reads the populations of connections, and not the neighbourhood of one resource.
func (r *ChangesRequest) populations() bool { return r.Target.Reference == nil }

// validate refuses a request that names a resource and connections, or neither of the two, a walk that is too deep, a window that does not start before it ends and a page that is over
// the bounds of the call.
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

// validatePopulations checks a request of populations: it names its connections, and no resource, depth or relationship.
func (r *ChangesRequest) validatePopulations() error {
	if r.Target.PluginID != "" || r.Target.Route.Connection != "" || r.Up != 0 || r.Down != 0 || len(r.Relationships) != 0 {
		return Invalid("A read of populations names its connections in Connections, and no resource, depth or relationship.")
	}
	return (&WatchChanges{Connections: r.Connections, Root: nil}).validate()
}

// validateAround checks a request around one resource: it names the resource and no connections, and a walk that is not too deep.
func (r *ChangesRequest) validateAround() error {
	if len(r.Connections) != 0 {
		return Invalid("A read of changes names one resource or connections, and not both.")
	}
	if err := ValidateTarget(r.Target, TargetResource); err != nil {
		return err
	}
	return validateWalk(r.Up, r.Down, r.Relationships)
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

// bind adds the fields of the request that the cursors of the read are bound to: the form of the read, what it is of and its window. The size of a page is not one of them, so that a
// window may read the next page with another.
func (r *ChangesRequest) bind(f *fields) *fields {
	f.flag(r.populations())
	if r.populations() {
		f.count(len(r.Connections))
		for i := range r.Connections {
			f.text(r.Connections[i].PluginID, r.Connections[i].Connection).list(r.Connections[i].Types)
		}
	} else {
		f.target(&r.Target).count(r.Up).count(r.Down).list(r.Relationships)
	}
	return f.text(string(r.From), string(r.To))
}

// changesWindow is the state of one page of a read of changes.
type changesWindow struct {
	c       *call
	request *ChangesRequest
	// position is where the window stands: the cursors of its two feeds, and the end its first page fixed.
	position watchPosition
	// detail is how much of a run the caller is shown.
	detail Detail
	// scope is what the runs of the window are held to, read when the first run is asked for.
	scope *runScope
}

// openWindow starts a read of changes: the call must be the caller's and the cursor it sends is opened first, before the history or the host is asked anything, then the reach of the call
// is computed and checked, and a window that goes on under another reach than the one it began under is told that the connection changed.
func (h *Hub) openWindow(ctx context.Context, principal invocation.Principal, request *ChangesRequest, opts []Option) (*changesWindow, error) {
	if err := h.admits(ctx, principal); err != nil {
		return nil, err
	}
	chosen := optionsOf(opts)
	if request.populations() {
		chosen.targets = append(chosen.targets, (&WatchChanges{Connections: request.Connections, Root: nil}).targets()...)
	}
	c := h.begin(OperationChanges, principal, request.Target, chosen)
	c.bound = request.bind(c.request()).digest()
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
	if request.populations() && len(request.Connections) > 0 &&
		!slices.ContainsFunc(request.Connections, func(connection WatchConnection) bool {
			return h.gate.Enabled(connection.PluginID, connection.Connection)
		}) {
		return nil, c.words(ctx, graphhistory.Unavailable(graphhistory.ReasonOff))
	}
	signature := h.watches.signatureOf(c.reach.Allow())
	switch {
	case request.Cursor == "":
		position.reach = signature
	case position.reach != signature:
		return nil, connectionChanged()
	}
	return &changesWindow{c: c, request: request, position: position, detail: h.actionDetail(ctx, principal, chosen.detail), scope: nil}, nil
}

// end is the end of the window: the one the request names, and, when it names none, the one its first page fixed.
func (w *changesWindow) end() graphhistory.Instant {
	return graphhistory.Instant(cmp.Or(w.request.To, Instant(w.position.end)))
}

// fixEnd fixes the end of a window that has none at the instant the history says its answers for what the caller may read are complete up to, so that both feeds read the same window,
// and a change or a run that is recorded while the pages are read belongs to the window that follows. The history says it of the list of populations of the call and not of what a feed
// returns, so a page of one entry says it for both.
func (w *changesWindow) fixEnd(ctx context.Context) error {
	if w.request.To != "" {
		return nil
	}
	c := w.c
	allow := c.reach.Allow()
	out, err := c.hub.reader.PopulationChanges(ctx, graphhistory.PopulationChangesQuery{Populations: allow[:1], From: "", To: "", Limit: 1, Cursor: "", Allow: allow})
	if err != nil {
		return c.words(ctx, err)
	}
	w.position.end = graphhistory.Instant(settledOf(out.Settled))
	return nil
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
	f.times, f.last = make([]int64, 0, len(f.out.Nodes)+len(f.out.Links)+len(f.out.Keys)), 0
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

// readChanges reads a page of the feed of the changes of resources: those of the populations of the call, or those around its resource. What comes back is held to the bounds the
// history was asked to keep to, and a cursor that goes nowhere or cannot be shown is its fault.
func (w *changesWindow) readChanges(ctx context.Context, limit int, cursor string) (changeFeed, error) {
	c := w.c
	allow := c.reach.Allow()
	from, to := graphhistory.Instant(w.request.From), w.end()
	var out graphhistory.ChangesResult
	var err error
	if w.request.populations() {
		out, err = c.hub.reader.PopulationChanges(ctx, graphhistory.PopulationChangesQuery{Populations: allow, From: from, To: to, Limit: limit, Cursor: cursor, Allow: allow})
	} else {
		out, err = c.hub.reader.Changes(ctx, graphhistory.ChangesQuery{
			Root: c.root, Up: w.request.Up, Down: w.request.Down, Relationships: w.request.Relationships, Links: false, Weak: false,
			From: from, To: to, Limit: limit, Cursor: cursor, Allow: allow,
		})
	}
	if err != nil {
		return changeFeed{}, c.words(ctx, err)
	}
	if out.Next != "" && (out.Next == cursor || len(out.Next) > graphhistory.MaxCursorBytes || !utf8.ValidString(out.Next)) {
		return changeFeed{}, resourcev2.NewError("INTERNAL", "Graph history returned an invalid change cursor.")
	}
	if err = checkBounds(len(out.Nodes)+len(out.Links)+len(out.Keys), limit, out.Coverage, allow); err != nil {
		return changeFeed{}, err
	}
	feed := changeFeed{read: true, out: out, times: nil, last: 0}
	return feed, feed.stamp()
}

// readRuns reads a page of the feed of the runs that touched the resources the read is of.
func (w *changesWindow) readRuns(ctx context.Context, limit int, cursor string) (runFeed, error) {
	c := w.c
	scope, err := w.runScope(ctx)
	if err != nil {
		return runFeed{}, err
	}
	query := graphhistory.PopulationActionRunsQuery{
		Populations: scope.populations, From: graphhistory.Instant(w.request.From), To: w.end(), Limit: limit, Cursor: cursor, Allow: c.reach.Allow(),
	}
	out, err := c.hub.reader.PopulationActionRuns(ctx, query)
	if err != nil {
		return runFeed{}, c.words(ctx, err)
	}
	if err = out.Validate(query); err != nil {
		return runFeed{}, resourcev2.NewError("INTERNAL", "Graph history returned an invalid action run page.")
	}
	feed := runFeed{read: true, out: out, times: nil, last: 0}
	return feed, feed.stamp()
}

// runScope is what the runs of a window are held to: the populations that are asked for them and, for a read around one resource, the resources of its neighbourhood, so that a run that
// touched another resource of the same populations is not one of them.
type runScope struct {
	// members is every resource of the neighbourhood as it was at the start of the window and as it was at its end, and is nil for a read of populations, which every resource of them
	// belongs to.
	members     map[graphhistory.Ref]struct{}
	populations []graphhistory.Population
}

// runScope works out what the runs of the window are held to, once for the page. The neighbourhood is read as the history reads it for the changes: at the start of the window, or the
// start of the history, and at its end.
func (w *changesWindow) runScope(ctx context.Context) (*runScope, error) {
	if w.scope != nil {
		return w.scope, nil
	}
	c := w.c
	allow := c.reach.Allow()
	if w.request.populations() {
		w.scope = &runScope{members: nil, populations: allow}
		return w.scope, nil
	}
	members := map[graphhistory.Ref]struct{}{c.root: {}}
	for _, at := range w.neighbourhoodInstants() {
		hood, err := c.hub.reader.Neighbourhood(ctx, graphhistory.NeighbourhoodQuery{
			Root: c.root, At: at, Up: w.request.Up, Down: w.request.Down, Relationships: w.request.Relationships, Links: false, Weak: false, Beyond: false,
			Attributes: nil, MaxNodes: 0, Allow: allow,
		})
		if errors.Is(err, graphhistory.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, c.words(ctx, err)
		}
		if err = checkBounds(len(hood.Nodes), MaxNeighbourhoodNodes, hood.Coverage, allow); err != nil {
			return nil, err
		}
		for i := range hood.Nodes {
			ref := hood.Nodes[i].Ref
			if !c.within(ref) {
				return nil, resourcev2.NewError("INTERNAL", "Graph history returned a resource the caller may not read.")
			}
			members[ref] = struct{}{}
		}
	}
	populations := make([]graphhistory.Population, 0, len(members))
	for ref := range members {
		population := graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ref.Scope}
		if !slices.Contains(populations, population) {
			populations = append(populations, population)
		}
	}
	// The cursors of the history are good for the populations that gave them: the list is the same on every page.
	slices.SortFunc(populations, func(a, b graphhistory.Population) int {
		return cmp.Or(cmp.Compare(a.Environment, b.Environment), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Scope, b.Scope))
	})
	w.scope = &runScope{members: members, populations: populations}
	return w.scope, nil
}

// neighbourhoodInstants are the instants whose neighbourhoods make the scope of the runs: the end of the window, and its start, which is the start of the history when the window has
// none and the history has one for the environment of the resource.
func (w *changesWindow) neighbourhoodInstants() []graphhistory.Instant {
	end, from := w.end(), graphhistory.Instant(w.request.From)
	for _, horizon := range w.c.horizons {
		if horizon.Environment == w.c.root.Environment {
			from = latest(from, horizon.HistoryStart)
			break
		}
	}
	if from == "" || from == end {
		return []graphhistory.Instant{end}
	}
	return []graphhistory.Instant{end, from}
}

// page reads one page of the window. It reads a page of each feed that is not read to its end, and keeps of them the stretch of the order that both are complete for: the changes of the
// page are all of those the history returned, and the runs are those before the instant of its last change, for a change at that instant may be followed by others, which come before
// every run of it; when the feed of runs has more, the changes are those up to the instant of its last run. What is not kept is read again by the page that follows, from the cursor the
// feed was read from, with a page of just what was kept to get the cursor that goes on after it.
func (w *changesWindow) page(ctx context.Context) (Changes, error) {
	if w.request.Cursor == "" {
		if err := w.fixEnd(ctx); err != nil {
			return Changes{}, err
		}
	}
	pos := &w.position
	limit := cmp.Or(w.request.Limit, graphhistory.DefaultChangeEntries)
	var changes changeFeed
	var runs runFeed
	var err error
	if pos.nodes.state != feedDone {
		if changes, err = w.readChanges(ctx, limit, pos.nodes.cursor); err != nil {
			return Changes{}, err
		}
	}
	if pos.runs.state != feedDone {
		if runs, err = w.readRuns(ctx, min(limit, MaxActionRuns), pos.runs.cursor); err != nil {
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
	again, err := w.readChanges(ctx, min(keep, limit), w.position.nodes.cursor)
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
	again, err := w.readRuns(ctx, keep, w.position.runs.cursor)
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

// answer names what the page holds in the caller's terms, admitting each resource again, and seals the cursor that goes on.
func (w *changesWindow) answer(ctx context.Context, changes *changeFeed, runs *runFeed) (Changes, error) {
	c := w.c
	// A page is complete up to the end of its window, which the first page fixed at the earlier of what its two feeds said, and to the earlier of what the feeds of this page say if that
	// is earlier still: the window that follows begins there, whichever page it is told by, so that what is recorded while the pages are read is in the window that follows.
	settled := w.end()
	for _, said := range []graphhistory.Instant{changes.out.Settled, runs.out.Settled} {
		settled = earlierOf(settled, said)
	}
	next := ""
	if w.position.nodes.state != feedDone || w.position.runs.state != feedDone {
		next = c.sealPosition(&w.position)
	}
	page, err := c.pageOfSealed(next, changes.out.Coverage, changes.out.Truncation, settled)
	if err != nil {
		return Changes{}, err
	}
	nodes, err := c.nodeChangesOf(ctx, changes.out.Nodes)
	if err != nil {
		return Changes{}, err
	}
	edges, err := c.edgeChangesOf(ctx, changes.out.Links, false)
	if err != nil {
		return Changes{}, err
	}
	taken, err := w.runsOf(ctx, runs, &page.Truncation)
	if err != nil {
		return Changes{}, err
	}
	return Changes{Page: page, Nodes: nodes, Edges: edges, Runs: taken}, nil
}

// earlierOf is the earlier of two instants that two answers say they are complete up to, and the other when one says none: the page is complete up to the earlier.
func earlierOf(a, b graphhistory.Instant) graphhistory.Instant {
	a, b = graphhistory.Instant(settledOf(a)), graphhistory.Instant(settledOf(b))
	if a == "" || b == "" {
		return cmp.Or(a, b)
	}
	first, _ := a.Micros()
	second, _ := b.Micros()
	if second < first {
		return b
	}
	return a
}

// runsOf names the runs of the page, each at the instant it was recorded at. A run of a read around one resource tells only of the resources of its neighbourhood that it touched.
func (w *changesWindow) runsOf(ctx context.Context, feed *runFeed, truncation *Truncation) ([]ChangeRun, error) {
	runs := make([]ChangeRun, 0, len(feed.out.Runs))
	if len(feed.out.Runs) == 0 {
		return runs, nil
	}
	scope, err := w.runScope(ctx)
	if err != nil {
		return nil, err
	}
	kept := make([]graphhistory.ActionRun, 0, len(feed.out.Runs))
	recorded := make([]Instant, 0, len(feed.out.Runs))
	for i := range feed.out.Runs {
		run := feed.out.Runs[i]
		if scope.members != nil {
			run.Links = slices.DeleteFunc(slices.Clone(run.Links), func(link graphhistory.ActionLink) bool {
				_, member := scope.members[link.Node]
				return !member
			})
			if len(run.Links) == 0 {
				continue
			}
		}
		kept = append(kept, run)
		recorded = append(recorded, Instant(run.Recorded))
	}
	translated, err := w.c.runChangesOf(ctx, &graphhistory.PopulationActionRunsResult{Runs: kept, Next: "", Settled: ""}, w.detail, truncation)
	if err != nil {
		return nil, err
	}
	for i := range translated {
		runs = append(runs, ChangeRun{RunChange: translated[i], At: recorded[i]})
	}
	return runs, nil
}

package graphtools

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const (
	argFollow = "follow"
	argWait   = "wait_seconds"
	// changesDepth is how far a read of changes follows relationships around a resource, in each direction, when a call names none.
	changesDepth       = 1
	defaultWaitSeconds = 20
	// maxWaitSeconds is the longest a follow waits for a change.
	maxWaitSeconds = int(graphquery.MaxWatchWait / time.Second)
	// resetNoteText is what a follow that must read again is told to do.
	resetNoteText       = "What you follow changed. Read it again as a window, then follow from the follow cursor of its last page."
	followCutNote       = "Pass follow again with the same target or connections to read the remaining changes."
	windowFollowCutNote = "The follow cursor is withheld: it would skip these. Start again without the cursor and with a smaller limit."
)

func changesSpec() spec {
	depth := strconv.Itoa(graphquery.MaxNeighbourhoodDepth)
	return spec{
		verb:  "changes",
		label: "Read or follow what changed",
		description: "Read what changed around one resource or in some connections over a window, or follow changes from a cursor. " +
			"Name a resource with target, or some connections, or neither for every connection you may read. " +
			"A window gives cursor for its next page and, if it ends now, follow on its last page. " +
			"Pass follow with the same target or connections. Call again at once only when more is true; otherwise pass wait_seconds " +
			"(default " + strconv.Itoa(defaultWaitSeconds) + ", up to " + strconv.Itoa(maxWaitSeconds) + "). " +
			"At most two follows of a session wait at once; a third is refused: wait for one to return, or pass wait_seconds 0. " +
			"A follow of connections tells action runs, without who ran them or with what. A follow around a resource tells none.",
		keywords:  []string{wordChanges, wordHistory, "follow", "watch", "recent"},
		operation: graphquery.OperationChanges,
		params: closed(map[string]sdkaction.SchemaProperty{
			argTarget:        targetSchema("The resource to read the changes around. Name it or connections, and not both."),
			"up":             integer("How many steps to follow relationships against the way they read, around a resource. " + strconv.Itoa(changesDepth) + " when omitted, at most " + depth + ", 0 for none."),
			"down":           integer("How many steps to follow relationships the way they read, around a resource. " + strconv.Itoa(changesDepth) + " when omitted, at most " + depth + ", 0 for none."),
			argRelationships: relationshipsSchema(),
			argConnections: connectionsSchema("The connections to read the changes of. Name them or a resource, and not both. Omit both for every connection the session may read. " +
				"Unreadable connections are left out of the window and follow. The call is refused only if none is readable."),
			argFrom:   instantSchema("The start of the window, not included. Omit for the start of the history."),
			"to":      instantSchema("The end of the window, included. Omit for now: only a window that ends now gives a follow cursor."),
			argLimit:  limitSchema(graphquery.MaxChangeEntries),
			argCursor: cursorSchema(),
			argFollow: text("The follow cursor of an earlier answer of this tool, to read what changed after it. The same target or connections must come with it. It works in this session and in no other."),
			argWait:   integer("Seconds to wait for a change with follow, at most " + strconv.Itoa(maxWaitSeconds) + ". Defaults to " + strconv.Itoa(defaultWaitSeconds) + "; 0 returns immediately."),
		}),
		follows: true,
		prepare: prepareChanges,
	}
}

// changesArgs are the arguments of the tool.
type changesArgs struct {
	Target        *targetArg  `json:"target"`
	Up            *int        `json:"up"`
	Down          *int        `json:"down"`
	Relationships []string    `json:"relationships"`
	Connections   connections `json:"connections"`
	From          string      `json:"from"`
	To            string      `json:"to"`
	Limit         int         `json:"limit"`
	Cursor        string      `json:"cursor"`
	Follow        string      `json:"follow"`
	WaitSeconds   *int        `json:"wait_seconds"`
}

// changesScope is what a read of changes is about: one resource and what is around it, or connections, or every connection that the session may read. A window and the follow that goes on
// from it must be about the same, which the hub holds their cursors to.
type changesScope struct {
	target        *targetArg
	up, down      int
	relationships []string
	connections   connections
}

func (a *changesArgs) scope() (changesScope, error) {
	if a.Target != nil {
		if len(a.Connections) != 0 {
			return changesScope{}, invalid("Name a resource or connections, and not both.")
		}
		if err := a.Target.check(); err != nil {
			return changesScope{}, err
		}
		return changesScope{target: a.Target, up: orDefault(a.Up, changesDepth), down: orDefault(a.Down, changesDepth), relationships: a.Relationships, connections: nil}, nil
	}
	if a.Up != nil || a.Down != nil || len(a.Relationships) != 0 {
		return changesScope{}, invalid("Depth and relationships are for the changes around a resource: name one.")
	}
	if err := a.Connections.check(false); err != nil {
		return changesScope{}, err
	}
	return changesScope{target: nil, up: 0, down: 0, relationships: nil, connections: a.Connections}, nil
}

// watch is what a watch follows for the scope: the neighbourhood of the resource, or the populations of the connections. No link that keys make is followed, which is for a window of the host.
func (s *changesScope) watch() graphquery.WatchChanges {
	if s.target != nil {
		return graphquery.WatchChanges{
			Connections: nil, Root: &graphquery.WatchRoot{Target: s.target.hub(), Up: s.up, Down: s.down, Relationships: s.relationships, Links: false},
		}
	}
	return graphquery.WatchChanges{Connections: s.watched(), Root: nil}
}

func (s *changesScope) watched() []graphquery.WatchConnection {
	var named []graphquery.WatchConnection
	for _, c := range s.connections {
		named = append(named, graphquery.WatchConnection{PluginID: c.Plugin, Connection: c.ConnectionID, Types: nil, Scope: nil})
	}
	return named
}

// A list has no primary connection. The hub repeats the boundary admission
// separately for each connection, using the current call even on a held watch.
func (s *changesScope) admissions() []invocation.Target {
	if s.target != nil {
		return []invocation.Target{s.target.admission()}
	}
	return nil
}

func prepareChanges(arguments json.RawMessage) (prepared, error) {
	var args changesArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	scope, err := args.scope()
	if err != nil {
		return prepared{}, err
	}
	if args.Follow != "" {
		return prepareFollow(&scope, &args)
	}
	return prepareWindow(&scope, &args)
}

// prepareWindow prepares a read of a window of changes, which pages with the hub's cursor and, on its last page, gives the cursor to follow from.
func prepareWindow(scope *changesScope, args *changesArgs) (prepared, error) {
	if args.WaitSeconds != nil {
		return prepared{}, invalid("A wait needs a follow cursor.")
	}
	from, to, err := instantsOf(args.From, args.To)
	if err != nil {
		return prepared{}, err
	}
	// Runs are always the trimmed ones, and the hub follows no link that keys make for an agent.
	var request graphquery.ChangesRequest
	request.From, request.To, request.Runs, request.TrimRuns, request.Limit, request.Cursor = from, to, true, true, args.Limit, args.Cursor
	changes := scope.watch()
	if changes.Root != nil {
		request.Target, request.Up, request.Down, request.Relationships = changes.Root.Target, changes.Root.Up, changes.Root.Down, changes.Root.Relationships
	} else {
		request.Connections = changes.Connections
	}
	return prepared{
		targets:   scope.admissions(),
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Changes(r.ctx, r.principal, request)
			if readErr != nil {
				return nil, readErr
			}
			answer := windowResult(r.m, &out)
			if out.Next == "" && to == "" && out.Settled != "" {
				answer.Follow, readErr = r.hub.FollowAfter(r.ctx, r.principal, changes, out.Position, out.Settled)
				if readErr != nil {
					return nil, readErr
				}
			}
			return answer, nil
		},
	}, nil
}

// prepareFollow prepares a read of what changed after a follow cursor, which waits for a change when there is none and takes no place of the pool while it waits.
func prepareFollow(scope *changesScope, args *changesArgs) (prepared, error) {
	if args.From != "" || args.To != "" || args.Limit != 0 || args.Cursor != "" {
		return prepared{}, invalid("A follow takes no window: pass follow with the target or connections it came with.")
	}
	seconds := orDefault(args.WaitSeconds, defaultWaitSeconds)
	if seconds < 0 || seconds > maxWaitSeconds {
		return prepared{}, invalid("A wait is at most " + strconv.Itoa(maxWaitSeconds) + " seconds.")
	}
	wait, cursor, changes := time.Duration(seconds)*time.Second, args.Follow, scope.watch()
	return prepared{
		targets:   scope.admissions(),
		following: true,
		read: func(r *reading) (result, error) {
			return followChanges(r, &changes, cursor, wait)
		},
	}, nil
}

// followChanges reads what changed after the cursor in the watch that the session holds for the changes, which it takes from the cursor when it holds none: the watch waits for a change, outside
// the pool, for as long as the call asks, and takes a place of the pool for each read that it makes. A watch that the hub no longer holds, which it lets go of when the root of a neighbourhood is
// replaced or the session may no longer read what it names, is taken again once from the same cursor.
func followChanges(r *reading, changes *graphquery.WatchChanges, cursor string, wait time.Duration) (result, error) {
	key := keyOf(changes)
	for {
		token, held, err := r.follows.hold(r, key, changes, cursor)
		if err != nil {
			return nil, err
		}
		delta, err := r.hub.NextIn(r.ctx, r.principal, token, cursor, wait, graphquery.DetailTrimmed, r.pool, r.m.projectChanges)
		if err == nil {
			answer := deltaResult(r.m, &delta)
			position := delta.Position
			answer.reserve = max(0, len(cursor)-len(delta.Cursor))
			answer.resume = func(at graphquery.Instant, kept [3]int, split bool) (string, error) {
				return r.hub.FollowAfter(r.ctx, r.principal, *changes, position.Kept(kept, split), at)
			}
			return answer, nil
		}
		if !held || !watchGone(err) {
			return nil, err
		}
		r.follows.forget(r.principal.Holder(), key, token)
	}
}

// watchGone says that the hub does not hold the watch that a read named.
func watchGone(err error) bool {
	code, _ := words(err)
	return code == "NOT_FOUND"
}

// watchedConnection is a connection that a follow reads now.
type watchedConnection struct {
	Plugin       string `json:"plugin"`
	ConnectionID string `json:"connection_id"`
}

// resetNote tells a follow that it must read what it follows again, and why: what the session may read changed, or history it may hold was deleted, or it was cleared. The answer holds no change.
type resetNote struct {
	Cause       string              `json:"cause"`
	Connections []watchedConnection `json:"connections"`
	Note        string              `json:"note"`
}

func resetOf(m *mapper, reset *graphquery.Reset) *resetNote {
	connections := make([]watchedConnection, len(reset.Connections))
	for i, c := range reset.Connections {
		connections[i] = watchedConnection{Plugin: m.text(c.Plugin), ConnectionID: m.text(c.Connection)}
	}
	return &resetNote{Cause: string(reset.Cause), Connections: connections, Note: resetNoteText}
}

// changeRun is an action run that touched what a read of changes is about, at the instant the history recorded it. It says what ran and how it ended, and not who ran it or with what.
type changeRun struct {
	At         string    `json:"at,omitempty"`
	RunID      string    `json:"run_id"`
	ActionID   string    `json:"action_id"`
	ActorKind  string    `json:"actor_kind"`
	Started    string    `json:"started"`
	Finished   string    `json:"finished"`
	Outcome    string    `json:"outcome"`
	Incomplete bool      `json:"incomplete,omitempty"`
	Links      []runLink `json:"links"`
}

func changeRunOf(m *mapper, r *graphquery.RunChange, at string) changeRun {
	return changeRun{
		At: at, RunID: m.text(r.RunID), ActionID: m.text(r.ActionID), ActorKind: m.text(r.ActorKind), Started: rfc3339(r.Started), Finished: rfc3339(r.Finished),
		Outcome: m.text(r.Outcome), Incomplete: r.Incomplete, Links: runLinksOf(m, r.Links),
	}
}

// changesResult is the answer of the tool: what changed in order of time, a window page or what a follow was told.
type changesResult struct {
	Nodes []nodeChange `json:"nodes"`
	Edges []edgeChange `json:"edges"`
	Runs  []changeRun  `json:"runs,omitempty"`
	// Follow is the cursor to follow from: the one that goes on after what this answer holds. A window gives it on its last page only.
	Follow string `json:"follow,omitempty"`
	// More says that what a follow is told has another page, which the next call with the cursor reads at once.
	More    bool       `json:"more,omitempty"`
	Reset   *resetNote `json:"reset,omitempty"`
	Omitted omitted    `json:"omitted,omitempty"`
	page
	// A follow can be re-sealed after fitting. A window must restart.
	resume  func(graphquery.Instant, [3]int, bool) (string, error)
	reserve int
}

// A list has no primary route. Report an incomplete selection without
// disclosing which source was absent, disconnected or refused.
func (m *mapper) changesPage(p graphquery.Page) page {
	left := len(p.Coverage.Skipped) > 0
	p.Coverage.Skipped = nil
	out := m.page(p)
	if left {
		out.Coverage.Partial = true
		if out.Coverage.Note != "" {
			out.Coverage.Note += " "
		}
		out.Coverage.Note += "Some connections were left out."
	}
	return out
}

// changeRunsOf are the runs of a read of changes, which are the trimmed ones, and the page of the read with the bounds that cut the runs told with those that cut the changes.
func changeRunsOf(m *mapper, out *graphquery.Changes) ([]changeRun, graphquery.Page) {
	runs := make([]changeRun, 0, len(out.Runs))
	for i := range out.Runs {
		runs = append(runs, changeRunOf(m, &out.Runs[i].RunChange, rfc3339(out.Runs[i].At)))
	}
	p := out.Page
	if t := out.RunTruncation; t != nil && t.Truncated {
		p.Truncation = graphquery.Truncation{Truncated: true, Causes: slices.Concat(p.Truncation.Causes, t.Causes)}
		slices.Sort(p.Truncation.Causes)
		p.Truncation.Causes = slices.Compact(p.Truncation.Causes)
	}
	return runs, p
}

// windowResult is a page of a window of changes. Its runs are the trimmed ones.
func windowResult(m *mapper, out *graphquery.Changes) *changesResult {
	nodes, edges := nodeChangesOf(m, out.Nodes), edgeChangesOf(m, out.Edges)
	runs, p := changeRunsOf(m, out)
	return &changesResult{Nodes: nodes, Edges: edges, Runs: runs, Follow: "", More: false, Reset: nil, Omitted: nil, page: m.changesPage(p), resume: nil, reserve: 0}
}

// Project before the hub decides to end the wait. A discarded wake must
// leave no trace, including a withholding note, in a later answer.
func (m *mapper) projectChanges(d *graphquery.Delta) {
	withheld := m.withheld
	d.Keys = nil
	d.Nodes = slices.DeleteFunc(d.Nodes, func(n graphquery.NodeChange) bool { return !m.readable(n.Resource) })
	d.Edges = slices.DeleteFunc(d.Edges, func(e graphquery.EdgeChange) bool {
		return !m.readable(e.Source) || !m.readable(e.Target)
	})
	d.Runs = slices.DeleteFunc(d.Runs, func(run graphquery.RunChange) bool {
		for i := range run.Links {
			if run.Links[i].Role == "target" && !m.readable(run.Links[i].Resource) {
				return true
			}
		}
		return false
	})
	m.withheld = withheld
}

// deltaResult is what a follow was told: the changes since the cursor, the cursor to go on from and whether there is more of it.
func deltaResult(m *mapper, d *graphquery.Delta) *changesResult {
	nodes, edges := nodeChangesOf(m, d.Nodes), edgeChangesOf(m, d.Edges)
	runs := make([]changeRun, 0, len(d.Runs))
	for i := range d.Runs {
		runs = append(runs, changeRunOf(m, &d.Runs[i], rfc3339(d.Runs[i].Recorded)))
	}
	var reset *resetNote
	if d.Reset != nil {
		reset = resetOf(m, d.Reset)
	}
	p := m.changesPage(graphquery.Page{Next: "", Coverage: d.Coverage, Truncation: d.Truncation, Settled: d.Settled})
	return &changesResult{Nodes: nodes, Edges: edges, Runs: runs, Follow: d.Cursor, More: d.More, Reset: reset, Omitted: nil, page: p, resume: nil, reserve: 0}
}

// note says what an answer that was cut to fit tells of the cursors that it withholds.
func (r *changesResult) note() string {
	switch {
	case r.Cursor != "":
		return pagedNote
	case r.Follow == "":
		return ""
	default:
		return windowFollowCutNote
	}
}

// cutFollow merges the three ordered lists and keeps only complete instants.
// An oversized first instant needs a prefix within the original feed page.
func (r *changesResult) cutFollow(budget int) error {
	nodes, edges, runs := r.Nodes, r.Edges, r.Runs
	more, follow, settled := r.More, r.Follow, r.Settled
	r.Nodes, r.Edges, r.Runs, r.More = []nodeChange{}, []edgeChange{}, nil, true
	r.Omitted = omission(followCutNote, map[string]int{listNodes: len(nodes), listEdges: len(edges), listRuns: len(runs)})
	// Allow for the pinned end and three prefix lengths in a re-sealed
	// cursor, fractional seconds on settled, and the optional runs field.
	const framing = 80
	const (
		nodeList = iota
		edgeList
		runList
	)
	available := room(budget, r) - copies*(r.reserve+framing)
	var kept, complete [3]int
	var last, previous string
	for {
		var at string
		var earliest time.Time
		var item any
		list := -1
		offer := func(i int, stamp string, entry any) {
			when, _ := time.Parse(time.RFC3339Nano, stamp)
			if list == -1 || when.Before(earliest) {
				list, at, earliest, item = i, stamp, when, entry
			}
		}
		if i := kept[nodeList]; i < len(nodes) {
			offer(nodeList, nodes[i].At, &nodes[i])
		}
		if i := kept[edgeList]; i < len(edges) {
			offer(edgeList, edges[i].At, &edges[i])
		}
		if i := kept[runList]; i < len(runs) {
			offer(runList, runs[i].At, &runs[i])
		}
		if list < 0 {
			break
		}
		if at != last {
			complete, previous = kept, last
		}
		available -= r.trimOversized(item, kept, available)
		available -= sizeOf(item)
		if available < 0 {
			break
		}
		kept[list]++
		last = at
	}
	split := previous == ""
	if !split {
		kept, last = complete, previous
	}
	if last == "" {
		return refused("RESOURCE_LIMIT", "One change is larger than a reply can hold.")
	}
	r.Nodes, r.Edges, r.Runs = nodes[:kept[0]], edges[:kept[1]], runs[:kept[2]]
	r.Omitted = omission(followCutNote, map[string]int{listNodes: len(nodes) - kept[0], listEdges: len(edges) - kept[1], listRuns: len(runs) - kept[2]})
	if kept == [3]int{len(nodes), len(edges), len(runs)} {
		// Every change is here, with its links trimmed: nothing is left for another call, and the history's own continuation is the right one.
		r.More, r.Follow, r.Settled = more, follow, settled
		return nil
	}
	r.Settled = last
	at, err := instantOf(last)
	if err != nil {
		return err
	}
	r.Follow, err = r.resume(at, kept, split)
	return err
}

// trimOversized makes the first entry of a cut follow fit when it is larger than all the room there is. Such a run would stop the follow at it for good: it is told with the links that fit, and
// says that rows cut it, as the hub says it of a run that touched more resources than a delta lists. Any other entry is left as it is. It answers how many bytes the mark adds to the answer.
func (r *changesResult) trimOversized(item any, kept [3]int, available int) int {
	run, isRun := item.(*changeRun)
	if !isRun || kept != [3]int{} || sizeOf(run) <= available {
		return 0
	}
	before := sizeOf(r)
	r.Truncation.Truncated = true
	if cause := string(graphquery.CauseRows); !slices.Contains(r.Truncation.Causes, cause) {
		r.Truncation.Causes = append(r.Truncation.Causes, cause)
	}
	marked := sizeOf(r) - before
	links := run.Links
	run.Links = []runLink{}
	run.Links = links[:prefix(sizesOf(links), available-marked-sizeOf(run))]
	return marked
}

// cut keeps the first changes of each list, a list at a time in turn, until none of them fits another. A cursor of the page and the cursor to follow from go on after the whole answer, so they
// would skip what was left out: none is given, and the answer says what to do.
func (r *changesResult) cut(budget int) {
	nodes, edges, runs, note := r.Nodes, r.Edges, r.Runs, r.note()
	r.Nodes, r.Edges, r.Runs, r.Cursor, r.Follow, r.More = []nodeChange{}, []edgeChange{}, nil, "", "", false
	r.Omitted = omission(note, map[string]int{listNodes: len(nodes), listEdges: len(edges), listRuns: len(runs)})
	kept := roundRobin(room(budget, r), sizesOf(nodes), sizesOf(edges), optionalSizes(listRuns, runs))
	r.Nodes, r.Edges = nodes[:kept[0]], edges[:kept[1]]
	if kept[2] > 0 {
		r.Runs = runs[:kept[2]]
	}
	r.Omitted = omission(note, map[string]int{listNodes: len(nodes) - kept[0], listEdges: len(edges) - kept[1], listRuns: len(runs) - kept[2]})
}

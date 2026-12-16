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
	changesDepth = 1
	// maxWaitSeconds is the longest a follow waits for a change.
	maxWaitSeconds = int(graphquery.MaxWatchWait / time.Second)
	// resetNoteText is what a follow that must read again is told to do.
	resetNoteText = "What you follow changed. Read it again as a window, then follow from the follow cursor of its last page."
	// followCutNote is what an answer to a follow that was cut to fit says of the cursor that it withholds: the cursor goes on after the whole delta, so it would skip what was left out.
	followCutNote = "The follow cursor is withheld: it would skip these. Read the changes as a window, from the settled time of your last answer, with a smaller limit."
	// windowFollowCutNote is what the last page of a window that was cut to fit says of its follow cursor.
	windowFollowCutNote = "The follow cursor is withheld: it would skip these. Ask again with a smaller limit."
)

func changesSpec() spec {
	depth := strconv.Itoa(graphquery.MaxNeighbourhoodDepth)
	return spec{
		verb:  "changes",
		label: "Read or follow what changed",
		description: "Read what changed around one resource or in some connections over a window, or follow changes from a cursor. " +
			"Name a resource with target, or some connections, or neither for every connection you may read. " +
			"A window read gives cursor for its next page and, on its last page, follow. " +
			"To wait for the next change, pass follow with the same target or connections, and wait_seconds up to " + strconv.Itoa(maxWaitSeconds) + ". " +
			"A follow of connections tells action runs, without who ran them or with what. A follow around a resource tells none.",
		operation: graphquery.OperationChanges,
		params: closed(map[string]sdkaction.SchemaProperty{
			argTarget:        targetSchema("The resource to read the changes around. Name it or connections, and not both."),
			"up":             integer("How many steps to follow relationships against the way they read, around a resource. " + strconv.Itoa(changesDepth) + " when omitted, at most " + depth + ", 0 for none."),
			"down":           integer("How many steps to follow relationships the way they read, around a resource. " + strconv.Itoa(changesDepth) + " when omitted, at most " + depth + ", 0 for none."),
			argRelationships: relationshipsSchema(),
			argConnections: connectionsSchema("The connections to read the changes of. Name them or a resource, and not both. Omit both for every connection the session may read. " +
				"The first is the one the call is about: a session that may not read it is refused. A later one that the session may not read is left out, and the answer says so."),
			argFrom:   instantSchema("The start of the window, not included. Omit for the start of the history."),
			"to":      instantSchema("The end of the window, included. Omit for now: only a window that ends now gives a follow cursor."),
			argLimit:  limitSchema(graphquery.MaxChangeEntries),
			argCursor: cursorSchema(),
			argFollow: text("The follow cursor of an earlier answer of this tool, to read what changed after it. The same target or connections must come with it. It works in this session and in no other."),
			argWait:   integer("How many seconds to wait for a change when there is none yet, at most " + strconv.Itoa(maxWaitSeconds) + ". 0 when omitted. It needs follow."),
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
	WaitSeconds   int         `json:"wait_seconds"`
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

// admissions are what the boundary admits first: the resource, or the connection the call is about, and none for a call that names no connection.
func (s *changesScope) admissions() []invocation.Target {
	if s.target != nil {
		return []invocation.Target{s.target.admission()}
	}
	return s.connections.admissions()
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
	if args.WaitSeconds != 0 {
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
			// A window that ends now and has no more pages ends where a follow begins: with nothing between them. A window that was asked to end at another time has no follow, which would skip what
			// came after it, and a follow that the hub cannot seal is no reason to withhold the page.
			if out.Next == "" && to == "" && out.Settled != "" {
				if follow, followErr := r.hub.FollowAfter(r.ctx, r.principal, changes, out.Settled); followErr == nil {
					answer.Follow = follow
				} else if r.ctx.Err() != nil {
					return nil, r.ctx.Err()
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
	if args.WaitSeconds < 0 || args.WaitSeconds > maxWaitSeconds {
		return prepared{}, invalid("A wait is at most " + strconv.Itoa(maxWaitSeconds) + " seconds.")
	}
	wait, cursor, changes := time.Duration(args.WaitSeconds)*time.Second, args.Follow, scope.watch()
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
		delta, err := r.hub.NextIn(r.ctx, r.principal, token, cursor, wait, graphquery.DetailTrimmed, r.pool)
		if err == nil {
			return deltaResult(r.m, &delta), nil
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
	// window says that the answer is a page of a window, which has a cursor of its own.
	window bool
}

// windowResult is a page of a window of changes. Its runs are the trimmed ones.
func windowResult(m *mapper, out *graphquery.Changes) *changesResult {
	nodes, edges := nodeChangesOf(m, out.Nodes), edgeChangesOf(m, out.Edges)
	runs := make([]changeRun, 0, len(out.Runs))
	for i := range out.Runs {
		runs = append(runs, changeRunOf(m, &out.Runs[i].RunChange, rfc3339(out.Runs[i].At)))
	}
	p := out.Page
	if t := out.RunTruncation; t != nil && t.Truncated {
		// The cuts of the runs are told with those of the changes.
		p.Truncation = graphquery.Truncation{Truncated: true, Causes: slices.Concat(p.Truncation.Causes, t.Causes)}
		slices.Sort(p.Truncation.Causes)
		p.Truncation.Causes = slices.Compact(p.Truncation.Causes)
	}
	return &changesResult{Nodes: nodes, Edges: edges, Runs: runs, Follow: "", More: false, Reset: nil, Omitted: nil, page: m.page(p), window: true}
}

// deltaResult is what a follow was told: the changes since the cursor, the cursor to go on from and whether there is more of it.
func deltaResult(m *mapper, d *graphquery.Delta) *changesResult {
	nodes, edges := nodeChangesOf(m, d.Nodes), edgeChangesOf(m, d.Edges)
	runs := make([]changeRun, 0, len(d.Runs))
	for i := range d.Runs {
		runs = append(runs, changeRunOf(m, &d.Runs[i], ""))
	}
	var reset *resetNote
	if d.Reset != nil {
		reset = resetOf(m, d.Reset)
	}
	p := m.page(graphquery.Page{Next: "", Coverage: d.Coverage, Truncation: d.Truncation, Settled: d.Settled})
	return &changesResult{Nodes: nodes, Edges: edges, Runs: runs, Follow: d.Cursor, More: d.More, Reset: reset, Omitted: nil, page: p, window: false}
}

// note says what an answer that was cut to fit tells of the cursors that it withholds.
func (r *changesResult) note() string {
	switch {
	case r.Cursor != "":
		return pagedNote
	case r.Follow == "":
		return ""
	case r.window:
		return windowFollowCutNote
	}
	return followCutNote
}

// cut keeps the first changes of each list, a list at a time in turn, until none of them fits another. A cursor of the page and the cursor to follow from go on after the whole answer, so they
// would skip what was left out: none is given, and the answer says what to do.
func (r *changesResult) cut(budget int) {
	nodes, edges, runs, note := r.Nodes, r.Edges, r.Runs, r.note()
	r.Nodes, r.Edges, r.Runs, r.Cursor, r.Follow, r.More = []nodeChange{}, []edgeChange{}, nil, "", "", false
	r.Omitted = omission(note, map[string]int{listNodes: len(nodes), listEdges: len(edges), listRuns: len(runs)})
	kept := roundRobin(room(budget, r), sizesOf(nodes), sizesOf(edges), sizesOf(runs))
	r.Nodes, r.Edges = nodes[:kept[0]], edges[:kept[1]]
	if kept[2] > 0 {
		r.Runs = runs[:kept[2]]
	}
	r.Omitted = omission(note, map[string]int{listNodes: len(nodes) - kept[0], listEdges: len(edges) - kept[1], listRuns: len(runs) - kept[2]})
}

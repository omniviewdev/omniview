package graphquery

import (
	"cmp"
	"context"
	"errors"
	"hash"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The calls that take a watch and read it, and the translation of the feeds of the seam into the hub's own terms. A watch reads two feeds in one window: the changes of the
// resources of its populations, or of the neighbourhood of its root, and the action runs that touched resources of its populations. Both settle at one instant and are told by one
// cursor. Every read is made for the principal that took the watch, in the reach of that moment, as every read of the hub is; the registry holds no answer and no reach for a read.

// connectionRoute is the route of the host that names a connection.
func connectionRoute(connection string) resourcev2.AccessRoute {
	return resourcev2.AccessRoute{Connection: connection}
}

// Watch takes a watch for a caller, and answers its token and where it begins. It is granted whatever the history is just now: off, being cleared, or observing nothing of what the
// watch follows, which a watch is told when it starts to. An agent follows the readable subset of its list and must have one readable connection. Other callers must be permitted
// every named connection. It also refuses a caller that reads no graph, a retired owner, a request that is not valid, a root whose reference names an incarnation that is not the one the
// history records at its address (see [staleIncarnation]: a root that was never recorded is taken, and is followed once it is), and, for a caller that holds as many watches as its
// kind may and has no older page load to let go of, or when the registry holds as many as it may, the limit. It reads the history only to learn where the watch begins, once the
// registry holds the watch, so that a caller that is refused costs it no read and a commit that comes meanwhile is told to the watch, and reads nothing of a history that is off; a root that names
// an incarnation is held to it with one read of the newest version of the resource, once the place is reserved.
// The host charges admission and the initial history read as one read. Holding the watch takes no call place.
//
// A caller that gives no cursor is told what changes after the moment the watch was taken. One that gives the cursor of a watch that ended, or of another watch of the same changes,
// is told what changed after it, and at once. How a caller is told that something changed is Notify: the host sends its window a nudge, and a caller that reads with Next and a
// wait needs none.
func (h *Hub) Watch(ctx context.Context, principal invocation.Principal, request WatchRequest, detail Detail) (Watch, error) {
	return h.watch(ctx, principal, request, detail, false)
}

// ErrFollowNotCovered means an action's answer lacks coverage. A live interest
// limit instead returns a [FollowCapacityError], which can wait for room.
var ErrFollowNotCovered = errors.New("changes to a followed resource type are not being recorded")

// WatchFollow holds a native change watch only if history or an active stream covers every selection.
// Unlike a page watching the recording state, an action cannot treat an empty watch as live.
func (h *Hub) WatchFollow(ctx context.Context, principal invocation.Principal, changes WatchChanges) (Watch, error) {
	request := WatchRequest{Changes: &changes, State: nil, Notify: false, Load: "", Replaces: "", Cursor: ""}
	return h.watch(ctx, principal, request, DetailTrimmed, true)
}

// Recorded names what a read depends on, for [Hub.Records]: the named types of one connection, in a scope (empty is every scope), or, with Whole, every type of the connection.
type Recorded struct {
	PluginID, Connection string
	Types                []string
	Scope                resourcev2.QueryScope
	Whole                bool
}

// Records says whether the history records everything that need names, for the caller's reach, now: every named type in the scope that is asked (recording of one namespace says nothing of
// another), or with Whole every type that the connection has. It has no effect: it takes no watch, no live interest and no slot, and it says false for what it cannot show.
func (h *Hub) Records(ctx context.Context, principal invocation.Principal, need Recorded) bool {
	if !h.gate.Active() || !h.gate.Enabled(need.PluginID, need.Connection) || len(need.Types) == 0 && !need.Whole {
		return false
	}
	changes := WatchChanges{Connections: []WatchConnection{{PluginID: need.PluginID, Connection: need.Connection, Types: need.Types, Scope: need.Scope}}, Root: nil}
	c := h.watchCall(principal, &changes, changes.targets())
	var admission *invocation.Request
	if windowOrHost(principal.Kind()) {
		request, _ := invocation.FromContext(ctx)
		admission = &request
	}
	reach, err := h.watchReach(ctx, principal, &changes, c.extra, admission)
	if err != nil {
		return false
	}
	key := access.Key{Plugin: need.PluginID, Connection: need.Connection}
	if need.Whole {
		if len(reach.Allow()) == 0 {
			return false
		}
		for _, held := range reach.Connections() {
			if held.Plugin == key.Plugin && held.Connection == key.Connection {
				return len(held.Unobserved) == 0
			}
		}
		return false
	}
	for _, typ := range need.Types {
		if !recordedScope(reach, key, typ, need.Scope) {
			return false
		}
	}
	return true
}

// A connection with no type needs its own recorded population. A named type
// must be recorded in the requested scope or have an active interest there.
func (h *Hub) checkFollow(ctx context.Context, w *watch, reach access.Reach, want []liveWant) error {
	changes := &w.entry.changes
	if !h.gate.Active() || len(changes.Connections) == 0 && changes.Root == nil && len(reach.Allow()) == 0 {
		return ErrFollowNotCovered
	}
	covered := func(key access.Key, typ string, scope resourcev2.QueryScope) bool {
		if h.gate.Enabled(key.Plugin, key.Connection) && recordedScope(reach, key, typ, scope) {
			return true
		}
		pop := LivePopulation{Plugin: key.Plugin, Connection: key.Connection, Type: typ, Scope: scope}
		return typ != "" && wantsLive(want, pop.text())
	}
	for i := range changes.Connections {
		connection := &changes.Connections[i]
		key := access.Key{Plugin: connection.PluginID, Connection: connection.Connection}
		if len(connection.Types) == 0 && !covered(key, "", connection.Scope) {
			return ErrFollowNotCovered
		}
		for _, typ := range connection.Types {
			if !covered(key, typ, connection.Scope) {
				return ErrFollowNotCovered
			}
		}
	}
	if root := changes.Root; root != nil {
		address := root.Target.Reference.Address
		if !covered(rootKey(root), address.Type, queryScopeOf(address.Scope)) {
			return ErrFollowNotCovered
		}
	}
	// Wait only for populations not already covered by this read's history.
	return h.watches.followsLive(ctx, w, want)
}

func (h *Hub) watch(ctx context.Context, principal invocation.Principal, request WatchRequest, detail Detail, follow bool) (Watch, error) {
	if err := h.admits(ctx, principal, OperationWatch); err != nil {
		return Watch{}, err
	}
	// Window retirement and nudge delivery currently address the window owner, not its plugin UI holders.
	if principal.Kind() == invocation.KindPluginUI {
		return Watch{}, resourcev2.NewError("FORBIDDEN", "A plugin UI cannot watch the graph.")
	}
	if err := request.validate(); err != nil {
		return Watch{}, err
	}
	n := newWatchFor{
		principal: principal, request: &request, state: nil, detail: h.actionDetail(ctx, principal, detail), reach: access.Reach{}, admission: nil, linking: h.linkCaller(ctx, principal),
		findings: request.Findings && request.Changes != nil && h.ownWindow(ctx, principal),
		base:     0, gen: 0, agentGen: 0, start: "", cleared: "", resumed: false, swap: false,
	}
	if err := h.watches.reserve(&n); err != nil {
		return Watch{}, err
	}
	var c *call
	var err error
	if request.State != nil {
		n.state, err = h.beginState(ctx, request.State)
	}
	if changes := request.Changes; changes != nil && err == nil {
		c, err = h.beginWatch(ctx, principal, changes, &n)
		if err == nil && follow {
			var unavailable bool
			unavailable, err = h.unavailable(ctx, c)
			if unavailable {
				err = ErrFollowNotCovered
			}
		}
	}
	w, err := h.watches.finishAdmission(&n, err)
	if err != nil {
		return Watch{}, err
	}
	var want []liveWant
	live := w.entry != nil && w.entry.ticks != nil
	if live {
		want = h.watches.establish(ctx, w, n.reach, h.watches.signatureOf(n.reach.Allow()), follow)
	}
	if follow {
		if err = h.checkFollow(ctx, w, n.reach, want); err != nil {
			h.watches.abandon(w)
			return Watch{}, err
		}
	}
	if live && ctx.Err() != nil {
		h.watches.abandon(w)
		return Watch{}, ctx.Err()
	}
	cursor, err := h.startOf(ctx, c, w, &n)
	if err != nil {
		return Watch{}, err
	}
	return Watch{Token: w.token, Cursor: cursor}, nil
}

// startOf says where a watch of changes begins, and answers the cursor it is given. A caller that gave a cursor continues it; one that gave none is told what changes after the
// moment the history stands at now, which is asked after the watch is held. A history that is off, a reach that holds nothing and a history that cannot answer give the watch no
// start, and no cursor: it is told that something changed when it can be.
func (h *Hub) startOf(ctx context.Context, c *call, w *watch, n *newWatchFor) (string, error) {
	allow := n.reach.Allow()
	switch {
	case c == nil:
		return "", nil
	case n.resumed:
		return n.request.Cursor, nil
	case len(allow) == 0 || !h.gate.Active():
		return "", nil
	}
	start, err := h.settledFor(ctx, allow)
	if err != nil {
		h.watches.abandon(w)
		return "", c.words(ctx, err)
	}
	if !h.watches.started(w, start) {
		return "", historyForbidden()
	}
	if start == "" {
		return "", nil
	}
	return c.cursorAfter(start, n.base), nil
}

// beginState takes a private baseline after validation and reservation. A refused or still pending
// registration cannot publish, replace or remove another watch's baseline.
func (h *Hub) beginState(ctx context.Context, state *WatchState) (*stateTarget, error) {
	target := new(stateTarget)
	target.admission, _ = invocation.FromContext(ctx)
	target.key = access.Key{Plugin: state.PluginID, Connection: state.Connection}
	target.global = state.Connection == ""
	if !target.global && !h.watches.permitsState(ctx, target, target.key) {
		return nil, historyForbidden()
	}
	if h.watches.readState != nil {
		interest := StateInterest{All: target.global, Connections: nil}
		if target.global {
			target.many = make(map[access.Key]StateDigest)
		} else {
			interest.Connections = []WatchedConnection{{Plugin: target.key.Plugin, Connection: target.key.Connection}}
		}
		h.watches.compareState(ctx, target, h.watches.readState(interest, nil), target.global, nil)
	}
	return target, ctx.Err()
}

// watchCall starts a call for the delta of a watch of changes, bound to the caller and to the changes it follows.
func (h *Hub) watchCall(principal invocation.Principal, changes *WatchChanges, targets []invocation.Target) *call {
	var target Target
	c := h.begin(OperationWatch, principal, target, options{targets: targets, size: false, person: false, stubs: false, detail: DetailTrimmed, anchor: nil})
	c.bindWatch(changes)
	return c
}

// beginWatch checks the watch's reach and the position it continues. An agent
// must pass the same reach check with a forged cursor as it would without one.
func (h *Hub) beginWatch(ctx context.Context, principal invocation.Principal, changes *WatchChanges, n *newWatchFor) (*call, error) {
	c := h.watchCall(principal, changes, changes.targets())
	agent := principal.Kind() == invocation.KindAgent
	if !agent && n.request.Cursor != "" {
		if err := c.resumeWatch(n); err != nil {
			return nil, err
		}
	}
	if windowOrHost(principal.Kind()) {
		request, _ := invocation.FromContext(ctx)
		n.admission = &request
		if !permitsRoot(ctx, n.admission, changes.Root) {
			return nil, c.refusal(ctx, access.NotPermitted)
		}
	}
	n.gen = h.watches.reachGen.Load()
	reach, err := h.watchReach(ctx, principal, changes, c.extra, n.admission)
	if err != nil {
		return nil, c.words(ctx, err)
	}
	c.reach, n.reach = reach, reach
	switch {
	case agent && !agentCanWatch(reach, changes.Root):
		return nil, historyForbidden()
	case agent && n.request.Cursor != "":
		if err = c.resumeWatch(n); err != nil {
			return nil, err
		}
	case !agent && len(c.extra) > 0 && (len(reach.Connections()) != len(c.extra) || deniedWatch(reach)):
		return nil, c.refusal(ctx, access.NotPermitted)
	}
	if root := changes.Root; root != nil {
		if err = c.checkWatchRoot(ctx, root, ""); err != nil {
			return nil, c.words(ctx, err)
		}
	}
	if !n.resumed {
		n.base = h.watches.signatureOf(reach.Allow())
	}
	if allow := reach.Allow(); len(allow) > 0 {
		n.cleared = h.gate.ClearedIn(environmentsWhere(allow, everyPopulation))
	}
	return c, nil
}

func (c *call) resumeWatch(n *newWatchFor) error {
	position, err := c.openPosition(n.request.Cursor)
	if err != nil {
		return err
	}
	if position.grants != c.grants && position.reach == c.hub.watches.signatureOf(c.reach.Allow()) {
		return refusedCursor()
	}
	n.start, n.base, n.resumed = position.after, position.reach, true
	return nil
}

func agentCanWatch(reach access.Reach, root *WatchRoot) bool {
	if len(reach.Allow()) == 0 {
		return false
	}
	if root == nil {
		return true
	}
	_, reason := reach.Ref(root.Target.PluginID, root.Target.Route, *root.Target.Reference)
	return reason == access.Reads
}

func deniedWatch(reach access.Reach) bool {
	return slices.ContainsFunc(reach.Connections(), func(connection access.Connection) bool { return connection.Reason == access.NotPermitted })
}

// watchReach applies the same boundary on registration, on every refresh and on each read, and narrows the reach to the scopes that the changes follow.
func (h *Hub) watchReach(ctx context.Context, principal invocation.Principal, changes *WatchChanges, targets []invocation.Target, admission *invocation.Request) (access.Reach, error) {
	// The relay admits individual connections for this invocation, not for
	// the call that first took the watch. Never retain an agent's request.
	if principal.Kind() == invocation.KindAgent && len(targets) > 0 {
		if request, ok := invocation.FromContext(ctx); ok {
			admission = &request
		}
	}
	reach, err := h.boundedReach(ctx, principal, targets, admission)
	if err != nil {
		return reach, err
	}
	return changes.narrowed(reach)
}

// boundedReach is the reach that the boundary admits for the targets, before it is narrowed to a scope.
func (h *Hub) boundedReach(ctx context.Context, principal invocation.Principal, targets []invocation.Target, admission *invocation.Request) (access.Reach, error) {
	if admission == nil {
		return h.policy.Reach(ctx, principal, targets)
	}
	if len(targets) == 0 {
		return h.policy.ExpandedWatch(ctx, admission)
	}
	// Filter before observation. A denied last target is an empty reach, never a request to expand.
	allowed := targets
	for i, target := range targets {
		key := access.Key{Plugin: target.Provider, Connection: target.Connection}
		if !permitsConnection(ctx, admission, key) {
			if len(allowed) == len(targets) {
				allowed = make([]invocation.Target, i, len(targets)-1)
				copy(allowed, targets[:i])
			}
		} else if len(allowed) < len(targets) {
			allowed = append(allowed, target)
		}
	}
	if len(allowed) == 0 || ctx.Err() != nil {
		return access.Reach{}, ctx.Err()
	}
	return h.policy.Reach(ctx, principal, allowed)
}

func permitsConnection(ctx context.Context, admission *invocation.Request, key access.Key) bool {
	return admission == nil || key == access.HostKey() || admission.PermitsConnection(ctx, key.Plugin, key.Connection)
}

func permitsRoot(ctx context.Context, admission *invocation.Request, root *WatchRoot) bool {
	if admission == nil || root == nil {
		return true
	}
	key := rootKey(root)
	return permitsConnection(ctx, admission, key) &&
		admission.PermitsTarget(ctx, invocation.ResourceTarget(key.Plugin, key.Connection, root.Target.Reference.Address))
}

func everyPopulation(graphhistory.Population) bool { return true }

// settledFor asks the history where it stands for what the caller may read: the Settled of the first entry of the feed of one of its populations, with a page of one. The
// answer says of the whole of the list what the history can say, and the entry is dropped. A history that cannot answer is no failure of a watch, which begins at no cursor and is told
// that something changed when it can: only the end of the call is one.
func (h *Hub) settledFor(ctx context.Context, allow []graphhistory.Population) (graphhistory.Instant, error) {
	out, err := h.reader.PopulationChanges(ctx, graphhistory.PopulationChangesQuery{
		Populations: allow[:1], From: "", To: "", Limit: 1, Cursor: "", Allow: allow,
	})
	if err != nil {
		if ended := ctx.Err(); ended != nil {
			return "", ended
		}
		return "", nil
	}
	return graphhistory.Instant(settledOf(out.Settled)), nil
}

// Next reads what changed in what a watch follows after a cursor, and what its state said since it was last read, for the principal that took the watch and in the reach of this
// moment. A cursor is the one the watch was given, or the one the last delta gave; an empty one reads from where the watch was taken. It returns the first delta, and one that is
// empty after wait, which is at most MaxWatchWait and zero for a read that never waits: every call that waits is woken by what marks the watch, and by nothing else but the end of
// the watch, which it is told, and the end of its wait, when it reads once more. At most MaxWatchWaiters calls wait for one watch; one more is refused. A token that names no watch,
// and one that another holder has, are refused alike: a watch is read by any call of the holder that took it (for an agent, its session), and by no other caller. A run is shown in full only if both the watch and this read allow it.
func (h *Hub) Next(ctx context.Context, principal invocation.Principal, token, cursor string, wait time.Duration, detail Detail) (Delta, error) {
	return h.next(ctx, principal, token, cursor, wait, watchReads{detail: detail, follow: false, pool: nil, project: nil, probe: false})
}

// NextFollow waits for a native follow until a change, loss of coverage or cancellation.
// It shares the registry's waiter accounting and wakeups, not a page's wait deadline.
func (h *Hub) NextFollow(ctx context.Context, principal invocation.Principal, token, cursor string) (Delta, error) {
	return h.next(ctx, principal, token, cursor, 0, watchReads{detail: DetailTrimmed, follow: true, pool: nil, project: nil, probe: false})
}

// ReadPool runs one read of a call in the pool that bounds the calls that read, and answers what the read returned. It lets a caller that is bounded by a pool wait for a change
// without holding a place of it: see [Hub.NextIn].
type ReadPool func(ctx context.Context, read func(context.Context) error) error

// NextIn runs reads in pool, not the wait between them. Project removes entries
// the surface cannot show, before deciding whether the call has anything to tell.
// A nil pool runs inline and a nil projection keeps the hub's entire delta.
func (h *Hub) NextIn(
	ctx context.Context, principal invocation.Principal, token, cursor string, wait time.Duration, detail Detail, pool ReadPool, project func(*Delta),
) (Delta, error) {
	return h.next(ctx, principal, token, cursor, wait, watchReads{detail: detail, follow: false, pool: pool, project: project, probe: false})
}

type watchReads struct {
	detail  Detail
	follow  bool
	pool    ReadPool
	project func(*Delta)
	probe   bool
}

func (h *Hub) next(ctx context.Context, principal invocation.Principal, token, cursor string, wait time.Duration, reads watchReads) (Delta, error) {
	if err := h.admits(ctx, principal, OperationWatch); err != nil {
		return Delta{}, err
	}
	if wait < 0 || wait > MaxWatchWait {
		return Delta{}, Invalid("A wait is at most " + MaxWatchWait.String() + ".")
	}
	if len(cursor) > MaxWatchCursorBytes || !utf8.ValidString(cursor) {
		return Delta{}, refusedCursor()
	}
	w, err := h.watches.find(principal, token)
	if err != nil {
		return Delta{}, err
	}
	if e := w.entry; e != nil && (e.ticks != nil || e.changes.Root != nil && e.linking) && !h.linkCaller(ctx, principal) {
		return Delta{}, unknownWatch()
	}
	reads.detail = h.actionDetail(ctx, principal, min(w.detail, reads.detail))
	if wait == 0 && !reads.follow {
		delta, _, readErr := h.readIn(ctx, w, cursor, reads)
		return delta, readErr
	}
	return h.await(ctx, w, cursor, wait, reads)
}

// A page consisting entirely of withheld entries is not an answer. Keep
// scanning within the same read deadline, including across feed boundaries.
func (h *Hub) readIn(ctx context.Context, w *watch, cursor string, reads watchReads) (Delta, bool, error) {
	var delta Delta
	var err error
	read := func(readCtx context.Context) error {
		at := cursor
		for {
			delta, err = h.read(readCtx, w, at, reads)
			if err != nil || reads.project == nil || !delta.More || len(delta.Nodes)+len(delta.Edges)+len(delta.Runs) != 0 {
				break
			}
			at = delta.Cursor
		}
		if err == nil && reads.project != nil && cursor != "" && delta.quiet() && at != cursor {
			delta.Cursor, delta.Settled = cursor, Instant(delta.Position.start.after)
		}
		return err
	}
	if reads.pool == nil {
		err = read(ctx)
	} else {
		err = reads.pool(ctx, read)
	}
	return delta, delta.quiet(), err
}

// A commit can be a hidden target's receipt in a readable population. Check
// it with bounded registry work, not the session's scarce read slots. Only
// a projected change can cause another pooled read before the deadline.
func (h *Hub) probe(ctx context.Context, w *watch, cursor string, reads watchReads) bool {
	r := h.watches
	select {
	case r.probes <- struct{}{}:
		defer func() { <-r.probes }()
	case <-ctx.Done():
		return false
	}
	probe, release := r.bounded(ctx)
	defer release()
	reads.pool, reads.probe = nil, true
	_, quiet, err := h.readIn(probe, w, cursor, reads)
	return probe.Err() == nil && (err != nil || !quiet)
}

// join counts a call of Next among the waiters of a watch before it reads, so that what is marked after the read is told to it. A watch that is gone refuses it, and so does one that
// has as many waiters as it may.
func (r *registry) join(w *watch) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case !w.live:
		return unknownWatch()
	case w.waiters >= MaxWatchWaiters:
		return watchLimit()
	}
	if w.principal.Kind() == invocation.KindAgent {
		session := r.agents[w.principal.Holder()]
		if session.waits >= access.SessionWaits {
			return watchLimit()
		}
		session.waits++
	}
	w.waiters++
	return nil
}

// leave takes a call of Next out of the waiters of a watch.
func (r *registry) leave(w *watch) {
	r.mu.Lock()
	w.waiters--
	if w.principal.Kind() == invocation.KindAgent {
		holder := w.principal.Holder()
		r.agents[holder].waits--
		r.releaseAgentLocked(holder)
	}
	r.mu.Unlock()
}

// listen is the channel that the next wake of the watch closes: every waiter holds it, and all are woken. A call takes it before it reads, so that a wake that comes after the read,
// and before the call waits, is not lost.
func (r *registry) listen(w *watch) <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if w.wake == nil {
		w.wake = make(chan struct{})
	}
	return w.wake
}

// await reads a watch, and when there is nothing to tell waits for the registry to say that there is, for as long as wait. The call is counted among the watch's waiters before it
// reads. The wait begins when the first read finds nothing: a call that is told at once arms no timer, and a timer that is armed says that the call has read and is about to wait.
// When the wait is over the call reads once more, so that a change that came as it ended is told, and a watch that ended is said to have, and never answered as quiet.
func (h *Hub) await(ctx context.Context, w *watch, cursor string, wait time.Duration, reads watchReads) (Delta, error) {
	r := h.watches
	if err := r.join(w); err != nil {
		return Delta{}, err
	}
	defer r.leave(w)
	wake := r.listen(w)
	delta, quiet, err := h.readIn(ctx, w, cursor, reads)
	if err != nil || !quiet {
		return delta, err
	}
	waiting := ctx
	if wait > 0 {
		var cancel context.CancelFunc
		waiting, cancel = context.WithCancel(ctx)
		defer cancel()
		timer := r.clock.AfterFunc(wait, cancel)
		defer timer.Stop()
	}
	for {
		select {
		case <-wake:
			wake = r.listen(w)
			if w.principal.Kind() == invocation.KindAgent && reads.pool != nil && !h.probe(waiting, w, cursor, reads) {
				continue
			}
		case <-waiting.Done():
			if ctx.Err() != nil {
				return Delta{}, h.Words(ctx, OperationWatch, ctx.Err())
			}
			delta, _, err = h.readIn(ctx, w, cursor, reads)
			return delta, err
		}
		delta, quiet, err = h.readIn(ctx, w, cursor, reads)
		if err != nil || !quiet {
			return delta, err
		}
	}
}

// emptyCoverage says nothing of how far to trust an answer that was not read.
func emptyCoverage() Coverage {
	return Coverage{
		Partial: false, Unobserved: []Population{}, UnobservedTotal: 0, HistoryStart: "", BeforeHistoryStart: false, Skipped: []Skipped{},
		Unread: nil, Indexing: nil, IndexingTotal: 0, KeysLeft: nil, Dangling: nil, Left: nil,
	}
}

// emptyDelta is a delta that tells nothing, and goes on from a cursor.
func emptyDelta(cursor string) Delta {
	var position FollowPosition
	return Delta{
		Cursor: cursor, More: false, Settled: "", Coverage: emptyCoverage(), Truncation: Truncation{Truncated: false, Causes: []Cause{}},
		Nodes: []NodeChange{}, Edges: []EdgeChange{}, Keys: []KeyChange{}, Runs: []RunChange{}, Reset: nil, State: StateFlags{Recording: false, Record: false}, Position: position,
	}
}

// emptyCoverageOf says nothing of how far to trust an answer that was not read, and names the connections the reach did not read.
func emptyCoverageOf(c *call) Coverage {
	coverage := emptyCoverage()
	coverage.Skipped = c.skipped()
	return coverage
}

// watchRead is what a read holds of a watch while it is made: what the registry kept for the watch, and what the read found.
type watchRead struct {
	follow    bool
	state     flags
	events    resets
	overflow  *overflowBatch
	links     *linkBatch
	ticks     []string
	tickSeq   uint64
	cleared   graphhistory.Instant
	health    health
	detail    Detail
	findings  bool
	signature uint64
	applied   uint64
}

// A probe never consumes a reset, advances a watch or returns its data to the caller.
func (h *Hub) read(ctx context.Context, w *watch, cursor string, reads watchReads) (Delta, error) {
	r := h.watches
	r.mu.Lock()
	if !r.currentLocked(w) {
		r.mu.Unlock()
		return Delta{}, unknownWatch()
	}
	narrowed := w.narrowed
	held := watchRead{
		follow: reads.follow, state: w.unread, events: w.resets, overflow: w.overflow, links: w.links, ticks: nil, tickSeq: w.tickSeq, cleared: w.cleared,
		health: w.health, detail: reads.detail, findings: w.entry != nil && w.entry.findings && h.ownWindow(ctx, w.principal), signature: w.lastReach, applied: 0,
	}
	var generation uint64
	if w.entry != nil {
		held.applied, generation = w.entry.applied, w.entry.generation
		if !w.entry.suspended() {
			held.ticks = slices.Clone(w.ticks)
		}
	}
	r.mu.Unlock()
	delta := emptyDelta(cursor)
	next := held
	var err error
	var c *call
	if w.entry != nil {
		c = h.watchCall(w.principal, &w.entry.changes, w.entry.targets)
		next, err = h.deltaOf(ctx, c, w, cursor, held, &delta, reads.project)
		if err == nil {
			err = c.confirmChanges(ctx, &w.entry.changes)
		}
	}
	r.mu.Lock()
	if !r.currentLocked(w) {
		r.mu.Unlock()
		return Delta{}, unknownWatch()
	}
	if w.narrowed != narrowed {
		r.mu.Unlock()
		return Delta{}, historyForbidden()
	}
	if err != nil {
		if errors.Is(err, errRootReplaced) {
			r.endEntryLocked(w.entry, EndReplaced)
			err = unknownWatch()
		}
		r.mu.Unlock()
		return Delta{}, err
	}
	delta.State = stateOf(held.state)
	if held.overflow == w.overflow && !delta.More && (!reads.probe || delta.quiet()) {
		w.overflow = nil
	}
	if reads.probe {
		r.mu.Unlock()
		return delta, nil
	}
	w.unread &^= held.state
	w.resets &^= held.events
	r.refreshPluginLocked(w.entry, c, generation, next.signature)
	if len(held.ticks) != 0 && w.tickSeq == held.tickSeq {
		w.ticks = nil
		w.nudge &^= flagLive
	}
	if w.links == held.links {
		w.links, w.telling = w.links.unread(held.findings), w.telling.unread(held.findings)
		if w.telling == nil {
			w.nudge &^= flagLinks
		}
	}
	w.cleared, w.health, w.lastReach = next.cleared, next.health, next.signature
	// A worker may have restored the reach while this read was still returning a different one.
	if e := w.entry; e != nil && w.live && e.applied != held.applied && !e.suspended() && e.signature != w.lastReach && w.interested() {
		w.nudge |= flagData
		r.queueLocked(w)
		r.signal()
	}
	r.mu.Unlock()
	return delta, nil
}

// The plugin's admitted read did the work that the pump does for a window.
// An invalidation while it ran wins, and its wake will ask for a fresh read.
func (r *registry) refreshPluginLocked(e *entry, c *call, generation, signature uint64) {
	if e == nil || e.principal.Kind() != invocation.KindPlugin || generation != e.generation {
		return
	}
	if e.suspended() || signature != e.signature {
		e.resolved = generation
		changed := r.reindexLocked(e, c.reach, signature)
		if e.deferred != nil {
			r.replayLocked(e, changed)
			r.signal()
		}
	}
	if !e.dirty && !c.reach.RetryAt().IsZero() {
		e.reach = c.reach
		r.retryPartialLocked(e)
		r.signal()
	}
}

// A held watch has the same refusal order as a fresh registration. A cursor
// must not be an oracle for an agent with no readable connection.
func (c *call) openDelta(ctx context.Context, w *watch, cursor string) (watchPosition, error) {
	entry := w.entry
	agent := w.principal.Kind() == invocation.KindAgent
	var position watchPosition
	var err error
	if !agent {
		if position, err = c.positionOf(w, cursor); err != nil {
			return position, err
		}
	}
	if c.reach, err = c.hub.watchReach(ctx, w.principal, &entry.changes, entry.targets, entry.admission); err != nil {
		return position, c.words(ctx, err)
	}
	if !agent {
		return position, nil
	}
	if !agentCanWatch(c.reach, entry.changes.Root) {
		return position, historyForbidden()
	}
	return c.positionOf(w, cursor)
}

// deltaOf reads the changes part of a watch: the reach of the caller now, whether the history is there, and, when nothing says the watcher must read again, the window after the
// cursor. It answers what the watch holds of the reach and the history after the read, which the read commits when it ends well.
func (h *Hub) deltaOf(ctx context.Context, c *call, w *watch, cursor string, held watchRead, out *Delta, project func(*Delta)) (watchRead, error) {
	entry := w.entry
	position, err := c.openDelta(ctx, w, cursor)
	if err != nil {
		return held, err
	}
	allow := c.reach.Allow()
	environments := environmentsWhere(allow, everyPopulation)
	next := held
	next.signature = h.watches.signatureOf(allow)
	causes := held.events
	var want []liveWant
	if entry.ticks != nil {
		want = h.watches.establish(ctx, w, c.reach, next.signature, held.follow)
		if slices.ContainsFunc(held.ticks, func(id string) bool { return wantsLive(want, id) }) {
			causes |= resetLive
		}
	}
	if held.follow {
		if err = h.checkFollow(ctx, w, c.reach, want); err != nil {
			return held, err
		}
	}
	if entry.ticks != nil && ctx.Err() != nil {
		return held, ctx.Err()
	}
	if held.links != nil && permitsRoot(ctx, entry.admission, entry.changes.Root) {
		next.events |= held.links.readable(c.reach, entry.changes.Root, held.findings)
	}
	// What the cursor stands for was read under the reach it was made under: a reach that is another says that the watcher must read again. From here the position is that of the
	// reach of this moment, so that every cursor made from it says so.
	if next.signature != position.reach {
		causes |= ResetReach.bit()
		position.reach = next.signature
	} else if cursor != "" && position.grants != c.grants {
		// A revocation followed by a re-grant can leave the same reach. The old position must not continue.
		return held, refusedCursor()
	}
	unavailable, err := h.unavailable(ctx, c)
	if err != nil {
		return held, err
	}
	if unavailable && held.follow {
		return held, ErrFollowNotCovered
	}
	causes |= h.historyChanges(&next, environments, unavailable)
	switch {
	case causes != 0:
		if err = h.resetOf(ctx, c, causes, &position, cursor, !unavailable, out); err != nil {
			return held, err
		}
		return next, c.checkResetRoot(ctx, entry, out.Settled)
	case next.events&resetLinks != 0 && (unavailable || len(allow) == 0):
		return next, h.resetOf(ctx, c, resetLinks, &position, cursor, false, out)
	case unavailable || len(allow) == 0:
		// Nothing says that the watcher must read again, and nothing can be read: the cursor stays where it is.
		out.Coverage = emptyCoverageOf(c)
		return next, nil
	}
	return h.projectedWindow(ctx, c, entry, position, held.health, next, cursor, out, project)
}

func (h *Hub) historyChanges(next *watchRead, environments []graphhistory.Environment, unavailable bool) resets {
	var causes resets
	before := next.health
	next.health = 0
	switch {
	case unavailable:
		next.health = healthUnavailable
		if before&healthUnavailable == 0 {
			// Recovery is reported by the first read that succeeds (see takeNodes).
			causes |= ResetUnavailable.bit()
		}
	case slices.ContainsFunc(environments, h.gate.ClearingIn):
		next.health = healthClearing
		if before&healthClearing == 0 {
			causes |= ResetCleared.bit()
		}
	}
	if cleared := h.gate.ClearedIn(environments); next.cleared != cleared {
		next.cleared = cleared
		causes |= ResetCleared.bit()
	}
	return causes
}

func (h *Hub) projectedWindow(
	ctx context.Context, c *call, entry *entry, position watchPosition, held health, next watchRead, cursor string, out *Delta, project func(*Delta),
) (watchRead, error) {
	start := position
	position.skip = [3]int{}
	if err := h.windowOf(ctx, c, entry, &position, held, &next, cursor, out); err != nil {
		return next, err
	}
	if project != nil && out.Reset == nil {
		project(out)
		out.Position = FollowPosition{bound: c.bound, op: OperationWatch, start: start, paged: start.end != "" || out.More}
		out.Position.start.grants, out.Position.start.end = c.grants, position.end
		if position.end != "" {
			out.Settled = Instant(position.end)
		}
		// Resume a split page only after the exact same projection. Neither
		// withheld entries nor keys count towards a client's prefix.
		skip := start.skip
		if skip[0] > len(out.Nodes) || skip[1] > len(out.Edges) || skip[2] > len(out.Runs) {
			return next, h.resetOf(ctx, c, ResetExpired.bit(), &position, cursor, true, out)
		}
		out.Nodes, out.Edges, out.Runs = out.Nodes[skip[0]:], out.Edges[skip[1]:], out.Runs[skip[2]:]
		if start.end == "" && cursor != "" && out.quiet() {
			// The watermark may have moved solely because of a withheld row.
			out.Cursor, out.Settled = cursor, Instant(position.after)
		}
	}
	if next.overflow != nil && out.Reset == nil && next.overflow.touched(c.reach, out) {
		return next, h.resetOf(ctx, c, ResetOverflow.bit(), &position, cursor, true, out)
	}
	return next, nil
}

// The sink loses population names on overflow. Only changes in the caller's
// projected feed at that commit in that environment prove it. An older
// readable change is not evidence about a later, anonymous notification.
func (b overflowBatch) touched(reach access.Reach, d *Delta) bool {
	touched := func(r Resource, when Instant) bool {
		if r.Reference == nil {
			return false
		}
		ref, why := reach.Ref(r.PluginID, r.Route, *r.Reference)
		until, ok := b[ref.Environment]
		at, _ := graphhistory.Instant(when).Micros()
		return why == access.Reads && ok && (until == 0 || at == until)
	}
	for i := range d.Nodes {
		if touched(d.Nodes[i].Resource, d.Nodes[i].At) {
			return true
		}
	}
	for i := range d.Edges {
		if touched(d.Edges[i].Source, d.Edges[i].At) || touched(d.Edges[i].Target, d.Edges[i].At) {
			return true
		}
	}
	for i := range d.Runs {
		for j := range d.Runs[i].Links {
			if touched(d.Runs[i].Links[j].Resource, d.Runs[i].Recorded) {
				return true
			}
		}
	}
	return false
}

// positionOf is the position a cursor gives: the one the watch begins at, under the reach it was taken under, when the caller gives none.
func (c *call) positionOf(w *watch, cursor string) (watchPosition, error) {
	if cursor == "" {
		return positionAfter(w.start, w.base), nil
	}
	return c.openPosition(cursor)
}

// unavailable says that the history cannot be read just now: it is off, closed, or failed. What else it says is the host's words.
func (h *Hub) unavailable(ctx context.Context, c *call) (bool, error) {
	var target Target
	info, err := h.available(ctx, target)
	switch {
	case err == nil:
		c.horizons = info.Horizons
		return false, nil
	case errors.Is(err, graphhistory.ErrUnavailable), errors.Is(err, graphhistory.ErrClosed):
		return true, nil
	}
	return false, c.words(ctx, err)
}

// resetOf tells the watcher to read again what it follows, with the cause, and the connections that it reads now. The cursor goes on from where the history stands for the reach of
// this moment, which the watcher keeps: what it reads of what it follows is its own, and what commits after it is told by the delta that follows. A history that cannot be asked, or a
// reach that holds nothing, leaves the window where it began, under the reach of this moment: the reset is told once, and the watcher reads again when it can.
func (h *Hub) resetOf(ctx context.Context, c *call, causes resets, position *watchPosition, cursor string, readable bool, out *Delta) error {
	*out = emptyDelta(cursor)
	cause := causes.causeOf()
	out.Reset = &Reset{Cause: cause, Connections: c.readingConnections(cause)}
	out.Coverage = emptyCoverageOf(c)
	allow := c.reach.Allow()
	if !readable || len(allow) == 0 {
		out.Cursor = c.cursorAt("", position)
		return nil
	}
	settled, err := h.settledFor(ctx, allow)
	if err != nil {
		return c.words(ctx, err)
	}
	out.Cursor = c.cursorAt(settled, position)
	out.Settled = Instant(settled)
	return nil
}

// cursorAfter is the cursor of a window that begins after an instant, under the reach that has the signature.
func (c *call) cursorAfter(after graphhistory.Instant, reach uint64) string {
	position := positionAfter(after, reach)
	return c.sealPosition(&position)
}

// cursorAt is the cursor of a window that begins after the instant the history settled at, under the reach of the position, and, when the history says no instant, after where the
// window of the position began: that window is read again.
func (c *call) cursorAt(settled graphhistory.Instant, from *watchPosition) string {
	return c.cursorAfter(cmp.Or(settled, from.after), from.reach)
}

// readingConnections lists the connections of the reach that read, in the caller's terms: for a reset that tells of a change in a source, the ones that the host's sources read as well,
// which the history does not.
func (c *call) readingConnections(cause ResetCause) []WatchedConnection {
	connections := c.reach.Connections()
	reading := make([]WatchedConnection, 0, len(connections))
	for i := range connections {
		if connections[i].Reason == access.Reads || cause == ResetLive && readsReason(connections[i].Reason) {
			reading = append(reading, WatchedConnection{Plugin: connections[i].Plugin, Connection: connections[i].Connection})
		}
	}
	return reading
}

// windowOf reads one page of the window after the position: the changes of the populations, or of the neighbourhood, and the runs that touched the populations, which end where the
// changes end so that one cursor serves both. A window that reaches before the start of the history, which the history says, is no delta but a reset: it would be incomplete.
func (h *Hub) windowOf(
	ctx context.Context, c *call, entry *entry, position *watchPosition, held health, next *watchRead, cursor string, out *Delta,
) error {
	win := windowRead{c: c, entry: entry, position: position, held: held, next: next, cursor: cursor, out: out}
	if position.nodes.state != feedDone || next.events&(resetLinks|resetLive) != 0 {
		if stop, err := h.takeNodes(ctx, &win); err != nil || stop {
			return err
		}
	}
	if (entry.changes.Root == nil || c.principal.Kind() == invocation.KindPlugin) && position.runs.state != feedDone {
		if stop, err := h.takeRuns(ctx, &win); err != nil || stop {
			return err
		}
	}
	out.More = position.nodes.state == feedMore || position.runs.state == feedMore
	switch {
	case out.More:
		out.Cursor = c.sealPosition(position)
	case position.end != "":
		out.Cursor = c.cursorAt(position.end, position)
	}
	if out.Settled == "" {
		out.Settled = Instant(position.end)
	}
	return nil
}

// windowRead is the read of one window of a watch: the call, where the window stands, what the watch held of the health of the history, and what the read says.
type windowRead struct {
	c        *call
	entry    *entry
	position *watchPosition
	held     health
	next     *watchRead
	cursor   string
	out      *Delta
}

// takeNodes reads one page of the feed of changes and puts it in the delta. A window that reaches before the start of the history, which the history says, is no delta but a reset:
// what it says would be incomplete. It says that the window ends here: for a reset, and for a history that cannot be read (see failedWindow).
func (h *Hub) takeNodes(ctx context.Context, win *windowRead) (bool, error) {
	live := win.next.events & (resetLinks | resetLive)
	page, read, err := h.readNodes(ctx, win.c, win.entry, win.position, live != 0)
	if err != nil {
		return true, h.failedWindow(ctx, win, err)
	}
	win.position.nodes = feedPosition{state: feedDone, cursor: ""}
	if !read {
		if live != 0 {
			return true, h.resetOf(ctx, win.c, live, win.position, win.cursor, true, win.out)
		}
		return false, nil
	}
	switch {
	case win.held&healthUnavailable != 0:
		// The history answers again: what the watcher last saw of it is stale.
		win.resetAt(ResetUnavailable, page.Settled)
		return true, nil
	case page.Coverage.BeforeHistoryStart:
		win.resetAt(ResetExpired, page.Settled)
		return true, nil
	case live != 0:
		win.resetAt(live.causeOf(), page.Settled)
		return true, nil
	}
	return false, h.takePage(ctx, win.c, &page, win.entry.changes.Root != nil && win.entry.linking, win.position, win.out)
}

// resetAt tells the watcher to read again, with the cause, and goes on from the instant a read that was made says its answer is complete up to.
func (win *windowRead) resetAt(cause ResetCause, settled graphhistory.Instant) {
	*win.out = emptyDelta(win.cursor)
	win.out.Reset = &Reset{Cause: cause, Connections: win.c.readingConnections(cause)}
	win.out.Coverage = emptyCoverageOf(win.c)
	win.out.Cursor, win.out.Settled = win.c.cursorAt(graphhistory.Instant(settledOf(settled)), win.position), settledOf(settled)
}

// readNodes reads one page of the feed of the changes of a watch: those of its populations, or those around its root. It says that nothing was read for a root that the reach does
// not name, which is followed once it does.
func (h *Hub) readNodes(ctx context.Context, c *call, entry *entry, position *watchPosition, resetting bool) (graphhistory.ChangesResult, bool, error) {
	allow := c.reach.Allow()
	cursor, limit := "", 0
	if c.principal.Kind() == invocation.KindPlugin {
		limit = pluginWatchEntries
	}
	var end graphhistory.Instant
	if resetting {
		// A live reset still has to notice an expired window or recovery. One row suffices.
		limit = 1
	} else if position.nodes.state == feedMore {
		cursor = position.nodes.cursor
	} else if c.principal.Kind() == invocation.KindAgent {
		// On replay of a cut first page there is no history cursor to pin
		// its end. A later commit must remain in the following window.
		end = position.end
	}
	if root := entry.changes.Root; root != nil {
		ref, why := c.reach.Ref(root.Target.PluginID, root.Target.Route, *root.Target.Reference)
		if why != access.Reads || !permitsRoot(ctx, entry.admission, root) {
			var none graphhistory.ChangesResult
			return none, false, nil
		}
		query := graphhistory.ChangesQuery{
			Root: ref, Up: root.Up, Down: root.Down, Relationships: root.Relationships, Links: entry.linking, Weak: false,
			From: position.after, To: end, Limit: limit, Cursor: cursor, Allow: allow,
		}
		if entry.linking && !resetting {
			c.root, c.target, query.To = ref, root.Target, position.end
			c.beginLinks(ctx, LinksStrong, root.Relationships)
			out, err := c.changePage(ctx, query, nil)
			return out, true, err
		}
		c.target = root.Target
		out, err := c.readChanges(ctx, query)
		return out, true, err
	}
	out, err := h.reader.PopulationChanges(ctx, graphhistory.PopulationChangesQuery{
		Populations: allow, From: position.after, To: end, Limit: limit, Cursor: cursor, Allow: allow,
	})
	if err == nil {
		err = checkChangePage(&out, limit, allow, 0, 0)
	}
	return out, true, err
}

// takePage puts a page of the feed of changes in the delta, and keeps where the feed stands: the window ends at the Settled of its first page, so that a change that commits late is
// in the window that follows.
func (h *Hub) takePage(ctx context.Context, c *call, page *graphhistory.ChangesResult, keyed bool, position *watchPosition, out *Delta) error {
	nodes, err := c.nodeChangesOf(ctx, page.Nodes)
	if err != nil {
		return err
	}
	edges, err := c.edgeChangesOf(ctx, page.Links, keyed)
	if err != nil {
		return err
	}
	keys, err := c.keyChangesOf(ctx, page.Keys)
	if err != nil {
		return err
	}
	coverage, err := c.coverageOf(page.Coverage)
	if err != nil {
		return err
	}
	out.Nodes, out.Edges, out.Keys, out.Coverage, out.Truncation = nodes, edges, keys, coverage, truncationOf(page.Truncation)
	out.Settled = settledOf(page.Settled)
	if position.end == "" {
		position.end = graphhistory.Instant(out.Settled)
	}
	if page.Next != "" {
		position.nodes = feedPosition{state: feedMore, cursor: page.Next}
	}
	return nil
}

// takeRuns reads one page of the runs that touched the populations of the watch, in the window of the changes, and puts it in the delta. A window that is empty holds none. It says that
// the window ends here, for a history that cannot be read.
func (h *Hub) takeRuns(ctx context.Context, win *windowRead) (bool, error) {
	position, out := win.position, win.out
	from, _ := position.after.Micros()
	to, _ := position.end.Micros()
	if to != 0 && to <= from {
		position.runs = feedPosition{state: feedDone, cursor: ""}
		return false, nil
	}
	cursor := ""
	if position.runs.state == feedMore {
		cursor = position.runs.cursor
	}
	allow := win.c.reach.Allow()
	scope := win.c.changeScope(nil)
	if root := win.entry.changes.Root; root != nil {
		ref, why := win.c.reach.Ref(root.Target.PluginID, root.Target.Route, *root.Target.Reference)
		if why != access.Reads || position.end == "" || !permitsRoot(ctx, win.entry.admission, root) {
			position.runs = feedAfter("")
			return false, nil
		}
		// As for Changes, use the union of the walks at both ends of the
		// pinned window, even on a continuation with no more node changes.
		walk := graphhistory.ChangesQuery{
			Root: ref, Up: root.Up, Down: root.Down, Relationships: root.Relationships, From: position.after, To: position.end,
			Links: false, Weak: false, Limit: 0, Cursor: "", Allow: allow,
		}
		var page graphhistory.ChangesResult
		if err := scope.prepare(ctx, &walk, &page, true); err != nil {
			return true, h.failedWindow(ctx, win, err)
		}
	} else {
		scope.members = make(map[graphhistory.Ref]bool)
	}
	query := graphhistory.PopulationActionRunsQuery{Populations: scope.runPopulations(), From: position.after, To: position.end, Limit: 0, Cursor: cursor, Allow: allow}
	if win.c.principal.Kind() == invocation.KindPlugin {
		query.Limit = pluginWatchRuns
	}
	feed, err := scope.runPage(ctx, query, 0)
	if err != nil {
		return true, h.failedWindow(ctx, win, err)
	}
	page := &feed.out
	runs, err := win.c.runChangesOf(ctx, page, win.next.detail, &out.Truncation)
	if err != nil {
		return false, err
	}
	out.Runs = runs
	position.runs = feedPosition{state: feedDone, cursor: ""}
	if page.Next != "" {
		position.runs = feedPosition{state: feedMore, cursor: page.Next}
	}
	return false, nil
}

// failedWindow turns what a feed answered with that is no page into what a watch tells: a history that cannot be read is told when it begins to be one, and not again while it lasts.
// The delta it leaves holds no page: what the window read of the feed before is dropped with it.
func (h *Hub) failedWindow(ctx context.Context, win *windowRead, err error) error {
	switch {
	case errors.Is(err, errRootReplaced):
		return err
	case errors.Is(err, graphhistory.ErrNotFound):
		win.next.health |= healthClearing
		if win.held&healthClearing == 0 {
			return h.resetOf(ctx, win.c, ResetCleared.bit(), win.position, win.cursor, false, win.out)
		}
	case errors.Is(err, graphhistory.ErrUnavailable), errors.Is(err, graphhistory.ErrClosed):
		win.next.health |= healthUnavailable
		if win.held&healthUnavailable == 0 {
			return h.resetOf(ctx, win.c, ResetUnavailable.bit(), win.position, win.cursor, false, win.out)
		}
	default:
		return win.c.words(ctx, err)
	}
	*win.out = emptyDelta(win.cursor)
	win.out.Coverage = emptyCoverageOf(win.c)
	return nil
}

// keyChangesOf names the resources that gained or lost keys in the caller's terms. It tells the kind of the key and the relationship, and never the value.
func (c *call) keyChangesOf(ctx context.Context, in []graphhistory.KeyChange) ([]KeyChange, error) {
	keys := make([]KeyChange, 0, len(in))
	for i := range in {
		change := &in[i]
		resource, err := c.resourceOf(ctx, change.Ref, "")
		if err != nil {
			return nil, err
		}
		keys = append(keys, KeyChange{
			Kind: ChangeKind(change.Kind), At: Instant(change.At), AtGap: Instant(change.AtGap), Resource: resource, KeyKind: change.Key.Kind, Relationship: change.Key.Relationship,
		})
	}
	return keys, nil
}

// runChangesOf names the resources that the runs of a page touched in the caller's terms, and decides what the caller is told of each run: the whole of it for a person at a window of the
// host, and for every other caller a name of the hub's in place of the identifier of the run, no session label and no parameter hash. A run that touched more resources than a delta lists
// says so in the truncation.
func (c *call) runChangesOf(ctx context.Context, page *graphhistory.PopulationActionRunsResult, detail Detail, truncation *Truncation) ([]RunChange, error) {
	var names hash.Hash
	if detail != DetailFull {
		names = c.hub.rows.mac()
	}
	linkLimit := MaxWatchRunLinks
	if c.operation == OperationWatch && c.principal.Kind() == invocation.KindPlugin {
		linkLimit = pluginWatchLinks
	}
	runs := make([]RunChange, 0, len(page.Runs))
	for i := range page.Runs {
		run := &page.Runs[i]
		change := RunChange{
			Recorded: Instant(run.Recorded), RunID: "", ActionID: run.ActionID, ActorKind: run.ActorKind, SessionLabel: "", ParamsHash: "", Started: Instant(run.Started), Finished: Instant(run.Finished),
			Outcome: run.Outcome, Incomplete: run.Incomplete, Links: make([]RunLink, 0, min(len(run.Links), linkLimit)),
		}
		if detail == DetailFull {
			change.RunID, change.SessionLabel, change.ParamsHash = run.RunID, run.SessionLabel, run.ParamsHash
		} else {
			change.RunID = rowKeyOf(names, run.RunID)
		}
		for j := range run.Links {
			if j == linkLimit {
				truncation.Truncated = true
				if !slices.Contains(truncation.Causes, CauseRows) {
					truncation.Causes = append(truncation.Causes, CauseRows)
				}
				break
			}
			link := &run.Links[j]
			resource, err := c.resourceOf(ctx, link.Node, link.Incarnation)
			if err != nil {
				return nil, err
			}
			change.Links = append(change.Links, RunLink{Resource: resource, Role: link.Role, Disposition: link.Disposition})
		}
		runs = append(runs, change)
	}
	return runs, nil
}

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
// watch follows, which a watch is told when it starts to; what it refuses is a caller whose rules refuse a connection it names (a watch is never held beside a connection its
// caller may not read, or told anything of one), a caller that reads no graph, a retired owner, a request that is not valid, a root whose reference names an incarnation that is not the one the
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

// ErrFollowNotCovered means an action's answer cannot be kept current by this watch.
var ErrFollowNotCovered = errors.New("changes to a followed resource type are not being recorded")

// WatchFollow holds a native change watch only if the history covers every followed type.
// Unlike a page watching the recording state, an action cannot treat an empty watch as live.
func (h *Hub) WatchFollow(ctx context.Context, principal invocation.Principal, changes WatchChanges) (Watch, error) {
	request := WatchRequest{Changes: &changes, State: nil, Notify: false, Load: "", Replaces: "", Cursor: ""}
	return h.watch(ctx, principal, request, DetailTrimmed, true)
}

func (h *Hub) coversFollow(changes *WatchChanges, reach access.Reach) bool {
	if !h.gate.Active() || len(reach.Allow()) == 0 {
		return false
	}
	for i := range changes.Connections {
		connection := &changes.Connections[i]
		if !h.gate.Enabled(connection.PluginID, connection.Connection) {
			return false
		}
		key := access.Key{Plugin: connection.PluginID, Connection: connection.Connection}
		for _, typ := range connection.Types {
			if !reach.Observes(key, typ) {
				return false
			}
		}
	}
	return true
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
		principal: principal, request: &request, state: nil, detail: h.actionDetail(ctx, principal, detail), reach: access.Reach{}, admission: nil,
		base: 0, gen: 0, agentGen: 0, start: "", cleared: "", resumed: false, swap: false,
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
		if err == nil && follow && !h.coversFollow(changes, n.reach) {
			err = ErrFollowNotCovered
		}
	}
	w, err := h.watches.finishAdmission(&n, err)
	if err != nil {
		return Watch{}, err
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

// beginWatch works out what a watch of changes begins with, with no read of the history: the position of the cursor it continues, the reach of the caller, which must refuse none of
// the connections the watch names, and what the history says of the clearing of what it reads. It returns the call, which seals the cursor the watch is given.
func (h *Hub) beginWatch(ctx context.Context, principal invocation.Principal, changes *WatchChanges, n *newWatchFor) (*call, error) {
	c := h.watchCall(principal, changes, changes.targets())
	if cursor := n.request.Cursor; cursor != "" {
		position, err := c.openPosition(cursor)
		if err != nil {
			return nil, err
		}
		if position.grants != c.grants {
			return nil, refusedCursor()
		}
		n.start, n.base, n.resumed = position.after, position.reach, true
	}
	if linksFor(principal.Kind()) {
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
	if (len(c.extra) > 0 && (len(reach.Connections()) != len(c.extra) || deniedWatch(reach))) ||
		(principal.Kind() == invocation.KindAgent && len(reach.Connections()) == 0) {
		// A watch is held for what its caller may read and for nothing else, so that nothing that happens to a connection that it may not is ever told to it: it is refused as a
		// read of the connection is.
		return nil, c.refusal(ctx, access.NotPermitted)
	}
	c.reach, n.reach = reach, reach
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

func deniedWatch(reach access.Reach) bool {
	return slices.ContainsFunc(reach.Connections(), func(connection access.Connection) bool { return connection.Reason == access.NotPermitted })
}

// watchReach applies the same boundary on registration, on every refresh and on each read, and narrows the reach to the scopes that the changes follow.
func (h *Hub) watchReach(ctx context.Context, principal invocation.Principal, changes *WatchChanges, targets []invocation.Target, admission *invocation.Request) (access.Reach, error) {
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
	return h.next(ctx, principal, token, cursor, wait, detail, false, nil)
}

// NextFollow waits for a native follow until a change, loss of coverage or cancellation.
// It shares the registry's waiter accounting and wakeups, not a page's wait deadline.
func (h *Hub) NextFollow(ctx context.Context, principal invocation.Principal, token, cursor string) (Delta, error) {
	return h.next(ctx, principal, token, cursor, 0, DetailTrimmed, true, nil)
}

// ReadPool runs one read of a call in the pool that bounds the calls that read, and answers what the read returned. It lets a caller that is bounded by a pool wait for a change
// without holding a place of it: see [Hub.NextIn].
type ReadPool func(ctx context.Context, read func(context.Context) error) error

// NextIn is Next for a caller that bounds the calls that read with a pool and must not hold a place of it while it waits, as a call of an agent that waits up to MaxWatchWait does: each
// read it makes, the first and the one after a wait, is run by pool, and the wait between them is run by none. Everything else is Next: the call is counted among the waiters of the watch
// before the first read, so that a change that commits after it is told to it, and a call that the pool refuses is no read and leaves the watch as it was. A nil pool runs every read as the call is.
// Each read is made in the reach of its moment, narrowed to the scopes that the watch names (see [WatchConnection.Scope]).
func (h *Hub) NextIn(ctx context.Context, principal invocation.Principal, token, cursor string, wait time.Duration, detail Detail, pool ReadPool) (Delta, error) {
	return h.next(ctx, principal, token, cursor, wait, detail, false, pool)
}

func (h *Hub) next(ctx context.Context, principal invocation.Principal, token, cursor string, wait time.Duration, detail Detail, follow bool, pool ReadPool) (Delta, error) {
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
	detail = h.actionDetail(ctx, principal, min(w.detail, detail))
	if wait == 0 && !follow {
		delta, _, readErr := h.readIn(ctx, w, cursor, detail, false, pool)
		return delta, readErr
	}
	return h.await(ctx, w, cursor, wait, detail, pool)
}

// readIn makes one read of a watch in the pool, when there is one, and says whether it told nothing. follow is as [Hub.read] takes it.
func (h *Hub) readIn(ctx context.Context, w *watch, cursor string, detail Detail, follow bool, pool ReadPool) (Delta, bool, error) {
	if pool == nil {
		return h.read(ctx, w, cursor, detail, follow)
	}
	var delta Delta
	var quiet bool
	err := pool(ctx, func(readCtx context.Context) error {
		var readErr error
		delta, quiet, readErr = h.read(readCtx, w, cursor, detail, follow)
		return readErr
	})
	return delta, quiet, err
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
func (h *Hub) await(ctx context.Context, w *watch, cursor string, wait time.Duration, detail Detail, pool ReadPool) (Delta, error) {
	r := h.watches
	if err := r.join(w); err != nil {
		return Delta{}, err
	}
	defer r.leave(w)
	var expired chan struct{}
	var timer Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	over := false
	for {
		wake := r.listen(w)
		delta, quiet, err := h.readIn(ctx, w, cursor, detail, wait == 0, pool)
		if err != nil || !quiet || over {
			return delta, err
		}
		if wait > 0 && timer == nil {
			elapsed := make(chan struct{})
			expired, timer = elapsed, r.clock.AfterFunc(wait, func() { close(elapsed) })
		}
		select {
		case <-wake:
		case <-expired:
			over = true
		case <-ctx.Done():
			return Delta{}, h.Words(ctx, OperationWatch, ctx.Err())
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
	return Delta{
		Cursor: cursor, More: false, Settled: "", Coverage: emptyCoverage(), Truncation: Truncation{Truncated: false, Causes: []Cause{}},
		Nodes: []NodeChange{}, Edges: []EdgeChange{}, Keys: []KeyChange{}, Runs: []RunChange{}, Reset: nil, State: StateFlags{Recording: false, Record: false},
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
	links     *linkBatch
	cleared   graphhistory.Instant
	health    health
	detail    Detail
	signature uint64
	applied   uint64
}

// read makes one read of a watch and says whether it told nothing.
func (h *Hub) read(ctx context.Context, w *watch, cursor string, detail Detail, follow bool) (Delta, bool, error) {
	r := h.watches
	r.mu.Lock()
	if !r.currentLocked(w) {
		r.mu.Unlock()
		return Delta{}, false, unknownWatch()
	}
	narrowed := w.narrowed
	held := watchRead{follow: follow, state: w.unread, events: w.resets, links: w.links, cleared: w.cleared, health: w.health, detail: detail, signature: w.lastReach, applied: 0}
	if w.entry != nil {
		held.applied = w.entry.applied
	}
	r.mu.Unlock()
	delta := emptyDelta(cursor)
	next := held
	var err error
	if w.entry != nil {
		next, err = h.deltaOf(ctx, w, cursor, held, &delta)
	}
	r.mu.Lock()
	if !r.currentLocked(w) {
		r.mu.Unlock()
		return Delta{}, false, unknownWatch()
	}
	if w.narrowed != narrowed {
		r.mu.Unlock()
		return Delta{}, false, historyForbidden()
	}
	if err != nil {
		if errors.Is(err, errRootReplaced) {
			r.endEntryLocked(w.entry, EndReplaced)
			err = unknownWatch()
		}
		r.mu.Unlock()
		return Delta{}, false, err
	}
	w.unread &^= held.state
	w.resets &^= held.events
	if w.links == held.links {
		w.links, w.telling = nil, nil
		w.nudge &^= flagLinks
	}
	w.cleared, w.health, w.lastReach = next.cleared, next.health, next.signature
	// A worker may have restored the reach while this read was still returning a different one.
	if e := w.entry; e != nil && w.live && e.applied != held.applied && !e.suspended() && e.signature != w.lastReach && w.interested() {
		w.nudge |= flagData
		r.queueLocked(w)
		r.signal()
	}
	r.mu.Unlock()
	delta.State = stateOf(held.state)
	return delta, delta.quiet(), nil
}

// deltaOf reads the changes part of a watch: the reach of the caller now, whether the history is there, and, when nothing says the watcher must read again, the window after the
// cursor. It answers what the watch holds of the reach and the history after the read, which the read commits when it ends well.
func (h *Hub) deltaOf(ctx context.Context, w *watch, cursor string, held watchRead, out *Delta) (watchRead, error) {
	entry := w.entry
	c := h.watchCall(w.principal, &entry.changes, entry.targets)
	position, err := c.positionOf(w, cursor)
	if err != nil {
		return held, err
	}
	if c.reach, err = h.watchReach(ctx, w.principal, &entry.changes, entry.targets, entry.admission); err != nil {
		return held, c.words(ctx, err)
	}
	if w.principal.Kind() == invocation.KindAgent && (len(c.reach.Connections()) == 0 || deniedWatch(c.reach)) {
		return held, c.refusal(ctx, access.NotPermitted)
	}
	if held.follow && !h.coversFollow(&entry.changes, c.reach) {
		return held, ErrFollowNotCovered
	}
	allow := c.reach.Allow()
	environments := environmentsWhere(allow, everyPopulation)
	next := held
	causes := held.events
	if held.links != nil && held.links.readable(c.reach, entry.changes.Root) && permitsRoot(ctx, entry.admission, entry.changes.Root) {
		next.events |= resetLinks
	}
	// What the cursor stands for was read under the reach it was made under: a reach that is another says that the watcher must read again. From here the position is that of the
	// reach of this moment, so that every cursor made from it says so.
	next.signature = h.watches.signatureOf(allow)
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
	next.health = 0
	switch {
	case unavailable && held.follow:
		return held, ErrFollowNotCovered
	case unavailable:
		next.health = healthUnavailable
		if held.health&healthUnavailable == 0 {
			// The history went away. That it is back is told by the first read that it answers (see takeNodes), and not before.
			causes |= ResetUnavailable.bit()
		}
	case slices.ContainsFunc(environments, h.gate.ClearingIn):
		next.health = healthClearing
		if held.health&healthClearing == 0 {
			causes |= ResetCleared.bit()
		}
	}
	if next.cleared = h.gate.ClearedIn(environments); next.cleared != held.cleared {
		causes |= ResetCleared.bit()
	}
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
	return next, h.windowOf(ctx, c, entry, &position, held.health, &next, cursor, out)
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
	out.Reset = &Reset{Cause: causes.causeOf(), Connections: c.readingConnections()}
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

// readingConnections lists the connections of the reach that read, in the caller's terms.
func (c *call) readingConnections() []WatchedConnection {
	connections := c.reach.Connections()
	reading := make([]WatchedConnection, 0, len(connections))
	for i := range connections {
		if connections[i].Reason == access.Reads {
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
	if position.nodes.state != feedDone || next.events&resetLinks != 0 {
		if stop, err := h.takeNodes(ctx, &win); err != nil || stop {
			return err
		}
	}
	if entry.changes.Root == nil && position.runs.state != feedDone {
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
	links := win.next.events&resetLinks != 0
	page, read, err := h.readNodes(ctx, win.c, win.entry, win.position, links)
	if err != nil {
		return true, h.failedWindow(ctx, win, err)
	}
	win.position.nodes = feedPosition{state: feedDone, cursor: ""}
	if !read {
		if links {
			return true, h.resetOf(ctx, win.c, resetLinks, win.position, win.cursor, true, win.out)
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
	case links:
		win.resetAt(ResetLinks, page.Settled)
		return true, nil
	}
	return false, h.takePage(ctx, win.c, &page, win.entry.changes.Root != nil && win.entry.linking, win.position, win.out)
}

// resetAt tells the watcher to read again, with the cause, and goes on from the instant a read that was made says its answer is complete up to.
func (win *windowRead) resetAt(cause ResetCause, settled graphhistory.Instant) {
	*win.out = emptyDelta(win.cursor)
	win.out.Reset = &Reset{Cause: cause, Connections: win.c.readingConnections()}
	win.out.Coverage = emptyCoverageOf(win.c)
	win.out.Cursor, win.out.Settled = win.c.cursorAt(graphhistory.Instant(settledOf(settled)), win.position), settledOf(settled)
}

// readNodes reads one page of the feed of the changes of a watch: those of its populations, or those around its root. It says that nothing was read for a root that the reach does
// not name, which is followed once it does.
func (h *Hub) readNodes(ctx context.Context, c *call, entry *entry, position *watchPosition, resetting bool) (graphhistory.ChangesResult, bool, error) {
	allow := c.reach.Allow()
	cursor, limit := "", 0
	if resetting {
		// A link reset still has to notice an expired window or recovery. One row suffices.
		limit = 1
	} else if position.nodes.state == feedMore {
		cursor = position.nodes.cursor
	}
	if root := entry.changes.Root; root != nil {
		ref, why := c.reach.Ref(root.Target.PluginID, root.Target.Route, *root.Target.Reference)
		if why != access.Reads || !permitsRoot(ctx, entry.admission, root) {
			var none graphhistory.ChangesResult
			return none, false, nil
		}
		query := graphhistory.ChangesQuery{
			Root: ref, Up: root.Up, Down: root.Down, Relationships: root.Relationships, Links: entry.linking, Weak: false,
			From: position.after, To: "", Limit: limit, Cursor: cursor, Allow: allow,
		}
		if entry.linking && !resetting {
			c.root, c.target, query.To = ref, root.Target, position.end
			c.beginLinks(LinksStrong, root.Relationships)
			out, err := c.changePage(ctx, query, nil)
			return out, true, err
		}
		c.target = root.Target
		out, err := c.readChanges(ctx, query)
		return out, true, err
	}
	out, err := h.reader.PopulationChanges(ctx, graphhistory.PopulationChangesQuery{
		Populations: allow, From: position.after, To: "", Limit: limit, Cursor: cursor, Allow: allow,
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
	query := graphhistory.PopulationActionRunsQuery{Populations: allow, From: position.after, To: position.end, Limit: 0, Cursor: cursor, Allow: allow}
	scope := win.c.changeScope(nil)
	scope.members = make(map[graphhistory.Ref]bool)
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
	runs := make([]RunChange, 0, len(page.Runs))
	for i := range page.Runs {
		run := &page.Runs[i]
		change := RunChange{
			RunID: "", ActionID: run.ActionID, ActorKind: run.ActorKind, SessionLabel: "", ParamsHash: "", Started: Instant(run.Started), Finished: Instant(run.Finished),
			Outcome: run.Outcome, Incomplete: run.Incomplete, Links: make([]RunLink, 0, min(len(run.Links), MaxWatchRunLinks)),
		}
		if detail == DetailFull {
			change.RunID, change.SessionLabel, change.ParamsHash = run.RunID, run.SessionLabel, run.ParamsHash
		} else {
			change.RunID = rowKeyOf(names, run.RunID)
		}
		for j := range run.Links {
			if j == MaxWatchRunLinks {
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

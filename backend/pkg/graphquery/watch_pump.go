package graphquery

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The pump is the one goroutine of the registry. It sleeps until an input marks something or its one timer is due, and then, with no lock held across any call out of the
// registry, it does what is due, in this order: it holds the entries by the reaches that the workers computed since its last turn, starts the computation of the reach of the entries
// whose reach may have changed, takes in what the host says of the state of the connections, produces the entries that were marked and whose interval allows (a watch of a
// neighbourhood asks the history, with a page of one, whether anything changed after what it last read), tells the watches that have something to be told and whose own interval
// allows, and arms the timer for the nearest time that something is due. A turn does a bounded amount of work: it makes at most MaxPeeksPerStep reads of the history and leaves the
// rest of what it has read to the turn that follows, and every call into the history ends when pumpReadTimeout has passed on the clock of the registry. It asks the host nothing that
// a plugin answers: what a connection observes is asked by the workers of the reaches, off the pump, and a turn that finds a reach computed applies it and goes on; the question of
// whether a watch may be told of a connection uses its own admission and the rules alone (see permitsState). Nudges are handed to the owners (see tellLocked).

// run is the pump.
func (r *registry) run(ctx context.Context) {
	defer r.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		}
		r.step(ctx)
	}
}

// reachWork is an entry whose reach is computed again, with what the computation needs of it.
type reachWork struct {
	e          *entry
	principal  invocation.Principal
	generation uint64
}

// reachDone is a reach that was computed again, and waits for a turn of the pump to apply it.
type reachDone struct {
	e          *entry
	generation uint64
	reach      access.Reach
	signature  uint64
	failed     bool
}

// peekWork is an entry that is produced by a read of the history: a watch of a neighbourhood nudges only if the neighbourhood changed.
type peekWork struct {
	e         *entry
	signature uint64
	root      graphhistory.Ref
	walk      *WatchRoot
	reach     access.Reach
	// from is the Settled of the last read, empty when there is none and the read learns where the entry stands.
	from graphhistory.Instant
}

// peekDone is what a read of the history said of an entry.
type peekDone struct {
	work    *peekWork
	changed bool
	settled graphhistory.Instant
	err     error
}

// stateChange holds only the flags this watch may receive from a batch.
type stateChange struct {
	w        *watch
	narrowed uint64
	bits     flags
}

// step does what is due.
func (r *registry) step(ctx context.Context) {
	r.turns.Add(1)
	now := r.clock.Now()
	if r.armed && !now.Before(r.armedAt) {
		// The timer was due: it called signal, and it is spent.
		r.armed = false
	}

	r.mu.Lock()
	r.applyReachedLocked(now)
	reaches, retry := r.takeReachesLocked(now)
	marks, whole, recipients := r.takeStateLocked()
	r.mu.Unlock()

	r.computeReaches(reaches)
	for i := range recipients {
		recipients[i].bits = r.marksFor(ctx, recipients[i].w, marks, whole)
	}
	if ctx.Err() != nil {
		return
	}

	r.mu.Lock()
	for _, change := range recipients {
		if change.bits != 0 && change.w.live && change.w.narrowed == change.narrowed {
			r.stateLocked(change.w, change.bits)
		}
	}
	peeks, waiting, carried := r.dueEntriesLocked(now)
	links, linkWait := r.takeLinksLocked(now)
	r.mu.Unlock()

	done := r.peeksOf(ctx, peeks)
	for i := range links {
		links[i].admit(ctx)
	}
	if ctx.Err() != nil {
		return
	}

	r.mu.Lock()
	r.applyPeeksLocked(done)
	r.publishLinksLocked(links, now)
	wait := r.dueWatchesLocked(now)
	r.mu.Unlock()

	r.arm(now, sooner(sooner(retry, linkWait), sooner(wait, waiting)))
	if carried {
		// The entries that this turn left unread are read by the next, at once: they are due, and nothing else would wake the pump for them.
		r.signal()
	}
}

// bounded is the context of a call of the pump into the host or the history: it ends when the registry closes, and when pumpReadTimeout has passed on the clock of the registry.
func (r *registry) bounded(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	timer := r.clock.AfterFunc(pumpReadTimeout, cancel)
	return ctx, func() {
		timer.Stop()
		cancel()
	}
}

// reachOf computes the reach of a principal for the targets, within the bound of a call of the pump.
func (r *registry) reachOf(ctx context.Context, work reachWork) (access.Reach, error) {
	ctx, release := r.bounded(ctx)
	defer release()
	reach, err := r.hub.watchReach(ctx, work.principal, &work.e.changes, work.e.targets, work.e.admission)
	if ended := ctx.Err(); ended != nil {
		return access.Reach{}, ended
	}
	return reach, err
}

// sooner is the earlier of two times, and the one that is set when the other is not.
func sooner(a, b time.Time) time.Time {
	switch {
	case a.IsZero():
		return b
	case b.IsZero() || a.Before(b):
		return a
	}
	return b
}

// arm keeps the one timer of the registry armed for the nearest time something is due, and none when nothing is. A timer that is armed for a time no later than that wakes the pump
// in time, and the pump arms it again.
func (r *registry) arm(now, due time.Time) {
	if due.IsZero() {
		if r.armed {
			r.timer.Stop()
			r.armed = false
		}
		return
	}
	if r.armed && !r.armedAt.After(due) {
		return
	}
	if r.armed {
		r.timer.Stop()
	}
	r.timer, r.armed, r.armedAt = r.clock.AfterFunc(max(due.Sub(now), 0), r.signal), true, due
}

// takeReachesLocked takes the entries whose reach is computed again, as many as there are free workers (MaxReachWorkers). An entry that a worker computes now stays on the list: it is
// computed once more when that computation is done, however many times the host said meanwhile that it changed, and the entries that wait for a worker wait in the order they were made
// dirty. A registry that is closed computes none.
func (r *registry) takeReachesLocked(now time.Time) ([]reachWork, time.Time) {
	var retry time.Time
	if r.closed {
		return nil, retry
	}
	var work []reachWork
	kept := r.dirty[:0]
	for _, e := range r.dirty {
		switch {
		case !e.live:
			e.dirty = false
		case now.Before(e.retryAt):
			kept = append(kept, e)
			retry = sooner(retry, e.retryAt)
		case e.principal.Kind() == invocation.KindPlugin:
			// Never ask the plugin for a catalog from a pump worker. Its
			// next slotted read will refresh the index under its own deadline.
			e.dirty, e.retryAt = false, time.Time{}
			for _, w := range e.watches {
				r.wakeLocked(w)
			}
		case e.computing || r.reaching >= MaxReachWorkers:
			kept = append(kept, e)
		default:
			e.dirty, e.computing, e.retryAt = false, true, time.Time{}
			r.reaching++
			work = append(work, reachWork{e: e, principal: e.principal, generation: e.generation})
		}
	}
	clear(r.dirty[len(kept):])
	r.dirty = kept
	return work, retry
}

// takeStateLocked snapshots each recipient once, not once per marked connection. Boundary checks run without the lock.
func (r *registry) takeStateLocked() (map[access.Key]stateMark, uint64, []stateChange) {
	marks, whole := r.stateMarks, r.wholeHistory
	if len(marks) == 0 && whole == 0 {
		return nil, 0, nil
	}
	r.stateMarks, r.wholeHistory = nil, 0
	recipients := make([]stateChange, 0, len(r.stateAll))
	take := func(watches []*watch) {
		for _, w := range watches {
			recipients = append(recipients, stateChange{w: w, narrowed: w.narrowed, bits: 0})
		}
	}
	take(r.stateAll)
	if whole != 0 {
		for _, index := range r.conns {
			take(index.state)
		}
	} else {
		for key := range marks {
			if index := r.conns[key]; index != nil {
				take(index.state)
			}
		}
	}
	return marks, whole, recipients
}

func (r *registry) marksFor(ctx context.Context, w *watch, marks map[access.Key]stateMark, whole uint64) flags {
	var bits flags
	check := func(key access.Key, mark stateMark) {
		add := StateFlags{Recording: mark.recording >= w.order, Record: mark.record >= w.order}.bits() &^ bits
		if add != 0 && r.permitsState(ctx, w.state, key) {
			bits |= add
		}
	}
	if !w.state.global {
		check(w.state.key, stateMark{recording: whole, record: 0})
		check(w.state.key, marks[w.state.key])
		return bits
	}
	// The history as a whole is no connection's: a watch of every connection is told of it, whatever it may read and though nothing is observed.
	if whole >= w.order {
		bits = StateFlags{Recording: true, Record: false}.bits()
	}
	for key, mark := range marks {
		check(key, mark)
		if bits == flagsState {
			break
		}
	}
	return bits
}

// computeReaches starts the computation of the reaches that were taken, each on a goroutine of its own, and returns at once: what a connection observes is asked of the host, which
// after a change asks the plugin of the connection for its catalog, and the pump waits for no plugin.
func (r *registry) computeReaches(work []reachWork) {
	for i := range work {
		r.workers.Add(1)
		go r.computeReach(work[i])
	}
}

// computeReach hands even failures back to the pump. The entry stays suspended until a current answer is applied.
func (r *registry) computeReach(work reachWork) {
	defer r.workers.Done()
	reach, err := r.reachOf(r.ctx, work)
	if errors.Is(err, access.ErrDenied) || errors.Is(err, graphhistory.ErrInvalid) {
		// Denied or no longer representable by the connection's scopes: neither is a transient failure.
		reach, err = access.Reach{}, nil
	}
	done := reachDone{e: work.e, generation: work.generation, reach: reach, signature: 0, failed: err != nil}
	if !done.failed {
		done.signature = r.signatureOf(reach.Allow())
	}
	r.mu.Lock()
	r.reaching--
	if !r.closed {
		r.reached = append(r.reached, done)
	}
	r.mu.Unlock()
	r.signal()
}

const reachRetryFactor = 2

// applyReachedLocked only resumes an entry on a current, successful answer. A newer invalidation has
// already queued another computation. Failures share the pump's timer and back off up to one read timeout.
func (r *registry) applyReachedLocked(now time.Time) {
	for i := range r.reached {
		done := &r.reached[i]
		e := done.e
		e.computing = false
		if !e.live {
			continue
		}
		if done.failed {
			e.backoff = min(pumpReadTimeout, max(WatchInterval, reachRetryFactor*e.backoff))
			e.retryAt = now.Add(e.backoff)
			if !e.dirty {
				e.dirty = true
				r.dirty = append(r.dirty, e)
			}
			continue
		}
		if done.generation != e.generation {
			continue
		}
		e.resolved, e.backoff = done.generation, 0
		e.applied++
		r.applyLiveLocked(e, done.reach)
		changed := r.reindexLocked(e, done.reach, done.signature)
		r.replayTicksLocked(e)
		r.retryPartialLocked(e)
		if e.deferred != nil {
			r.replayLocked(e, changed)
		}
		for _, w := range e.watches {
			w.links = w.links.retained(e)
			w.telling = w.telling.retained(e)
			if w.telling == nil {
				w.nudge &^= flagLinks
			}
			if w.lastReach != done.signature && w.interested() {
				w.nudge |= flagData
				r.queueLocked(w)
			}
		}
	}
	clear(r.reached)
	r.reached = r.reached[:0]
}

// replayLocked intersects the old index's marks with the new reach. A page may already have read that
// narrower reach: it needs commits to retained populations, but must hear nothing of the populations it lost.
func (r *registry) replayLocked(e *entry, changed bool) {
	marks := e.deferred
	e.deferred = nil
	var reset resets
	marked := false
	if !changed {
		for _, bits := range marks {
			reset |= bits
		}
		r.markLocked(e, reset)
		return
	}
	// An empty scope on either side matches every scope. An environment-only mark covers every type.
	take := func(p graphhistory.Population) {
		if bits, ok := marks[p]; ok {
			marked = true
			reset |= bits
		}
	}
	allow := e.reach.Allow()
	for _, p := range allow {
		p.Scope = ""
		take(p)
		p.Type = ""
		take(p)
	}
	var set graphhistory.AllowSet
	laid := false
	for p, bits := range marks {
		if p.Scope == "" {
			continue
		}
		if !laid {
			set, laid = graphhistory.NewAllowSet(allow), true
		}
		if set.Within(p.Environment, graphhistory.Unit{Type: p.Type, Scope: p.Scope}) {
			marked = true
			reset |= bits
		}
	}
	if marked {
		r.markLocked(e, reset)
	}
}

// Live graph changes are coarser than history commits. Coalesce them
// independently; they never spend a data interval.
const linkInterval = time.Second

type linkWork struct {
	e     *entry
	marks []linkMark
}

func (r *registry) takeLinksLocked(now time.Time) ([]linkWork, time.Time) {
	var work []linkWork
	var waiting time.Time
	kept := r.linkPending[:0]
	for _, e := range r.linkPending {
		if e.suspended() {
			kept = append(kept, e)
			continue
		}
		if root := e.changes.Root; root != nil && !e.reads(rootKey(root)) {
			e.linkMarks = nil
			continue
		}
		e.linkMarks = slices.DeleteFunc(e.linkMarks, func(mark linkMark) bool { return !e.reads(mark.key) })
		if len(e.linkMarks) == 0 {
			continue
		}
		if due := e.lastLinks.Add(linkInterval); !e.lastLinks.IsZero() && now.Before(due) {
			waiting = sooner(waiting, due)
			kept = append(kept, e)
			continue
		}
		work = append(work, linkWork{e: e, marks: e.linkMarks})
		e.linkMarks = nil
	}
	clear(r.linkPending[len(kept):])
	r.linkPending = kept
	return work, waiting
}

func rootKey(root *WatchRoot) access.Key {
	return access.Key{Plugin: root.Target.PluginID, Connection: root.Target.Route.Connection}
}

// Boundary callbacks must never run under the registry lock or on a source goroutine.
func (work *linkWork) admit(ctx context.Context) {
	e := work.e
	if !permitsRoot(ctx, e.admission, e.changes.Root) {
		work.marks = nil
		return
	}
	work.marks = slices.DeleteFunc(work.marks, func(mark linkMark) bool {
		return !permitsConnection(ctx, e.admission, mark.key)
	})
}

func (r *registry) publishLinksLocked(work []linkWork, now time.Time) {
	for _, item := range work {
		e := item.e
		if !e.live || len(item.marks) == 0 {
			continue
		}
		if e.suspended() {
			for _, mark := range item.marks {
				r.holdLinkLocked(e, mark)
			}
			continue
		}
		for _, w := range e.watches {
			batch := item.forWatch(w.order)
			if batch == nil {
				continue
			}
			e.lastLinks, w.links = now, batch.merged(w.links)
			if w.interested() {
				w.telling = batch.merged(w.telling)
				w.nudge |= flagLinks
				r.queueLocked(w)
			}
		}
	}
}

func (work *linkWork) forWatch(order uint64) *linkBatch {
	var keys []liveKey
	for _, mark := range work.marks {
		if order <= mark.order {
			keys = append(keys, liveKey{key: mark.key, cause: resetLinks})
		}
		if order <= mark.liveOrder && work.e.reads(mark.key) {
			keys = append(keys, liveKey{key: mark.key, cause: resetLive})
		}
	}
	if len(keys) == 0 {
		return nil
	}
	return &linkBatch{keys: keys}
}

// Never modify a batch while a read or the outbox can be checking it outside the registry lock.
func (b *linkBatch) merged(previous *linkBatch) *linkBatch {
	if previous == nil {
		return b
	}
	if b == nil {
		return previous
	}
	keys := b.keys
	for _, key := range previous.keys {
		if !slices.Contains(keys, key) {
			if len(keys) == len(b.keys) {
				keys = slices.Clone(keys)
			}
			keys = append(keys, key)
		}
	}
	if len(keys) == len(b.keys) {
		return b
	}
	return &linkBatch{keys: keys}
}

func (b *linkBatch) permitted(ctx context.Context, e *entry, policy *access.Policy) bool {
	if !permitsRoot(ctx, e.admission, e.changes.Root) {
		return false
	}
	return slices.ContainsFunc(b.keys, func(origin liveKey) bool {
		if origin.cause == resetLive && !policy.Permits(e.admission.Principal(), access.HostKey()) {
			return false
		}
		return permitsConnection(ctx, e.admission, origin.key)
	})
}

// Check each origin against the current reach, not the union of every origin
// in the batch: losing one connection must not disclose its live reset through
// an unrelated key change that remains readable. A read is told of findings only
// when it is the person's own, for a watch that asked.
func (b *linkBatch) readable(reach access.Reach, root *WatchRoot, findings bool) resets {
	if root != nil && !readsConnection(reach, rootKey(root)) {
		return 0
	}
	var causes resets
	for _, origin := range b.keys {
		if origin.cause == resetLinks {
			if readsConnection(reach, origin.key) {
				return resetLinks // A link reset takes precedence and also refreshes the picture.
			}
		} else if findings && readsConnection(reach, origin.key) {
			causes = resetLive
		}
	}
	if causes == resetLive && root != nil {
		// A connection that is not recorded is served live, and checks judge it: only a refusal hides the root.
		if _, why := reach.Ref(root.Target.PluginID, root.Target.Route, *root.Target.Reference); !readsReason(why) {
			return 0
		}
	}
	return causes
}

// A batch already published can still be waiting for a read, a watch interval or an outbox.
func (b *linkBatch) retained(e *entry) *linkBatch {
	if b == nil {
		return nil
	}
	if root := e.changes.Root; root != nil && !e.reads(rootKey(root)) {
		return nil
	}
	return b.without(func(origin liveKey) bool {
		return !e.reads(origin.key)
	})
}

// A read without the window's stamp cannot see or consume a private mark.
func (b *linkBatch) unread(findings bool) *linkBatch {
	if findings {
		return nil
	}
	return b.without(func(origin liveKey) bool { return origin.cause != resetLive })
}

func (b *linkBatch) without(drop func(liveKey) bool) *linkBatch {
	if b == nil || !slices.ContainsFunc(b.keys, drop) {
		return b
	}
	if len(b.keys) == 1 {
		return nil
	}
	keys := slices.DeleteFunc(slices.Clone(b.keys), drop)
	if len(keys) == 0 {
		return nil
	}
	return &linkBatch{keys: keys}
}

// stateLocked puts state on a watch: it holds it until a read takes it, and tells the watch when it is told of things.
func (r *registry) stateLocked(w *watch, bits flags) {
	w.unread |= bits
	if w.interested() {
		w.nudge |= bits
		r.queueLocked(w)
	}
}

// touchLocked says that something the entry follows has something to read: its watches that are told of things are to be told.
func (r *registry) touchLocked(e *entry) {
	for _, w := range e.watches {
		if w.interested() {
			w.nudge |= flagData
			r.queueLocked(w)
		}
	}
}

// dueEntriesLocked produces the entries that were marked and whose interval allows. An entry of connections is produced by the mark alone: what a commit names is exact. An entry of a
// neighbourhood is produced by a read, which is returned: at most MaxPeeksPerStep of them, the entries that were served longest ago first, so that one owner's many entries cannot
// keep another's from being read; the rest stay marked, and the answer says that the next turn must read them. The watches of such an entry that hold a reset that no read has taken
// are told by the mark alone unless a named root needs a check for replacement; the others are told only if the read finds the
// neighbourhood changed, so that a watch that never reads does not make a mark of its own tell the watches that do. It answers the time the nearest entry that must wait for its
// interval is due, zero when none waits.
func (r *registry) dueEntriesLocked(now time.Time) ([]*peekWork, time.Time, bool) {
	var waiting time.Time
	var reading []*entry
	kept := r.marked[:0]
	for _, e := range r.marked {
		if !e.live {
			e.marked = false
			continue
		}
		if e.suspended() {
			kept = append(kept, e)
			continue
		}
		if due := e.last.Add(WatchInterval); !e.last.IsZero() && now.Before(due) {
			kept = append(kept, e)
			waiting = sooner(waiting, due)
			continue
		}
		switch {
		case !e.interested():
			// The mark goes before the entry is read, so that a commit that comes after the read marks it again and is not lost.
			e.marked = false
		case e.changes.Root == nil || e.principal.Kind() == invocation.KindPlugin:
			// A node-only peek would miss runs touching the neighbourhood of a plugin.
			// Let the pooled stream read intersect both feeds with the walk.
			e.marked, e.last = false, now
			r.touchLocked(e)
		case r.touchResetsLocked(e):
			// Every watch that is told of things was told: there is nobody left to read the neighbourhood for.
			e.marked, e.last = false, now
		default:
			reading = append(reading, e)
		}
	}
	carried := len(reading) > MaxPeeksPerStep
	if carried {
		slices.SortStableFunc(reading, func(a, b *entry) int { return a.last.Compare(b.last) })
		kept = append(kept, reading[MaxPeeksPerStep:]...)
		reading = reading[:MaxPeeksPerStep]
	}
	clear(r.marked[len(kept):])
	r.marked = kept
	peeks := make([]*peekWork, 0, len(reading))
	for _, e := range reading {
		e.marked, e.last = false, now
		if work := r.peekOf(e); work != nil {
			peeks = append(peeks, work)
		}
	}
	return peeks, waiting, carried
}

// touchResetsLocked marks the watches that have a reset and says whether the pump may skip the read. A commit alongside a reset may still have replaced a named root.
func (r *registry) touchResetsLocked(e *entry) bool {
	all := true
	for _, w := range e.watches {
		switch {
		case !w.interested():
		case w.resets != 0:
			w.nudge |= flagData
			r.queueLocked(w)
		default:
			all = false
		}
	}
	return all && (!e.committed || !namesIncarnation(e.changes.Root.Target.Reference))
}

// interested says that some watch of the entry is told of things.
func (e *entry) interested() bool {
	for _, w := range e.watches {
		if w.interested() {
			return true
		}
	}
	return false
}

// peekOf is the read that produces an entry of a neighbourhood, and none for an entry that has nothing to read yet: a root that no connection of the reach observes, or a reach that
// holds nothing.
func (r *registry) peekOf(e *entry) *peekWork {
	allow := e.reach.Allow()
	if !e.rooted || len(allow) == 0 {
		return nil
	}
	return &peekWork{e: e, signature: e.signature, root: e.root, walk: e.changes.Root, reach: e.reach, from: e.peeked}
}

// peeksOf makes the reads of the entries of neighbourhoods, one at a time: the pump holds no more than one read of the history for all the watches.
func (r *registry) peeksOf(ctx context.Context, work []*peekWork) []peekDone {
	done := make([]peekDone, 0, len(work))
	for _, w := range work {
		if ctx.Err() != nil {
			break
		}
		done = append(done, r.peek(ctx, w))
	}
	return done
}

// peek asks the history whether anything changed in the neighbourhood after what the entry last read, and says nothing of what it is: the answer is dropped. An entry that has read
// nothing yet learns where it stands, which tells its watches that the reach was computed again. A history that is off, or does not answer, is told once.
func (r *registry) peek(ctx context.Context, work *peekWork) peekDone {
	if !r.hub.gate.Active() {
		return peekDone{work: work, changed: false, settled: "", err: graphhistory.ErrUnavailable}
	}
	ctx, release := r.bounded(ctx)
	defer release()
	if !permitsRoot(ctx, work.e.admission, work.walk) {
		return peekDone{work: work, changed: false, settled: "", err: nil}
	}
	allow := work.reach.Allow()
	if work.from == "" {
		out, err := r.hub.reader.PopulationChanges(ctx, graphhistory.PopulationChangesQuery{
			Populations: allow, From: "", To: "", Limit: 1, Cursor: "", Allow: allow,
		})
		if err == nil {
			err = r.hub.checkRoot(ctx, work.root, work.walk.Target.Reference, allow, "", out.Settled)
		}
		return peekDone{work: work, changed: err == nil, settled: out.Settled, err: err}
	}
	query := graphhistory.ChangesQuery{
		Root: work.root, Up: work.walk.Up, Down: work.walk.Down, Relationships: work.walk.Relationships, Links: work.e.linking, Weak: false,
		From: work.from, To: "", Limit: 1, Cursor: "", Allow: allow,
	}
	var out graphhistory.ChangesResult
	var err error
	if admission := work.e.admission; admission != nil && query.Links {
		c := r.hub.begin(OperationWatch, admission.Principal(), work.walk.Target, options{targets: nil, size: false, person: false, stubs: false, detail: DetailTrimmed, anchor: nil})
		c.root, c.reach = work.root, work.reach
		out, err = c.changePage(ctx, query, admission)
	} else {
		out, err = r.hub.rootChanges(ctx, query, work.walk.Target.Reference)
	}
	if err != nil {
		return peekDone{work: work, changed: false, settled: "", err: err}
	}
	// The page is dropped. What it says is that something changed, and a page that has more says it too.
	changed := len(out.Nodes)+len(out.Links)+len(out.Keys) > 0 || out.Next != ""
	// A page's feed is told of runs too, and a run can change nothing of the neighbourhood: one is looked for among what the walk holds.
	if !changed && work.e.changes.Recorded {
		if changed, err = r.ran(ctx, work, query); err != nil {
			return peekDone{work: work, changed: false, settled: "", err: err}
		}
	}
	return peekDone{work: work, changed: changed, settled: out.Settled, err: nil}
}

// ran says whether a run of an action touched the neighbourhood of the entry after what it last read, and says nothing of the run.
func (r *registry) ran(ctx context.Context, work *peekWork, walk graphhistory.ChangesQuery) (bool, error) {
	c := r.hub.begin(OperationWatch, work.e.principal, work.walk.Target, options{targets: nil, size: false, person: false, stubs: false, recorded: false, detail: DetailTrimmed, anchor: nil})
	c.root, c.reach = work.root, work.reach
	// The walk admits each neighbour, as the window that holds the entry.
	scope := c.changeScope(work.e.admission)
	var page graphhistory.ChangesResult
	if err := scope.prepare(ctx, &walk, &page, true); err != nil {
		return false, err
	}
	feed, err := scope.runPage(ctx, graphhistory.PopulationActionRunsQuery{Populations: scope.runPopulations(), From: walk.From, To: "", Limit: 1, Cursor: "", Allow: walk.Allow}, 0)
	if err != nil {
		return false, err
	}
	return len(feed.out.Runs) != 0 || feed.out.Next != "", nil
}

// applyPeeksLocked puts what the reads said on the entries. A read that was made for a reach that the entry no longer has says nothing of it.
func (r *registry) applyPeeksLocked(done []peekDone) {
	for i := range done {
		e := done[i].work.e
		if !e.live || e.signature != done[i].work.signature {
			continue
		}
		if e.suspended() {
			r.markLocked(e, 0)
			continue
		}
		if errors.Is(done[i].err, errRootReplaced) {
			r.endEntryLocked(e, EndReplaced)
			continue
		}
		if done[i].err != nil {
			if !e.failing {
				e.failing = true
				r.touchLocked(e)
			}
			continue
		}
		e.failing = false
		if done[i].settled != "" {
			e.peeked = done[i].settled
			e.peekedAt, _ = done[i].settled.Micros()
		}
		if done[i].changed {
			r.touchLocked(e)
		}
	}
}

// dueWatchesLocked takes the watches that have something to be told and whose interval allows: each is told once, for everything that was marked since it last was. A watch whose
// page hears nudges is told by one, which is handed to its owner (see tellLocked); every call of Next that waits for it is woken. It answers the time the nearest watch that must
// wait for its interval is due.
func (r *registry) dueWatchesLocked(now time.Time) time.Time {
	var waiting time.Time
	kept := r.pending[:0]
	for _, w := range r.pending {
		if !w.live || w.nudge == 0 {
			w.queued = false
			continue
		}
		bits := w.nudge
		if w.entry != nil && w.entry.suspended() {
			bits &^= flagData | flagLinks | flagLive
			if bits == 0 {
				kept = append(kept, w)
				continue
			}
		}
		if due := w.last.Add(WatchInterval); !w.last.IsZero() && now.Before(due) {
			kept = append(kept, w)
			waiting = sooner(waiting, due)
			continue
		}
		var links *linkBatch
		if bits&flagLinks != 0 {
			links, w.telling = w.telling, nil
		}
		if w.notify {
			r.tellLocked(w, Nudge{
				Token: w.token, Data: bits&flagData != 0, Recording: bits&flagRecording != 0, Record: bits&flagRecord != 0, Ended: "",
			}, links, bits&flagLive != 0)
		}
		w.nudge &^= bits
		w.queued, w.last = w.nudge != 0, now
		if w.queued {
			kept = append(kept, w)
		}
		r.wakeLocked(w)
	}
	clear(r.pending[len(kept):])
	r.pending = kept
	return waiting
}

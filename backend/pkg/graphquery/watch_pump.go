package graphquery

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The pump is the one goroutine of the registry. It sleeps until an input marks something or its one timer is due, and then, with no lock held across any call out of the
// registry, it does what is due, in this order: it computes again the reach of the entries whose reach may have changed, takes in what the host says of the state of the
// connections, produces the entries that were marked and whose interval allows (a watch of a neighbourhood asks the history, with a page of one, whether anything changed after what
// it last read), tells the watches that have something to be told and whose own interval allows, and arms the timer for the nearest time that something is due.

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
	e         *entry
	principal invocation.Principal
	targets   []invocation.Target
}

// reachDone is a reach that was computed again.
type reachDone struct {
	e         *entry
	reach     access.Reach
	signature uint64
	failed    bool
}

// peekWork is an entry that is produced by a read of the history: a watch of a neighbourhood nudges only if the neighbourhood changed.
type peekWork struct {
	e         *entry
	signature uint64
	root      graphhistory.Ref
	walk      *WatchRoot
	allow     []graphhistory.Population
	// from is the Settled of the last read, empty when there is none and the read learns where the entry stands.
	from graphhistory.Instant
}

// peekDone is what a read of the history said of an entry.
type peekDone struct {
	work    *peekWork
	changed bool
	settled graphhistory.Instant
	failed  bool
}

// permit is the question of whether a kind of caller may be told of a connection.
type permit struct {
	reach reachKey
	key   access.Key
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
	reaches := r.takeReachesLocked()
	marks, groups := r.takeStateLocked()
	r.mu.Unlock()

	fresh := r.reachesOf(ctx, reaches)
	permitted := r.permitted(ctx, marks, groups)
	if ctx.Err() != nil {
		return
	}

	r.mu.Lock()
	r.applyReachesLocked(fresh)
	r.applyStateLocked(marks, permitted)
	peeks, waiting := r.dueEntriesLocked(now)
	r.mu.Unlock()

	done := r.peeksOf(ctx, peeks)
	if ctx.Err() != nil {
		return
	}

	r.mu.Lock()
	r.applyPeeksLocked(done)
	tell, wait := r.dueWatchesLocked(now)
	ended := r.ended
	r.ended = nil
	r.mu.Unlock()

	if r.nudge != nil {
		for i := range tell {
			r.nudge(tell[i])
		}
		for i := range ended {
			r.nudge(ended[i])
		}
	}
	r.arm(now, sooner(wait, waiting))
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

// takeReachesLocked takes the entries whose reach is computed again.
func (r *registry) takeReachesLocked() []reachWork {
	work := make([]reachWork, 0, len(r.dirty))
	for _, e := range r.dirty {
		e.dirty = false
		if e.live {
			work = append(work, reachWork{e: e, principal: e.principal, targets: e.targets})
		}
	}
	clear(r.dirty)
	r.dirty = r.dirty[:0]
	return work
}

// takeStateLocked takes what the host said of the state of the connections since the last turn, and, when a watch follows the state of every connection, one principal of each
// reach key among those watches, which decides whether the connection may be told to the watches of its kind.
func (r *registry) takeStateLocked() (map[access.Key]flags, map[reachKey]invocation.Principal) {
	marks := r.stateMarks
	r.stateMarks = nil
	if len(marks) == 0 || len(r.stateAll) == 0 {
		return marks, nil
	}
	groups := make(map[reachKey]invocation.Principal)
	for _, w := range r.stateAll {
		groups[reachKeyOf(w.principal)] = w.principal
	}
	return marks, groups
}

// reachesOf computes the reach of each entry again, for the principal of one of its watches.
func (r *registry) reachesOf(ctx context.Context, work []reachWork) []reachDone {
	done := make([]reachDone, 0, len(work))
	for i := range work {
		reach, err := r.hub.policy.Reach(ctx, work[i].principal, work[i].targets)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			// A kind of caller that reads nothing, which is all that Reach refuses, follows nothing: its reach is none.
			reach = access.Reach{}
		}
		done = append(done, reachDone{e: work[i].e, reach: reach, signature: r.signatureOf(reach.Allow()), failed: err != nil})
	}
	return done
}

// permitted says, for each connection that the host said something of, and each kind of caller that follows every connection, whether the kind may read the connection. A
// connection that its rules refuse it is never told to it, not even by when the watch is told: what the state of a connection says is for the callers that may read it.
func (r *registry) permitted(ctx context.Context, marks map[access.Key]flags, groups map[reachKey]invocation.Principal) map[permit]bool {
	if len(marks) == 0 || len(groups) == 0 {
		return nil
	}
	permitted := make(map[permit]bool, len(marks)*len(groups))
	for key := range marks {
		for rk, principal := range groups {
			reach, err := r.hub.policy.Reach(ctx, principal, []invocation.Target{{Provider: key.Plugin, Connection: key.Connection, ResourceType: "", Object: "", Action: "", Scope: nil}})
			connections := reach.Connections()
			permitted[permit{reach: rk, key: key}] = err == nil && len(connections) == 1 && connections[0].Reason != access.NotPermitted
		}
	}
	return permitted
}

// applyReachesLocked holds the entries by the reach that was computed again. An entry whose reach is another is told to its watches: their next read says that the reach changed.
func (r *registry) applyReachesLocked(done []reachDone) {
	for i := range done {
		e := done[i].e
		if e.live && r.reindexLocked(e, done[i].reach, done[i].signature) {
			r.touchLocked(e)
		}
	}
}

// applyStateLocked puts what the host said of the state of the connections on the watches that follow them.
func (r *registry) applyStateLocked(marks map[access.Key]flags, permitted map[permit]bool) {
	for key, bits := range marks {
		if index := r.conns[key]; index != nil {
			for _, w := range index.state {
				r.stateLocked(w, bits)
			}
		}
		for _, w := range r.stateAll {
			if permitted[permit{reach: reachKeyOf(w.principal), key: key}] {
				r.stateLocked(w, bits)
			}
		}
	}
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

// dueEntriesLocked produces the entries that were marked and whose interval allows. An entry of connections is produced by the mark alone: what a commit names is exact. An entry of
// a neighbourhood is produced by a read, which is returned. It answers the time the nearest entry that must wait for its interval is due, zero when none waits.
func (r *registry) dueEntriesLocked(now time.Time) ([]*peekWork, time.Time) {
	var peeks []*peekWork
	var waiting time.Time
	kept := r.marked[:0]
	for _, e := range r.marked {
		if !e.live {
			e.marked = false
			continue
		}
		if due := e.last.Add(WatchInterval); !e.last.IsZero() && now.Before(due) {
			kept = append(kept, e)
			waiting = sooner(waiting, due)
			continue
		}
		// The mark goes before the entry is read, so that a commit that comes after the read marks it again and is not lost.
		e.marked = false
		if !e.interested() {
			continue
		}
		e.last = now
		if e.changes.Root == nil {
			r.touchLocked(e)
			continue
		}
		if work := r.peekOf(e); work != nil {
			peeks = append(peeks, work)
		}
	}
	clear(r.marked[len(kept):])
	r.marked = kept
	return peeks, waiting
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
	return &peekWork{e: e, signature: e.signature, root: e.root, walk: e.changes.Root, allow: allow, from: e.peeked}
}

// peeksOf makes the reads of the entries of neighbourhoods, one at a time: the pump holds no more than one read of the history for all the watches.
func (r *registry) peeksOf(ctx context.Context, work []*peekWork) []peekDone {
	done := make([]peekDone, 0, len(work))
	for _, w := range work {
		done = append(done, r.peek(ctx, w))
	}
	return done
}

// peek asks the history whether anything changed in the neighbourhood after what the entry last read, and says nothing of what it is: the answer is dropped. An entry that has read
// nothing yet learns where it stands, which tells its watches that the reach was computed again. A history that is off, or does not answer, is told once.
func (r *registry) peek(ctx context.Context, work *peekWork) peekDone {
	if !r.hub.gate.Active() {
		return peekDone{work: work, changed: false, settled: "", failed: true}
	}
	ctx, cancel := context.WithTimeout(ctx, pumpReadTimeout)
	defer cancel()
	if work.from == "" {
		out, err := r.hub.reader.PopulationChanges(ctx, graphhistory.PopulationChangesQuery{
			Populations: work.allow[:1], From: "", To: "", Limit: 1, Cursor: "", Allow: work.allow,
		})
		return peekDone{work: work, changed: true, settled: out.Settled, failed: err != nil}
	}
	out, err := r.hub.reader.Changes(ctx, graphhistory.ChangesQuery{
		Root: work.root, Up: work.walk.Up, Down: work.walk.Down, Relationships: work.walk.Relationships, Links: work.walk.Links,
		From: work.from, To: "", Limit: 1, Cursor: "", Allow: work.allow,
	})
	if err != nil {
		return peekDone{work: work, changed: false, settled: "", failed: true}
	}
	// The page is dropped. What it says is that something changed, and a page that has more says it too.
	changed := len(out.Nodes)+len(out.Links)+len(out.Keys) > 0 || out.Next != ""
	return peekDone{work: work, changed: changed, settled: out.Settled, failed: false}
}

// applyPeeksLocked puts what the reads said on the entries. A read that was made for a reach that the entry no longer has says nothing of it.
func (r *registry) applyPeeksLocked(done []peekDone) {
	for i := range done {
		e := done[i].work.e
		if !e.live || e.signature != done[i].work.signature {
			continue
		}
		if done[i].failed {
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
// page hears nudges is told by one; a call of Next that waits for it is woken. It answers the time the nearest watch that must wait for its interval is due.
func (r *registry) dueWatchesLocked(now time.Time) ([]Nudge, time.Time) {
	var tell []Nudge
	var waiting time.Time
	kept := r.pending[:0]
	for _, w := range r.pending {
		if !w.live || w.nudge == 0 {
			w.queued = false
			continue
		}
		if due := w.last.Add(WatchInterval); !w.last.IsZero() && now.Before(due) {
			kept = append(kept, w)
			waiting = sooner(waiting, due)
			continue
		}
		if w.notify {
			tell = append(tell, Nudge{
				Token: w.token, Data: w.nudge&flagData != 0, Recording: w.nudge&flagRecording != 0, Record: w.nudge&flagRecord != 0, Ended: "",
			})
		}
		w.nudge, w.queued, w.last = 0, false, now
		if w.waiters > 0 && w.wake != nil {
			select {
			case w.wake <- struct{}{}:
			default:
			}
		}
	}
	clear(r.pending[len(kept):])
	r.pending = kept
	return tell, waiting
}

package fix

import (
	"context"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// Run is one run of a fix of a finding, and where it stands.
type Run struct {
	FixID string
	// Title is what the check calls the fix, empty until the run has read it and for a fix that has none.
	Title  string
	Record string
	State  State
	// OfRun is the record of the fix that this run undoes, empty for a fix.
	OfRun string
	// Started is when the run was asked for, and Ended when it ended, zero while it has not.
	Started, Ended time.Time
	// Unanswered says that no answer came to the write of the run, which may still be made.
	Unanswered bool
	// Stayed are the paths that the fix wrote and of which the preview of its rollback showed no change back.
	Stayed []string
	// CanRollBack says Rollback takes the record of this run, and that the object was not found gone or replaced when
	// the runs were read. It does not say the rollback will be asked: the finding may be held no longer, which Rollback
	// refuses.
	CanRollBack bool
}

// Runs says what became of the runs of a finding that are remembered, oldest first.
func (c *Coordinator) Runs(ctx context.Context, f Finding) ([]Run, error) {
	if err := admit(ctx, f, ""); err != nil {
		return nil, err
	}
	runs, wrote := c.remembered(f)
	if !slices.ContainsFunc(runs, func(run Run) bool { return run.CanRollBack }) {
		return runs, nil
	}
	// The object can go after its run was decided, which nothing tells the ledger.
	judged, err := c.judge.Judge(ctx, f.Plugin, f.Connection, f.ID)
	if err != nil {
		return nil, err
	}
	for i := range runs {
		// What another plugin suggested is offered for undoing only while it may still suggest that.
		may := wrote[i].lentTo == "" || judged.LentWrites && slices.Contains(judged.LentActions, wrote[i].undo)
		runs[i].CanRollBack = runs[i].CanRollBack && may && !gone(judged, wrote[i].incarnation)
	}
	return runs, nil
}

// UnderWay is where the run of a finding that is under way stands, empty where none is. It reads the ledger alone: a
// list asks it of every finding, and [Coordinator.Runs] judges.
func (c *Coordinator) UnderWay(ctx context.Context, f Finding) (State, error) {
	if err := admit(ctx, f, ""); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if run := c.ledger.live(f); run != nil {
		return run.told(), nil
	}
	return "", nil
}

// boundRun is what a run was bound to that says whether it can be undone now.
type boundRun struct {
	incarnation string
	// lentTo is the plugin that suggested the run, and undo the action that undoes it, both empty where there is none.
	lentTo, undo string
}

// remembered is the runs of a finding as the ledger has them, and what each was bound to.
func (c *Coordinator) remembered(f Finding) ([]Run, []boundRun) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var runs []Run
	var wrote []boundRun
	for _, e := range c.ledger {
		if e.finding == f {
			var left []string
			if !e.state.live() {
				left = e.stayed
			}
			runs = append(runs, Run{
				Stayed: left,
				FixID:  e.fixID, Title: e.title, Record: e.record, State: e.told(), OfRun: e.of, Unanswered: e.unanswered, CanRollBack: e.undoable(),
				Started: e.started, Ended: e.ended,
			})
			was := boundRun{incarnation: e.bound.incarnation, lentTo: e.bound.lentTo, undo: ""}
			if e.undo != nil {
				was.undo = e.undo.action
			}
			wrote = append(wrote, was)
		}
	}
	return runs, wrote
}

// Changed says that a finding changed. It only marks the runs that wait for it and returns.
func (c *Coordinator) Changed(plugin, connection, findingID string) {
	f := Finding{Plugin: plugin, Connection: connection, ID: findingID}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.ledger.live(f); e != nil && e.state == StateVerifying {
		e.dirty = true
		c.wake()
	}
}

// Retired says that nothing of a connection is judged any more: it stopped, or its checks are off. A run that is
// verified is unproven from now on, and one that is running will be when it ends: until then its write is under way
// and the finding stays held. It asks nothing of anyone, so a caller may hold its own lock.
func (c *Coordinator) Retired(plugin, connection string) {
	c.unprove(func(e *entry) bool { return e.finding.Plugin == plugin && e.finding.Connection == connection })
}

// Quarantined says that a check is quarantined on a connection, as Retired does for that check.
func (c *Coordinator) Quarantined(plugin, connection, check string) {
	c.unprove(func(e *entry) bool {
		return e.finding.Plugin == plugin && e.finding.Connection == connection && e.bound.check == check
	})
}

func (c *Coordinator) unprove(of func(*entry) bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.ledger {
		// A run that still asks is refused by its fence, which judges again.
		switch {
		case !of(e):
		case e.state == StateRunning:
			e.lost = true
		case e.state == StateVerifying:
			c.decideLocked(e, StateUnproven)
		}
	}
}

// Removed forgets every run of a connection that was removed, or of every connection of a plugin that was uninstalled
// when connection is empty.
func (c *Coordinator) Removed(plugin, connection string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	before := len(c.ledger)
	c.ledger = slices.DeleteFunc(c.ledger, func(e *entry) bool {
		return e.finding.Plugin == plugin && (connection == "" || e.finding.Connection == connection)
	})
	if len(c.ledger) != before {
		c.changed = true
		c.wake()
	}
}

// Close stops the verification and forgets every run. Nothing is applied after it.
func (c *Coordinator) Close() {
	c.cancel()
	<-c.done
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ledger, c.closed = nil, true
}

// ran records how the run of an entry ended. A run whose outcome is not known is verified as one that succeeded: the
// write may have happened.
func (c *Coordinator) ran(e *entry, snapshot actions.ActionSnapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// A run that was forgotten or decided meanwhile stays as it is.
	if !slices.Contains(c.ledger, e) || e.state != StateAsking && e.state != StateRunning {
		return
	}
	if kind := snapshot.Event.Type; kind != sdkaction.EventComplete && kind != sdkaction.EventUnknown {
		// A question that was declined, that expired or whose window closed leaves no run.
		if e.state == StateAsking {
			c.ledger.forget(e)
			c.changed = true
			c.wake()
			return
		}
		// A failure or a cancel is the plugin's answer that it did not write, or an end before the write: nothing of the
		// run is there to undo. What nobody knows of ends as unknown.
		// Nothing of a rollback that did not write is named as left: all of it is.
		e.undo, e.stayed = nil, nil
		c.decideLocked(e, StateRunFailed)
		return
	}
	e.unanswered = snapshot.Event.Type == sdkaction.EventUnknown
	// A rollback that completed has written, also when its source was lost meanwhile: nothing of it is verified.
	if e.of != "" {
		c.rolledBack(e, snapshot.Event.Type)
		return
	}
	if e.lost {
		c.decideLocked(e, StateUnproven)
		return
	}
	e.state, e.ended, e.dirty = StateVerifying, c.clock.Now(), true
	e.deadline = e.ended.Add(e.verify)
	c.changed = true
	c.wake()
}

func (c *Coordinator) rolledBack(e *entry, kind sdkaction.EventType) {
	if kind != sdkaction.EventComplete {
		c.decideLocked(e, StateUnproven)
		return
	}
	// The fix is undone: it is not offered to be undone again.
	for _, fixed := range c.ledger {
		if fixed.record == e.of && fixed.finding == e.finding {
			fixed.undo = nil
		}
	}
	// A rollback that left some of what the fix wrote has not rolled it back.
	if len(e.stayed) != 0 || e.partial {
		c.decideLocked(e, StateUnproven)
		return
	}
	c.decideLocked(e, StateRolledBack)
}

func (c *Coordinator) decideLocked(e *entry, state State) {
	e.state, e.finished, e.dirty = state, c.clock.Now(), false
	if e.ended.IsZero() {
		e.ended = e.finished
	}
	c.changed = true
	c.wake()
}

// wake makes the worker look again. It never blocks.
func (c *Coordinator) wake() {
	select {
	case c.woken <- struct{}{}:
	default:
	}
}

// work judges the runs that wait, and tells of what changed. It holds one timer, for the earliest deadline, and none
// while no run is verified.
func (c *Coordinator) work(ctx context.Context) {
	defer close(c.done)
	for {
		t := c.next()
		if t.changed && c.published != nil {
			c.published()
		}
		if t.due != nil {
			c.verify(ctx, t.due, t.atDeadline)
			if ctx.Err() == nil {
				continue
			}
		}
		var timer <-chan time.Time
		if !t.next.IsZero() {
			timer = c.clock.After(t.next.Sub(c.clock.Now()))
		}
		select {
		case <-ctx.Done():
			return
		case <-c.woken:
		case <-timer:
		}
	}
}

// turn is what the worker does next.
type turn struct {
	// due is an entry to judge now, or nil, and atDeadline says its time to clear ran out.
	due        *entry
	atDeadline bool
	// next is when the next entry is due, zero while none waits for a time.
	next time.Time
	// changed says a run changed since the last turn.
	changed bool
}

func (c *Coordinator) next() turn {
	now := c.clock.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	t := turn{due: nil, atDeadline: false, next: time.Time{}, changed: c.changed}
	c.changed = false
	for _, e := range c.ledger {
		if e.state != StateVerifying {
			continue
		}
		due := e.deadline
		if !e.again.IsZero() && e.again.Before(due) {
			due = e.again
		}
		if !now.Before(due) || e.dirty {
			e.dirty, e.again = false, time.Time{}
			t.due, t.atDeadline = e, !now.Before(e.deadline)
			return t
		}
		if t.next.IsZero() || due.Before(t.next) {
			t.next = due
		}
	}
	return t
}

// judgeLimit is how long one judgement may wait, so that a type that cannot be locked holds up no other run for longer.
// A judgement that ran out of it proves nothing.
const judgeLimit = 10 * time.Second

// askAgain is after how long a clear that rests on data older than its run is asked again: the signals are read on
// their own, and nothing says when.
const askAgain = time.Minute

func (c *Coordinator) verify(ctx context.Context, e *entry, atDeadline bool) {
	limited, cancel := context.WithTimeout(ctx, judgeLimit)
	defer cancel()
	judged, err := c.judge.Judge(limited, e.finding.Plugin, e.finding.Connection, e.finding.ID)
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// The entry can be decided or forgotten while the finding is judged.
	if !slices.Contains(c.ledger, e) || e.state != StateVerifying {
		return
	}
	if err != nil {
		judged = checks.Judgement{State: checks.JudgeUnproven} //nolint:exhaustruct // Nothing was judged.
	}
	if state := outcome(judged, e, atDeadline); state != StateVerifying {
		c.decideLocked(e, state)
	} else if judged.State == checks.JudgeClear && old(judged, e) {
		e.again = c.clock.Now().Add(askAgain)
	}
}

// old says a judgement rests on data that was read before the run ended, and so says nothing of what the run wrote.
func old(judged checks.Judgement, e *entry) bool {
	return !judged.DataFrom.IsZero() && !judged.DataFrom.After(e.ended)
}

// outcome is what a judgement says of a run that is verified. Only a clear of an object that changed, by the check and
// the params that the run was bound to, shows that the run cleared it.
func outcome(judged checks.Judgement, e *entry, atDeadline bool) State {
	now := boundTo(judged)
	switch {
	case gone(judged, e.bound.incarnation):
		return StateGone
	case judged.State == checks.JudgeClear && proves(judged, now, e):
		return StateCleared
	case !atDeadline:
		return StateVerifying
	// A write that got no answer may still land: that the check fires does not say the run left it so.
	case judged.State == checks.JudgeFires && !old(judged, e) && !e.unanswered:
		return StateNotCleared
	}
	return StateUnproven
}

// gone says a judgement is of no object, or of another one than incarnation names.
func gone(judged checks.Judgement, incarnation string) bool {
	now := judged.Reference.Incarnation
	return judged.State == checks.JudgeGone || now != nil && *now != "" && incarnation != "" && *now != incarnation
}

func proves(judged checks.Judgement, now bound, e *entry) bool {
	sameCheck := now.checkVersion == e.bound.checkVersion && now.params == e.bound.params
	changedSince := now.version != e.bound.version || now.bodyRevision != e.bound.bodyRevision
	return sameCheck && !old(judged, e) && (changedSince || judged.Clocked)
}

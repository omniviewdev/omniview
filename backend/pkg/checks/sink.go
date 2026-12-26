package checks

import (
	"context"
	"time"
)

// TransitionKind says what happened to a finding.
type TransitionKind string

const (
	// TransitionOpened says a check fired on a subject, or on a part of it, that had no finding.
	TransitionOpened TransitionKind = "opened"
	// TransitionCleared says a check evaluated clear on a finding that was live. Only a clear resolves a finding by
	// evaluation.
	TransitionCleared TransitionKind = "cleared"
	// TransitionReopened says a check fired again on a resolved finding that the store still holds: it is open again with
	// the same id and its history.
	TransitionReopened TransitionKind = "reopened"
	// TransitionStale says the engine cannot confirm a live finding, for the cause the finding's Stale mark carries. The
	// finding stays in its state.
	TransitionStale TransitionKind = "stale"
	// TransitionConfirmed says a check fired again on a stale finding: the mark is gone.
	TransitionConfirmed TransitionKind = "confirmed"
	// TransitionReread says a check evaluated clear again on a new version of the subject of a finding that it had
	// cleared. It is no step of the finding's history.
	TransitionReread TransitionKind = "reread"
	// TransitionSuppressed says a suppression now covers a live finding. It is told again if another suppression takes
	// the place of the one that covered it.
	TransitionSuppressed TransitionKind = "suppressed"
	// TransitionUnsuppressed says no suppression covers a finding that one covered: it ended, or it was removed.
	TransitionUnsuppressed TransitionKind = "unsuppressed"
	// TransitionSubjectGone says a complete list of the objects of a population no longer names the subject of a live
	// finding, so the finding is resolved.
	TransitionSubjectGone TransitionKind = "subject-gone"
	// TransitionUpdated says a check fired again on a live finding that is not stale, and the sentence or the severity
	// of the finding changed. The finding as it is now is the payload. A change of evidence alone is not told: evidence
	// is read from the finding when it is wanted.
	TransitionUpdated TransitionKind = "updated"
	// TransitionWithdrawn says the engine no longer runs the check of a live finding on its connection, because the check
	// was turned off, removed or replaced by a new major version, or because the connection was forgotten. It is not a
	// clear: nothing was found to be well, so a history must not read it as one. The finding is resolved, and fires again
	// as reopened if the check runs again.
	TransitionWithdrawn TransitionKind = "withdrawn"
)

// Step is one entry of the bounded list of transitions that a finding keeps.
type Step struct {
	// Kind is what happened.
	Kind TransitionKind
	// At is when, by the injected clock.
	At time.Time
}

// Transition is what the sink is told when a finding changes: the step, and the finding as it was after it. The finding
// is a value the store never changes again, so it is safe to keep and to read from any goroutine.
type Transition struct {
	Step
	// Finding is the finding as it was after the step.
	Finding *Finding
}

// QuarantineCause says why a check was quarantined on a connection.
type QuarantineCause string

const (
	// QuarantineBreaches says the check broke its budget three times within ten minutes.
	QuarantineBreaches QuarantineCause = "breaches"
	// QuarantineFindings says the check held more open findings on the connection than one check may hold.
	QuarantineFindings QuarantineCause = "findings"
	// QuarantineBudget says the checks of the plugin that ships the check held as many findings on the connection as the
	// plugin may hold, and the store had no room for one more: every check of the plugin is quarantined.
	QuarantineBudget QuarantineCause = "budget"
)

// Quarantine is told when a check stops running on a connection because it broke a budget. Its live findings are stale
// until the check runs again.
type Quarantine struct {
	// Connection is the connection the check is quarantined on.
	Connection string
	// Check is the id of the check.
	Check string
	// Cause is the rule the check broke.
	Cause QuarantineCause
	// At is when the check was quarantined.
	At time.Time
}

// Release is told when a check is no longer quarantined on a connection, because a person re-enabled it, or because the
// engine stopped running it altogether (see Store.Withdraw).
type Release struct {
	// Connection is the connection the check was quarantined on.
	Connection string
	// Check is the id of the check.
	Check string
	// At is when the quarantine ended.
	At time.Time
}

// FirstPass is told when a pass over the objects of a type of a connection has ended that was the first of a check: what
// that check did not find on them says something from then on. It may have found nothing, and then nothing else is told.
type FirstPass struct {
	// Connection is the connection and Type the type of the objects.
	Connection, Type string
}

// FirstPassSink is a [FindingSink] that is also told of each [FirstPass], in its order among the rest.
type FirstPassSink interface {
	FirstPassed(ctx context.Context, pass FirstPass)
}

// FindingSink is told what the store does: every transition of every finding, and the start and the end of a
// quarantine. It is the seam that the problems registry and the history take.
//
// The store tells its sink after it has released its lock, from one goroutine for each connection that has something to
// tell, in the order things happened on that connection. A sink may therefore call the store, and a slow sink stalls
// nothing but its own delivery. The queue in front of a sink is not bounded: dropping a transition would lose a record
// of what happened, so a sink that is slower than the engine lets the queue grow, and Stats reports its depth. The
// calls of different connections may run at the same time, so a sink is safe for concurrent use.
//
// The context is the one the store was given: the context of the engine, which carries the caller that background
// evaluation runs as.
type FindingSink interface {
	// Transition tells a finding changed.
	Transition(ctx context.Context, transition Transition)
	// Quarantined tells a check was quarantined on a connection.
	Quarantined(ctx context.Context, quarantine Quarantine)
	// Released tells a quarantine ended.
	Released(ctx context.Context, release Release)
}

// sinkEvent is one thing to tell the sink.
type sinkEvent interface {
	tell(ctx context.Context, sink FindingSink)
}

func (t Transition) tell(ctx context.Context, sink FindingSink) { sink.Transition(ctx, t) }

func (q Quarantine) tell(ctx context.Context, sink FindingSink) { sink.Quarantined(ctx, q) }

func (r Release) tell(ctx context.Context, sink FindingSink) { sink.Released(ctx, r) }

func (f FirstPass) tell(ctx context.Context, sink FindingSink) {
	if to, ok := sink.(FirstPassSink); ok {
		to.FirstPassed(ctx, f)
	}
}

// sinkQueue is what is waiting to be told for one connection. Its goroutine runs while it is not empty and ends when it is:
// at rest nothing of the store is running.
type sinkQueue struct {
	events  []sinkEvent
	running bool
}

// listening reports whether anything is told: a store with no sink, or one that is closed, tells nothing.
func (s *Store) listening() bool { return s.sink != nil && !s.closed }

// enqueue queues e for delivery to the sink and starts the goroutine of the connection if none is running. The store's
// lock is held.
func (s *Store) enqueue(connection string, e sinkEvent) {
	if !s.listening() {
		return
	}
	waiting := s.queues[connection]
	if waiting == nil {
		waiting = new(sinkQueue)
		s.queues[connection] = waiting
	}
	waiting.events = append(waiting.events, e)
	s.pending++
	if !waiting.running {
		waiting.running = true
		s.active++
		go s.deliver(connection, waiting)
	}
}

// deliver tells the events of one connection in order, without the lock, until none is left. It stops telling when the
// context of the store ends: what is queued then is dropped, as the engine is going away.
func (s *Store) deliver(connection string, waiting *sinkQueue) {
	for {
		s.mu.Lock()
		batch := waiting.events
		if len(batch) == 0 {
			waiting.running = false
			if s.queues[connection] == waiting {
				delete(s.queues, connection)
			}
			s.active--
			s.idle.Broadcast()
			s.mu.Unlock()
			return
		}
		waiting.events = nil
		s.mu.Unlock()

		for told := 0; told < len(batch) && s.ctx.Err() == nil; told++ {
			batch[told].tell(s.ctx, s.sink)
		}

		s.mu.Lock()
		s.pending -= len(batch)
		s.mu.Unlock()
	}
}

// Flush blocks until everything told so far has reached the sink and the goroutines that told it have stopped. It is for
// shutdown and for tests. It must not be called from a sink, which would wait for itself.
func (s *Store) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.active > 0 {
		s.idle.Wait()
	}
}

// Close stops the store from telling anything more and waits for what is being told to reach the sink. A change after
// Close still takes effect in the store but is not told. It must not be called from a sink.
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for s.active > 0 {
		s.idle.Wait()
	}
}

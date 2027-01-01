package resource

import (
	"context"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A session that follows its source and lost it is opened again by the host, without anybody asking.
//
// A stream that breaks is opened again after 1, 5 and 15 s (sourceReopenBackoff), and its readers are told that it loads. A session that failed, because those were used up or because its
// source ended with an error, is opened again after 5, 10, 20, 40 and then every 60 s, each up to a quarter longer, for as long as somebody reads it, and its readers are told nothing of an attempt until it gives rows: a
// page that says what failed does not change to loading and back each time. Only a failure that can pass is retried: not a refusal, and not a request that the source cannot serve.
//
// The health check of the connection (connection_life_health.go) decides whether an attempt is made at all. While the server does not answer, the one check of the connection is all that is asked of
// it, whatever the number of pages, and the first check that is answered opens the sessions of the connection again. Those are also the ones that are read once, or were refused: they are not
// opened again by themselves, and what failed them may have ended with the outage (wakesLocked). A connection that is stopped has no check, so nothing of it is opened.
//
// The sessions of a connection are opened sourceRetrySpacing apart, and those of a plugin sourceRetryPace apart: many pages that fail together do not come back together.
//
// The session's lock guards retry, retries, retrying, followed and quiet.

const (
	sourceRetryFirst   = 5 * time.Second
	sourceRetryLongest = time.Minute
	// sourceRetryDoublings is how often the wait doubles before it is the longest.
	sourceRetryDoublings = 4
	// sourceRetryJitter is the part of a wait, at most, that is added to it at random: one in so many.
	sourceRetryJitter = 4
	// sourceRetrySpacing and sourceRetryPace are the least time between two sessions of a connection, and of a plugin, that are opened again.
	sourceRetrySpacing = 200 * time.Millisecond
	sourceRetryPace    = 25 * time.Millisecond
)

// opensAgainLocked says that the session failed, that somebody reads it, and that it still is what they asked for: not an object that is read in another way now, and not a binding that never
// matched its catalog, whose every open resets the connection (invalidateBinding). The caller holds the session's lock.
func (s *sourceSession) opensAgainLocked() bool {
	return !s.closed && !s.objectRetired && !s.readBindingRetired && s.status.State == sourceStateFailed && s.status.Error != nil && len(s.ownerSet()) != 0
}

// wakesLocked says that the end of an outage is a reason to open the failed session again, once: a page shows it, or it retries anyway. The caller holds the session's lock.
func (s *sourceSession) wakesLocked() bool {
	return s.retriesLocked() || s.opensAgainLocked() && s.hasRowReader() && apperror.ClassOf(s.readFailureCode) != apperror.ClassInvalid
}

// retriesLocked says that the session failed, that opening it again can help, and that somebody reads it. The caller holds the session's lock.
func (s *sourceSession) retriesLocked() bool {
	if s.mode != resourcev2.SourceModeSnapshotAndUpdates || !s.opensAgainLocked() {
		return false
	}
	if _, denied := sourceFailureClass(s.status.Error); denied {
		return false
	}
	switch apperror.ClassOf(s.readFailureCode) {
	case apperror.ClassOffline, apperror.ClassRetrying, apperror.ClassInternal:
		return true
	case apperror.ClassDenied, apperror.ClassBusy, apperror.ClassInvalid:
	}
	return false
}

// retryLaterLocked waits to open a session that just failed again, longer for each failure in a row. A session that followed its source for sourceRetryLongest begins anew. The caller holds
// the session's lock.
func (s *sourceSession) retryLaterLocked() {
	if !s.retriesLocked() {
		return
	}
	if !s.followed.IsZero() && s.coordinator.now().Sub(s.followed) >= sourceRetryLongest {
		s.retries = 0
	}
	s.followed = time.Time{}
	wait := min(sourceRetryFirst<<min(s.retries, sourceRetryDoublings), sourceRetryLongest)
	s.retries++
	//nolint:gosec // The spread of a wait is no secret.
	s.retryAfterLocked(wait+rand.N(wait/sourceRetryJitter), s.retriesLocked)
}

// retryAfterLocked replaces the attempt that the session waits for with one that is made after the wait, in its turn, if helps still says so then. The caller holds the session's lock.
func (s *sourceSession) retryAfterLocked(wait time.Duration, helps func() bool) {
	s.retry++
	retry, generation, ctx := s.retry, s.generation, s.ctx
	key := healthKey{s.pluginID, s.target.Route.Connection}
	go func() {
		if s.coordinator.waitTurn(ctx, wait, key) {
			s.retryNow(retry, generation, helps)
		}
	}()
}

// waitTurn waits, and then for the turn of the next session of the connection that is opened again. It says false when ctx ended first.
func (sc *sourceCoordinator) waitTurn(ctx context.Context, wait time.Duration, key healthKey) bool {
	for _, next := range []func() time.Duration{func() time.Duration { return wait }, func() time.Duration { return sc.retryTurn(key) }} {
		if pause := next(); pause > 0 {
			select {
			case <-sc.after(pause):
			case <-ctx.Done():
				return false
			}
		}
	}
	return ctx.Err() == nil
}

// retryTurn takes the next turn of the connection, and answers how long it is until then.
func (sc *sourceCoordinator) retryTurn(key healthKey) time.Duration {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.retryTurns == nil {
		sc.retryTurns = make(map[healthKey]time.Time)
	}
	now, turn := sc.now(), sc.now()
	for _, pace := range []struct {
		key   healthKey
		least time.Duration
	}{{healthKey{key.plugin, ""}, sourceRetryPace}, {key, sourceRetrySpacing}} {
		at := now
		if next := sc.retryTurns[pace.key]; next.After(at) {
			at = next
		}
		sc.retryTurns[pace.key] = at.Add(pace.least)
		if at.After(turn) {
			turn = at
		}
	}
	return turn.Sub(now)
}

// retryNow makes the attempt, if it is still the one that the session waits for and the connection answers. The readers are asked about first, as before every read.
func (s *sourceSession) retryNow(retry uint64, generation string, helps func() bool) {
	due := func() bool { return s.retry == retry && s.generation == generation && helps() }
	s.mu.Lock()
	connection, ok := s.target.Route.Connection, due()
	s.mu.Unlock()
	if !ok || s.coordinator.ctrl.healthNow(s.pluginID, connection) != healthAnswers {
		// The first check that is answered makes the attempt (connectionHeard).
		return
	}
	if !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if !due() {
		return
	}
	s.retrying = true
	_ = s.readBoundLocked(s.ctx)
	if s.status.State == sourceStateFailed {
		// Nothing was opened: the binding is being renewed, or changed.
		s.retrying = false
		s.retryLaterLocked()
	}
}

// connectionHeard tells the sessions of a connection what a check of it found. While it does not answer, what they hold is told as no longer kept current. When it answers, the ones that lost
// their source are opened again, those that a page shows first. A source that has not begun yet is opened again only after an outage, which is more than one failed check: a large list of a slow server would never end.
// once says that it has answered only one check since it was silent: what was told of the sessions' rows stands.
func (sc *sourceCoordinator) connectionHeard(pluginID, connectionID string, answers, outage, once bool) {
	sc.mu.Lock()
	var sessions []*sourceSession
	for _, s := range sc.sessions {
		if s.pluginID == pluginID && s.target.Route.Connection == connectionID {
			sessions = append(sessions, s)
		}
	}
	sc.mu.Unlock()
	slices.SortFunc(sessions, func(a, b *sourceSession) int { return boolOf(b.hasRowReader()) - boolOf(a.hasRowReader()) })
	var answered time.Time
	if !answers {
		answered = sc.ctrl.healthAnswered(pluginID, connectionID)
	}
	var wait time.Duration
	for _, s := range sessions {
		s.mu.Lock()
		if !once {
			s.quietLocked(!answers, answered)
		}
		switch {
		case !answers || s.closed:
		case s.status.State == sourceStateResetRequired,
			// An open that was made into the outage may never be answered.
			outage && s.status.State == sourceStateOpening && sc.now().Sub(s.opened) >= healthRetryFirst:
			s.reopenLocked(wait, true)
			wait += sourceRetrySpacing
		case s.wakesLocked():
			s.retries = 0
			s.retryAfterLocked(wait, s.wakesLocked)
			wait += sourceRetrySpacing
		}
		s.mu.Unlock()
	}
}

// quietLocked says whether the server behind the session has stopped answering, and when something of it answered last: a changed row of this source, or a check before that. The source may not
// know it yet, and a reader is told that the rows are the last known (statusNowLocked). The caller holds the session's lock.
func (s *sourceSession) quietLocked(quiet bool, answered time.Time) {
	if s.quiet == quiet {
		return
	}
	s.quiet = quiet
	if quiet {
		if changed := s.changedAt.Load(); changed != 0 && time.Unix(0, changed).After(answered) {
			answered = time.Unix(0, changed)
		}
		if answered.IsZero() {
			answered = s.coordinator.now()
		}
		s.answered = answered
	}
	if s.status.State != sourceStateFollowing && !s.hasSnapshot {
		return
	}
	for _, v := range s.views {
		v.stood()
		v.announceLater()
	}
}

// quietUntoldLocked says that the server behind the session has stopped answering, and that its source did not say so itself: one that did reports that it no longer knows its coverage.
func (s *sourceSession) quietUntoldLocked() bool {
	return s.quiet && (s.status.Coverage == nil || s.status.Coverage.Enumeration != resourcev2.EnumerationUnknown)
}

// unansweredLocked is when the server behind the rows the session holds answered last, while it does not answer, and the zero time otherwise. The caller holds the session's lock.
func (s *sourceSession) unansweredLocked() time.Time {
	if !s.quiet || !s.hasSnapshot {
		return time.Time{}
	}
	return s.answered
}

// followedByWindow says that a window shows something of the connection that is kept current: only that can say that it is live when nothing answers.
func (sc *sourceCoordinator) followedByWindow(pluginID, connectionID string) bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	for _, interest := range sc.viewInterests {
		if s := interest.session; interest.window && s != nil && s.mode == resourcev2.SourceModeSnapshotAndUpdates && s.pluginID == pluginID && s.target.Route.Connection == connectionID {
			return true
		}
	}
	return false
}

// changedWithin says that a source of the connection told a changed row in the time before now: its server answers. It answers how long ago the last one was.
func (sc *sourceCoordinator) changedWithin(pluginID, connectionID string, within time.Duration) (time.Duration, bool) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	now := sc.now()
	last := now.Add(-within).UnixNano()
	found := false
	for _, s := range sc.sessions {
		if s.pluginID == pluginID && s.target.Route.Connection == connectionID && s.changedAt.Load() > last {
			last, found = s.changedAt.Load(), true
		}
	}
	return now.Sub(time.Unix(0, last)), found
}

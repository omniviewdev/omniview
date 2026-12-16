package resource

import (
	"context"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A source that sends no updates shows a row as it read it, and nothing tells the host that the row changed: after a scale or a delete the list shows the old row until a person
// refreshes it. An action run is what changed it, and the host knows when a run that it tracks ends. So when such a run ends, the sessions that read the row it acted on and send no
// updates read their source again.
//
// The end of a run is the only thing that makes the host do it. The history of runs (actions.RunHistory) gives the coordinator an observer for each run of an instance, and the observer's
// Finish is the signal that the run's own record already gives: there is no timer that looks for runs that ended, and nothing polls the activity history. A refresh is a read like any
// other. The session asks the host about each owner that is given rows, by the owner's own principal, before its rows are sent again, and retires the owners the host refuses
// (lockAdmitted, source_readers.go): what the end of a run does is make the session read its source, and it hands rows to no one that the session did not already give them to.
//
// A session is refreshed for runs at most once in sourceRunRefreshInterval. A run that ends inside the interval does not get its refresh dropped, which would leave the row that the run
// changed as it was: the session is owed a refresh, which is made when the interval is over, for the runs that ended in it, however many. The wait for that holds one timer for the
// session, and only while a refresh is owed.

// sourceRunRefreshInterval is the least time between two refreshes that action runs make of one session.
const sourceRunRefreshInterval = 5 * time.Second

const sourceRunRefreshWorkers = 4

// A fired timer stays owed until a worker claims it. Its identity fences a
// callback that was already running when a newer completion took the work.
type sourceRunTimer struct{ stop func() bool }

// RefreshAfterRuns is the history of action runs that refreshes the sources that read what a run changed. It is composed with the other histories of runs (actions.JoinRunHistories).
// Native composition only.
func (c *controller) RefreshAfterRuns() actions.RunHistory {
	return sourceRunHistory{sc: c.sources}
}

// sourceRunHistory binds an observer to each run that acts on one resource.
type sourceRunHistory struct{ sc *sourceCoordinator }

// BindActionRun observes the run of an action on one resource. A run on a type, a connection or a plugin acts on no row that a session holds by its address. The observer keeps what it
// needs of the request, and not the request.
func (h sourceRunHistory) BindActionRun(_ context.Context, start actions.RunStart) actions.RunObserver {
	request := &start.Request
	if request.Scope() != sdkaction.ScopeInstance {
		return nil
	}
	key, err := resourcev2.AddressKey(request.Reference.Address)
	if err != nil {
		return nil
	}
	return &sourceRunObserver{sc: h.sc, plugin: strings.Clone(start.PluginID), connection: strings.Clone(request.Route.Connection), key: key, dispatched: start.Dispatched}
}

// sourceRunObserver is the end of one run, for the row it acted on.
type sourceRunObserver struct {
	sc                      *sourceCoordinator
	plugin, connection, key string
	dispatched              func() bool
}

// Affected is not used: the row that a session holds is the run's target.
func (*sourceRunObserver) Affected(*sdkaction.AffectedFrame) {}

// Finish records work, never taking a session lock. Only a call that reached
// the plugin can have changed the row, whatever the recorded outcome.
func (o *sourceRunObserver) Finish(sdkaction.Outcome) {
	if o.dispatched == nil || !o.dispatched() {
		return
	}
	sc := o.sc
	sc.mu.Lock()
	defer sc.mu.Unlock()
	for _, s := range sc.sessions {
		if s.pluginID != o.plugin || s.target.Route.Connection != o.connection || s.mode != resourcev2.SourceModeSnapshot || !s.hasRowReader() {
			continue
		}
		// A refresh already owed covers every later completion before its
		// deadline. At the deadline a run can claim it ahead of the timer.
		if s.runTimer != nil && sc.now().Before(s.runRefreshedAt.Add(sourceRunRefreshInterval)) {
			continue
		}
		if s.runKeys == nil {
			s.runKeys = make(map[string]struct{})
		}
		s.runKeys[o.key] = struct{}{}
		sc.queueRunRefreshLocked(s)
	}
}

// A session owns one queue entry or one worker, never both. Only workers
// inspect membership, admit readers and close streams.
func (sc *sourceCoordinator) queueRunRefreshLocked(s *sourceSession) {
	if s.runQueued {
		return
	}
	s.runQueued = true
	sc.runQueue = append(sc.runQueue, s)
	if sc.runWorkers < sourceRunRefreshWorkers {
		sc.runWorkers++
		go sc.runRefreshWorker()
	}
}

func (sc *sourceCoordinator) runRefreshWorker() {
	sc.mu.Lock()
	for len(sc.runQueue) != 0 {
		s := sc.runQueue[0]
		sc.runQueue[0] = nil
		sc.runQueue = sc.runQueue[1:]
		sc.mu.Unlock()
		s.refreshAfterRun()
		sc.mu.Lock()
		s.runQueued = false
		if len(s.runKeys) != 0 || s.runTimer != nil && s.runTimer.stop == nil {
			sc.queueRunRefreshLocked(s)
		}
	}
	sc.runQueue = nil
	sc.runWorkers--
	sc.mu.Unlock()
}

// hasRowReader says that an owner reads the session through a view or a demand: someone is shown the rows, or the derived store is fed them.
func (s *sourceSession) hasRowReader() bool {
	for _, held := range s.ownerSet() {
		if held.views > 0 || held.demands > 0 {
			return true
		}
	}
	return false
}

// A timer and a completion use the same claim. Check the clock again even
// for a timer, and consume any earlier debt before releasing the lock.
func (s *sourceSession) refreshAfterRun() {
	sc := s.coordinator
	s.mu.Lock()
	sc.mu.Lock()
	keys := s.runKeys
	s.runKeys = nil
	due := s.runTimer != nil && s.runTimer.stop == nil
	sc.mu.Unlock()
	for key := range keys {
		if _, holds := s.members[key]; holds {
			due = true
			break
		}
	}
	if !due {
		s.mu.Unlock()
		return
	}
	sc.mu.Lock()
	claim := s.claimRunRefreshLocked()
	sc.mu.Unlock()
	ctx := s.ctx
	s.mu.Unlock()
	if !claim || !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if ctx.Err() != nil || s.closed || s.mode != resourcev2.SourceModeSnapshot || !s.hasRowReader() {
		return
	}
	// Runs completed while admission waited are covered by this same read.
	sc.mu.Lock()
	s.runKeys = nil
	s.runRefreshedAt = sc.now()
	sc.mu.Unlock()
	_ = s.refreshBoundLocked(ctx)
}

// The caller holds both session and coordinator locks.
func (s *sourceSession) claimRunRefreshLocked() bool {
	sc := s.coordinator
	if s.closed || sc.sessions[s.key] != s || s.mode != resourcev2.SourceModeSnapshot || !s.hasRowReader() {
		s.cancelRunRefreshLocked()
		return false
	}
	now := sc.now()
	if wait := s.runRefreshedAt.Add(sourceRunRefreshInterval).Sub(now); !s.runRefreshedAt.IsZero() && wait > 0 {
		if s.runTimer == nil || s.runTimer.stop == nil {
			timer := new(sourceRunTimer)
			s.runTimer = timer
			timer.stop = sc.runAfterFunc(wait, func() {
				sc.mu.Lock()
				defer sc.mu.Unlock()
				if s.runTimer == timer {
					timer.stop = nil
					sc.queueRunRefreshLocked(s)
				}
			})
		}
		return false
	}
	s.cancelRunRefreshLocked()
	return true
}

// The coordinator lock fences cancellation against the callback. Rebinding
// or removing a session also invalidates completions for its old target.
func (s *sourceSession) cancelRunRefreshLocked() {
	if timer := s.runTimer; timer != nil && timer.stop != nil {
		timer.stop()
	}
	s.runTimer = nil
	s.runKeys = nil
	s.runRefreshedAt = time.Time{}
}

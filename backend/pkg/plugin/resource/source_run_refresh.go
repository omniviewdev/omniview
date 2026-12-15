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
	return &sourceRunObserver{sc: h.sc, plugin: strings.Clone(start.PluginID), connection: strings.Clone(request.Route.Connection), key: key}
}

// sourceRunObserver is the end of one run, for the row it acted on.
type sourceRunObserver struct {
	sc                      *sourceCoordinator
	plugin, connection, key string
}

// Affected is not used: the row that a session holds is the run's target.
func (*sourceRunObserver) Affected(*sdkaction.AffectedFrame) {}

// Finish is the end of the run. The refresh is made on a goroutine of its own, so that the end of a run is never held up by the host asking about readers or by a source that is slow to
// close.
func (o *sourceRunObserver) Finish(outcome sdkaction.Outcome) {
	if actions.Dispatched(outcome) {
		go o.sc.refreshAfterRun(o.plugin, o.connection, o.key)
	}
}

// refreshAfterRun refreshes the sessions of a connection that send no updates, that a view or a demand reads, and that hold the row a run acted on. A session with updates is told of the
// change by its source. A session that only a read reads (a query that is answered once) is left to its read.
func (sc *sourceCoordinator) refreshAfterRun(plugin, connection, key string) {
	sc.mu.Lock()
	var holders []*sourceSession
	for _, s := range sc.sessions {
		if s.pluginID == plugin && s.target.Route.Connection == connection && s.mode == resourcev2.SourceModeSnapshot && s.hasRowReader() {
			holders = append(holders, s)
		}
	}
	sc.mu.Unlock()
	for _, s := range holders {
		s.refreshAfterRun(key)
	}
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

// refreshAfterRun refreshes the session for a run that ended for the row key, when the session holds the row and it is not within sourceRunRefreshInterval of the last refresh a run
// made: a run that ends inside the interval leaves the session owed a refresh for when it is over.
func (s *sourceSession) refreshAfterRun(key string) {
	s.mu.Lock()
	if _, holds := s.members[key]; s.closed || s.mode != resourcev2.SourceModeSnapshot || !holds {
		s.mu.Unlock()
		return
	}
	now := s.coordinator.now()
	if wait := sourceRunRefreshInterval - now.Sub(s.runRefreshedAt); !s.runRefreshedAt.IsZero() && wait > 0 {
		s.oweRunRefreshLocked(wait)
		s.mu.Unlock()
		return
	}
	s.runRefreshedAt = now
	s.mu.Unlock()
	s.refreshForRun()
}

// oweRunRefreshLocked sees to it that the session is refreshed when the wait is over, once, whatever the number of runs that ended meanwhile. The wait ends with the session: a session
// that is closed or bound to another target reads its source again anyway. The caller holds the session's lock.
func (s *sourceSession) oweRunRefreshLocked(wait time.Duration) {
	if s.runRefreshOwed {
		return
	}
	s.runRefreshOwed = true
	go s.refreshWhenDue(s.ctx, wait)
}

// refreshWhenDue is the refresh that the end of the wait makes, for the session as it was when the refresh became owed.
func (s *sourceSession) refreshWhenDue(owed context.Context, wait time.Duration) {
	select {
	case <-s.coordinator.after(wait):
	case <-owed.Done():
	}
	s.mu.Lock()
	s.runRefreshOwed = false
	due := owed.Err() == nil && !s.closed
	if due {
		s.runRefreshedAt = s.coordinator.now()
	}
	s.mu.Unlock()
	if due {
		s.refreshForRun()
	}
}

// refreshForRun reads the session's source again for the owners that the host still admits: each owner that is given rows is asked about again, by its own principal, and the ones the
// host refuses are retired, with their views, before the session sends its rows again. A refresh that fails is left to the refresh that a person asks for.
func (s *sourceSession) refreshForRun() {
	if !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if s.mode != resourcev2.SourceModeSnapshot {
		return
	}
	_ = s.refreshBoundLocked(s.ctx)
}

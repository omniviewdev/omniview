package resource

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A source that sends no updates shows a row as it read it, and nothing tells the host that the row changed: after a scale or a delete the list shows the old row until a person
// refreshes it. An action run is what changed it, and the host knows when a run that it tracks ends. So when such a run ends, the lists of the type it acted on that are sent no updates
// read their source again: also those that do not hold the object, which the run may have made or brought into the list. A session of one object is read for the runs on that object.
//
// The members of a batch are read together when the batch has ended: at once, and once more by a read that begins sourceRunRefreshInterval later, as a server that has taken many writes can still answer
// with rows from before them. A batch that wrote one object is read once, as a single run is. A member that goes on without its batch is read when it ends itself.
//
// The end of a run is the only thing that makes the host do it. The history of runs (actions.RunHistory) gives the coordinator an observer for each run of an instance, and the observer's
// Finish is the signal that the run's own record already gives: there is no timer that looks for runs that ended, and nothing polls the activity history. A refresh is a read like any
// other. The session asks the host about each owner that is given rows, by the owner's own principal, before its rows are sent again, and retires the owners the host refuses
// (lockAdmitted, source_readers.go): what the end of a run does is make the session read its source, and it hands rows to no one that the session did not already give them to.
//
// What a session is owed is a read that begins no earlier than a time (runOwedFrom), whoever has it begin: a run, a person, a reopening or a new binding. It is made at once, but not
// within sourceRunRefreshInterval of the last read that was made for a change, and not while a read runs (refreshReadyLocked). A read that hangs ends too: the SDK fails one that begins with no answer or makes no progress.

// sourceRunRefreshInterval is the least time between two refreshes that action runs make of one session.
const sourceRunRefreshInterval = 5 * time.Second

const sourceRunRefreshWorkers = 4

// sourceRunTimer is known by its identity, which fences a callback that was already running when it was stopped.
type sourceRunTimer struct{ stop func() bool }

// RefreshAfterRuns is the history of action runs that refreshes the sources that read what a run changed. It is composed with the other histories of runs (actions.JoinRunHistories).
// Native composition only.
func (c *controller) RefreshAfterRuns() actions.RunHistory {
	return sourceRunHistory{sc: c.sources, batches: make(map[string]struct{})}
}

// sourceRunHistory binds an observer to each run that acts on a type, or on one resource of it.
type sourceRunHistory struct {
	sc *sourceCoordinator
	// batches are those that have not ended, by the id of their run. The coordinator's lock guards it.
	batches map[string]struct{}
}

// sourceWrite is what a run may have changed: a type of a connection, and the address key of the one object it acted on, empty where it named none.
type sourceWrite struct {
	plugin, connection, typ, key string
	// authority and scope are those of the object, and unknown for an action of the type.
	authority string
	scope     []resourcev2.ScopeEntry
}

// mayBeIn says that a list of the target can hold what was written.
func (w sourceWrite) mayBeIn(list resourcev2.ReadTarget) bool {
	if list.Type != w.typ {
		return false
	}
	return (w.authority == "" || list.Authority == "" || w.authority == list.Authority) &&
		addressWithinScope(resourcev2.ResourceAddress{Provider: "", Authority: "", Type: "", Scope: w.scope, ID: ""}, list.Scope)
}

// BindActionRun observes the run of an action on a type or on one resource. A run on a connection or a plugin does not say which lists it changes. The observer keeps what it
// needs of the request, and not the request.
func (h sourceRunHistory) BindActionRun(_ context.Context, start actions.RunStart) actions.RunObserver {
	request := &start.Request
	wrote := sourceWrite{
		// A run on a borrowed connection changes what its owner lists.
		plugin: strings.Clone(cmp.Or(start.ConnectionOwner, start.PluginID)), connection: strings.Clone(request.Route.Connection), typ: "", key: "",
		authority: "", scope: nil,
	}
	switch request.Scope() {
	case sdkaction.ScopeInstance:
		key, err := resourcev2.AddressKey(request.Reference.Address)
		if err != nil {
			return nil
		}
		address := &request.Reference.Address
		wrote.typ, wrote.key, wrote.authority = strings.Clone(address.Type), key, strings.Clone(address.Authority)
		wrote.scope = make([]resourcev2.ScopeEntry, len(address.Scope))
		for i, entry := range address.Scope {
			wrote.scope[i] = resourcev2.ScopeEntry{Dimension: strings.Clone(entry.Dimension), Value: strings.Clone(entry.Value)}
		}
	case sdkaction.ScopeType:
		wrote.typ = strings.Clone(request.TypeTarget.Type)
	case sdkaction.ScopeConnection, sdkaction.ScopePlugin:
		return nil
	default:
		return nil
	}
	return &sourceRunObserver{history: h, wrote: wrote, batch: strings.Clone(start.ParentID), dispatched: start.Dispatched}
}

// BindActionBatch observes the end of a batch. It is bound before the members of the batch, which name it as their parent.
func (h sourceRunHistory) BindActionBatch(_ context.Context, id string) actions.RunObserver {
	h.sc.mu.Lock()
	defer h.sc.mu.Unlock()
	id = strings.Clone(id)
	h.batches[id] = struct{}{}
	return &sourceBatchObserver{history: h, id: id}
}

// sourceRunObserver is the end of one run, for what it acted on.
type sourceRunObserver struct {
	history    sourceRunHistory
	wrote      sourceWrite
	batch      string
	dispatched func() bool
}

// Affected is not used: what a session is read for is the run's target.
func (*sourceRunObserver) Affected(*sdkaction.AffectedFrame) {}

// Finish records work, never taking a session lock. Only a call that reached
// the plugin can have changed the row, whatever the recorded outcome.
func (o *sourceRunObserver) Finish(sdkaction.Outcome) {
	if o.dispatched == nil || !o.dispatched() {
		return
	}
	sc := o.history.sc
	sc.mu.Lock()
	defer sc.mu.Unlock()
	batch := ""
	if _, open := o.history.batches[o.batch]; open {
		batch = o.batch
	}
	sc.wroteLocked(o.wrote, batch)
}

// sourceBatchObserver is the end of a batch.
type sourceBatchObserver struct {
	history sourceRunHistory
	id      string
}

func (*sourceBatchObserver) Affected(*sdkaction.AffectedFrame) {}

// Finish has the sessions read that a member of the batch changed. The members that ended were told before it.
func (o *sourceBatchObserver) Finish(sdkaction.Outcome) {
	sc := o.history.sc
	sc.mu.Lock()
	defer sc.mu.Unlock()
	delete(o.history.batches, o.id)
	for _, s := range sc.sessions {
		if wrote := s.runBatches[o.id]; wrote > 0 {
			delete(s.runBatches, o.id)
			if wrote > 1 {
				s.runOwedNext = sc.now().Add(sourceRunRefreshInterval)
			}
			sc.oweRunRefreshLocked(s)
		}
	}
}

// wroteLocked has each session that reads what was written read it again: when the batch ends, or now if there is none. The caller holds the coordinator's lock.
func (sc *sourceCoordinator) wroteLocked(wrote sourceWrite, batch string) {
	for _, s := range sc.sessions {
		if s.pluginID != wrote.plugin || s.target.Route.Connection != wrote.connection || s.mode != resourcev2.SourceModeSnapshot || !s.hasRowReader() {
			continue
		}
		if s.object == nil && !wrote.mayBeIn(s.target) || s.object != nil && s.object.key != wrote.key {
			continue
		}
		if batch == "" {
			sc.oweRunRefreshLocked(s)
			continue
		}
		if s.runBatches == nil {
			s.runBatches = make(map[string]int)
		}
		s.runBatches[batch]++
	}
}

// wroteWithoutRun is the end of a write that no run records, however it ended.
func (sc *sourceCoordinator) wroteWithoutRun(pluginID string, request resourcev2.MutationRequest) {
	address := &request.Reference.Address
	key, err := resourcev2.AddressKey(*address)
	if err != nil {
		return
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.wroteLocked(sourceWrite{
		plugin: pluginID, connection: request.Route.Connection, typ: address.Type, key: key, authority: address.Authority, scope: address.Scope,
	}, "")
}

// wroteTo is the end of a create, whose object may have no name yet: every list that can hold it is read again.
func (sc *sourceCoordinator) wroteTo(pluginID, connection string, target resourcev2.TypeActionTarget, scope []resourcev2.ScopeEntry) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.wroteLocked(sourceWrite{plugin: pluginID, connection: connection, typ: target.Type, key: "", authority: "", scope: scope}, "")
}

// oweRunRefreshLocked is told that what the session reads was written until now. The caller holds the coordinator's lock.
func (sc *sourceCoordinator) oweRunRefreshLocked(s *sourceSession) {
	now := sc.now()
	if s.runOwedFrom.After(now) && s.runOwedFrom.After(s.runOwedNext) {
		s.runOwedNext = s.runOwedFrom
	}
	s.runOwedFrom, s.runRetry = now, true
	s.stopRunTimerLocked()
	sc.queueRunRefreshLocked(s)
}

// A session owns one queue entry or one worker, never both. Only workers
// inspect membership, admit readers and close streams.
func (sc *sourceCoordinator) queueRunRefreshLocked(s *sourceSession) {
	if s.runQueued {
		s.runWoken = true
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
		s.runWoken = false
		sc.mu.Unlock()
		s.refreshAfterRun()
		sc.mu.Lock()
		s.runQueued = false
		if s.runWoken { // While the worker had it.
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

// refreshAfterRun reads the source for what is owed, if it is time.
func (s *sourceSession) refreshAfterRun() {
	sc := s.coordinator
	ready := func() bool {
		sc.mu.Lock()
		defer sc.mu.Unlock()
		return s.refreshReadyLocked()
	}
	s.mu.Lock()
	now := ready()
	s.mu.Unlock()
	if !now || !s.lockAdmitted(true, false) {
		return
	}
	defer s.unlockAdmitted()
	if !ready() { // Admission can wait, and somebody else can have begun a read meanwhile.
		return
	}
	sc.mu.Lock()
	s.runReadAt = sc.now()
	s.runReadBegunLocked(s.runReadAt) // Also where the binding has to be renewed first: that reads the source too.
	sc.mu.Unlock()
	if s.refreshBoundLocked(s.ctx) != nil {
		sc.mu.Lock()
		s.runReadEndedLocked(true)
		sc.mu.Unlock()
	}
}

// refreshReadyLocked says that the read that is owed is to be made now, and sets the timer for it otherwise. While a read runs its end is waited for (tellRunsLocked): a source that takes longer to answer than its objects take to change would
// never answer if its reads were interrupted, and what they tell is no older than what it replaces. The caller holds both session and coordinator locks.
func (s *sourceSession) refreshReadyLocked() bool {
	sc := s.coordinator
	if s.closed || sc.sessions[s.key] != s || s.mode != resourcev2.SourceModeSnapshot || !s.hasRowReader() {
		s.cancelRunRefreshLocked()
	}
	s.stopRunTimerLocked()
	switch state := s.status.State; {
	case s.runOwedFrom.IsZero(), state == sourceStateOpening, state == sourceStateSnapshotting, state == sourceStateResetRequired:
		return false
	}
	at := s.runOwedFrom
	if next := s.runReadAt.Add(sourceRunRefreshInterval); next.After(at) {
		at = next
	}
	wait := at.Sub(sc.now())
	if wait <= 0 {
		return true
	}
	timer := new(sourceRunTimer)
	s.runTimer = timer
	timer.stop = sc.runAfterFunc(wait, func() {
		sc.mu.Lock()
		defer sc.mu.Unlock()
		if s.runTimer == timer {
			s.runTimer = nil
			sc.queueRunRefreshLocked(s)
		}
	})
	return false
}

// runReadBegunLocked is told that a read of the source began, for whatever reason. The caller holds both session and coordinator locks.
func (s *sourceSession) runReadBegunLocked(at time.Time) {
	if s.runOwedFrom.IsZero() || at.Before(s.runOwedFrom) {
		return
	}
	s.stopRunTimerLocked()
	s.runOwedFrom, s.runOwedNext = s.runOwedNext, time.Time{}
	if !at.Before(s.runOwedFrom) {
		s.runOwedFrom = time.Time{}
		return
	}
	s.coordinator.queueRunRefreshLocked(s)
}

// tellRunsLocked is told each state of the session: what is owed goes on at the end of a read. That is done in a goroutine of its own, because a session learns of the end under its own
// lock, which the coordinator's lock may be waiting for. The caller holds the session's lock.
func (s *sourceSession) tellRunsLocked(state string, denied bool) {
	if s.mode != resourcev2.SourceModeSnapshot || state != sourceStateFinished && state != sourceStateFailed {
		return
	}
	sc, failed := s.coordinator, state == sourceStateFailed && !denied
	go func() {
		sc.mu.Lock()
		defer sc.mu.Unlock()
		s.runReadEndedLocked(failed)
	}()
}

// runReadEndedLocked has the read of a change that failed made once more, unless another is owed anyway. The caller holds the coordinator's lock.
func (s *sourceSession) runReadEndedLocked(failed bool) {
	switch {
	case !failed:
		s.runRetry = false
	case s.runRetry && s.runOwedFrom.IsZero():
		s.runRetry, s.runOwedFrom = false, s.coordinator.now()
	}
	if !s.runOwedFrom.IsZero() {
		s.coordinator.queueRunRefreshLocked(s)
	}
}

func (s *sourceSession) stopRunTimerLocked() {
	if s.runTimer != nil {
		s.runTimer.stop()
	}
	s.runTimer = nil
}

// cancelRunRefreshLocked forgets what the session is owed: it goes, or its binding failed. The coordinator's lock fences it against the timer's callback.
func (s *sourceSession) cancelRunRefreshLocked() {
	s.stopRunTimerLocked()
	s.runOwedFrom, s.runOwedNext, s.runReadAt, s.runRetry = time.Time{}, time.Time{}, time.Time{}, false
	clear(s.runBatches)
}

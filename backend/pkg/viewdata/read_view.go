package viewdata

import (
	"context"
	"strconv"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The kinds of event that a view of a read binding tells, which are the kinds of a view of a source session: a snapshot is told as a snapshot of the answer and the snapshot's end that carries the
// state, a later answer as changes, and a later state alone as a status. The runtime's store reads them as it reads those of a session. The modes are the modes of a source session's status.
const (
	kindSnapshot    = "snapshot"
	kindSnapshotEnd = "snapshotEnd"
	kindStatus      = "status"

	modeSnapshot           = kindSnapshot
	modeSnapshotAndUpdates = "snapshotAndUpdates"
	// countUnknown is the kind of the count of a status that says no number: a read binding counts no rows.
	countUnknown = string(CoverageUnknown)
)

// readView is one reader's view of an upstream. It holds what the reader was told, and a worker of its own tells the reader's window what the upstream holds that the reader was not: the
// answer as it stands, and never a queue of answers, because only the answer that stands is worth telling.
type readView struct {
	up      *readUpstream
	id      string
	owner   string
	opener  invocation.Request
	binding ReadBinding
	ctx     context.Context
	cursors Cursors
	wake    chan struct{}
	// detached says that the view was taken out of its upstream. It takes no lock, so that a queue can ask it under its own.
	detached atomic.Bool

	// Everything below is guarded by the upstream's lock.
	closed, unsubscribed bool
	// denied says that the reader's access lapsed: it is told so, and then that the view closed. denialSent and finished say how far it was told.
	denied, denialSent, finished bool
	// revision is the view's delivery revision: a sync and a close move it on, and what was made for the one before is not told.
	revision   uint64
	generation string
	sequence   uint64
	// wantSync says that a snapshot is owed, and synced that the view was told one of this generation and follows the upstream from there.
	wantSync, synced bool
	// toldVersion and toldState are the answer and the state that the reader holds.
	toldVersion uint64
	toldState   DataState
	// hidden is the clock of the reader's panel ([Hidden]): a panel that stays hidden for [HiddenPause] has its view closed.
	hidden *Hidden
}

var _ View = (*readView)(nil)

// ID names the view.
func (v *readView) ID() string { return v.id }

// Owner is the window the view tells.
func (v *readView) Owner() string { return v.owner }

// Cursors are the private pull cursors of the view's page. The window's queue reads and advances them under its lock.
func (v *readView) Cursors() *Cursors { return &v.cursors }

// Detached says that the view was taken out of its upstream. It takes no lock.
func (v *readView) Detached() bool { return v.detached.Load() }

// Admitter is the upstream: the host is asked about the recipient of what it holds there.
func (v *readView) Admitter() Admitter { return v.up }

// Standing is what the view is at the moment the delivery asks, read under the upstream's lock, which the delivery's queue lock is taken before.
func (v *readView) Standing() Standing {
	v.up.mu.Lock()
	defer v.up.mu.Unlock()
	return Standing{Closed: v.closed, Detached: v.detached.Load(), Unsubscribed: v.unsubscribed, Revision: v.revision}
}

// signal tells the worker that there may be something to tell. It never waits.
func (v *readView) signal() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// sync asks for the snapshot again: a new generation, told when the upstream holds an answer or a failure. What was made for the delivery before it is retired.
func (v *readView) sync() error {
	if !v.restart(false) {
		return resourcev2.NewError(codeNotFound, "Source view not found.")
	}
	return nil
}

// resync is sync for a window that missed what the view made: a view that was never asked for its snapshot has nothing to tell again.
func (v *readView) resync() { v.restart(true) }

// restart makes the view owe a snapshot of a new generation, and says that the view is open. A view that none asked for a snapshot yet owes none when onlyTold is set.
func (v *readView) restart(onlyTold bool) bool {
	u := v.up
	u.mu.Lock()
	if v.closed {
		u.mu.Unlock()
		return false
	}
	if onlyTold && !v.synced && !v.wantSync {
		u.mu.Unlock()
		return true
	}
	v.revision++
	v.wantSync, v.synced = true, false
	v.generation, v.sequence = "", 0
	u.mu.Unlock()
	u.arm.delivery.Cancel(v)
	v.signal()
	return true
}

// run is the worker of the view: it gives the events that the view owes to the delivery of its window, in order, and waits when it owes none. It holds no lock while it gives an event: the
// delivery may wait for room.
func (v *readView) run() {
	for {
		items, done := v.take()
		for _, item := range items {
			v.up.arm.delivery.Add(item)
		}
		switch {
		case done:
			return
		case len(items) == 0:
			<-v.wake
		}
	}
}

// take makes the next events that the view owes, from what the upstream holds now, and says that the view is over when it owes no more and never will. A snapshot is two events made at once, from
// one state, so that no answer comes between them.
func (v *readView) take() ([]Item, bool) {
	u := v.up
	u.mu.Lock()
	defer u.mu.Unlock()
	if v.closed {
		switch {
		case v.finished:
			return nil, true
		case v.denied && !v.denialSent:
			v.denialSent = true
			return v.denialLocked(), false
		}
		v.finished = true
		return []Item{v.itemLocked(v.controlLocked(), ControlBytes, true)}, true
	}
	switch {
	case !u.settledLocked():
	case v.wantSync && v.synced:
		// A descriptor change retired this generation without the reader asking for a sync.
		v.synced = false
		reset := v.eventLocked(KindReset)
		reset.Reset = &HostSourceViewReset{Reason: resetResync, Message: "The read action changed."}
		return []Item{v.itemLocked(reset, ControlBytes, false)}, false
	case v.wantSync:
		return v.snapshotLocked(), false
	case !v.synced:
	case u.answered && v.toldVersion != u.version:
		return v.answerLocked(), false
	case !sameState(v.toldState, u.state):
		return v.statusLocked(), false
	}
	return nil, false
}

func (v *readView) eventLocked(kind string) Event {
	v.sequence++
	var event Event
	event.ViewID, event.ViewGeneration, event.Sequence, event.Kind = v.id, v.generation, strconv.FormatUint(v.sequence, 10), kind
	return event
}

// controlLocked is the reset that says that the view closed.
func (v *readView) controlLocked() Event {
	if v.generation == "" {
		v.generation = uuid.NewString()
	}
	event := v.eventLocked(KindReset)
	event.Reset = &HostSourceViewReset{Reason: resetClosed, Message: "Source view closed."}
	return event
}

// itemLocked is an event of the view as the delivery takes it. The events of this arm are told at once: the arm has a rhythm of its own, the action's interval, and the data plane adds no second
// delay to it. They are of the delivery that the view has now.
func (v *readView) itemLocked(event Event, bytes int, retained bool) Item {
	return Item{View: v, Revision: v.revision, Event: event, Bytes: bytes, Retained: retained, Immediate: true, Done: nil}
}

// snapshotLocked is the snapshot of a new generation: the answer, when there is one, and the end of the snapshot, which carries the state and the status.
func (v *readView) snapshotLocked() []Item {
	u := v.up
	v.generation, v.sequence = uuid.NewString(), 0
	snapshot, end := v.eventLocked(kindSnapshot), v.eventLocked(kindSnapshotEnd)
	size := ControlBytes
	if u.answered {
		snapshot.Read, size = &ReadPayload{Value: u.value}, max(len(u.answerJSON), ControlBytes)
	}
	status, state := u.statusLocked(), u.state
	end.Status, end.State = &status, &state
	v.wantSync, v.synced, v.toldVersion, v.toldState = false, true, u.version, state
	return []Item{v.itemLocked(snapshot, size, false), v.itemLocked(end, ControlBytes+StateBytes, false)}
}

// answerLocked is the answer that differs from the one the reader holds, told as a change.
func (v *readView) answerLocked() []Item {
	u := v.up
	event := v.eventLocked(KindChanges)
	event.Read = &ReadPayload{Value: u.value}
	v.toldVersion = u.version
	return []Item{v.itemLocked(event, max(len(u.answerJSON), ControlBytes), false)}
}

// statusLocked is the state that differs from the one the reader holds.
func (v *readView) statusLocked() []Item {
	u := v.up
	event := v.eventLocked(kindStatus)
	status, state := u.statusLocked(), u.state
	event.Status, event.State = &status, &state
	v.toldState = state
	return []Item{v.itemLocked(event, ControlBytes+StateBytes, false)}
}

// denialLocked is what a reader whose access lapsed is told: that it was denied, and nothing of the data. A view that was never told a snapshot is told one that ends in the denial, which is how a
// view first hears anything. The events are retained: they outlive the view's retirement, and need no admission, since they hold no data.
func (v *readView) denialLocked() []Item {
	u := v.up
	const sentence = "Access to this data was refused."
	status := u.denialStatus(sentence)
	var state DataState
	state.Phase, state.Freshness, state.Coverage, state.Truncated = PhaseDenied, FreshnessStale, CoverageUnknown, TruncationNone
	state.Source, state.Error = StateSource{Owner: OwnerActions, Key: u.key.String()}, NewStateError(codeForbidden, sentence)
	var items []Item
	if !v.synced {
		v.generation, v.sequence = uuid.NewString(), 0
		items = append(items, v.itemLocked(v.eventLocked(kindSnapshot), ControlBytes, true))
		end := v.eventLocked(kindSnapshotEnd)
		end.Status, end.State = &status, &state
		return append(items, v.itemLocked(end, ControlBytes+StateBytes, true))
	}
	event := v.eventLocked(kindStatus)
	event.Status, event.State = &status, &state
	return append(items, v.itemLocked(event, ControlBytes+StateBytes, true))
}

// denialStatus is the status of a view that was denied: failed, with the host's own words, and no count or coverage.
func (u *readUpstream) denialStatus(sentence string) HostSourceStatus {
	return HostSourceStatus{
		State: string(SessionFailed), Mode: modeSnapshot, Continuity: "", Coverage: nil, Count: resourcev2.Count{Kind: countUnknown, Value: nil},
		Error: &resourcev2.ResourceOperationError{Code: codeForbidden, Message: sentence, Err: nil, Title: "", Suggestions: nil, Fields: nil}, Degraded: false, Answers: 0,
	}
}

// statusLocked is the status that a view of a session would tell of the runs, in the words the runtime reads: the state of the runs as a session's state, and the host's own words for a failure.
// The reader reads the DataState; the status keeps the runtime's snapshot machinery, which was written for sessions, working for a view that is not one.
func (u *readUpstream) statusLocked() HostSourceStatus {
	run := u.runStatusLocked()
	status := HostSourceStatus{
		State: string(SessionFinished), Mode: modeSnapshot, Continuity: "", Coverage: nil, Count: resourcev2.Count{Kind: countUnknown, Value: nil}, Error: nil, Degraded: false, Answers: 0,
	}
	switch run.State {
	case RunLoading:
		status.State = string(SessionSnapshotting)
	case RunAnswered:
		if run.Following {
			status.State, status.Mode = string(SessionFollowing), modeSnapshotAndUpdates
		}
	case RunFailed:
		status.State = string(SessionFailed)
		code, message := codeNotFound, "The requested resource was not found."
		if u.state.Error != nil {
			code, message = u.state.Error.Code, u.state.Error.Message
		}
		status.Error = &resourcev2.ResourceOperationError{Code: code, Message: message, Err: nil, Title: "", Suggestions: nil}
	case RunClosed:
		status.State = string(SessionClosed)
	}
	return status
}

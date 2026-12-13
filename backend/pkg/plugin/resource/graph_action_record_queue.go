package resource

import (
	"context"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// Bound pending binds, collecting, queued and writing attempts together.
// Reserving a place at bind keeps terminal observation off the writer's path.
const maxGraphActionRuns = 64

// A pending bind reserves the exact route and environment before taking
// source evidence. Invalidation removes the reservation even if an off/on
// or clear cycle ends before the binder reaches the queue.
type graphActionBind struct {
	key         ingestConnectionKey
	environment graphhistory.Environment
	runID       string
	reserved    bool // Only the binder writes this; invalidation removes its map entry.
}

type graphActionRecorder struct {
	mu      sync.Mutex
	closed  bool
	opening map[*graphActionBind]struct{}
	tracked map[*graphActionRun]struct{}
	queue   chan *graphActionRun
	cancel  context.CancelFunc

	writing     *graphActionRun
	writeCancel context.CancelFunc
	writeDone   chan struct{}
}

func (g *GraphIngest) actionRecordingEnabled(key ingestConnectionKey) bool {
	return g.settings.Active() && g.settings.Enabled(key.pluginID, key.connection)
}

// Caller holds the recorder lock.
func (g *GraphIngest) mayBindActionLocked(bind *graphActionBind) bool {
	return !g.actions.closed && g.ctx.Err() == nil && g.actionRecordingEnabled(bind.key) && !g.clearing(bind.environment)
}

func (g *GraphIngest) reserveActionBind(bind *graphActionBind) bool {
	r := &g.actions
	r.mu.Lock()
	if !g.mayBindActionLocked(bind) {
		r.mu.Unlock()
		return false
	}
	if len(r.opening)+len(r.tracked) == maxGraphActionRuns {
		r.mu.Unlock()
		g.reportGraphActionLoss(bind.key.pluginID, bind.runID, graphhistory.ErrLimit)
		return false
	}
	if r.opening == nil {
		r.opening = make(map[*graphActionBind]struct{})
	}
	bind.reserved = true
	r.opening[bind] = struct{}{}
	r.mu.Unlock()
	return true
}

func (g *GraphIngest) actionBindLive(bind *graphActionBind) bool {
	r := &g.actions
	r.mu.Lock()
	defer r.mu.Unlock()
	_, live := r.opening[bind]
	return (!bind.reserved || live) && g.mayBindActionLocked(bind)
}

func (g *GraphIngest) releaseActionBind(bind *graphActionBind) {
	if !bind.reserved {
		return
	}
	r := &g.actions
	r.mu.Lock()
	delete(r.opening, bind)
	r.mu.Unlock()
}

func (g *GraphIngest) trackActionRun(run *graphActionRun, bind *graphActionBind) bool {
	r := &g.actions
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, live := r.opening[bind]; !live || !g.mayBindActionLocked(bind) {
		return false
	}
	delete(r.opening, bind)
	bind.reserved = false
	if r.queue == nil {
		ctx, cancel := context.WithCancel(context.Background())
		r.cancel = cancel
		r.queue = make(chan *graphActionRun, maxGraphActionRuns)
		r.tracked = make(map[*graphActionRun]struct{})
		g.work.Add(1)
		go g.writeActionRuns(ctx, cancel, r.queue)
	}
	r.tracked[run] = struct{}{}
	return true
}

// Caller holds the recorder lock. An action may have outlived its observed
// generation. Enqueue only what was accepted while it was current; recheck
// recording policy, not the retired source or the caller's lifetime.
func (g *GraphIngest) finishActionRunLocked(a *graphActionRun, outcome sdkaction.Outcome, shutdown bool) {
	r := &g.actions
	if a.discarded || a.run.Outcome != "" {
		return
	}
	if !g.actionRecordingEnabled(a.key) || g.clearing(a.environment) {
		r.discardLocked(a)
		return
	}
	if shutdown && a.reserved == "" && a.revokedOutcome != nil {
		// The native owner's dispatch fence can establish predispatch
		// revocation even while provider validation is blocked.
		if revoked := a.revokedOutcome(); revoked != "" {
			outcome = revoked
		}
	}
	if a.reserved != "" {
		outcome = a.reserved
	} else {
		a.setFinishedTime()
	}
	a.run.Outcome = string(outcome)
	// No frames make no coverage claim. Only an observed sequence needs
	// a watermark; an independent loss or unknown outcome still counts.
	a.run.Incomplete = a.run.Incomplete || a.awaitingFinal || outcome == sdkaction.OutcomeUnknown
	a.releaseBinding()
	r.queue <- a // Each queued run already owns one slot in tracked.
}

// invalidateActionRuns drops earlier binds, observers and rows selected by a
// policy change. Clear waits for any already-started write outside this lock.
func (g *GraphIngest) invalidateActionRuns(matches func(ingestConnectionKey, graphhistory.Environment) bool) <-chan struct{} {
	r := &g.actions
	r.mu.Lock()
	defer r.mu.Unlock()
	for bind := range r.opening {
		if matches(bind.key, bind.environment) {
			delete(r.opening, bind)
		}
	}
	var writing <-chan struct{}
	for run := range r.tracked {
		if matches(run.key, run.environment) {
			if r.writing == run {
				writing = r.writeDone
			}
			r.discardLocked(run)
		}
	}
	return writing
}

func (r *graphActionRecorder) discardLocked(run *graphActionRun) {
	run.discarded = true
	if r.writing == run {
		r.writeCancel()
		return
	}
	run.run.Links = nil
	run.releaseBinding()
	if run.run.Outcome == "" {
		delete(r.tracked, run)
	}
	// Queued tombstones keep their reservation until the worker dequeues them.
}

func (g *GraphIngest) stopActionRecording() context.CancelFunc {
	r := &g.actions
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		clear(r.opening)
		if r.queue != nil {
			for run := range r.tracked {
				g.finishActionRunLocked(run, sdkaction.OutcomeUnknown, true)
			}
			close(r.queue)
		}
	}
	return r.cancel
}

func (g *GraphIngest) writeActionRuns(ctx context.Context, cancel context.CancelFunc, queue <-chan *graphActionRun) {
	defer g.work.Done()
	defer cancel()
	for run := range queue {
		g.writeActionRun(ctx, run)
	}
}

func (g *GraphIngest) writeActionRun(ctx context.Context, a *graphActionRun) {
	r := &g.actions
	r.mu.Lock()
	if a.discarded || !g.actionRecordingEnabled(a.key) || g.clearing(a.environment) {
		a.run.Links = nil
		delete(r.tracked, a)
		r.mu.Unlock()
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, graphHistoryCloseTimeout)
	r.writing, r.writeCancel, r.writeDone = a, cancel, make(chan struct{})
	run := a.run
	a.run.Links = nil
	r.mu.Unlock()

	// Only the worker holds the terminal row. The action path does not
	// wait for its IO, and a failed local write never causes replay.
	err := writeCtx.Err()
	if err == nil {
		err = g.sink.RecordActionRun(writeCtx, run)
	}
	cancel()

	r.mu.Lock()
	discarded := a.discarded
	close(r.writeDone)
	r.writing, r.writeCancel, r.writeDone = nil, nil, nil
	delete(r.tracked, a)
	r.mu.Unlock()
	if err != nil && !discarded {
		g.reportGraphActionLoss(run.PluginID, run.RunID, err)
	}
}

func (g *GraphIngest) reportGraphActionLoss(pluginID, runID string, err error) {
	g.log.Errorw(context.Background(), "graph action history could not be recorded",
		"pluginID", pluginID, "activityID", runID, "errorClass", telemetryutil.ErrorClass(err))
	if g.ctrl != nil && g.ctrl.emitter != nil {
		g.ctrl.emitter.Emit("activity/observation-error", struct {
			ID       string `json:"id"`
			PluginID string `json:"pluginID"`
			Message  string `json:"message"`
		}{ID: runID, PluginID: pluginID, Message: "Resource history could not record this action. This does not change its execution outcome."})
	}
}

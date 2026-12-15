package resource

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
)

// The clearing of a history is work of the loop that maintains the history, as the removal of older details is, for the same reasons: the
// history has one writer and each step of a clearing holds it, so a step never overlaps a step of the deletion of old history or of a removal
// of details, and it is paced as they are. A person chooses it, and it takes as long as the history needs, so the loop gets itself back after
// graphHistoryRemovalBudget and keeps the retention and the size limit while a clearing of a very large history goes on. The steps are the
// deletion's: a bounded delete of rows that the history makes in one short write, graphhistory.DefaultClearRows of them as a step of the expiry
// does, and the pause after a step is three times as long as the step took, and at least a second (graphHistoryPauseFactor and
// graphHistoryPauseLeast).
//
// What a clearing does, in order. The choice that a person made is in the record already, and from then on nothing reads the history and no
// source starts to write into it (see GraphIngest.clearing). The first step ends the sources that still write into it and waits until each has
// reset what it wrote, writes what the sink holds, and has the history name the instant it clears before, which the record keeps: everything written
// so far, whatever the clock of the host says. Each step deletes a bounded part. When the history says nothing is left the record says cleared, the
// connections that record the history decide again, and each lists its resources again: that listing is the first of what the history holds from
// then on. A restart cuts a clearing and nothing else: the record holds it, the loop goes on with it at its first look with the instant it kept, and
// the sources wait until it has.
//
// A step that fails, or takes longer than graphHistoryRedactTimeout, is cut and tried again on the loop's own schedule: after 15 s, then after 30 s, 1 min, 2 min
// and 4 min, and every 5 min for as long as it fails (graphHistoryClearRetryFirst, graphHistoryClearRetryMost), and at once when a person asks (Retry). The rows
// it deleted stay deleted. A history whose clearing fails stays closed: what it holds is half deleted, and it is not read. The row says paused while the last
// look failed, and says clearing again as soon as a step succeeds.
//
// A clearing that keeps failing leaves the history closed, which is safe and is no way out, so a person may stop it once it has failed
// graphHistoryClearStopAfter looks in a row, or its last look found the history unavailable. A stop is a choice, written first as a choice is;
// the history stays closed until the loop has told the history to abandon the pass (graphhistory.ClearRequest.Abandon) and the history has
// answered, and a history that cannot answer is told at the first look it can. Then the record says stopped, with the count of what was deleted,
// and the history is open again as it is: what the clearing had not deleted is read, what it had is gone, and nothing says the history starts
// later. The connections that record it decide again and list again, and a person who chooses to clear it again begins a clearing of its own.

// graphHistoryClearTitle is the title of a clearing in the activity list.
const graphHistoryClearTitle = "Clearing resource history"

// clearOutcome says how one step of a clearing ended.
type clearOutcome uint8

const (
	// clearMore: the step was made and the clearing goes on, after a pause.
	clearMore clearOutcome = iota + 1
	// clearDone: the clearing ended.
	clearDone
	// clearFailed: the step failed. The next look tries again.
	clearFailed
	// clearCut: the loop ended before the step did.
	clearCut
)

// errClearNoInstant means the history did not name the instant a pass uses, which it must.
var errClearNoInstant = errors.New("graph history: a step of a clearing named no instant")

// errClearNotSaved means the record could not hold what a step of a clearing did, so the history stays closed and the step is taken again.
var errClearNotSaved = errors.New("graph history: the record could not hold what a step of a clearing did")

// maintainClears does the clearings the person chose, for a time. It reports whether a clearing has more to do now, so that the loop looks
// again soon.
func (s *GraphHistoryAdminService) maintainClears(ctx context.Context) bool {
	details := s.details()
	if _, pending := details.nextClear(nil); !pending {
		return false
	}
	if info, err := s.backend.Info(ctx); err != nil || !info.Available {
		if ctx.Err() == nil {
			details.clearFailedAll()
		}
		return false
	}
	return s.clearHistories(ctx, details)
}

// clearHistories does the clearings the person chose, one step after another, each followed by a pause, until none is left that can go on now or
// the budget of the loop is spent. A clearing that fails is not tried again before the next look. It reports whether a clearing is left that can
// go on, which only the budget leaves.
func (s *GraphHistoryAdminService) clearHistories(ctx context.Context, details *GraphHistoryDetailsRecord) bool {
	skip := make(map[graphhistory.Environment]bool)
	var finish func(bool)
	succeeded := true
	defer func() {
		if finish != nil {
			finish(succeeded && ctx.Err() == nil)
		}
	}()
	started := s.clock.Now()
	for ctx.Err() == nil {
		pass, found := details.nextClear(skip)
		if !found {
			return false
		}
		if finish == nil && s.activity != nil {
			finish = s.activity.Begin(graphHistoryClearTitle)
		}
		outcome, cost := s.clearStep(ctx, details, pass)
		switch outcome {
		case clearCut:
			return false
		case clearFailed:
			succeeded = false
			skip[pass.environment] = true
		case clearMore, clearDone:
		}
		if _, pending := details.nextClear(skip); !pending {
			return false
		}
		if s.clock.Now().Sub(started) >= graphHistoryRemovalBudget {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-s.clock.After(max(graphHistoryPauseLeast, graphHistoryPauseFactor*cost)):
		}
	}
	return false
}

// clearStep makes one step of a clearing, and says how long it took. A clearing whose instant is not fixed ends the sources that write into the
// history first, which wait until they have reset what they wrote, flushes what the sink holds so that every frame the host sent has begun a version
// that the clearing reaches, and has the history name the instant itself on its first call. A clearing whose instant is fixed, because a restart cut
// it, goes on at once: the sources of the history are held off since the host started.
func (s *GraphHistoryAdminService) clearStep(ctx context.Context, details *GraphHistoryDetailsRecord, pass clearPass) (clearOutcome, time.Duration) {
	if pass.stop {
		return s.abandonStep(ctx, details, pass)
	}
	if pass.before == "" {
		s.ingest.stopRecordingIn(pass.environment)
		flushCtx, cancelFlush := context.WithTimeout(ctx, s.redactTimeout)
		err := s.backend.Flush(flushCtx)
		cancelFlush()
		if err != nil {
			return s.clearFailure(ctx, details, pass, err), 0
		}
	}
	began := s.clock.Now()
	stepCtx, cancel := context.WithTimeout(ctx, s.redactTimeout)
	result, err := s.backend.Clear(stepCtx, graphhistory.ClearRequest{Environment: pass.environment, Before: pass.before, MaxRows: graphhistory.DefaultClearRows, Abandon: false})
	cancel()
	cost := s.clock.Now().Sub(began)
	switch {
	case err == nil && result.Before == "":
		return s.clearFailure(ctx, details, pass, errClearNoInstant), cost
	case err == nil:
	case errors.Is(err, graphhistory.ErrNotFound):
		// The history holds no such environment, so nothing of it is left to clear.
		result = graphhistory.ClearResult{Removed: 0, More: false, Before: pass.before}
	default:
		return s.clearFailure(ctx, details, pass, err), cost
	}
	switch details.clearStepped(pass, result, s.clock.Now()) {
	case steppedGone:
		return clearMore, cost
	case steppedUnsaved:
		// What the step did could not be written, so the record holds what it held before it, and the history stays closed as it says. The next
		// look takes the step again: with the instant the record holds, which removes nothing more of a pass that ended, or, when the record holds
		// none, as a pass of its own, with the sources held off all the while.
		return s.clearFailure(ctx, details, pass, errClearNotSaved), cost
	case steppedKept:
	}
	if result.More {
		return clearMore, cost
	}
	// The history is cleared: what the sources list now is the first of what it holds, and room that the clearing freed lets a history that
	// stopped for want of disk record again.
	s.ingest.environmentCleared(pass.environment)
	s.ingest.decideAgain()
	s.resumeAfterRoom(ctx)
	return clearDone, cost
}

// abandonStep tells the history to abandon the pass of a clearing that a person chose to stop, and, when it has answered, ends the clearing as
// stopped: the sources that record the history decide again, and list again. A history that does not hold the environment has nothing to abandon.
// A history that cannot answer leaves the clearing as it is, closed, and the next look tells it again.
func (s *GraphHistoryAdminService) abandonStep(ctx context.Context, details *GraphHistoryDetailsRecord, pass clearPass) (clearOutcome, time.Duration) {
	began := s.clock.Now()
	stepCtx, cancel := context.WithTimeout(ctx, s.redactTimeout)
	_, err := s.backend.Clear(stepCtx, graphhistory.ClearRequest{Environment: pass.environment, Before: pass.before, MaxRows: 0, Abandon: true})
	cancel()
	cost := s.clock.Now().Sub(began)
	if err != nil && !errors.Is(err, graphhistory.ErrNotFound) {
		return s.clearFailure(ctx, details, pass, err), cost
	}
	switch details.clearStopped(pass, s.clock.Now()) {
	case steppedGone:
		return clearMore, cost
	case steppedUnsaved:
		return s.clearFailure(ctx, details, pass, errClearNotSaved), cost
	case steppedKept:
	}
	// The history holds what the clearing had not deleted, and is read again; room that the steps freed lets a history that stopped for want of
	// disk record again.
	s.ingest.decideAgain()
	s.resumeAfterRoom(ctx)
	return clearDone, cost
}

// clearFailure records why a step failed, in the words of the record, and says that the clearing failed. A step that the end of the loop cut is
// no failure of the clearing.
func (s *GraphHistoryAdminService) clearFailure(ctx context.Context, details *GraphHistoryDetailsRecord, pass clearPass, err error) clearOutcome {
	if ctx.Err() != nil {
		return clearCut
	}
	s.log.Warnw(ctx, "graph history could not clear a history", "errorClass", telemetryutil.ErrorClass(err))
	details.clearFailed(pass, removalFailureOf(err))
	return clearFailed
}

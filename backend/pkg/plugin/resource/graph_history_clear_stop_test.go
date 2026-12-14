package resource

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// A clearing that keeps failing leaves the history closed. A person may stop it once it has failed several looks in a row, or when the history is
// unavailable: the history stays closed until the history has abandoned the pass, and then it is open again as it is, with the count of what was deleted.

// failedLooks makes a clearing under way fail n looks in a row, as a history whose steps fail does.
func (r *clearRig) failedLooks(t *testing.T, n int) {
	t.Helper()
	for range n {
		r.history.pushClear(clearStep{err: errors.New("a disk")})
		r.run(context.Background(), t, 0)
	}
}

// clearingThatFailed is a rig whose connection was chosen to be cleared, whose first step deleted 700 rows and whose next steps failed n looks in a row.
func clearingThatFailed(t *testing.T, n int) *clearRig {
	t.Helper()
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 700, More: true}})
	rig.history.pushClear(clearStep{err: errors.New("a disk")})
	rig.run(context.Background(), t, 1)
	rig.failedLooks(t, n-1)
	return rig
}

func TestAClearingMayBeStoppedOnlyWhenItHasFailedSeveralLooksInARowOrFoundTheHistoryUnavailable(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "pods")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 40, false, detailsAt(1)))
	failing := clearPass{environment: "env-1", before: "1700000000000000", stop: false}

	assert.False(t, clearOfConnection(record, "acme", "east").Stoppable, "a clearing that is going on is not one to stop")
	require.ErrorIs(t, record.claimStop("acme", "east"), errClearGoing)

	for range graphHistoryClearStopAfter - 1 {
		record.clearFailed(failing, GraphHistoryRemovalTimedOut)
	}
	assert.False(t, clearOfConnection(record, "acme", "east").Stoppable, "it has failed fewer looks in a row than it takes")
	record.clearFailed(failing, GraphHistoryRemovalTimedOut)
	view := clearOfConnection(record, "acme", "east")
	assert.True(t, view.Stoppable)
	assert.Equal(t, GraphHistoryRemovalTimedOut, view.Failure)

	require.True(t, stepClear(record, failing, 10, false, detailsAt(2)), "a step that succeeds")
	assert.False(t, clearOfConnection(record, "acme", "east").Stoppable, "begins the count again")
	record.clearFailedAll()
	assert.True(t, clearOfConnection(record, "acme", "east").Stoppable, "a history that is unavailable cannot go on: nobody waits for looks")

	require.ErrorIs(t, record.claimStop("acme", "nobody"), errClearIdle, "a connection that has no clearing has nothing to stop")
}

func TestAStopIsWrittenFirstTheHistoryStaysClosedUntilItHasAbandonedItsPassAndThenIsOpenAsItIs(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "pods")
	recordsInto(record, "acme", "west", "env-1", GraphHistoryDetailsRecorded, "pods")
	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/west"), detailsAt(0)))
	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 40, false, detailsAt(1)))
	record.clearFailedAll()

	require.NoError(t, record.claimStop("acme", "west"), "a connection the clearing was chosen for stops it as well as the one that chose it")

	assert.True(t, record.clearingIn("env-1"), "the choice is written, and the history stays closed until the history has answered")
	assert.False(t, clearOfConnection(record, "acme", "east").Stoppable, "and the person is not asked twice")
	assert.True(t, clearOfConnection(record, "acme", "east").Stopping, "the row says that the history has not been told yet")
	assert.True(t, clearOfConnection(record, "acme", "west").Stopping, "for every connection the clearing was chosen for")
	require.NoError(t, record.claimStop("acme", "east"), "a second choice changes nothing")
	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	stopping, pending := reopened.nextClear(nil)
	require.True(t, pending, "a restart does not forget it")
	assert.True(t, stopping.stop)
	assert.True(t, reopened.clearingIn("env-1"), "and the history is still closed")

	pass, found := record.nextClear(nil)
	require.True(t, found)
	assert.True(t, pass.stop, "the loop is told to abandon the pass, and no longer to take a step")
	require.Equal(t, steppedKept, record.clearStopped(pass, detailsAt(5)))

	assert.False(t, record.clearingIn("env-1"), "the history is open again")
	for _, name := range []string{"east", "west"} {
		view := clearOfConnection(record, "acme", name)
		assert.Equal(t, GraphHistoryClearStopped, view.State, name)
		assert.Equal(t, 40, view.Removed, name+": the count of what was deleted")
		assert.Equal(t, graphhistory.InstantOf(detailsAt(5)), view.Finished, name)
		assert.Empty(t, view.Failure, name)
		assert.False(t, view.Stoppable, name)
		assert.False(t, view.Stopping, name+": the history was told")
		assert.True(t, view.Clearable, name+": what it recorded is there, so that the person may choose to clear it again")
	}
	_, pending = record.nextClear(nil)
	assert.False(t, pending)
	assert.Equal(t, record.clearListing(), NewGraphHistoryDetailsRecord(root, logging.NewNop()).clearListing(), "and what the host says is what it says after a restart")

	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/west"), detailsAt(6)), "a person who chooses to clear it again begins a clearing of its own")
	again, _ := clearStateOf(record, "env-1")
	assert.Equal(t, GraphHistoryClearing, again.State)
	assert.Zero(t, again.Removed)
	assert.Empty(t, again.Before)
}

func TestAClearingReadFromAFileIsOneTheHostCouldHaveWritten(t *testing.T) {
	clearing := detailsClear{Environment: "env-1", State: GraphHistoryClearing, Decided: "1700000000000000", Failed: 4, Stop: true, Covers: nil}
	stopped := detailsClear{Environment: "env-1", State: GraphHistoryClearStopped, Decided: "1700000000000000", Finished: "1700000000000009", Removed: 5, Covers: nil}
	require.True(t, clearing.valid(), "a clearing that was told to stop after it failed")
	require.True(t, stopped.valid())

	for name, mutate := range map[string]func(*detailsClear){
		"a stopped clearing that does not say when it ended":     func(c *detailsClear) { c.Finished = "" },
		"a stopped clearing that is still to be stopped":         func(c *detailsClear) { c.Stop = true },
		"a stopped clearing that says why it failed":             func(c *detailsClear) { c.Failure = GraphHistoryRemovalFailed },
		"a stopped clearing that counts failed looks":            func(c *detailsClear) { c.Failed = 2 },
		"a clearing that counts failed looks below zero":         func(c *detailsClear) { c.State, c.Finished, c.Failed = GraphHistoryClearing, "", -1 },
		"a clearing that says when it ended":                     func(c *detailsClear) { c.State, c.Finished = GraphHistoryClearing, "1700000000000009" },
		"a clearing of a state the host does not know":           func(c *detailsClear) { c.State = "paused" },
		"a clearing whose count of deleted rows is below zero":   func(c *detailsClear) { c.Removed = -1 },
		"a stopped clearing with an instant that is not numbers": func(c *detailsClear) { c.Finished = "later" },
	} {
		held := stopped
		mutate(&held)

		assert.False(t, held.valid(), name)
	}
}

func TestAPersonStopsAClearingThatKeepsFailingAndTheHistoryIsAbandonedAndOpenedAgain(t *testing.T) {
	rig := clearingThatFailed(t, graphHistoryClearStopAfter)
	ctx := context.Background()
	listed, err := rig.service.ListClearable(ctx)
	require.NoError(t, err)
	require.True(t, listed[0].Stoppable, "the window is told that the clearing may be stopped")
	assert.Equal(t, GraphHistoryClearing, listed[0].State)
	called := len(rig.history.called())

	answer, err := rig.service.StopClearing(ctx, clearRequestOf("acme", "east").Target)

	require.NoError(t, err)
	assert.Equal(t, GraphHistoryClearing, answer.State, "the history stays closed until it has answered")
	assert.False(t, answer.Stoppable)
	assert.True(t, answer.Stopping, "the answer to the choice says that the history is to be told")
	assert.True(t, rig.ingest.clearing("env-1"))
	assert.Len(t, rig.service.maintenance.wake, 1, "the loop is woken, so that the history is told at once")
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 0, More: false}})

	again := rig.run(ctx, t, 0)

	assert.False(t, again)
	requests := rig.history.clearRequests()
	last := requests[len(requests)-1]
	assert.True(t, last.Abandon, "the history is told to abandon the pass")
	assert.Equal(t, clearedInstant, last.Before, "the pass the record holds")
	assert.Equal(t, graphhistory.Environment("env-1"), last.Environment)
	require.NoError(t, last.Validate())
	assert.Equal(t, append(rig.history.called()[:called:called], "clear"), rig.history.called(), "and nothing else: the sources are not ended again, and the sink is not flushed")
	held := rig.state(t, "env-1")
	assert.Equal(t, GraphHistoryClearStopped, held.State)
	assert.Equal(t, 700, held.Removed)
	assert.False(t, rig.ingest.clearing("env-1"), "the history is open again as it is")
	listed, err = rig.service.ListClearable(ctx)
	require.NoError(t, err)
	assert.Equal(t, GraphHistoryClearStopped, listed[0].State)
	assert.Equal(t, 700, listed[0].Removed, "and the row says how many rows were deleted")

	rig.run(ctx, t, 0)
	assert.Len(t, rig.history.called(), called+1, "a look that follows has nothing to do")
}

func TestAStopThatIsAskedBeforeTheClearingHasFailedEnoughIsRefusedAndChangesNothing(t *testing.T) {
	rig := clearingThatFailed(t, graphHistoryClearStopAfter-1)
	ctx := context.Background()

	_, err := rig.service.StopClearing(ctx, clearRequestOf("acme", "east").Target)

	assert.Equal(t, "CONFLICT", codeOf(t, err), "the clearing went on since the window looked: that is not a change of the connections that share the history, and a window does not say so")
	assert.False(t, rig.state(t, "env-1").Stop)
	_, err = rig.service.StopClearing(ctx, clearRequestOf("acme", "west").Target)
	assert.Equal(t, "NOT_FOUND", codeOf(t, err), "and a connection with no clearing has none to stop")
	_, err = rig.service.StopClearing(ctx, clearRequestOf("acme", "").Target)
	assert.Equal(t, "INVALID_REQUEST", codeOf(t, err))
}

func TestAStopConfirmedAfterTheLoopTriedTheClearingAgainAndItWentOnIsRefusedAsAConflictAndChangesNothing(t *testing.T) {
	rig := clearingThatFailed(t, graphHistoryClearStopAfter)
	ctx := context.Background()
	listed, err := rig.service.ListClearable(ctx)
	require.NoError(t, err)
	require.True(t, listed[0].Stoppable, "the window offered Stop")
	// The loop tries the clearing again on its own, as it does after a wait, and the step succeeds, before the person confirms.
	pass, found := rig.details.nextClear(nil)
	require.True(t, found)
	require.True(t, stepClear(rig.details, pass, 50, false, rig.clock.Now()))
	for len(rig.service.maintenance.wake) > 0 {
		<-rig.service.maintenance.wake
	}

	_, err = rig.service.StopClearing(ctx, clearRequestOf("acme", "east").Target)

	assert.Equal(t, "CONFLICT", codeOf(t, err), "the clearing goes on, which is not what a window says of a change of the connections that share the history")
	assert.False(t, rig.state(t, "env-1").Stop, "and nothing was chosen")
	assert.Empty(t, rig.service.maintenance.wake, "nor the loop woken")
}

func TestAStopIsMadeWhileTheHistoryIsUnavailableAndTheHistoryIsAbandonedWhenItCanBe(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.info = func() (graphhistory.Info, error) {
		return graphhistory.Info{Available: false, Reason: graphhistory.ReasonFile}, nil
	}
	ctx := context.Background()
	rig.run(ctx, t, 0)
	listed, err := rig.service.ListClearable(ctx)
	require.NoError(t, err)
	require.True(t, listed[0].Stoppable, "an unavailable history is told at the first look: nobody waits for more")
	assert.Equal(t, GraphHistoryRemovalUnavailable, listed[0].Failure)

	_, err = rig.service.StopClearing(ctx, clearRequestOf("acme", "east").Target)

	require.NoError(t, err, "the choice is kept, though the history cannot hear it now")
	rig.run(ctx, t, 0)
	assert.Empty(t, rig.history.called(), "the history is not called while it cannot be")
	assert.True(t, rig.ingest.clearing("env-1"), "and it stays closed: it may still hide what it holds from its readers")
	assert.True(t, rig.state(t, "env-1").Stop)

	rig.history.info = func() (graphhistory.Info, error) { return graphhistory.Info{Available: true}, nil }
	rig.history.pushClear(clearStep{})
	rig.run(ctx, t, 0)

	assert.True(t, rig.history.clearRequests()[0].Abandon)
	assert.Equal(t, GraphHistoryClearStopped, rig.state(t, "env-1").State)
	assert.False(t, rig.ingest.clearing("env-1"))
}

func TestAHistoryThatCannotAbandonThePassStaysClosedAndIsToldAgainAtTheNextLook(t *testing.T) {
	for name, test := range map[string]struct {
		err    error
		closed bool
	}{
		"a step that failed":                    {err: errors.New("a path /home/someone/graph.db"), closed: true},
		"a history that does not hold the pass": {err: graphhistory.ErrNotFound, closed: false},
	} {
		rig := clearingThatFailed(t, graphHistoryClearStopAfter)
		ctx := context.Background()
		_, err := rig.service.StopClearing(ctx, clearRequestOf("acme", "east").Target)
		require.NoError(t, err, name)
		rig.history.pushClear(clearStep{err: test.err}, clearStep{})

		rig.run(ctx, t, 0)

		held := rig.state(t, "env-1")
		assert.Equal(t, test.closed, rig.ingest.clearing("env-1"), name)
		if !test.closed {
			assert.Equal(t, GraphHistoryClearStopped, held.State, name+": there is nothing to abandon in a history that does not hold it, so the clearing is stopped")
			continue
		}
		assert.Equal(t, GraphHistoryClearing, held.State, name)
		assert.True(t, held.Stop, name+": the choice stands")
		assert.Equal(t, GraphHistoryRemovalFailed, held.Failure, name)

		rig.run(ctx, t, 0)

		assert.Equal(t, GraphHistoryClearStopped, rig.state(t, "env-1").State, name+": the next look tells the history again")
		assert.False(t, rig.ingest.clearing("env-1"), name)
	}
}

func TestOnlyAWindowOfTheHostMayStopAClearing(t *testing.T) {
	for name, realm := range map[string]invocation.ContextScope{"a caller that is not a window": invocation.NewScope(invocation.KindHost), "a window of the host": invocation.NewScope(invocation.KindWindow)} {
		rig := newClearRig(t, appstate.NewTestService(t).RootDir(), maintenanceNow(), realm)
		rig.records("acme", "east", "pods")
		recordsInto(rig.details, "acme", "other", "env-2", GraphHistoryDetailsRecorded, "pods")
		require.NoError(t, rig.details.claimClear("acme", "east", nil, rig.clock.Now()))
		rig.details.clearFailedAll()

		_, err := rig.service.StopClearing(context.Background(), clearRequestOf("acme", "east").Target)

		if name == "a window of the host" {
			require.NoError(t, err, name)
			continue
		}
		assert.Equal(t, "FORBIDDEN", codeOf(t, err), name)
		assert.False(t, rig.state(t, "env-1").Stop, name+": and nothing was chosen")
		assert.Empty(t, rig.service.maintenance.wake, name+": nor the loop woken")
	}
}

func TestAClearingThatAPersonStoppedBeforeItDeletedARowLeavesTheHistoryAsItWasAndNoConnectionIsToldOfAClearing(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "pods")
	recordsInto(record, "acme", "west", "env-1", GraphHistoryDetailsRecorded, "pods")
	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/west"), detailsAt(0)))
	record.clearFailedAll()
	require.NoError(t, record.claimStop("acme", "east"))
	pass, found := record.nextClear(nil)
	require.True(t, found)
	require.True(t, pass.stop)

	require.Equal(t, steppedKept, record.clearStopped(pass, detailsAt(5)))

	assert.False(t, record.clearingIn("env-1"), "the history is open again")
	for _, name := range []string{"east", "west"} {
		view := clearOfConnection(record, "acme", name)
		assert.Equal(t, GraphHistoryClearIdle, view.State, name+": nothing was deleted, so the history is as it was, and no state says otherwise")
		assert.Zero(t, view.Removed, name)
		assert.Empty(t, view.Finished, name)
		assert.False(t, view.Stoppable, name)
		assert.True(t, view.Clearable, name+": and a person may still choose to clear it")
		assert.Equal(t, 1, view.Histories, name)
	}
	held, kept := clearStateOf(record, "env-1")
	require.True(t, kept, "the record keeps the attempt for itself")
	assert.Equal(t, GraphHistoryClearStopped, held.State)
	assert.Equal(t, record.clearListing(), NewGraphHistoryDetailsRecord(root, logging.NewNop()).clearListing(), "and a restart says the same")

	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/west"), detailsAt(6)), "a person who chooses again begins a clearing of its own")
	assert.Equal(t, GraphHistoryClearing, clearOfConnection(record, "acme", "east").State)
}

func TestAClearingThatAPersonStoppedAfterAStepWasAnsweredIsToldOfWhateverItsCountSays(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "pods")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	pass, found := record.nextClear(nil)
	require.True(t, found)
	// The first step answers that it deleted none and that more is left, which the history may; later steps deleted rows whose counts a restart lost.
	require.True(t, stepClear(record, pass, 0, false, detailsAt(1)))
	record.clearFailedAll()
	require.NoError(t, record.claimStop("acme", "east"))
	next, found := record.nextClear(nil)
	require.True(t, found)
	require.True(t, next.stop)
	require.Equal(t, steppedKept, record.clearStopped(next, detailsAt(5)))

	view := clearOfConnection(record, "acme", "east")

	assert.Equal(t, GraphHistoryClearStopped, view.State, "a step was answered, so rows may have been deleted, whatever the count says")
	assert.Zero(t, view.Removed)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(5)), view.Finished)
	assert.True(t, view.Clearable, "and a person may choose to clear it again")
}

// A person who is asked whether to stop a clearing is told that nothing was deleted only when it is so, and the count says no such thing: a step may answer
// that it deleted none and that more is left. So the listing says whether the history has answered a step.
func TestAClearingSaysItHasBegunOnceTheHistoryAnsweredAStepWhateverTheCountSays(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "pods")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	assert.False(t, clearOfConnection(record, "acme", "east").Begun, "chosen, and the history was not asked to delete anything yet")

	pass, found := record.nextClear(nil)
	require.True(t, found)
	require.True(t, stepClear(record, pass, 0, false, detailsAt(1)))

	view := clearOfConnection(record, "acme", "east")
	assert.True(t, view.Begun, "the history answered a step, which may have deleted rows whatever it counted")
	assert.Zero(t, view.Removed)
}

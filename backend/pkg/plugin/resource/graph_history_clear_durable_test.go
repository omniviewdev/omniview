package resource

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// What the record holds before the host acts on a step of a clearing: the instant the clearing clears before, and its end. A write that fails
// is given back whole, and the history stays closed, because a file that still says clearing deletes, after a restart, what was recorded since.

// breaksTheRecord makes every write of the record fail, as a disk that failed would: a directory is where the file goes.
func (r *clearRig) breaksTheRecord(t *testing.T) {
	t.Helper()
	require.NoError(t, r.root.Remove(graphHistoryDetailsFile))
	require.NoError(t, r.root.MkdirAll(filepath.Join(graphHistoryDetailsFile, "held"), 0o700))
}

// mendsTheRecord makes the record writable again: the next write makes the file.
func (r *clearRig) mendsTheRecord(t *testing.T) {
	t.Helper()
	require.NoError(t, r.root.RemoveAll(graphHistoryDetailsFile))
}

func TestAClearingWhoseEndCannotBeWrittenIsNotEndedAndTheNextLookRepeatsItsLastCallAndWritesIt(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.pushClear(
		clearStep{result: graphhistory.ClearResult{Removed: 500, More: true}},
		clearStep{result: graphhistory.ClearResult{Removed: 20, More: false}, during: func() { rig.breaksTheRecord(t) }},
	)

	again := rig.run(context.Background(), t, 1)

	assert.False(t, again, "a clearing that failed is not tried again before the next look")
	held := rig.state(t, "env-1")
	assert.Equal(t, GraphHistoryClearing, held.State, "the record could not say cleared, so it does not")
	assert.Equal(t, 500, held.Removed, "and holds what it held before the last step")
	assert.Equal(t, GraphHistoryRemovalFailed, held.Failure, "the window is told that it stopped")
	assert.Empty(t, held.Finished)
	assert.Equal(t, clearedInstant, held.Before)
	assert.True(t, rig.ingest.clearing("env-1"), "recording does not resume while the file could still say clearing")

	rig.mendsTheRecord(t)
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 0, More: false}})
	rig.run(context.Background(), t, 0)

	ended := rig.state(t, "env-1")
	assert.Equal(t, GraphHistoryCleared, ended.State)
	assert.Equal(t, 500, ended.Removed)
	assert.False(t, rig.ingest.clearing("env-1"))
	requests := rig.history.clearRequests()
	require.Len(t, requests, 3)
	assert.Equal(t, clearedInstant, requests[2].Before, "the next look repeats the last call of the pass with its instant: it removes nothing and says it is done")
	reopened, found := clearStateOf(NewGraphHistoryDetailsRecord(rig.root, logging.NewNop()), "env-1")
	require.True(t, found)
	assert.Equal(t, GraphHistoryCleared, reopened.State, "and the file says so before anything records again")
}

func TestAClearingWhoseFirstStepCannotBeWrittenKeepsNoInstantAndBeginsAgainWithTheSourcesHeldOff(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 9, More: true}, during: func() { rig.breaksTheRecord(t) }})

	rig.run(context.Background(), t, 0)

	held := rig.state(t, "env-1")
	assert.Empty(t, held.Before, "the instant the history named is not held, so that no later step relies on what only memory holds")
	assert.Zero(t, held.Removed)
	assert.Equal(t, GraphHistoryRemovalFailed, held.Failure)
	assert.True(t, rig.ingest.clearing("env-1"))

	rig.mendsTheRecord(t)
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 4, More: false, Before: "1772600000000000"}})
	rig.run(context.Background(), t, 0)

	requests := rig.history.clearRequests()
	require.Len(t, requests, 2)
	assert.Empty(t, requests[0].Before)
	assert.Empty(t, requests[1].Before, "the next look is a pass of its own: the history names a later instant, and what the first removed stays removed")
	assert.Equal(t, []string{"flush", "clear", "flush", "clear"}, rig.history.called(), "with its sources ended and its sink written first, as every pass begins")
	ended := rig.state(t, "env-1")
	assert.Equal(t, GraphHistoryCleared, ended.State)
	assert.Equal(t, graphhistory.Instant("1772600000000000"), ended.Before)
}

func TestACompactionThatEndedIsKeptForAClearingWhateverElseTheRecordHolds(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "pods")
	// Recording is off: the record holds nothing of how the connection records its types, and no question.
	record.prune(func(string, string) bool { return false })
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	require.True(t, stepClear(record, clearPass{environment: "env-1"}, 5, true, detailsAt(1)))
	require.False(t, clearOfConnection(record, "acme", "east").Compacted)

	record.compacted(detailsAt(2))

	assert.True(t, clearOfConnection(record, "acme", "east").Compacted)
	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	assert.True(t, clearOfConnection(reopened, "acme", "east").Compacted, "a restart does not say again that the files hold what was deleted")
}

func TestWhetherAHistoryIsBeingClearedIsAnsweredWhileTheRecordIsBeingWritten(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "pods")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))

	// A write of the record holds its lock across the disk. Every decision of every connection asks this question, under a lock of its own.
	record.mu.Lock()
	answered := make(chan [2]bool, 1)
	go func() { answered <- [2]bool{record.clearingIn("env-1"), record.clearingIn("env-2")} }()
	select {
	case got := <-answered:
		assert.Equal(t, [2]bool{true, false}, got)
	case <-time.After(5 * time.Second):
		record.mu.Unlock()
		t.Fatal("the question waited for the record to be written")
	}
	record.mu.Unlock()

	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 1, true, detailsAt(1)))
	assert.False(t, record.clearingIn("env-1"), "and what the record says of the end of the clearing is what it answers")
}

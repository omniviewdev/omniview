package resource

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// What a person was told is what is removed, and nothing else. These tests are about the ways a removal could reach details that nobody asked
// about: details recorded again by a later release, details of another connection to the same cluster, a clock that moved, a question that
// changed after the person looked.

func seenIn(environment graphhistory.Environment, mode GraphHistoryDetails) []detailsSeen {
	return []detailsSeen{{typ: "secrets", name: "Secrets", environment: environment, mode: mode}}
}

// source makes a connection of the rig record a type into a history, as a source of the ingest does while the connection is connected.
func (r *removalRig) source(plugin, connection string, environment graphhistory.Environment, typ string, mode GraphHistoryDetails) {
	key := ingestConnectionKey{pluginID: plugin, connection: connection}
	r.ingest.mu.Lock()
	held := r.ingest.connections[key]
	r.ingest.mu.Unlock()
	if held == nil {
		held = r.ingest.newConnection(key)
		r.ingest.mu.Lock()
		r.ingest.connections[key] = held
		r.ingest.mu.Unlock()
	}
	held.sources[typ] = &ingestSource{env: environment, typ: ingestType{typ: typ, details: mode}}
}

func TestARemovalChosenAfterATypeRecordsDetailsAgainNeverRemovesWhatWasRecordedSince(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsKeep, "secrets")
	// A later release of the plugin declares the type recorded, and its details are recorded for days.
	again := rig.clock.Now().Add(time.Hour)
	rig.details.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsRecorded), again)
	rig.clock.advance(72 * time.Hour)
	rig.source("acme", "east", "env-1", "secrets", GraphHistoryDetailsRecorded)

	rig.choose(detailsRemove, "secrets")

	assert.Equal(t, graphhistory.InstantOf(again), rig.older("secrets").Before, "the instant is fixed by the choice, at the moment details were recorded again")
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 7, More: false}})
	rig.run(context.Background(), t, 0)

	requests := rig.history.requests()
	require.Len(t, requests, 1, "a removal whose instant is fixed does not wait for a source that records details: what it records is not the removal's to remove")
	assert.Equal(t, graphhistory.InstantOf(again), requests[0].Before, "it removes what was recorded before the details came back, and never what was recorded since")
	assert.Equal(t, []string{"redact"}, rig.history.called(), "and there is no instant for the history to take, so nothing is written first")
	assert.Equal(t, GraphHistoryOlderDetailsRemoved, rig.older("secrets").State)
}

func TestARemovalNotYetBegunIsLimitedToBeforeDetailsWereRecordedAgain(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	require.Empty(t, rig.older("secrets").Before, "the first step has not been made")
	// The plugin goes back to recording the type before the loop looks, and the source is gone again when it does.
	again := rig.clock.Now().Add(time.Hour)
	rig.details.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsRecorded), again)
	rig.clock.advance(48 * time.Hour)
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 3, More: false}})

	rig.run(context.Background(), t, 0)

	requests := rig.history.requests()
	require.Len(t, requests, 1)
	assert.Equal(t, graphhistory.InstantOf(again), requests[0].Before, "the instant was fixed when the details came back, so that a removal that begins later does not reach them")
}

func TestARemovalDoesNotBeginWhileASourceRecordsDetailsAndHasNoInstantToStopAt(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.source("acme", "east", "env-1", "secrets", GraphHistoryDetailsRecorded)
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 3, More: false}})

	rig.run(context.Background(), t, 0)

	assert.Empty(t, rig.history.called(), "the control: with no instant fixed, what the source sends next would be reached, so the removal waits")
}

func TestAnotherDeclarationDuringARemovalAsksAboutWhatWasRecordedInBetweenWhenItEnds(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	// The first step is made, the plugin records the type again, and declares it sensitive again, all while the removal is under way.
	first := rig.clock.Now()
	pass, _ := rig.details.nextRemoval(nil)
	require.True(t, stepWith(rig.details, pass, 10, false, first))
	fixed := rig.older("secrets").Before
	require.NotEmpty(t, fixed)
	rig.details.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsRecorded), first.Add(time.Hour))
	rig.details.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsSensitive), first.Add(2*time.Hour))
	require.Equal(t, fixed, rig.older("secrets").Before, "the instant of the removal under way does not move")
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 5, More: false}})

	rig.run(context.Background(), t, 0)

	asked := rig.older("secrets")
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, asked.State, "the person is asked about the details recorded in between")
	assert.Equal(t, graphhistory.InstantOf(first.Add(2*time.Hour)), asked.Stopped)
	assert.Empty(t, asked.Removed)
	before := len(rig.history.requests())
	rig.run(context.Background(), t, 0)
	assert.Len(t, rig.history.requests(), before, "and nothing of them is removed until the person chooses")
}

func TestTheFirstStepOfARemovalLeavesTheInstantToTheHistoryWhateverTheClockOfTheHostSays(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.clock.advance(-2 * time.Hour)
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 3, More: false}})

	rig.run(context.Background(), t, 0)

	requests := rig.history.requests()
	require.Len(t, requests, 1)
	assert.Empty(t, requests[0].Before, "the host names no instant: a clock that stepped back would leave versions that the sink stamped later")
	assert.Equal(t, removalInstant, rig.older("secrets").Before, "the instant is the one the history named")
}

func TestAStepThatNamesNoInstantIsAFailureOfTheHistoryAndFixesNothing(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 3, More: true}, noInstant: true})

	rig.run(context.Background(), t, 0)

	older := rig.older("secrets")
	assert.Equal(t, GraphHistoryRemovalFailed, older.Failure, "an implementation that breaks the contract is a failed step")
	assert.Empty(t, older.Before, "and no instant is kept that nobody named")
	assert.Zero(t, older.Removed)
}

func TestTwoConnectionsToTheSameHistoryShareOneQuestionAndOneChoice(t *testing.T) {
	rig := newRemovalRigOf(t)
	for _, connection := range []string{"east", "west"} {
		rig.details.observe("acme", connection, seenIn("env-1", GraphHistoryDetailsRecorded), rig.clock.Now().Add(-time.Hour))
	}
	rig.details.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsSensitive), rig.clock.Now().Add(-30*time.Minute))
	rig.details.observe("acme", "west", seenIn("env-1", GraphHistoryDetailsSensitive), rig.clock.Now().Add(-29*time.Minute))

	listed := rig.details.listing()
	require.Len(t, listed, 2, "both connections are told")
	require.Len(t, rig.details.questions, 1, "of one question, since the details are in one history")
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "west"}}, listed[0].Types[0].Also, "and each is told of the other, so that nobody reads a choice as one about this connection alone")
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "east"}}, listed[1].Types[0].Also)

	rig.clock.advance(time.Minute)
	require.NoError(t, decideAs(rig.details, "acme", "west", []string{"secrets"}, detailsRemove, rig.clock.Now()))

	for _, connection := range []string{"east", "west"} {
		assert.Equal(t, GraphHistoryOlderDetailsRemoving, rig.details.olderOf("acme", connection, "secrets").State, connection+": a choice made for one is the removal of the history, and every connection says so")
	}
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 4, More: false}})
	rig.run(context.Background(), t, 0)
	assert.Len(t, rig.history.requests(), 1, "and one pass does it")

	rig.details.observe("acme", "north", seenIn("env-1", GraphHistoryDetailsSensitive), rig.clock.Now())
	assert.Empty(t, rig.details.probes(), "a new connection to a history the record has met is not asked of the history again")
	north := rig.details.olderOf("acme", "north", "secrets")
	require.NotNil(t, north)
	assert.Equal(t, GraphHistoryOlderDetailsRemoved, north.State, "it is told what became of the details, and is not asked again about details that were removed")
}

func TestARemovalWaitsWhileAnyConnectionToTheHistoryStillRecordsTheDetails(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.source("acme", "west", "env-1", "secrets", GraphHistoryDetailsRecorded)
	rig.source("acme", "east", "env-1", "secrets", GraphHistoryDetailsSensitive)
	rig.history.push(removalStep{result: graphhistory.RedactResult{Removed: 3, More: false}})

	rig.run(context.Background(), t, 0)

	assert.Empty(t, rig.history.called(), "the connection that asked is silent, and another to the same history is not: its details are not yet behind the instant")
	rig.source("acme", "west", "env-1", "secrets", GraphHistoryDetailsSensitive)
	rig.run(context.Background(), t, 0)
	assert.Equal(t, []string{"flush", "redact"}, rig.history.called(), "it goes on once none records details")
}

func TestAQuestionStaysWithTheHistoryItIsAboutWhenTheClusterBehindAConnectionIsReplaced(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	record.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsRecorded), detailsAt(0))
	record.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsSensitive), detailsAt(10))
	require.NoError(t, decideAs(record, "acme", "east", []string{"secrets"}, detailsKeep, detailsAt(11)))

	record.observe("acme", "east", seenIn("env-2", GraphHistoryDetailsSensitive), detailsAt(20))

	assert.Nil(t, record.olderOf("acme", "east", "secrets"), "nothing of the old history is said of the new one")
	listed := record.listingOf("acme", "east").Types
	require.Len(t, listed, 1, "but what the person chose about the old one is not lost")
	assert.Equal(t, GraphHistoryOlderDetailsKept, listed[0].State)
	assert.True(t, listed[0].Previous, "and it is said to be the history the connection used before")
	require.NoError(t, decideAs(record, "acme", "east", []string{"secrets"}, detailsRemove, detailsAt(30)), "the person can still decide about it")
	pass, found := record.nextRemoval(nil)
	require.True(t, found)
	assert.Equal(t, graphhistory.Environment("env-1"), pass.key.environment, "for the history it is about")
}

func TestATypeThatWasAlwaysSensitiveIsAskedAboutAsOfTheFirstSightAndNeverAsOfALaterOne(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	record.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsSensitive), detailsAt(0))
	require.Len(t, record.probes(), 1)

	// The type leaves the plan before the history could be asked, and comes back much later.
	record.observe("acme", "east", nil, detailsAt(10))
	record.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsSensitive), detailsAt(500))

	probes := record.probes()
	require.Len(t, probes, 1, "the history is still to be asked")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(0)), probes[0].at, "as of the first sight: what the host wrote since is identity alone, and a question about it would be false")

	record.probed(probes[0], false)
	record.observe("acme", "east", nil, detailsAt(600))
	record.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsSensitive), detailsAt(700))
	assert.Empty(t, record.probes(), "a history that was asked is not asked again when the type comes back")
	assert.Nil(t, olderOfSecrets(record))
}

func TestARecordIsKeptWithinTheLimitsItIsReadWith(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	record := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	record.mu.Lock()
	for i := range graphHistoryDetailsConnections + 6 {
		record.entries[detailsKey{plugin: "acme", connection: fmt.Sprintf("c%04d", i), typ: "secrets"}] = &detailsEntry{
			Type: "secrets", Name: "Secrets", Environment: "env-1", Mode: GraphHistoryDetailsRecorded, Since: "1",
		}
	}
	require.False(t, record.withinLimitsLocked(), "the control: this is more than a file is read with")
	record.trimLocked()
	require.True(t, record.withinLimitsLocked())
	require.NoError(t, record.saveLocked())
	record.mu.Unlock()

	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())

	assert.Equal(t, graphHistoryDetailsConnections, detailsEntryCount(reopened), "what the host writes is what it reads: no file is set aside for being past a limit the host did not keep")
	assert.Len(t, detailsFileNames(t, root), 1)
}

func TestARecordDropsTheEntriesOfConnectionsRecordingIsNotOnForAndKeepsTheirQuestions(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	for _, connection := range []string{"east", "west"} {
		record.observe("acme", connection, seenIn("env-1", GraphHistoryDetailsRecorded), detailsAt(0))
	}
	record.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsSensitive), detailsAt(10))

	record.prune(func(_, connection string) bool { return connection == "east" })

	_, east := detailsEntryOf(record, "acme", "east", "secrets")
	_, west := detailsEntryOf(record, "acme", "west", "secrets")
	assert.True(t, east)
	assert.False(t, west, "a connection that is not recorded has no entry: a record that grew with every connection ever listed would never shrink")
	assert.NotNil(t, record.olderOf("acme", "east", "secrets"), "and a question is never pruned")
}

func TestADecisionMayNameAsManyTypesAsAConnectionKeepsQuestionsFor(t *testing.T) {
	names := func(n int) GraphHistoryOlderDetailsDecision {
		request := decisionOf("acme", "east")
		for i := range n {
			request.Types = append(request.Types, GraphHistoryOlderDetailsQuestion{Type: fmt.Sprintf("type-%d", i), Stopped: ""})
		}
		return request
	}

	require.NoError(t, validateGraphHistoryDecision(names(graphHistoryDetailsTypes)), "a connection can hold this many questions, and a window sends all that it was shown")
	assert.Error(t, validateGraphHistoryDecision(names(graphHistoryDetailsTypes+1)))
}

func TestAChoiceNamesTheQuestionThePersonWasShownAndNotAnotherAboutTheSameType(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	shown := decisionOf("acme", "east", "secrets")
	// The question is answered and asked again before the person, who looked at the first, chooses.
	rig.choose(detailsKeep, "secrets")
	rig.details.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsRecorded), rig.clock.Now().Add(time.Hour))
	rig.details.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsSensitive), rig.clock.Now().Add(2*time.Hour))
	require.Equal(t, GraphHistoryOlderDetailsAwaiting, rig.older("secrets").State, "a new question about newer details")

	_, err := rig.service.RemoveOlderDetails(context.Background(), shown)

	assert.Equal(t, "RESET_REQUIRED", codeOf(t, err), "a choice about the question that was shown is not applied to the one that is there now")
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, rig.older("secrets").State, "and nothing was changed")
	current := rig.older("secrets")
	fresh := decisionOf("acme", "east")
	fresh.Types = append(fresh.Types, GraphHistoryOlderDetailsQuestion{Type: "secrets", Stopped: current.Stopped})
	_, err = rig.service.RemoveOlderDetails(context.Background(), fresh)
	require.NoError(t, err, "the control: the question as it stands now is chosen for")
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, rig.older("secrets").State)
}

func TestAFlushThatNeverReturnsIsCutAndNothingIsRemoved(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.service.redactTimeout = 20 * time.Millisecond
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	rig.history.flushHold = true

	rig.run(context.Background(), t, 0)

	assert.Equal(t, []string{"flush"}, rig.history.called(), "a compaction that holds the sink for half an hour does not hold the loop")
	assert.Equal(t, GraphHistoryRemovalTimedOut, rig.older("secrets").Failure, "and the person is told that it took too long")
}

func TestARemovalGivesTheLoopBackAfterItsBudgetSoThatTheHistoryIsTrimmed(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.history.cost = 25 * time.Second
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	steps := make([]removalStep, 5)
	for i := range steps {
		steps[i] = removalStep{result: graphhistory.RedactResult{Removed: 100, More: true}}
	}
	rig.history.push(steps...)
	more := make(chan bool, 1)
	ctx := context.Background()
	go func() { more <- rig.service.maintainDetails(ctx) }()
	for range 2 {
		require.Eventually(t, func() bool { return rig.clock.waiting() == 1 }, 10*time.Second, time.Millisecond, "the loop waits between two steps")
		rig.clock.fire()
	}

	select {
	case again := <-more:
		assert.True(t, again, "the removal says that it has more to do, so that the loop looks again soon")
	case <-time.After(10 * time.Second):
		t.Fatal("the removal did not hand the loop back")
	}

	assert.Len(t, rig.history.requests(), 3, "after a minute of steps: the loop does what else it does at a look, and comes back")
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, rig.older("secrets").State)
}

func TestARemovalThatEndsWhileTheHistoryIsBeingCompactedIsNotSaidToBeGoneFromTheFiles(t *testing.T) {
	rig := newRemovalRigOf(t)
	rig.ask("secrets")
	rig.choose(detailsRemove, "secrets")
	pass, _ := rig.details.nextRemoval(nil)
	rig.history.compactDuring = func() {
		// A step queued behind the compaction finishes the removal, and the clock moves on before the compaction returns.
		rig.clock.advance(time.Minute)
		require.True(t, stepWith(rig.details, pass, 9, true, rig.clock.Now()))
		rig.clock.advance(time.Second)
	}

	require.NoError(t, rig.service.Compact(context.Background()))

	assert.False(t, rig.older("secrets").Compacted, "what that step removed was written after the rewrite began, so its bytes may be in the files")

	rig.history.compactDuring = nil
	require.NoError(t, rig.service.Compact(context.Background()))
	assert.True(t, rig.older("secrets").Compacted, "the control: a compaction that began after the removal ended is what makes it final")
}

func TestAConnectionThatAPersonRemovedIsNoLongerNamedInTheQuestionsItCovered(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	for _, connection := range []string{"east", "west"} {
		record.observe("acme", connection, seenIn("env-1", GraphHistoryDetailsRecorded), detailsAt(0))
	}
	record.observe("acme", "east", seenIn("env-1", GraphHistoryDetailsSensitive), detailsAt(10))
	record.observe("acme", "west", seenIn("env-1", GraphHistoryDetailsSensitive), detailsAt(11))
	require.Len(t, record.olderOf("acme", "east", "secrets").Also, 1, "the control: each connection names the other")

	record.forget("acme", "west", "", detailsAt(30))

	east := record.olderOf("acme", "east", "secrets")
	require.NotNil(t, east, "the question is about the history, and the details are still in it")
	assert.Empty(t, east.Also, "but it does not name a connection that is gone")
	assert.Empty(t, record.listingOf("acme", "west").Types, "and the connection that is gone is told of nothing")
	_, kept := detailsEntryOf(record, "acme", "west", "secrets")
	assert.False(t, kept, "nor does the record keep how it recorded")

	record.observe("acme", "north", seenIn("env-1", GraphHistoryDetailsSensitive), detailsAt(20))
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, record.olderOf("acme", "north", "secrets").State, "a connection that comes to the history later is told of the question that stands")
}

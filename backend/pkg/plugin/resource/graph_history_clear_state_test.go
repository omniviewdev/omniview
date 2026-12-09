package resource

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// The host's record of a clearing: what a choice does, which connections it is for, what a restart keeps of it, and what it takes out of
// the record of older details. Invented names (Acme, secrets, east).

func coversOf(names ...string) []detailsCover {
	covers := make([]detailsCover, 0, len(names))
	for _, name := range names {
		plugin, connection, _ := strings.Cut(name, "/")
		covers = append(covers, detailsCover{Plugin: plugin, Connection: connection})
	}
	return covers
}

// recordsInto makes a connection record the types into a history, as the ingest tells the record when the connection plans them.
func recordsInto(record *GraphHistoryDetailsRecord, plugin, connection string, environment graphhistory.Environment, mode GraphHistoryDetails, types ...string) {
	seen := make([]detailsSeen, 0, len(types))
	for _, typ := range types {
		seen = append(seen, detailsSeen{typ: typ, name: typ, environment: environment, mode: mode})
	}
	record.observe(plugin, connection, seen, detailsAt(-60))
}

func clearOfConnection(record *GraphHistoryDetailsRecord, plugin, connection string) GraphHistoryConnectionClear {
	return record.clearOf(plugin, connection)
}

// historiesKnown is the histories the record says a connection recorded into.
func historiesKnown(record *GraphHistoryDetailsRecord, plugin, connection string) []graphhistory.Environment {
	record.mu.Lock()
	defer record.mu.Unlock()
	return record.historiesOfLocked(detailsCover{Plugin: plugin, Connection: connection})
}

func clearStateOf(record *GraphHistoryDetailsRecord, environment graphhistory.Environment) (detailsClear, bool) {
	record.mu.Lock()
	defer record.mu.Unlock()
	held := record.clears[environment]
	if held == nil {
		return detailsClear{}, false
	}
	return *held, true
}

// stepClear takes what one step of a clearing did, as the history answers it: the first step names the instant the clearing clears before.
func stepClear(record *GraphHistoryDetailsRecord, pass clearPass, removed int, done bool, now time.Time) bool {
	before := pass.before
	if before == "" {
		before = "1700000000000000"
	}
	return record.clearStepped(pass, graphhistory.ClearResult{Removed: removed, More: !done, Before: before}, now) == steppedKept
}

func TestAClearingIsRecordedBeforeAnythingIsDeletedAndNamesTheHistoryOfTheConnection(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets", "pods")

	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))

	assert.True(t, record.clearingIn("env-1"), "the history is closed from the moment the choice is written")
	held, found := clearStateOf(record, "env-1")
	require.True(t, found)
	assert.Equal(t, GraphHistoryClearing, held.State)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(0)), held.Decided)
	assert.Empty(t, held.Before, "the instant it clears before is the history's, named at the first step")
	assert.Zero(t, held.Removed)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(0)), record.clearedIn([]graphhistory.Environment{"env-1"}))
	assert.Empty(t, record.clearedIn([]graphhistory.Environment{"env-2"}), "another history is not told that it was cleared")
	assert.False(t, record.clearingIn("env-2"))
	pass, pending := record.nextClear(nil)
	require.True(t, pending)
	assert.Equal(t, clearPass{environment: "env-1", before: ""}, pass)
}

func TestAChoiceToClearIsRefusedForAConnectionWhoseHistoryTheHostDoesNotKnow(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")

	for name, test := range map[string]struct{ plugin, connection string }{
		"a connection that has recorded nothing": {plugin: "acme", connection: "west"},
		"a plugin that has recorded nothing":     {plugin: "other", connection: "east"},
	} {
		require.ErrorIs(t, record.claimClear(test.plugin, test.connection, nil, detailsAt(0)), errClearNothing, name)
	}

	assert.False(t, record.clearingIn("env-1"), "none of them chose anything")
	_, found := clearStateOf(record, "env-1")
	assert.False(t, found)
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)), "the control: a connection that recorded into a history may clear it")

	var inert *GraphHistoryDetailsRecord
	require.ErrorIs(t, inert.claimClear("acme", "east", nil, detailsAt(0)), errClearNothing, "a host built without a history has none to clear")
}

func TestAClearingIsForEveryConnectionThatHasTheHistoryWhetherItRecordsOrNotAndTheChoiceNamesThemAll(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "west", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "other", "north", "env-1", GraphHistoryDetailsRecorded, "nodes")
	recordsInto(record, "acme", "south", "env-2", GraphHistoryDetailsRecorded, "secrets")
	// The recording of idle was turned off: the host keeps that it recorded into the history, and clears it with the others.
	recordsInto(record, "acme", "idle", "env-1", GraphHistoryDetailsRecorded, "secrets")
	record.prune(func(_, connection string) bool { return connection != "idle" })

	listed := record.clearListing()
	require.Len(t, listed, 5, "a connection whose recording is off is listed, with the history it recorded into")
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "idle"}, {PluginID: "acme", Connection: "west"}, {PluginID: "other", Connection: "north"}},
		clearListed(listed, "acme", "east").Also, "east is told of the three others that have its history, once each, the one whose recording is off among them")
	assert.True(t, clearListed(listed, "acme", "idle").Clearable)
	assert.Equal(t, []GraphHistoryCoveredConnection{}, clearListed(listed, "acme", "south").Also, "south shares with nobody, and its list is empty and not null")

	for name, shown := range map[string][]detailsCover{
		"none of them":       nil,
		"one of them":        coversOf("acme/west"),
		"another connection": coversOf("acme/idle", "acme/west", "other/north", "acme/south"),
		"the one whose recording is off left out": coversOf("acme/west", "other/north"),
		"the connection itself":                   coversOf("acme/east", "acme/idle", "acme/west", "other/north"),
		"more than are sharing":                   coversOf("acme/idle", "acme/west", "other/north", "acme/zebra"),
	} {
		require.ErrorIs(t, record.claimClear("acme", "east", shown, detailsAt(0)), errClearChanged, name+": nothing is deleted of a connection the person was not told of")
		assert.False(t, record.clearingIn("env-1"), name)
	}

	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/idle", "acme/west", "other/north"), detailsAt(0)), "the control: the three that have it, and no other")

	listed = record.clearListing()
	for _, name := range []string{"acme/east", "acme/idle", "acme/west", "other/north"} {
		plugin, connection, _ := strings.Cut(name, "/")
		assert.Equal(t, GraphHistoryClearing, clearListed(listed, plugin, connection).State, name+": the history is the one thing cleared, so every connection that has it says so")
	}
	assert.Equal(t, GraphHistoryClearIdle, clearListed(listed, "acme", "south").State, "and the connection of another history does not")
	assert.False(t, record.clearingIn("env-2"))
}

// clearListed is the entry of a connection in a listing.
func clearListed(listed []GraphHistoryConnectionClear, plugin, connection string) GraphHistoryConnectionClear {
	for _, one := range listed {
		if one.PluginID == plugin && one.Connection == connection {
			return one
		}
	}
	return GraphHistoryConnectionClear{PluginID: plugin, Connection: connection, State: "", Also: nil, Removed: -1, Finished: "", Failure: "", Compacted: false}
}

func TestAConnectionWhoseTypesAreInTwoHistoriesClearsBothOrNone(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	record.observe("acme", "east", []detailsSeen{
		{typ: "secrets", name: "secrets", environment: "env-1", mode: GraphHistoryDetailsRecorded},
		{typ: "nodes", name: "nodes", environment: "env-2", mode: GraphHistoryDetailsRecorded},
	}, detailsAt(-30))
	recordsInto(record, "acme", "west", "env-2", GraphHistoryDetailsRecorded, "nodes")

	require.ErrorIs(t, record.claimClear("acme", "east", nil, detailsAt(0)), errClearChanged, "west records one of the two, and the choice did not name it")
	assert.False(t, record.clearingIn("env-1") || record.clearingIn("env-2"))

	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/west"), detailsAt(0)))

	assert.True(t, record.clearingIn("env-1"))
	assert.True(t, record.clearingIn("env-2"))
	pass, _ := record.nextClear(nil)
	assert.Equal(t, graphhistory.Environment("env-1"), pass.environment, "in a fixed order")
	next, found := record.nextClear(map[graphhistory.Environment]bool{"env-1": true})
	require.True(t, found)
	assert.Equal(t, graphhistory.Environment("env-2"), next.environment)
	assert.Equal(t, 2, clearsOnDisk(t, root))
}

// clearsOnDisk is how many clearings the file of the record holds.
func clearsOnDisk(t *testing.T, root *appstate.ScopedRoot) int {
	t.Helper()
	raw, err := root.ReadFile(graphHistoryDetailsFile)
	require.NoError(t, err)
	var document detailsDocument
	require.NoError(t, json.Unmarshal(raw, &document))
	return len(document.Clears)
}

func TestAChoiceToClearTakesTheOlderDetailsOfTheHistoryOutOfTheRecordInTheSameWrite(t *testing.T) {
	record, root := newDetails(t)
	for _, environment := range []graphhistory.Environment{"env-1", "env-2"} {
		connection := "east-" + string(environment)
		recordsInto(record, "acme", connection, environment, GraphHistoryDetailsRecorded, "secrets", "tokens", "keys", "meta")
		record.observe("acme", connection, []detailsSeen{
			{typ: "secrets", name: "secrets", environment: environment, mode: GraphHistoryDetailsSensitive},
			{typ: "tokens", name: "tokens", environment: environment, mode: GraphHistoryDetailsSensitive},
			{typ: "keys", name: "keys", environment: environment, mode: GraphHistoryDetailsSensitive},
			{typ: "meta", name: "meta", environment: environment, mode: GraphHistoryDetailsRecorded},
		}, detailsAt(-30))
		require.NoError(t, decideAs(record, "acme", connection, []string{"secrets"}, detailsRemove, detailsAt(-20)), "a removal is under way for one type of each history")
	}
	require.NoError(t, decideAs(record, "acme", "east-env-1", []string{"tokens"}, detailsKeep, detailsAt(-19)), "and the person kept another")
	record.observe("acme", "east-env-1", []detailsSeen{
		{typ: "secrets", name: "secrets", environment: "env-1", mode: GraphHistoryDetailsSensitive},
		{typ: "tokens", name: "tokens", environment: "env-1", mode: GraphHistoryDetailsSensitive},
		{typ: "keys", name: "keys", environment: "env-1", mode: GraphHistoryDetailsSensitive},
		{typ: "meta", name: "meta", environment: "env-1", mode: GraphHistoryDetailsSensitive},
	}, detailsAt(-10))
	require.NotNil(t, record.olderOf("acme", "east-env-1", "keys"), "keys still awaits a choice")
	require.NotNil(t, record.olderOf("acme", "east-env-2", "keys"))

	require.NoError(t, record.claimClear("acme", "east-env-1", nil, detailsAt(0)))

	pass, removing := record.nextRemoval(nil)
	require.True(t, removing, "the removal of the other history is not touched")
	assert.Equal(t, graphhistory.Environment("env-2"), pass.key.environment)
	record.mu.Lock()
	others := 0
	for population, question := range record.questions {
		if population.environment != "env-1" {
			others++
			continue
		}
		assert.True(t, question.Older == nil && question.Next == nil && len(question.Past) == 0 && question.Probe == "" && len(question.Covers) == 0, "nothing of what was asked or chosen about the cleared history is left, but the marker that the host met the type sensitive: %v", population)
	}
	left := len(record.questions)
	record.mu.Unlock()
	assert.Equal(t, 3, others, "the questions of the other history stay: the three types the plugin declared sensitive")
	assert.Equal(t, 7, left, "and so does a marker for each of the four types of the history that was cleared")
	for _, typ := range []string{"secrets", "tokens", "keys", "meta"} {
		assert.Nil(t, record.olderOf("acme", "east-env-1", typ), typ+": what the person chose about older details of a history that holds none now is gone")
	}
	assert.NotNil(t, record.olderOf("acme", "east-env-2", "secrets"))
	assert.NotNil(t, record.olderOf("acme", "east-env-2", "keys"))

	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	assert.Nil(t, reopened.olderOf("acme", "east-env-1", "secrets"), "and the file says it: a restart does not bring them back")
	assert.True(t, reopened.clearingIn("env-1"))
	assert.NotNil(t, reopened.olderOf("acme", "east-env-2", "secrets"))
}

func TestAClearingKeepsWhatTheRecordKnowsOfTheTypesItMetSensitiveSoThatALaterConnectionIsNotAskedAboutDetailsNobodyHad(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsSensitive, "secrets")
	// Recording is turned off: what the record says of how the connection records goes, and the marker of the type stays.
	record.prune(func(string, string) bool { return false })
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	require.True(t, stepClear(record, clearPass{environment: "env-1"}, 5, true, detailsAt(1)))

	recordsInto(record, "acme", "late", "env-1", GraphHistoryDetailsSensitive, "secrets")

	assert.Empty(t, record.probes(), "the host met the type sensitive before: the history holds nothing recorded before that, so it is not asked what it holds")
	assert.Nil(t, record.olderOf("acme", "late", "secrets"), "and nobody is asked about older details the history never had")
}

func TestARemovalOfOlderDetailsIsNotTakenWhileTheHistoryIsBeingClearedAndNothingIsAskedAboutItsTypes(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(-30))
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))

	// The plugin declares a type sensitive while the history is being cleared, and a person chooses to remove what it recorded before.
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "tokens")
	record.observe("acme", "east", []detailsSeen{{typ: "tokens", name: "tokens", environment: "env-1", mode: GraphHistoryDetailsSensitive}}, detailsAt(5))
	require.NoError(t, decideAs(record, "acme", "east", []string{"tokens"}, detailsRemove, detailsAt(6)))
	record.observe("acme", "east", []detailsSeen{{typ: "keys", name: "keys", environment: "env-1", mode: GraphHistoryDetailsSensitive}}, detailsAt(7))

	_, removing := record.nextRemoval(nil)
	assert.False(t, removing, "the clearing deletes what the removal would, and the history is closed")
	assert.Empty(t, record.probes(), "and the history is not asked what it holds of a type")

	require.True(t, stepClear(record, clearPass{environment: "env-1"}, 10, true, detailsAt(10)))

	assert.Nil(t, record.olderOf("acme", "east", "tokens"), "a question about details that were deleted is not asked when the clearing ends")
	_, removing = record.nextRemoval(nil)
	assert.False(t, removing)
	record.observe("acme", "east", []detailsSeen{{typ: "tokens", name: "tokens", environment: "env-1", mode: GraphHistoryDetailsRecorded}}, detailsAt(20))
	record.observe("acme", "east", []detailsSeen{{typ: "tokens", name: "tokens", environment: "env-1", mode: GraphHistoryDetailsSensitive}}, detailsAt(30))
	require.NotNil(t, record.olderOf("acme", "east", "tokens"), "the control: a type that is recorded and then declared sensitive after the clearing asks the person as it always did")
}

func TestAChoiceToClearThatCannotBeWrittenChangesNothing(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(-30))
	require.NoError(t, decideAs(record, "acme", "east", []string{"secrets"}, detailsRemove, detailsAt(-20)))
	// A directory where the file goes: the record cannot be written over it.
	require.NoError(t, root.Remove(graphHistoryDetailsFile))
	require.NoError(t, root.MkdirAll(filepath.Join(graphHistoryDetailsFile, "held"), 0o700))

	require.Error(t, record.claimClear("acme", "east", nil, detailsAt(0)))

	assert.False(t, record.clearingIn("env-1"), "a person who was told that the choice was not saved has not chosen")
	require.NotNil(t, record.olderOf("acme", "east", "secrets"), "and the removal that was under way still is")
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, record.olderOf("acme", "east", "secrets").State)
	_, found := clearStateOf(record, "env-1")
	assert.False(t, found)

	require.NoError(t, root.RemoveAll(graphHistoryDetailsFile))
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(1)), "the control: it is made when it can be written")
	assert.True(t, record.clearingIn("env-1"))
}

func TestAHistoryThatIsBeingClearedIsClearedOnceWhateverHowOftenThePersonChoosesAndAnEndedOneAgainWhenTheyChooseAgain(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 500, false, detailsAt(1)))

	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(2)))

	held, _ := clearStateOf(record, "env-1")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(0)), held.Decided, "the second choice changes nothing: it is one clearing")
	assert.Equal(t, 500, held.Removed)
	assert.Equal(t, graphhistory.Instant("1700000000000000"), held.Before)

	pass, _ = record.nextClear(nil)
	require.True(t, stepClear(record, pass, 20, true, detailsAt(3)))
	ended, _ := clearStateOf(record, "env-1")
	require.Equal(t, GraphHistoryCleared, ended.State)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(3)), ended.Finished)
	assert.False(t, record.clearingIn("env-1"), "the history is open again")

	// The connection lists its resources again when the clearing ends, which is what records it into the history again.
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(4)))

	again, _ := clearStateOf(record, "env-1")
	assert.Equal(t, GraphHistoryClearing, again.State)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(4)), again.Decided, "a choice after one that ended is another clearing")
	assert.Zero(t, again.Removed)
	assert.Empty(t, again.Before, "which names its own instant")
	assert.Empty(t, again.Finished)
	assert.True(t, record.clearingIn("env-1"))
	assert.False(t, stepClear(record, clearPass{environment: "env-1", before: "1700000000000000"}, 1, true, detailsAt(5)), "a step of the pass that ended is not a step of this one")
	assert.True(t, record.clearingIn("env-1"))
}

func TestTheFirstStepOfAClearingFixesTheInstantOnceAndEveryStepAddsToTheCount(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	pass, _ := record.nextClear(nil)
	record.clearFailed(pass, GraphHistoryRemovalLimit)
	held, _ := clearStateOf(record, "env-1")
	assert.Equal(t, GraphHistoryRemovalLimit, held.Failure)

	require.Equal(t, steppedKept, record.clearStepped(pass, graphhistory.ClearResult{Removed: 1000, More: true, Before: "1700000000000001"}, detailsAt(1)))

	held, _ = clearStateOf(record, "env-1")
	assert.Equal(t, graphhistory.Instant("1700000000000001"), held.Before)
	assert.Equal(t, 1000, held.Removed)
	assert.Empty(t, held.Failure, "a step that worked says the clearing is not failing")
	next, _ := record.nextClear(nil)
	assert.Equal(t, clearPass{environment: "env-1", before: "1700000000000001"}, next, "the next step carries the instant the history named")

	require.Equal(t, steppedKept, record.clearStepped(next, graphhistory.ClearResult{Removed: 0, More: true, Before: "1700000000000002"}, detailsAt(2)))
	require.Equal(t, steppedKept, record.clearStepped(next, graphhistory.ClearResult{Removed: 40, More: false, Before: "1700000000000001"}, detailsAt(3)))

	held, _ = clearStateOf(record, "env-1")
	assert.Equal(t, graphhistory.Instant("1700000000000001"), held.Before, "the instant is fixed once: a later answer does not move it")
	assert.Equal(t, 1040, held.Removed)
	assert.Equal(t, GraphHistoryCleared, held.State)
	assert.Equal(t, steppedGone, record.clearStepped(next, graphhistory.ClearResult{Removed: 5, More: false, Before: "1700000000000001"}, detailsAt(4)), "a clearing that ended takes no step")
	record.clearFailed(next, GraphHistoryRemovalFailed)
	held, _ = clearStateOf(record, "env-1")
	assert.Empty(t, held.Failure, "and no failure")
	assert.Equal(t, 1040, held.Removed)
}

func TestWhatTheRecordSaysOfAClearingForEachConnectionItIsAbout(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "west", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "north", "env-2", GraphHistoryDetailsRecorded, "secrets")

	idle := clearOfConnection(record, "acme", "east")
	assert.Equal(t, GraphHistoryClearIdle, idle.State)
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "west"}}, idle.Also)

	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/west"), detailsAt(0)))
	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 700, false, detailsAt(1)))
	record.clearFailed(clearPass{environment: "env-1", before: "1700000000000000"}, GraphHistoryRemovalTimedOut)

	for _, name := range []string{"east", "west"} {
		clearing := clearOfConnection(record, "acme", name)
		assert.Equal(t, GraphHistoryClearing, clearing.State, name)
		assert.Equal(t, 700, clearing.Removed, name)
		assert.Equal(t, GraphHistoryRemovalTimedOut, clearing.Failure, name)
		assert.Empty(t, clearing.Finished, name)
		assert.False(t, clearing.Compacted, name)
	}
	assert.Equal(t, GraphHistoryClearIdle, clearOfConnection(record, "acme", "north").State, "a connection of another history is not told of it")

	require.True(t, stepClear(record, clearPass{environment: "env-1", before: "1700000000000000"}, 3, true, detailsAt(2)))
	cleared := clearOfConnection(record, "acme", "east")
	assert.Equal(t, GraphHistoryCleared, cleared.State)
	assert.Equal(t, 703, cleared.Removed)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(2)), cleared.Finished)
	assert.Empty(t, cleared.Failure)
	assert.False(t, cleared.Compacted, "the bytes of what was deleted may still be in the files")

	record.compacted(detailsAt(1))
	assert.False(t, clearOfConnection(record, "acme", "east").Compacted, "a compaction that began before the clearing ended did not rewrite what it deleted away")
	record.compacted(detailsAt(3))
	assert.True(t, clearOfConnection(record, "acme", "east").Compacted, "one that began after it did")
	assert.Equal(t, GraphHistoryClearIdle, clearOfConnection(record, "acme", "nobody").State, "a connection that is unknown is idle, with no one it shares with")
	assert.Equal(t, []GraphHistoryCoveredConnection{}, clearOfConnection(record, "acme", "nobody").Also)
	assert.False(t, clearOfConnection(record, "acme", "nobody").Clearable)

	var inert *GraphHistoryDetailsRecord
	assert.Equal(t, []GraphHistoryConnectionClear{}, inert.clearListing(), "a window of a host without a history is sent an empty list, never null")
	assert.False(t, inert.clearingIn("env-1"))
	_, pending := inert.nextClear(nil)
	assert.False(t, pending)
}

func TestAClearingSurvivesARestartWithTheInstantTheHistoryNamedForIt(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 1000, false, detailsAt(1)))
	record.clearFailed(clearPass{environment: "env-1", before: "1700000000000000"}, GraphHistoryRemovalLimit)

	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())

	assert.True(t, reopened.clearingIn("env-1"), "the history is closed from the first moment of the new run: nothing records into it before the clearing goes on")
	next, pending := reopened.nextClear(nil)
	require.True(t, pending)
	assert.Equal(t, clearPass{environment: "env-1", before: "1700000000000000"}, next, "and goes on with the instant it kept")
	held, _ := clearStateOf(reopened, "env-1")
	assert.Equal(t, 1000, held.Removed)
	assert.Equal(t, GraphHistoryRemovalLimit, held.Failure)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(0)), reopened.clearedIn([]graphhistory.Environment{"env-1"}))

	require.Equal(t, steppedKept, reopened.clearStepped(next, graphhistory.ClearResult{Removed: 1, More: false, Before: next.before}, detailsAt(2)))
	again := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	assert.False(t, again.clearingIn("env-1"))
	ended, _ := clearStateOf(again, "env-1")
	assert.Equal(t, GraphHistoryCleared, ended.State, "and so does the end of one")
	assert.Equal(t, 1001, ended.Removed)
}

func TestAFileWhoseClearingsTheHostCouldNotHaveWrittenIsMovedAsideAndTheHostStartsWithoutARecord(t *testing.T) {
	valid := func() detailsClear {
		return detailsClear{Environment: "env-1", State: GraphHistoryClearing, Decided: "1700000000000000", Before: "1700000000000001", Removed: 3, Finished: "", Failure: ""}
	}
	ended := func() detailsClear {
		return detailsClear{Environment: "env-1", State: GraphHistoryCleared, Decided: "1700000000000000", Before: "1700000000000001", Removed: 3, Finished: "1700000000000002", Failure: ""}
	}
	for name, mutate := range map[string]func() []detailsClear{
		"no environment":                  func() []detailsClear { c := valid(); c.Environment = ""; return []detailsClear{c} },
		"an environment with a NUL byte":  func() []detailsClear { c := valid(); c.Environment = "a\x00b"; return []detailsClear{c} },
		"no instant of the choice":        func() []detailsClear { c := valid(); c.Decided = ""; return []detailsClear{c} },
		"an instant that is not one":      func() []detailsClear { c := valid(); c.Before = "soon"; return []detailsClear{c} },
		"a count below zero":              func() []detailsClear { c := valid(); c.Removed = -1; return []detailsClear{c} },
		"a state that is not stored":      func() []detailsClear { c := valid(); c.State = GraphHistoryClearIdle; return []detailsClear{c} },
		"a state that is not one":         func() []detailsClear { c := valid(); c.State = "paused"; return []detailsClear{c} },
		"a failure that is not one":       func() []detailsClear { c := valid(); c.Failure = "sad"; return []detailsClear{c} },
		"a clearing that ended with none": func() []detailsClear { c := ended(); c.Finished = ""; return []detailsClear{c} },
		"a clearing under way that ended": func() []detailsClear { c := valid(); c.Finished = "1700000000000002"; return []detailsClear{c} },
		"one history twice":               func() []detailsClear { return []detailsClear{valid(), ended()} },
		"a cover with no connection": func() []detailsClear {
			c := valid()
			c.Covers = []detailsCover{{Plugin: "acme", Connection: ""}}
			return []detailsClear{c}
		},
		"more covers than the record keeps": func() []detailsClear {
			c := valid()
			for range graphHistoryDetailsCovers + 1 {
				c.Covers = append(c.Covers, detailsCover{Plugin: "acme", Connection: "east"})
			}
			return []detailsClear{c}
		},
	} {
		record, root := newDetails(t)
		recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
		raw, err := root.ReadFile(graphHistoryDetailsFile)
		require.NoError(t, err)
		var document detailsDocument
		require.NoError(t, json.Unmarshal(raw, &document))
		document.Clears = mutate()
		written, err := json.Marshal(document)
		require.NoError(t, err)
		require.NoError(t, root.WriteFile(graphHistoryDetailsFile, written, graphHistoryDetailsMode))

		reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())

		assert.Zero(t, detailsEntryCount(reopened), name+": the record is not read at all, and the host starts without one")
		assert.False(t, reopened.clearingIn("env-1"), name)
		require.Len(t, detailsMovedAside(t, root), 1, name+": the file is moved aside, never copied, under the name the host's other state files are moved aside to")
		assert.NotEmpty(t, reopened.unreadableSince(), name+": and the new record says that the one before it was lost")
	}

	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	require.True(t, stepClear(record, clearPass{environment: "env-1"}, 3, true, detailsAt(1)))
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(2)))
	assert.True(t, NewGraphHistoryDetailsRecord(root, logging.NewNop()).clearingIn("env-1"), "the control: what the host writes is what it reads")
}

func TestTheRecordKeepsOneClearingForEachHistoryWithinItsLimitAndNeverDropsOneThatIsUnderWay(t *testing.T) {
	record, root := newDetails(t)
	record.mu.Lock()
	record.histories[detailsHistory{Plugin: "acme", Connection: "solo", Environment: "env-solo"}] = struct{}{}
	for i := range graphHistoryDetailsClears {
		environment := graphhistory.Environment(fmt.Sprintf("env-%04d", i))
		record.clears[environment] = &detailsClear{
			Environment: environment, State: GraphHistoryCleared, Decided: graphhistory.InstantOf(detailsAt(i)), Before: "", Removed: 0, Finished: graphhistory.InstantOf(detailsAt(i + 1)), Failure: "",
		}
	}
	record.mu.Unlock()
	overflow := graphhistory.Environment("env-solo")
	require.NoError(t, record.claimClear("acme", "solo", nil, detailsAt(5000)), "a choice past the limit is made: what ended and is the oldest is dropped for it")

	assert.True(t, record.clearingIn(overflow))
	record.mu.Lock()
	count := len(record.clears)
	_, oldest := record.clears["env-0000"]
	_, newest := record.clears[graphhistory.Environment(fmt.Sprintf("env-%04d", graphHistoryDetailsClears-1))]
	record.mu.Unlock()
	assert.Equal(t, graphHistoryDetailsClears, count)
	assert.False(t, oldest, "the clearing that ended first is the one that goes")
	assert.True(t, newest)
	assert.Equal(t, graphHistoryDetailsClears, clearsOnDisk(t, root), "what the host writes is what it reads: no file is set aside for being past a limit the host did not keep")
	assert.True(t, NewGraphHistoryDetailsRecord(root, logging.NewNop()).clearingIn(overflow))

	full, _ := newDetails(t)
	full.mu.Lock()
	for i := range graphHistoryDetailsClears {
		environment := graphhistory.Environment(fmt.Sprintf("env-%04d", i))
		full.clears[environment] = &detailsClear{Environment: environment, State: GraphHistoryClearing, Decided: graphhistory.InstantOf(detailsAt(i)), Before: "", Removed: 0, Finished: "", Failure: ""}
	}
	full.histories[detailsHistory{Plugin: "acme", Connection: "last", Environment: "env-last"}] = struct{}{}
	full.publishClearingLocked()
	full.mu.Unlock()
	require.Error(t, full.claimClear("acme", "last", nil, detailsAt(5000)), "every clearing is under way, so there is none to drop and the choice is not written")
	assert.False(t, full.clearingIn("env-last"))
	assert.True(t, full.clearingIn("env-0000"), "and none of those under way is dropped")
}

func TestAClearingOutlivesTheConnectionThatChoseItAndTheRecordForgetsOnlyTheConnection(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "west", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/west"), detailsAt(0)))

	record.forget("acme", "east", "East cluster", detailsAt(1))
	record.forget("acme", "west", "West cluster", detailsAt(1))
	assert.Len(t, record.clearListing(), 2, "the removed connections are listed while the history they recorded is being cleared")

	assert.True(t, record.clearingIn("env-1"), "a connection that a person removed meanwhile changes nothing of the clearing of its history")
	pass, pending := record.nextClear(nil)
	require.True(t, pending)
	require.True(t, stepClear(record, pass, 9, true, detailsAt(1)))
	assert.Empty(t, record.clearListing(), "and no connection is told of it: none has the history any more")
	assert.NotEmpty(t, record.clearedIn([]graphhistory.Environment{"env-1"}), "but the marker that says the history was cleared stays, for a window that read it")
	held, _ := clearStateOf(record, "env-1")
	assert.Equal(t, GraphHistoryCleared, held.State)
}

func TestTheRecordKeepsWhichHistoriesAConnectionRecordedIntoWhateverItsRecordingIsNow(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets", "pods")
	record.observe("acme", "east", []detailsSeen{
		{typ: "secrets", name: "secrets", environment: "env-1", mode: GraphHistoryDetailsRecorded},
		{typ: "nodes", name: "nodes", environment: "env-2", mode: GraphHistoryDetailsRecorded},
	}, detailsAt(-30))
	assert.Equal(t, []graphhistory.Environment{"env-1", "env-2"}, historiesKnown(record, "acme", "east"), "whenever the connection plans types in a history it is known")

	// A type leaves its plan, and then the recording is turned off, which drops what the record says of how the connection records.
	record.observe("acme", "east", []detailsSeen{{typ: "secrets", name: "secrets", environment: "env-1", mode: GraphHistoryDetailsRecorded}}, detailsAt(-20))
	record.prune(func(string, string) bool { return false })
	assert.Zero(t, detailsEntryCount(record), "the entries are gone")
	assert.Equal(t, []graphhistory.Environment{"env-1", "env-2"}, historiesKnown(record, "acme", "east"), "and the histories it recorded into are not: what was recorded is there to delete")
	assert.True(t, clearOfConnection(record, "acme", "east").Clearable)
	assert.Empty(t, historiesKnown(record, "acme", "west"), "another connection is not one of them")
	assert.False(t, clearOfConnection(record, "acme", "west").Clearable)

	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	assert.Equal(t, []graphhistory.Environment{"env-1", "env-2"}, historiesKnown(reopened, "acme", "east"), "a restart keeps them")

	require.NoError(t, reopened.claimClear("acme", "east", nil, detailsAt(0)), "a connection whose recording is off clears what it recorded")
	assert.True(t, reopened.clearingIn("env-1"))
	assert.True(t, reopened.clearingIn("env-2"))

	reopened.forget("acme", "east", "East cluster", detailsAt(2))
	assert.Equal(t, []graphhistory.Environment{"env-1", "env-2"}, historiesKnown(reopened, "acme", "east"), "a connection that is removed keeps the histories it recorded into: they are there to clear")
	removed := clearOfConnection(reopened, "acme", "east")
	assert.True(t, removed.Gone)
	assert.Equal(t, "East cluster", removed.Name)
	assert.True(t, reopened.clearingIn("env-1"), "while what was chosen for its history goes on")
	assert.Equal(t, removed, clearOfConnection(NewGraphHistoryDetailsRecord(root, logging.NewNop()), "acme", "east"), "and a restart does not forget it")
}

func TestAClearingEndsWhatTheRecordKnowsOfTheHistoryAndKeepsWhatItSaysForTheConnectionsItWasFor(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "west", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/west"), detailsAt(0)))
	// A connection comes to the history while it is being cleared: the clearing is of it too when it ends.
	recordsInto(record, "acme", "late", "env-1", GraphHistoryDetailsRecorded, "secrets")

	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 8, true, detailsAt(1)))

	for _, name := range []string{"east", "west", "late"} {
		view := clearOfConnection(record, "acme", name)
		assert.Equal(t, GraphHistoryCleared, view.State, name+": the clearing is said of every connection it was for")
		assert.False(t, view.Clearable, name+": which has nothing recorded of the history to clear now")
		assert.Empty(t, historiesKnown(record, "acme", name), name)
	}
	assert.Empty(t, clearOfConnection(record, "acme", "east").Also, "no connection has a history of it now, whoever the clearing was for: what a window names is what a choice is checked against")

	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")

	again := clearOfConnection(record, "acme", "east")
	assert.True(t, again.Clearable, "a connection that records again has a history to clear")
	assert.Equal(t, GraphHistoryCleared, again.State, "and the window is told of the clearing that ended until another is chosen")
	assert.Equal(t, record.clearListing(), NewGraphHistoryDetailsRecord(root, logging.NewNop()).clearListing(), "what the host says is what it says after a restart")
}

// shownOf is what a window sends as the connections a history is shared with: the ones the listing named.
func shownOf(listed GraphHistoryConnectionClear) []detailsCover {
	shown := make([]detailsCover, 0, len(listed.Also))
	for _, other := range listed.Also {
		shown = append(shown, detailsCover{Plugin: other.PluginID, Connection: other.Connection})
	}
	return shown
}

func TestAHistoryThatWasClearedIsClearedAgainWhateverTheOtherConnectionsOfItDoMeanwhile(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "west", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/west"), detailsAt(0)))
	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 8, true, detailsAt(1)))

	// The other connection is off or is not connected when the clearing ends, so that only east records into the history again.
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	listed := clearListed(record.clearListing(), "acme", "east")

	require.True(t, listed.Clearable)
	assert.Empty(t, listed.Also, "the connection that does not record it is not one it is shared with")
	require.NoError(t, record.claimClear("acme", "east", shownOf(listed), detailsAt(2)), "what the window names is what the host accepts, so the history is cleared again")
	assert.True(t, record.clearingIn("env-1"))

	// The cluster behind the connection changed: it records into another history, which no other connection has.
	pass, _ = record.nextClear(nil)
	require.True(t, stepClear(record, pass, 3, true, detailsAt(3)))
	recordsInto(record, "acme", "east", "env-2", GraphHistoryDetailsRecorded, "secrets")
	listed = clearListed(record.clearListing(), "acme", "east")
	require.True(t, listed.Clearable)
	assert.Empty(t, listed.Also)
	require.NoError(t, record.claimClear("acme", "east", shownOf(listed), detailsAt(4)))
	assert.True(t, record.clearingIn("env-2"))
}

func TestWhatAListingNamesIsWhatAChoiceIsCheckedAgainstWhoeverHasTheHistoryNow(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "north", "env-1", GraphHistoryDetailsRecorded, "secrets")
	listed := clearListed(record.clearListing(), "acme", "east")
	require.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "north"}}, listed.Also)

	require.ErrorIs(t, record.claimClear("acme", "east", nil, detailsAt(0)), errClearChanged, "a window that named nobody was not told of north")
	assert.False(t, record.clearingIn("env-1"))
	require.NoError(t, record.claimClear("acme", "east", shownOf(listed), detailsAt(1)))
	assert.True(t, record.clearingIn("env-1"))
}

func TestAChoiceThatComesWhileAHistoryOfTheConnectionIsBeingClearedClaimsNothingAndNeverAHistoryNoDialogNamed(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 40, false, detailsAt(1)))
	record.clearFailed(clearPass{environment: "env-1", before: "1700000000000000"}, GraphHistoryRemovalTimedOut)
	// The cluster behind the connection was recreated: it records into another history now, which no dialog named.
	recordsInto(record, "acme", "east", "env-2", GraphHistoryDetailsRecorded, "secrets")
	listed := clearListed(record.clearListing(), "acme", "east")

	require.NoError(t, record.claimClear("acme", "east", shownOf(listed), detailsAt(2)), "a second choice is no error: it is one clearing")

	assert.False(t, record.clearingIn("env-2"), "but it claims nothing of the history the connection came to since")
	_, found := clearStateOf(record, "env-2")
	assert.False(t, found)
	held, _ := clearStateOf(record, "env-1")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(0)), held.Decided, "and the clearing under way is as it was")
	assert.Equal(t, 40, held.Removed)
	assert.Equal(t, GraphHistoryRemovalTimedOut, held.Failure)
}

func TestAFileWhoseHistoriesTheHostCouldNotHaveWrittenIsMovedAsideAndTheHostStartsWithoutARecord(t *testing.T) {
	valid := detailsHistory{Plugin: "acme", Connection: "east", Environment: "env-1"}
	tooMany := make([]detailsHistory, 0, graphHistoryDetailsHistories+1)
	for i := range graphHistoryDetailsHistories + 1 {
		tooMany = append(tooMany, detailsHistory{Plugin: "acme", Connection: fmt.Sprintf("c%d", i), Environment: "env-1"})
	}
	for name, histories := range map[string][]detailsHistory{
		"no plugin":                      {{Plugin: "", Connection: "east", Environment: "env-1"}},
		"no connection":                  {{Plugin: "acme", Connection: "", Environment: "env-1"}},
		"no environment":                 {{Plugin: "acme", Connection: "east", Environment: ""}},
		"an environment with a NUL byte": {{Plugin: "acme", Connection: "east", Environment: "a\x00b"}},
		"one pair twice":                 {valid, valid},
		"more than the record keeps":     tooMany,
	} {
		record, root := newDetails(t)
		recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
		raw, err := root.ReadFile(graphHistoryDetailsFile)
		require.NoError(t, err)
		var document detailsDocument
		require.NoError(t, json.Unmarshal(raw, &document))
		document.Histories = histories
		written, err := json.Marshal(document)
		require.NoError(t, err)
		require.NoError(t, root.WriteFile(graphHistoryDetailsFile, written, graphHistoryDetailsMode))

		reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())

		assert.Zero(t, detailsEntryCount(reopened), name+": the record is not read at all, and the host starts without one")
		assert.Empty(t, historiesKnown(reopened, "acme", "east"), name)
		require.Len(t, detailsMovedAside(t, root), 1, name+": the file is moved aside, never copied")
	}
}

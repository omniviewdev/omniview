package resource

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// A connection that a person removed without clearing its history is listed as removed, under the name it had, so that the history can be cleared from
// its own row, and is forgotten when its history is cleared and no other connection has it.

func isListed(listed []GraphHistoryConnectionClear, plugin, connection string) bool {
	for _, one := range listed {
		if one.PluginID == plugin && one.Connection == connection {
			return true
		}
	}
	return false
}

func TestAConnectionThatAPersonRemovedKeepsItsHistoryAndIsListedAsRemovedUnderTheNameItHad(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")

	record.forget("acme", "east", "East cluster", detailsAt(1))

	listed := clearOfConnection(record, "acme", "east")
	assert.True(t, listed.Gone)
	assert.Equal(t, "East cluster", listed.Name)
	assert.True(t, listed.Clearable, "what it recorded is there to delete")
	assert.Equal(t, 1, listed.Histories)
	assert.Equal(t, GraphHistoryClearIdle, listed.State)
	assert.Equal(t, listed, clearOfConnection(NewGraphHistoryDetailsRecord(root, logging.NewNop()), "acme", "east"), "and a restart keeps it")
	_, kept := detailsEntryOf(record, "acme", "east", "secrets")
	assert.False(t, kept, "but not how it recorded: that is the connection's, and it is gone")
	assert.False(t, clearOfConnection(record, "acme", "west").Gone, "a connection that was not removed is not one")
}

func TestAConnectionThatRecordedNothingIsNotKeptWhenItIsRemoved(t *testing.T) {
	record, _ := newDetails(t)

	record.forget("acme", "east", "East cluster", detailsAt(1))

	assert.Empty(t, record.clearListing(), "there is no history of it to clear: it is forgotten, as the host forgot every removed connection before it kept any")
}

func TestAPersonClearsTheHistoryOfAConnectionThatWasRemovedFromItsRowAndTheRowGoesWhenTheHistoryIsCleared(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "east", "East cluster", detailsAt(1))

	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(2)), "the choice is made from the row of the removed connection")
	during := clearOfConnection(record, "acme", "east")
	assert.Equal(t, GraphHistoryClearing, during.State, "a window says what is being done to the history of the removed connection while it goes on")
	assert.True(t, during.Gone)
	assert.Equal(t, "East cluster", during.Name)

	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 9, true, detailsAt(3)))

	assert.Empty(t, record.clearListing(), "its history is cleared and no other connection has it: it is listed no more")
	held, found := clearStateOf(record, "env-1")
	require.True(t, found)
	assert.Equal(t, GraphHistoryCleared, held.State)
	assert.Empty(t, held.Covers, "and no clearing is said of a connection that is gone")
	assert.NotEmpty(t, record.clearedIn([]graphhistory.Environment{"env-1"}), "while the marker that says the history was cleared stays, for a window that read it")
	assert.Equal(t, record.clearListing(), NewGraphHistoryDetailsRecord(root, logging.NewNop()).clearListing(), "and a restart says the same")
	record.mu.Lock()
	assert.Empty(t, record.removed, "nothing of it is kept")
	record.mu.Unlock()
}

func TestARemovedConnectionIsNamedByTheConnectionsThatShareItsHistoryAndTheirChoiceMustNameIt(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "west", "env-1", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "east", "East cluster", detailsAt(1))

	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "east"}}, clearOfConnection(record, "acme", "west").Also, "the history is the removed connection's too")
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "west"}}, clearOfConnection(record, "acme", "east").Also, "and the removed connection names the one that shares it")
	require.ErrorIs(t, record.claimClear("acme", "west", nil, detailsAt(2)), errClearChanged, "a choice that does not name the removed connection is refused, as it is for any other")

	require.NoError(t, record.claimClear("acme", "west", coversOf("acme/east"), detailsAt(2)))
	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 5, true, detailsAt(3)))

	listed := record.clearListing()
	assert.False(t, isListed(listed, "acme", "east"), "the removed connection has nothing of the history left, and goes")
	require.True(t, isListed(listed, "acme", "west"))
	assert.Equal(t, GraphHistoryCleared, clearListed(listed, "acme", "west").State, "the connection that is there is told that the history was cleared")
}

func TestARemovedConnectionThatHasAnotherHistoryKeepsItAfterOneIsCleared(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "east", "env-2", GraphHistoryDetailsRecorded, "nodes")
	recordsInto(record, "acme", "west", "env-1", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "east", "East cluster", detailsAt(1))
	require.NoError(t, record.claimClear("acme", "west", coversOf("acme/east"), detailsAt(2)))
	pass, _ := record.nextClear(nil)
	require.Equal(t, graphhistory.Environment("env-1"), pass.environment)

	require.True(t, stepClear(record, pass, 5, true, detailsAt(3)))

	east := clearOfConnection(record, "acme", "east")
	assert.True(t, east.Gone, "it is still removed, and its other history is there to clear")
	assert.Equal(t, 1, east.Histories)
	assert.True(t, east.Clearable)
}

func TestAConnectionThatWasRemovedAndRecordsAgainTakesItsEntryBackAndIsRemovedNoMore(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "east", "East cluster", detailsAt(1))
	require.True(t, clearOfConnection(record, "acme", "east").Gone)

	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")

	back := clearOfConnection(record, "acme", "east")
	assert.False(t, back.Gone)
	assert.Empty(t, back.Name)
	assert.True(t, back.Clearable)
	assert.Equal(t, 1, back.Histories, "it has the history it recorded before, and not another")
	assert.Equal(t, back, clearOfConnection(NewGraphHistoryDetailsRecord(root, logging.NewNop()), "acme", "east"), "and a restart keeps that")
}

func TestAConnectionThatIsRemovedAgainBeforeItRecordedAnythingKeepsTheNameAndTheTimeOfItsFirstRemoval(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-prod", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "east", "Prod", detailsAt(1))

	// The connection comes back, pointing at another system, and is removed again under the name its plugin gives it now: it recorded nothing in between.
	record.forget("acme", "east", "Staging", detailsAt(500))

	removed := clearOfConnection(record, "acme", "east")
	assert.Equal(t, "Prod", removed.Name, "the history it left is the one of Prod, and the row says so")
	record.mu.Lock()
	assert.Equal(t, graphhistory.InstantOf(detailsAt(1)), record.removed[detailsCover{Plugin: "acme", Connection: "east"}].At, "and it was removed when it was first removed")
	record.mu.Unlock()
	assert.Equal(t, removed, clearOfConnection(NewGraphHistoryDetailsRecord(root, logging.NewNop()), "acme", "east"), "and a restart keeps both")

	recordsInto(record, "acme", "east", "env-staging", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "east", "Staging", detailsAt(900))
	assert.Equal(t, "Staging", clearOfConnection(record, "acme", "east").Name, "the control: one that recorded again took its entry back, and is removed anew, with what it is called then")
}

func TestTheRecordKeepsAtMostSomeRemovedConnectionsAndForgetsTheOneRemovedLongestAgoWithWhatItKept(t *testing.T) {
	record, root := newDetails(t)
	for i := range graphHistoryDetailsRemoved + 1 {
		connection := fmt.Sprintf("c%04d", i)
		recordsInto(record, "acme", connection, graphhistory.Environment(fmt.Sprintf("env-%04d", i)), GraphHistoryDetailsRecorded, "secrets")
		record.forget("acme", connection, strings.ToUpper(connection), detailsAt(i))
	}

	listed := record.clearListing()
	assert.Len(t, listed, graphHistoryDetailsRemoved, "no more than the limit")
	assert.False(t, isListed(listed, "acme", "c0000"), "the one removed longest ago is forgotten")
	assert.Empty(t, historiesKnown(record, "acme", "c0000"), "with the history it kept")
	require.True(t, isListed(listed, "acme", fmt.Sprintf("c%04d", graphHistoryDetailsRemoved)), "and the last is kept")
	assert.Equal(t, listed, NewGraphHistoryDetailsRecord(root, logging.NewNop()).clearListing(), "a restart keeps the same")
}

func TestTheRecordSaysInTheLogThatItForgotARemovedConnectionToKeepToItsLimitAndNotWhatItWasCalled(t *testing.T) {
	backend := newRecordingBackend()
	record := NewGraphHistoryDetailsRecord(nil, logging.New(logging.Config{Name: "omniview", Backend: backend, Level: logging.NewLevelController(logging.LevelDebug)}))
	for i := range graphHistoryDetailsRemoved {
		connection := fmt.Sprintf("c%04d", i)
		recordsInto(record, "acme", connection, graphhistory.Environment(fmt.Sprintf("env-%04d", i)), GraphHistoryDetailsRecorded, "secrets")
		record.forget("acme", connection, strings.ToUpper(connection), detailsAt(i))
	}
	require.Zero(t, backend.logs.FilterLevelExact(zapcore.WarnLevel).Len(), "nothing is forgotten while the record is within its limit")

	recordsInto(record, "acme", "last", "env-last", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "last", "LAST", detailsAt(graphHistoryDetailsRemoved))

	warnings := backend.logs.FilterLevelExact(zapcore.WarnLevel)
	require.Equal(t, 1, warnings.Len(), "one line says that the oldest removed connection was forgotten")
	fields := warnings.All()[0].ContextMap()
	assert.Equal(t, "acme", fields["pluginID"])
	assert.Equal(t, "c0000", fields["connection_id"])
	assert.NotContains(t, fmt.Sprint(warnings.All()[0]), "C0000", "and what a person called it is not in the log")
}

func TestAConnectionThatSharedAHistoryWithOneThatWasForgottenToKeepToTheLimitIsNotToldOfItAndClearsTheHistoryWithoutNamingIt(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	recordsInto(record, "acme", "live", "env-0000", GraphHistoryDetailsRecorded, "secrets")
	for i := range graphHistoryDetailsRemoved + 1 {
		connection := fmt.Sprintf("c%04d", i)
		recordsInto(record, "acme", connection, graphhistory.Environment(fmt.Sprintf("env-%04d", i)), GraphHistoryDetailsRecorded, "secrets")
		record.forget("acme", connection, strings.ToUpper(connection), detailsAt(i))
		if i == 0 {
			assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "c0000"}}, clearOfConnection(record, "acme", "live").Also, "the control: while it is kept the removed connection is named")
		}
	}

	live := clearOfConnection(record, "acme", "live")

	assert.Empty(t, live.Also, "the one that was forgotten has no pair with the history any more, and is not named")
	assert.True(t, live.Clearable, "and it is not one the record could not name every connection of: the history is not marked, as it never was for a removed connection")
	require.NoError(t, record.claimClear("acme", "live", nil, detailsAt(2000)), "so the choice that names no other connection is the one the host takes")
}

func TestAConnectionThatWasRemovedAndIsAddedAgainPointingAtAnotherSystemTakesItsEntryBackWithBothHistories(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-old", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "west", "env-old", GraphHistoryDetailsRecorded, "secrets")
	record.forget("acme", "east", "East cluster", detailsAt(1))
	require.True(t, clearOfConnection(record, "acme", "east").Gone)

	// The id is the same and the system is not: its first decision names another environment, and another connection has that one.
	recordsInto(record, "acme", "east", "env-new", GraphHistoryDetailsRecorded, "secrets")
	recordsInto(record, "acme", "north", "env-new", GraphHistoryDetailsRecorded, "secrets")

	east := clearOfConnection(record, "acme", "east")
	assert.False(t, east.Gone, "it took its entry back as soon as it recorded")
	assert.Equal(t, 2, east.Histories, "and has both histories, so that a choice says that there are two")
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "north"}, {PluginID: "acme", Connection: "west"}}, east.Also,
		"naming the connections of both: nothing says that the connection that was removed was not this one")
	require.ErrorIs(t, record.claimClear("acme", "east", coversOf("acme/west"), detailsAt(2)), errClearChanged, "a choice that names those of one of them only is refused")

	require.NoError(t, record.claimClear("acme", "east", coversOf("acme/north", "acme/west"), detailsAt(2)))
	assert.True(t, record.clearingIn("env-old") && record.clearingIn("env-new"), "and clears both")
}

func TestANameThatIsTooLongIsCutAtTheBoundOfANameAndNotKeptAsItWas(t *testing.T) {
	record, root := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "secrets")

	record.forget("acme", "east", strings.Repeat("é", graphhistory.MaxNameBytes), detailsAt(1))

	name := clearOfConnection(record, "acme", "east").Name
	assert.LessOrEqual(t, len(name), graphhistory.MaxNameBytes)
	assert.True(t, strings.HasPrefix(strings.Repeat("é", graphhistory.MaxNameBytes), name), "cut where a character ends")
	assert.Equal(t, name, clearOfConnection(NewGraphHistoryDetailsRecord(root, logging.NewNop()), "acme", "east").Name, "so that what the host wrote is always what it reads")
}

func TestARemovedConnectionIsListedToAWindowAsClearableAndClearedThroughTheService(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.records("acme", "west", "pods")
	rig.ingest.connectionRemoved("acme", "east", "East cluster")

	listed, err := rig.service.ListClearable(t.Context())
	require.NoError(t, err)
	east := clearListed(listed, "acme", "east")
	assert.True(t, east.Gone)
	assert.Equal(t, "East cluster", east.Name)
	assert.True(t, east.Clearable)
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "west"}}, east.Also, "the sharers are named as usual")

	answer, err := rig.service.ClearHistory(t.Context(), clearRequestOf("acme", "east", "acme/west"))
	require.NoError(t, err)
	assert.Equal(t, GraphHistoryClearing, answer.State)
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 7, More: false}})
	rig.run(t.Context(), t, 0)

	listed, err = rig.service.ListClearable(t.Context())
	require.NoError(t, err)
	assert.False(t, isListed(listed, "acme", "east"), "the removed connection is gone from the list once its history is cleared")
	assert.Equal(t, GraphHistoryCleared, clearListed(listed, "acme", "west").State)
}

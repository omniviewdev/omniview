package resource

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// The record keeps which histories each connection recorded into, up to a limit. Past it a connection that is not named is one whose recordings a choice
// to clear its history would delete without its name, so the record fails safe: it makes room, and else it refuses the choice for that history.

// fillIndex makes the record hold pairs of a connection and a history, each connection one of sixty-four histories. When named is set the plans of the
// first sixty-four connections name their histories, so that the record knows they are recorded into now.
func fillIndex(record *GraphHistoryDetailsRecord, pairs int, named bool) {
	record.mu.Lock()
	defer record.mu.Unlock()
	for i := range pairs {
		environment := graphhistory.Environment(fmt.Sprintf("fill-%02d", i%64))
		connection := fmt.Sprintf("fill-%04d", i)
		record.histories[detailsHistory{Plugin: "acme", Connection: connection, Environment: environment}] = struct{}{}
		if named && i < 64 {
			record.entries[detailsKey{plugin: "acme", connection: connection, typ: "pods"}] = &detailsEntry{Type: "pods", Name: "pods", Environment: environment, Mode: GraphHistoryDetailsRecorded, Since: ""}
		}
	}
}

func TestAConnectionTheRecordHasNoRoomToNameMakesItsHistoryOneThatNoChoiceClears(t *testing.T) {
	t.Parallel()
	record, root := newDetails(t)
	recordsInto(record, "acme", "solo", "env-solo", GraphHistoryDetailsRecorded, "pods")
	fillIndex(record, graphHistoryDetailsHistories-2, true)
	recordsInto(record, "acme", "east", "env-live", GraphHistoryDetailsRecorded, "pods")
	record.mu.Lock()
	require.Len(t, record.histories, graphHistoryDetailsHistories)
	record.mu.Unlock()

	// Another connection comes to the history the record has no room to name it in, and every history the record holds is recorded into now.
	recordsInto(record, "acme", "late", "env-live", GraphHistoryDetailsRecorded, "pods")

	listed := clearListed(record.clearListing(), "acme", "east")
	assert.False(t, listed.Clearable, "a window is not offered a choice that would delete what a connection it could not name recorded")
	assert.Empty(t, listed.Also, "the record does not know of the connection")
	require.ErrorIs(t, record.claimClear("acme", "east", shownOf(listed), detailsAt(0)), errClearUnnamed)
	assert.False(t, record.clearingIn("env-live"))
	require.NoError(t, record.claimClear("acme", "solo", nil, detailsAt(1)), "the control: a history it could name every connection of is cleared as before")

	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	require.ErrorIs(t, reopened.claimClear("acme", "east", nil, detailsAt(2)), errClearUnnamed, "a restart does not forget it")
	assert.False(t, clearListed(reopened.clearListing(), "acme", "east").Clearable)
}

func TestARecordAtItsLimitDropsTheHistoriesNoPlanNamesBeforeItRefusesOneThatIsInUse(t *testing.T) {
	t.Parallel()
	record, _ := newDetails(t)
	fillIndex(record, graphHistoryDetailsHistories-1, false)
	recordsInto(record, "acme", "east", "env-live", GraphHistoryDetailsRecorded, "pods")

	recordsInto(record, "acme", "late", "env-live", GraphHistoryDetailsRecorded, "pods")

	listed := clearListed(record.clearListing(), "acme", "east")
	assert.True(t, listed.Clearable, "the history in use is named in full: the connection that came to it is in the record")
	assert.Equal(t, []GraphHistoryCoveredConnection{{PluginID: "acme", Connection: "late"}}, listed.Also)
	require.NoError(t, record.claimClear("acme", "east", shownOf(listed), detailsAt(0)))

	record.mu.Lock()
	assert.LessOrEqual(t, len(record.histories), graphHistoryDetailsHistories)
	_, dropped := record.overflowed["fill-00"]
	record.mu.Unlock()
	assert.True(t, dropped, "the history that no connection records into, which sorts first, is the one that room was made of: it is one that no choice clears now")
	assert.Empty(t, historiesKnown(record, "acme", "fill-0064"), "none of its connections is offered to clear it, instead of being cleared with some of them left out")
	require.ErrorIs(t, record.claimClear("acme", "fill-0064", nil, detailsAt(1)), errClearNothing)
}

func TestARecordThatCannotKeepWhichHistoriesItLostRefusesEveryChoiceUntilItIsOpenedAgain(t *testing.T) {
	t.Parallel()
	record, root := newDetails(t)
	fillIndex(record, graphHistoryDetailsHistories-1, true)
	recordsInto(record, "acme", "east", "env-live", GraphHistoryDetailsRecorded, "pods")
	record.mu.Lock()
	for i := range graphHistoryDetailsOverflowed {
		record.overflowed[graphhistory.Environment(fmt.Sprintf("lost-%04d", i))] = struct{}{}
	}
	record.mu.Unlock()

	recordsInto(record, "acme", "late", "env-live", GraphHistoryDetailsRecorded, "pods")

	require.ErrorIs(t, record.claimClear("acme", "east", nil, detailsAt(0)), errClearUnnamed)
	require.ErrorIs(t, record.claimClear("acme", "fill-0001", nil, detailsAt(0)), errClearUnnamed, "every choice, since it cannot say which histories it lost")
	assert.False(t, clearListed(record.clearListing(), "acme", "east").Clearable)
	assert.Len(t, NewGraphHistoryDetailsRecord(root, logging.NewNop()).overflowed, graphHistoryDetailsOverflowed, "what the file holds is within the limit it is read with")
}

func TestAHistoryThatWasClearedIsOneTheRecordCanNameEveryConnectionOfAgain(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-live", GraphHistoryDetailsRecorded, "pods")
	fillIndex(record, graphHistoryDetailsHistories-1, true)
	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	// A connection comes to the history while it is being cleared, and the record has no room for it.
	recordsInto(record, "acme", "late", "env-live", GraphHistoryDetailsRecorded, "pods")
	record.mu.Lock()
	_, overflowed := record.overflowed["env-live"]
	record.mu.Unlock()
	require.True(t, overflowed)

	pass, _ := record.nextClear(nil)
	require.True(t, stepClear(record, pass, 3, true, detailsAt(1)), "the clearing that was chosen with every connection named goes on")

	record.mu.Lock()
	_, overflowed = record.overflowed["env-live"]
	record.mu.Unlock()
	assert.False(t, overflowed, "and when it ends the history holds nothing of what any connection recorded: whoever records into it from then on is named when it does")
}

func TestAListingSaysHowManyHistoriesAChoiceFromAConnectionClears(t *testing.T) {
	record, _ := newDetails(t)
	recordsInto(record, "acme", "east", "env-1", GraphHistoryDetailsRecorded, "pods")
	record.observe("acme", "east", []detailsSeen{
		{typ: "pods", name: "pods", environment: "env-1", mode: GraphHistoryDetailsRecorded},
		{typ: "nodes", name: "nodes", environment: "env-2", mode: GraphHistoryDetailsRecorded},
	}, detailsAt(-30))
	recordsInto(record, "acme", "west", "env-3", GraphHistoryDetailsRecorded, "pods")

	assert.Equal(t, 2, clearOfConnection(record, "acme", "east").Histories, "a connection whose types are in two environments is cleared of both: the dialog says so")
	assert.Equal(t, 1, clearOfConnection(record, "acme", "west").Histories)
	assert.Zero(t, clearOfConnection(record, "acme", "nobody").Histories)

	require.NoError(t, record.claimClear("acme", "east", nil, detailsAt(0)))
	for _, environment := range []graphhistory.Environment{"env-1", "env-2"} {
		require.True(t, stepClear(record, clearPass{environment: environment}, 1, true, detailsAt(1)))
	}
	assert.Zero(t, clearOfConnection(record, "acme", "east").Histories, "and none when it recorded nothing since")
}

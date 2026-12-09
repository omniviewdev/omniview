package resource

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// The host's record of the details of the history: what it does when a type is recorded in another way than it was, what a choice
// does, and that the record outlives the host. Invented names (Acme, secrets, east).

// detailsAt is a time of the tests: minutes after 2026-03-01 12:00 UTC.
func detailsAt(minutes int) time.Time {
	return time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC).Add(time.Duration(minutes) * time.Minute)
}

func detailsSeenAs(mode GraphHistoryDetails) []detailsSeen {
	return []detailsSeen{{typ: "secrets", name: "Secrets", environment: "env-1", mode: mode}}
}

// newDetails is a record in a state root of its own, with the root so that a test can open the record again.
func newDetails(t *testing.T) (*GraphHistoryDetailsRecord, *appstate.ScopedRoot) {
	t.Helper()
	root := appstate.NewTestService(t).RootDir()
	return NewGraphHistoryDetailsRecord(root, logging.NewNop()), root
}

func olderOfSecrets(record *GraphHistoryDetailsRecord) *GraphHistoryOlderDetails {
	return record.olderOf("acme", "east", "secrets")
}

// decideAs is what a window does: it names the questions it was shown, which are the ones the record holds now, and makes its choice.
func decideAs(record *GraphHistoryDetailsRecord, plugin, connection string, types []string, choice detailsChoice, now time.Time) error {
	shown := make(map[string]graphhistory.Instant)
	for _, listed := range record.listing() {
		if listed.PluginID == plugin && listed.Connection == connection {
			for _, one := range listed.Types {
				shown[one.Type] = one.Stopped
			}
		}
	}
	targets := make([]detailsTarget, 0, len(types))
	for _, typ := range types {
		targets = append(targets, detailsTarget{typ: typ, stopped: shown[typ]})
	}
	return record.decide(plugin, connection, targets, choice, now)
}

// stepWith takes what one step of a removal did, as the history answers it: the first step names the instant the removal removes before.
func stepWith(record *GraphHistoryDetailsRecord, pass detailsPass, removed int, done bool, now time.Time) bool {
	before := pass.before
	if before == "" {
		before = "1700000000000000"
	}
	return record.stepped(pass, graphhistory.RedactResult{Removed: removed, More: !done, Before: before}, now)
}

// beginWith makes the first step of a removal that did nothing but name the instant it removes before, which is fixed once.
func beginWith(record *GraphHistoryDetailsRecord, pass detailsPass, before graphhistory.Instant) bool {
	return pass.before == "" && record.stepped(pass, graphhistory.RedactResult{Removed: 0, More: true, Before: before}, time.Time{})
}

func TestDetailsRecordAsksOnlyWhenDetailsThatWereRecordedBecomeSensitive(t *testing.T) {
	for name, test := range map[string]struct {
		from, to GraphHistoryDetails
		recorded GraphHistoryDetails
		asks     bool
	}{
		"recorded to sensitive":   {from: GraphHistoryDetailsRecorded, to: GraphHistoryDetailsSensitive, recorded: GraphHistoryDetailsRecorded, asks: true},
		"undeclared to sensitive": {from: GraphHistoryDetailsUndeclared, to: GraphHistoryDetailsSensitive, recorded: GraphHistoryDetailsUndeclared, asks: true},
		"sensitive to recorded":   {from: GraphHistoryDetailsSensitive, to: GraphHistoryDetailsRecorded},
		"sensitive to undeclared": {from: GraphHistoryDetailsSensitive, to: GraphHistoryDetailsUndeclared},
		"recorded to undeclared":  {from: GraphHistoryDetailsRecorded, to: GraphHistoryDetailsUndeclared},
		"undeclared to recorded":  {from: GraphHistoryDetailsUndeclared, to: GraphHistoryDetailsRecorded},
		"recorded, and still":     {from: GraphHistoryDetailsRecorded, to: GraphHistoryDetailsRecorded},
		"sensitive, and still":    {from: GraphHistoryDetailsSensitive, to: GraphHistoryDetailsSensitive},
		"undeclared, and still":   {from: GraphHistoryDetailsUndeclared, to: GraphHistoryDetailsUndeclared},
	} {
		record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
		record.observe("acme", "east", detailsSeenAs(test.from), detailsAt(0))
		record.probed(detailsProbe{environment: "env-1", typ: "secrets", at: graphhistory.InstantOf(detailsAt(0))}, false)

		record.observe("acme", "east", detailsSeenAs(test.to), detailsAt(10))

		older := olderOfSecrets(record)
		if !test.asks {
			assert.Nil(t, older, name+": nothing is asked")
			continue
		}
		require.NotNil(t, older, name)
		assert.Equal(t, GraphHistoryOlderDetailsAwaiting, older.State, name+": the person is asked, and nothing is removed")
		assert.Equal(t, test.recorded, older.Recorded, name+": the question says how the details were recorded")
		assert.Equal(t, graphhistory.InstantOf(detailsAt(10)), older.Stopped, name+": and since when the host records none")
		assert.Zero(t, older.Removed)
		assert.Empty(t, older.Before)
	}
}

func TestDetailsRecordMeetingASensitiveTypeItHasNoRecordOfLeavesItToTheHistory(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())

	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(0))

	assert.Nil(t, olderOfSecrets(record), "the record cannot say whether the history holds details, so it asks nothing of the person yet")
	probes := record.probes()
	require.Len(t, probes, 1, "it has the history asked, as of the instant it met the type")
	assert.Equal(t, detailsProbe{environment: "env-1", typ: "secrets", at: graphhistory.InstantOf(detailsAt(0))}, probes[0])

	// A type it meets recorded is no question: a later change is what it watches for.
	other := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	other.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	assert.Empty(t, other.probes(), "a type that was met recorded has nothing to ask the history")
}

func TestDetailsRecordAsksThePersonOfATypeTheHistoryMayHoldAndSaysItCannotTellHowItWasRecorded(t *testing.T) {
	probeOf := func(record *GraphHistoryDetailsRecord) detailsProbe { return record.probes()[0] }

	holds := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	holds.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(0))
	holds.probed(probeOf(holds), true)
	older := olderOfSecrets(holds)
	require.NotNil(t, older)
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, older.State)
	assert.Empty(t, older.Recorded, "how the details were recorded is not known: the history was written before the host kept a record")
	assert.Empty(t, older.Stopped, "and neither is since when none are")
	assert.Empty(t, holds.probes(), "the history is asked once")

	nothing := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	nothing.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(0))
	nothing.probed(probeOf(nothing), false)
	assert.Nil(t, olderOfSecrets(nothing), "a type the history holds nothing of is no question, however it is declared")
	assert.Empty(t, nothing.probes())

	stale := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	stale.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(0))
	probe := probeOf(stale)
	probe.at = graphhistory.InstantOf(detailsAt(5))
	stale.probed(probe, true)
	assert.Nil(t, olderOfSecrets(stale), "an answer to a question that is not the one that was asked is not taken")
	assert.Len(t, stale.probes(), 1, "and the question stands")
}

func TestDetailsRecordDropsAQuestionNobodyAnsweredWhenTheTypeRecordsDetailsAgainAndAsksAgainWhenItIsSensitiveAgain(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
	require.NotNil(t, olderOfSecrets(record))

	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(20))
	assert.Nil(t, olderOfSecrets(record), "its details are not withheld now, so there is nothing to ask")

	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(30))
	older := olderOfSecrets(record)
	require.NotNil(t, older)
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, older.State)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(30)), older.Stopped, "the question is about the details recorded before the type became sensitive again")
}

func TestDetailsRecordKeepsWhatWasDecidedWhenTheTypeRecordsDetailsAgain(t *testing.T) {
	removing := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	removing.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	removing.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
	require.NoError(t, decideAs(removing, "acme", "east", []string{"secrets"}, detailsRemove, detailsAt(11)))
	removing.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(20))
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, olderOfSecrets(removing).State, "a removal the person chose goes on")

	kept := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	kept.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	kept.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
	require.NoError(t, decideAs(kept, "acme", "east", []string{"secrets"}, detailsKeep, detailsAt(11)))
	kept.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(20))
	older := olderOfSecrets(kept)
	require.NotNil(t, older)
	assert.Equal(t, GraphHistoryOlderDetailsKept, older.State, "so does what the person kept, which is still true of what was recorded before")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(11)), older.Decided)
}

func TestDetailsRecordAsksAgainAfterAnAnswerAndKeepsTheAnswerInThePast(t *testing.T) {
	for name, answer := range map[string]detailsChoice{"removed": detailsRemove, "kept": detailsKeep} {
		record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
		record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
		record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
		require.NoError(t, decideAs(record, "acme", "east", []string{"secrets"}, answer, detailsAt(11)))
		if answer == detailsRemove {
			pass, found := record.nextRemoval(nil)
			require.True(t, found)
			require.True(t, beginWith(record, pass, graphhistory.InstantOf(detailsAt(12))))
			pass.before = graphhistory.InstantOf(detailsAt(12))
			require.True(t, stepWith(record, pass, 7, true, detailsAt(13)))
		}

		record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(20))
		record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(30))

		older := olderOfSecrets(record)
		require.NotNil(t, older, name)
		assert.Equal(t, GraphHistoryOlderDetailsAwaiting, older.State, name+": details recorded since were not answered for")
		past := record.questions[populationKey{environment: "env-1", typ: "secrets"}].Past
		require.Len(t, past, 1, name+": the earlier answer is kept")
		if answer == detailsRemove {
			assert.Equal(t, GraphHistoryOlderDetailsRemoved, past[0].State)
			assert.Equal(t, 7, past[0].Removed, "with how many versions lost their details")
			assert.Equal(t, graphhistory.InstantOf(detailsAt(12)), past[0].Before, "and up to which instant")
			assert.Equal(t, graphhistory.InstantOf(detailsAt(13)), past[0].Finished, "and when")
		} else {
			assert.Equal(t, GraphHistoryOlderDetailsKept, past[0].State)
			assert.Equal(t, graphhistory.InstantOf(detailsAt(11)), past[0].Decided, "and when the person chose to keep them")
		}
	}
}

func TestDetailsRecordKeepsAtMostTheLatestAnswersInThePast(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	for round := range graphHistoryDetailsPast + 3 {
		minute := 10 * (round + 1)
		record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(minute))
		require.NoError(t, decideAs(record, "acme", "east", []string{"secrets"}, detailsKeep, detailsAt(minute+1)))
		record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(minute+2))
	}
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(1000))

	past := record.questions[populationKey{environment: "env-1", typ: "secrets"}].Past
	require.Len(t, past, graphHistoryDetailsPast)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(10*(3+1)+1)), past[0].Decided, "the oldest answers are the ones that go")
}

func TestDetailsRecordAsksAboutWhatWasRecordedBetweenTwoDeclarationsWhenTheRemovalEndsAndNeverReachesItWithTheOneUnderWay(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
	require.NoError(t, decideAs(record, "acme", "east", []string{"secrets"}, detailsRemove, detailsAt(11)))
	pass, _ := record.nextRemoval(nil)
	require.True(t, beginWith(record, pass, graphhistory.InstantOf(detailsAt(12))))
	pass.before = graphhistory.InstantOf(detailsAt(12))

	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(20))
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(30))

	older := olderOfSecrets(record)
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, older.State, "it is the same removal")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(12)), older.Before, "and it keeps its instant: what was recorded between the declarations is not part of it, and nobody was asked about it")
	assert.True(t, stepWith(record, pass, 5, false, detailsAt(31)), "a step of the removal under way is still counted into it")

	require.True(t, stepWith(record, pass, 4, true, detailsAt(40)))
	asked := olderOfSecrets(record)
	require.NotNil(t, asked)
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, asked.State, "when the removal ends the person is asked about the details recorded in between")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(30)), asked.Stopped, "which are the ones recorded before the second declaration")
	assert.Empty(t, asked.Before, "and nothing of them is removed before the person chooses")
	past := record.questions[populationKey{environment: "env-1", typ: "secrets"}].Past
	require.Len(t, past, 1)
	assert.Equal(t, 9, past[0].Removed, "what the removal did is kept in the past")
}

func TestDetailsRecordForgetsAHistoryThatIsGone(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
	require.NotNil(t, olderOfSecrets(record))

	// The history names the connection's environment otherwise: the file was started again, or the environment is another.
	other := []detailsSeen{{typ: "secrets", name: "Secrets", environment: "env-2", mode: GraphHistoryDetailsSensitive}}
	record.observe("acme", "east", other, detailsAt(20))

	assert.Nil(t, olderOfSecrets(record), "what the record says of a history that is gone is not said of this one")
	require.Len(t, record.probes(), 1, "the new history is asked about the type, as one the record has not met")
	assert.Equal(t, graphhistory.Environment("env-2"), record.probes()[0].environment)
}

func TestDetailsRecordDropsTypesThatAreNoLongerRecordedUnlessTheyHaveAQuestion(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	both := []detailsSeen{
		{typ: "secrets", name: "Secrets", environment: "env-1", mode: GraphHistoryDetailsRecorded},
		{typ: "configmaps", name: "Config maps", environment: "env-1", mode: GraphHistoryDetailsRecorded},
	}
	record.observe("acme", "east", both, detailsAt(0))
	both[0].mode = GraphHistoryDetailsSensitive
	record.observe("acme", "east", both, detailsAt(10))
	require.NotNil(t, olderOfSecrets(record))

	record.observe("acme", "east", nil, detailsAt(20))

	listed := record.listingOf("acme", "east").Types
	require.Len(t, listed, 1, "a type with a question stays, whether or not the connection records it now: the question is about the history")
	assert.Equal(t, "secrets", listed[0].Type)
	assert.Nil(t, record.olderOf("acme", "east", "configmaps"))
	_, present := detailsEntryOf(record, "acme", "east", "configmaps")
	assert.False(t, present, "a type with nothing to say is dropped: when it comes back, it is met as a new one")
	record.observe("acme", "west", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(30))
	record.observe("acme", "west", nil, detailsAt(40))
	assert.Len(t, record.listingOf("acme", "east").Types, 1, "and another connection's types are none of this connection's")
}

func TestDetailsRecordSaysTheNameOfATypeAsItsPluginCallsItAndTheTokenWhenItHasNone(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	named := []detailsSeen{{typ: "core::v1::Secret", name: "Secrets", environment: "env-1", mode: GraphHistoryDetailsRecorded}, {typ: "core::v1::Lease", name: "", environment: "env-1", mode: GraphHistoryDetailsRecorded}}
	record.observe("acme", "east", named, detailsAt(0))
	named[0].mode, named[1].mode = GraphHistoryDetailsSensitive, GraphHistoryDetailsSensitive
	record.observe("acme", "east", named, detailsAt(10))

	listed := record.listing()

	require.Len(t, listed, 1)
	require.Len(t, listed[0].Types, 2)
	assert.Equal(t, "Secrets", listed[0].Types[1].Name)
	assert.Equal(t, "core::v1::Lease", listed[0].Types[0].Name, "a type with no name is named by its token")
}

func TestDetailsRecordAppliesAChoiceToEveryTypeItNamesOrToNone(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	both := []detailsSeen{
		{typ: "secrets", name: "Secrets", environment: "env-1", mode: GraphHistoryDetailsRecorded},
		{typ: "tokens", name: "Tokens", environment: "env-1", mode: GraphHistoryDetailsRecorded},
	}
	record.observe("acme", "east", both, detailsAt(0))
	both[0].mode = GraphHistoryDetailsSensitive
	record.observe("acme", "east", both, detailsAt(10))

	err := decideAs(record, "acme", "east", []string{"secrets", "tokens"}, detailsRemove, detailsAt(11))

	require.ErrorIs(t, err, errDetailsNothing, "tokens has no older details to choose about")
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, olderOfSecrets(record).State, "so no type was chosen for: nothing was removed before the person was told of what is")
	require.ErrorIs(t, decideAs(record, "acme", "east", []string{"nothing"}, detailsKeep, detailsAt(11)), errDetailsNothing)
	require.ErrorIs(t, decideAs(record, "acme", "elsewhere", []string{"secrets"}, detailsKeep, detailsAt(11)), errDetailsNothing)
	require.ErrorIs(t, decideAs((*GraphHistoryDetailsRecord)(nil), "acme", "east", []string{"secrets"}, detailsKeep, detailsAt(11)), errDetailsNothing)
}

func TestDetailsRecordMovesAQuestionThroughItsChoices(t *testing.T) {
	newQuestion := func() *GraphHistoryDetailsRecord {
		record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
		record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
		record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
		return record
	}
	choose := func(record *GraphHistoryDetailsRecord, choice detailsChoice, minute int) error {
		return decideAs(record, "acme", "east", []string{"secrets"}, choice, detailsAt(minute))
	}

	remove := newQuestion()
	require.NoError(t, choose(remove, detailsRemove, 11))
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, olderOfSecrets(remove).State)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(11)), olderOfSecrets(remove).Decided)
	require.NoError(t, choose(remove, detailsRemove, 12), "a choice that already holds is applied again and changes nothing")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(11)), olderOfSecrets(remove).Decided)

	keep := newQuestion()
	require.NoError(t, choose(keep, detailsKeep, 11))
	assert.Equal(t, GraphHistoryOlderDetailsKept, olderOfSecrets(keep).State)
	require.NoError(t, choose(keep, detailsKeep, 12))
	assert.Equal(t, graphhistory.InstantOf(detailsAt(11)), olderOfSecrets(keep).Decided)

	later := newQuestion()
	require.NoError(t, choose(later, detailsKeep, 11))
	require.NoError(t, choose(later, detailsRemove, 12), "a person who kept them may still remove them")
	older := olderOfSecrets(later)
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, older.State)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(12)), older.Decided)
	assert.Equal(t, GraphHistoryDetailsRecorded, older.Recorded, "it is the same question")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(10)), older.Stopped)
	require.Len(t, later.questions[populationKey{environment: "env-1", typ: "secrets"}].Past, 1, "and that they kept them for a while is kept")

	stopped := newQuestion()
	require.NoError(t, choose(stopped, detailsRemove, 11))
	pass, _ := stopped.nextRemoval(nil)
	require.True(t, beginWith(stopped, pass, graphhistory.InstantOf(detailsAt(12))))
	pass.before = graphhistory.InstantOf(detailsAt(12))
	require.True(t, stepWith(stopped, pass, 1000, false, detailsAt(13)))
	stopped.failed(pass, GraphHistoryRemovalLimit)
	require.NoError(t, choose(stopped, detailsKeep, 14), "a removal that is under way can be stopped")
	older = olderOfSecrets(stopped)
	assert.Equal(t, GraphHistoryOlderDetailsKept, older.State)
	assert.Equal(t, 1000, older.Removed, "what it removed stays removed, and what it did not is kept")
	assert.Empty(t, older.Failure, "it is no longer trying")
	_, found := stopped.nextRemoval(nil)
	assert.False(t, found, "and no step of it is made again")

	done := newQuestion()
	require.NoError(t, choose(done, detailsRemove, 11))
	pass, _ = done.nextRemoval(nil)
	require.True(t, beginWith(done, pass, graphhistory.InstantOf(detailsAt(12))))
	pass.before = graphhistory.InstantOf(detailsAt(12))
	require.True(t, stepWith(done, pass, 3, true, detailsAt(13)))
	require.ErrorIs(t, choose(done, detailsKeep, 14), errDetailsRemoved, "what was removed cannot be kept")
	assert.Equal(t, GraphHistoryOlderDetailsRemoved, olderOfSecrets(done).State)
	require.NoError(t, choose(done, detailsRemove, 14), "and a removal that is done is not done again")
	_, found = done.nextRemoval(nil)
	assert.False(t, found)
}

func TestDetailsRecordRemovalIsCountedAndEndsOnlyWhenTheHistorySaysSo(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
	require.NoError(t, decideAs(record, "acme", "east", []string{"secrets"}, detailsRemove, detailsAt(11)))
	pass, _ := record.nextRemoval(nil)
	assert.Empty(t, pass.before, "no instant is fixed until the first step")
	require.True(t, beginWith(record, pass, graphhistory.InstantOf(detailsAt(12))))
	assert.False(t, beginWith(record, pass, graphhistory.InstantOf(detailsAt(99))), "it is fixed once")
	pass.before = graphhistory.InstantOf(detailsAt(12))

	require.True(t, stepWith(record, pass, 0, false, detailsAt(13)))
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, olderOfSecrets(record).State, "a step that removed none is not the end")
	require.True(t, stepWith(record, pass, 1000, false, detailsAt(14)))
	require.True(t, stepWith(record, pass, 40, true, detailsAt(15)))

	older := olderOfSecrets(record)
	assert.Equal(t, GraphHistoryOlderDetailsRemoved, older.State)
	assert.Equal(t, 1040, older.Removed)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(12)), older.Before)
	assert.Equal(t, graphhistory.InstantOf(detailsAt(15)), older.Finished)
	assert.False(t, stepWith(record, pass, 1, false, detailsAt(16)), "a step after the end is not counted")
	assert.Equal(t, 1040, olderOfSecrets(record).Removed)
}

func TestDetailsRecordSaysWhetherARemovalIsFinalInTheFilesOnlyAfterTheHistoryWasCompacted(t *testing.T) {
	record := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
	require.NoError(t, decideAs(record, "acme", "east", []string{"secrets"}, detailsRemove, detailsAt(11)))
	pass, _ := record.nextRemoval(nil)
	require.True(t, beginWith(record, pass, graphhistory.InstantOf(detailsAt(12))))
	pass.before = graphhistory.InstantOf(detailsAt(12))

	record.compacted(detailsAt(13))
	require.True(t, stepWith(record, pass, 3, true, detailsAt(14)))
	assert.False(t, olderOfSecrets(record).Compacted, "a compaction that came before the removal ended did not take the removed details out of the files")

	record.compacted(detailsAt(15))
	assert.True(t, olderOfSecrets(record).Compacted, "one that came after did")

	empty := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	empty.compacted(detailsAt(1))
	assert.Empty(t, empty.listing(), "a compaction says nothing of types the record has none for")
}

func TestDetailsRecordOnNilSaysAndDoesNothing(t *testing.T) {
	var record *GraphHistoryDetailsRecord

	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(0))
	record.probed(detailsProbe{}, true)
	record.compacted(detailsAt(1))
	record.failed(detailsPass{}, GraphHistoryRemovalFailed)
	record.failedAll(GraphHistoryRemovalFailed)

	assert.Nil(t, record.olderOf("acme", "east", "secrets"))
	assert.Empty(t, record.probes())
	assert.Empty(t, record.listing())
	_, found := record.nextRemoval(nil)
	assert.False(t, found)
	assert.False(t, beginWith(record, detailsPass{}, "1"))
	assert.False(t, stepWith(record, detailsPass{}, 1, true, detailsAt(1)))
}

// ---- What survives a restart ----

func TestDetailsRecordSurvivesARestartWithWhatTheHostRecordedAndWhatThePersonDecided(t *testing.T) {
	record, root := newDetails(t)
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
	require.NoError(t, decideAs(record, "acme", "east", []string{"secrets"}, detailsRemove, detailsAt(11)))
	pass, _ := record.nextRemoval(nil)
	require.True(t, beginWith(record, pass, graphhistory.InstantOf(detailsAt(12))))
	pass.before = graphhistory.InstantOf(detailsAt(12))
	require.True(t, stepWith(record, pass, 1000, false, detailsAt(13)))
	record.failed(pass, GraphHistoryRemovalLimit)
	record.observe("acme", "west", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(14))
	record.compacted(detailsAt(15))

	reopened := NewGraphHistoryDetailsRecord(root, logging.NewNop())

	assert.Equal(t, record.listing(), reopened.listing(), "the question and the answer are what they were")
	assert.Equal(t, record.probes(), reopened.probes(), "so are the questions the history is still to be asked")
	next, found := reopened.nextRemoval(nil)
	require.True(t, found, "a removal that was under way goes on")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(12)), next.before, "with the instant it removes before, so that a restart does not begin it again")
	assert.Equal(t, 1000, olderOfSecrets(reopened).Removed)
	assert.Equal(t, GraphHistoryRemovalLimit, olderOfSecrets(reopened).Failure, "and with why its last step failed")
	entry := reopened.entries[detailsKey{plugin: "acme", connection: "east", typ: "secrets"}]
	assert.Equal(t, GraphHistoryDetailsSensitive, entry.Mode, "the host knows how it records the type")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(10)), entry.Since, "and since when")
	assert.Equal(t, graphhistory.InstantOf(detailsAt(15)), reopened.compactedAt)
}

func TestDetailsRecordWritesAFileOfItsOwnThatNoOneElseCanReadAndLeavesNothingElseBehind(t *testing.T) {
	record, root := newDetails(t)

	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))

	entries, err := root.ReadDir(".")
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "graph-history-details") {
			names = append(names, entry.Name())
		}
	}
	assert.Equal(t, []string{graphHistoryDetailsFile}, names, "the record is one file: a temporary one is renamed over it and never stays")
	info, err := root.Stat(graphHistoryDetailsFile)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm(), "it is readable by the current user alone")
	}
}

func TestDetailsRecordWritesNothingUntilThereIsSomethingToSay(t *testing.T) {
	record, root := newDetails(t)

	record.compacted(detailsAt(1))
	record.observe("acme", "east", nil, detailsAt(2))

	_, err := root.Stat(graphHistoryDetailsFile)
	assert.ErrorIs(t, err, os.ErrNotExist, "a host that records nothing leaves nothing on disk")
}

func TestDetailsRecordSetsAsideAFileItCannotReadAndStartsWithoutOne(t *testing.T) {
	valid := `{"version":1,"connections":[{"plugin":"acme","connection":"east","types":[{"type":"secrets","name":"Secrets","environment":"env-1","mode":"sensitive","since":"1"}]}],` +
		`"questions":[{"environment":"env-1","type":"secrets","name":"Secrets","covers":[{"plugin":"acme","connection":"east"}],"older":{"state":"awaiting"}}]}`
	_, root := newDetails(t)
	require.NoError(t, root.WriteFile(graphHistoryDetailsFile, []byte(valid), 0o600))
	require.NotNil(t, NewGraphHistoryDetailsRecord(root, logging.NewNop()).olderOf("acme", "east", "secrets"), "the control: this text is read")

	for name, text := range map[string]string{
		"not json":                               `{"version":1,`,
		"trailing text":                          valid + ` {}`,
		"another version":                        strings.Replace(valid, `"version":1`, `"version":4`, 1),
		"an unknown field":                       strings.Replace(valid, `"mode":"sensitive"`, `"mode":"sensitive","extra":1`, 1),
		"a mode that is none":                    strings.Replace(valid, `"mode":"sensitive"`, `"mode":"loud"`, 1),
		"a state that is none":                   strings.Replace(valid, `"awaiting"`, `"waiting"`, 1),
		"an instant that is not one":             strings.Replace(valid, `"since":"1"`, `"since":"yesterday"`, 1),
		"no environment":                         strings.Replace(valid, `"environment":"env-1"`, `"environment":""`, 1),
		"no type":                                strings.Replace(valid, `"type":"secrets"`, `"type":""`, 1),
		"no plugin":                              strings.Replace(valid, `"plugin":"acme"`, `"plugin":""`, 1),
		"a type twice":                           strings.Replace(valid, `"since":"1"}]}]`, `"since":"1"},{"type":"secrets","name":"","environment":"env-1","mode":"sensitive","since":"1"}]}]`, 1),
		"a question twice":                       strings.Replace(valid, `"older":{"state":"awaiting"}}]`, `"older":{"state":"awaiting"}},{"environment":"env-1","type":"secrets","name":"Secrets"}]`, 1),
		"a cover with no plugin":                 strings.Replace(valid, `"covers":[{"plugin":"acme"`, `"covers":[{"plugin":""`, 1),
		"a next question that waits for nothing": strings.Replace(valid, `"older":{"state":"awaiting"}`, `"older":{"state":"awaiting"},"next":{"state":"awaiting"}`, 1),
		"a failure that is none":                 strings.Replace(valid, `"state":"awaiting"`, `"state":"removing","failure":"sad"`, 1),
		"a count below zero":                     strings.Replace(valid, `"state":"awaiting"`, `"state":"removing","removed":-1`, 1),
	} {
		fresh := appstate.NewTestService(t).RootDir()
		require.NoError(t, fresh.WriteFile(graphHistoryDetailsFile, []byte(text), 0o600), name)

		record := NewGraphHistoryDetailsRecord(fresh, logging.NewNop())

		assert.Empty(t, record.listing(), name+": the host starts without a record")
		moved := detailsMovedAside(t, fresh)
		require.Len(t, moved, 1, name+": the file is moved aside, never copied, under the name the host's other state files are moved aside to")
		assert.NotEmpty(t, record.unreadableSince(), name+": and the new record says that the one before it was lost")
		assert.Contains(t, detailsFileNames(t, fresh), graphHistoryDetailsFile, name+": which is written at once, so that a restart does not forget it")
		record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
		assert.Equal(t, 1, detailsEntryCount(record), name+": and the record goes on")
	}
}

func detailsFileNames(t *testing.T, root *appstate.ScopedRoot) []string {
	t.Helper()
	entries, err := root.ReadDir(".")
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "graph-history-details") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// detailsMovedAside is the files of the record that were moved aside because they could not be read.
func detailsMovedAside(t *testing.T, root *appstate.ScopedRoot) []string {
	t.Helper()
	var moved []string
	for _, name := range detailsFileNames(t, root) {
		if appstate.IsQuarantineName(name) {
			moved = append(moved, name)
		}
	}
	return moved
}

func TestDetailsRecordChangesNothingWhenAChoiceCannotBeWritten(t *testing.T) {
	record, root := newDetails(t)
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsRecorded), detailsAt(0))
	record.observe("acme", "east", detailsSeenAs(GraphHistoryDetailsSensitive), detailsAt(10))
	// A directory where the file goes: the temporary file cannot be renamed over it.
	require.NoError(t, root.Remove(graphHistoryDetailsFile))
	require.NoError(t, root.MkdirAll(filepath.Join(graphHistoryDetailsFile, "held"), 0o700))

	err := decideAs(record, "acme", "east", []string{"secrets"}, detailsRemove, detailsAt(11))

	require.Error(t, err)
	assert.Equal(t, GraphHistoryOlderDetailsAwaiting, olderOfSecrets(record).State, "a choice that was not saved is not made: nothing starts to be removed on it")
	assert.Empty(t, olderOfSecrets(record).Decided)
	_, found := record.nextRemoval(nil)
	assert.False(t, found)
	names := detailsFileNames(t, root)
	assert.Equal(t, []string{graphHistoryDetailsFile}, names, "and no temporary file is left behind")

	require.NoError(t, root.RemoveAll(graphHistoryDetailsFile))
	require.NoError(t, decideAs(record, "acme", "east", []string{"secrets"}, detailsRemove, detailsAt(12)), "the control: it is made when it can be written")
	assert.Equal(t, GraphHistoryOlderDetailsRemoving, olderOfSecrets(record).State)
}

// detailsEntryOf returns a copy of what the record holds of a type, read as a test reads it while the ingest may still write: under
// the record's own lock.
func detailsEntryOf(record *GraphHistoryDetailsRecord, plugin, connection, typ string) (detailsEntry, bool) {
	record.mu.Lock()
	defer record.mu.Unlock()
	entry := record.entries[detailsKey{plugin: plugin, connection: connection, typ: typ}]
	if entry == nil {
		return detailsEntry{}, false
	}
	return *entry, true
}

// detailsEntryCount is how many types the record holds something of.
func detailsEntryCount(record *GraphHistoryDetailsRecord) int {
	record.mu.Lock()
	defer record.mu.Unlock()
	return len(record.entries)
}

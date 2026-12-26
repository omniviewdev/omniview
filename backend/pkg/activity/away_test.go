package activity

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

func awayIDs(s *Service) []string {
	ids := []string{}
	for _, run := range s.AwayRuns() {
		ids = append(ids, run.ID)
	}
	return ids
}

func finish(t *testing.T, s *Service, id, state string) {
	t.Helper()
	_, err := s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: id, State: state})
	require.NoError(t, err)
}

func TestTheSystemMayTellOfWhatAPersonStartedAndEndedBadly(t *testing.T) {
	s, _ := testService(t)
	failed := endedRun(t, s, aWindow())
	require.NotEqual(t, failed, endedRun(t, s, invocation.Principal{}), "nobody at a window started it")
	unknown := beginRunTask(t, s)
	s.StartedIn(unknown, aWindow())
	require.Equal(t, []string{failed}, awayIDs(s), "it goes on")
	finish(t, s, unknown, stateUnknown)
	for _, state := range []string{stateSucceeded, stateCancelled} {
		id := beginRunTask(t, s)
		s.StartedIn(id, aWindow())
		finish(t, s, id, state)
	}
	_, err := s.Reporter("alpha", "1").PublishMessage(t.Context(), messageSpec("a message", ""))
	require.NoError(t, err)
	require.ElementsMatch(t, []string{failed, unknown}, awayIDs(s))

	yes := true
	_, err = s.SetPresentation(sdk.SetPresentationRequest{ID: failed, ToastDismissed: &yes})
	require.NoError(t, err)
	require.NoError(t, s.markRead([]string{unknown}))
	require.Empty(t, awayIDs(s), "read, or cleared")
}

func TestAnOpenQuestionIsOneUntilItIsAnswered(t *testing.T) {
	s, _ := testService(t)
	changes := 0
	s.OnRunsChange(func() { changes++ })
	id := beginRunTask(t, s)
	s.StartedIn(id, aWindow())
	require.Zero(t, changes)
	require.NoError(t, s.SetOwnedTaskAsking(checkpointOwner, id, QuestionInLine, 1))
	require.Empty(t, s.AwayRuns(), "no window shows it yet")
	changes = 0
	require.NoError(t, s.SetOwnedTaskAsking(checkpointOwner, id, "q-1", 1))
	require.Equal(t, 1, changes)
	require.Equal(t, "q-1", s.AwayRuns()[0].Question)
	require.NoError(t, s.SetOwnedTaskAsking(checkpointOwner, id, "", 1))
	require.Equal(t, 2, changes)
	require.Empty(t, s.AwayRuns())
	finish(t, s, id, stateFailed)
	require.Equal(t, 3, changes)
	require.NoError(t, s.markRead([]string{id}))
	require.Equal(t, 4, changes)
	require.NoError(t, s.ClearHistory())
	require.Equal(t, 5, changes)
}

func TestTheSystemTellsOfWhatEndedSinceThePersonLeft(t *testing.T) {
	s, _ := testService(t)
	window := aWindow()
	before := endedRun(t, s, window)
	require.False(t, s.AwayRuns()[0].News)
	s.HoldNotices(endOf(&mustOf(t, s, before).Record).Add(1))
	require.Equal(t, mine(before), s.takeNotices([]string{before}, false, visible(), window))
	require.False(t, s.TakeAway(before))

	s.HoldNotices(time.Now().UTC())
	id := endedRun(t, s, window)
	require.Equal(t, later(id), s.takeNotices([]string{id}, false, visible(), window), "it is in sight, and not in front")
	require.True(t, s.TakeAway(id))
	s.HoldNotices(time.Time{})
	require.Equal(t, later(id), s.takeNotices([]string{id}, false, focused(), window), "it is not known yet whether the system shows it")
	s.SettleAway(id, true)
	require.Equal(t, none(), s.takeNotices([]string{id}, false, focused(), window))

	s.HoldNotices(time.Now().UTC())
	other := endedRun(t, s, invocation.Principal{})
	require.Equal(t, mine(other), s.takeNotices([]string{other}, false, focused(), window), "the system does not tell of that one")

	asks := beginRunTask(t, s)
	s.StartedIn(asks, window)
	for _, question := range []string{"q-1", "q-2"} {
		require.NoError(t, s.SetOwnedTaskAsking(checkpointOwner, asks, question, 1))
		require.Equal(t, later(asks), s.takeNotices([]string{asks}, true, visible(), window))
		if question == "q-1" {
			s.SettleAway(asks, false)
			require.False(t, slices.ContainsFunc(s.AwayRuns(), func(run AwayRun) bool { return run.ID == asks && run.News }))
		}
	}
	s.SettleAway(asks, false)
	require.Equal(t, mine(asks), s.takeNotices([]string{asks}, true, visible(), window))
}

func mustOf(t *testing.T, s *Service, id string) *storedRecord {
	t.Helper()
	v, ok := s.state.Records[id]
	require.True(t, ok)
	return &v
}

func TestABatchIsOneAndOneThatNothingOfWasRunIsNone(t *testing.T) {
	s, _ := newActionBaselineService(t)
	batch := func(first, second string) (string, string) {
		parent, members, err := s.BeginUserActionBatch(checkpointOwner, taskSpec("batch"), batchSpecs()[:2], nil)
		require.NoError(t, err)
		s.StartedIn(parent.ID, aWindow())
		finish(t, s, members[0].ID, first)
		if second != "" {
			finish(t, s, members[1].ID, second)
		}
		finish(t, s, parent.ID, stateFailed)
		return parent.ID, members[1].ID
	}
	batch(stateCancelled, stateCancelled)
	require.Empty(t, awayIDs(s))
	parent, _ := batch(stateFailed, stateSucceeded)
	require.Equal(t, []string{parent}, awayIDs(s))
	lasting, member := batch(stateSucceeded, "")
	finish(t, s, member, stateFailed)
	require.ElementsMatch(t, []string{parent, lasting, member}, awayIDs(s), "the member went on after its batch")
}

func TestNothingOfAnEarlierHostIsTold(t *testing.T) {
	s, root := testService(t)
	endedRun(t, s, aWindow())
	require.Empty(t, awayIDs(reopen(t, root)))
}

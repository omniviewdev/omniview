package activity

import (
	"fmt"
	"math"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

func messageSpec(title, severity string) sdk.Spec {
	spec := taskSpec(title)
	spec.Severity = severity
	return spec
}

// publish reports a message of a plugin, as its own process does.
func publish(t *testing.T, r sdk.Reporter, title, severity string) sdk.Record {
	t.Helper()
	record, err := r.PublishMessage(t.Context(), messageSpec(title, severity))
	return mustRecord(t, record, err)
}

func endedTask(t *testing.T, s *Service, owner, title, state string) string {
	t.Helper()
	spec := taskSpec(title)
	plugin, err := persistedOwnerPlugin(owner)
	require.NoError(t, err)
	spec.Source = &sdk.Source{PluginID: plugin}
	began, err := s.BeginOwnedTask(owner, spec, nil)
	mustRecord(t, began, err)
	_, err = s.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: began.ID, State: state})
	require.NoError(t, err)
	return began.ID
}

func titles(snapshot Snapshot) map[string]Record {
	out := map[string]Record{}
	for _, record := range snapshot.Records {
		out[record.Presentation.Title] = record
	}
	return out
}

func countWrites(s *Service, root *appstate.ScopedRoot) *atomic.Int32 {
	writes := new(atomic.Int32)
	s.root = &actionBaselineCommitStore{ScopedRoot: root, replaced: func() { writes.Add(1) }}
	return writes
}

// Told slowly enough for every limit of rate, so that only what is kept is asked.
const calmly = time.Minute/messagesPerMinute + time.Second

func TestTheMessagesOfAPluginLeaveTheFailuresOfOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newActionBaselineService(t)
		failed := endedTask(t, s, "native:alpha", "failed run", stateFailed)
		quiet := publish(t, s.Reporter("quiet", "1"), "from another", "info")
		noisy := s.Reporter("noisy", "1")
		for i := range messageLimit + 5 {
			publish(t, noisy, strconv.Itoa(i), "error")
			time.Sleep(calmly)
		}
		snapshot := s.Snapshot()
		require.Len(t, snapshot.Records, messageLimit+2)
		actionBaselineRecord(t, snapshot, failed)
		actionBaselineRecord(t, snapshot, quiet.ID)
		require.Contains(t, titles(snapshot), strconv.Itoa(messageLimit+4), "the newest are kept")
	})
}

func TestWhatWasSeenGoesFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newActionBaselineService(t)
		reporter := s.Reporter("told", "1")
		first := publish(t, reporter, "first", "info")
		for i := range messageLimit {
			time.Sleep(calmly)
			record := publish(t, reporter, fmt.Sprint("m", i), "info")
			if i == 0 {
				require.NoError(t, s.markRead([]string{record.ID}))
			}
		}
		require.Contains(t, titles(s.Snapshot()), first.Presentation.Title)
		require.NotContains(t, titles(s.Snapshot()), "m0")
	})
}

func TestAPluginThatTellsTooMuchHasOneRowForTheRest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newActionBaselineService(t)
		noisy, other := s.Reporter("noisy", "1"), s.Reporter("other", "1")
		for i := range 50 {
			publish(t, noisy, strconv.Itoa(i), "info")
		}
		publish(t, noisy, "bad", "error")
		publish(t, other, "calm", "info")
		all := titles(s.Snapshot())
		require.Len(t, all, messagesPerSecond+2)
		row := all["Too many messages"]
		require.Equal(t, "46 were not kept.", row.Presentation.Message)
		require.Equal(t, "error", row.Severity)
		require.Equal(t, "noisy", row.Source.PluginID)

		// Slower than five in a second, the minute still has twenty.
		for i := range 30 {
			time.Sleep(time.Second)
			publish(t, noisy, fmt.Sprint("slow ", i), "info")
		}
		require.Len(t, titles(s.Snapshot()), messagesPerMinute+2)
		time.Sleep(time.Minute)
		publish(t, noisy, "calm again", "info")
		require.Contains(t, titles(s.Snapshot()), "calm again")
	})
}

func TestTheSameTextWithinAMinuteIsOneRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		reporter := s.Reporter("alpha", "1")
		first := publish(t, reporter, "no answer", "error")
		writes := countWrites(s, root)
		for range 60 {
			time.Sleep(time.Second)
			require.Equal(t, first.ID, publish(t, reporter, "no answer", "error").ID)
		}
		require.LessOrEqual(t, writes.Load(), int32(60*time.Second/checkpointInterval), "the first is written, and the rest wait")
		require.NotEqual(t, first.ID, publish(t, reporter, "no answer", "warning").ID)
		require.NotEqual(t, first.ID, publish(t, s.Reporter("beta", "1"), "no answer", "error").ID)
		all := s.Snapshot().Records
		require.Len(t, all, 3)
		require.Equal(t, 61, all[0].Count)
		time.Sleep(time.Minute + time.Second)
		require.NotEqual(t, first.ID, publish(t, reporter, "no answer", "error").ID)
	})
}

func TestAnErrorIsWrittenAtOnceAndTheRestWithinSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		reporter := s.Reporter("alpha", "1")
		publish(t, reporter, "bad", "error")
		require.Contains(t, titles(readActionBaselineSnapshot(t, root)), "bad")
		writes := countWrites(s, root)
		for i := range messagesPerSecond - 1 {
			publish(t, reporter, strconv.Itoa(i), "info")
		}
		require.Zero(t, writes.Load())
		require.Len(t, s.Snapshot().Records, messagesPerSecond, "a window is told at once")
		advanceActionTimers(checkpointInterval)
		require.EqualValues(t, 1, writes.Load())
		require.Len(t, readActionBaselineSnapshot(t, root).Records, messagesPerSecond)

		time.Sleep(time.Second)
		last := publish(t, reporter, "at the end", "info")
		require.NoError(t, s.Shutdown())
		require.Contains(t, titles(readActionBaselineSnapshot(t, root)), last.Presentation.Title)
	})
}

func TestAfterACrashNoWindowHoldsAMessageOverANewerOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		publish(t, s.Reporter("alpha", "1"), "written", "error")
		lost := publish(t, s.Reporter("alpha", "1"), "lost", "info")
		reopened, err := NewService(root, nil)
		require.NoError(t, err)
		require.NotContains(t, titles(reopened.Snapshot()), "lost")
		require.Greater(t, reopened.Snapshot().Revision, lost.Revision)
	})
}

func TestManyReadMarksAreOneWrite(t *testing.T) {
	s, root := newActionBaselineService(t)
	ids := append(fillHistory(s, "native:alpha", 99, stateFailed, ""), endedTask(t, s, "native:alpha", "last", stateFailed))
	writes := countWrites(s, root)
	var changes []Change
	watchActionBaseline(t, s, func(_ string, change Change) { changes = append(changes, change) })
	require.NoError(t, s.markRead(append(ids, ids[0], "gone")))
	require.EqualValues(t, 1, writes.Load())
	require.Len(t, changes, 1)
	require.Len(t, changes[0].Records, 100)
	for _, record := range readActionBaselineSnapshot(t, root).Records {
		require.True(t, record.Visibility.Read)
	}
	require.NoError(t, s.markRead(ids))
	require.EqualValues(t, 1, writes.Load(), "nothing is written for what was read")

	unread := endedTask(t, s, "native:alpha", "one more", stateFailed)
	before := s.Snapshot()
	s.state.Revision = math.MaxUint64
	require.Error(t, s.markRead([]string{unread}))
	s.state.Revision = before.Revision
	require.Equal(t, before, s.Snapshot(), "a write that failed marks nothing")
}

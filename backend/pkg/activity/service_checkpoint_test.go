package activity

import (
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

const checkpointOwner = "native:alpha"

func reportStep(t *testing.T, s *Service, id, title string) sdk.Record {
	t.Helper()
	r, err := s.ReportOwnedTask(checkpointOwner, sdk.ReportTaskRequest{ID: id, Presentation: taskSpec(title).Presentation})
	return mustRecord(t, r, err)
}

func diskTitle(t *testing.T, root *appstate.ScopedRoot, id string) string {
	t.Helper()
	return actionBaselineRecord(t, readActionBaselineSnapshot(t, root), id).Presentation.Title
}

func TestProgressIsWrittenByACheckpointAndEveryStateAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		began, err := s.BeginOwnedTask(checkpointOwner, taskSpec("work"), nil)
		mustRecord(t, began, err)
		reportStep(t, s, began.ID, "running")
		require.Equal(t, "running", diskTitle(t, root, began.ID), "a change of state waits for no checkpoint")

		var writes atomic.Int32
		s.root = &actionBaselineCommitStore{ScopedRoot: root, replaced: func() { writes.Add(1) }}
		var published []Change
		watchActionBaseline(t, s, func(_ string, change Change) { published = append(published, change) })
		for _, title := range []string{"first", "second", "third"} {
			reportStep(t, s, began.ID, title)
			advanceActionTimers(time.Second)
		}
		require.Len(t, published, 3, "progress is published when it is reported")
		advanceActionTimers(checkpointInterval - 3*time.Second - time.Millisecond)
		require.Zero(t, writes.Load())
		advanceActionTimers(time.Millisecond)
		require.EqualValues(t, 1, writes.Load(), "the interval runs from the first report that waits")
		require.Equal(t, "third", diskTitle(t, root, began.ID))

		reportStep(t, s, began.ID, "last")
		_, err = s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: began.ID, State: stateSucceeded})
		require.NoError(t, err)
		require.EqualValues(t, 2, writes.Load())
		require.Equal(t, "last", diskTitle(t, root, began.ID), "a written change takes the waiting progress with it")
		advanceActionTimers(2 * checkpointInterval)
		require.EqualValues(t, 2, writes.Load(), "nothing waits after the end")
	})
}

func TestACrashBetweenTwoCheckpointsLosesOnlyTheLastProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		began, err := s.BeginOwnedTask(checkpointOwner, taskSpec("work"), nil)
		mustRecord(t, began, err)
		reportStep(t, s, began.ID, "running")
		reportStep(t, s, began.ID, "written")
		advanceActionTimers(checkpointInterval)
		var seen sdk.Record
		for range 10 {
			seen = reportStep(t, s, began.ID, "lost")
		}

		// The first host is never shut down.
		reopened, err := NewService(root, nil)
		require.NoError(t, err)
		require.Nil(t, reopened.LoadFailure())
		snapshot := reopened.Snapshot()
		recovered := actionBaselineRecord(t, snapshot, began.ID)
		require.Equal(t, stateUnknown, recovered.Task.State)
		require.Equal(t, observationLost, recovered.Task.UnknownReason)
		require.NotEmpty(t, recovered.FinishedAt)
		require.Equal(t, "written", recovered.Presentation.Title)
		require.Greater(t, recovered.Revision, seen.Revision, "a page that saw the lost progress would keep it over the outcome")
		require.GreaterOrEqual(t, snapshot.Revision, recovered.Revision)
	})
}

func TestAFailedCheckpointKeepsTheProgressAndIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, root := newActionBaselineService(t)
		began, err := s.BeginOwnedTask(checkpointOwner, taskSpec("work"), nil)
		mustRecord(t, began, err)
		reportStep(t, s, began.ID, "running")
		want := reportStep(t, s, began.ID, "kept")

		restore := obstructActionProgressStore(t, root)
		advanceActionTimers(checkpointInterval)
		restore()
		require.Equal(t, "running", diskTitle(t, root, began.ID))
		current, err := s.CurrentOwnedTask(checkpointOwner, began.ID)
		require.NoError(t, err)
		require.Equal(t, want, current)

		advanceActionTimers(checkpointInterval)
		require.Equal(t, "kept", diskTitle(t, root, began.ID))
	})
}

func TestProgressIsWrittenAtOnceWhenTooManyRevisionsWait(t *testing.T) {
	s, root := newActionBaselineService(t)
	began := beginWork(t, s, "work")
	reportStep(t, s, began.ID, "running")
	s.state.Revision = s.writtenRevision + maxUnwrittenRevisions - 1
	reportStep(t, s, began.ID, "waits")
	require.Equal(t, "running", diskTitle(t, root, began.ID))
	reportStep(t, s, began.ID, "written")
	require.Equal(t, "written", diskTitle(t, root, began.ID))
}

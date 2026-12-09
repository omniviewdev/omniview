package resource

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// A clearing that failed because of something that goes away, a locked file or a slow disk, is tried again by the loop on its own, after a wait that grows
// and is capped, and not only when a person presses Retry or at the next look, ten minutes away.

func TestTheWaitBeforeAClearingIsTriedAgainDoublesFromFifteenSecondsAndNeverPassesFiveMinutes(t *testing.T) {
	want := map[int]time.Duration{
		0:  15 * time.Second,
		1:  15 * time.Second,
		2:  30 * time.Second,
		3:  time.Minute,
		4:  2 * time.Minute,
		5:  4 * time.Minute,
		6:  5 * time.Minute,
		60: 5 * time.Minute,
	}
	for failed, wait := range want {
		assert.Equal(t, wait, clearRetryDelay(failed), "after %d failed looks", failed)
	}
}

// startLoop starts the loop that maintains the history, with its first look on the clock. A choice wakes the loop, and a wake made before the loop starts
// is taken at once: the loop looks without the test firing anything, and the wait it registered with the clock for its first look stays there beside
// the next one. How many waits the clock holds then depends on how soon the test looks, and the test cannot tell which of them is the loop's, so the wake
// is taken out before the start and the first wait is the only one.
func (r *clearRig) startLoop(t *testing.T) {
	t.Helper()
	select {
	case <-r.service.maintenance.wake:
	default:
	}
	require.NoError(t, r.service.ServiceStartup(context.Background(), application.ServiceOptions{}))
}

func TestTheLoopTriesAClearingThatFailedAgainOnItsOwnAfterAGrowingWaitAndItEndsWhenAStepSucceeds(t *testing.T) {
	rig := newClearRigOf(t)
	rig.history.usage = graphhistory.Usage{UsedBytes: 1}
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	locked := errors.New("the file is locked")
	rig.history.pushClear(clearStep{err: locked}, clearStep{err: locked}, clearStep{err: locked}, clearStep{result: graphhistory.ClearResult{Removed: 5, More: false}})
	rig.startLoop(t)
	ctx := context.Background()
	look := func(n int) {
		require.Eventually(t, func() bool { return rig.clock.waiting() == 1 }, 10*time.Second, time.Millisecond, "the loop waits for its next look")
		rig.clock.fire()
		require.Eventually(t, func() bool { return len(rig.clock.delaysSoFar()) == n+1 }, 10*time.Second, time.Millisecond, "and looks, and waits again")
	}

	look(1)
	listed, err := rig.service.ListClearable(ctx)
	require.NoError(t, err)
	assert.Equal(t, GraphHistoryClearing, listed[0].State)
	assert.Equal(t, GraphHistoryRemovalFailed, listed[0].Failure, "the row says paused: the last look failed")
	assert.False(t, listed[0].Stoppable, "after one failed look there is nothing to stop yet")

	look(2)
	listed, _ = rig.service.ListClearable(ctx)
	assert.False(t, listed[0].Stoppable, "nor after two")

	look(3)
	listed, _ = rig.service.ListClearable(ctx)
	assert.True(t, listed[0].Stoppable, "a person may stop it after the same three failed looks as when only Retry asked, though nobody pressed it")

	look(4)
	assert.Equal(t, []time.Duration{graphHistoryFirstLook, 15 * time.Second, 30 * time.Second, time.Minute, graphHistoryLookEvery}, rig.clock.delaysSoFar(),
		"the loop looked at its first look, and then after 15 s, 30 s and a minute, and again at its own pace once the clearing ended")
	held := rig.state(t, "env-1")
	assert.Equal(t, GraphHistoryCleared, held.State, "it ended without Retry")
	assert.Empty(t, held.Failure)
	listed, _ = rig.service.ListClearable(ctx)
	assert.Equal(t, GraphHistoryCleared, listed[0].State, "and the row says cleared, and not paused")
	require.NoError(t, rig.service.ServiceShutdown())
}

func TestTheLoopTriesAClearingAgainOnItsOwnWhileTheHistoryCannotBeUsedAndStopsWhenItCan(t *testing.T) {
	rig := newClearRigOf(t)
	rig.history.usage = graphhistory.Usage{UsedBytes: 1}
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.info = func() (graphhistory.Info, error) {
		return graphhistory.Info{Available: false, Reason: graphhistory.ReasonFile}, nil
	}
	rig.startLoop(t)
	require.Eventually(t, func() bool { return rig.clock.waiting() == 1 }, 10*time.Second, time.Millisecond)

	rig.clock.fire()
	require.Eventually(t, func() bool { return len(rig.clock.delaysSoFar()) == 2 }, 10*time.Second, time.Millisecond)
	assert.Equal(t, []time.Duration{graphHistoryFirstLook, 15 * time.Second}, rig.clock.delaysSoFar(), "the look found the history unavailable, and the loop looks again soon")
	assert.Empty(t, rig.history.clearRequests(), "and asked it to delete nothing")

	rig.history.info = func() (graphhistory.Info, error) { return graphhistory.Info{Available: true}, nil }
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 3, More: false}})
	require.Eventually(t, func() bool { return rig.clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	rig.clock.fire()
	require.Eventually(t, func() bool { return len(rig.clock.delaysSoFar()) == 3 }, 10*time.Second, time.Millisecond)

	assert.Equal(t, GraphHistoryCleared, rig.state(t, "env-1").State, "the cause went away, and the clearing went on without Retry")
	assert.Equal(t, graphHistoryLookEvery, rig.clock.delaysSoFar()[2], "and the loop is back at its own pace")
	require.NoError(t, rig.service.ServiceShutdown())
}

package actions

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// fencedAt answers a pass whose member at i is refused by its fence.
func fencedAt(r *batchFixRig, i int, refusal error) FixPass {
	return func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
		members, left, err := r.pass(ctx, approved)
		members[i].Run.Fence = func(context.Context) error { return refusal }
		return members, left, err
	}
}

// Another person did what the run was to do: that is no failure of the run, whose own writes were all made.
func TestAFindingThatNeedsNoWriteAnyMoreIsNoFailure(t *testing.T) {
	for why, words := range map[string]string{
		ClearedFix: "2 fixed, 1 already done. Already done, two: The check does not fire on it now.",
		GoneFix:    "2 fixed, 1 gone. Gone, two: The object is gone.",
	} {
		t.Run(why, func(t *testing.T) {
			r := newBatchFixRig(t, "one", "two", "three")

			outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, fencedAt(r, 1, SettledFix(why)), FixesBeside{})

			require.NoError(t, err)
			assert.Equal(t, 2, r.plugin.writes)
			state, message := batchRecord(t, r, outcome.Record)
			assert.Equal(t, string(sdkaction.OutcomeSucceeded), state)
			assert.Equal(t, words, message)
			assert.True(t, outcome.Done)
			assert.Equal(t, sdkaction.EventCancelled, r.ended["two"], "nothing was run for it")
			state, message = batchRecord(t, r, r.began["two"])
			assert.Equal(t, string(sdkaction.OutcomeCancelled), state)
			assert.Equal(t, why+" Nothing was written.", message)
		})
	}
}

// The second dry run may find the same: the person is asked again without it, and it still turns nothing red.
func TestAFindingThatWasSettledBeforeTheWritesDoesNotTurnTheRunRed(t *testing.T) {
	r := newBatchFixRig(t, "one")
	reference := r.member("two").Request.Reference
	r.left = []FixSkipped{{Reference: reference, Reason: ClearedFix}}

	outcome, err := r.run()

	require.NoError(t, err)
	state, message := batchRecord(t, r, outcome.Record)
	assert.Equal(t, string(sdkaction.OutcomeSucceeded), state)
	assert.Equal(t, "1 fixed, 1 already done. Already done, two: The check does not fire on it now.", message)
	assert.True(t, outcome.Done)
}

func TestARunThatLeftSomethingUnfixedIsNotDone(t *testing.T) {
	r := newBatchFixRig(t, "one", "two")

	outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, fencedAt(r, 1, resourcev2.NewError("CONFLICT", "It changed while you were asked.")), FixesBeside{})

	require.NoError(t, err)
	state, message := batchRecord(t, r, outcome.Record)
	assert.Equal(t, string(sdkaction.OutcomeFailed), state)
	assert.Contains(t, message, "1 fixed, 1 failed.")
	assert.False(t, outcome.Done)
}

// runsOfSeveral are the records of the questions about several, the first first.
func runsOfSeveral(r *batchFixRig) []sdkactivity.Record {
	var runs []sdkactivity.Record
	for _, row := range r.service.Snapshot().Records {
		if row.ParentID == "" {
			runs = append(runs, row.Record)
		}
	}
	slices.SortFunc(runs, func(a, b sdkactivity.Record) int { return strings.Compare(a.CreatedAt, b.CreatedAt) })
	return runs
}

// The yes is told before what is made again after it: until then the run reads as one that nobody answered.
func TestTheYesIsMarkedBeforeWhatIsMadeAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBatchFixRig(t, "one", "two")
		var approvals []bool
		var states []string
		passes := 0
		pass := func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
			passes++
			approvals = append(approvals, approved)
			if approved {
				// The activity gathers what is told within a short time.
				time.Sleep(time.Second)
				asked := runsOfSeveral(r)
				states = append(states, asked[len(asked)-1].Task.State)
			}
			if passes == 2 {
				// It moved while the person was asked: they are asked again.
				r.left = []FixSkipped{{Reference: r.member("two").Request.Reference, Reason: "It changed."}}
				r.ids = []string{"one"}
			}
			return r.pass(ctx, approved)
		}

		outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass, FixesBeside{})

		require.NoError(t, err)
		assert.Equal(t, []bool{false, true, false, true}, approvals)
		assert.Equal(t, []string{"running", "running"}, states)
		require.Len(t, r.asked, 2)
		assert.Equal(t, 1, r.plugin.writes)
		// The run of the first question ends without a word against it, though its yes was marked.
		runs := runsOfSeveral(r)
		require.Len(t, runs, 2)
		assert.Equal(t, outcome.Record, runs[1].ID)
		assert.Equal(t, string(sdkaction.OutcomeCancelled), runs[0].Task.State)
		assert.Equal(t, "The plan changed. It was asked again.", runs[0].Presentation.Message)
		require.NoError(t, r.hub.ShutdownActions(context.Background()))
	})
}

// The window closes while the first write is made: the yes was to all of them.
func TestTheFixesOutliveTheWindowThatAsked(t *testing.T) {
	r := newBatchFixRig(t, "one", "two", "three")
	windows := newTestWindows(t)
	r.window = windows.caller(1)
	r.discover(r.window, t)
	var written []string
	r.plugin.run = func(_ context.Context, request resourcev2.ActionRequest) {
		written = append(written, request.Reference.Address.ID)
		windows.closeWindow(1)
	}

	outcome, err := r.run()

	require.NoError(t, err)
	assert.Equal(t, []string{"one", "two", "three"}, written)
	assert.True(t, outcome.Done)
	_, message := batchRecord(t, r, outcome.Record)
	assert.Equal(t, "3 fixed.", message)
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

// The call ends alone where a window is reloaded.
func TestTheFixesOutliveTheCallThatAsked(t *testing.T) {
	r := newBatchFixRig(t, "one", "two", "three")
	call, leave := context.WithCancel(r.window)
	defer leave()
	r.plugin.run = func(context.Context, resourcev2.ActionRequest) { leave() }

	outcome, err := r.hub.RunFixes(call, pipelineGuardPlugin, r.pass, FixesBeside{})

	require.NoError(t, err)
	assert.Equal(t, 3, r.plugin.writes)
	_, message := batchRecord(t, r, outcome.Record)
	assert.Equal(t, "3 fixed.", message)
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

// What is made again after the yes is another plan, and the window that would be asked about it is gone: nothing is written, and nothing failed.
func TestAPlanThatMovedAfterItsWindowClosedIsNotAskedAndNoFailure(t *testing.T) {
	// The call may end a moment after its window.
	for _, ended := range []bool{true, false} {
		t.Run(fmt.Sprintf("its call ended %t", ended), func(t *testing.T) { testAPlanThatMovedAfterItsWindowClosed(t, ended) })
	}
}

func testAPlanThatMovedAfterItsWindowClosed(t *testing.T, ended bool) {
	t.Helper()
	r := newBatchFixRig(t, "one", "two")
	windows := newTestWindows(t)
	call, leave := context.WithCancel(windows.caller(1))
	defer leave()
	r.window = call
	r.discover(r.window, t)
	pass := func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
		if approved {
			windows.closeWindow(1)
			if ended {
				leave()
			}
			r.ids = []string{"one"}
		}
		return r.pass(ctx, approved)
	}

	outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, pass, FixesBeside{})

	require.Error(t, err)
	assert.Zero(t, r.plugin.writes)
	require.Len(t, runsOfSeveral(r), 1, "nobody is asked again")
	state, message := batchRecord(t, r, outcome.Record)
	assert.Equal(t, string(sdkaction.OutcomeCancelled), state)
	assert.Equal(t, "2 not tried. "+askerGone, message)
}

// The source is lost during the writes: nobody touched the rest, which are not tried, as the question said.
func TestWhatCanNoMoreBeCheckedIsNotTriedAndEndsTheWrites(t *testing.T) {
	r := newBatchFixRig(t, "one", "two", "three")

	outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, fencedAt(r, 1, ErrFixUnread), FixesBeside{})

	require.NoError(t, err)
	assert.Equal(t, 1, r.plugin.writes)
	assert.Equal(t, map[string]sdkaction.EventType{"one": sdkaction.EventComplete, "two": sdkaction.EventCancelled}, r.ended)
	_, message := batchRecord(t, r, outcome.Record)
	assert.Equal(t, "1 fixed, 2 not tried. The findings could not be checked any more, so the rest were not tried.", message)
}

// The time to make them again grows with the members: on a slow connection a yes to many would never hold.
func TestManyMembersHaveTheTimeToBeMadeAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newBatchFixRig(t, "one", "two", "three", "four", "five", "six", "seven", "eight")
		answer := r.plugin.preview
		r.plugin.preview = func(ctx context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
			time.Sleep(actionPreviewDeadline - time.Second)
			if err := ctx.Err(); err != nil {
				return sdkaction.Preview{}, err
			}
			return answer(ctx, request)
		}

		_, err := r.run()

		require.NoError(t, err)
		require.Len(t, r.asked, 1)
		assert.Equal(t, 8, r.plugin.writes)
		require.NoError(t, r.hub.ShutdownActions(context.Background()))
	})
}

// What to do about the findings beyond a question is said where it is asked, and not in the record of its run.
func TestTheRecordSaysWhatIsBesideInItsOwnWords(t *testing.T) {
	r := newBatchFixRig(t, "one")

	outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, r.pass, FixesBeside{Question: []string{"Choose it again."}, Record: []string{"5 more still fire."}})

	require.NoError(t, err)
	assert.Equal(t, []string{"Choose it again."}, r.asked[0].Planned.Dangers)
	assert.Equal(t, "1 fixed. 5 more still fire.", outcome.Message)
}

// The connection is replaced by another during a write: the yes was not to that one.
func TestAConnectionThatIsReplacedDuringTheWritesEndsThemAndSaysWhy(t *testing.T) {
	r := newBatchFixRig(t, "one", "two", "three")
	r.plugin.run = func(context.Context, resourcev2.ActionRequest) { r.catalog.Stamp.Epoch++ }

	outcome, err := r.run()

	require.NoError(t, err)
	assert.Equal(t, 1, r.plugin.writes)
	_, message := batchRecord(t, r, outcome.Record)
	assert.Contains(t, message, "not tried.")
	assert.Contains(t, message, "The connection or its plugin changed, so the rest were not tried.")
}

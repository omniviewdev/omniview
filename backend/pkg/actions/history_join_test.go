package actions

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The history of runs takes one sink, and more than one follows the runs that the host tracks: the graph's record of them, and the resource service, which refreshes the sources that
// read what a run changed. JoinRunHistories makes one sink of several.

func TestJoinedRunHistoriesObserveEachRunAndAHistoryThatDoesNotObserveItIsLeftOut(t *testing.T) {
	rig := newAutomationRig(t, nil, automationAuthorizer(), WithAutomation(&countedApprover{approved: true}))
	first, second := newTestRunHistory(), newTestRunHistory()
	declining := testRunHistoryFunc(func(context.Context, RunStart) RunObserver { return nil })
	rig.hub.SetRecorder(NewRecorder(rig.service, nil, JoinRunHistories(first, nil, declining, second)))
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())

	_, err := rig.hub.Action(ctx, pipelineGuardPlugin, rig.request)
	require.NoError(t, err)
	rows := rig.service.Snapshot().Records
	require.Len(t, rows, 1)
	for _, history := range []*testRunHistory{first, second} {
		require.Len(t, history.starts, 1, "each history was asked to bind the run")
		start := <-history.starts
		require.Equal(t, rows[0].ID, start.RunID)
		history.requireEnd(t, start.RunID, sdkaction.OutcomeSucceeded)
	}
}

func TestJoinedRunHistoriesAreToldARunThatWasRefusedAsEachOfThemIsTold(t *testing.T) {
	rig := newAutomationRig(t, nil, automationAuthorizer(), WithAutomation(&countedApprover{approved: false}))
	first, second := newTestRunHistory(), newTestRunHistory()
	rig.hub.SetRecorder(NewRecorder(rig.service, nil, JoinRunHistories(first, second)))
	ctx := automationCaller(t)

	_, err := rig.hub.Action(ctx, pipelineGuardPlugin, rig.request)
	requirePipelineCode(t, err, "DECLINED")
	require.Zero(t, rig.provider.dispatches.Load())
	for _, history := range []*testRunHistory{first, second} {
		start := <-history.starts
		history.requireEnd(t, start.RunID, sdkaction.OutcomeDenied)
	}
}

// recordedRun is an observer that notes what it was told.
type recordedRun struct {
	mu         sync.Mutex
	frames     int
	outcomes   []sdkaction.Outcome
	reserved   []sdkaction.Outcome
	references []resourcev2.ResourceReference
}

func (r *recordedRun) Affected(*sdkaction.AffectedFrame) {
	r.mu.Lock()
	r.frames++
	r.mu.Unlock()
}

func (r *recordedRun) Finish(outcome sdkaction.Outcome) {
	r.mu.Lock()
	r.outcomes = append(r.outcomes, outcome)
	r.mu.Unlock()
}

func (r *recordedRun) ReserveFinish(outcome sdkaction.Outcome) {
	r.mu.Lock()
	r.reserved = append(r.reserved, outcome)
	r.mu.Unlock()
}

func (r *recordedRun) BindResultReference(reference resourcev2.ResourceReference) {
	r.mu.Lock()
	r.references = append(r.references, reference)
	r.mu.Unlock()
}

// plainRun has the two methods that every observer has, and none of the optional ones.
type plainRun struct{ frames, outcomes int }

func (r *plainRun) Affected(*sdkaction.AffectedFrame) { r.frames++ }
func (r *plainRun) Finish(sdkaction.Outcome)          { r.outcomes++ }

func TestAJoinedObserverTellsEachObserverEachFrameAndTheEndAndTheOptionalPartsReachOnlyTheObserversThatHaveThem(t *testing.T) {
	full, other := &recordedRun{}, &recordedRun{}
	plain := &plainRun{}
	history := JoinRunHistories(
		testRunHistoryFunc(func(context.Context, RunStart) RunObserver { return full }),
		testRunHistoryFunc(func(context.Context, RunStart) RunObserver { return plain }),
		testRunHistoryFunc(func(context.Context, RunStart) RunObserver { return other }),
	)
	observer := history.BindActionRun(t.Context(), RunStart{})
	require.NotNil(t, observer)

	observer.Affected(&sdkaction.AffectedFrame{})
	observer.Affected(&sdkaction.AffectedFrame{})
	reserver, ok := observer.(runFinishReserver)
	require.True(t, ok, "the joined observer passes on the reservation of an outcome")
	reserver.ReserveFinish(sdkaction.OutcomeSucceeded)
	binder, ok := observer.(runResultReferenceBinder)
	require.True(t, ok, "and the reference of a result")
	reference := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{ID: "web-1"}}
	binder.BindResultReference(reference)
	observer.Finish(sdkaction.OutcomeSucceeded)

	for _, run := range []*recordedRun{full, other} {
		require.Equal(t, 2, run.frames)
		require.Equal(t, []sdkaction.Outcome{sdkaction.OutcomeSucceeded}, run.reserved)
		require.Equal(t, []resourcev2.ResourceReference{reference}, run.references)
		require.Equal(t, []sdkaction.Outcome{sdkaction.OutcomeSucceeded}, run.outcomes)
	}
	require.Equal(t, &plainRun{frames: 2, outcomes: 1}, plain, "an observer that has no optional part is told the frames and the end, and the rest is not asked of it")
}

func TestJoinedRunHistoriesAreWhatTheirMembersBind(t *testing.T) {
	require.Nil(t, JoinRunHistories(), "no history is no sink")
	require.Nil(t, JoinRunHistories(nil, nil))
	one := newTestRunHistory()
	require.Same(t, one, JoinRunHistories(nil, one), "one history is that history")

	run := &plainRun{}
	declining := testRunHistoryFunc(func(context.Context, RunStart) RunObserver { return nil })
	binding := testRunHistoryFunc(func(context.Context, RunStart) RunObserver { return run })
	require.Nil(t, JoinRunHistories(declining, declining).BindActionRun(t.Context(), RunStart{}), "a run that no history observes has no observer")
	require.Same(t, run, JoinRunHistories(declining, binding).BindActionRun(t.Context(), RunStart{}), "a run that one history observes has that observer, with nothing around it")
}

func TestARunThatWasNotDispatchedChangedItsTargetNoMoreThanOneThatNeverRan(t *testing.T) {
	for _, outcome := range []sdkaction.Outcome{sdkaction.OutcomeSucceeded, sdkaction.OutcomeFailed, sdkaction.OutcomeCancelled, sdkaction.OutcomeUnknown} {
		require.True(t, Dispatched(outcome), "a run that ended %s asked the provider to act", outcome)
	}
	for _, outcome := range []sdkaction.Outcome{sdkaction.OutcomeDenied, runOutcomeSkipped} {
		require.False(t, Dispatched(outcome), "a run that ended %s did not", outcome)
	}
}

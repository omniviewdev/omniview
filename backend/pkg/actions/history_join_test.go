package actions

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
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

func drainJoinedHistory(t *testing.T, history RunHistory) {
	t.Helper()
	joined, ok := history.(*joinedRunHistory)
	require.True(t, ok)
	require.NoError(t, joined.drain(t.Context()))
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
	drainJoinedHistory(t, history)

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
	history := JoinRunHistories(declining, binding)
	history.BindActionRun(t.Context(), RunStart{}).Finish(sdkaction.OutcomeSucceeded)
	drainJoinedHistory(t, history)
	require.Equal(t, 1, run.outcomes)
}

func TestRunDispatchEvidenceDistinguishesConsentFailureFromProviderCall(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outcome sdkaction.Outcome
	}{
		{"cancel", sdkaction.OutcomeCancelled},
		{"timeout", sdkaction.OutcomeFailed},
		{"called", sdkaction.OutcomeSucceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				held := heldApprover{asked: make(chan struct{})}
				approval := WithAutomation(held)
				if tc.name == "called" {
					approval = WithAutomation(&countedApprover{approved: true})
				}
				rig := newAutomationRig(t, nil, automationAuthorizer(), approval)
				history := newTestRunHistory()
				rig.hub.SetRecorder(NewRecorder(rig.service, nil, history))
				ctx, cancel := context.WithCancel(automationCaller(t))
				defer cancel()
				done := make(chan error, 1)
				go func() {
					_, err := rig.hub.Action(ctx, pipelineGuardPlugin, rig.request)
					done <- err
				}()
				if tc.name == "called" {
					require.NoError(t, <-done)
				} else {
					<-held.asked
					if tc.name == "cancel" {
						cancel()
					} else {
						time.Sleep(confirmationTimeout)
					}
					require.Error(t, <-done)
				}
				start := <-history.starts
				require.Equal(t, testFinishedRun{id: start.RunID, outcome: tc.outcome}, <-history.ends)
				require.Len(t, rig.service.Snapshot().Records, 1)
				require.NotNil(t, start.Dispatched)
				require.Equal(t, tc.name == "called", start.Dispatched())
				require.Equal(t, rig.provider.dispatches.Load() != 0, start.Dispatched())
			})
		})
	}
}

type historyWarningHost struct {
	Host
	warnings int
}

func (h *historyWarningHost) Log(_ context.Context, level logging.Level, _ string, _ ...logging.Field) {
	if level == logging.LevelWarn {
		h.warnings++
	}
}

func TestJoinedRunHistoryFullLaneNeverBlocksBegin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newRegistryFixture(t, 1, 1)
		fixture.list[0].Effect = sdkaction.EffectWrite
		request := pipelineGuardRequest(fixture)
		request.ExpectedDescriptor = &fixture.list[0]
		host := new(historyWarningHost)
		diagnostic := new(actionDiagnostic)
		diagnostic.host = host
		ctx := context.WithValue(batchRecorderTestContext(t, request), actionDiagnosticKey{}, diagnostic)
		slow, other := &recordedRun{}, newTestRunHistory()
		binds := 0
		history, ok := JoinRunHistories(
			testRunHistoryFunc(func(context.Context, RunStart) RunObserver {
				binds++
				return slow
			}),
			testRunHistoryFunc(func(ctx context.Context, start RunStart) RunObserver {
				if start.PluginID == pipelineGuardPlugin {
					return other.BindActionRun(ctx, start)
				}
				return nil
			}),
		).(*joinedRunHistory)
		require.True(t, ok)
		recorder := NewRecorder(newRecorderTestService(t), nil, history)
		held := make([]RunObserver, hostactivity.MaxNonterminalActivities)
		for cycle := 1; cycle <= 2; cycle++ {
			for i := range held {
				held[i] = history.BindActionRun(ctx, RunStart{})
				require.NotNil(t, held[i], "the lane must hold every non-terminal activity")
			}
			for range 2 {
				run := beginWithoutWaiting(ctx, t, recorder, request)
				denyRecording(run, nil)
				synctest.Wait()
				require.Equal(t, run.ID(), (<-other.starts).RunID)
				require.Equal(t, testFinishedRun{id: run.ID(), outcome: sdkaction.OutcomeDenied}, <-other.ends)
			}
			require.Equal(t, cycle*len(held), binds, "a skipped sink must not create an orphan record")
			require.EqualValues(t, cycle*2, history.queues[0].skipped)
			require.Zero(t, history.queues[1].skipped)
			require.Equal(t, cycle, host.warnings, "one warning per saturation, rearmed after drain")
			for _, run := range held {
				run.Finish(sdkaction.OutcomeCancelled)
			}
			drainJoinedHistory(t, history)
			require.Len(t, slow.outcomes, cycle*len(held))
		}
	})
}

func beginWithoutWaiting(ctx context.Context, t *testing.T, recorder Recorder, request resourcev2.ActionRequest) Recording {
	t.Helper()
	var run Recording
	var err error
	done := make(chan struct{})
	go func() {
		run, err = recorder.Begin(ctx, pipelineGuardPlugin, request, nil, "")
		close(done)
	}()
	synctest.Wait()
	select {
	case <-done:
		require.NoError(t, err)
	default:
		t.Fatal("Begin waited for a full run history lane")
	}
	return run
}

func TestJoinedRunHistoryReturnsReservationsOnEveryTerminalPath(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect, fixture.list[0].Scope = sdkaction.EffectWrite, sdkaction.ScopeInstance
	var requests []resourcev2.ActionRequest
	for _, id := range []string{"success", "failed", "unknown", "cancelled", "denied", "skipped"} {
		request := recorderInstanceRequest(fixture, id, new(id))
		request.ExpectedDescriptor = &fixture.list[0]
		requests = append(requests, request)
	}
	observed := &recordedRun{}
	history, ok := JoinRunHistories(
		testRunHistoryFunc(func(context.Context, RunStart) RunObserver { return nil }),
		testRunHistoryFunc(func(context.Context, RunStart) RunObserver { return observed }),
	).(*joinedRunHistory)
	require.True(t, ok)
	service := newRecorderTestService(t)
	recorder, ok := NewRecorder(service, nil, history).(*nativeRecorder)
	require.True(t, ok)
	parent, children, err := recorder.beginBatch(batchRecorderTestContext(t, requests[0]), pipelineGuardPlugin, "Change", requests, nil)
	require.NoError(t, err)
	require.Empty(t, history.queues[0].slots, "declining a bind releases the reservation immediately")
	require.Len(t, history.queues[1].slots, len(children))
	for i, event := range []sdkaction.EventType{sdkaction.EventComplete, sdkaction.EventError, sdkaction.EventUnknown} {
		children[i].Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: event}})
	}
	children[3].Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: cancelledActionEvent()})
	denyRecording(children[4], nil)
	skipBatchRecording(children[5], sdkactivity.Presentation{})
	denyRecording(parent, nil)
	ctx, agent, err := NewAgentRecorder(service, history).Begin(t.Context(), access.Confirmation{
		PluginID: pipelineGuardPlugin, SessionID: agentTestSession, Effect: string(sdkaction.EffectWrite),
	})
	require.NoError(t, err)
	agent.BindEvidence(ctx, pipelineGuardPlugin, requests[0])
	require.NoError(t, agent.Finish(sdkaction.OutcomeSucceeded))
	require.NoError(t, agent.Finish(sdkaction.OutcomeFailed))
	drainJoinedHistory(t, history)
	require.Equal(t, []sdkaction.Outcome{
		sdkaction.OutcomeSucceeded, sdkaction.OutcomeFailed, sdkaction.OutcomeUnknown,
		sdkaction.OutcomeCancelled, sdkaction.OutcomeDenied, runOutcomeSkipped, sdkaction.OutcomeSucceeded,
	}, observed.outcomes)
	require.Empty(t, history.queues[1].slots)
}

func TestJoinedRunHistoryShutdownReleasesAbandonedReservations(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "normal", true: "deadline"}[expired], func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Effect = sdkaction.EffectWrite
			request := pipelineGuardRequest(fixture)
			request.ExpectedDescriptor = &fixture.list[0]
			hub, _, _ := newPipelineGuardHub(t, fixture, nil)
			first, second := newTestRunHistory(), newTestRunHistory()
			history, ok := JoinRunHistories(first, second).(*joinedRunHistory)
			require.True(t, ok)
			hub.SetRecorder(NewRecorder(newRecorderTestService(t), nil, history))
			run, err := hub.recorder.Begin(batchRecorderTestContext(t, request), pipelineGuardPlugin, request, nil, "")
			require.NoError(t, err)
			require.Len(t, history.queues[0].slots, 1)
			require.Len(t, history.queues[1].slots, 1)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if expired {
				cancel()
			}
			require.ErrorIs(t, hub.ShutdownActions(ctx), ctx.Err())
			require.Empty(t, history.queues[0].slots)
			require.Empty(t, history.queues[1].slots)
			denyRecording(run, nil) // A late terminal cannot consume a second reservation.
			drainJoinedHistory(t, history)
			require.Empty(t, first.ends)
			require.Empty(t, second.ends)
		})
	}
}

func TestJoinedRunHistorySlowFinishIsIndependentAndDrainsInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		block := make(chan struct{})
		var slow, fast []string
		lane := func(ids *[]string, wait bool) RunHistory {
			return testRunHistoryFunc(func(_ context.Context, start RunStart) RunObserver {
				return testRunObserver{finish: func(sdkaction.Outcome) {
					*ids = append(*ids, start.RunID)
					if wait {
						<-block
					}
				}}
			})
		}
		history := JoinRunHistories(lane(&slow, true), lane(&fast, false))
		done := make(chan struct{})
		go func() {
			defer close(done)
			for _, id := range []string{"first", "second"} {
				history.BindActionRun(t.Context(), RunStart{RunID: id}).Finish(sdkaction.OutcomeSucceeded)
			}
		}()
		synctest.Wait()
		select {
		case <-done:
		default:
			close(block)
			t.Fatal("a terminal observer blocked synchronous completion")
		}
		require.Equal(t, []string{"first"}, slow)
		require.Equal(t, []string{"first", "second"}, fast)
		close(block)
		drainJoinedHistory(t, history)
		require.Equal(t, fast, slow)
	})
}

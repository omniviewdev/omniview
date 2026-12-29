package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type mutationHistoryProbe struct {
	starts chan RunStart
	ends   chan mutationRunEnd
}

type mutationRunEnd struct {
	id      string
	outcome sdkaction.Outcome
}

type mutationHistoryObserver struct {
	id   string
	ends chan<- mutationRunEnd
}

func newMutationHistoryProbe() *mutationHistoryProbe {
	return &mutationHistoryProbe{starts: make(chan RunStart, 8), ends: make(chan mutationRunEnd, 8)}
}

func (p *mutationHistoryProbe) BindActionRun(_ context.Context, start RunStart) RunObserver {
	p.starts <- start
	return mutationHistoryObserver{id: start.RunID, ends: p.ends}
}

func (mutationHistoryObserver) Affected(*sdkaction.AffectedFrame) {}

func (o mutationHistoryObserver) Finish(outcome sdkaction.Outcome) {
	o.ends <- mutationRunEnd{id: o.id, outcome: outcome}
}

func (p *mutationHistoryProbe) requireChildren(t *testing.T, parentID, actionID string, expected map[string]sdkaction.Outcome) {
	t.Helper()
	starts := make(map[string]string, len(expected))
	for range expected {
		start := receiveConsentTest(t, p.starts)
		require.Equal(t, parentID, start.ParentID)
		require.Equal(t, actionID, start.Request.Action)
		require.NotNil(t, start.Request.Reference.Incarnation)
		require.Contains(t, expected, start.Request.Reference.Address.ID)
		starts[start.RunID] = start.Request.Reference.Address.ID
	}
	outcomes := make(map[string]sdkaction.Outcome, len(expected))
	for range expected {
		end := receiveConsentTest(t, p.ends)
		require.Contains(t, starts, end.id)
		outcomes[starts[end.id]] = end.outcome
	}
	require.Equal(t, expected, outcomes)
	require.Empty(t, p.starts, "aggregate batches do not invent a target")
	require.Empty(t, p.ends, "each child has one outcome")
}

// recordedEndOf closes ended once the run on the resource called id has its end recorded.
type recordedEndOf struct {
	RunHistory
	id    string
	ended chan struct{}
}

func (h recordedEndOf) BindActionRun(ctx context.Context, start RunStart) RunObserver {
	observer := h.RunHistory.BindActionRun(ctx, start)
	if start.Request.Reference.Address.ID != h.id {
		return observer
	}
	return closesOnFinish{RunObserver: observer, ended: h.ended}
}

type closesOnFinish struct {
	RunObserver
	ended chan struct{}
}

func (o closesOnFinish) Finish(outcome sdkaction.Outcome) {
	o.RunObserver.Finish(outcome)
	close(o.ended)
}

func TestShutdownSkipsOnlyUndispatchedBatchChildren(t *testing.T) {
	for _, tt := range []struct {
		name      string
		streaming bool
		deletion  bool
	}{
		{name: "unary", streaming: false, deletion: false},
		{name: "stream", streaming: true, deletion: false},
		{name: "delete", streaming: false, deletion: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			publishing, release := make(chan string, 2), make(chan struct{})
			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()
			f := newBulkTestFixtureWithChanges(t, 2, tt.streaming, nil, func(change hostactivity.Change) {
				for _, record := range change.Records {
					if record.ParentID != "" && record.Task != nil && record.Task.State == string(sdkaction.OutcomeSucceeded) {
						publishing <- record.ID
						<-release
					}
				}
			})
			f.approve()
			history := newMutationHistoryProbe()
			f.hub.SetRecorder(NewRecorder(f.activity, nil, history))
			dispatches := make(chan string, 2)
			f.provider.unary = func(_ context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
				dispatches <- request.Reference.Address.ID
				return resourcev2.Value{Kind: "null"}, nil
			}
			f.provider.stream = func(_ context.Context, request resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
				dispatches <- request.Reference.Address.ID
				out <- actionStreamEvent{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil}
				out <- actionStreamEvent{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
				return nil
			}
			done := make(chan error, 1)
			go func() {
				if tt.deletion {
					done <- runShutdownDeleteBatch(f, dispatches)
					return
				}
				_, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
				done <- err
			}()

			first := receiveConsentTest(t, history.starts)
			later := receiveConsentTest(t, history.starts)
			require.Equal(t, first.RunID, receiveConsentTest(t, publishing))
			require.Equal(t, first.Request.Reference.Address.ID, receiveConsentTest(t, dispatches))
			require.NotNil(t, first.RevokedOutcome)
			require.NotNil(t, later.RevokedOutcome)
			require.Empty(t, later.RevokedOutcome())

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			drained := make(chan error, 1)
			go func() { drained <- f.hub.ShutdownActions(ctx) }()
			receiveConsentTest(t, f.hub.consentLifetime.Done())
			cancel()
			require.ErrorIs(t, receiveConsentTest(t, drained), context.Canceled)
			require.Empty(t, history.ends, "the first activity publication is still blocked")
			require.Empty(t, first.RevokedOutcome(), "the first child actually crossed its gate")
			require.Equal(t, runOutcomeSkipped, later.RevokedOutcome(), "history may close before the next child is observed")

			unblock()
			require.NoError(t, receiveConsentTest(t, done))
			require.Equal(t, mutationRunEnd{id: first.RunID, outcome: sdkaction.OutcomeSucceeded}, receiveConsentTest(t, history.ends))
			require.Equal(t, mutationRunEnd{id: later.RunID, outcome: runOutcomeSkipped}, receiveConsentTest(t, history.ends))
			require.Empty(t, dispatches, "shutdown did not send the later child")
		})
	}
}

func runShutdownDeleteBatch(f bulkTestFixture, dispatches chan<- string) error {
	input := DeleteBatchRequest{
		Route: f.input.Requests[0].Route, Targets: make([]DeleteBatchTarget, len(f.input.Requests)),
		Token: strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString(),
	}
	for i, request := range f.input.Requests {
		input.Targets[i] = DeleteBatchTarget{Reference: request.Reference}
	}
	_, err := f.hub.RunNativeDeleteBatch(f.ctx, pipelineGuardPlugin, input, func(ctx context.Context, requests []resourcev2.MutationRequest) (NativeDeletePlan, error) {
		lifetime, release := context.WithCancel(f.ctx)
		return NativeDeletePlan{
			Context: ctx, Lifetime: lifetime, Generation: "generation", Digest: "descriptor", Revision: 1,
			Evidence: make([]*DeleteEvidence, len(requests)), Recheck: recheckUnchanged, Release: release,
			Dispatch: func(ctx context.Context, request resourcev2.MutationRequest, gate DeleteDispatchGate) (resourcev2.ResourceReference, error) {
				target := referenceInvocation(pipelineGuardPlugin, request.Route, request.Reference)
				target.Action = request.Operation
				child, err := f.hub.host.Admit(ctx, "resource.Mutate", target)
				if err != nil {
					return resourcev2.ResourceReference{}, err
				}
				// The later one is still before its gate when the host is told to stop.
				if request.Reference.Address.ID == f.input.Requests[1].Reference.Address.ID {
					<-f.hub.consentLifetime.Done()
				}
				if err = gate(child, func() error { return invocation.Recheck(child) }); err != nil {
					return resourcev2.ResourceReference{}, err
				}
				dispatches <- request.Reference.Address.ID
				return request.Reference, nil
			},
		}, nil
	})
	return err
}

func TestNativeDeleteBatchPersistsSkippedTimeoutDiagnosis(t *testing.T) {
	const plugin = "p1"
	const secret = "private-delete-credential"
	timeout := fmt.Errorf("Authorization: Bearer %s: %w", secret, context.DeadlineExceeded)
	root := appstate.NewTestService(t).RootDir()
	activity, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, activity.Shutdown()) })
	host := diagnosticHost{boundary: invocation.NewBoundary(nil)}
	hub := New(host, nil)
	history := newMutationHistoryProbe()
	ids := []string{"accepted", "pre-dispatch-timeout", "post-dispatch-timeout"}
	skippedRecorded := make(chan struct{})
	hub.SetRecorder(NewRecorder(activity, nil, recordedEndOf{RunHistory: history, id: ids[1], ended: skippedRecorded}))
	boundBeforeConsent := make(chan int, 1)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		boundBeforeConsent <- len(history.starts)
		return true, nil
	})))
	t.Cleanup(func() { stopBulkTestHub(hub) })

	input := DeleteBatchRequest{
		Route: resourcev2.AccessRoute{Connection: "conn-1"}, Targets: make([]DeleteBatchTarget, len(ids)),
		Token: strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString(),
	}
	for i, id := range ids {
		input.Targets[i] = DeleteBatchTarget{
			Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
				Provider: "provider", Authority: "authority", Type: "pods", ID: id,
				Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}},
			}, Incarnation: new("uid-" + id)},
		}
	}
	var batchID string
	// A DELETE with no answer stops what has not been sent, so this one answers only once the others are through: the first sent, and the second's own
	// failure recorded. Told of the silence while its preflight is still out, the second would rightly say "No answer" instead.
	var others sync.WaitGroup
	others.Add(1)
	// The targets are sent at once: what the dispatches note, they note under one lock.
	var noting sync.Mutex
	var dispatched []string
	childIDs := make(map[string]string, len(ids))
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	result, err := hub.RunNativeDeleteBatch(ctx, plugin, input, func(ctx context.Context, requests []resourcev2.MutationRequest) (NativeDeletePlan, error) {
		batch, _ := invocation.FromContext(ctx)
		batchID = batch.ID()
		lifetime, release := context.WithCancel(t.Context())
		return NativeDeletePlan{
			Context: ctx, Lifetime: lifetime, Generation: "generation", Digest: "descriptor", Revision: 1,
			Evidence: make([]*DeleteEvidence, len(requests)), Recheck: recheckUnchanged, Release: release,
			Dispatch: func(ctx context.Context, request resourcev2.MutationRequest, gate DeleteDispatchGate) (resourcev2.ResourceReference, error) {
				target := referenceInvocation(plugin, request.Route, request.Reference)
				target.Action = request.Operation
				child, admitErr := host.Admit(ctx, "resource.Mutate", target)
				if admitErr != nil {
					return resourcev2.ResourceReference{}, admitErr
				}
				admitted, _ := invocation.FromContext(child)
				id := request.Reference.Address.ID
				noting.Lock()
				childIDs[id] = admitted.ID()
				noting.Unlock()
				// The second child's native preflight fails before it reaches the write gate.
				if id != ids[1] {
					if gateErr := gate(child, func() error { return invocation.Recheck(child) }); gateErr != nil {
						host.Finish(child, &gateErr)
						return resourcev2.ResourceReference{}, gateErr
					}
					noting.Lock()
					dispatched = append(dispatched, id)
					noting.Unlock()
					if id != ids[2] {
						others.Done()
						return request.Reference, nil
					}
					others.Wait()
					<-skippedRecorded
				}
				timeoutErr := timeout
				host.Finish(child, &timeoutErr)
				return resourcev2.ResourceReference{}, timeoutErr
			},
		}, nil
	})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{ids[0], ids[2]}, dispatched)
	require.Len(t, result.Outcomes, len(ids))
	require.Equal(t, "accepted", result.Outcomes[0].Status)
	require.Equal(t, "skipped", result.Outcomes[1].Status)
	require.Equal(t, "uncertain", result.Outcomes[2].Status)
	require.Equal(t, len(ids), receiveConsentTest(t, boundBeforeConsent))
	history.requireChildren(t, result.Record.ID, DeleteActionID, map[string]sdkaction.Outcome{
		ids[0]: sdkaction.OutcomeSucceeded, ids[1]: runOutcomeSkipped, ids[2]: sdkaction.OutcomeUnknown,
	})

	// Reopen the store so these assertions read durable Operations records, not recorder memory.
	reopened, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Shutdown()) })
	require.Nil(t, reopened.LoadFailure())
	children := make(map[string]hostactivity.Record)
	for _, record := range reopened.Snapshot().Records {
		if record.ParentID == result.Record.ID && record.Source.Resource != nil {
			children[record.Source.Resource.Reference.Address.ID] = record
		}
	}
	require.Len(t, children, len(ids))
	require.Equal(t, string(sdkaction.OutcomeSucceeded), children[ids[0]].Task.State)
	for _, tc := range []struct {
		index   int
		skipped bool
		state   sdkaction.Outcome
		detail  string
	}{
		{index: 1, skipped: true, state: sdkaction.OutcomeCancelled, detail: "The operation exceeded its deadline."},
		{index: 2, skipped: false, state: sdkaction.OutcomeUnknown, detail: uncertainDeletion},
	} {
		id := ids[tc.index]
		outcome := result.Outcomes[tc.index]
		require.NotNil(t, outcome.Error, id)
		require.Equal(t, "TIMEOUT", outcome.Error.Code, id)
		require.Equal(t, tc.detail, outcome.Error.Detail, id)
		require.Equal(t, tc.skipped, outcome.Error.NotDispatched, id)
		require.NotEmpty(t, childIDs[id], id)
		require.Equal(t, childIDs[id], outcome.Error.RequestID, id)
		require.NotEqual(t, batchID, outcome.Error.RequestID, id)
		require.NotContains(t, outcome.Error.Error(), secret, id)

		record, ok := children[id]
		require.True(t, ok, id)
		require.NotEmpty(t, record.FinishedAt, id)
		require.Equal(t, tc.skipped, record.BatchSkipped, id)
		require.NotNil(t, record.Task, id)
		require.Equal(t, string(tc.state), record.Task.State, id)
		diagnosis := record.Presentation.Message + "\n" + record.Presentation.Details
		require.Contains(t, diagnosis, outcome.Error.Detail, id)
		require.Contains(t, diagnosis, outcome.Error.RequestID, id)
		wire, marshalErr := json.Marshal(record)
		require.NoError(t, marshalErr)
		require.NotContains(t, string(wire), secret, id)
	}
}

// recheckUnchanged is the reading after a yes of a plan whose targets show what they showed before it.
func recheckUnchanged(ctx context.Context, _ int) (DeleteRecheck, error) {
	return DeleteRecheck{Evidence: nil, Lost: nil}, invocation.Recheck(ctx)
}

// The host's stop closes the runs before a batch hears of it. A child that asks for its run in between was not refused: it was
// called off.
func TestABatchChildThatFindsTheRunsClosedByTheStopIsNotDenied(t *testing.T) {
	var f bulkTestFixture
	var stop sync.Once
	f = newBulkTestFixtureWithChanges(t, 2, false, nil, func(change hostactivity.Change) {
		for _, record := range change.Records {
			if record.ParentID != "" && record.Task != nil && record.Task.State == string(sdkaction.OutcomeSucceeded) {
				stop.Do(func() {
					// The runs close, and the batch's own context has not heard of it.
					go f.hub.runs.StopAll()
					assert.Eventually(t, func() bool {
						f.hub.runs.mu.Lock()
						defer f.hub.runs.mu.Unlock()
						return f.hub.runs.closed
					}, 30*time.Second, time.Millisecond)
				})
			}
		}
	})
	f.approve()
	history := newMutationHistoryProbe()
	f.hub.SetRecorder(NewRecorder(f.activity, nil, history))
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		return resourcev2.Value{Kind: "null"}, nil
	}
	_, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	require.NoError(t, err)
	first, later := receiveConsentTest(t, history.starts), receiveConsentTest(t, history.starts)
	require.Equal(t, mutationRunEnd{id: first.RunID, outcome: sdkaction.OutcomeSucceeded}, receiveConsentTest(t, history.ends))
	require.Equal(t, mutationRunEnd{id: later.RunID, outcome: runOutcomeSkipped}, receiveConsentTest(t, history.ends))
}

// The host may stop while a child is at any of its later checks, after its run was given.
func TestABatchChildThatTheStopFindsAtACheckIsNotDenied(t *testing.T) {
	for _, stream := range []bool{false, true} {
		// The policy is asked as the child is admitted, as it is made ready and right before it is sent.
		for check := int32(1); check <= 3; check++ {
			t.Run(fmt.Sprintf("stream=%v/check=%d", stream, check), func(t *testing.T) {
				var f bulkTestFixture
				var asked, sent atomic.Int32
				f = newBulkTestFixtureWithChanges(t, 2, stream, invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error {
					if sent.Load() == 1 && asked.Add(1) == check {
						// As ShutdownActions does, up to where Runs.stop cancels what is pending.
						f.hub.revokeConsent()
						f.hub.runs.mu.Lock()
						f.hub.runs.closed = true
						f.hub.runs.mu.Unlock()
					}
					return nil
				}), nil)
				f.approve()
				history := newMutationHistoryProbe()
				f.hub.SetRecorder(NewRecorder(f.activity, nil, history))
				f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
					sent.Add(1)
					return resourcev2.Value{Kind: "null"}, nil
				}
				f.provider.stream = func(_ context.Context, _ resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
					sent.Add(1)
					out <- actionStreamEvent{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil}
					out <- actionStreamEvent{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
					return nil
				}
				_, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
				require.NoError(t, err)
				first, later := receiveConsentTest(t, history.starts), receiveConsentTest(t, history.starts)
				require.Equal(t, mutationRunEnd{id: first.RunID, outcome: sdkaction.OutcomeSucceeded}, receiveConsentTest(t, history.ends))
				require.Equal(t, mutationRunEnd{id: later.RunID, outcome: runOutcomeSkipped}, receiveConsentTest(t, history.ends))
				require.EqualValues(t, 1, sent.Load())
			})
		}
	}
}

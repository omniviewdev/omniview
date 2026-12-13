package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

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
	hub.SetRecorder(NewRecorder(activity, nil))
	hub.SetBroker(NewBroker(pipelineConsentPresenter(func(context.Context, Confirmation) (bool, error) {
		return true, nil
	})))
	t.Cleanup(func() { stopBulkTestHub(hub) })

	ids := []string{"accepted", "pre-dispatch-timeout", "post-dispatch-timeout"}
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
			ExpectedRevision: new("revision-" + id),
		}
	}
	var batchID string
	var dispatched []string
	childIDs := make(map[string]string, len(ids))
	ctx := invocation.NewScope(invocation.TrustedUI).Context(t.Context())
	result, err := hub.RunNativeDeleteBatch(ctx, plugin, input, func(ctx context.Context, requests []resourcev2.MutationRequest) (NativeDeletePlan, error) {
		batch, _ := invocation.FromContext(ctx)
		batchID = batch.ID()
		lifetime, release := context.WithCancel(t.Context())
		return NativeDeletePlan{
			Lifetime: lifetime, Generation: "generation", Digest: "descriptor", Revision: 1,
			Evidence: make([]*DeleteEvidence, len(requests)), Recheck: invocation.Recheck, Release: release,
			Dispatch: func(ctx context.Context, request resourcev2.MutationRequest, gate DeleteDispatchGate) (resourcev2.ResourceReference, error) {
				target := referenceTarget(plugin, request.Route, request.Reference)
				target.Action = request.Operation
				child, admitErr := host.Admit(ctx, "resource.Mutate", target)
				if admitErr != nil {
					return resourcev2.ResourceReference{}, admitErr
				}
				admitted, _ := invocation.FromContext(child)
				id := request.Reference.Address.ID
				childIDs[id] = admitted.ID()
				// The second child's native preflight fails before it reaches the write gate.
				if id != ids[1] {
					if gateErr := gate(child, func() error { return invocation.Recheck(child) }); gateErr != nil {
						host.Finish(child, &gateErr)
						return resourcev2.ResourceReference{}, gateErr
					}
					dispatched = append(dispatched, id)
					if id != ids[2] {
						return request.Reference, nil
					}
				}
				timeoutErr := timeout
				host.Finish(child, &timeoutErr)
				return resourcev2.ResourceReference{}, timeoutErr
			},
		}, nil
	})
	require.NoError(t, err)
	require.Equal(t, []string{ids[0], ids[2]}, dispatched)
	require.Len(t, result.Outcomes, len(ids))
	require.Equal(t, "accepted", result.Outcomes[0].Status)
	require.Equal(t, "skipped", result.Outcomes[1].Status)
	require.Equal(t, "uncertain", result.Outcomes[2].Status)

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
	}{
		{index: 1, skipped: true, state: sdkaction.OutcomeCancelled},
		{index: 2, skipped: false, state: sdkaction.OutcomeUnknown},
	} {
		id := ids[tc.index]
		outcome := result.Outcomes[tc.index]
		require.NotNil(t, outcome.Error, id)
		require.Equal(t, "TIMEOUT", outcome.Error.Code, id)
		require.Equal(t, "The operation exceeded its deadline.", outcome.Error.Detail, id)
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

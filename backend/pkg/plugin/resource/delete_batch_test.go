package resource

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func nativeDeleteBatchRequest(t *testing.T, ctrl *controller, ids ...string) actions.DeleteBatchRequest {
	t.Helper()
	mutation := deleteConsentRequest(t, ctrl)
	input := actions.DeleteBatchRequest{Route: mutation.Route, Targets: make([]actions.DeleteBatchTarget, len(ids))}
	for i, id := range ids {
		reference := mutation.Reference
		reference.Address.ID = id
		reference.Incarnation = new("uid-" + id)
		input.Targets[i] = actions.DeleteBatchTarget{Reference: reference, ExpectedRevision: new("revision-" + id)}
	}
	return input
}

func batchDeleteRecord(request resourcev2.GetRequest) resourcev2.Record {
	a := request.Reference.Address
	record := canonicalTestRecord(a.Provider, a.Authority, a.Type, a.ID)
	record.Reference = request.Reference
	record.SourceRevision = new("revision-" + a.ID)
	return record
}

func TestNativeDeleteBatchConfirmsOneExactSetAndRecordsPartialOutcome(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	catalog := canonicalTestCatalog("native", "pods")
	catalog.Types[0].Facts = []resourcev2.FactField{
		{Name: "delete.propagation", Kind: resourcev2.FactKindString},
		{Name: "delete.finalizers", Kind: resourcev2.FactKindStrings},
		{Name: "delete.warnings", Kind: resourcev2.FactKindStrings},
	}
	catalog.Types[0].Links = []string{"delete.dependent"}
	provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil }
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		record := batchDeleteRecord(req)
		record.Body.Map["unrelated"] = resourcev2.Value{Kind: "string", String: "never render an entire source body"}
		if req.Reference.Address.ID == "one" {
			dependent := record.Reference
			dependent.Address.ID, dependent.Incarnation = "dependent", new("child-uid")
			record.Derived = &resourcev2.DerivedFacts{
				Facts: map[string]resourcev2.FactValue{
					"delete.propagation": resourcev2.StringFact("Foreground"),
					"delete.finalizers":  resourcev2.StringsFact([]string{"example.org/cleanup"}),
					"delete.warnings":    resourcev2.StringsFact([]string{"Cleanup can take time."}),
				},
				Parts: nil,
				Links: []resourcev2.DerivedLink{{Relation: "delete.dependent", Target: dependent, UID: "child-uid", Facts: nil}},
			}
		}
		return record, nil
	}
	var dispatches []resourcev2.MutationRequest
	var atFirstSend []sdkactivity.Record
	provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		if len(dispatches) == 0 {
			atFirstSend = activity.Snapshot().Records
		}
		dispatches = append(dispatches, req)
		if req.Reference.Address.ID == "two" {
			return resourcev2.Record{}, resourcev2.NewError("UNAVAILABLE", "The delete reply was lost.")
		}
		return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "one", "two", "three")
	presented := make(chan actions.Confirmation, 3)
	ctrl.SetBroker(actions.NewBroker(deleteConsentPresenter(func(_ context.Context, confirmation actions.Confirmation) (bool, error) {
		presented <- confirmation
		return true, nil
	})))

	ctx := invocation.NewScope(invocation.TrustedUI).Context(t.Context())
	result, err := ctrl.RunDeleteBatch(ctx, "p1", input)
	require.NoError(t, err)
	require.Len(t, presented, 1)
	confirmation := <-presented
	require.Equal(t, "resource-delete", confirmation.Stage)
	require.Equal(t, "@host/delete", confirmation.Target.Action)
	require.Empty(t, confirmation.Target.Object)
	require.NotContains(t, confirmation.ArgumentsJSON, "never render an entire source body")
	var display struct {
		Targets []struct {
			Reference        resourcev2.ResourceReference `json:"reference"`
			ExpectedRevision *string                      `json:"expectedRevision"`
			Evidence         *actions.DeleteEvidence      `json:"evidence"`
		} `json:"targets"`
	}
	require.NoError(t, json.Unmarshal([]byte(confirmation.ArgumentsJSON), &display))
	require.Len(t, display.Targets, 3)
	require.NotNil(t, display.Targets[0].Evidence)
	require.Equal(t, "Foreground", display.Targets[0].Evidence.Propagation)
	require.Equal(t, []string{"example.org/cleanup"}, display.Targets[0].Evidence.Finalizers)
	require.Equal(t, []string{"Cleanup can take time."}, display.Targets[0].Evidence.Warnings)
	require.Len(t, display.Targets[0].Evidence.Dependents, 1)
	require.Equal(t, "dependent", display.Targets[0].Evidence.Dependents[0].Address.ID)
	require.Nil(t, display.Targets[1].Evidence)
	require.Len(t, dispatches, 3)
	for i, dispatched := range dispatches {
		require.Equal(t, input.Targets[i].Reference, display.Targets[i].Reference)
		require.Equal(t, display.Targets[i].Reference, dispatched.Reference)
		require.Equal(t, display.Targets[i].ExpectedRevision, dispatched.ExpectedRevision)
	}
	require.Len(t, atFirstSend, 4)
	for _, record := range atFirstSend {
		if record.ID != result.Record.ID {
			require.Equal(t, result.Record.ID, record.ParentID)
			require.NotNil(t, record.Source.Resource)
		}
	}
	require.Len(t, result.Outcomes, 3)
	require.Equal(t, "accepted", result.Outcomes[0].Status)
	require.Equal(t, "uncertain", result.Outcomes[1].Status)
	require.False(t, result.Outcomes[1].Error.NotDispatched)
	require.Equal(t, "accepted", result.Outcomes[2].Status)
	require.NotEqual(t, string(sdkaction.OutcomeSucceeded), result.Record.Task.State)
}

func TestNativeDeleteBatchRechecksEachTargetAfterApproval(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) { return batchDeleteRecord(req), nil }
	var sent []string
	provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		sent = append(sent, req.Reference.Address.ID)
		return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "first", "revoked", "last")
	var approved atomic.Bool
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, target invocation.Target) error {
		if approved.Load() && op == "resource.Mutate" && target.Object == "revoked" {
			return resourcev2.NewError("FORBIDDEN", "Revoked.")
		}
		return nil
	}))
	ctrl.SetBroker(actions.NewBroker(deleteConsentPresenter(func(context.Context, actions.Confirmation) (bool, error) {
		approved.Store(true)
		return true, nil
	})))

	result, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.TrustedUI).Context(t.Context()), "p1", input)
	require.NoError(t, err)
	require.Equal(t, []string{"first", "last"}, sent)
	require.Equal(t, "failed", result.Outcomes[1].Status)
	require.True(t, result.Outcomes[1].Error.NotDispatched)
	require.Equal(t, "FORBIDDEN", result.Outcomes[1].Error.Code)
}

func TestNativeDeleteBatchRejectsStaleRevisionBeforePrompt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) { return batchDeleteRecord(req), nil }
	var sent, prompted atomic.Int32
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
		sent.Add(1)
		return resourcev2.Record{}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "first", "stale")
	input.Targets[1].ExpectedRevision = new("superseded-revision")
	ctrl.SetBroker(actions.NewBroker(deleteConsentPresenter(func(context.Context, actions.Confirmation) (bool, error) {
		prompted.Add(1)
		return true, nil
	})))

	_, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.TrustedUI).Context(t.Context()), "p1", input)
	problem := requireAppError(t, err)
	require.Equal(t, "CONFLICT", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Zero(t, prompted.Load())
	require.Zero(t, sent.Load())
	require.Empty(t, activity.Snapshot().Records)
}

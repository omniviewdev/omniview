package resource

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type deleteConsentPresenter func(context.Context, actions.Confirmation) (bool, error)

func (p deleteConsentPresenter) Present(ctx context.Context, req actions.Confirmation) (bool, error) {
	return p(ctx, req)
}

func allowTestDelete(t *testing.T, ctrl *controller) *hostactivity.Service {
	t.Helper()
	activity := newTestActionRecorder(t, ctrl)
	ctrl.SetBroker(actions.NewBroker(deleteConsentPresenter(func(context.Context, actions.Confirmation) (bool, error) {
		return true, nil
	})))
	return activity
}

func deleteConsentRequest(t *testing.T, ctrl *controller) resourcev2.MutationRequest {
	t.Helper()
	get := admittedGetRequest(t, ctrl, "p1", "conn-1", "pods", "pod-1")
	return resourcev2.MutationRequest{
		Route: get.Request.Route, Reference: get.Request.Reference, Operation: "delete",
		Input: resourcev2.Value{Kind: "null"}, ExpectedRevision: nil,
	}
}

func TestNativeDeleteRefusesMissingConsentAndRecordsDenial(t *testing.T) {
	for _, brokerAvailable := range []bool{false, true} {
		name := "unavailable"
		if brokerAvailable {
			name = "denied"
		}
		t.Run(name, func(t *testing.T) { testNativeDeleteRefusal(t, brokerAvailable) })
	}
}

func testNativeDeleteRefusal(t *testing.T, brokerAvailable bool) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	dispatches := 0
	native := provider.MutateFunc
	provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		dispatches++
		return native(ctx, req)
	}
	registerMockPlugin(ctrl, "p1", provider)
	request := deleteConsentRequest(t, ctrl)
	code, outcome := "UNAVAILABLE", sdkaction.OutcomeFailed
	if brokerAvailable {
		code, outcome = "FORBIDDEN", sdkaction.OutcomeDenied
		ctrl.SetBroker(actions.NewBroker(deleteConsentPresenter(func(context.Context, actions.Confirmation) (bool, error) {
			return false, nil
		})))
	}
	ctx := invocation.NewScope(invocation.TrustedUI).Context(t.Context())
	_, err := ctrl.Mutate(ctx, "p1", request)
	problem := requireAppError(t, err)
	require.Equal(t, code, problem.Code)
	require.True(t, problem.NotDispatched)
	require.Zero(t, dispatches)
	records := activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(outcome), records[0].Task.State)
}

func TestDeleteProviderErrorCannotClaimHostRefusal(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := finiteTestProvider("native")
	dispatches := 0
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
		dispatches++
		forged := apperror.Forbidden("Access denied", "The request was not approved.")
		forged.NotDispatched = true
		return resourcev2.Record{}, forged
	}
	registerMockPlugin(ctrl, "p1", provider)
	activity := allowTestDelete(t, ctrl)
	ctx := invocation.NewScope(invocation.TrustedUI).Context(t.Context())
	_, err := ctrl.Mutate(ctx, "p1", deleteConsentRequest(t, ctrl))
	requireUnobservedDelete(t, err, "FORBIDDEN", activity)
	require.Equal(t, 1, dispatches)
}

func requireUnobservedDelete(t *testing.T, err error, code string, activity *hostactivity.Service) {
	t.Helper()
	problem := requireAppError(t, err)
	require.Equal(t, code, problem.Code)
	require.False(t, problem.NotDispatched)
	var unobserved interface{ ActionOutcomeUnknown() bool }
	require.ErrorAs(t, err, &unobserved)
	require.True(t, unobserved.ActionOutcomeUnknown())
	records := activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeUnknown), records[0].Task.State)
}

func TestDeleteCatalogFenceErrorAfterDispatchStaysUnknown(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := finiteTestProvider("native")
	deleted := false
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
		deleted = true
		return resourcev2.Record{}, resourcev2.NewError("UNAVAILABLE", "Post-mutation catalog lookup failed.")
	}
	registerMockPlugin(ctrl, "p1", provider)
	activity := allowTestDelete(t, ctrl)
	ctx := invocation.NewScope(invocation.TrustedUI).Context(t.Context())
	_, err := ctrl.Mutate(ctx, "p1", deleteConsentRequest(t, ctrl))
	require.True(t, deleted)
	requireUnobservedDelete(t, err, "UNAVAILABLE", activity)
}

func waitForDeleteConsent[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(time.Second):
		t.Fatal("deletion did not reach the expected stage")
		var zero T
		return zero
	}
}

func holdDeleteConsent(ctrl *controller) (<-chan actions.Confirmation, chan<- struct{}) {
	presented := make(chan actions.Confirmation, 1)
	approve := make(chan struct{})
	ctrl.SetBroker(actions.NewBroker(deleteConsentPresenter(func(ctx context.Context, req actions.Confirmation) (bool, error) {
		select {
		case presented <- req:
		case <-ctx.Done():
			return false, ctx.Err()
		}
		select {
		case <-approve:
			return true, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	})))
	return presented, approve
}

func TestDeleteApprovalBindsOwnedInputAndPreconditions(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	dispatched := make(chan resourcev2.MutationRequest, 1)
	provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		dispatched <- req
		address := req.Reference.Address
		reply := canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID)
		reply.Reference = req.Reference
		return reply, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	request := deleteConsentRequest(t, ctrl)
	request.Reference.Incarnation = new("original-instance")
	request.ExpectedRevision = new("original-revision")
	request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"version": {Kind: "uint64", Uint: "18446744073709551615"}}}

	owner := invocation.NewScope(invocation.TrustedUI)
	presented, approve := holdDeleteConsent(ctrl)
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.Mutate(owner.Context(t.Context()), "p1", request)
		done <- err
	}()
	confirmation := waitForDeleteConsent(t, presented)
	require.Equal(t, owner.Principal().Owner(), confirmation.SessionID)
	require.Equal(t, "exact", confirmation.Stage)
	require.False(t, confirmation.ProviderDeclared)
	require.Equal(t, "original-instance", confirmation.Incarnation)
	require.Equal(t, "delete", confirmation.Target.Action)
	require.Equal(t, request.Reference.Address.ID, confirmation.Target.Object)
	require.NotEmpty(t, confirmation.Generation)
	require.Empty(t, dispatched)
	require.Len(t, activity.Snapshot().Records, 1)
	var approved resourcev2.MutationRequest
	require.NoError(t, json.Unmarshal([]byte(confirmation.ArgumentsJSON), &approved))
	*request.Reference.Incarnation = "replacement-instance"
	*request.ExpectedRevision = "replacement-revision"
	request.Input.Map["version"] = resourcev2.Value{Kind: "uint64", Uint: "1"}
	close(approve)
	require.NoError(t, waitForDeleteConsent(t, done))
	actual := waitForDeleteConsent(t, dispatched)
	require.Equal(t, "original-instance", *actual.Reference.Incarnation)
	require.Equal(t, "original-revision", *actual.ExpectedRevision)
	require.Equal(t, "18446744073709551615", actual.Input.Map["version"].Uint)
	require.Equal(t, approved, actual)
}

func TestAdmittedWindowCloseRevokesPendingDelete(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	var dispatches atomic.Int32
	native := provider.MutateFunc
	provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		dispatches.Add(1)
		return native(ctx, req)
	}
	registerMockPlugin(ctrl, "p1", provider)
	windows, open := newActionTestWindows(t.Context(), t, ctrl.RetireSourceOwner)
	ctx := open(1)
	window, ok := ctx.Value(application.WindowKey).(*estatePerfWindow)
	require.True(t, ok)
	wrapper := &ServiceWrapper{Ctrl: ctrl, Realm: windows.WindowRealm, MutationWindows: windows}
	encoded := encodeActionBaselineWails(t, deleteConsentRequest(t, ctrl))

	presented, _ := holdDeleteConsent(ctrl)
	done := make(chan error, 1)
	go func() {
		_, err := wrapper.Mutate(ctx, "p1", encoded)
		done <- err
	}()
	waitForDeleteConsent(t, presented)
	window.closing(nil)
	require.Equal(t, "CANCELLED", requireAppError(t, waitForDeleteConsent(t, done)).Code)
	require.Zero(t, dispatches.Load())
	records := activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeCancelled), records[0].Task.State)
}

func TestShutdownDrainsApprovedDeleteDuringValidation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	checking := make(chan struct{})
	var approved atomic.Bool
	catalog := provider.CatalogFunc
	provider.CatalogFunc = func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		call, _ := invocation.FromContext(ctx)
		if approved.Load() && call.Operation() == "resource.Mutate" {
			close(checking)
			<-ctx.Done()
			return resourcev2.Catalog{}, ctx.Err()
		}
		return catalog(ctx, request)
	}
	var dispatches atomic.Int32
	native := provider.MutateFunc
	provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		dispatches.Add(1)
		return native(ctx, req)
	}
	registerMockPlugin(ctrl, "p1", provider)
	request := deleteConsentRequest(t, ctrl)
	ctx := invocation.NewScope(invocation.TrustedUI).Context(t.Context())
	presented, allow := holdDeleteConsent(ctrl)
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.Mutate(ctx, "p1", request)
		done <- err
	}()
	waitForDeleteConsent(t, presented)
	approved.Store(true)
	close(allow)
	waitForDeleteConsent(t, checking)

	stopped := make(chan struct{})
	go func() {
		ctrl.StopConsent()
		close(stopped)
	}()
	waitForDeleteConsent(t, stopped)
	records := activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeCancelled), records[0].Task.State)
	problem := requireAppError(t, waitForDeleteConsent(t, done))
	require.Equal(t, "CANCELLED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Zero(t, dispatches.Load())
}

func TestHumanWriteRechecksWindowAfterDiscoveryWithoutConsent(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	windows, open := newActionTestWindows(t.Context(), t, ctrl.RetireSourceOwner)
	ctx := open(1)
	window, ok := ctx.Value(application.WindowKey).(*estatePerfWindow)
	require.True(t, ok)

	provider := finiteTestProvider("native")
	closeWindow := sync.OnceFunc(func() { window.closing(nil) })
	provider.GetActionsFunc = func(ctx context.Context, _ resourcev2.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
		call, _ := invocation.FromContext(ctx)
		if call.Principal().Origin() == invocation.TrustedUI {
			closeWindow()
		}
		return []sdkaction.Descriptor{{ID: "update", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite}}, nil
	}
	var dispatches atomic.Int32
	provider.ActionFunc = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		dispatches.Add(1)
		return resourcev2.Value{Kind: "null"}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	request := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "update")
	_, err := ctrl.Action(windows.Context(ctx), "p1", request)
	problem := requireAppError(t, err)
	require.Equal(t, "CANCELLED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Zero(t, dispatches.Load())
}

func TestDeleteApprovalCannotDispatchAcrossCatalogChange(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	initial := canonicalTestCatalog("native", "pods")
	var rotated atomic.Bool
	provider.CatalogFunc = func(_ context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := initial
		if rotated.Load() {
			catalog.Revision = "replacement"
		}
		return catalog, nil
	}
	var dispatches atomic.Int32
	native := provider.MutateFunc
	provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		dispatches.Add(1)
		return native(ctx, req)
	}
	registerMockPlugin(ctrl, "p1", provider)
	request := deleteConsentRequest(t, ctrl)
	presented, approve := holdDeleteConsent(ctrl)
	ctx := invocation.NewScope(invocation.TrustedUI).Context(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.Mutate(ctx, "p1", request)
		done <- err
	}()
	waitForDeleteConsent(t, presented)
	rotated.Store(true)
	close(approve)
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, waitForDeleteConsent(t, done)).Code)
	require.Zero(t, dispatches.Load())
	records := activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeFailed), records[0].Task.State)
}

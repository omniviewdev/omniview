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

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

type deleteConsentApprover func(context.Context, access.Confirmation) (bool, error)

func (p deleteConsentApprover) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	return p(ctx, req)
}

func allowTestDelete(t *testing.T, ctrl *controller) *hostactivity.Service {
	t.Helper()
	activity := newTestActionRecorder(t, ctrl)
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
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
	code, outcome := "CONFIRMATION_UNAVAILABLE", sdkaction.OutcomeFailed
	if brokerAvailable {
		code, outcome = "DECLINED", sdkaction.OutcomeDenied
		ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
			return false, nil
		})))
	}
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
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
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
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
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	_, err := ctrl.Mutate(ctx, "p1", deleteConsentRequest(t, ctrl))
	require.True(t, deleted)
	requireUnobservedDelete(t, err, "UNAVAILABLE", activity)
}

func waitForDeleteConsent[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(30 * time.Second): // Only for a stage that hangs: a busy machine takes seconds.
		t.Fatal("deletion did not reach the expected stage")
		var zero T
		return zero
	}
}

func holdDeleteConsent(ctrl *controller) (<-chan access.Confirmation, chan<- struct{}) {
	presented := make(chan access.Confirmation, 1)
	approve := make(chan struct{})
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(ctx context.Context, req access.Confirmation) (bool, error) {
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

type deleteHistoryProbe struct {
	starts    chan actions.RunStart
	outcomes  chan observedDeleteOutcome
	reference *resourcev2.ResourceReference
}

type observedDeleteOutcome struct {
	outcome   sdkaction.Outcome
	reference *resourcev2.ResourceReference
}

func observeDeleteHistory(ctrl *controller, activity *hostactivity.Service) *deleteHistoryProbe {
	history := &deleteHistoryProbe{
		starts: make(chan actions.RunStart, 2), outcomes: make(chan observedDeleteOutcome, 2), reference: nil,
	}
	ctrl.SetRecorder(actions.NewRecorder(activity, nil, history))
	return history
}

func (h *deleteHistoryProbe) BindActionRun(_ context.Context, start actions.RunStart) actions.RunObserver {
	h.starts <- start
	return h
}

func (*deleteHistoryProbe) Affected(*sdkaction.AffectedFrame) {}

func (h *deleteHistoryProbe) BindResultReference(reference resourcev2.ResourceReference) {
	h.reference = &reference
}

func (h *deleteHistoryProbe) Finish(outcome sdkaction.Outcome) {
	h.outcomes <- observedDeleteOutcome{outcome: outcome, reference: h.reference}
}

func TestDeleteBindsOnlyValidatedReplyIncarnation(t *testing.T) {
	for _, tc := range []struct {
		name, replyUID string
		wrongAddress   bool
	}{
		{name: "exact returned UID", replyUID: "accepted-instance", wrongAddress: false},
		{name: "no returned UID", replyUID: "", wrongAddress: false},
		{name: "wrong reply address", replyUID: "wrong-instance", wrongAddress: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			history := observeDeleteHistory(ctrl, allowTestDelete(t, ctrl))
			provider := finiteTestProvider("native")
			provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
				address := request.Reference.Address
				if tc.wrongAddress {
					address.ID = "other"
				}
				record := canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID)
				if tc.replyUID != "" {
					record.Reference.Incarnation = new(tc.replyUID)
				}
				return record, nil
			}
			registerMockPlugin(ctrl, "p1", provider)
			request := deleteConsentRequest(t, ctrl)
			request.Reference.Incarnation = nil
			ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
			result, err := ctrl.Mutate(ctx, "p1", request)
			start := waitForDeleteConsent(t, history.starts)
			require.Nil(t, start.Request.Reference.Incarnation)
			terminal := waitForDeleteConsent(t, history.outcomes)
			if tc.wrongAddress {
				require.Equal(t, "INTERNAL", requireAppError(t, err).Code)
				require.Equal(t, sdkaction.OutcomeUnknown, terminal.outcome)
				require.Nil(t, terminal.reference)
				return
			}
			require.NoError(t, err)
			require.Equal(t, sdkaction.OutcomeSucceeded, terminal.outcome)
			if tc.replyUID == "" {
				require.Nil(t, terminal.reference, "a name cannot identify the deleted incarnation")
				return
			}
			require.Equal(t, &result.Reference, terminal.reference)
			require.Equal(t, new(tc.replyUID), terminal.reference.Incarnation)
		})
	}
}

func TestDeleteApprovalBindsOwnedInputAndPreconditions(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	history := observeDeleteHistory(ctrl, activity)
	provider := finiteTestProvider("native")
	dispatched := make(chan resourcev2.MutationRequest, 1)
	catalog := canonicalTestCatalog("native", "pods")
	catalog.Types[0].DisplayName = "Fixture Pod"
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		dispatched <- req
		address := req.Reference.Address
		reply := canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID)
		reply.Reference = req.Reference
		return reply, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	ctrl.connsMu.Lock()
	ctrl.connections["p1"] = []types.Connection{{ID: "conn-1", Name: "Cached name"}}
	ctrl.connsMu.Unlock()
	request := deleteConsentRequest(t, ctrl)
	request.Reference.Incarnation = new("original-instance")
	request.ExpectedRevision = new("original-revision")
	request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"version": {Kind: "uint64", Uint: "18446744073709551615"}}}

	owner := invocation.NewScope(invocation.KindWindow)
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
	require.Equal(t, &access.Subject{Name: "pod-1", Kind: "Fixture Pod", Meta: "Cached name"}, confirmation.Subject)
	require.Equal(t, "conn-1", confirmation.Target.Connection)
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
	ctrl.StopConsent()
	start := waitForDeleteConsent(t, history.starts)
	require.NotNil(t, start.RevokedOutcome)
	require.Empty(t, start.RevokedOutcome(), "committed dispatch does not become a pre-dispatch cancellation")
	terminal := waitForDeleteConsent(t, history.outcomes)
	require.Equal(t, sdkaction.OutcomeSucceeded, terminal.outcome)
	require.Nil(t, terminal.reference, "the requested UID was already pinned")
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
	t.Run("validation stops", func(t *testing.T) { testShutdownDuringDeleteValidation(t, false) })
	t.Run("validation remains blocked", func(t *testing.T) { testShutdownDuringDeleteValidation(t, true) })
}

func testShutdownDuringDeleteValidation(t *testing.T, blocked bool) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	history := observeDeleteHistory(ctrl, activity)
	provider := finiteTestProvider("native")
	checking := make(chan struct{})
	revoked := make(chan struct{})
	releaseValidation := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(releaseValidation) })
	defer unblock()
	var approved atomic.Bool
	catalog := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		call, _ := invocation.FromContext(ctx)
		if approved.Load() && call.Operation() == "resource.Mutate" {
			close(checking)
			<-ctx.Done()
			close(revoked)
			if blocked {
				<-releaseValidation
			}
			return resourcev2.Catalog{}, ctx.Err()
		}
		return catalog(ctx, request)
	})
	var dispatches atomic.Int32
	native := provider.MutateFunc
	provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		dispatches.Add(1)
		return native(ctx, req)
	}
	registerMockPlugin(ctrl, "p1", provider)
	request := deleteConsentRequest(t, ctrl)
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	presented, allow := holdDeleteConsent(ctrl)
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.Mutate(ctx, "p1", request)
		done <- err
	}()
	waitForDeleteConsent(t, presented)
	start := waitForDeleteConsent(t, history.starts)
	require.NotNil(t, start.RevokedOutcome)
	require.Empty(t, start.RevokedOutcome())
	approved.Store(true)
	close(allow)
	waitForDeleteConsent(t, checking)

	drainCtx, cancelDrain := context.WithCancel(t.Context())
	defer cancelDrain()
	stopped := make(chan error, 1)
	go func() { stopped <- ctrl.ShutdownActions(drainCtx) }()
	waitForDeleteConsent(t, revoked)
	if blocked {
		cancelDrain()
		require.ErrorIs(t, waitForDeleteConsent(t, stopped), context.Canceled)
		require.Empty(t, done, "the drain ends without waiting on the native catalog")
		require.Empty(t, history.outcomes)
		require.Equal(t, sdkaction.OutcomeCancelled, start.RevokedOutcome(), "history already knows no dispatch can occur")
		unblock()
	} else {
		require.NoError(t, waitForDeleteConsent(t, stopped))
	}
	problem := requireAppError(t, waitForDeleteConsent(t, done))
	require.Equal(t, sdkaction.OutcomeCancelled, waitForDeleteConsent(t, history.outcomes).outcome)
	records := activity.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeCancelled), records[0].Task.State)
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
		if call.Principal().Kind() == invocation.KindWindow {
			closeWindow()
		}
		return []sdkaction.Descriptor{{ID: "update", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite}}, nil
	}
	var dispatches atomic.Int32
	provider.ActionFunc = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		dispatches.Add(1)
		return resourcev2.Value{Kind: "null"}, nil
	}
	registerMockPlugin(ctrl, "p1", preparedMock{provider})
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
	provider.setCatalog(func(_ context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := initial
		if rotated.Load() {
			catalog = canonicalTestCatalog("native", "pods")
			catalog.Revision, catalog.Types[0].DisplayName = "replacement", "Other pods"
		}
		return catalog, nil
	})
	var dispatches atomic.Int32
	native := provider.MutateFunc
	provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		dispatches.Add(1)
		return native(ctx, req)
	}
	registerMockPlugin(ctrl, "p1", provider)
	request := deleteConsentRequest(t, ctrl)
	presented, approve := holdDeleteConsent(ctrl)
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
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

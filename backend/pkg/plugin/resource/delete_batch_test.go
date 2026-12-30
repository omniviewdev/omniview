package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func nativeDeleteBatchToken() string {
	return strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString()
}

func nativeDeleteBatchRequest(t *testing.T, ctrl *controller, ids ...string) actions.DeleteBatchRequest {
	t.Helper()
	mutation := deleteConsentRequest(t, ctrl)
	input := actions.DeleteBatchRequest{Route: mutation.Route, Targets: make([]actions.DeleteBatchTarget, len(ids)), Token: nativeDeleteBatchToken()}
	for i, id := range ids {
		reference := mutation.Reference
		reference.Address.ID = id
		reference.Incarnation = new("uid-" + id)
		input.Targets[i] = actions.DeleteBatchTarget{Reference: reference}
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
	catalog.Types[0].DisplayName = "Fixture Pod"
	catalog.Types[0].Facts = []resourcev2.FactField{
		{Name: "delete.propagation", Kind: resourcev2.FactKindString},
		{Name: "delete.finalizers", Kind: resourcev2.FactKindStrings},
		{Name: "delete.warnings", Kind: resourcev2.FactKindStrings},
	}
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		record := batchDeleteRecord(req)
		record.Body.Map["unrelated"] = resourcev2.Value{Kind: "string", String: "never render an entire source body"}
		if req.Reference.Address.ID == "one" {
			record.Derived = &resourcev2.DerivedFacts{
				Facts: map[string]resourcev2.FactValue{
					"delete.propagation": resourcev2.StringFact("Foreground"),
					"delete.finalizers":  resourcev2.StringsFact([]string{"example.org/cleanup"}),
					"delete.warnings":    resourcev2.StringsFact([]string{"Cleanup can take time."}),
				},
				Parts: nil,
				Links: nil,
			}
		}
		return record, nil
	}
	var sending sync.Mutex
	allSent := make(chan struct{})
	var dispatches []resourcev2.MutationRequest
	var atFirstSend []hostactivity.Record
	provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		sending.Lock()
		if len(dispatches) == 0 {
			atFirstSend = activity.Snapshot().Records
		}
		if dispatches = append(dispatches, req); len(dispatches) == 3 {
			close(allSent)
		}
		sending.Unlock()
		if req.Reference.Address.ID == "two" {
			// A reply that is lost stops what has not been sent: it is lost once all three went out.
			<-allSent
			return resourcev2.Record{}, resourcev2.NewError("UNAVAILABLE", "The delete reply was lost.")
		}
		return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	var counted []string
	var countedAs []invocation.Kind
	ctrl.SetDependents(dependentCounterFunc(func(ctx context.Context, _ string, _ resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts {
		request, _ := invocation.FromContext(ctx)
		counted, countedAs = append(counted, reference.Address.ID), append(countedAs, request.Principal().Kind())
		if reference.Address.ID == "one" {
			return countedOf(3, false, access.DependentCount{Type: "native::Pod", DependentNumber: access.DependentNumber{N: 3, AtLeast: false}})
		}
		return access.NotCounted()
	}))
	input := nativeDeleteBatchRequest(t, ctrl, "one", "two", "three")
	presented := make(chan access.Confirmation, 3)
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
		presented <- confirmation
		return true, nil
	})))

	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	result, err := ctrl.RunDeleteBatch(ctx, "p1", input)
	require.NoError(t, err)
	require.Len(t, presented, 1)
	confirmation := <-presented
	require.Equal(t, "resource-delete", confirmation.Stage)
	require.Equal(t, "omniview/resource.delete.v1", confirmation.Target.Action)
	require.Empty(t, confirmation.Target.Object)
	require.Equal(t, &access.Subject{Name: "3 Fixture Pods", Kind: "Fixture Pod", Meta: "conn-1"}, confirmation.Subject)
	require.NotContains(t, confirmation.ArgumentsJSON, "never render an entire source body")
	var display struct {
		Targets []struct {
			Reference resourcev2.ResourceReference `json:"reference"`
			Evidence  *actions.DeleteEvidence      `json:"evidence"`
		} `json:"targets"`
	}
	require.NoError(t, json.Unmarshal([]byte(confirmation.ArgumentsJSON), &display))
	require.Len(t, display.Targets, 3)
	require.NotNil(t, display.Targets[0].Evidence)
	require.Equal(t, "Foreground", display.Targets[0].Evidence.Propagation)
	require.Equal(t, []string{"example.org/cleanup"}, display.Targets[0].Evidence.Finalizers)
	require.Equal(t, []string{"Cleanup can take time.", deleteEvidenceLimited}, display.Targets[0].Evidence.Warnings,
		"the plugin offers relationships and the test host has no live graph to walk, so the list of owned dependents is said to be missing")
	require.Empty(t, display.Targets[0].Evidence.Dependents, "no plugin names the dependents of a deletion with its record")
	require.Equal(t, []string{"one", "two", "three"}, counted, "the graph is asked about each target, in order, before the question, and not after the yes")
	require.Equal(t, slices.Repeat([]invocation.Kind{invocation.KindWindow}, 3), countedAs, "as the window of the person who deletes")
	require.Equal(t, new(countedOf(3, false, access.DependentCount{Type: "native::Pod", DependentNumber: access.DependentNumber{N: 3, AtLeast: false}})), display.Targets[0].Evidence.DependentCounts)
	require.NotNil(t, display.Targets[1].Evidence, "every target says what the graph counted of its dependents, even when it has nothing else to show")
	require.Equal(t, new(access.NotCounted()), display.Targets[1].Evidence.DependentCounts, "and a graph that gave no count says so")
	require.Empty(t, display.Targets[1].Evidence.Dependents)
	require.Len(t, dispatches, 3)
	// They are sent at once, in no order.
	slices.SortFunc(dispatches, func(a, b resourcev2.MutationRequest) int {
		at := func(request resourcev2.MutationRequest) int {
			return slices.IndexFunc(input.Targets, func(target actions.DeleteBatchTarget) bool {
				return target.Reference.Address.ID == request.Reference.Address.ID
			})
		}
		return at(a) - at(b)
	})
	for i, dispatched := range dispatches {
		require.Equal(t, input.Targets[i].Reference, display.Targets[i].Reference)
		require.Equal(t, display.Targets[i].Reference, dispatched.Reference)
		require.Nil(t, dispatched.ExpectedRevision, "the incarnation decides, not a version")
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
	requestID := result.Outcomes[1].Error.RequestID
	require.NotEmpty(t, requestID)
	for _, record := range activity.Snapshot().Records {
		if record.Source.Resource != nil && record.Source.Resource.Reference.Address.ID == "two" {
			require.Contains(t, record.Presentation.Message, "It is not known whether this was deleted. The delete reply was lost.")
			require.NotContains(t, record.Presentation.Message, "outcome is unknown")
			require.Contains(t, record.Presentation.Message, requestID)
			return
		}
	}
	t.Fatal("the lost reply must have a durable child diagnosis")
}

func TestNativeDeleteBatchRechecksEachTargetAfterApproval(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(req), nil
	}
	var sending sync.Mutex
	var sent []string
	var revoke atomic.Bool
	provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		sending.Lock()
		defer sending.Unlock()
		sent = append(sent, req.Reference.Address.ID)
		return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "first", "revoked", "last")
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, target invocation.Target) error {
		if revoke.Load() && op == "resource.Mutate" && target.Object == "revoked" {
			return resourcev2.NewError("FORBIDDEN", "Revoked.")
		}
		return nil
	}))
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		revoke.Store(true)
		return true, nil
	})))

	result, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"first", "last"}, sent)
	require.Equal(t, "failed", result.Outcomes[1].Status)
	require.True(t, result.Outcomes[1].Error.NotDispatched)
	require.Equal(t, "FORBIDDEN", result.Outcomes[1].Error.Code)
}

func TestNativeDeleteBatchRecordsARefusalAfterApproval(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	var replaced atomic.Bool
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		record := batchDeleteRecord(req)
		if replaced.Load() {
			record.Reference.Incarnation = new("another")
		}
		return record, nil
	}
	var sent atomic.Int32
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
		sent.Add(1)
		return resourcev2.Record{}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "first", "second")
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		replaced.Store(true)
		return true, nil
	})))

	result, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
	problem := requireAppError(t, err)
	require.Equal(t, "RESET_REQUIRED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Zero(t, sent.Load())
	require.NotEmpty(t, result.Record.ID)
	require.Equal(t, string(sdkaction.OutcomeFailed), result.Record.Task.State)
	for _, record := range activity.Snapshot().Records {
		if record.ParentID == result.Record.ID {
			require.Equal(t, string(sdkaction.OutcomeCancelled), record.Task.State)
		}
	}
}

func TestNativeDeleteBatchDetachesTransportButParentCanCancel(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(req), nil
	}
	running := make(chan context.Context, 10)
	provider.MutateFunc = func(ctx context.Context, _ resourcev2.MutationRequest) (resourcev2.Record, error) {
		running <- ctx
		<-ctx.Done()
		return resourcev2.Record{}, ctx.Err()
	}
	registerMockPlugin(ctrl, "p1", provider)
	// Eight are sent at once; the last two wait for a place.
	input := nativeDeleteBatchRequest(t, ctrl, "a", "b", "c", "d", "e", "f", "g", "h", "i", "j")
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		return true, nil
	})))
	windows, open := newActionTestWindows(t.Context(), t, ctrl.RetireSourceOwner)
	window := open(1)
	transport, cancel := context.WithCancel(window)
	defer cancel()
	type reply struct {
		result actions.DeleteBatchResult
		err    error
	}
	done := make(chan reply, 1)
	go func() {
		result, err := ctrl.RunDeleteBatch(windows.Context(transport), "p1", input)
		done <- reply{result: result, err: err}
	}()

	execution := waitForDeleteConsent(t, running)
	for range 7 {
		waitForDeleteConsent(t, running)
	}
	acknowledged, err := ctrl.WithdrawDelete(windows.Context(window), "p1", input.Token)
	require.NoError(t, err)
	require.True(t, acknowledged)
	require.NoError(t, execution.Err(), "withdrawal after native commit must not cancel the delete")
	_, bounded := execution.Deadline()
	require.True(t, bounded, "detached execution must retain a deadline")
	cancel()
	require.NoError(t, execution.Err(), "closing a completed approval request must not cancel native work")
	var parentID string
	for _, record := range activity.Snapshot().Records {
		if record.ParentID == "" {
			parentID = record.ID
			break
		}
	}
	require.NotEmpty(t, parentID)
	frontend := &hostactivity.FrontendService{Service: activity, Realm: windows.WindowRealm}
	_, err = frontend.RequestCancellation(window, parentID)
	require.NoError(t, err)

	out := waitForDeleteConsent(t, done)
	require.NoError(t, out.err)
	require.Len(t, out.result.Outcomes, 10)
	for i, outcome := range out.result.Outcomes {
		want := "uncertain"
		if i >= 8 {
			want = "skipped"
		}
		require.Equal(t, want, outcome.Status, "target %d", i)
	}
	require.Empty(t, running)
	acknowledged, err = ctrl.WithdrawDelete(windows.Context(window), "p1", input.Token)
	require.NoError(t, err)
	require.True(t, acknowledged, "a late withdrawal must not discard an already completed reply")
}

func TestNativeDeleteWithdrawalMatchesOnlyItsWindowAndPlugin(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(req), nil
	}
	var sent atomic.Int32
	provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		sent.Add(1)
		return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "one")
	windows, open := newActionTestWindows(t.Context(), t, ctrl.RetireSourceOwner)
	owner, other := windows.Context(open(1)), windows.Context(open(2))

	presented, approve := holdDeleteConsent(ctrl)
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.RunDeleteBatch(owner, "p1", input)
		done <- err
	}()
	waitForDeleteConsent(t, presented)

	acknowledged, err := ctrl.WithdrawDelete(other, "p1", input.Token)
	require.NoError(t, err)
	require.True(t, acknowledged)
	acknowledged, err = ctrl.WithdrawDelete(owner, "different-plugin", input.Token)
	require.NoError(t, err)
	require.True(t, acknowledged)
	_, err = ctrl.RunDeleteBatch(owner, "p1", input)
	require.Equal(t, "INVALID_REQUEST", requireAppError(t, err).Code)

	close(approve)
	require.NoError(t, waitForDeleteConsent(t, done))
	require.EqualValues(t, 1, sent.Load(), "another window or plugin must not revoke this run")
}

func TestNativeDeleteWithdrawalRacesPendingAdmission(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(req), nil
	}
	var sent atomic.Int32
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
		sent.Add(1)
		return resourcev2.Record{}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "one")
	windows, open := newActionTestWindows(t.Context(), t, ctrl.RetireSourceOwner)
	owner := windows.Context(open(1))
	presented, _ := holdDeleteConsent(ctrl)

	acknowledged, err := ctrl.WithdrawDelete(owner, "p1", input.Token)
	require.NoError(t, err)
	require.True(t, acknowledged)
	_, err = ctrl.RunDeleteBatch(owner, "p1", input)
	require.True(t, requireAppError(t, err).NotDispatched)
	require.Empty(t, presented)

	input.Token = nativeDeleteBatchToken()
	done := make(chan error, 1)
	go func() {
		_, runErr := ctrl.RunDeleteBatch(owner, "p1", input)
		done <- runErr
	}()
	waitForDeleteConsent(t, presented)
	acknowledged, err = ctrl.WithdrawDelete(owner, "p1", input.Token)
	require.NoError(t, err)
	require.True(t, acknowledged)
	problem := requireAppError(t, waitForDeleteConsent(t, done))
	require.Equal(t, "CANCELLED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Zero(t, sent.Load())
}

func TestNativeDeleteBatchShutdownDoesNotAwaitProvider(t *testing.T) {
	t.Run("before dispatch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) { testNativeDeleteBatchShutdown(t, false) })
	})
	t.Run("after dispatch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) { testNativeDeleteBatchShutdown(t, true) })
	})
}

func testNativeDeleteBatchShutdown(t *testing.T, blockedAfterDispatch bool) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	blocked, first := make(chan struct{}, 3), make(chan struct{}, 1)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var sent atomic.Int32
	var answered atomic.Bool
	provider.setCatalog(func(ctx context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		caller, _ := invocation.FromContext(ctx)
		// Two of the three are still before their gate when the host stops.
		if object := caller.Target().Object; !blockedAfterDispatch && answered.Load() && (object == "two" || object == "three") {
			blocked <- struct{}{}
			<-release // The provider ignores cancellation.
		}
		return canonicalTestCatalog("native", "pods"), nil
	})
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(req), nil
	}
	provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
		sent.Add(1)
		if blockedAfterDispatch {
			blocked <- struct{}{}
			<-release
		} else {
			first <- struct{}{}
		}
		return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "one", "two", "three")
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		answered.Store(true)
		return true, nil
	})))
	type reply struct {
		result actions.DeleteBatchResult
		err    error
	}
	done := make(chan reply, 1)
	go func() {
		result, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
		done <- reply{result: result, err: err}
	}()
	waitForDeleteConsent(t, blocked)
	waitForDeleteConsent(t, blocked)
	if blockedAfterDispatch {
		waitForDeleteConsent(t, blocked)
	} else {
		waitForDeleteConsent(t, first)
	}
	// The first reply is taken before the host stops: the targets go at once, so the provider having it is not yet the host having heard it.
	synctest.Wait()

	stopped := make(chan struct{})
	go func() {
		ctrl.StopConsent()
		ctrl.WaitForActionBatches()
		close(stopped)
	}()
	waitForDeleteConsent(t, stopped)
	report := waitForDeleteConsent(t, done)
	require.NoError(t, report.err)
	require.Len(t, report.result.Outcomes, 3)
	want := []string{"accepted", "skipped", "skipped"}
	wantSent := int32(1)
	if blockedAfterDispatch {
		want, wantSent = []string{"uncertain", "uncertain", "uncertain"}, 3
	}
	for i, outcome := range report.result.Outcomes {
		require.Equal(t, want[i], outcome.Status, "target %d", i)
	}
	require.Equal(t, wantSent, sent.Load())
}

func TestNativeDeleteBatchShutdownReleasesBlockedApprovalRecheck(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	activity := newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	checking := make(chan struct{}, 2)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	var approved atomic.Bool
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		if approved.Load() {
			checking <- struct{}{}
			<-release
		}
		return canonicalTestCatalog("native", "pods"), nil
	})
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(req), nil
	}
	var sent atomic.Int32
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
		sent.Add(1)
		return resourcev2.Record{}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "one", "two")
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		approved.Store(true)
		return true, nil
	})))
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
		done <- err
	}()
	waitForDeleteConsent(t, checking)
	stopped := make(chan struct{})
	go func() {
		ctrl.StopConsent()
		close(stopped)
	}()
	waitForDeleteConsent(t, stopped)
	problem := requireAppError(t, waitForDeleteConsent(t, done))
	require.Equal(t, "CANCELLED", problem.Code)
	require.True(t, problem.NotDispatched)
	require.Zero(t, sent.Load())
	records := activity.Snapshot().Records
	require.Len(t, records, 3)
	for _, record := range records {
		require.Equal(t, string(sdkaction.OutcomeCancelled), record.Task.State)
	}
}

func TestNativeDeleteBatchShutdownCancelsInitialEvidenceRead(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	read := make(chan struct{}, 1)
	provider.GetFunc = func(ctx context.Context, _ resourcev2.GetRequest) (resourcev2.Record, error) {
		read <- struct{}{}
		<-ctx.Done()
		return resourcev2.Record{}, ctx.Err()
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "one")
	presented, _ := holdDeleteConsent(ctrl)
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
		done <- err
	}()
	waitForDeleteConsent(t, read)
	ctrl.StopConsent()
	err := waitForDeleteConsent(t, done)
	require.Equal(t, "CANCELLED", requireAppError(t, err).Code)
	require.Empty(t, presented)
}

// Between the yes and the DELETE no read waits long: one with no answer ends the delete with nothing sent.
func TestNativeDeleteSendsNothingWhenTheReadAfterTheYesDoesNotAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		newTestActionRecorder(t, ctrl)
		provider := finiteTestProvider("native")
		var approved atomic.Bool
		provider.GetFunc = func(ctx context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			if approved.Load() {
				<-ctx.Done()
				return resourcev2.Record{}, ctx.Err()
			}
			return batchDeleteRecord(req), nil
		}
		var sent atomic.Int32
		provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
			sent.Add(1)
			return resourcev2.Record{}, nil
		}
		registerMockPlugin(ctrl, "p1", provider)
		input := nativeDeleteBatchRequest(t, ctrl, "one")
		ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
			approved.Store(true)
			return true, nil
		})))
		began := time.Now()
		_, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
		require.Equal(t, "No answer. Nothing was sent.", requireAppError(t, err).Detail)
		require.Equal(t, 10*time.Second, time.Since(began))
		require.Zero(t, sent.Load())
		ctrl.StopConsent()
	})
}

func TestNativeDeleteBatchFencesEpochAfterFinalAuthorization(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		return batchDeleteRecord(req), nil
	}
	var sent atomic.Int32
	provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
		sent.Add(1)
		return resourcev2.Record{}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "one")
	var approved atomic.Bool
	var refinedAfterApproval atomic.Int32
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, op string, target invocation.Target) error {
		if approved.Load() && principal.Kind() == invocation.KindWindow && op == "resource.Mutate" &&
			target.Object == "one" && target.Scope["query-scope"] != "" && refinedAfterApproval.Add(1) == 3 {
			// Retire the epoch during the last scoped policy check, after
			// post-consent validation and the individual child's catalog read.
			ctrl.pluginsMu.Lock()
			generation := ctrl.plugins["p1"]
			if generation.sourceEpoch == nil {
				generation.sourceEpoch = make(map[string]uint64)
			}
			generation.sourceEpoch[input.Route.Connection]++
			ctrl.pluginsMu.Unlock()
		}
		return nil
	}))
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		approved.Store(true)
		return true, nil
	})))

	result, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
	require.NoError(t, err)
	require.Zero(t, sent.Load())
	require.Len(t, result.Outcomes, 1)
	require.Equal(t, "failed", result.Outcomes[0].Status)
	require.Equal(t, "RESET_REQUIRED", result.Outcomes[0].Error.Code)
	require.True(t, result.Outcomes[0].Error.NotDispatched)
}

func TestNativeDeleteEvidenceDoesNotExposeReadAfterRevocation(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	catalog := canonicalTestCatalog("native", "pods")
	catalog.Types[0].Facts = []resourcev2.FactField{{Name: "delete.finalizers", Kind: resourcev2.FactKindStrings}}
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	var revoked atomic.Bool
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		record := batchDeleteRecord(req)
		record.Derived = &resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{
			"delete.finalizers": resourcev2.StringsFact([]string{"example.org/revoked-read"}),
		}}
		revoked.Store(true)
		return record, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	input := nativeDeleteBatchRequest(t, ctrl, "one")
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, target invocation.Target) error {
		if revoked.Load() && op == "resource.Get" && target.Object == "one" && target.Scope["query-scope"] != "" {
			return resourcev2.NewError("FORBIDDEN", "Get permission was revoked.")
		}
		return nil
	}))
	presented := make(chan access.Confirmation, 1)
	ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
		presented <- confirmation
		return false, nil
	})))

	_, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
	require.Equal(t, "DECLINED", requireAppError(t, err).Code)
	require.True(t, revoked.Load())
	confirmation := waitForDeleteConsent(t, presented)
	require.NotContains(t, confirmation.ArgumentsJSON, "example.org/revoked-read")
	require.Contains(t, confirmation.ArgumentsJSON, deleteEvidenceLimited, "a read that was refused is said to be missing, in the host's words, and is not shown as a resource with nothing to show")
}

func TestNativeDeleteEvidenceWarnsAboutTruncation(t *testing.T) {
	for _, kind := range []string{"finalizers", "warnings"} {
		t.Run(kind, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			newTestActionRecorder(t, ctrl)
			provider := finiteTestProvider("native")
			catalog := canonicalTestCatalog("native", "pods")
			representation := resourcev2.Representation{ID: "kubernetes.object.v1/v1", Revision: "r1"}
			catalog.Types[0].Representations = []resourcev2.Representation{representation}
			catalog.Types[0].Facts = []resourcev2.FactField{{Name: "delete.warnings", Kind: resourcev2.FactKindStrings}}
			provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				return catalog, nil
			})
			provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
				record := batchDeleteRecord(req)
				record.Representation = representation
				values := make([]string, 17)
				for i := range values {
					values[i] = fmt.Sprintf("example.org/cleanup-%d", i)
				}
				if kind == "finalizers" {
					items := make([]resourcev2.Value, len(values))
					for i, value := range values {
						items[i] = resourcev2.Value{Kind: "string", String: value}
					}
					record.Body.Map["metadata"] = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
						"finalizers": {Kind: "list", List: items},
					}}
				} else {
					record.Derived = &resourcev2.DerivedFacts{Facts: map[string]resourcev2.FactValue{
						"delete.warnings": resourcev2.StringsFact(values),
					}}
				}
				return record, nil
			}
			registerMockPlugin(ctrl, "p1", provider)
			input := nativeDeleteBatchRequest(t, ctrl, "one")
			presented := make(chan access.Confirmation, 1)
			ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
				presented <- confirmation
				return false, nil
			})))

			_, err := ctrl.RunDeleteBatch(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", input)
			require.Equal(t, "DECLINED", requireAppError(t, err).Code)
			confirmation := waitForDeleteConsent(t, presented)
			var display struct {
				Targets []struct {
					Evidence actions.DeleteEvidence `json:"evidence"`
				} `json:"targets"`
			}
			require.NoError(t, json.Unmarshal([]byte(confirmation.ArgumentsJSON), &display))
			require.Len(t, display.Targets, 1)
			evidence := display.Targets[0].Evidence
			require.NotEmpty(t, evidence.Warnings)
			require.Equal(t, "Some provider deletion evidence could not be shown.", evidence.Warnings[len(evidence.Warnings)-1])
			if kind == "finalizers" {
				require.Len(t, evidence.Finalizers, 16)
				require.Len(t, evidence.Warnings, 1)
			} else {
				require.Len(t, evidence.Warnings, 17, "includes sixteen provider observations and the host truncation notice")
			}
		})
	}
}

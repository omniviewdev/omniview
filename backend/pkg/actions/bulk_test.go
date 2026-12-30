package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type bulkTestProvider struct {
	*registryTestProvider
	unary  func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error)
	stream func(context.Context, resourcev2.ActionRequest, chan<- actionStreamEvent) error
	stop   func(context.Context, string) (bool, error)
	// access, when set, makes the provider state the access trait and answer the provider arm.
	access func(context.Context, resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error)
}

func (p *bulkTestProvider) ActionAccess(ctx context.Context, request resourcev2.ActionAccessRequest) ([]resourcev2.ActionAccess, error) {
	if p.access == nil {
		return nil, resourcev2.NewError("UNSUPPORTED", "no access")
	}
	return p.access(ctx, request)
}

func (p *bulkTestProvider) Action(ctx context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	return p.unary(ctx, request)
}

func (p *bulkTestProvider) StreamAction(ctx context.Context, request resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
	return p.stream(ctx, request, out)
}

func (p *bulkTestProvider) ActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return p.Action(ctx, request)
}

func (p *bulkTestProvider) StreamActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType, out chan<- actionStreamEvent) error {
	return p.StreamAction(ctx, request, out)
}

func (p *bulkTestProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	traits := []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureActionCatalog, resourcev2.FeatureStreamingActions}
	if p.stop != nil {
		traits = append(traits, resourcev2.FeatureActionCancellation)
	}
	if p.access != nil {
		traits = append(traits, resourcev2.FeatureActionAccess)
	}
	return resourcev2.FeatureSet{Traits: traits}, nil
}

func (p *bulkTestProvider) CancelAction(ctx context.Context, operationID string) (bool, error) {
	return p.stop(ctx, operationID)
}

type bulkTestFixture struct {
	hub      *Hub
	catalog  *registryFixture
	provider *bulkTestProvider
	activity *hostactivity.Service
	changes  <-chan hostactivity.Change
	ctx      context.Context
	input    BulkRequest
}

func newBulkTestFixture(t *testing.T, count int, stream bool, policy invocation.Authorizer) bulkTestFixture {
	t.Helper()
	return newBulkTestFixtureWithChanges(t, count, stream, policy, nil)
}

func newBulkTestFixtureWithChanges(t *testing.T, count int, stream bool, policy invocation.Authorizer, onChange func(hostactivity.Change)) bulkTestFixture {
	t.Helper()
	catalog := newRegistryFixture(t, 1, 1)
	catalog.catalog.Stamp.Generation = WithProviderGeneration(catalog.catalog.Stamp.Generation, "test-generation")
	descriptor := &catalog.list[0]
	descriptor.Scope, descriptor.Effect, descriptor.Bulk, descriptor.Streaming = sdkaction.ScopeInstance, sdkaction.EffectWrite, true, stream
	descriptor.Label, descriptor.ParamsSchema = "Restart deployments", nil
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	provider := &bulkTestProvider{registryTestProvider: &catalog.p, unary: nil, stream: nil, stop: nil}
	source := catalog.source(ctx)
	source.Provider = provider
	hub := New(diagnosticHost{boundary: invocation.NewBoundary(policy), source: source}, nil)
	changes := make(chan hostactivity.Change, 2*count+16)
	activity, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), func(_ string, change hostactivity.Change) {
		changes <- change
		if onChange != nil {
			onChange(change)
		}
	})
	require.NoError(t, err)
	hub.SetRecorder(NewRecorder(activity, nil, nil))
	t.Cleanup(func() {
		stopBulkTestHub(hub)
		require.NoError(t, activity.Shutdown())
	})
	subscription, err := activity.Subscribe("bulk-test")
	require.NoError(t, err)
	_, err = activity.Attach("bulk-test", subscription.ID)
	require.NoError(t, err)
	base := pipelineGuardRequest(catalog)
	requests := make([]resourcev2.ActionRequest, count)
	for i := range requests {
		requests[i] = resourcev2.ActionRequest{
			Route: base.Route,
			Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
				Provider: base.TypeTarget.Provider, Type: base.TypeTarget.Type, Authority: base.TypeTarget.Authority,
				Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}}, ID: fmt.Sprintf("deployment-%d", i),
			}, Incarnation: new(fmt.Sprintf("instance-%d", i))},
			TypeTarget: nil, Action: base.Action, ExpectedDescriptor: new(descriptor.Clone()), OperationID: "",
			Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"replicas": {Kind: "uint64", Uint: "18446744073709551615"}}},
		}
	}
	return bulkTestFixture{hub: hub, catalog: catalog, provider: provider, activity: activity, changes: changes, ctx: ctx, input: BulkRequest{Requests: requests}}
}

func stopBulkTestHub(hub *Hub) {
	hub.StopConsent()
	hub.Runs().StopAll()
	hub.WaitForActionBatches()
}

func (f bulkTestFixture) approve() {
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
}

func (f bulkTestFixture) childStates(parent string) map[string]string {
	states := make(map[string]string)
	for _, record := range f.activity.Snapshot().Records {
		if record.ParentID == parent && record.Source.Resource != nil {
			states[record.Source.Resource.Reference.Address.ID] = record.Task.State
		}
	}
	return states
}

func (f bulkTestFixture) skippedChildren(parent string) []string {
	var skipped []string
	for _, record := range f.activity.Snapshot().Records {
		if record.ParentID == parent && record.BatchSkipped && record.Source.Resource != nil {
			skipped = append(skipped, record.Source.Resource.Reference.Address.ID)
		}
	}
	return skipped
}

func (f bulkTestFixture) awaitState(t *testing.T, match func(hostactivity.Record) bool) hostactivity.Record {
	t.Helper()
	for {
		for _, record := range receiveConsentTest(t, f.changes).Records {
			if match(record) {
				return record
			}
		}
	}
}

func (f bulkTestFixture) terminal(t *testing.T, parent sdkactivity.Record) sdkactivity.Record {
	t.Helper()
	return f.awaitState(t, func(record hostactivity.Record) bool {
		return record.ID == parent.ID && record.FinishedAt != ""
	}).Record
}

func TestBulkBoundsAndAtomicAdmission(t *testing.T) {
	for _, count := range []int{0, 1, 3, 50, 51} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			stream := count == 50
			f := newBulkTestFixture(t, count, stream, nil)
			confirmations := make(chan access.Confirmation, count+1)
			f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, request access.Confirmation) (bool, error) {
				confirmations <- request
				return true, nil
			})))
			var sends atomic.Int32
			var recordsAtFirstSend atomic.Int32
			observeSend := func() {
				if sends.Add(1) == 1 {
					recordsAtFirstSend.Store(int32(len(f.activity.Snapshot().Records)))
				}
			}
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				observeSend()
				return resourcev2.Value{Kind: "null"}, nil
			}
			f.provider.stream = func(_ context.Context, _ resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
				observeSend()
				out <- actionStreamEvent{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil}
				out <- actionStreamEvent{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
				return nil
			}
			parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
			if count == 0 || count == 51 {
				requirePipelineCode(t, err, "INVALID_REQUEST")
				require.Zero(t, f.catalog.loads.Load())
				require.Empty(t, confirmations)
				require.Empty(t, f.activity.Snapshot().Records)
				require.Zero(t, sends.Load())
				return
			}
			require.NoError(t, err)
			parent = f.terminal(t, parent)
			require.EqualValues(t, count, sends.Load())
			require.EqualValues(t, count+1, recordsAtFirstSend.Load())
			require.Equal(t, string(sdkaction.OutcomeSucceeded), parent.Task.State)
			require.Len(t, f.childStates(parent.ID), count)
			require.Zero(t, f.hub.Runs().Count())
			confirmation := receiveConsentTest(t, confirmations)
			require.Empty(t, confirmations)
			require.Equal(t, "action-batch", confirmation.Stage)
			require.Equal(t, "test-generation", confirmation.Generation)
			require.Equal(t, string(invocation.KindWindow), confirmation.Kind)
			require.Empty(t, confirmation.Target.Object)
			var arguments batchConsentArguments
			require.NoError(t, json.Unmarshal([]byte(confirmation.ArgumentsJSON), &arguments))
			require.Equal(t, f.input.Requests[0].Route, arguments.Route)
			require.Equal(t, f.input.Requests[0].Input, arguments.Input)
			require.Len(t, arguments.Targets, count)
			for i, request := range f.input.Requests {
				require.Equal(t, request.Reference, arguments.Targets[i].Reference)
			}
		})
	}
}

func TestBulkRejectsHostActionIDs(t *testing.T) {
	for _, id := range []string{DeleteActionID, "omniview/dev.plugins.v1", "omniview/graph.action_runs.v2"} {
		t.Run(id, func(t *testing.T) {
			f := newBulkTestFixture(t, 2, false, nil)
			f.catalog.list[0].ID = id
			for i := range f.input.Requests {
				f.input.Requests[i].Action = id
				f.input.Requests[i].ExpectedDescriptor.ID = id
			}
			_, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
			requirePipelineCode(t, err, "INVALID_REQUEST")
			require.Zero(t, f.catalog.p.calls.Load(), "a reserved selector must not reach the provider")
			require.Empty(t, f.activity.Snapshot().Records)
		})
	}
}

func TestBulkRejectsDifferentPinsInputsAndDuplicateAddresses(t *testing.T) {
	for _, change := range []string{"address", "descriptor", "input", "operation ID", "route"} {
		t.Run(change, func(t *testing.T) {
			f := newBulkTestFixture(t, 2, false, nil)
			first, second := &f.input.Requests[0], &f.input.Requests[1]
			switch change {
			case "address":
				first.Reference.Address.Scope = append(first.Reference.Address.Scope, resourcev2.ScopeEntry{Dimension: "project", Value: "a"})
				second.Reference.Address = first.Reference.Address
				second.Reference.Address.Scope = []resourcev2.ScopeEntry{first.Reference.Address.Scope[1], first.Reference.Address.Scope[0]}
			case "descriptor":
				second.ExpectedDescriptor.Label = "Different restart"
			case "input":
				first.Input.Map["delta"] = resourcev2.Value{Kind: "double", Double: math.Copysign(0, -1)}
				second.Input.Map["delta"] = resourcev2.Value{Kind: "double", Double: 0}
			case "operation ID":
				second.OperationID = "caller-identity"
			case "route":
				second.Route.Connection = "other-route"
			}
			_, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
			requirePipelineCode(t, err, "INVALID_REQUEST")
			require.Zero(t, f.catalog.loads.Load())
			require.Empty(t, f.activity.Snapshot().Records)
		})
	}
}

func TestBulkDispatchKeepsExactApprovedInputAndInvocation(t *testing.T) {
	f := newBulkTestFixture(t, 2, false, nil)
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		f.input.Requests[1].Reference.Address.ID = "substituted"
		*f.input.Requests[1].Reference.Incarnation = "replacement"
		f.input.Requests[0].Input.Map["replicas"] = resourcev2.Value{Kind: "uint64", Uint: "0"}
		return true, nil
	})))
	type observed struct {
		request resourcev2.ActionRequest
		native  invocation.Request
		session resourcev2.Session
	}
	sends := make(chan observed, 2)
	f.provider.unary = func(ctx context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
		native, _ := invocation.FromContext(ctx)
		session, _ := resourcev2.SessionFromContext(ctx)
		sends <- observed{request: request, native: native, session: session}
		return resourcev2.Value{Kind: "null"}, nil
	}
	parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	require.NoError(t, err)
	parent = f.terminal(t, parent)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), parent.Task.State)
	for i := range 2 {
		send := receiveConsentTest(t, sends)
		id := fmt.Sprintf("deployment-%d", i)
		require.Equal(t, id, send.request.Reference.Address.ID)
		require.Equal(t, fmt.Sprintf("instance-%d", i), *send.request.Reference.Incarnation)
		require.Equal(t, "18446744073709551615", send.request.Input.Map["replicas"].Uint)
		require.Equal(t, id, send.native.Target().Object)
		require.Equal(t, invocation.KindWindow, send.native.Principal().Kind())
		require.NotEmpty(t, send.session.RequestID)
		require.Equal(t, send.native.ID(), send.session.RequestID)
		require.NotNil(t, send.session.Connection)
		require.Equal(t, "conn-1", send.session.Connection.ID)
	}
}

func TestBulkStopsAfterLossAndReportsKnownFailure(t *testing.T) {
	f := newBulkTestFixture(t, 4, false, nil)
	f.approve()
	f.provider.unary = func(_ context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
		switch request.Reference.Address.ID {
		case "deployment-0":
			return resourcev2.Value{Kind: "null"}, nil
		case "deployment-1":
			return resourcev2.Value{}, resourcev2.NewError("CONFLICT", "The deployment changed.")
		case "deployment-2":
			return resourcev2.Value{}, errors.New("reply lost")
		default:
			return resourcev2.Value{Kind: "null"}, nil
		}
	}
	parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	require.NoError(t, err)
	parent = f.terminal(t, parent)
	require.Equal(t, string(sdkaction.OutcomeFailed), parent.Task.State)
	require.Contains(t, parent.Presentation.Message, "1 unknown")
	require.Contains(t, parent.Presentation.Message, "1 skipped")
	require.Equal(t, "Restart deployments 4 objects", parent.Presentation.Title)
	// Why the first of them failed comes first: a place that has room for a part of the message shows the reason.
	for _, record := range f.activity.Snapshot().Records {
		if record.ParentID == parent.ID && record.Source.Resource.Reference.Address.ID == "deployment-1" {
			require.NotEmpty(t, record.Presentation.Details)
			said := strings.TrimSuffix(record.Presentation.Details, ".") + " (deployment-1). 1 unknown"
			require.True(t, strings.HasPrefix(parent.Presentation.Message, said), parent.Presentation.Message)
		}
	}
	require.Equal(t, map[string]string{
		"deployment-0": "succeeded", "deployment-1": "failed", "deployment-2": "unknown", "deployment-3": "cancelled",
	}, f.childStates(parent.ID))
}

func TestBulkRechecksEachTargetsAuthority(t *testing.T) {
	var revoked atomic.Bool
	f := newBulkTestFixture(t, 3, false, invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if revoked.Load() && target.Object == "deployment-1" {
			return errors.New("target write revoked")
		}
		return nil
	}))
	spans := captureActionSpans(t, f.hub)
	history := newMutationHistoryProbe()
	f.hub.SetRecorder(NewRecorder(f.activity, nil, history))
	f.approve()
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		revoked.Store(true)
		return resourcev2.Value{Kind: "null"}, nil
	}
	parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	require.NoError(t, err)
	parent = f.terminal(t, parent)
	require.Equal(t, string(sdkaction.OutcomeFailed), parent.Task.State)
	require.Equal(t, map[string]string{"deployment-0": "succeeded", "deployment-1": "denied", "deployment-2": "succeeded"}, f.childStates(parent.ID))
	history.requireChildren(t, parent.ID, f.input.Requests[0].Action, map[string]sdkaction.Outcome{
		"deployment-0": sdkaction.OutcomeSucceeded, "deployment-1": sdkaction.OutcomeDenied, "deployment-2": sdkaction.OutcomeSucceeded,
	})
	// The children run one after another, and a span names no resource, so deployment-1's
	// span is the second child span to start.
	var childSpans []sdktrace.ReadOnlySpan
	var deniedPolicyParent string
	for _, span := range spans.Ended() {
		switch span.Name() {
		case "resource.Action.BulkChild":
			childSpans = append(childSpans, span)
		case "resource.action.policy":
			if diagnosticAttribute(span, "error.type") == "forbidden" {
				deniedPolicyParent = span.Parent().SpanID().String()
			}
		}
	}
	require.Len(t, childSpans, 3)
	slices.SortFunc(childSpans, func(a, b sdktrace.ReadOnlySpan) int { return a.StartTime().Compare(b.StartTime()) })
	require.Equal(t, childSpans[1].SpanContext().SpanID().String(), deniedPolicyParent)
}

func TestBulkRechecksWholeSetBeforeCommit(t *testing.T) {
	var revoked atomic.Bool
	f := newBulkTestFixture(t, 3, false, invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if revoked.Load() && target.Object == "deployment-2" {
			return errors.New("target write revoked")
		}
		return nil
	}))
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		revoked.Store(true)
		return true, nil
	})))
	parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	requirePipelineCode(t, err, "FORBIDDEN")
	require.Equal(t, string(sdkaction.OutcomeDenied), parent.Task.State)
	require.Equal(t, map[string]string{"deployment-0": "cancelled", "deployment-1": "cancelled", "deployment-2": "cancelled"}, f.childStates(parent.ID))
}

func TestBulkDoesNotDispatchChangedDescriptorAfterApproval(t *testing.T) {
	for _, duringConsent := range []bool{true, false} {
		t.Run(fmt.Sprintf("during-consent=%t", duringConsent), func(t *testing.T) {
			f := newBulkTestFixture(t, 3, false, nil)
			f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
				if duringConsent {
					f.catalog.list[0].Label = "New description of the effect"
				}
				return true, nil
			})))
			var sends atomic.Int32
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				sends.Add(1)
				f.catalog.list[0].Label = "Updated advertised action"
				return resourcev2.Value{Kind: "null"}, nil
			}
			parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
			if duringConsent {
				requirePipelineCode(t, err, "RESET_REQUIRED")
				require.Zero(t, sends.Load())
				require.Equal(t, string(sdkaction.OutcomeFailed), parent.Task.State)
				require.Equal(t, map[string]string{"deployment-0": "cancelled", "deployment-1": "cancelled", "deployment-2": "cancelled"}, f.childStates(parent.ID))
				return
			}
			require.NoError(t, err)
			parent = f.terminal(t, parent)
			require.EqualValues(t, 1, sends.Load())
			require.Equal(t, string(sdkaction.OutcomeFailed), parent.Task.State)
			require.Equal(t, map[string]string{"deployment-0": "succeeded", "deployment-1": "failed", "deployment-2": "cancelled"}, f.childStates(parent.ID))
		})
	}
}

func TestBulkDeclineLeavesNoStartedChildren(t *testing.T) {
	f := newBulkTestFixture(t, 3, false, nil)
	history := newMutationHistoryProbe()
	f.hub.SetRecorder(NewRecorder(f.activity, nil, history))
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return false, nil })))
	parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	requirePipelineCode(t, err, "DECLINED")
	require.Equal(t, string(sdkaction.OutcomeDenied), parent.Task.State)
	require.Contains(t, parent.Presentation.Message, "3 skipped")
	require.Equal(t, hostactivity.QuestionDeclined, parent.Presentation.Details)
	require.Equal(t, map[string]string{"deployment-0": "cancelled", "deployment-1": "cancelled", "deployment-2": "cancelled"}, f.childStates(parent.ID))
	require.ElementsMatch(t, []string{"deployment-0", "deployment-1", "deployment-2"}, f.skippedChildren(parent.ID))
	history.requireChildren(t, parent.ID, f.input.Requests[0].Action, map[string]sdkaction.Outcome{
		"deployment-0": runOutcomeSkipped, "deployment-1": runOutcomeSkipped, "deployment-2": runOutcomeSkipped,
	})
}

func TestBulkConfirmationAndActivityKeepUsableTitle(t *testing.T) {
	for _, expanded := range []bool{false, true} {
		t.Run(fmt.Sprintf("expanded=%t", expanded), func(t *testing.T) {
			f := newBulkTestFixture(t, 1, false, nil)
			descriptor := &f.catalog.list[0]
			descriptor.Label = ""
			if expanded {
				descriptor.Confirmation = &sdkaction.Confirmation{Title: strings.Repeat("{name}", 6), Message: "This restarts the deployment.", Label: "Restart"}
				f.input.Requests[0].Reference.Address.ID = strings.Repeat("d", 100)
			}
			f.input.Requests[0].ExpectedDescriptor = new(descriptor.Clone())
			title := make(chan string, 1)
			f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, request access.Confirmation) (bool, error) {
				title <- request.Title
				return true, nil
			})))
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				return resourcev2.Value{Kind: "null"}, nil
			}
			parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
			require.NoError(t, err)
			parent = f.terminal(t, parent)
			shown := receiveConsentTest(t, title)
			require.NotEmpty(t, shown)
			require.LessOrEqual(t, len(shown), 512)
			require.Equal(t, shown, parent.Presentation.Title)
			require.Equal(t, string(sdkaction.OutcomeSucceeded), parent.Task.State)
		})
	}
}

type bulkTestResult struct {
	record sdkactivity.Record
	err    error
}

func (f bulkTestFixture) start(ctx context.Context) <-chan bulkTestResult {
	done := make(chan bulkTestResult, 1)
	go func() {
		parent, err := f.hub.RunBulk(ctx, pipelineGuardPlugin, f.input)
		done <- bulkTestResult{record: parent, err: err}
	}()
	return done
}

func TestBulkCallerCancellationRevokesPendingConsent(t *testing.T) {
	f := newBulkTestFixture(t, 3, false, nil)
	presented := make(chan struct{})
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
		close(presented)
		<-ctx.Done()
		return true, ctx.Err()
	})))
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	done := f.start(ctx)
	receiveConsentTest(t, presented)
	cancel()
	result := receiveConsentTest(t, done)
	requirePipelineCode(t, result.err, "CANCELLED")
	require.Equal(t, string(sdkaction.OutcomeCancelled), result.record.Task.State)
	require.Equal(t, map[string]string{"deployment-0": "cancelled", "deployment-1": "cancelled", "deployment-2": "cancelled"}, f.childStates(result.record.ID))
}

func TestBulkCommittedRunOutlivesTransportCancellation(t *testing.T) {
	f := newBulkTestFixture(t, 2, false, nil)
	f.approve()
	release := make(chan struct{})
	f.provider.unary = func(ctx context.Context, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
		select {
		case <-release:
			return resourcev2.Value{Kind: "null"}, nil
		case <-ctx.Done():
			return resourcev2.Value{}, ctx.Err()
		}
	}
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	result := receiveConsentTest(t, f.start(ctx))
	require.NoError(t, result.err)
	require.Empty(t, result.record.FinishedAt)
	cancel()
	close(release)
	parent := f.terminal(t, result.record)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), parent.Task.State)
	require.Equal(t, map[string]string{"deployment-0": "succeeded", "deployment-1": "succeeded"}, f.childStates(parent.ID))
}

func TestBulkConcurrentShutdownDrainsAggregate(t *testing.T) {
	f := newBulkTestFixture(t, 3, false, nil)
	f.approve()
	entered := make(chan string, 3)
	release := make(chan struct{})
	defer close(release)
	f.provider.unary = func(_ context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
		entered <- request.Reference.Address.ID
		<-release
		return resourcev2.Value{Kind: "null"}, nil
	}
	result := receiveConsentTest(t, f.start(f.ctx))
	require.NoError(t, result.err)
	require.Equal(t, "deployment-0", receiveConsentTest(t, entered))
	stopped := make(chan hostactivity.Snapshot, 2)
	for range 2 {
		go func() {
			stopBulkTestHub(f.hub)
			stopped <- f.activity.Snapshot()
		}()
	}
	for range 2 {
		snapshot := receiveConsentTest(t, stopped)
		var parent hostactivity.Record
		for _, record := range snapshot.Records {
			if record.ID == result.record.ID {
				parent = record
				break
			}
		}
		require.NotNil(t, parent.Task)
		require.Equal(t, string(sdkaction.OutcomeUnknown), parent.Task.State)
		require.Contains(t, parent.Presentation.Message, "2 skipped")
	}
	require.Empty(t, entered)
	require.Equal(t, map[string]string{"deployment-0": "unknown", "deployment-1": "cancelled", "deployment-2": "cancelled"}, f.childStates(result.record.ID))
}

func TestBulkCancelsUnaryButAwaitsNativeReply(t *testing.T) {
	f := newBulkTestFixture(t, 3, false, nil)
	f.catalog.list[0].Cancellation = sdkaction.CancellationStop
	for i := range f.input.Requests {
		f.input.Requests[i].ExpectedDescriptor = new(f.catalog.list[0].Clone())
	}
	f.approve()
	type nativeCall struct{ operationID, invocationID string }
	entered, stop := make(chan nativeCall, 3), make(chan nativeCall, 1)
	stopAccepted, reply := make(chan struct{}), make(chan struct{})
	f.provider.unary = func(ctx context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
		session, _ := resourcev2.SessionFromContext(ctx)
		entered <- nativeCall{operationID: request.OperationID, invocationID: session.RequestID}
		select {
		case <-ctx.Done():
			return resourcev2.Value{}, ctx.Err()
		case <-reply:
		}
		return resourcev2.Value{}, resourcev2.WriteRefused(resourcev2.NewError("CANCELLED", "The provider stopped the action."))
	}
	f.provider.stop = func(ctx context.Context, id string) (bool, error) {
		session, _ := resourcev2.SessionFromContext(ctx)
		stop <- nativeCall{operationID: id, invocationID: session.RequestID}
		close(stopAccepted)
		return true, nil
	}
	result := receiveConsentTest(t, f.start(f.ctx))
	require.NoError(t, result.err)
	call := receiveConsentTest(t, entered)
	require.NotEmpty(t, call.operationID)
	require.NotEmpty(t, call.invocationID)
	f.hub.StopConsent()
	receiveConsentTest(t, stopAccepted)
	require.Equal(t, call, receiveConsentTest(t, stop))
	for _, record := range f.activity.Snapshot().Records {
		require.Empty(t, record.FinishedAt)
	}
	close(reply)
	parent := f.terminal(t, result.record)
	require.Equal(t, string(sdkaction.OutcomeCancelled), parent.Task.State)
	require.Contains(t, parent.Presentation.Message, "1 cancelled")
	require.Contains(t, parent.Presentation.Message, "2 skipped")
	require.Empty(t, entered)
	require.Equal(t, map[string]string{"deployment-0": "cancelled", "deployment-1": "cancelled", "deployment-2": "cancelled"}, f.childStates(parent.ID))
	require.ElementsMatch(t, []string{"deployment-1", "deployment-2"}, f.skippedChildren(parent.ID))
}

func TestBulkCancellationDuringChildValidationPersistsSkipped(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("streaming=%t", streaming), func(t *testing.T) {
			f := newBulkTestFixture(t, 3, streaming, nil)
			f.approve()
			var dispatched atomic.Bool
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				dispatched.Store(true)
				return resourcev2.Value{Kind: "null"}, nil
			}
			f.provider.stream = func(_ context.Context, _ resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
				dispatched.Store(true)
				out <- actionStreamEvent{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil}
				out <- actionStreamEvent{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
				return nil
			}
			validating := make(chan struct{})
			original := f.catalog.p.list
			f.catalog.p.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
				request, _ := invocation.FromContext(ctx)
				if dispatched.Load() && request.Target().Object == "deployment-1" {
					close(validating)
					<-ctx.Done()
					return nil, ctx.Err()
				}
				return original(ctx, route, typ)
			}
			result := receiveConsentTest(t, f.start(f.ctx))
			require.NoError(t, result.err)
			receiveConsentTest(t, validating)
			f.hub.StopConsent()
			parent := f.terminal(t, result.record)
			require.Equal(t, string(sdkaction.OutcomeFailed), parent.Task.State)
			require.Contains(t, parent.Presentation.Message, "1 succeeded")
			require.Contains(t, parent.Presentation.Message, "2 skipped")
			require.Equal(t, map[string]string{"deployment-0": "succeeded", "deployment-1": "cancelled", "deployment-2": "cancelled"}, f.childStates(parent.ID))
			require.ElementsMatch(t, []string{"deployment-1", "deployment-2"}, f.skippedChildren(parent.ID))
		})
	}
}

func TestBulkUncooperativeRefreshCannotDelayShutdown(t *testing.T) {
	for _, afterFirstDispatch := range []bool{false, true} {
		t.Run(fmt.Sprintf("after-first-dispatch=%t", afterFirstDispatch), func(t *testing.T) {
			f := newBulkTestFixture(t, 3, false, nil)
			var blockRefresh atomic.Bool
			f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
				blockRefresh.Store(!afterFirstDispatch)
				return true, nil
			})))
			var sends atomic.Int32
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				sends.Add(1)
				blockRefresh.Store(true)
				return resourcev2.Value{Kind: "null"}, nil
			}
			refreshing, release := make(chan struct{}), make(chan struct{})
			defer close(release)
			original := f.catalog.p.list
			f.catalog.p.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
				if blockRefresh.Load() {
					close(refreshing)
					<-release // Deliberately ignores ctx until shutdown and the test have finished.
				}
				return original(ctx, route, typ)
			}
			done := f.start(f.ctx)
			receiveConsentTest(t, refreshing)
			stopped := make(chan struct{})
			go func() {
				stopBulkTestHub(f.hub)
				close(stopped)
			}()
			receiveConsentTest(t, stopped)
			result := receiveConsentTest(t, done)
			if afterFirstDispatch {
				require.NoError(t, result.err)
				parent := f.terminal(t, result.record)
				require.Equal(t, "failed", parent.Task.State)
				require.EqualValues(t, 1, sends.Load())
				require.ElementsMatch(t, []string{"deployment-1", "deployment-2"}, f.skippedChildren(parent.ID))
			} else {
				requirePipelineCode(t, result.err, "CANCELLED")
				require.Equal(t, "cancelled", result.record.Task.State)
				require.Zero(t, sends.Load())
				require.ElementsMatch(t, []string{"deployment-0", "deployment-1", "deployment-2"}, f.skippedChildren(result.record.ID))
			}
		})
	}
}

func TestBulkStopWithoutNegotiationCancelsUnaryContext(t *testing.T) {
	f := newBulkTestFixture(t, 3, false, nil)
	f.catalog.list[0].Cancellation = sdkaction.CancellationStop
	for i := range f.input.Requests {
		f.input.Requests[i].ExpectedDescriptor = new(f.catalog.list[0].Clone())
	}
	f.approve()
	entered, stopped, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	f.provider.unary = func(ctx context.Context, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
		close(entered)
		<-ctx.Done()
		close(stopped)
		<-release
		return resourcev2.Value{Kind: "null"}, nil
	}
	result := receiveConsentTest(t, f.start(f.ctx))
	require.NoError(t, result.err)
	receiveConsentTest(t, entered)
	f.hub.StopConsent()
	receiveConsentTest(t, stopped)
	parent := f.terminal(t, result.record)
	require.Equal(t, "unknown", parent.Task.State)
	require.Contains(t, parent.Presentation.Message, "1 unknown")
	require.ElementsMatch(t, []string{"deployment-1", "deployment-2"}, f.skippedChildren(parent.ID))
}

func TestBulkStreamAwaitsTerminalAcrossChildren(t *testing.T) {
	f := newBulkTestFixture(t, 3, true, nil)
	f.approve()
	firstReady, finishFirst := make(chan struct{}), make(chan struct{})
	f.provider.stream = func(ctx context.Context, request resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
		out <- actionStreamEvent{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil}
		switch request.Reference.Address.ID {
		case "deployment-0":
			close(firstReady)
			select {
			case <-finishFirst:
				out <- actionStreamEvent{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
			case <-ctx.Done():
				return ctx.Err()
			}
		case "deployment-1":
			// Readiness followed by EOF cannot establish success.
		default:
			out <- actionStreamEvent{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
		}
		return nil
	}
	result := receiveConsentTest(t, f.start(f.ctx))
	require.NoError(t, result.err)
	require.Empty(t, result.record.FinishedAt)
	receiveConsentTest(t, firstReady)
	close(finishFirst)
	parent := f.terminal(t, result.record)
	require.Equal(t, string(sdkaction.OutcomeFailed), parent.Task.State)
	require.Equal(t, map[string]string{"deployment-0": "succeeded", "deployment-1": "unknown", "deployment-2": "cancelled"}, f.childStates(parent.ID))
}

// stallsFirst is a provider whose first member stalls until it recovers.
func stallsFirst(recovered <-chan struct{}) func(context.Context, resourcev2.ActionRequest, chan<- actionStreamEvent) error {
	return func(ctx context.Context, request resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
		out <- actionStreamEvent{Type: sdkaction.EventReady}
		if request.Reference.Address.ID == "deployment-0" {
			out <- actionStreamEvent{Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Restart", Run: &resourcev2.ActivityRun{
				Groups: []resourcev2.ActivityGroup{{ID: "g", Title: "G", State: resourcev2.ActivityBlocked, Reason: "Stalled"}},
			}}}
			select {
			case <-recovered:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		out <- actionStreamEvent{Type: sdkaction.EventComplete}
		return nil
	}
}

// A batch does not wait for a member that stalls. The member goes on, ends on its own, and can be stopped like any other run.
func TestABatchGoesOnWithoutAStalledMember(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		t.Run(fmt.Sprintf("stopped %t", stopped), func(t *testing.T) {
			f := newBulkTestFixture(t, 3, true, nil)
			for i := range f.input.Requests {
				f.input.Requests[i].ExpectedDescriptor.Cancellation = sdkaction.CancellationDetach
			}
			f.catalog.list[0].Cancellation = sdkaction.CancellationDetach
			f.approve()
			recovered := make(chan struct{})
			f.provider.stream = stallsFirst(recovered)
			windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
			owner, _ := commandWindow(t, windows, 1)
			frontend := &hostactivity.FrontendService{Service: f.activity, Realm: windows}
			result := receiveConsentTest(t, f.start(owner))
			require.NoError(t, result.err)
			parent := f.terminal(t, result.record)
			require.Equal(t, string(sdkaction.OutcomeSucceeded), parent.Task.State)
			require.Contains(t, parent.Presentation.Message, "2 succeeded")
			require.Contains(t, parent.Presentation.Message, "1 still running when the batch ended")
			states := f.childStates(parent.ID)
			require.Contains(t, []string{"starting", "running"}, states["deployment-0"], "its progress is committed a moment later")
			require.Equal(t, []string{"succeeded", "succeeded"}, []string{states["deployment-1"], states["deployment-2"]})

			want := string(sdkaction.OutcomeSucceeded)
			if stopped {
				want = string(sdkaction.OutcomeCancelled)
				records := f.activity.Snapshot().Records
				member := slices.IndexFunc(records, func(record hostactivity.Record) bool { return record.ParentID == parent.ID && record.FinishedAt == "" })
				_, err := frontend.RequestCancellation(owner, records[member].ID)
				require.NoError(t, err)
			} else {
				close(recovered)
			}
			f.awaitState(t, func(record hostactivity.Record) bool {
				return record.ParentID == parent.ID && record.Task.State == want && f.childStates(parent.ID)["deployment-0"] == want
			})
		})
	}
}

// followsUntilLeft is a provider whose members say how they stand, and end when they are left.
func followsUntilLeft(sent *atomic.Int32, state resourcev2.ActivityState, reason string) func(context.Context, resourcev2.ActionRequest, chan<- actionStreamEvent) error {
	return func(ctx context.Context, _ resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
		sent.Add(1)
		out <- actionStreamEvent{Type: sdkaction.EventReady}
		out <- actionStreamEvent{Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Restart", Run: &resourcev2.ActivityRun{
			Groups: []resourcev2.ActivityGroup{{ID: "g", Title: "G", State: state, Reason: reason}},
		}}}
		<-ctx.Done()
		return ctx.Err()
	}
}

func detachedBulkFixture(t *testing.T, count int) bulkTestFixture {
	t.Helper()
	f := newBulkTestFixture(t, count, true, nil)
	for i := range f.input.Requests {
		f.input.Requests[i].ExpectedDescriptor.Cancellation = sdkaction.CancellationDetach
	}
	f.catalog.list[0].Cancellation = sdkaction.CancellationDetach
	f.approve()
	return f
}

// Of a member that goes on without its batch and of one that was never sent, the result says each on its own.
func TestABatchSaysWhatGoesOnBesideWhatWasNotSent(t *testing.T) {
	f := detachedBulkFixture(t, 3)
	recovered := make(chan struct{})
	defer close(recovered)
	stalls := stallsFirst(recovered)
	f.provider.stream = func(ctx context.Context, request resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
		if request.Reference.Address.ID == "deployment-1" {
			return resourcev2.WriteRefused(resourcev2.NewError("TIMEOUT", "No answer. Nothing was sent."))
		}
		return stalls(ctx, request, out)
	}
	parent := f.terminal(t, receiveConsentTest(t, f.start(f.ctx)).record)
	require.Equal(t, "No answer. Nothing was sent (deployment-1). 1 still running when the batch ended.", parent.Presentation.Message)
	record := hostactivity.Record{Record: parent}
	question := (&Stops{hub: f.hub}).confirmation(stopTarget(&record), &record)
	require.Equal(t, "Stop “Restart deployments 3 objects”?", question.Title, "one question mark")
}

// However many members stall, the rest of the batch is sent.
func TestStalledMembersTakeNoPlaceOfTheirWindow(t *testing.T) {
	f := detachedBulkFixture(t, maxBulkTargets)
	var sent atomic.Int32
	f.provider.stream = followsUntilLeft(&sent, resourcev2.ActivityBlocked, "Stalled")
	parent := f.terminal(t, receiveConsentTest(t, f.start(f.ctx)).record)
	require.EqualValues(t, maxBulkTargets, sent.Load())
	require.NotContains(t, parent.Presentation.Message, "failed", "a count of none is not said")
}

// A paused member stands still until somebody resumes it.
func TestABatchGoesOnWithoutAPausedMember(t *testing.T) {
	f := detachedBulkFixture(t, 2)
	var sent atomic.Int32
	f.provider.stream = followsUntilLeft(&sent, resourcev2.ActivityWaiting, "Paused")
	f.terminal(t, receiveConsentTest(t, f.start(f.ctx)).record)
	require.EqualValues(t, 2, sent.Load())
}

// A member that says nothing of how it stands holds the batch for memberWait, but only where a stop would leave its work going anyway.
func TestABatchWaitsOnlySoLongForWorkThatGoesOnByItself(t *testing.T) {
	f := detachedBulkFixture(t, 2)
	waited := make(chan time.Duration, 2)
	f.hub.Runs().SetTimerFactory(func(d time.Duration, fn func()) *time.Timer {
		waited <- d
		return time.AfterFunc(0, fn)
	})
	var sent atomic.Int32
	f.provider.stream = followsUntilLeft(&sent, resourcev2.ActivityRunning, "")
	f.terminal(t, receiveConsentTest(t, f.start(f.ctx)).record)
	require.EqualValues(t, 2, sent.Load())
	require.Equal(t, 5*time.Minute, <-waited)
}

// A batch whose member finds no place goes on as soon as another one ends.
func TestAWaitingBatchGoesOnWhenAPlaceIsFree(t *testing.T) {
	f := detachedBulkFixture(t, 2)
	runs := f.hub.Runs()
	runs.mu.Lock()
	for i := range outlivedQuota {
		id := "other-" + strconv.Itoa(i)
		runs.entries[id] = &actionHandle{id: id, outlived: true, cancel: func() {}, observationDone: make(chan struct{})}
	}
	last := runs.entries["other-0"]
	runs.mu.Unlock()
	var sent atomic.Int32
	f.provider.stream = followsUntilLeft(&sent, resourcev2.ActivityBlocked, "Stalled")
	batch := receiveConsentTest(t, f.start(f.ctx)).record
	stalled := func(record hostactivity.Record) bool {
		return record.ParentID == batch.ID && record.Run != nil && record.Run.Stalled
	}
	f.awaitState(t, stalled)
	time.Sleep(50 * time.Millisecond)
	require.EqualValues(t, 1, sent.Load(), "it waits")
	runs.update(last, ActionEventDTO{Type: sdkaction.EventComplete}, true)
	f.awaitState(t, func(record hostactivity.Record) bool { return stalled(record) && sent.Load() == 2 })
}

// Whoever ends one member from outside did not stop the batch.
func TestABatchGoesOnAfterAMemberThatWasReplaced(t *testing.T) {
	f := detachedBulkFixture(t, 3)
	f.provider.stream = func(_ context.Context, request resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
		out <- actionStreamEvent{Type: sdkaction.EventReady}
		if request.Reference.Address.ID == "deployment-0" {
			out <- actionStreamEvent{Type: sdkaction.EventCancelled, Activity: &resourcev2.ActivityPresentation{Title: "Restart", Message: "Replaced by a newer rollout."}}
			return nil
		}
		out <- actionStreamEvent{Type: sdkaction.EventComplete}
		return nil
	}
	parent := f.terminal(t, receiveConsentTest(t, f.start(f.ctx)).record)
	require.Equal(t, map[string]string{"deployment-0": "cancelled", "deployment-1": "succeeded", "deployment-2": "succeeded"}, f.childStates(parent.ID))
	require.Equal(t, string(sdkaction.OutcomeSucceeded), parent.Task.State, "nothing failed, and nobody stopped it")
	require.Contains(t, parent.Presentation.Message, "1 cancelled")
	for _, record := range f.activity.Snapshot().Records {
		if record.ParentID == parent.ID && record.Task.State == "cancelled" {
			require.Equal(t, "Replaced by a newer rollout.", record.Presentation.Message)
		}
	}
}

func TestMembersThatOutliveTheirBatchAreBounded(t *testing.T) {
	runs := newRuns(nil)
	letGo := func(id int) bool { gone, _ := runs.letGo(strconv.Itoa(id)); return gone }
	for i := range outlivedQuota + 1 {
		runs.entries[strconv.Itoa(i)] = &actionHandle{}
	}
	for i := range outlivedQuota {
		require.True(t, letGo(i))
	}
	require.False(t, letGo(outlivedQuota), "its batch waits for it")
	delete(runs.entries, "0")
	require.True(t, letGo(outlivedQuota))
	require.False(t, letGo(0), "it has ended")
}

func TestBulkStreamSkipsRemainingChildrenAfterInterruption(t *testing.T) {
	for _, tc := range []struct {
		name     string
		terminal actionStreamEvent
		err      error
		outcome  sdkaction.Outcome
	}{
		{"unknown terminal", actionStreamEvent{Type: sdkaction.EventUnknown, Data: nil, Error: nil, Activity: nil}, nil, sdkaction.OutcomeUnknown},
		{"cancellation error", actionStreamEvent{Type: sdkaction.EventError, Data: nil, Error: &resourcev2.ResourceOperationError{Code: "CANCELLED"}, Activity: nil}, nil, sdkaction.OutcomeUnknown},
		{"missing terminal", actionStreamEvent{}, nil, sdkaction.OutcomeUnknown},
		{"transport interrupted", actionStreamEvent{}, status.Error(codes.Unavailable, "Stream interrupted."), sdkaction.OutcomeUnknown},
		{"transport cancelled", actionStreamEvent{}, status.Error(codes.Canceled, "Stream cancelled."), sdkaction.OutcomeUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newBulkTestFixture(t, 3, true, nil)
			history := newMutationHistoryProbe()
			f.hub.SetRecorder(NewRecorder(f.activity, nil, history))
			f.approve()
			const readyTitle = "Restart accepted"
			ready := actionStreamEvent{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: &resourcev2.ActivityPresentation{Title: readyTitle}}
			var dispatches atomic.Int32
			finishFirst := make(chan struct{})
			f.provider.stream = func(ctx context.Context, request resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
				dispatches.Add(1)
				out <- ready
				if request.Reference.Address.ID != "deployment-0" {
					out <- actionStreamEvent{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
					return nil
				}
				select {
				case <-finishFirst:
				case <-ctx.Done():
					return ctx.Err()
				}
				if tc.terminal.Type != "" {
					out <- tc.terminal
				}
				return tc.err
			}
			parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
			require.NoError(t, err)
			f.awaitState(t, func(record hostactivity.Record) bool {
				return record.ParentID == parent.ID && record.Presentation.Title == readyTitle &&
					record.Source.Resource != nil && record.Source.Resource.Reference.Address.ID == "deployment-0"
			})
			close(finishFirst)
			parent = f.terminal(t, parent)

			require.EqualValues(t, 1, dispatches.Load())
			require.Equal(t, string(tc.outcome), parent.Task.State)
			// The one that failed stands with why, and its number in the headline; every other outcome is counted here.
			if tc.outcome == sdkaction.OutcomeFailed {
				require.Contains(t, parent.Presentation.Message, "(deployment-0).")
			} else {
				require.Contains(t, parent.Presentation.Message, "1 "+string(tc.outcome))
			}
			require.Contains(t, parent.Presentation.Message, "2 skipped")
			require.Equal(t, map[string]string{
				"deployment-0": string(tc.outcome), "deployment-1": "cancelled", "deployment-2": "cancelled",
			}, f.childStates(parent.ID))
			require.ElementsMatch(t, []string{"deployment-1", "deployment-2"}, f.skippedChildren(parent.ID))
			history.requireChildren(t, parent.ID, f.input.Requests[0].Action, map[string]sdkaction.Outcome{
				"deployment-0": tc.outcome, "deployment-1": runOutcomeSkipped, "deployment-2": runOutcomeSkipped,
			})
		})
	}
}

func TestBulkCancelsReadyStreamButAwaitsNativeTerminal(t *testing.T) {
	f := newBulkTestFixture(t, 3, true, nil)
	f.approve()
	f.provider.stream = func(ctx context.Context, request resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
		if request.Reference.Address.ID != "deployment-0" {
			return resourcev2.NewError("CONFLICT", "The queued child should not dispatch.")
		}
		presentation := &resourcev2.ActivityPresentation{Title: "Restart current deployment", Message: "", Details: "", Progress: nil, Metrics: nil, Actions: nil}
		out <- actionStreamEvent{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: presentation}
		<-ctx.Done()
		out <- actionStreamEvent{Type: sdkaction.EventCancelled, Data: nil, Error: nil, Activity: nil}
		return nil
	}
	result := receiveConsentTest(t, f.start(f.ctx))
	require.NoError(t, result.err)
	f.awaitState(t, func(record hostactivity.Record) bool {
		return record.ParentID == result.record.ID && record.Task.State == "running"
	})
	f.hub.StopConsent()
	parent := f.terminal(t, result.record)
	require.Equal(t, string(sdkaction.OutcomeCancelled), parent.Task.State)
	require.Contains(t, parent.Presentation.Message, "1 cancelled")
	require.Contains(t, parent.Presentation.Message, "2 skipped")
	require.Equal(t, map[string]string{"deployment-0": "cancelled", "deployment-1": "cancelled", "deployment-2": "cancelled"}, f.childStates(parent.ID))
}

func TestTrackedActionCannotInjectBatchParent(t *testing.T) {
	f := newBulkTestFixture(t, 1, false, nil)
	_, err := f.hub.StartResourceAction(f.ctx, sdkactivity.StartResourceActionRequest{
		PluginID: pipelineGuardPlugin, Request: f.input.Requests[0],
		Presentation: resourcev2.ActivityPresentation{Title: "Restart", Message: "", Details: "", Progress: nil, Metrics: nil, Actions: nil},
		ParentID:     "caller-supplied-parent",
	})
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
	require.Empty(t, f.activity.Snapshot().Records)
}

// What a batch had sent when its window closed runs to its end; the rest of it is not sent.
func TestABatchSentBeforeItsWindowClosedRunsToItsEnd(t *testing.T) {
	for _, streaming := range []bool{false, true} {
		t.Run(fmt.Sprintf("streaming=%t", streaming), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newBulkTestFixture(t, 2, streaming, nil)
				f.approve()
				sending, release := make(chan context.Context, 2), make(chan struct{})
				write := func(ctx context.Context) error {
					sending <- ctx
					select {
					case <-release:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				f.provider.unary = func(ctx context.Context, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
					return resourcev2.Value{Kind: "null"}, write(ctx)
				}
				f.provider.stream = func(ctx context.Context, _ resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
					out <- actionStreamEvent{Type: sdkaction.EventReady, Data: nil, Error: nil, Activity: nil}
					if err := write(ctx); err != nil {
						return err
					}
					out <- actionStreamEvent{Type: sdkaction.EventComplete, Data: nil, Error: nil, Activity: nil}
					return nil
				}
				window := &wailsDeleteWindow{id: 1}
				var register func(application.Window)
				realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) {
					register = add
					add(window)
				}))
				ctx := invocation.NewAuthenticatedWindows(realm).Context(
					invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID()))
				parent, err := f.hub.RunBulk(ctx, pipelineGuardPlugin, f.input)
				require.NoError(t, err)
				sent := <-sending

				register(&wailsDeleteWindow{id: window.ID()})
				synctest.Wait()

				require.NoError(t, sent.Err(), "the window's close cut what was sent")
				close(release)
				f.terminal(t, parent)
				require.Equal(t, map[string]string{"deployment-0": "succeeded", "deployment-1": "cancelled"}, f.childStates(parent.ID))
			})
		})
	}
}

// A member that an end's yes refuses just before its send was not sent, and is recorded so.
func TestABatchMemberRefusedByAnEndAtItsSendIsNotRecordedAsSent(t *testing.T) {
	f := newBulkTestFixture(t, 2, false, nil)
	var approved atomic.Bool
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		approved.Store(true)
		return true, nil
	})))
	base, ok := f.hub.host.(diagnosticHost)
	require.True(t, ok)
	// After the yes the host names a connection only as the batch, and then each member, is counted among what an end asks about: the end's yes comes at the first member.
	var counted atomic.Int32
	f.hub.host = countingHost{diagnosticHost: base, named: func() {
		if approved.Load() && counted.Add(1) == 2 {
			f.hub.runs.holdScope(EndScope{PluginID: "", ConnectionID: ""})
		}
	}}
	history := newTestRunHistory()
	f.hub.SetRecorder(NewRecorder(f.activity, nil, history))
	var sent atomic.Int32
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		sent.Add(1)
		return resourcev2.Value{Kind: "null"}, nil
	}

	result := receiveConsentTest(t, f.start(f.ctx))
	require.NoError(t, result.err)
	f.terminal(t, result.record)

	require.Zero(t, sent.Load())
	// The journal is told of every run, and whether it was sent: that is what says "outcome unknown" of one that was, after a revocation.
	var members int
	for len(history.starts) > 0 {
		start := <-history.starts
		if id := start.Request.Reference.Address.ID; id != "" {
			members++
			require.False(t, start.Dispatched(), "%s is recorded as sent", id)
		}
	}
	require.Positive(t, members)
}

// countingHost is the fixture's host with a list of connection names, which tells the test when it is read.
type countingHost struct {
	diagnosticHost
	named func()
}

func (h countingHost) ConsentConnectionName(string, string) string {
	h.named()
	return ""
}

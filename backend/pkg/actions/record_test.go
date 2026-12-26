package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func newRecorderTestService(t testing.TB) *hostactivity.Service {
	t.Helper()
	service, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })
	return service
}

func newNativeRecorderForTest(t *testing.T, service *hostactivity.Service, onError func(plugin, id string, err error, unavailable bool)) *nativeRecorder {
	t.Helper()
	recorder, ok := NewRecorder(service, onError, nil).(*nativeRecorder)
	require.True(t, ok, "a configured activity service must supply a native recorder")
	return recorder
}

func recorderInstanceRequest(fixture *registryFixture, id string, incarnation *string) resourcev2.ActionRequest {
	request := pipelineGuardRequest(fixture)
	target := request.TypeTarget
	request.TypeTarget = nil
	request.Reference = resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{
			Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: id,
			Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}},
		},
		Incarnation: incarnation,
	}
	return request
}

func TestNativeRecorderPinsInstanceWithoutRecordingActionData(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Scope = sdkaction.ScopeInstance
	fixture.list[0].Effect = sdkaction.EffectWrite
	hub, _, ctx := newPipelineGuardHub(t, fixture, nil)
	service := usePipelineGuardRecorder(t, hub)

	request := recorderInstanceRequest(fixture, "object", new("original-incarnation"))
	secret := request.Input.Map["name"]
	secret.String = "private invocation argument"
	request.Input.Map["name"] = secret
	_, err := hub.Action(ctx, pipelineGuardPlugin, request)
	require.NoError(t, err)

	records := service.Snapshot().Records
	require.Len(t, records, 1)
	record := records[0]
	digest, err := sdkaction.DescriptorDigest(fixture.list[0])
	require.NoError(t, err)
	require.NotNil(t, record.Actor)
	require.Equal(t, "you", record.Actor.Kind)
	require.Equal(t, &sdkactivity.ActionPin{
		ID: request.Action, Label: fixture.list[0].Label, Streaming: false,
		Effect: sdkaction.EffectWrite, Scope: string(sdkaction.ScopeInstance), Digest: digest,
	}, record.Action)
	require.NotNil(t, record.Source.Resource)
	require.Equal(t, request.Reference, record.Source.Resource.Reference)
	require.Equal(t, request.Route, record.Source.Resource.Route)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), record.Task.State)
	require.Nil(t, record.Data)
	snapshot, err := json.Marshal(record)
	require.NoError(t, err)
	require.NotContains(t, string(snapshot), secret.String)
}

// The host's own apply and delete have no descriptor of a plugin, and their rows name the object as any other action's row does.
func TestNativeRecorderNamesTheObjectOfAHostOwnedOperation(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	for _, action := range []string{ApplyActionID, DeleteActionID} {
		request := recorderInstanceRequest(fixture, "object", new("original-incarnation"))
		request.Action, request.ExpectedDescriptor = action, nil
		service := newRecorderTestService(t)
		recorder := newNativeRecorderForTest(t, service, nil)

		recording, err := recorder.Begin(batchRecorderTestContext(t, request), pipelineGuardPlugin, request, nil, "")
		require.NoError(t, err)

		record := recording.Current()
		require.Nil(t, record.Action, action)
		require.NotNil(t, record.Source.Resource, action)
		require.Equal(t, request.Reference, record.Source.Resource.Reference, action)
	}
}

func batchRecorderTestContext(t *testing.T, first resourcev2.ActionRequest) context.Context {
	t.Helper()
	window := invocation.NewScope(invocation.KindWindow)
	ctx, err := invocation.NewBoundary(nil).Admit(window.Context(t.Context()), "resource.Action", TargetOfRequest(pipelineGuardPlugin, first).Invocation(first.Action))
	require.NoError(t, err)
	return ctx
}

func TestNativeRecorderBatchFallsBackForInvalidParentTitle(t *testing.T) {
	for _, tc := range []struct {
		name  string
		title string
		label string
		want  string
	}{
		{name: "empty", title: "", label: "", want: "restart"},
		{name: "over 512 bytes", title: strings.Repeat("é", 257), label: "Restart", want: "Restart"},
		{name: "exactly 512 bytes", title: strings.Repeat("é", 256), label: "Restart", want: strings.Repeat("é", 256)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			descriptor := &fixture.list[0]
			descriptor.ID, descriptor.Label = "restart", tc.label
			descriptor.Scope, descriptor.Effect = sdkaction.ScopeInstance, sdkaction.EffectWrite
			request := recorderInstanceRequest(fixture, "object", nil)
			request.ExpectedDescriptor = descriptor
			ctx := batchRecorderTestContext(t, request)
			recorder := newNativeRecorderForTest(t, newRecorderTestService(t), nil)

			parent, children, err := recorder.beginBatch(ctx, pipelineGuardPlugin, tc.title, []resourcev2.ActionRequest{request}, nil)
			require.NoError(t, err)
			require.Equal(t, tc.want, parent.Current().Presentation.Title)
			require.Len(t, children, 1)
			require.Equal(t, parent.ID(), children[0].Current().ParentID)
		})
	}
}

func TestNativeRecorderSkippedChildSurvivesRejectedPresentation(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	request := recorderInstanceRequest(fixture, "object", nil)
	ctx := batchRecorderTestContext(t, request)
	service := newRecorderTestService(t)
	notices := make(chan recorderNotice, 2)
	recorder := newNativeRecorderForTest(t, service, func(plugin, id string, err error, unavailable bool) {
		notices <- recorderNotice{plugin: plugin, id: id, err: err, unavailable: unavailable}
	})
	_, children, err := recorder.beginBatch(ctx, pipelineGuardPlugin, "Change resources", []resourcev2.ActionRequest{request}, nil)
	require.NoError(t, err)
	require.Len(t, children, 1)
	child := children[0]
	initial := child.Current().Presentation

	var invalid resourcev2.ActivityPresentation
	skipBatchRecording(child, invalid)
	notice := receiveConsentTest(t, notices)
	require.Equal(t, child.ID(), notice.id)
	require.ErrorIs(t, notice.err, hostactivity.ErrTaskPresentation)
	require.False(t, notice.unavailable)

	child.Observe(ActionSnapshot{
		Sequence: 2, Event: ActionEventDTO{Type: sdkaction.EventComplete, Activity: nil, Data: nil, Error: nil},
		Terminal: true, ResultUnavailable: false,
	})
	record := child.Current()
	require.Equal(t, string(sdkaction.OutcomeCancelled), record.Task.State)
	require.Equal(t, initial, record.Presentation)
	for _, item := range service.Snapshot().Records {
		if item.ID == child.ID() {
			require.True(t, item.BatchSkipped)
			return
		}
	}
	t.Fatal("skipped child missing from activity")
}

func TestNativeRecorderBatchRequiresOwnedCallerAndCommitsExactChildren(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Scope = sdkaction.ScopeInstance
	fixture.list[0].Effect = sdkaction.EffectWrite
	first := recorderInstanceRequest(fixture, "one", new("first-incarnation"))
	second := recorderInstanceRequest(fixture, "two", nil)
	first.ExpectedDescriptor, second.ExpectedDescriptor = &fixture.list[0], &fixture.list[0]
	requests := []resourcev2.ActionRequest{first, second}
	service := newRecorderTestService(t)
	recorder := newNativeRecorderForTest(t, service, nil)
	ctx := batchRecorderTestContext(t, first)

	foreign := invocation.NewScope(invocation.KindWindow).Context(ctx)
	_, _, err := recorder.beginBatch(foreign, pipelineGuardPlugin, "Change resources", requests, nil)
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	_, _, err = recorder.beginBatch(ctx, "other-plugin", "Change resources", requests, nil)
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	require.Empty(t, service.Snapshot().Records)

	invalid := second
	invalid.Reference.Address.ID = ""
	_, _, err = recorder.beginBatch(ctx, pipelineGuardPlugin, "Change resources", []resourcev2.ActionRequest{first, invalid}, nil)
	require.Error(t, err)
	require.Empty(t, service.Snapshot().Records, "a rejected child must not leave a partial batch")

	cancelCalls := 0
	parent, children, err := recorder.beginBatch(ctx, pipelineGuardPlugin, "Change resources", requests, func() error {
		cancelCalls++
		return nil
	})
	require.NoError(t, err)
	require.Len(t, service.Snapshot().Records, 3)
	require.Len(t, children, len(requests))
	require.Equal(t, "available", parent.Current().Task.Cancellation)
	_, err = service.RequestCancellation(parent.ID())
	require.Error(t, err, "the generic path must not cancel another window's batch")
	require.Zero(t, cancelCalls)
	require.Equal(t, "available", parent.Current().Task.Cancellation)
	for i, child := range children {
		record := child.Current()
		require.Equal(t, parent.ID(), record.ParentID)
		require.Equal(t, "unsupported", record.Task.Cancellation)
		require.NotNil(t, record.Source.Resource)
		require.Equal(t, requests[i].Reference, record.Source.Resource.Reference)
	}
}

func TestRetryReconfirmsFreshInputAndRejectsChangedTypeReplay(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 2)
	for i := range fixture.list {
		fixture.list[i].Effect = sdkaction.EffectWrite
	}
	fixture.catalog.Resource.Types[0].Capabilities[0].Scope[0] = resourcev2.ScopeConstraint{
		Dimension: "namespace", Match: resourcev2.ScopeAny, Values: nil,
	}
	allow := true
	permitted := invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, _ invocation.Target) error {
		if !allow {
			return errors.New("action no longer allowed")
		}
		return nil
	})
	hub, provider, ctx := newPipelineGuardHub(t, fixture, permitted)
	service := usePipelineGuardRecorder(t, hub)
	request := pipelineGuardRequest(fixture)
	provider.replyErr = resourcev2.NewError("CONFLICT", "provider rejected the action")
	_, err := hub.Action(ctx, pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "CONFLICT")
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	root := records[0]
	require.Equal(t, string(sdkaction.OutcomeFailed), root.Task.State)
	require.Equal(t, request.TypeTarget, root.TypeTarget)
	require.NotNil(t, root.Action)
	require.Equal(t, root.ID, root.RetryRootID)
	require.EqualValues(t, 1, root.Attempt)

	prompts := make(chan access.Confirmation, 8)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, confirmation access.Confirmation) (bool, error) {
		prompts <- confirmation
		return false, nil
	})))

	for _, change := range []struct {
		name string
		edit func(*resourcev2.ActionRequest)
	}{
		{name: "action", edit: func(input *resourcev2.ActionRequest) { input.Action = fixture.list[0].ID }},
		{name: "scope", edit: func(input *resourcev2.ActionRequest) {
			input.TypeTarget.Scope[0] = resourcev2.ScopeConstraint{Dimension: "namespace", Match: resourcev2.ScopeAny, Values: nil}
		}},
		{name: "forged operation ID", edit: func(input *resourcev2.ActionRequest) { input.OperationID = root.ID }},
	} {
		t.Run(change.name, func(t *testing.T) {
			attempt := ownActionRequest(request)
			change.edit(&attempt)
			record, retryErr := hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: attempt, RetryOf: root.ID})
			require.Error(t, retryErr)
			require.Empty(t, record.ID)
		})
	}
	record, err := hub.RetryAction(invocation.HostContext(ctx), pipelineGuardPlugin, RetryRequest{Request: request, RetryOf: root.ID})
	requirePipelineCode(t, err, "FORBIDDEN")
	require.Empty(t, record.ID)
	allow = false
	record, err = hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: request, RetryOf: root.ID})
	allow = true
	requirePipelineCode(t, err, "FORBIDDEN")
	require.Empty(t, record.ID)
	require.Empty(t, prompts)
	require.EqualValues(t, 1, provider.dispatches.Load())
	require.Len(t, service.Snapshot().Records, 1)

	fresh := request.Input.Map["name"]
	fresh.String = "fresh retry argument"
	request.Input.Map["name"] = fresh
	retry, err := hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: request, RetryOf: root.ID})
	requirePipelineCode(t, err, "DECLINED")
	require.NotEmpty(t, retry.ID)
	require.NotEqual(t, root.ID, retry.ID)
	require.Empty(t, retry.ParentID)
	require.Equal(t, root.Action, retry.Action)
	require.Equal(t, string(sdkaction.OutcomeDenied), retry.Task.State)
	prompt := receiveConsentTest(t, prompts)
	require.Equal(t, root.Action.Digest, prompt.DescriptorDigest)
	var shown actionConsentArguments
	require.NoError(t, json.Unmarshal([]byte(prompt.ArgumentsJSON), &shown))
	require.Equal(t, request.TypeTarget, shown.TypeTarget)
	require.Equal(t, fresh, shown.Input.Map["name"])
	require.EqualValues(t, 1, provider.dispatches.Load())

	record, err = hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: request, RetryOf: root.ID})
	requirePipelineCode(t, err, "CONFLICT")
	require.Empty(t, record.ID)

	fixture.catalog.Stamp.Changes++
	fixture.list[1].Label = "Changed action label"
	record, err = hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: request, RetryOf: retry.ID})
	require.Error(t, err)
	require.Empty(t, record.ID)
	require.Empty(t, prompts)
	records = service.Snapshot().Records
	require.Len(t, records, 2)
	for _, recorded := range records {
		if recorded.ID != root.ID {
			require.Equal(t, retry.ID, recorded.ID)
			require.Equal(t, root.ID, recorded.RetryRootID)
			require.EqualValues(t, 2, recorded.Attempt)
		}
	}
	require.EqualValues(t, 1, provider.dispatches.Load())
}

func TestRetryRejectsChangedIncarnationAndUnobservedOutcome(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Scope = sdkaction.ScopeInstance
	fixture.list[0].Effect = sdkaction.EffectWrite
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	service := usePipelineGuardRecorder(t, hub)
	request := recorderInstanceRequest(fixture, "object", new("original"))
	provider.replyErr = resourcev2.NewError("CONFLICT", "action failed")
	_, err := hub.Action(ctx, pipelineGuardPlugin, request)
	require.Error(t, err)
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	root := records[0]
	require.Equal(t, string(sdkaction.OutcomeFailed), root.Task.State)

	for _, incarnation := range []*string{nil, new("replacement")} {
		attempt := request
		attempt.Reference.Incarnation = incarnation
		record, retryErr := hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: attempt, RetryOf: root.ID})
		requirePipelineCode(t, retryErr, "CONFLICT")
		require.Empty(t, record.ID)
	}
	require.Len(t, service.Snapshot().Records, 1)

	provider.replyErr = MarkOutcomeUnknown(provider.replyErr)
	_, err = hub.Action(ctx, pipelineGuardPlugin, request)
	require.Error(t, err)
	records = service.Snapshot().Records
	require.Len(t, records, 2)
	for _, candidate := range records {
		if candidate.ID == root.ID {
			continue
		}
		require.Equal(t, string(sdkaction.OutcomeUnknown), candidate.Task.State)
		record, retryErr := hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: request, RetryOf: candidate.ID})
		requirePipelineCode(t, retryErr, "CONFLICT")
		require.Empty(t, record.ID)
	}
	require.Len(t, service.Snapshot().Records, 2)
	require.EqualValues(t, 2, provider.dispatches.Load())
}

// acquireCountingHost counts the plugin sources a hub asks for.
type acquireCountingHost struct {
	Host
	acquired *int
}

func (h acquireCountingHost) Acquire(ctx context.Context, plugin string, route resourcev2.AccessRoute) (Source, func(), error) {
	*h.acquired++
	return h.Host.Acquire(ctx, plugin, route)
}

func TestRetryRefusesARunThatAFindingStartedBeforeAnyPluginCall(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Scope = sdkaction.ScopeInstance
	fixture.list[0].Effect = sdkaction.EffectWrite
	declaresDryRun(&fixture.list[0])
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	hub.SetBroker(NewBroker(brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
	service := usePipelineGuardRecorder(t, hub)
	request := recorderInstanceRequest(fixture, "object", new("original"))
	provider.replyErr = resourcev2.NewError("CONFLICT", "action failed")
	_, err := hub.Action(WithOrigin(ctx, fixtureOrigin()), pipelineGuardPlugin, request)
	require.Error(t, err)
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeFailed), records[0].Task.State)
	require.False(t, records[0].RetryEligible)

	var acquired int
	hub.host = acquireCountingHost{Host: hub.host, acquired: &acquired}
	record, err := hub.RetryAction(ctx, pipelineGuardPlugin, RetryRequest{Request: request, RetryOf: records[0].ID})

	// As the window is told it.
	shown := classifyRunError(err, false)
	requirePipelineCode(t, shown, "CONFLICT")
	require.ErrorContains(t, shown, "Run it again from the finding.")
	require.Empty(t, record.ID)
	require.Zero(t, acquired)
	require.EqualValues(t, 1, provider.dispatches.Load())
	require.Len(t, service.Snapshot().Records, 1)
}

// The caller names the plugin apart from the attempt, so the attempt must be that plugin's before anything of the plugin is looked up.
func TestRetryRefusesAnotherPluginsOrAMissingAttemptBeforeAnyPluginCall(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Scope = sdkaction.ScopeInstance
	fixture.list[0].Effect = sdkaction.EffectWrite
	declaresDryRun(&fixture.list[0])
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	hub.SetBroker(NewBroker(brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
	service := usePipelineGuardRecorder(t, hub)
	request := recorderInstanceRequest(fixture, "object", new("original"))
	provider.replyErr = resourcev2.NewError("CONFLICT", "action failed")
	_, err := hub.Action(WithOrigin(ctx, fixtureOrigin()), pipelineGuardPlugin, request)
	require.Error(t, err)
	records := service.Snapshot().Records
	require.Len(t, records, 1)

	var acquired int
	hub.host = acquireCountingHost{Host: hub.host, acquired: &acquired}
	for name, attempt := range map[string]struct{ plugin, retryOf string }{
		"another plugin's attempt": {plugin: "another", retryOf: records[0].ID},
		"no such attempt":          {plugin: pipelineGuardPlugin, retryOf: strings.Repeat("0", len(records[0].ID))},
	} {
		record, retryErr := hub.RetryAction(ctx, attempt.plugin, RetryRequest{Request: request, RetryOf: attempt.retryOf})

		shown := classifyRunError(retryErr, false)
		requirePipelineCode(t, shown, "CONFLICT")
		require.ErrorContains(t, shown, "The selected action attempt cannot be retried.", name)
		require.NotContains(t, shown.Error(), "finding", name)
		require.Empty(t, record.ID, name)
		require.Zero(t, acquired, name)
	}
}

func recorderTestPresentation(plugin string) resourcev2.ActivityPresentation {
	return resourcev2.ActivityPresentation{
		Title: "Work",
		Actions: []resourcev2.ActivityAction{{
			ID: "view", Kind: "navigate-resource", Label: "View resource",
			Target: &resourcev2.ResourceNavigationIntent{
				PluginID: plugin, TargetID: "target", Representation: "default",
				Route: resourcev2.AccessRoute{Connection: "connection"},
				Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
					Provider: plugin, Authority: "authority", Type: "resource", ID: "object",
					Scope: []resourcev2.ScopeEntry{},
				}},
			},
		}},
	}
}

func TestProviderUpdatesPreserveContextualNavigationThroughCompletion(t *testing.T) {
	service := newRecorderTestService(t)
	initial := recorderTestPresentation("alpha")
	recording, err := NewRecorder(service, nil, nil).Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, &initial, "")
	require.NoError(t, err)
	result := &resourcev2.Value{Kind: "string", String: "private business result"}
	recording.Observe(ActionSnapshot{Sequence: 1, Event: ActionEventDTO{
		Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Provider phase"}, Data: result,
	}})
	recording.Observe(ActionSnapshot{Sequence: 2, Terminal: true, Event: ActionEventDTO{
		Type: sdkaction.EventComplete, Data: result,
	}})
	finished := recording.Current()
	require.Equal(t, "Provider phase", finished.Presentation.Title, "completion must fold in queued progress")
	require.Equal(t, initial.Actions, finished.Presentation.Actions)
	require.Nil(t, finished.Data, "activity must not retain business output")
	require.Equal(t, "succeeded", finished.Task.State)
	require.Equal(t, "unsupported", finished.Task.Cancellation)
}

type recorderNotice struct {
	plugin, id  string
	err         error
	unavailable bool
}

func TestForeignProviderPresentationCannotPoisonTerminalOutcome(t *testing.T) {
	service := newRecorderTestService(t)
	notices := make(chan recorderNotice, 4)
	recorder := NewRecorder(service, func(plugin, id string, err error, unavailable bool) {
		notices <- recorderNotice{plugin, id, err, unavailable}
	}, nil)
	initial := recorderTestPresentation("alpha")
	recording, err := recorder.Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, &initial, "")
	require.NoError(t, err)
	foreign := recorderTestPresentation("beta")
	recording.Observe(ActionSnapshot{Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventReady, Activity: &foreign}})
	recording.Observe(ActionSnapshot{Sequence: 2, Event: ActionEventDTO{
		Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Accepted phase"},
	}})
	recording.Observe(ActionSnapshot{Sequence: 3, Event: ActionEventDTO{Type: sdkaction.EventProgress, Activity: &foreign}})
	recording.Observe(ActionSnapshot{Sequence: 4, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete, Activity: &foreign}})
	finished := recording.Current()
	require.Len(t, notices, 3, "each rejected update must be reported")
	for range 3 {
		n := <-notices
		require.Equal(t, "alpha", n.plugin)
		require.Equal(t, recording.ID(), n.id)
		require.ErrorIs(t, n.err, hostactivity.ErrTaskPresentation)
		require.False(t, n.unavailable, "rejected metadata does not imply observation loss")
	}
	require.Equal(t, "succeeded", finished.Task.State)
	require.Equal(t, "Accepted phase", finished.Presentation.Title)
	require.Equal(t, initial.Actions, finished.Presentation.Actions)
}

func TestRecorderReportsUndurableProgressAndKeepsCommittedRecord(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	service, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Shutdown()) })

	notices := make(chan recorderNotice, 2)
	recorder := NewRecorder(service, func(plugin, id string, err error, unavailable bool) {
		notices <- recorderNotice{plugin, id, err, unavailable}
	}, nil)
	recording, err := recorder.Begin(t.Context(), "alpha", resourcev2.ActionRequest{Action: "restart"}, nil, "")
	require.NoError(t, err)
	before := recording.Current()

	require.NoError(t, root.Remove("activity-history.json"))
	require.NoError(t, root.MkdirAll("activity-history.json", 0700))
	blocked := true
	t.Cleanup(func() {
		if blocked {
			require.NoError(t, root.Remove("activity-history.json"))
		}
	})
	recording.Observe(ActionSnapshot{Sequence: 1, Event: ActionEventDTO{
		Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Waiting for completion"},
	}})
	select {
	case n := <-notices:
		require.Equal(t, "alpha", n.plugin)
		require.Equal(t, recording.ID(), n.id)
		require.Error(t, n.err)
		require.True(t, n.unavailable)
	case <-time.After(2 * time.Second):
		t.Fatal("progress storage failure was not reported")
	}
	require.Equal(t, before, recording.Current(), "an undurable update cannot replace the current observation")

	require.NoError(t, root.Remove("activity-history.json"))
	blocked = false
	recording.Observe(ActionSnapshot{Sequence: 2, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
	finished := recording.Current()
	require.Equal(t, "succeeded", finished.Task.State)
	require.Equal(t, "Waiting for completion", finished.Presentation.Title)
}

func TestActivityStoresCancelledAndUnknownOutcomes(t *testing.T) {
	service := newRecorderTestService(t)
	recorder := NewRecorder(service, nil, nil)
	for _, tc := range []struct {
		event sdkaction.EventType
		state string
	}{
		{sdkaction.EventCancelled, "cancelled"},
		{sdkaction.EventUnknown, "unknown"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			recording, err := recorder.Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, nil, "")
			require.NoError(t, err)
			snapshot := ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: tc.event}}
			if tc.event == sdkaction.EventUnknown {
				snapshot.Event.Error = apperror.ForResource(resourcev2.NewError("NOT_FOUND", ""), "request")
			}
			recording.Observe(snapshot)
			finished := recording.Current()
			require.Equal(t, tc.state, finished.Task.State)
			if tc.event == sdkaction.EventUnknown {
				require.Equal(t, "observation-lost", finished.Task.UnknownReason)
				require.Equal(t, snapshot.Event.Error.Detail, finished.Presentation.Details)
			}
		})
	}
}

func TestRecorderLogsDelayedProgressFailureWithoutWarningAfterHistoryClear(t *testing.T) {
	service := newRecorderTestService(t)
	var notice recorderNotice
	recorder := &nativeRecorder{
		service: service,
		onError: func(plugin, id string, err error, unavailable bool) {
			notice = recorderNotice{plugin, id, err, unavailable}
		},
	}
	recording, err := recorder.Begin(t.Context(), "alpha", resourcev2.ActionRequest{Action: "restart"}, nil, "")
	require.NoError(t, err)
	recording.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
	require.NoError(t, service.ClearHistory())
	require.Empty(t, service.Snapshot().Records)

	// The timer can finish a failed write before terminal commit but deliver its
	// error after history is cleared.
	writeErr := errors.New("progress write failed")
	recorder.reportProgressError("native:alpha", recording.ID(), writeErr)
	require.ErrorIs(t, notice.err, writeErr)
	require.Equal(t, "alpha", notice.plugin)
	require.Equal(t, recording.ID(), notice.id)
	require.False(t, notice.unavailable, "a missing task is not evidence of unfinished work")
}

func TestRecorderCurrentReturnsDetachedTerminalAfterHistoryClear(t *testing.T) {
	service := newRecorderTestService(t)
	initial := recorderTestPresentation("alpha")
	recording, err := NewRecorder(service, nil, nil).Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, &initial, "")
	require.NoError(t, err)
	recording.Observe(ActionSnapshot{Sequence: 1, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventComplete}})
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	durable := records[0].Record
	require.Equal(t, "succeeded", durable.Task.State)
	require.NoError(t, service.ClearHistory())
	require.Empty(t, service.Snapshot().Records)

	acknowledged := recording.Current()
	require.Equal(t, durable, acknowledged)
	acknowledged.Task.State = "failed"
	acknowledged.Presentation.Actions[0].Target.PluginID = "foreign"
	require.Equal(t, durable, recording.Current(), "callers must not mutate the retained acknowledgment")
	require.Empty(t, service.Snapshot().Records, "reading the acknowledgment must not restore cleared history")
}

func TestActivitySeparatesUnavailableResultFromKnownSuccess(t *testing.T) {
	service := newRecorderTestService(t)
	rejected := make(chan error, 2)
	recorder := NewRecorder(service, func(_ string, _ string, err error, _ bool) { rejected <- err }, nil)
	recording, err := recorder.Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, nil, "")
	require.NoError(t, err)
	recording.Observe(ActionSnapshot{
		Sequence:          1,
		Event:             ActionEventDTO{Type: sdkaction.EventComplete},
		Terminal:          true,
		ResultUnavailable: true,
	})
	finished := recording.Current()
	require.Equal(t, "succeeded", finished.Task.State)
	require.Contains(t, finished.Presentation.Details, "result could not be included")
	recording.Observe(ActionSnapshot{Sequence: 2, Event: ActionEventDTO{Type: sdkaction.EventProgress}})
	recording.Observe(ActionSnapshot{Sequence: 3, Terminal: true, Event: ActionEventDTO{Type: sdkaction.EventError}})
	require.Empty(t, rejected, "late observations must not reach the store or emit a warning")
	require.Equal(t, finished, recording.Current())
}

func TestARunThatLostItsPluginSaysSoAndKeepsItsLastMessage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cause   error
		message string
	}{
		{"the plugin is gone", status.Error(codes.Unavailable, "resource transport failed"), "The plugin stopped."},
		{"no answer came in time", context.DeadlineExceeded, "No answer in time."},
		{"nobody knows why", errors.New("the reply was lost"), "Contact lost."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recording, err := NewRecorder(newRecorderTestService(t), nil, nil).Begin(t.Context(), "alpha", resourcev2.ActionRequest{}, nil, "")
			require.NoError(t, err)
			recording.Observe(ActionSnapshot{Sequence: 1, Event: ActionEventDTO{Type: sdkaction.EventProgress, Activity: &resourcev2.ActivityPresentation{Title: "Update", Message: "Waiting for 4 objects."}}})
			recording.Observe(ActionSnapshot{Sequence: 2, Terminal: true, Event: unobservedActionEvent(tc.cause, "request")})
			finished := recording.Current()
			require.Equal(t, "unknown", finished.Task.State)
			require.Equal(t, tc.message, finished.Presentation.Message)
			require.Equal(t, "Last message: Waiting for 4 objects.", finished.Presentation.Details)
		})
	}
}

func TestARunThatFindsTooMuchOpenSaysSo(t *testing.T) {
	request := recorderInstanceRequest(newRegistryFixture(t, 1, 1), "object", nil)
	ctx := batchRecorderTestContext(t, request)
	service := newRecorderTestService(t)
	recorder := newNativeRecorderForTest(t, service, nil)
	for {
		if _, err := service.BeginOwnedTask(nativeActionOwnerPrefix+pipelineGuardPlugin, sdkactivity.Spec{
			Presentation: resourcev2.ActivityPresentation{Title: "Open"},
		}, nil); err != nil {
			require.ErrorIs(t, err, hostactivity.ErrLimit)
			break
		}
	}
	_, one := recorder.Begin(ctx, pipelineGuardPlugin, request, nil, "")
	_, _, many := recorder.beginBatch(ctx, pipelineGuardPlugin, "Change", []resourcev2.ActionRequest{request}, nil)
	for _, err := range []error{one, many} {
		var refused *apperror.AppError
		require.ErrorAs(t, err, &refused)
		require.Equal(t, apperror.TypeResourceLimit, refused.Type)
		require.Equal(t, "Too much is still running for this plugin.", refused.Detail)
	}
}

func TestTheLimitOfAllIsNotBlamedOnOnePlugin(t *testing.T) {
	var refused *apperror.AppError
	require.ErrorAs(t, notBegun(fmt.Errorf("begin: %w", hostactivity.ErrHostLimit)), &refused)
	require.Equal(t, "Too much is still running.", refused.Detail)
}

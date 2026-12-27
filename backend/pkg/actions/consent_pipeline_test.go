package actions

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type pipelineConsentApprover func(context.Context, access.Confirmation) (bool, error)

func (p pipelineConsentApprover) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	return p(ctx, req)
}

func requireActionConsent(f *registryFixture, streaming bool, effect sdkaction.Effect) {
	f.list[0].Streaming = streaming
	f.list[0].Effect = effect
	f.list[0].Confirmation = &sdkaction.Confirmation{Title: "Confirm action", Message: "Check the selected scope.", Label: "Continue"}
}

func receiveConsentTest[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(30 * time.Second): // Only for a step that hangs: a busy machine takes seconds.
		t.Fatal("consent step did not finish")
		var zero T
		return zero
	}
}

func TestHumanDestructiveActionsDenyBeforeDispatchInEveryLane(t *testing.T) {
	for _, lane := range []struct {
		name      string
		streaming bool
		tracked   bool
	}{
		{name: "unary", streaming: false, tracked: false},
		{name: "stream", streaming: true, tracked: false},
		{name: "tracked unary", streaming: false, tracked: true},
		{name: "tracked stream", streaming: true, tracked: true},
	} {
		t.Run(lane.name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			requireActionConsent(fixture, lane.streaming, sdkaction.EffectDestructive)
			hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
			service := usePipelineGuardRecorder(t, hub)
			presented := make(chan access.Confirmation, 4)
			hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
				presented <- req
				return false, nil
			})))
			request := pipelineGuardRequest(fixture)
			activity, err := runConsentLane(ctx, hub, request, lane.streaming, lane.tracked)
			requirePipelineCode(t, err, "DECLINED")
			require.Zero(t, provider.dispatches.Load())
			require.Zero(t, hub.Runs().Count())
			confirmation := receiveConsentTest(t, presented)
			require.Equal(t, TargetOfRequest(pipelineGuardPlugin, request).Invocation(request.Action), confirmation.Target)
			require.Equal(t, string(invocation.KindWindow), confirmation.Kind)
			wire, err := json.Marshal(confirmation)
			require.NoError(t, err)
			var fields map[string]any
			require.NoError(t, json.Unmarshal(wire, &fields))
			require.Equal(t, "window", fields["kind"], "the consent window reads the caller's kind under this key, with these values")
			require.NotContains(t, fields, "origin")
			require.Equal(t, string(sdkaction.EffectDestructive), confirmation.Effect)
			require.Equal(t, "exact", confirmation.Stage)
			require.True(t, confirmation.ProviderDeclared)
			require.Equal(t, "Confirm action", confirmation.Title)
			require.Equal(t, "Check the selected scope.", confirmation.Message)
			var display actionConsentArguments
			require.NoError(t, json.Unmarshal([]byte(confirmation.ArgumentsJSON), &display))
			require.Nil(t, display.Reference)
			require.Equal(t, request.TypeTarget, display.TypeTarget)
			records := service.Snapshot().Records
			require.Len(t, records, 1)
			require.Equal(t, string(sdkaction.OutcomeDenied), records[0].Task.State)
			if lane.tracked {
				require.Equal(t, records[0].ID, activity.ID)
			}
		})
	}
}

func runConsentLane(ctx context.Context, hub *Hub, input resourcev2.ActionRequest, streaming, tracked bool) (sdkactivity.Record, error) {
	if tracked {
		return hub.StartResourceAction(ctx, sdkactivity.StartResourceActionRequest{
			PluginID: pipelineGuardPlugin, Request: input, Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
		})
	}
	if streaming {
		_, err := hub.StreamAction(ctx, pipelineGuardPlugin, input)
		return sdkactivity.Record{}, err
	}
	_, err := hub.Action(ctx, pipelineGuardPlugin, input)
	return sdkactivity.Record{}, err
}

func TestHumanActionConsentShowsExactReferenceAndIncarnation(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectRead)
	fixture.list[0].Scope = sdkaction.ScopeInstance
	fixture.list[0].ParamsSchema = nil
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	presented := make(chan access.Confirmation, 1)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, req access.Confirmation) (bool, error) {
		presented <- req
		return false, nil
	})))

	request := pipelineGuardRequest(fixture)
	request.Reference = resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
		Provider: request.TypeTarget.Provider, Authority: request.TypeTarget.Authority, Type: request.TypeTarget.Type, ID: "deployment-1",
		Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}},
	}}
	request.TypeTarget = nil
	request.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"revision": {Kind: "uint64", Uint: "18446744073709551615"},
		"delta":    {Kind: "double", Double: math.Copysign(0, -1)},
	}}

	for _, incarnation := range []string{"", "instance-8"} {
		if incarnation != "" {
			request.Reference.Incarnation = new(incarnation)
		}
		_, err := hub.Action(ctx, pipelineGuardPlugin, request)
		requirePipelineCode(t, err, "DECLINED")
		confirmation := receiveConsentTest(t, presented)
		require.Equal(t, request.Action, confirmation.Target.Action)
		require.Equal(t, request.Reference.Address.ID, confirmation.Target.Object)
		require.Equal(t, incarnation, confirmation.Incarnation)
		var display actionConsentArguments
		require.NoError(t, json.Unmarshal([]byte(confirmation.ArgumentsJSON), &display))
		require.Equal(t, &request.Reference, display.Reference)
		require.Nil(t, display.TypeTarget)
		require.Equal(t, "18446744073709551615", display.Input.Map["revision"].Uint)
		require.True(t, math.Signbit(display.Input.Map["delta"].Double))
	}
	require.Zero(t, provider.dispatches.Load())
}

func TestReadConfirmationFailsClosedWithoutActivity(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectRead)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	service := usePipelineGuardRecorder(t, hub)
	request := pipelineGuardRequest(fixture)
	_, err := hub.Action(ctx, pipelineGuardPlugin, request)
	requirePipelineCode(t, err, "CONFIRMATION_UNAVAILABLE")
	require.Zero(t, provider.dispatches.Load())
	require.Empty(t, service.Snapshot().Records)

	_, err = hub.Action(invocation.HostContext(t.Context()), pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
	require.Empty(t, service.Snapshot().Records)
}

func holdActionConsent(hub *Hub) (<-chan access.Confirmation, chan<- struct{}) {
	presented := make(chan access.Confirmation, 1)
	approve := make(chan struct{})
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(ctx context.Context, req access.Confirmation) (bool, error) {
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

func TestHumanApprovalRechecksTypeScopeAndCurrentEvidence(t *testing.T) {
	for _, change := range []string{"expiry", "descriptor", "catalog", "authority"} {
		t.Run(change, func(t *testing.T) {
			testHumanConsentRecheck(t, change)
		})
	}
}

func testHumanConsentRecheck(t *testing.T, change string) {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectWrite)
	request := pipelineGuardRequest(fixture)
	target := TargetOfRequest(pipelineGuardPlugin, request).Invocation(request.Action)
	var revoked atomic.Bool
	hub, provider, ctx := newPipelineGuardHub(t, fixture, invocation.AuthorizeFunc(func(_ invocation.Principal, op string, actual invocation.Target) error {
		if op == "resource.Action" && revoked.Load() && actual.Scope["query-scope"] == target.Scope["query-scope"] {
			return errors.New("selection no longer permitted")
		}
		return nil
	}))
	service := usePipelineGuardRecorder(t, hub)
	presented, approve := holdActionConsent(hub)
	fakeNow := time.Now()
	var advanced atomic.Bool
	hub.registry.now = func() time.Time {
		if advanced.Load() {
			return fakeNow.Add(2 * registryFreshness)
		}
		return fakeNow
	}
	done := make(chan error, 1)
	go func() {
		_, err := hub.Action(ctx, pipelineGuardPlugin, request)
		done <- err
	}()
	confirmation := receiveConsentTest(t, presented)
	require.Equal(t, target, confirmation.Target)
	require.Empty(t, confirmation.Target.Object)
	require.Zero(t, provider.dispatches.Load())
	require.Len(t, service.Snapshot().Records, 1, "record the attempt before asking")

	code := "RESET_REQUIRED"
	switch change {
	case "expiry":
		advanced.Store(true)
	case "descriptor":
		fixture.list[0].Confirmation.Message = "A different warning."
		advanced.Store(true)
	case "catalog":
		moveCatalog(fixture, movedCatalogs()["its type is another of the same name"].change)
	case "authority":
		code = "FORBIDDEN"
		revoked.Store(true)
	}
	close(approve)
	err := receiveConsentTest(t, done)
	if change == "expiry" {
		require.NoError(t, err)
		require.EqualValues(t, 1, provider.dispatches.Load())
		return
	}
	requirePipelineCode(t, err, code)
	require.Zero(t, provider.dispatches.Load())
}

func TestGenerationShutdownCancelsPendingTrackedStreamConsent(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, true, sdkaction.EffectDestructive)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	service := usePipelineGuardRecorder(t, hub)
	presented, _ := holdActionConsent(hub)
	result := make(chan error, 1)
	request := pipelineGuardRequest(fixture)
	go func() {
		_, err := runConsentLane(ctx, hub, request, true, true)
		result <- err
	}()
	receiveConsentTest(t, presented)
	stopped := make(chan struct{})
	go func() {
		hub.Runs().StopPlugin(pipelineGuardPlugin)
		close(stopped)
	}()
	receiveConsentTest(t, stopped)
	requirePipelineCode(t, receiveConsentTest(t, result), "CANCELLED")
	require.Zero(t, provider.dispatches.Load())
	require.Zero(t, hub.Runs().Count())
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeCancelled), records[0].Task.State)
}

func TestStreamRetirementCancelsApprovalRefresh(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, true, sdkaction.EffectDestructive)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	service := usePipelineGuardRecorder(t, hub)
	presented, approve := holdActionConsent(hub)

	var expired atomic.Bool
	now := time.Now()
	hub.registry.now = func() time.Time {
		if expired.Load() {
			return now.Add(2 * registryFreshness)
		}
		return now
	}
	refreshing := make(chan struct{})
	fixture.load = func(loadCtx context.Context, _ string) (Catalog, error) {
		if !expired.Load() {
			return fixture.catalog, nil
		}
		close(refreshing)
		<-loadCtx.Done()
		return Catalog{}, loadCtx.Err()
	}

	request := pipelineGuardRequest(fixture)
	result := make(chan error, 1)
	go func() {
		_, err := runConsentLane(ctx, hub, request, true, true)
		result <- err
	}()
	receiveConsentTest(t, presented)
	expired.Store(true)
	close(approve)
	receiveConsentTest(t, refreshing)

	stopped := make(chan struct{})
	go func() {
		hub.Runs().StopPlugin(pipelineGuardPlugin)
		close(stopped)
	}()
	receiveConsentTest(t, stopped)
	require.NoError(t, fixture.catalog.Stamp.Generation.Err(), "retirement must not need to stop the provider before draining its reservation")
	requirePipelineCode(t, receiveConsentTest(t, result), "CANCELLED")
	require.Zero(t, provider.dispatches.Load())
	require.Zero(t, hub.Runs().Count())
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeCancelled), records[0].Task.State)
}

func TestConsentShutdownWaitsForPendingUnaryActivity(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectDestructive)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	usePipelineGuardRecorder(t, hub)
	presented, _ := holdActionConsent(hub)
	entered, recorded := make(chan ActionSnapshot, 1), make(chan sdkactivity.Record, 1)
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	hub.SetRecorder(pendingGateRecorder{Recorder: hub.recorder, entered: entered, recorded: recorded, gate: gate})

	request := pipelineGuardRequest(fixture)
	done := make(chan error, 1)
	go func() {
		_, err := hub.Action(ctx, pipelineGuardPlugin, request)
		done <- err
	}()
	receiveConsentTest(t, presented)
	stopped := make(chan struct{})
	go func() {
		hub.StopConsent()
		close(stopped)
	}()
	require.Equal(t, sdkaction.EventCancelled, receiveConsentTest(t, entered).Event.Type)
	select {
	case <-stopped:
		t.Fatal("shutdown passed the pending durable activity")
	case <-time.After(20 * time.Millisecond):
	}
	release()
	require.Equal(t, string(sdkaction.OutcomeCancelled), receiveConsentTest(t, recorded).Task.State)
	receiveConsentTest(t, stopped)
	requirePipelineCode(t, receiveConsentTest(t, done), "CANCELLED")
	require.Zero(t, provider.dispatches.Load())
}

func TestApprovedTrackedUnaryOutlivesAcknowledgedCaller(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectWrite)
	hub, provider, owner := newPipelineGuardHub(t, fixture, nil)
	ctx, cancel := context.WithCancel(owner)
	defer cancel()
	usePipelineGuardRecorder(t, hub)
	presented, approve := holdActionConsent(hub)
	entered, recorded := make(chan ActionSnapshot, 1), make(chan sdkactivity.Record, 1)
	noGate := make(chan struct{})
	close(noGate)
	hub.SetRecorder(pendingGateRecorder{Recorder: hub.recorder, entered: entered, recorded: recorded, gate: noGate})

	validating, resume := make(chan struct{}), make(chan struct{})
	continueValidation := sync.OnceFunc(func() { close(resume) })
	defer continueValidation()
	detached := make(chan error, 1)
	provider.onAction = func(call context.Context) {
		close(validating)
		<-resume
		detached <- call.Err()
	}
	request := pipelineGuardRequest(fixture)
	acknowledged := make(chan error, 1)
	go func() {
		_, err := runConsentLane(ctx, hub, request, false, true)
		acknowledged <- err
	}()
	receiveConsentTest(t, presented)
	close(approve)
	require.NoError(t, receiveConsentTest(t, acknowledged))
	receiveConsentTest(t, validating)
	cancel()
	continueValidation()
	require.NoError(t, receiveConsentTest(t, detached))
	require.Equal(t, string(sdkaction.OutcomeSucceeded), receiveConsentTest(t, recorded).Task.State)
	require.EqualValues(t, 1, provider.dispatches.Load())
}

func TestProviderRetirementRevokesPendingUnaryConsent(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	generation, retire := context.WithCancel(WithProviderGeneration(context.Background(), "provider-generation"))
	defer retire()
	fixture.catalog.Stamp.Generation = generation
	requireActionConsent(fixture, false, sdkaction.EffectRead)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	presented, _ := holdActionConsent(hub)
	done := make(chan error, 1)
	request := pipelineGuardRequest(fixture)
	go func() {
		_, err := hub.Action(ctx, pipelineGuardPlugin, request)
		done <- err
	}()
	confirmation := receiveConsentTest(t, presented)
	require.Equal(t, "provider-generation", confirmation.Generation)
	retire()
	requirePipelineCode(t, receiveConsentTest(t, done), "CANCELLED")
	require.Zero(t, provider.dispatches.Load())
}

func TestStagedHumanActionAsksOnlyWhenStarted(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectDestructive)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	service := usePipelineGuardRecorder(t, hub)
	presented, approve := holdActionConsent(hub)
	terminal := make(chan ActionSnapshot, 1)
	_, start, err := hub.PrepareActivityAction(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture), func(snapshot ActionSnapshot) {
		terminal <- snapshot
	})
	require.NoError(t, err)
	require.Empty(t, service.Snapshot().Records)
	start()
	start()
	receiveConsentTest(t, presented)
	require.Zero(t, provider.dispatches.Load())
	close(approve)
	require.Equal(t, sdkaction.EventComplete, receiveConsentTest(t, terminal).Event.Type)
	require.EqualValues(t, 1, provider.dispatches.Load())
	require.Len(t, service.Snapshot().Records, 1)
}

type consentOperationIDProvider struct {
	*pipelineGuardProvider
	operationIDs chan string
}

func (p consentOperationIDProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureActionCancellation}}, nil
}

func (p consentOperationIDProvider) ActionPrepared(ctx context.Context, req resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return p.Action(ctx, req)
}

func (p consentOperationIDProvider) Action(ctx context.Context, req resourcev2.ActionRequest) (resourcev2.Value, error) {
	p.operationIDs <- req.OperationID
	return p.pipelineGuardProvider.Action(ctx, req)
}

func (consentOperationIDProvider) CancelAction(context.Context, string) (bool, error) {
	return false, errors.New("a unary test did not request cancellation")
}

func TestAuthorizedAgentReusesNativeOperationIdentityWithoutPrompt(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectDestructive)
	request := pipelineGuardRequest(fixture)
	target := TargetOfRequest(pipelineGuardPlugin, request).Invocation(request.Action)
	hub, provider, _ := newPipelineGuardHub(t, fixture, invocation.AuthorizeFunc(func(p invocation.Principal, op string, actual invocation.Target) error {
		if p.Kind() != invocation.KindAgent || op != "resource.Action" || actual.Action != target.Action {
			return errors.New("operation is not the authorized agent action")
		}
		return nil
	}))
	service := usePipelineGuardRecorder(t, hub)
	host, ok := hub.host.(diagnosticHost)
	require.True(t, ok)
	ids := make(chan string, 1)
	host.source.Provider = consentOperationIDProvider{pipelineGuardProvider: provider, operationIDs: ids}
	hub.host = host
	ctx := invocation.NewScope(invocation.KindAgent).Context(t.Context())
	ctx, run, err := NewAgentRecorder(service, nil).Begin(ctx, access.Confirmation{
		PluginID: pipelineGuardPlugin, ConnectionID: request.Route.Connection, Effect: string(sdkaction.EffectDestructive),
		SessionID: "05095e14-58ed-47ae-8174-d13de64b69f2", Target: target,
	})
	require.NoError(t, err)
	_, err = hub.Action(ctx, pipelineGuardPlugin, request)
	require.NoError(t, err, "the relay-authorized action must not ask for a second decision")
	require.Equal(t, run.ID(), receiveConsentTest(t, ids))
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, run.ID(), records[0].ID)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), records[0].Task.State)
}

// Two types that a person reads under one name are told apart in the question by the id of the one that is asked about. A name that is one type's alone needs no id.
func TestTheQuestionSaysTheIDOfATypeWhoseNameAnotherTypeShares(t *testing.T) {
	for name, test := range map[string]struct{ other, id string }{
		"shared": {other: "Widget", id: "type-0001"},
		// The names differ, and the question draws them alike.
		"shared as shown": {other: "\tWidget ", id: "type-0001"},
		"alone":           {other: "Gadget", id: ""},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 2, 1)
			fixture.list[0].Effect = sdkaction.EffectDestructive
			fixture.list[0].Confirmation = pageLaneConfirmation()
			// The action is run on the second type.
			fixture.catalog.Resource.Types[0].DisplayName = test.other
			fixture.catalog.Resource.Types[1].DisplayName = "Widget"
			hub, _, ctx := newPipelineGuardHub(t, fixture, nil)
			usePipelineGuardRecorder(t, hub)
			asked := make(chan access.Confirmation, 1)
			hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, question access.Confirmation) (bool, error) {
				asked <- question
				return true, nil
			})))
			_, err := hub.Action(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture))
			require.NoError(t, err)
			question := <-asked
			require.Equal(t, "Widget", question.Subject.Name, "what a person types to approve is the name alone")
			encoded, err := json.Marshal(question.TypeTarget)
			require.NoError(t, err)
			want := `{"name":"Widget"}`
			if test.id != "" {
				want = `{"name":"Widget","id":"` + test.id + `"}`
			}
			require.JSONEq(t, want, string(encoded))
		})
	}
}

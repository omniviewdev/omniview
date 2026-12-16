package resource

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The host that the read arm runs on (read_host.go): the action hub, under the principal that the host issues for the audience of the readers.

type readProbe struct {
	// ran is told when a run of the action ends, so that a test waits for the run and not for a time.
	ran       chan struct{}
	mu        sync.Mutex
	runs      int
	requester []string
	pinned    []string
	inputs    []resourcev2.ActionRequest
}

func (p *readProbe) run(ctx context.Context, request resourcev2.ActionRequest) (resourcev2.Value, error) {
	session, _ := resourcev2.SessionFromContext(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.runs++
	p.requester = append(p.requester, session.RequesterID)
	if request.ExpectedDescriptor != nil {
		p.pinned = append(p.pinned, request.ExpectedDescriptor.ID)
	}
	p.inputs = append(p.inputs, request)
	p.ran <- struct{}{}
	return resourcev2.Value{Kind: "string", String: "answer"}, nil
}

func (p *readProbe) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runs
}

func readBindingOf(request resourcev2.ActionRequest, action string) viewdata.ReadBinding {
	return viewdata.ReadBinding{
		Plugin: "flat", Action: action, Target: viewdata.ActionTarget{Route: request.Route, Reference: &request.Reference, TypeTarget: nil}, Params: resourcev2.Value{Kind: "", Bool: false, String: "", Int: "", Uint: "", Double: 0, Timestamp: "", List: nil, Map: nil},
	}
}

func TestReadArmRunsAReadActionOncePinnedToItsDescriptorUnderThePrincipalOfItsAudienceAndSharesItAcrossWindows(t *testing.T) {
	probe := &readProbe{ran: make(chan struct{}, 8)}
	provider := &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return canonicalTestCatalog("flat", "opaque"), nil
		},
		GetActionsFunc: advertiseTestActions(
			sdkaction.Descriptor{ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead},
			sdkaction.Descriptor{ID: "remove", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectWrite},
			sdkaction.Descriptor{ID: "stream", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead, Streaming: true},
			sdkaction.Descriptor{ID: "reveal", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead, Confirmation: &sdkaction.Confirmation{Title: "Reveal", Message: "Reveal it?", Label: "Reveal"}},
		),
		ActionFunc: probe.run,
	}
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "flat", setupGRPCProvider(t, provider))
	request := admittedActionRequest(t, ctrl, "flat", "conn-1", "opaque", "inspect")
	arm := ctrl.ReadArm(nil)
	first, second := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	ctx := func(scope *invocation.Scope) context.Context { return scope.Context(t.Context()) }

	opened, err := arm.Open(ctx(first), readBindingOf(request, "inspect"), viewdata.Reader{})
	require.NoError(t, err)
	require.NotEmpty(t, opened.ViewID)
	require.Equal(t, "snapshot", opened.Mode, "an action that follows nothing is read once")
	<-probe.ran
	require.Equal(t, 1, probe.count(), "the action ran once")

	again, err := arm.Open(ctx(second), readBindingOf(request, "inspect"), viewdata.Reader{})
	require.NoError(t, err)
	require.NotEqual(t, opened.ViewID, again.ViewID)
	require.Equal(t, 1, probe.count(), "the second window of the person's audience joins the upstream and asks the plugin nothing")

	probe.mu.Lock()
	require.Equal(t, []string{string(invocation.KindWindow)}, probe.requester, "the action ran under a principal of the audience's own, and not as either window")
	require.Equal(t, []string{"inspect"}, probe.pinned, "the run is pinned to the description that was checked")
	probe.mu.Unlock()

	for _, action := range []string{"remove", "stream", "reveal"} {
		_, err = arm.Open(ctx(first), readBindingOf(request, action), viewdata.Reader{})
		require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err), action)
	}
	_, err = arm.Open(ctx(first), readBindingOf(request, "missing"), viewdata.Reader{})
	require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err), "an action that the target does not offer")
	require.Equal(t, 1, probe.count(), "nothing that was refused ran")

	require.NoError(t, arm.Close(ctx(first), opened.ViewID))
	require.NoError(t, arm.Close(ctx(second), again.ViewID))
}

func TestReadArmValidatesTheJoiningWindowsParamsAgainstFreshDiscovery(t *testing.T) {
	probe := &readProbe{ran: make(chan struct{}, 2)}
	desc := sdkaction.Descriptor{ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead}
	var mu sync.Mutex
	provider := &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return canonicalTestCatalog("flat", "opaque"), nil
		},
		GetActionsFunc: func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			mu.Lock()
			defer mu.Unlock()
			return []sdkaction.Descriptor{desc}, nil
		},
		ActionFunc: probe.run,
	}
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "flat", setupGRPCProvider(t, provider))
	request := admittedActionRequest(t, ctrl, "flat", "conn-1", "opaque", "inspect")
	arm := ctrl.ReadArm(nil)
	first := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	joining := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	binding := readBindingOf(request, "inspect")
	binding.Params = resourcev2.Value{Kind: "string", String: "old input"}
	view, err := arm.Open(first, binding, viewdata.Reader{})
	require.NoError(t, err)
	<-probe.ran
	mu.Lock()
	desc.ParamsSchema = &sdkaction.Schema{}
	mu.Unlock()
	_, err = arm.Open(joining, binding, viewdata.Reader{})
	require.Error(t, err)
	require.NotEqual(t, "RESET_REQUIRED", resourcev2.ErrorCode(err), "validate input before comparing upstream pins")
	require.Equal(t, 1, probe.count())
	require.NoError(t, arm.Close(first, view.ViewID))
}

func TestReadSelfAcknowledgesBaselineAndIgnoresOtherRecords(t *testing.T) {
	ctx := testInvocationContext()
	ctrl, _, provider, target := sourceTestFixture(t)
	interest := acquireNativeRead(ctx, t, ctrl, target, "ifSupported")
	open := sourceNextOpen(t, provider)
	a := coverageObservation(target.Target, "A", "uid1", "1")
	b := coverageObservation(target.Target, "B", "uid2", "1")
	keyA, keyB := coverageAddress(t, a), coverageAddress(t, b)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{a, b}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	follow := recordFollow{key: keyA}
	require.NoError(t, follow.baseline(ctx, interest))
	require.False(t, follow.touched)
	sourceSend(open.stream, sourceReadUpserts(coverageObservation(target.Target, "B", "uid2", "2")))
	awaitNativeRow(ctx, t, interest, keyB, "2")
	require.NoError(t, interest.view(ctx, follow.consume))
	require.False(t, follow.touched)
	sourceSend(open.stream, sourceReadUpserts(coverageObservation(target.Target, "A", "uid1", "2")))
	awaitNativeRow(ctx, t, interest, keyA, "2")
	require.NoError(t, interest.view(ctx, follow.consume))
	require.True(t, follow.touched)
}

func TestReadArmOperationIsTheOneTheActionHubAdmitsARunFor(t *testing.T) {
	require.Equal(t, actions.RunOperation, "resource.Action")
}

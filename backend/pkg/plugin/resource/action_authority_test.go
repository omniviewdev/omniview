package resource

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type actionAuthorityProvider struct{ *bindingTestProvider }

func (p *actionAuthorityProvider) ActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return p.Action(ctx, request)
}

func (*actionAuthorityProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureStreamingActions}}, nil
}

func (p *actionAuthorityProvider) StreamActionPrepared(ctx context.Context, request resourcev2.ActionRequest, _ resourcev2.ResourceType, stream chan<- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]) error {
	return p.StreamAction(ctx, request, stream)
}

func newActionAuthorityProvider(catalog func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)) *actionAuthorityProvider {
	return &actionAuthorityProvider{&bindingTestProvider{
		catalog: catalog,
		mockProvider: &mockProvider{
			GetActionsFunc: advertiseTestActions(sdkaction.Descriptor{ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead}),
			ActionFunc: func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				return resourcev2.Value{Kind: "bool", Bool: true}, nil
			},
		},
	}}
}

func TestActionAuthorityReassignmentFencesCachedPlan(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctx := testInvocationContext()
	epoch := bindingTestEpoch(t)
	catalog := bindingTestCatalog(t, epoch, "unchanged", "before")
	provider := newActionAuthorityProvider(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return catalog, nil
	})
	var dispatched []string
	provider.ActionFunc = func(_ context.Context, input resourcev2.ActionRequest) (resourcev2.Value, error) {
		dispatched = append(dispatched, input.Reference.Address.Authority)
		return resourcev2.Value{Kind: "bool", Bool: true}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	request := admittedActionRequest(t, ctrl, "p1", bindingTestRequest().Route.Connection, "objects", "inspect")

	target := referenceTarget("p1", request.Route, request.Reference)
	target.Action = request.Action
	host := actionHost{ctrl}
	admitted, err := host.Admit(ctx, "resource.Action", target)
	require.NoError(t, err)
	source, cleanup, err := host.Acquire(admitted, "p1", request.Route)
	require.NoError(t, err)
	defer cleanup()
	plan, err := ctrl.Registry().Resolve(source.Context, source, "p1", request, new(false))
	require.NoError(t, err)

	// The native revision and client binding stay the same. Only the durable
	// authority changes when another operation observes the new backing.
	catalog = bindingTestCatalog(t, epoch, "unchanged", "after")
	current, err := ctrl.ResolveTarget(ctx, "p1", bindingTestRequest())
	require.NoError(t, err)
	require.NotEqual(t, request.Reference.Address.Authority, current.Target.Authority)
	require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(plan.Check(plan.Context)))

	_, err = ctrl.Action(ctx, "p1", request)
	require.Equal(t, scopeCodeResetRequired, requireAppError(t, err).Code)
	require.Empty(t, dispatched, "the retired target must never reach the provider")
	request.Reference.Address.Authority = current.Target.Authority
	_, err = ctrl.Action(ctx, "p1", request)
	require.NoError(t, err)
	require.Equal(t, []string{current.Target.Authority}, dispatched, "the current target need not wait for cache expiry")
}

func TestDelayedActionLoadCannotRestoreRetiredAuthority(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctx, cancel := context.WithTimeout(invocation.HostContext(t.Context()), 2*time.Second)
	defer cancel()
	epoch := bindingTestEpoch(t)
	before := bindingTestCatalog(t, epoch, "unchanged", "before")
	after := bindingTestCatalog(t, epoch, "unchanged", "after")
	var catalog atomic.Pointer[resourcev2.Catalog]
	catalog.Store(&before)
	var hold atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	provider := newActionAuthorityProvider(func(ctx context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		value := *catalog.Load()
		if hold.Swap(false) {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return resourcev2.Catalog{}, ctx.Err()
			}
		}
		return value, nil
	})
	registerMockPlugin(ctrl, "p1", provider)
	route := bindingTestRequest().Route
	request := admittedActionRequest(t, ctrl, "p1", route.Connection, "objects", "inspect")

	hold.Store(true)
	loaded := make(chan error, 1)
	go func() {
		_, err := ctrl.GetActions(ctx, "p1", route, "objects")
		loaded <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("action catalog did not enter provider acquisition")
	}
	catalog.Store(&after)
	current, err := ctrl.ResolveTarget(ctx, "p1", bindingTestRequest())
	require.NoError(t, err)
	require.NotEqual(t, request.Reference.Address.Authority, current.Target.Authority)
	resume()
	select {
	case loadErr := <-loaded:
		require.Equal(t, scopeCodeResetRequired, requireAppError(t, loadErr).Code)
	case <-ctx.Done():
		t.Fatal("stale action catalog did not finish")
	}
	request.Reference.Address.Authority = current.Target.Authority
	_, err = ctrl.Action(ctx, "p1", request)
	require.NoError(t, err, "the stale load must not replace the current durable assignment")
}

package resource

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func prepareCachedAction(t *testing.T, ctrl *controller, request resourcev2.ActionRequest) actions.Plan {
	t.Helper()
	target := referenceTarget("p1", request.Route, request.Reference)
	target.Action = request.Action
	host := actionHost{ctrl}
	ctx, err := host.Admit(testInvocationContext(), "resource.Action", target)
	require.NoError(t, err)
	source, cleanup, err := host.Acquire(ctx, "p1", request.Route)
	require.NoError(t, err)
	t.Cleanup(cleanup)
	plan, err := ctrl.Registry().Resolve(source.Context, source, "p1", request, new(false))
	require.NoError(t, err)
	return plan
}

func TestPublicCatalogChangeRetiresCachedActionPlan(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctx := testInvocationContext()
	epoch := bindingTestEpoch(t)
	before := bindingTestCatalog(t, epoch, "before", "same-backing")
	after := bindingTestCatalog(t, epoch, "after", "same-backing")
	catalog := before
	provider := newActionAuthorityProvider(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return catalog, nil
	})
	provider.GetActionsFunc = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
		return []sdkaction.Descriptor{{
			ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead,
			Streaming: catalog.Revision == after.Revision,
		}}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	route := bindingTestRequest().Route
	request := admittedActionRequest(t, ctrl, "p1", route.Connection, "objects", "inspect")
	plan := prepareCachedAction(t, ctrl, request)

	_, err := ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err)
	require.NoError(t, plan.Check(plan.Context), "an unchanged catalog must not retire current admission")

	catalog = after
	observed, err := ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err)
	require.Equal(t, after.Revision, observed.Revision)
	require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(plan.Check(plan.Context)))

	catalog = before
	readmitted := prepareCachedAction(t, ctrl, request)
	require.NoError(t, readmitted.Check(readmitted.Context))

	catalog = after
	_, err = ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err)
	require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(readmitted.Check(readmitted.Context)), "a second public observation must retire the readmitted plan")
	descriptors, err := ctrl.GetActions(ctx, "p1", route, "objects")
	require.NoError(t, err)
	require.Len(t, descriptors, 1)
	require.True(t, descriptors[0].Streaming, "the live catalog must not project the cached unary descriptor")

	catalog = before
	_, err = ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err)
	require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(plan.Check(plan.Context)), "returning to the first revision must not restore admission")
}

func TestPublicCatalogAuthorityHintChangeRetiresCachedActionPlan(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctx := testInvocationContext()
	epoch := bindingTestEpoch(t)
	catalog := bindingTestCatalog(t, epoch, "same-revision", "before")
	provider := newActionAuthorityProvider(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return catalog, nil
	})
	registerMockPlugin(ctrl, "p1", provider)
	route := bindingTestRequest().Route
	request := admittedActionRequest(t, ctrl, "p1", route.Connection, "objects", "inspect")
	plan := prepareCachedAction(t, ctrl, request)
	durable := authorityDiskBytes(t, ctrl, route.Connection)

	catalog = bindingTestCatalog(t, epoch, "same-revision", "after")
	observed, err := ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err)
	require.Equal(t, catalog.Revision, observed.Revision)
	require.Equal(t, "after", observed.Types[0].NativeAuthorityHint.ID)
	require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(plan.Check(plan.Context)))
	require.Equal(t, durable, authorityDiskBytes(t, ctrl, route.Connection), "public discovery must not issue new authority")

	fresh, err := ctrl.ResolveTarget(ctx, "p1", bindingTestRequest())
	require.NoError(t, err)
	require.NotEqual(t, request.Reference.Address.Authority, fresh.Target.Authority)
}

func TestFailedAuthorityPublicationRetiresCachedActionPlan(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctx := testInvocationContext()
	epoch := bindingTestEpoch(t)
	catalog := bindingTestCatalog(t, epoch, "same-revision", "before")
	provider := newActionAuthorityProvider(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return catalog, nil
	})
	dispatches := 0
	provider.ActionFunc = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		dispatches++
		return resourcev2.Value{Kind: "null"}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	route := bindingTestRequest().Route
	request := admittedActionRequest(t, ctrl, "p1", route.Connection, "objects", "inspect")
	plan := prepareCachedAction(t, ctrl, request)

	// The native backing changes, but its host assignment cannot replace
	// the authority file. The resolver rolls back its in-memory assignments.
	root, err := ctrl.pluginStoreFn("p1")
	require.NoError(t, err)
	path := authorityRoutePath(authorityConnection{"p1", route.Connection})
	require.NoError(t, root.Remove(path))
	require.NoError(t, root.MkdirAll(path, 0o700))
	catalog = bindingTestCatalog(t, epoch, "same-revision", "after")
	_, err = ctrl.ResolveTarget(ctx, "p1", bindingTestRequest())
	require.Error(t, err)
	require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(plan.Check(plan.Context)))
	_, err = ctrl.Action(ctx, "p1", request)
	require.Error(t, err)
	require.Zero(t, dispatches, "a failed authority reassignment is not permission to dispatch against the previous backing")
}

func TestConnectionCatalogAuthorityConflictReacquiresOnlyItsEpoch(t *testing.T) {
	for _, retire := range []bool{false, true} {
		name := "current"
		if retire {
			name = "retired"
		}
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			ctx := testInvocationContext()
			epoch := bindingTestEpoch(t)
			catalog := bindingTestCatalog(t, epoch, "accepted", "before")
			calls := 0
			provider := newActionAuthorityProvider(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				calls++
				return catalog, nil
			})
			registerMockPlugin(ctrl, "p1", provider)
			route := bindingTestRequest().Route
			admission, fetched, err := ctrl.routeCatalog(ctx, "p1", route)
			require.NoError(t, err)
			observed, err := ctrl.resolveCatalogAuthoritySet(ctx, "p1", route, fetched, admission, nil)
			require.NoError(t, err)
			// Another admission changes the authority without changing the
			// revision before the original observation reaches its fence.
			catalog = bindingTestCatalog(t, epoch, "accepted", "after")
			_, err = ctrl.ResolveTarget(ctx, "p1", bindingTestRequest())
			require.NoError(t, err)
			expected := catalogBindingExpectation{revision: &observed.stamp, authorityChanges: &observed.authorityChanges, input: nil}
			_, cause := ctrl.resolveCatalogAuthoritySetWithProof(ctx, "p1", route, fetched, admission, expected)
			require.ErrorIs(t, cause, errCatalogAuthorityChanged)
			if retire {
				require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{route.Connection}))
			}

			before := calls
			current, accepted, err := ctrl.reacquireConnectionCatalog(ctx, "p1", route, fetched, admission.catalogAdmission, cause)
			if retire {
				require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(err))
				require.Equal(t, before, calls, "retired work must not reach a new source epoch")
				return
			}
			require.NoError(t, err)
			require.Equal(t, before+1, calls, "a current conflict spends exactly one reacquisition")
			require.Equal(t, admission.catalogAdmission, current)
			require.Equal(t, fetched.Revision, accepted.Revision)
		})
	}
}

package resource

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func admissionTestCatalog(t *testing.T, backing string) resourcev2.Catalog {
	t.Helper()
	catalog := canonicalTestCatalog("native", "objects")
	catalog.Types = append(catalog.Types, canonicalTestCatalog("native", "peers").Types[0])
	for i := range catalog.Types {
		catalog.Types[i].DefaultRepresentation = "native"
		catalog.Types[i].NativeAuthorityHint = &resourcev2.NativeAuthorityHint{Scheme: "fixture/native-identity/v1", ID: backing + "/" + catalog.Types[i].Type, Continuity: resourcev2.ContinuityConnectionLocal}
	}
	var err error
	catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), backing)
	require.NoError(t, err)
	return catalog
}

func TestConnectionAdmissionPinsCompleteCatalogWithoutRelationships(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	catalog := admissionTestCatalog(t, "accepted")
	catalogCalls, declarationCalls := 0, 0
	registerMockPlugin(ctrl, "p1", &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalogCalls++
			return catalog, nil
		},
		GetRelationshipsFunc: func(context.Context, resourcev2.AccessRoute, string) ([]resourcev2.RelationshipDescriptor, error) {
			declarationCalls++
			return nil, resourcev2.NewError("UNAVAILABLE", "unrequested")
		},
	})
	route := resourcev2.AccessRoute{Connection: "opaque/route"}
	admission, observed, err := ctrl.admitConnectionCatalog(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	require.Equal(t, catalog.Revision, observed.Revision)
	require.Equal(t, 1, catalogCalls)
	require.Zero(t, declarationCalls)
	for _, descriptor := range catalog.Types {
		authority, resolveErr := ctrl.resolveAuthority(testInvocationContext(), "p1", route, observed, ctrl.readNow(admission), descriptor.Type)
		require.NoError(t, resolveErr)
		require.NotEmpty(t, authority.Authority)
	}
}

func TestConnectionAdmissionReacquiresOnlyItsNativeRetirement(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	catalog := admissionTestCatalog(t, "before")
	calls := 0
	registerMockPlugin(ctrl, "p1", &mockProvider{CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		calls++
		return catalog, nil
	}})
	route := resourcev2.AccessRoute{Connection: "opaque/route"}
	before, oldCatalog, err := ctrl.admitConnectionCatalog(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	old, err := ctrl.resolveAuthority(testInvocationContext(), "p1", route, oldCatalog, ctrl.readNow(before), "objects")
	require.NoError(t, err)
	catalog = admissionTestCatalog(t, "after")
	after, currentCatalog, err := ctrl.admitConnectionCatalog(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	current, err := ctrl.resolveAuthority(testInvocationContext(), "p1", route, currentCatalog, ctrl.readNow(after), "objects")
	require.NoError(t, err)
	require.Greater(t, after.epoch.Epoch, before.epoch.Epoch)
	require.NotEqual(t, old.Authority, current.Authority)
	require.Equal(t, 3, calls, "one bounded reacquisition, no optional declaration or inventory work")
	require.False(t, ctrl.finite.authorities["p1"].Matches("p1", route.Connection, oldCatalog.Provider, "objects", old.Authority))
}

func TestConnectionAdmissionReacquiresSameEpochCatalogRevision(t *testing.T) {
	for _, tc := range []struct {
		name   string
		retire func(*testing.T, *controller, resourcev2.AccessRoute, ResourceProvider)
		rotate bool
	}{
		{name: "display revision only"},
		{name: "retry cannot cross native rotation", rotate: true},
		{name: "route epoch retired", retire: func(t *testing.T, ctrl *controller, route resourcev2.AccessRoute, _ ResourceProvider) {
			t.Helper()
			require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{route.Connection}))
		}},
		{name: "provider replaced", retire: func(t *testing.T, ctrl *controller, _ resourcev2.AccessRoute, provider ResourceProvider) {
			t.Helper()
			registerMockPlugin(ctrl, "p1", provider)
		}},
		{name: "provider canceled", retire: func(t *testing.T, ctrl *controller, _ resourcev2.AccessRoute, _ ResourceProvider) {
			t.Helper()
			ctrl.plugins["p1"].cancel()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			epoch := bindingTestEpoch(t)
			catalog := bindingTestCatalog(t, epoch, "before", "native")
			newer := bindingTestCatalog(t, epoch, "after", "native")
			newer.Types[0].DisplayName = "Renamed objects"
			calls := 0
			provider := &bindingTestProvider{mockProvider: &mockProvider{}, catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				calls++
				return catalog, nil
			}}
			registerMockPlugin(ctrl, "p1", provider)
			parent := testInvocationContext()
			request := bindingTestRequest()
			route := request.Route
			admission, stale, err := ctrl.routeCatalog(parent, "p1", route)
			require.NoError(t, err)
			observed, err := ctrl.resolveCatalogAuthoritySet(parent, "p1", route, stale, admission, nil)
			require.NoError(t, err)

			// Another window observes the new catalog after the first write
			// fence and before the stale admission takes the authority fence.
			catalog = newer
			current, err := ctrl.ResolveTarget(parent, "p1", request)
			require.NoError(t, err)
			cause := ctrl.guardCatalogAuthority(parent, "p1", admission.catalogAdmission, observed.stamp)
			require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(cause))

			before := calls
			if tc.retire != nil {
				tc.retire(t, ctrl, route, provider)
			} else if tc.rotate {
				catalog = bindingTestCatalog(t, bindingTestEpoch(t), "replacement", "native")
			}
			fresh, accepted, err := ctrl.reacquireConnectionCatalog(parent, "p1", route, stale, admission.catalogAdmission, cause)
			if tc.retire != nil {
				require.Error(t, err)
				require.Equal(t, before, calls, "retired admission must not ask the provider again")
				return
			}
			if tc.rotate {
				require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(err))
				require.Equal(t, before+1, calls, "a revision conflict spends the single reacquisition")
				return
			}
			require.NoError(t, err)
			require.Equal(t, before+1, calls)
			require.Equal(t, admission.catalogAdmission, fresh)
			require.Equal(t, newer.Revision, accepted.Revision)
			require.True(t, ctrl.finite.authorities["p1"].Matches("p1", route.Connection, accepted.Provider, request.Type, current.Target.Authority))
		})
	}
}

func TestConnectionAdmissionReacquisitionCannotCrossProfileReset(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	catalog := admissionTestCatalog(t, "before")
	calls := 0
	registerMockPlugin(ctrl, "p1", &mockProvider{CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		calls++
		return catalog, nil
	}})
	route := resourcev2.AccessRoute{Connection: "opaque/route"}
	_, _, err := ctrl.admitConnectionCatalog(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	_, generation, ctx, cleanup, err := ctrl.operationGeneration(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	defer cleanup()
	admission := captureCatalogAdmission(ctx, generation)
	catalog = admissionTestCatalog(t, "after")
	_, err = ctrl.resolveCatalogAuthoritySet(ctx, "p1", route, catalog, ctrl.readNow(admission), nil)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	expected := catalogAdmission{generation: generation, epoch: sourceEpochSnapshot{Connection: route.Connection, Epoch: admission.epoch.Epoch + 1}}
	ctrl.pluginsMu.Lock()
	err = ctrl.invalidateSourceRoutesLocked("p1", []string{route.Connection}, false)
	ctrl.pluginsMu.Unlock()
	require.NoError(t, err)
	before := calls
	_, _, err = ctrl.admitConnectionCatalogCurrent(ctx, "p1", route, false, &expected)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	require.Equal(t, before, calls, "stale expected epoch must fail before another catalog call")
	fresh, _, err := ctrl.admitConnectionCatalog(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	require.Greater(t, fresh.epoch.Epoch, expected.epoch.Epoch)
}

func TestBlockedConnectionAdmissionCannotRetireReplacement(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	before, after := admissionTestCatalog(t, "before"), admissionTestCatalog(t, "after")
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var mu sync.Mutex
	calls := 0
	registerMockPlugin(ctrl, "p1", &mockProvider{CatalogFunc: func(ctx context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return resourcev2.Catalog{}, ctx.Err()
			}
			return before, nil
		}
		return after, nil
	}})
	route := resourcev2.AccessRoute{Connection: "opaque/route"}
	done := make(chan error, 1)
	go func() { _, _, err := ctrl.admitConnectionCatalog(testInvocationContext(), "p1", route); done <- err }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("required catalog barrier not reached")
	}
	require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{route.Connection}))
	admission, catalog, err := ctrl.admitConnectionCatalog(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	current, err := ctrl.resolveAuthority(testInvocationContext(), "p1", route, catalog, ctrl.readNow(admission), "objects")
	require.NoError(t, err)
	disk := authorityDiskBytes(t, ctrl, route.Connection)
	once.Do(func() { close(release) })
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(time.Second):
		t.Fatal("stale admission did not return")
	}
	requireCurrentAuthoritySurvivesRestart(t, ctrl, route, catalog, current.Authority, disk)
}

package resource

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestEstateInventoryColdCursorTracksDiscoveredLayout(t *testing.T) {
	ctrl, provider := estateTestProvider(t, "route")
	dims := []resourcev2.Dimension{{Name: "x"}, {Name: "y"}}
	wide := resourcev2.QueryScope{catalogInventoryAny("x"), catalogInventoryAny("y")}
	catalog := canonicalTestCatalog(estateTestPlugin, estateTestKind)
	catalog.Types[0] = catalogInventoryType(estateTestKind, dims, dims, wide, wide)
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	axis, values := "x", []string{"b", "a"}
	provider.ScopeValuesFunc = func(_ context.Context, _ resourcev2.AccessRoute, dimension string) ([]string, error) {
		if dimension == axis {
			return values, nil
		}
		return nil, resourcev2.NewError("UNSUPPORTED", "No discovery for this dimension.")
	}
	estateTestStart(t, ctrl, "route")
	batch := coldInventoryTestBatch(t, ctrl, invocation.NewScope(invocation.KindWindow), 1)
	batch.refused = map[string]struct{}{estateTestKind: {}} // Only a type refused as a whole is listed by its values.
	next := func(want resourcev2.QueryScope) {
		t.Helper()
		plan, err := ctrl.planEstateInventory(batch.ctx, batch)
		require.NoError(t, err)
		require.Len(t, plan.scopes, 1)
		require.Equal(t, want, plan.scopes[0].resolved.Target.Scope)
		batch.catalog.mark, batch.typeTurn, batch.cold = plan.catalog, plan.typeTurn, plan.cold
	}
	next(resourcev2.QueryScope{catalogInventoryOneOf("x", "a"), catalogInventoryAny("y")})
	axis = "y"
	next(resourcev2.QueryScope{catalogInventoryAny("x"), catalogInventoryOneOf("y", "a")})
	values = []string{"a", "c"}
	next(resourcev2.QueryScope{catalogInventoryAny("x"), catalogInventoryOneOf("y", "a")})
	values = []string{"", "c", "a"} // Neither the filtered empty value nor reply order changes the layout.
	next(resourcev2.QueryScope{catalogInventoryAny("x"), catalogInventoryOneOf("y", "c")})
}

type estateInventoryColdBroadFailure struct {
	name, deniedOp, broadError string
	budget, turns              int
}

func TestEstateInventoryColdNarrowScanSurvivesBroadFailure(t *testing.T) {
	for _, scenario := range []estateInventoryColdBroadFailure{
		{name: "resolve denied", deniedOp: "resource.ResolveTarget", budget: 2, turns: 1},
		{name: "enumerate denied", deniedOp: "resource.Enumerate", broadError: "FORBIDDEN", budget: 2, turns: 1},
		{name: "prior provider failure", broadError: "UNSUPPORTED", budget: 1, turns: 3},
	} {
		t.Run(scenario.name, func(t *testing.T) { testEstateInventoryColdNarrowScan(t, scenario) })
	}
}

func testEstateInventoryColdNarrowScan(t *testing.T, scenario estateInventoryColdBroadFailure) {
	t.Helper()
	ctrl, provider := estateTestProvider(t, "route")
	namespace := []resourcev2.Dimension{{Name: "namespace"}}
	broad := resourcev2.QueryScope{catalogInventoryAny("namespace")}
	narrow := resourcev2.QueryScope{catalogInventoryOneOf("namespace", "team")}
	typ := catalogInventoryType(estateTestKind, namespace, namespace, broad, broad)
	typ.Capabilities = append(typ.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationEnumerate, Scope: narrow})
	catalog := canonicalTestCatalog(estateTestPlugin, estateTestKind)
	catalog.Types[0] = typ
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
	provider.ScopeValuesFunc = func(context.Context, resourcev2.AccessRoute, string) ([]string, error) {
		return nil, resourcev2.NewError("UNSUPPORTED", "No namespace discovery.")
	}
	broadQuery := encodeInvocationQueryScope(broad)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, target invocation.Target) error {
		if op == scenario.deniedOp && target.Scope["query-scope"] == broadQuery {
			return errors.New("broad scope denied")
		}
		return nil
	}))
	const id = "narrow-team"
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		if req.Target.Scope[0].Match == resourcev2.ScopeAny {
			return resourcev2.SourcePage{}, resourcev2.NewError("UNSUPPORTED", "Broad enumeration unavailable.")
		}
		return estateTestPage(req, id, nil), nil
	}
	estateTestStart(t, ctrl, "route")
	owner := invocation.NewScope(invocation.KindWindow)
	batch := coldInventoryTestBatch(t, ctrl, owner, scenario.budget)
	inv := &EstateInventory{ctrl: ctrl, options: normalizedEstateInventoryOptions(nil)}
	// A one-slot plan leaves the failed broad scope registered before planning the narrow scope.
	for range scenario.turns {
		batch.refused = batch.lane.refused
		plan, err := ctrl.planEstateInventory(batch.ctx, batch)
		require.NoError(t, err)
		inv.installPlanLocked(batch, &plan)
		for _, job := range batch.jobs {
			result := inv.acquirePage(batch.ctx, batch, job)
			job.run = result.run
			if job.scope.resolved.Target.Scope[0].Match == resourcev2.ScopeAny {
				require.Equal(t, scenario.broadError, estateInventoryErrorCode(result.err))
				inv.failScopeLocked(batch, job, result, time.Now())
				continue
			}
			require.NoError(t, result.err)
			inv.acceptPageLocked(batch, job, result, time.Now())
		}
	}
	search := NewObservedResourceSearch(ctrl, owner)
	require.Len(t, searchObserved(t, search, id, ObservedResourceScope{ID: id}).Hits, 1)
}

func coldInventoryTestBatch(t *testing.T, ctrl *controller, owner *invocation.Scope, budget int) *estateInventoryBatch {
	t.Helper()
	const epoch = 1
	require.True(t, ctrl.setInventorySearchEpoch(owner.Principal(), epoch, true))
	routes := ctrl.estateInventoryRoutes(nil)
	require.Len(t, routes, 1)
	route := routes[0]
	return &estateInventoryBatch{
		window: &estateInventoryWindow{principal: owner.Principal(), epoch: epoch},
		lane:   &estateInventoryLane{key: route.key}, admission: route.admission, ctx: owner.Context(t.Context()), scopeBudget: budget,
	}
}

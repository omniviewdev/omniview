package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func catalogInventoryAny(dimension string) resourcev2.ScopeConstraint {
	return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeAny}
}

func catalogInventoryOneOf(dimension string, values ...string) resourcev2.ScopeConstraint {
	return resourcev2.ScopeConstraint{Dimension: dimension, Match: resourcev2.ScopeOneOf, Values: &values}
}

func catalogInventoryType(name string, dimensions, query []resourcev2.Dimension, get, enumerate resourcev2.QueryScope) resourcev2.ResourceType {
	return resourcev2.ResourceType{
		Type: name, DisplayName: name, IdentityDimensions: dimensions, QueryDimensions: query,
		Representations:       []resourcev2.Representation{canonicalTestRepresentation()},
		DefaultRepresentation: "native",
		Capabilities:          []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: get}, {Operation: resourcev2.OperationEnumerate, Scope: enumerate}},
	}
}

const (
	catalogInventoryProjected = "asset::Multi"
	catalogInventoryFinite    = "asset::Finite"
	catalogInventoryProjectID = "asset-brief"
	catalogInventoryBodyOnly  = "unindexed-body-value"
)

func catalogInventoryMixedDefinition(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	account := resourcev2.Dimension{Name: "account"}
	cell := resourcev2.Dimension{Name: "cell", AllowEmpty: true}
	filter := resourcev2.Dimension{Name: "filter"}
	multi := catalogInventoryType(catalogInventoryProjected, []resourcev2.Dimension{account, cell}, []resourcev2.Dimension{cell, filter, account},
		resourcev2.QueryScope{catalogInventoryAny("cell"), catalogInventoryAny("filter"), catalogInventoryAny("account")},
		resourcev2.QueryScope{catalogInventoryAny("cell"), catalogInventoryOneOf("filter", "online"), catalogInventoryAny("account")})
	multi.Representations = append(multi.Representations, resourcev2.Representation{ID: catalogInventoryProjectID, Revision: "r1"})
	multi.ModelRepresentation = catalogInventoryProjectID
	zone := []resourcev2.Dimension{{Name: "zone"}}
	finite := catalogInventoryType(catalogInventoryFinite, zone, zone, resourcev2.QueryScope{catalogInventoryOneOf("zone", "permitted")},
		resourcev2.QueryScope{catalogInventoryOneOf("zone", "permitted", "no-get")})
	wide := func(kind, dimension string) resourcev2.ResourceType {
		dims := []resourcev2.Dimension{{Name: dimension}}
		scope := resourcev2.QueryScope{catalogInventoryAny(dimension)}
		return catalogInventoryType(kind, dims, dims, scope, scope)
	}
	onlyList := catalogInventoryType("asset::ListOnly", nil, nil, nil, nil)
	onlyList.Capabilities = onlyList.Capabilities[1:]
	catalog := canonicalTestCatalog(estateTestPlugin, estateTestKind)
	catalog.Types[0].DefaultRepresentation = "native"
	catalog.Types = append(catalog.Types, multi, finite, wide("asset::Refused", "queue"), wide("asset::Interrupted", "region"), onlyList)
	return catalog, nil
}

func catalogInventoryMixedValues(dimension string) ([]string, error) {
	switch dimension {
	case "account":
		return []string{"west", "east", "east"}, nil
	case "cell":
		return []string{"edge", ""}, nil
	case "region":
		return nil, resourcev2.NewError("UNAVAILABLE", "Discovery interrupted.")
	default:
		return nil, errors.New("unnecessary or denied discovery")
	}
}

func catalogInventorySingleton(scope resourcev2.QueryScope, dimension string) string {
	for _, constraint := range scope {
		if constraint.Dimension == dimension && constraint.Match == resourcev2.ScopeOneOf && constraint.Values != nil && len(*constraint.Values) == 1 {
			return (*constraint.Values)[0]
		}
	}
	return "not-a-singleton"
}

func catalogInventoryMixedPage(req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	switch req.Target.Type {
	case catalogInventoryProjected:
		return catalogInventoryProjectedPage(req)
	case catalogInventoryFinite:
		if catalogInventorySingleton(req.Target.Scope, "zone") != "permitted" {
			return resourcev2.SourcePage{}, errors.New("enumerated a zone not covered by Get")
		}
		row := sourceTestRecord(req.Target, "finite-visible", "incarnation")
		row.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "zone", Value: "permitted"}}
		return observedEvidencePage(row), nil
	case estateTestKind:
		return catalogInventoryFullPage(req)
	default:
		return resourcev2.SourcePage{}, errors.New("unavailable scope reached enumeration")
	}
}

func catalogInventoryProjectedPage(req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	scope := req.Target.Scope
	account, cell := catalogInventorySingleton(scope, "account"), catalogInventorySingleton(scope, "cell")
	if req.Target.Representation != catalogInventoryProjectID || catalogInventorySingleton(scope, "filter") != "online" ||
		(account != "east" && account != "west") || (cell != "" && cell != "edge") {
		return resourcev2.SourcePage{}, errors.New("projection or exact selector was not used")
	}
	row := sourceTestRecord(req.Target, account+"-cell-"+cell, "incarnation")
	row.Representation = resourcev2.Representation{ID: catalogInventoryProjectID, Revision: "r1"}
	row.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "cell", Value: cell}, {Dimension: "account", Value: account}}
	return observedEvidencePage(row), nil
}

func catalogInventoryFullPage(req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	if req.Target.Representation != "native" || len(req.Target.Scope) != 0 {
		return resourcev2.SourcePage{}, errors.New("ordinary unscoped enumeration was not used")
	}
	if req.Cursor != nil && *req.Cursor != "second" {
		return resourcev2.SourcePage{}, errors.New("wrong page cursor")
	}
	page := estateTestPage(req, "ordinary-second", nil)
	if req.Cursor == nil {
		page = estateTestPage(req, "ordinary-first", new("second"))
	}
	page.Records[0].Body.Map["private"] = resourcev2.Value{Kind: "string", String: catalogInventoryBodyOnly}
	return page, nil
}

func TestEstateInventoryCatalogUsesScopedProjectionAndFullPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "ready", "unstarted")
		owner := invocation.NewScope(invocation.TrustedUI)
		provider.CatalogFunc = catalogInventoryMixedDefinition
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
			if operation == "resource.ScopeValues" && target.Scope["dimension"] == "queue" {
				return errors.New("forbidden discovery")
			}
			return nil
		}))
		var scopeCalls, pageCalls atomic.Int32
		provider.ScopeValuesFunc = func(_ context.Context, route resourcev2.AccessRoute, dimension string) ([]string, error) {
			scopeCalls.Add(1)
			if route.Connection != "ready" {
				return nil, errors.New("discovery on an unstarted route")
			}
			return catalogInventoryMixedValues(dimension)
		}
		provider.EnumerateFunc = func(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			pageCalls.Add(1)
			actor, _ := invocation.FromContext(ctx)
			if actor.Principal() != owner.Principal() || req.Target.Route.Connection != "ready" {
				return resourcev2.SourcePage{}, errors.New("wrong inventory owner or route")
			}
			return catalogInventoryMixedPage(req)
		}
		estateTestStart(t, ctrl, "ready")
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == 7 && r.Pending+r.Running == 0 })
		require.Equal(t, 1, report.Denied)
		require.Positive(t, report.Partial)
		search := NewObservedResourceSearch(ctrl, owner)
		for _, id := range []string{"east-cell-", "east-cell-edge", "west-cell-", "west-cell-edge", "finite-visible", "ordinary-first", "ordinary-second"} {
			require.Len(t, searchObserved(t, search, id, ObservedResourceScope{ID: id}).Hits, 1, id)
		}
		require.Empty(t, searchObserved(t, search, catalogInventoryBodyOnly, ObservedResourceScope{}).Hits)
		require.EqualValues(t, 3, scopeCalls.Load())
		require.EqualValues(t, 7, pageCalls.Load(), "typing cannot acquire from the provider")
	})
}

func TestEstateInventoryBroadCatalogProofPreservesBothIncarnations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		owner := invocation.NewScope(invocation.TrustedUI)
		realm, slot, filter := resourcev2.Dimension{Name: "realm"}, resourcev2.Dimension{Name: "slot", AllowEmpty: true}, resourcev2.Dimension{Name: "filter"}
		get := resourcev2.QueryScope{catalogInventoryAny("realm"), catalogInventoryAny("filter")}
		enumerate := resourcev2.QueryScope{catalogInventoryAny("realm"), catalogInventoryOneOf("filter", "live")}
		typ := catalogInventoryType(estateTestKind, []resourcev2.Dimension{realm, slot}, []resourcev2.Dimension{realm, filter}, get, enumerate)
		typ.Capabilities = append(typ.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationDelete, Scope: get})
		provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog := canonicalTestCatalog(estateTestPlugin, estateTestKind)
			catalog.Types[0] = typ
			return catalog, nil
		}
		provider.ScopeValuesFunc = func(context.Context, resourcev2.AccessRoute, string) ([]string, error) {
			return nil, resourcev2.NewError("UNSUPPORTED", "No realm discovery.")
		}
		const opaque = `zone["blue"]`
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if !slices.EqualFunc(req.Target.Scope, enumerate, sameEstateInventoryConstraint) {
				return resourcev2.SourcePage{}, errors.New("enumeration escaped its declared selector")
			}
			first := sourceTestRecord(req.Target, "shared-object", "first-instance")
			first.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "slot", Value: ""}, {Dimension: "realm", Value: "primary"}}
			second := sourceTestRecord(req.Target, "shared-object", "second-instance")
			second.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "slot", Value: opaque}, {Dimension: "realm", Value: "primary"}}
			return observedEvidencePage(first, second), nil
		}
		var getCalls atomic.Int32
		incarnations := map[string]string{"": "first-instance", opaque: "second-instance"}
		provider.GetFunc = func(ctx context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			getCalls.Add(1)
			ref := req.Reference
			actor, _ := invocation.FromContext(ctx)
			coords := ref.Address.Scope
			if actor.Principal() != owner.Principal() || req.Route.Connection != "route" || ref.Address.ID != "shared-object" ||
				len(coords) != 2 || coords[0] != (resourcev2.ScopeEntry{Dimension: "realm", Value: "primary"}) || coords[1].Dimension != "slot" || ref.Incarnation == nil ||
				incarnations[coords[1].Value] != *ref.Incarnation {
				return resourcev2.Record{}, errors.New("Get did not receive the exact observed identity")
			}
			a := ref.Address
			row := canonicalTestRecord(a.Provider, a.Authority, a.Type, a.ID)
			row.Reference = ref
			return row, nil
		}
		provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			a := req.Reference.Address
			row := canonicalTestRecord(a.Provider, a.Authority, a.Type, a.ID)
			row.Reference = req.Reference
			return row, nil
		}
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(func(string) []EstateInventoryRule { return nil })
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 1 })
		search := NewObservedResourceSearch(ctrl, owner)
		result, err := search.SearchObservedResources(t.Context(), "shared-object", 2, ObservedResourceScope{})
		require.NoError(t, err)
		require.Len(t, result.Hits, 2)
		var deleted ObservedResourceResolution
		for _, hit := range result.Hits {
			resolved, resolveErr := search.ResolveObservedResource(t.Context(), hit.Handle)
			require.NoError(t, resolveErr)
			if *resolved.Reference.Incarnation == "first-instance" {
				deleted = resolved
			}
		}
		require.NotEmpty(t, deleted.Handle)
		_, err = ctrl.Mutate(owner.Context(t.Context()), estateTestPlugin, resourcev2.MutationRequest{
			Route: deleted.Route, Reference: deleted.Reference, Operation: "delete", Input: resourcev2.Value{Kind: "null"},
		})
		require.NoError(t, err)
		_, err = search.ResolveObservedResource(t.Context(), deleted.Handle)
		require.Error(t, err)
		require.EqualValues(t, 2, getCalls.Load())
		result, err = search.SearchObservedResources(t.Context(), "shared-object", 2, ObservedResourceScope{})
		require.NoError(t, err)
		require.Len(t, result.Hits, 1)
	})
}

func TestEstateInventoryCatalogContinuesPastActiveScopeBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const width = estateInventoryScopesPerRoute + 3
		ctrl, provider := estateTestProvider(t, "route")
		kind := func(i int) string { return fmt.Sprintf("generated::Kind%03d", i) }
		catalog := canonicalTestCatalog(estateTestPlugin, kind(0))
		catalog.Types = make([]resourcev2.ResourceType, 0, width)
		for i := width - 1; i >= 0; i-- {
			catalog.Types = append(catalog.Types, catalogInventoryType(kind(i), nil, nil, nil, nil))
		}
		provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return catalog, nil
		}
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			switch req.Target.Type {
			case kind(0):
				return estateTestPage(req, "early-catalog-object", nil), nil
			case kind(width - 1):
				return estateTestPage(req, "late-catalog-object", nil), nil
			default:
				return observedEvidencePage(), nil
			}
		}
		estateTestStart(t, ctrl, "route")
		owner := invocation.NewScope(invocation.TrustedUI)
		inv := ctrl.ConfigureEstateInventory(nil, EstateInventoryOptions{PagePace: MinEstateInventoryPagePace})
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == width && r.Running+r.Pending == 0 })
		search := NewObservedResourceSearch(ctrl, owner)
		require.Len(t, searchObserved(t, search, "late-catalog-object", ObservedResourceScope{ResourceKey: kind(width - 1)}).Hits, 1)
		require.Len(t, searchObserved(t, search, "early-catalog-object", ObservedResourceScope{ResourceKey: kind(0)}).Hits, 1)
	})
}

func TestEstateInventoryExplicitEmptyPolicyDoesNotAcquire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		var calls atomic.Int32
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			calls.Add(1)
			return estateTestPage(req, "excluded-by-policy", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		owner := invocation.NewScope(invocation.TrustedUI)
		inv := ctrl.ConfigureEstateInventory(func(string) []EstateInventoryRule { return []EstateInventoryRule{} })
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		synctest.Wait()
		search := NewObservedResourceSearch(ctrl, owner)
		require.Empty(t, searchObserved(t, search, "excluded-by-policy", ObservedResourceScope{}).Hits)
		require.Zero(t, calls.Load())
	})
}

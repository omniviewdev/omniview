package resource

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const estateTestFixedKind = "native::Other"

func estateTestMixedPolicy(_ string) []EstateInventoryRule {
	partitioned, fixed := estateTestRule(), estateTestRule()
	partitioned.PartitionDimension, fixed.ResourceType = "namespace", estateTestFixedKind
	return []EstateInventoryRule{partitioned, fixed}
}

func estateTestMixedCatalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	out := canonicalTestCatalog(estateTestPlugin, estateTestKind)
	fixed := out.Types[0]
	fixed.Type = estateTestFixedKind
	typ := &out.Types[0]
	typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
	typ.QueryDimensions = typ.IdentityDimensions
	wide := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
	typ.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: wide}, {Operation: resourcev2.OperationEnumerate, Scope: wide}}
	out.Types = append(out.Types, fixed)
	return out, nil
}

func TestEstateInventoryRotatesBoundedScopesWithoutStarvingKinds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		provider.CatalogFunc = estateTestMixedCatalog
		names := make([]string, estateInventoryScopesPerRoute+8)
		for i := range names {
			names[i] = fmt.Sprintf("team-%03d", i)
		}
		provider.ScopeValuesFunc = func(context.Context, resourcev2.AccessRoute, string) ([]string, error) { return names, nil }
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if req.Target.Type == estateTestFixedKind {
				return estateTestPage(req, "fixed-kind", nil), nil
			}
			return estateTestPage(req, (*req.Target.Scope[0].Values)[0]+"-row", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(estateTestMixedPolicy)
		defer inv.Close()
		owner := invocation.NewScope(invocation.TrustedUI)
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		time.Sleep(time.Second)
		initial := inv.Report()
		require.Zero(t, initial.Running+initial.Pending)
		require.Positive(t, initial.Partial)
		search := NewObservedResourceSearch(ctrl, owner)
		exact := func(id string) []ObservedResourceHit {
			return searchObserved(t, search, id, ObservedResourceScope{ID: id}).Hits
		}
		require.Len(t, exact("fixed-kind"), 1)
		require.Len(t, exact("team-000-row"), 1)
		firstUnscheduled := names[estateInventoryScopesPerRoute/2] + "-row"
		require.Empty(t, exact(firstUnscheduled))
		require.Empty(t, exact(names[len(names)-1]+"-row"))
		time.Sleep(estateInventoryRefresh + 2*time.Second)
		require.Len(t, exact(firstUnscheduled), 1, "refresh must give new partitions a turn")
		require.Len(t, exact("team-000-row"), 1, "scope budget alone does not revoke an earlier proof")
		time.Sleep(estateInventoryRefresh + 2*time.Second)
		require.Len(t, exact(names[len(names)-1]+"-row"), 1, "continued refresh must reach the end of the advertised set")
	})
}

func TestEstateInventoryReportedStopRequiresFreshHostStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		catalog := provider.CatalogFunc
		var available atomic.Bool
		var failed atomic.Int32
		available.Store(true)
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if !available.Load() {
				failed.Add(1)
				return resourcev2.Catalog{}, resourcev2.NewError(scopeCodeConnectionNotStarted, "stopped")
			}
			return catalog(ctx, req)
		}
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return estateTestPage(req, "known-row", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		owner := invocation.NewScope(invocation.TrustedUI)
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 1 })
		available.Store(false)
		time.Sleep(estateInventoryRefresh * 3)
		require.EqualValues(t, 1, failed.Load(), "a reported stop is not refreshed or retried")
		require.Zero(t, inv.Report().Retained)
		require.Empty(t, searchObserved(t, NewObservedResourceSearch(ctrl, owner), "known-row", ObservedResourceScope{}).Hits)
		available.Store(true)
		estateTestStart(t, ctrl, "route")
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == 2 && r.Exhausted == 1 })
		require.Equal(t, 1, report.Retained)
	})
}

func TestEstateInventoryDeniedRouteAndUnavailablePartitionDoNotBroadenSetup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "allowed", "denied")
		var deniedCalls atomic.Int32
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if req.Route.Connection == "denied" {
				deniedCalls.Add(1)
			}
			return estateTestMixedCatalog(ctx, req)
		}
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
			if operation == inventoryAttachOperation && target.Connection == "denied" {
				return errors.New("background route denied")
			}
			return nil
		}))
		provider.ScopeValuesFunc = func(ctx context.Context, _ resourcev2.AccessRoute, _ string) ([]string, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return estateTestPage(req, "fixed-after-timeout", nil), nil
		}
		estateTestStart(t, ctrl, "allowed", "denied")
		synctest.Wait()
		before := deniedCalls.Load()
		owner := invocation.NewScope(invocation.TrustedUI)
		inv := ctrl.ConfigureEstateInventory(estateTestMixedPolicy)
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		time.Sleep(4 * time.Second)
		report := inv.Report()
		require.Equal(t, before, deniedCalls.Load())
		require.Equal(t, 1, report.Denied)
		require.Equal(t, 1, report.Partial)
		require.EqualValues(t, 1, report.Pages)
		require.Len(t, searchObserved(t, NewObservedResourceSearch(ctrl, owner), "fixed-after-timeout", ObservedResourceScope{}).Hits, 1)
	})
}

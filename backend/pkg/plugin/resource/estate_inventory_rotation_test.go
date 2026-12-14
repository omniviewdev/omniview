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
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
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
		owner := invocation.NewScope(invocation.KindWindow)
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

func TestAutomaticEstateInventoryReachesLatePartitionsWithoutWrapping(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := estateTestMixedCatalog(ctx, req)
			typ := &catalog.Types[0]
			typ.QueryDimensions = []resourcev2.Dimension{{Name: "namespace"}, {Name: "name"}}
			wide := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}, {Dimension: "name", Match: resourcev2.ScopeAny}}
			for i := range typ.Capabilities {
				typ.Capabilities[i].Scope = wide
			}
			return catalog, err
		}
		names := make([]string, estateInventoryScopesPerRoute+8)
		for i := range names {
			names[i] = fmt.Sprintf("team-%03d", i)
		}
		provider.ScopeValuesFunc = func(context.Context, resourcev2.AccessRoute, string) ([]string, error) { return names, nil }
		var calls atomic.Int64
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			calls.Add(1)
			if req.Target.Type == estateTestFixedKind {
				return estateTestPage(req, "fixed-kind", nil), nil
			}
			scope := estateInventoryConstraint(req.Target.Scope, "namespace")
			if scope.Values == nil || len(*scope.Values) != 1 {
				return resourcev2.SourcePage{}, resourcev2.NewError("INVALID_REQUEST", "expected an authorized singleton partition")
			}
			namespace := (*scope.Values)[0]
			if namespace == "team-003" {
				return resourcev2.SourcePage{}, resourcev2.NewError("FORBIDDEN", "fixture partition denied")
			}
			return estateTestPage(req, namespace+"-row", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(func(string) []EstateInventoryRule { return nil })
		defer inv.Close()
		owner := invocation.NewScope(invocation.KindWindow)
		detach, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		defer detach()

		time.Sleep(5 * time.Second)
		search := NewObservedResourceSearch(ctrl, owner)
		exact := func(id string) []ObservedResourceHit {
			return searchObserved(t, search, id, ObservedResourceScope{ID: id}).Hits
		}
		require.Len(t, exact("fixed-kind"), 1)
		require.Len(t, exact("team-000-row"), 1, "later turns must preserve an earlier partition")
		require.Len(t, exact(names[len(names)-1]+"-row"), 1, "cold coverage must reach the final namespace before normal refresh")
		require.Empty(t, exact("team-003-row"))
		require.Equal(t, 1, inv.Report().Denied)
		require.EqualValues(t, len(names)+1, calls.Load(), "cold continuation must not revisit partitions already tried")

		time.Sleep(estateInventoryCatalogInterval)
		require.EqualValues(t, len(names)+1, calls.Load(), "unchanged catalog checks must not restart a finished cold tour")
	})
}

func TestEstateInventoryWithdrawsUnscheduledPartitionBeforeDiskPrune(t *testing.T) {
	ctrl, provider := estateTestProvider(t, "route")
	provider.CatalogFunc = estateTestMixedCatalog
	values := []string{"kept", "withdrawn"}
	var discoveryErr error
	provider.ScopeValuesFunc = func(context.Context, resourcev2.AccessRoute, string) ([]string, error) { return values, discoveryErr }
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return estateTestPage(req, (*req.Target.Scope[0].Values)[0]+"-row", nil), nil
	}
	provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
		err := errors.New("withdrawn receipt dispatched a Get")
		t.Error(err)
		return resourcev2.Record{}, err
	}
	estateTestStart(t, ctrl, "route")

	owner := invocation.NewScope(invocation.KindWindow)
	ctx, cancel := context.WithTimeout(owner.Context(t.Context()), estateInventoryTimeout)
	defer cancel()
	const epoch = 1
	require.True(t, ctrl.setInventorySearchEpoch(owner.Principal(), epoch, true))
	rule := estateTestRule()
	rule.PartitionDimension = "namespace"
	route := ctrl.estateInventoryRoutes(estateTestPolicy(rule))[0]
	batch := &estateInventoryBatch{
		window: &estateInventoryWindow{principal: owner.Principal(), epoch: epoch},
		lane:   &estateInventoryLane{key: route.key}, admission: route.admission, rules: route.rules, ctx: ctx,
	}
	// Drive the real planning and disk maintenance separately to observe the
	// search grant after a replan but before the retire queue is flushed.
	inv := &EstateInventory{ctrl: ctrl, ctx: ctx, options: normalizedEstateInventoryOptions(nil)}
	replan := func(budget int) {
		batch.scopeBudget = budget
		plan, err := ctrl.planEstateInventory(ctx, batch)
		require.NoError(t, err)
		inv.replaceScopesLocked(batch, plan)
	}
	replan(2)
	for _, job := range batch.jobs {
		result := inv.acquirePage(ctx, batch, job)
		require.NoError(t, result.err)
		job.run = result.run
		inv.acceptPageLocked(batch, job, result, time.Now())
	}
	search := NewObservedResourceSearch(ctrl, owner)
	exact := func(id string) []ObservedResourceHit {
		return searchObserved(t, search, id, ObservedResourceScope{ID: id}).Hits
	}
	withdrawn := exact("withdrawn-row")
	kept := exact("kept-row")
	require.Len(t, withdrawn, 1)
	require.Len(t, kept, 1)

	replan(1)
	require.Len(t, batch.jobs, 1)
	require.Equal(t, "kept", (*batch.jobs[0].scope.resolved.Target.Scope[0].Values)[0], "withdrawn partition must no longer have a job")
	require.Equal(t, withdrawn, exact("withdrawn-row"), "scope budget alone does not withdraw a partition")

	discoveryErr = resourcev2.NewError("UNAVAILABLE", "Partition discovery interrupted.")
	replan(1)
	require.Equal(t, withdrawn, exact("withdrawn-row"), "a failed refresh does not withdraw a partition")
	discoveryErr = nil

	values = values[:1]
	replan(1)
	require.Empty(t, exact("withdrawn-row"))
	require.Equal(t, kept, exact("kept-row"))
	_, err := search.ResolveObservedResource(t.Context(), withdrawn[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))

	disk := ctrl.searchObservations.inventory
	hasDiskReceipt := func() bool {
		var found bool
		require.NoError(t, disk.View(ctx, func(read *namesearch.DiskRead) error {
			_, _, _, present, readErr := read.Handle(withdrawn[0].Handle)
			found = present
			return readErr
		}))
		return found
	}
	require.True(t, hasDiskReceipt(), "withdrawal must not wait for the disk write")
	inv.pruneInventory(time.Now())
	require.False(t, hasDiskReceipt(), "maintenance must retire the unlinked disk partition")
	require.Equal(t, kept, exact("kept-row"))
}

func estateTestReboundCatalog(t *testing.T) resourcev2.Catalog {
	t.Helper()
	catalog := canonicalTestCatalog(estateTestPlugin, estateTestKind)
	revision, err := resourcev2.BindCatalogRevision(bindingTestEpoch(t), catalog.Revision)
	require.NoError(t, err)
	catalog.Revision = revision
	return catalog
}

func TestEstateInventoryReplansAfterNativeBindingChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		ordinary, replacement := provider.CatalogFunc, estateTestReboundCatalog(t)
		var rebound atomic.Bool
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if rebound.Load() {
				return replacement, nil
			}
			return ordinary(ctx, req)
		}
		var oldAuthority, newAuthority atomic.Pointer[string]
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if req.Cursor != nil {
				err := errors.New("retired cursor reached the provider")
				t.Error(err)
				return resourcev2.SourcePage{}, err
			}
			if !rebound.Load() {
				oldAuthority.Store(new(req.Target.Authority))
				return estateTestPage(req, "old-row", new("old-cursor")), nil
			}
			newAuthority.Store(new(req.Target.Authority))
			return estateTestPage(req, "new-row", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		owner := invocation.NewScope(invocation.KindWindow)
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == 1 })
		search := NewObservedResourceSearch(ctrl, owner)
		old := searchObserved(t, search, "old-row", ObservedResourceScope{ID: "old-row"}).Hits
		require.Len(t, old, 1)

		// The scheduler observes the binding itself while admitting the next
		// page. No foreground catalog read or start makes the route eligible.
		rebound.Store(true)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == 2 && r.Exhausted == 1 })
		require.NotEqual(t, *oldAuthority.Load(), *newAuthority.Load())
		require.Empty(t, searchObserved(t, search, "old-row", ObservedResourceScope{ID: "old-row"}).Hits)
		_, err = search.ResolveObservedResource(t.Context(), old[0].Handle)
		require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
		require.Len(t, searchObserved(t, search, "new-row", ObservedResourceScope{ID: "new-row"}).Hits, 1)
	})
}

func TestEstateInventoryReportedStopRequiresFreshHostStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		catalog, replacement := provider.CatalogFunc, estateTestReboundCatalog(t)
		var available, rebound atomic.Bool
		var failed atomic.Int32
		available.Store(true)
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if !available.Load() {
				failed.Add(1)
				return resourcev2.Catalog{}, resourcev2.NewError(scopeCodeConnectionNotStarted, "stopped")
			}
			if rebound.Load() {
				return replacement, nil
			}
			return catalog(ctx, req)
		}
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return estateTestPage(req, "known-row", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		owner := invocation.NewScope(invocation.KindWindow)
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
		rebound.Store(true)
		// A foreground read can recognize a new binding, but must not undo
		// the reported stop for background inventory.
		request := ResolveTargetRequest{Route: resourcev2.AccessRoute{Connection: "route"}, Type: estateTestKind, Representation: "native"}
		_, err = ctrl.ResolveTarget(testInvocationContext(), estateTestPlugin, request)
		require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(err))
		_, err = ctrl.ResolveTarget(testInvocationContext(), estateTestPlugin, request)
		require.NoError(t, err)
		time.Sleep(estateInventoryRefresh)
		require.EqualValues(t, 1, inv.Report().Pages)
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
		owner := invocation.NewScope(invocation.KindWindow)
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

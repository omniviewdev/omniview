package resource

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// estateScanReads counts what the scan of a cluster of ten namespaces asked of it.
type estateScanReads struct{ values, whole, namespaces atomic.Int32 }

// estateScanCluster is a cluster with one object of the namespaced type in each of ten namespaces. allowed says which of them its user may list; nil allows a list of them all at once. The test starts the connection "route".
func estateScanCluster(t *testing.T, allowed func(namespace string) bool) (*controller, *estateScanReads) {
	t.Helper()
	ctrl, provider := estateTestProvider(t, "route")
	provider.setCatalog(estateTestMixedCatalog)
	names := make([]string, 10)
	for i := range names {
		names[i] = fmt.Sprintf("team-%d", i)
	}
	reads := new(estateScanReads)
	provider.ScopeValuesFunc = func(context.Context, resourcev2.AccessRoute, string) ([]string, error) {
		reads.values.Add(1)
		return names, nil
	}
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		if req.Target.Type == estateTestFixedKind {
			return estateTestPage(req, "fixed-kind", nil), nil
		}
		scope := req.Target.Scope[0]
		if scope.Match == resourcev2.ScopeOneOf {
			reads.namespaces.Add(1)
			namespace := (*scope.Values)[0]
			if allowed != nil && !allowed(namespace) {
				return resourcev2.SourcePage{}, resourcev2.NewError("FORBIDDEN", "This namespace is refused.")
			}
			return estateTestPage(req, namespace+"-row", nil), nil
		}
		reads.whole.Add(1)
		if allowed != nil {
			return resourcev2.SourcePage{}, resourcev2.NewError("FORBIDDEN", "A list of every namespace is refused.")
		}
		var page resourcev2.SourcePage
		for i, namespace := range names {
			one := estateTestPage(req, namespace+"-row", nil)
			one.Records[0].Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}}
			if i == 0 {
				page = one
				continue
			}
			page.Records = append(page.Records, one.Records...)
		}
		return page, nil
	}
	return ctrl, reads
}

func TestEstateInventoryListsATypeOnceAcrossItsNamespaces(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, reads := estateScanCluster(t, nil)
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		window, _ := estateSharedWindow(t, inv)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 2 && r.Pending+r.Running == 0 })
		require.EqualValues(t, 1, reads.whole.Load())
		require.Zero(t, reads.namespaces.Load())
		require.Zero(t, reads.values.Load(), "a type that is listed whole does not need the names of the namespaces")
		for i := range 10 {
			require.True(t, estateSharedFinds(t, ctrl, window, fmt.Sprintf("team-%d-row", i)))
		}
		require.True(t, estateSharedFinds(t, ctrl, window, "fixed-kind"))
	})
}

func TestEstateInventoryListsARefusedTypeByNamespace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, reads := estateScanCluster(t, func(namespace string) bool { return namespace == "team-3" || namespace == "team-8" })
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		window, _ := estateSharedWindow(t, inv)
		settled := func(r EstateInventoryReport) bool {
			return r.Retained == 3 && r.Denied == 8 && r.Pending+r.Running == 0
		}
		estateTestReport(t, inv, settled)
		require.EqualValues(t, 1, reads.whole.Load())
		require.EqualValues(t, 10, reads.namespaces.Load())
		for i := range 10 {
			require.Equal(t, i == 3 || i == 8, estateSharedFinds(t, ctrl, window, fmt.Sprintf("team-%d-row", i)))
		}

		time.Sleep(estateInventoryRefresh + 2*time.Second)
		estateTestReport(t, inv, settled)
		require.EqualValues(t, 20, reads.namespaces.Load(), "the refresh lists the namespaces again")
		require.EqualValues(t, 1, reads.whole.Load(), "the refusal is remembered while the connection stays")
	})
}

func TestEstateInventoryListsByNamespaceWhereTheHostRefusesTheWhole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, reads := estateScanCluster(t, nil)
		whole := encodeInvocationQueryScope(resourcev2.QueryScope{catalogInventoryAny("namespace")})
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
			if operation == "resource.ResolveTarget" && target.Scope["query-scope"] == whole {
				return errors.New("the whole is refused")
			}
			return nil
		}))
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		window, _ := estateSharedWindow(t, inv)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool {
			return r.Retained == 11 && r.Denied == 0 && r.Pending+r.Running == 0
		})
		require.Zero(t, reads.whole.Load())
		require.EqualValues(t, 10, reads.namespaces.Load())
		require.True(t, estateSharedFinds(t, ctrl, window, "team-9-row"))
	})
}

// estatePagedScan is a scan of one type with a page of its list every 100 ms, for longer than any test looks.
func estatePagedScan(t *testing.T, wait time.Duration) (*controller, *EstateInventory, *atomic.Int32) {
	t.Helper()
	ctrl, provider := estateTestProvider(t, "route")
	pages := new(atomic.Int32)
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		page := strconv.Itoa(int(pages.Add(1)))
		return estateTestPage(req, page, &page), nil
	}
	estateTestStart(t, ctrl, "route")
	inv := ctrl.ConfigureEstateInventory(nil, EstateInventoryOptions{PagePace: 100 * time.Millisecond, PageWait: wait})
	t.Cleanup(inv.Close)
	return ctrl, inv, pages
}

func TestEstateInventoryScanWaitsForTheFirstPage(t *testing.T) {
	t.Run("a page loads", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			_, inv, pages := estatePagedScan(t, DefaultEstateInventoryPageWait)
			estateSharedWindow(t, inv)
			time.Sleep(2 * time.Second)
			loaded := inv.pageLoading(observedSearchRouteKey{estateTestPlugin, "route"})
			time.Sleep(3 * time.Second)
			require.Zero(t, pages.Load())
			loaded()
			time.Sleep(time.Second)
			require.Positive(t, pages.Load(), "the scan starts once the first page has loaded")
		})
	})
	t.Run("no page", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			_, inv, pages := estatePagedScan(t, DefaultEstateInventoryPageWait)
			estateSharedWindow(t, inv)
			time.Sleep(DefaultEstateInventoryPageWait - time.Millisecond)
			require.Zero(t, pages.Load())
			time.Sleep(time.Second)
			require.Positive(t, pages.Load())
		})
	})
}

func TestEstateInventoryScanPausesWhilePagesLoad(t *testing.T) {
	route := observedSearchRouteKey{estateTestPlugin, "route"}
	synctest.Test(t, func(t *testing.T) {
		_, inv, pages := estatePagedScan(t, 0)
		estateSharedWindow(t, inv)
		time.Sleep(time.Second)
		scanned := func(during time.Duration) int32 {
			before := pages.Load()
			time.Sleep(during)
			return pages.Load() - before
		}
		require.Positive(t, scanned(time.Second))
		load := func() func() {
			time.Sleep(30 * time.Millisecond) // Between two reads of the scan.
			return inv.pageLoading(route)
		}

		first, second := load(), load()
		require.Zero(t, scanned(3*time.Second))
		first()
		require.Zero(t, scanned(3*time.Second), "another page still loads")
		second()
		second()
		require.Positive(t, scanned(time.Second))

		other := inv.pageLoading(observedSearchRouteKey{estateTestPlugin, "other"})
		require.Positive(t, scanned(time.Second), "a page of another connection does not pause this scan")
		other()

		load()
		require.Zero(t, scanned(estateInventoryPageLimit-time.Millisecond))
		require.Positive(t, scanned(time.Second), "a page that never finishes does not stop the scan for good")
		load()()
		require.Positive(t, scanned(time.Second), "nor does it hold the pages after it")
	})
}

func TestSourceViewPausesTheEstateScanUntilItHasLoaded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		loading := func() int {
			synctest.Wait()
			inv.mu.Lock()
			defer inv.mu.Unlock()
			return len(inv.pages[observedSearchRouteKey{"p1", target.Target.Route.Connection}])
		}
		ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
		request := HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"}
		view, err := ctrl.openView(ctx, "p1", request)
		require.NoError(t, err)
		require.NoError(t, ctrl.syncView(ctx, "p1", view.ViewID))
		require.Equal(t, 1, loading())
		stream := sourceNextOpen(t, provider).stream
		sourceSend(stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
			{Record: resourcev2.CompactSourceRecord(sourceTestRecord(target.Target, "row", "uid"))},
		}}})
		require.Equal(t, 1, loading(), "the list is not whole yet")
		sourceSend(stream, sourceBoundary(resourcev2.EnumerationExhausted))
		require.Zero(t, loading())
		require.NoError(t, ctrl.closeView(ctx, "p1", view.ViewID))

		request.Updates = "none"
		view, err = ctrl.openView(ctx, "p1", request)
		require.NoError(t, err)
		require.Equal(t, 1, loading())
		require.NoError(t, ctrl.closeView(ctx, "p1", view.ViewID))
		require.Zero(t, loading(), "a view that closed no longer loads")

		target.Target.Type = "native::Missing"
		request.Target = target.Target
		_, err = ctrl.openView(ctx, "p1", request)
		require.Error(t, err)
		require.Zero(t, loading(), "a view that could not open does not load")
	})
}

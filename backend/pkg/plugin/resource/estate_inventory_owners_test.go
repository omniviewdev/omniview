package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestHostEstateInventoryOwnerBudgetAllowsConcurrentNeighbor(t *testing.T) {
	synctest.Test(t, testHostEstateOwnerBudget)
}

func testHostEstateOwnerBudget(t *testing.T) {
	t.Helper()
	f := newEstatePerfFixture(t, estatePerfConfig{routes: 4, rowsPerRoute: 260, catalogTypes: 16, payloadBytes: 96})
	f.openDisk(t, EstateSearchOptions{MaxDiskBytes: MinEstateDiskBytes, MaxOwnerBytes: 1 << 20})
	ctxA, ownerA, retireA := f.openWindow(t)
	ctxB, ownerB, retireB := f.openWindow(t)
	defer retireB()
	routeA, routeB := f.started[0], f.started[len(f.started)-1]
	f.owners[ownerA], f.owners[ownerB] = "", routeB
	var revoked atomic.Bool
	// Let the native start callbacks finish before installing a test policy.
	synctest.Wait()
	f.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(owner invocation.Principal, _ string, target invocation.Target) error {
		if target.Connection == "" || owner == ownerA && !revoked.Load() && target.Connection != routeB ||
			owner == ownerB && target.Connection == routeB ||
			owner != ownerA && owner != ownerB && owner.Origin() == invocation.TrustedUI && target.Connection == routeA {
			return nil
		}
		return errors.New("route not granted to this window")
	}))
	entered, release := make(chan struct{}), make(chan struct{})
	f.pageGate = func(ctx context.Context, route string) error {
		if route != routeB || f.routes[route].next.Load() != 2*estatePerfPageSize {
			return nil
		}
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	search := NewObservedResourceSearch(f.ctrl, f.realm)
	inventory, stop := f.attach(ctxA, t, estatePerfPolicy)
	defer stop()
	first := estatePerfWait(ctxA, t, inventory, f.config.routes)
	require.Positive(t, first.Saturations)
	require.Positive(t, first.Omitted)
	require.Positive(t, first.Partial)
	require.Zero(t, first.Retries)
	a := estatePerfExact(ctxA, t, search, estatePerfFirst, routeA, 2)
	require.Len(t, a, 1)
	requireOwnerCoverageMiss(ctxA, t, f, search, routeB)

	external := invocation.NewScope(invocation.ExternalAgent).Context(t.Context())
	_, err := inventory.Attach(external)
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))

	stopB, err := inventory.Attach(ctxB)
	require.NoError(t, err)
	defer stopB()
	select {
	case <-entered:
	case <-time.After(estateInventoryTimeout):
		t.Fatal("neighbor could not acquire during another owner's budget pause")
	}
	quiet := ObservedResourceScope{ConnectionID: routeB, ID: estatePerfFirst}
	b := readEstateNeighborWhileAcquiring(ctxB, t, search, quiet)
	calls := f.calls.load()
	_, err = search.ResolveObservedResource(ctxB, a[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	_, err = search.ResolveObservedResource(ctxA, b.Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Equal(t, calls, f.calls.load(), "foreign receipts must not dispatch provider calls")
	close(release)
	two := estatePerfWait(ctxB, t, inventory, 2*f.config.routes)
	require.Equal(t, first.Saturations, two.Saturations, "quiet acquisition must not spend the busy owner's budget")
	tail := estatePerfQuery(ctxB, t, search, estatePerfTail, ObservedResourceScope{ConnectionID: routeB, ID: estatePerfTail}, 2)
	require.Len(t, tail.Hits, 1)
	require.False(t, tail.CoverageLimited)

	revoked.Store(true)
	require.Empty(t, estatePerfExact(ctxA, t, search, estatePerfFirst, "", 2))
	_, err = search.ResolveObservedResource(ctxA, a[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	retireA()
	synctest.Wait()
	ctxC, ownerC, retireC := f.openWindow(t)
	defer retireC()
	f.owners[ownerC] = routeA
	require.Empty(t, estatePerfExact(ctxC, t, search, estatePerfFirst, routeA, 2), "equal route authority does not share acquired evidence")
	_, err = search.ResolveObservedResource(ctxC, a[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	f.routes[routeA].next.Store(0)
	stopC, err := inventory.Attach(ctxC)
	require.NoError(t, err)
	defer stopC()
	estatePerfWait(ctxC, t, inventory, 2*f.config.routes)
	fresh := estatePerfExact(ctxC, t, search, estatePerfTail, routeA, 2)
	require.Len(t, fresh, 1)
	firstFresh := estatePerfExact(ctxC, t, search, estatePerfFirst, routeA, 2)
	require.Len(t, firstFresh, 1)
	require.NotEqual(t, a[0].Handle, firstFresh[0].Handle)
	_, err = search.ResolveObservedResource(ctxC, a[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	settled := estatePerfExact(ctxB, t, search, estatePerfFirst, routeB, 2)
	require.Equal(t, []ObservedResourceHit{b}, settled, "retirement and reacquisition must not replace another owner's proofs")
	got, err := search.ResolveObservedResource(ctxB, b.Handle)
	require.NoError(t, err)
	require.Equal(t, routeB, got.Route.Connection)
	require.Zero(t, f.calls.load().rejected)
}

func requireOwnerCoverageMiss(ctx context.Context, t *testing.T, f *estatePerfFixture, search *ObservedResourceSearch, quietRoute string) {
	t.Helper()
	missing := 0
	for _, route := range f.started {
		if route == quietRoute {
			continue
		}
		scope := ObservedResourceScope{ConnectionID: route, ID: estatePerfTail}
		out := estatePerfQuery(ctx, t, search, estatePerfTail, scope, 2)
		if len(out.Hits) == 0 {
			missing++
			require.True(t, out.CoverageLimited, "owner budget omissions must not look like complete inventory")
		}
	}
	require.Positive(t, missing)
}

func readEstateNeighborWhileAcquiring(ctx context.Context, t *testing.T, search *ObservedResourceSearch, scope ObservedResourceScope) ObservedResourceHit {
	t.Helper()
	type reply struct {
		out ObservedResourceSearchResult
		err error
	}
	replies := make(chan reply, 1)
	go func() {
		out, err := search.SearchObservedResources(ctx, scope.ID, 2, scope)
		replies <- reply{out, err}
	}()
	synctest.Wait()
	require.Len(t, replies, 1, "quiet window search must not wait for background acquisition")
	got := <-replies
	require.NoError(t, got.err)
	require.Len(t, got.out.Hits, 1)
	require.Equal(t, scope.ConnectionID, got.out.Hits[0].ConnectionID)
	return got.out.Hits[0]
}

func TestHostEstateInventoryRouteBudgetAllowsLateOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newEstatePerfFixture(t, estatePerfConfig{routes: estateInventoryMaxBatches, rowsPerRoute: 1, catalogTypes: 1})
		f.openDisk(t, estateBenchDefault().search)
		ctxA, a, retireA := f.openWindow(t)
		defer retireA()
		ctxB, b, retireB := f.openWindow(t)
		defer retireB()
		route := f.started[0]
		f.owners[a], f.owners[b] = "", route
		synctest.Wait()
		f.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, _ string, target invocation.Target) error {
			if p == b && target.Connection != "" && target.Connection != route {
				return errors.New("route not granted to this window")
			}
			return nil
		}))

		search := NewObservedResourceSearch(f.ctrl, f.realm)
		inventory, stop := f.attach(ctxA, t, estatePerfPolicy)
		defer stop()
		first := estatePerfWait(ctxA, t, inventory, f.config.routes)
		require.Equal(t, estateInventoryMaxOwnerBatches, first.Exhausted)
		require.Equal(t, f.config.routes-first.Exhausted, first.Partial)
		omitted := estatePerfQuery(ctxA, t, search, estatePerfFirst, ObservedResourceScope{ConnectionID: slices.Max(f.started), ID: estatePerfFirst}, 2)
		require.Empty(t, omitted.Hits)
		require.True(t, omitted.CoverageLimited)
		kept := estatePerfExact(ctxA, t, search, estatePerfFirst, route, 2)
		require.Len(t, kept, 1)

		f.routes[route].next.Store(0)
		stopB, err := inventory.Attach(ctxB)
		require.NoError(t, err)
		defer stopB()
		estatePerfWait(ctxB, t, inventory, 2*f.config.routes)
		peer := estatePerfExact(ctxB, t, search, estatePerfFirst, route, 2)
		require.Len(t, peer, 1)
		require.NotEqual(t, kept[0].Handle, peer[0].Handle)
		require.Zero(t, f.calls.load().rejected)
	})
}

func TestEstateInventoryBatchLimitSurvivesRefreshUntilOmissionsClear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		routes := make([]string, estateInventoryMaxOwnerBatches+2)
		for i := range routes {
			routes[i] = fmt.Sprintf("route-%03d", i)
		}
		ctrl, provider := estateTestProvider(t, routes...)
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return estateTestPage(req, req.Target.Route.Connection+"-row", nil), nil
		}
		estateTestStart(t, ctrl, routes...)
		owner := invocation.NewScope(invocation.TrustedUI)
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		settled := func(omitted int) {
			estateTestReport(t, inv, func(r EstateInventoryReport) bool {
				return r.Exhausted == estateInventoryMaxOwnerBatches && r.Partial == omitted && r.Pending+r.Running == 0
			})
		}
		search := NewObservedResourceSearch(ctrl, owner)
		exact := func(route string) ObservedResourceSearchResult {
			id := route + "-row"
			return searchObserved(t, search, id, ObservedResourceScope{ConnectionID: route, ID: id})
		}
		admit, stop := routes[estateInventoryMaxOwnerBatches], routes[estateInventoryMaxOwnerBatches+1]
		settled(2)
		require.True(t, exact(admit).CoverageLimited)

		// Refresh existing batches without any new discovery event. The
		// omission must outlive a timed inventory limit marker.
		time.Sleep(observedSearchTTL + time.Second)
		omitted := exact(admit)
		require.Empty(t, omitted.Hits)
		require.True(t, omitted.CoverageLimited)
		require.True(t, omitted.Limited)

		_, err = ctrl.StopConnection(testInvocationContext(), estateTestPlugin, routes[0])
		require.NoError(t, err)
		settled(1)
		require.Len(t, exact(admit).Hits, 1)
		require.True(t, exact(stop).CoverageLimited)

		_, err = ctrl.StopConnection(testInvocationContext(), estateTestPlugin, stop)
		require.NoError(t, err)
		settled(0)
		restored := exact(admit)
		require.Len(t, restored.Hits, 1)
		require.False(t, restored.CoverageLimited)
		require.False(t, restored.Limited)
	})
}

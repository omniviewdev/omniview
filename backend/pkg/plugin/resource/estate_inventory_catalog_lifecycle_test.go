package resource

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestEstateInventoryCatalogDiscoversAndWithdrawsTypes(t *testing.T) {
	for _, revision := range []string{"new-revision", "same-revision", "same-revision-unfingerprintable"} {
		t.Run(revision, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const kind, name = "dynamic::Widget", "created-after-connect"
				ctrl, provider := estateTestProvider(t, "route")
				present := canonicalTestCatalog(estateTestPlugin, kind)
				if revision == "same-revision-unfingerprintable" {
					present.Types[0].Description = strings.Repeat("x", inventoryCatalogProofBytes+1)
					_, fingerprinted := inventoryCatalogFingerprint(present)
					require.False(t, fingerprinted)
				}
				empty := present
				empty.Types = nil
				withdrawn := present
				withdrawn.Types = []resourcev2.ResourceType{present.Types[0]}
				withdrawn.Types[0].Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationEnumerate}}
				removed := empty
				if revision == "new-revision" {
					present.Revision, withdrawn.Revision, removed.Revision = "added", "withdrawn", "removed"
				}
				var offered atomic.Pointer[resourcev2.Catalog]
				offered.Store(&empty)
				provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					return *offered.Load(), nil
				})
				provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
					return estateTestPage(req, name, nil), nil
				}
				estateTestStart(t, ctrl, "route")
				owner := invocation.NewScope(invocation.KindWindow)
				inv := ctrl.ConfigureEstateInventory(nil)
				defer inv.Close()
				_, err := inv.Attach(owner.Context(t.Context()))
				require.NoError(t, err)
				synctest.Wait()
				require.Zero(t, inv.Report().Pages)

				search := NewObservedResourceSearch(ctrl, owner)
				scope := ObservedResourceScope{ID: name}
				offered.Store(&present)
				time.Sleep(estateInventoryCatalogInterval)
				estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == 1 })
				require.Len(t, searchObserved(t, search, name, scope).Hits, 1)

				// The kind still exists, but exact read permission is no longer
				// advertised. A catalog-only check must retire its old proof.
				offered.Store(&withdrawn)
				time.Sleep(estateInventoryCatalogInterval)
				synctest.Wait()
				require.Empty(t, searchObserved(t, search, name, scope).Hits)
				require.EqualValues(t, 1, inv.Report().Pages)

				offered.Store(&present)
				time.Sleep(estateInventoryCatalogInterval)
				estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == 2 })
				hits := searchObserved(t, search, name, scope).Hits
				require.Len(t, hits, 1)
				offered.Store(&removed)
				time.Sleep(estateInventoryCatalogInterval)
				synctest.Wait()
				require.Empty(t, searchObserved(t, search, name, scope).Hits)
				_, err = search.ResolveObservedResource(t.Context(), hits[0].Handle)
				require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
			})
		})
	}
}

func TestEstateInventoryAsksAProviderThatDoesNotWatchToDiscover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		var served, offered atomic.Pointer[resourcev2.Catalog]
		present := canonicalTestCatalog(estateTestPlugin, "dynamic::Widget")
		empty := present
		empty.Types = nil
		present.Revision = "added"
		served.Store(&empty)
		offered.Store(&empty)
		provider.setCatalog(func(_ context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if req.Refresh {
				served.Store(offered.Load())
			}
			return *served.Load(), nil
		})
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return estateTestPage(req, "found", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		window, _ := estateSharedWindow(t, inv)
		synctest.Wait()
		offered.Store(&present)
		time.Sleep(estateInventoryDiscoveryInterval - time.Second)
		require.Zero(t, inv.Report().Pages)
		time.Sleep(estateInventoryCatalogInterval + 2*time.Second)
		synctest.Wait()
		require.True(t, estateSharedFinds(t, ctrl, window, "found"))
	})
}

func TestEstateInventoryUnfingerprintedCheckKeepsOnlyQualifiedCursors(t *testing.T) {
	t.Run("Get grant", func(t *testing.T) { testUnfingerprintedCheckKeepsOnlyQualifiedCursors(t, false) })
	t.Run("discovered partition", func(t *testing.T) { testUnfingerprintedCheckKeepsOnlyQualifiedCursors(t, true) })
}

func testUnfingerprintedCheckKeepsOnlyQualifiedCursors(t *testing.T, discover bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		const kept, revoked = "dynamic::Kept", "dynamic::Revoked"
		const pages, latency = 4, 6 * time.Second
		ctrl, provider := estateTestProvider(t, "route")
		checked := unfingerprintedCursorCatalog(provider, kept, revoked, discover)
		var keptStarts, revokedCalls, revokedAfterCheck atomic.Int32
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			page := estateTestCursor(t, req)
			if req.Target.Type == revoked {
				revokedCalls.Add(1)
				if checked.Load() {
					revokedAfterCheck.Add(1)
				}
			} else if page == 0 {
				keptStarts.Add(1)
			}
			time.Sleep(latency)
			var next *string
			if page+1 < pages {
				next = new(strconv.Itoa(page + 1))
			}
			return estateTestPage(req, req.Target.Type+"-"+strconv.Itoa(page), next), nil
		}
		var policy EstateInventoryPolicy
		if discover {
			whole, partitioned := estateTestRule(), estateTestRule()
			whole.ResourceType, partitioned.ResourceType, partitioned.PartitionDimension = kept, revoked, "namespace"
			policy = func(string) []EstateInventoryRule { return []EstateInventoryRule{whole, partitioned} }
		}
		estateTestStart(t, ctrl, "route")
		owner := invocation.NewScope(invocation.KindWindow)
		inv := ctrl.ConfigureEstateInventory(policy, EstateInventoryOptions{PageSize: 1})
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)

		estateTestReportWithin(t, inv, (pages+2)*latency, func(r EstateInventoryReport) bool {
			return r.Exhausted == 1 && r.Running+r.Pending == 0
		})
		require.True(t, checked.Load())
		require.EqualValues(t, 1, keptStarts.Load(), "a still-qualified scan must not restart")
		require.Positive(t, revokedCalls.Load(), "the revoked kind must have started a scan")
		require.Zero(t, revokedAfterCheck.Load(), "withdrawing the selector must stop its cursor")
		search := NewObservedResourceSearch(ctrl, owner)
		tail, dropped := kept+"-"+strconv.Itoa(pages-1), revoked+"-0"
		require.Len(t, searchObserved(t, search, tail, ObservedResourceScope{ID: tail}).Hits, 1)
		require.Empty(t, searchObserved(t, search, dropped, ObservedResourceScope{ID: dropped}).Hits)
	})
}

func unfingerprintedCursorCatalog(provider *mockProvider, kept, revoked string, discover bool) *atomic.Bool {
	catalog := canonicalTestCatalog(estateTestPlugin, kept)
	catalog.Types[0].Description = strings.Repeat("x", inventoryCatalogProofBytes+1)
	catalog.Types = append(catalog.Types, canonicalTestCatalog(estateTestPlugin, revoked).Types[0])
	var checked atomic.Bool
	var withdrawn resourcev2.Catalog
	if discover {
		namespace := []resourcev2.Dimension{{Name: "namespace"}}
		scope := resourcev2.QueryScope{catalogInventoryAny("namespace")}
		catalog.Types[1] = catalogInventoryType(revoked, namespace, namespace, scope, scope)
		withdrawn = catalog
		provider.ScopeValuesFunc = func(context.Context, resourcev2.AccessRoute, string) ([]string, error) {
			if checked.Load() {
				return nil, nil
			}
			return []string{"team"}, nil
		}
	} else {
		withdrawn = catalogWithoutInventoryGet(catalog, 1)
	}
	var reads atomic.Int32
	provider.setCatalog(func(ctx context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		// The window reads the catalog to plan, and then at each check.
		if call, _ := invocation.FromContext(ctx); call.Principal().Kind() == invocation.KindWindow && call.Operation() == "resource.Catalog" && reads.Add(1) > 1 {
			checked.Store(true)
		}
		if checked.Load() {
			return withdrawn, nil
		}
		return catalog, nil
	})
	return &checked
}

func TestEstateInventoryCatalogCheckFailureKeepsCursorRunnable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const pages = 5
		ctrl, provider := estateTestProvider(t, "route")
		catalog := provider.currentCatalog()
		var plans, failures, firstContinuationFailures atomic.Int32
		provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			call, _ := invocation.FromContext(ctx)
			if call.Principal().Kind() == invocation.KindWindow && call.Operation() == "resource.Catalog" {
				// Let initial planning and the pages' own admission succeed.
				if n := plans.Add(1); n > 1 && n <= estateInventoryRetries+2 {
					failures.Add(1)
					return resourcev2.Catalog{}, resourcev2.NewError("UNAVAILABLE", "transient catalog check failure")
				}
			}
			return catalog(ctx, req)
		})
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			i := estateTestCursor(t, req)
			switch i {
			case 0, 1:
				// Cross the catalog interval within the original cursor chain.
				time.Sleep(estateInventoryCatalogInterval / 2)
			case 2:
				firstContinuationFailures.Store(failures.Load())
				fallthrough
			case 3:
				// Finish these pages after the next check retry becomes due.
				time.Sleep(2 * estateInventoryBackoff)
			}
			var next *string
			if i+1 < pages {
				next = new(strconv.Itoa(i + 1))
			}
			return estateTestPage(req, "paged-row-"+strconv.Itoa(i), next), nil
		}
		estateTestStart(t, ctrl, "route")
		owner := invocation.NewScope(invocation.KindWindow)
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()), EstateInventoryOptions{PageSize: 1})
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)

		report := estateTestReportWithin(t, inv, estateInventoryCatalogInterval+time.Second, func(r EstateInventoryReport) bool {
			return r.Exhausted == 1
		})
		require.EqualValues(t, 1, firstContinuationFailures.Load(), "a continuation must run during the check's retry backoff")
		require.EqualValues(t, estateInventoryRetries+1, failures.Load())
		require.Equal(t, failures.Load()+1, plans.Load(), "the cursor must finish before the next catalog check")
		require.EqualValues(t, estateInventoryRetries, report.Retries)
		require.Zero(t, report.Refreshes+report.Resets)
		require.EqualValues(t, pages, report.Pages)
		require.Equal(t, pages, report.Retained)
		tail := "paged-row-" + strconv.Itoa(pages-1)
		require.Len(t, searchObserved(t, NewObservedResourceSearch(ctrl, owner), tail, ObservedResourceScope{ID: tail}).Hits, 1)
	})
}

func TestEstateInventoryCatalogRefreshCoalescesAuthorizedWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "allowed", "denied", "idle")
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
			if operation == "resource.Catalog" && target.Connection == "denied" {
				return errors.New("catalog denied")
			}
			return nil
		}))
		var refreshes, refused, stopped atomic.Int32
		provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			actor, _ := invocation.FromContext(ctx)
			if actor.Principal().Kind() == invocation.KindWindow {
				switch req.Route.Connection {
				case "denied":
					refused.Add(1)
				case "idle":
					stopped.Add(1)
				}
			}
			if req.Refresh {
				refreshes.Add(1)
			}
			catalog := canonicalTestCatalog(estateTestPlugin, estateTestKind)
			catalog.Types = nil
			return catalog, nil
		})
		estateTestStart(t, ctrl, "allowed", "denied")
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		first, err := inv.Attach(invocation.NewScope(invocation.KindWindow).Context(t.Context()))
		require.NoError(t, err)
		second, err := inv.Attach(invocation.NewScope(invocation.KindWindow).Context(t.Context()))
		require.NoError(t, err)
		synctest.Wait()
		require.Zero(t, refreshes.Load(), "initial planning should reuse the start's catalog")
		time.Sleep(estateInventoryDiscoveryInterval + estateInventoryCatalogInterval)
		synctest.Wait()
		require.EqualValues(t, 1, refreshes.Load(), "two windows should share one rediscovery")
		require.Zero(t, refused.Load())
		require.Zero(t, stopped.Load())
		first()
		time.Sleep(estateInventoryDiscoveryInterval + estateInventoryCatalogInterval)
		synctest.Wait()
		require.EqualValues(t, 2, refreshes.Load(), "the remaining window should still rediscover")
		second()
		time.Sleep(2 * estateInventoryDiscoveryInterval)
		require.EqualValues(t, 2, refreshes.Load(), "last detach must stop rediscovery")
	})
}

func TestEstateInventoryCatalogRefreshCannotOverwriteNewerObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		start := canonicalTestCatalog(estateTestPlugin, "dynamic::Stale")
		start.Types = nil
		stale := canonicalTestCatalog(estateTestPlugin, "dynamic::Stale")
		current := canonicalTestCatalog(estateTestPlugin, "dynamic::Current")
		interim := current
		interim.Revision = "interim"
		var visible atomic.Pointer[resourcev2.Catalog]
		visible.Store(&start)
		entered, release := make(chan struct{}), make(chan struct{})
		resume := sync.OnceFunc(func() { close(release) })
		defer resume()
		var first atomic.Bool
		provider.setCatalog(func(_ context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if req.Refresh && first.CompareAndSwap(false, true) {
				close(entered)
				<-release
				return stale, nil
			}
			return *visible.Load(), nil
		})
		var stalePages atomic.Int32
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if req.Target.Type == stale.Types[0].Type {
				stalePages.Add(1)
				return estateTestPage(req, "stale-row", nil), nil
			}
			return estateTestPage(req, "current-row", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		owner := invocation.NewScope(invocation.KindWindow)
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		select {
		case <-entered:
		case <-time.After(estateInventoryDiscoveryInterval + estateInventoryCatalogInterval):
			t.Fatal("periodic catalog refresh did not start")
		}
		route := resourcev2.AccessRoute{Connection: "route"}
		visible.Store(&interim)
		_, _, err = ctrl.ObserveCatalog(testInvocationContext(), estateTestPlugin, route)
		require.NoError(t, err)
		visible.Store(&current)
		_, _, err = ctrl.ObserveCatalog(testInvocationContext(), estateTestPlugin, route)
		require.NoError(t, err)
		resume()
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == 1 })
		require.Zero(t, stalePages.Load(), "the old refresh must not promote its response after an ABA revision change")
		require.Len(t, searchObserved(t, NewObservedResourceSearch(ctrl, owner), "current-row", ObservedResourceScope{}).Hits, 1)
	})
}

type estateAuthorityGate struct {
	authorityFileStore
	path    string
	stage   bool
	entered chan struct{}
	release chan struct{}
	resume  func()
}

func (g *estateAuthorityGate) OpenFile(name string, flag int, mode os.FileMode) (*os.File, error) {
	if g.stage && name == g.path+".tmp" {
		close(g.entered)
		<-g.release
	}
	return g.authorityFileStore.OpenFile(name, flag, mode)
}

func (g *estateAuthorityGate) Rename(from, to string) error {
	if !g.stage && to == g.path {
		close(g.entered)
		<-g.release
	}
	return g.authorityFileStore.Rename(from, to)
}

const authorityIsolationType = "dynamic::Widget"

func TestEstateInventoryCatalogPersistenceIsolation(t *testing.T) {
	for _, phase := range []string{"stage", "rename"} {
		t.Run(phase, func(t *testing.T) {
			ctrl, inv, gate, baseline := parkedEstateAuthority(t, phase == "stage")
			hold := time.NewTimer(250 * time.Millisecond)
			defer hold.Stop()
			elapsed := startBesideParkedAuthority(t, ctrl, gate)
			t.Logf("same-plugin first start: inventory off %s, during held %s %s (delta %s)", baseline, phase, elapsed, elapsed-baseline)
			<-hold.C
			gate.resume()
			estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages >= 5 && r.Running+r.Pending == 0 })
			requireDurableAuthority(t, ctrl, "inventory", authorityIsolationType)
			requireDurableAuthority(t, ctrl, "fresh", estateTestKind)
		})
	}
}

func TestEstateInventoryRetiresRouteWithoutFencingUnrelatedStart(t *testing.T) {
	ctrl, inv, gate, _ := parkedEstateAuthority(t, false)
	done := make(chan error, 1)
	defer gate.resume()
	go func() {
		_, stopErr := ctrl.StopConnection(testInvocationContext(), estateTestPlugin, "inventory")
		done <- stopErr
	}()
	awaitEstateAuthorityRetirement(t, ctrl, inv)
	_, err := ctrl.Catalog(testInvocationContext(), estateTestPlugin, resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: "inventory"}, Refresh: false})
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	startBesideParkedAuthority(t, ctrl, gate)
	gate.resume()
	select {
	case err = <-done:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("same-route retirement did not follow the parked writer")
	}
	store, err := ctrl.pluginStoreFn(estateTestPlugin)
	require.NoError(t, err)
	_, err = store.Stat(gate.path)
	require.ErrorIs(t, err, os.ErrNotExist, "the retired writer's authority must not outlive retirement")
	requireDurableAuthority(t, ctrl, "fresh", estateTestKind)
}

func awaitEstateAuthorityRetirement(t *testing.T, ctrl *controller, inv *EstateInventory) {
	t.Helper()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		changed := inv.Changed()
		ctrl.pluginsMu.RLock()
		retiring := ctrl.plugins[estateTestPlugin].sourceTransitioning("inventory")
		ctrl.pluginsMu.RUnlock()
		if retiring {
			return
		}
		select {
		case <-changed:
		case <-timer.C:
			t.Fatal("the route did not enter durable retirement")
		}
	}
}

func parkedEstateAuthority(t *testing.T, stage bool) (*controller, *EstateInventory, *estateAuthorityGate, time.Duration) {
	t.Helper()
	ctrl, provider := estateTestProvider(t, "inventory", "ready", "fresh")
	start := provider.StartConnectionFunc
	provider.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		if id == "baseline-fresh" || id == "fresh" {
			time.Sleep(25 * time.Millisecond)
		}
		return start(ctx, id)
	}
	var installed atomic.Bool
	provider.setCatalog(func(_ context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		if req.Route.Connection == "inventory" && req.Refresh {
			installed.Store(true)
		}
		if req.Route.Connection == "inventory" && installed.Load() {
			catalog := canonicalTestCatalog(estateTestPlugin, authorityIsolationType)
			catalog.Revision = "installed"
			return catalog, nil
		}
		return canonicalTestCatalog(estateTestPlugin, estateTestKind), nil
	})
	provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
		address := req.Reference.Address
		return canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID), nil
	}
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return estateTestPage(req, "already-searchable", nil), nil
	}
	estateTestStart(t, ctrl, "inventory", "ready")
	began := time.Now()
	estateTestStart(t, ctrl, "baseline-fresh")
	baseline := time.Since(began)
	inv := ctrl.ConfigureEstateInventory(nil)
	t.Cleanup(inv.Close)
	resolver := ctrl.finite.authorities[estateTestPlugin]
	gate := &estateAuthorityGate{
		authorityFileStore: resolver.root, path: authorityRoutePath(authorityConnection{estateTestPlugin, "inventory"}),
		stage: stage, entered: make(chan struct{}), release: make(chan struct{}), resume: nil,
	}
	gate.resume = sync.OnceFunc(func() { close(gate.release) })
	resolver.root = gate
	t.Cleanup(gate.resume)
	_, err := inv.Attach(invocation.NewScope(invocation.KindWindow).Context(t.Context()))
	require.NoError(t, err)
	estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 3 })
	makeEstateCatalogCheckDue(inv)
	select {
	case <-gate.entered:
	case <-time.After(time.Second):
		t.Fatal("catalog change never reached the authority commit")
	}
	return ctrl, inv, gate, baseline
}

func makeEstateCatalogCheckDue(inv *EstateInventory) {
	inv.mu.Lock()
	lane := inv.lanes[observedSearchRouteKey{estateTestPlugin, "inventory"}]
	now := time.Now()
	lane.catalogRefresh.after = now
	for _, batch := range lane.batches {
		batch.catalog.checkAt = now
	}
	inv.mu.Unlock()
	signalEstateInventory(inv.wake)
}

func startBesideParkedAuthority(t *testing.T, ctrl *controller, gate *estateAuthorityGate) time.Duration {
	t.Helper()
	deadline := time.AfterFunc(time.Second, gate.resume)
	defer deadline.Stop()
	declined, err := ctrl.RestartRunningConnection(testInvocationContext(), estateTestPlugin, "ready")
	require.NoError(t, err)
	require.False(t, declined)
	input := admittedGetRequest(t, ctrl, estateTestPlugin, "ready", estateTestKind, "foreground")
	record, err := ctrl.Get(testInvocationContext(), estateTestPlugin, input)
	require.NoError(t, err)
	require.Equal(t, "foreground", record.Record.Reference.Address.ID)
	began := time.Now()
	fresh, err := ctrl.StartConnection(testInvocationContext(), estateTestPlugin, "fresh")
	elapsed := time.Since(began)
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, fresh.Status)
	require.True(t, deadline.Stop(), "first same-plugin start must finish while the other route's commit is still parked")
	return elapsed
}

func requireDurableAuthority(t *testing.T, ctrl *controller, connection, typ string) {
	t.Helper()
	current := ctrl.finite.authorities[estateTestPlugin]
	authority, found := current.Bound(estateTestPlugin, connection, estateTestPlugin, typ)
	require.True(t, found)
	store, err := ctrl.pluginStoreFn(estateTestPlugin)
	require.NoError(t, err)
	durable, err := NewAuthorityResolver(store)
	require.NoError(t, err)
	require.True(t, durable.Matches(estateTestPlugin, connection, estateTestPlugin, typ, authority))
}

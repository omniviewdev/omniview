package resource

import (
	"context"
	"errors"
	"os"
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
	for _, revision := range []string{"new-revision", "same-revision"} {
		t.Run(revision, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const kind, name = "dynamic::Widget", "created-after-connect"
				ctrl, provider := estateTestProvider(t, "route")
				present := canonicalTestCatalog(estateTestPlugin, kind)
				empty := present
				empty.Types = nil
				withdrawn := present
				withdrawn.Types = []resourcev2.ResourceType{present.Types[0]}
				withdrawn.Types[0].Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationEnumerate}}
				removed := empty
				if revision == "new-revision" {
					present.Revision, withdrawn.Revision, removed.Revision = "added", "withdrawn", "removed"
				}
				var offered, visible atomic.Pointer[resourcev2.Catalog]
				offered.Store(&empty)
				visible.Store(&empty)
				provider.CatalogFunc = func(_ context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					if req.Refresh {
						visible.Store(offered.Load())
					}
					return *visible.Load(), nil
				}
				provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
					return estateTestPage(req, name, nil), nil
				}
				estateTestStart(t, ctrl, "route")
				owner := invocation.NewScope(invocation.TrustedUI)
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
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			actor, _ := invocation.FromContext(ctx)
			if actor.Principal().Origin() == invocation.TrustedUI {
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
		}
		estateTestStart(t, ctrl, "allowed", "denied")
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		first, err := inv.Attach(invocation.NewScope(invocation.TrustedUI).Context(t.Context()))
		require.NoError(t, err)
		second, err := inv.Attach(invocation.NewScope(invocation.TrustedUI).Context(t.Context()))
		require.NoError(t, err)
		synctest.Wait()
		require.Zero(t, refreshes.Load(), "initial planning should reuse the start's catalog")
		time.Sleep(estateInventoryCatalogInterval + 3*DefaultEstateInventoryPagePace)
		synctest.Wait()
		require.EqualValues(t, 1, refreshes.Load(), "two windows should share one rediscovery")
		require.Zero(t, refused.Load())
		require.Zero(t, stopped.Load())
		first()
		time.Sleep(estateInventoryCatalogInterval)
		synctest.Wait()
		require.EqualValues(t, 2, refreshes.Load(), "the remaining window should still rediscover")
		second()
		time.Sleep(2 * estateInventoryCatalogInterval)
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
		provider.CatalogFunc = func(_ context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if req.Refresh && first.CompareAndSwap(false, true) {
				close(entered)
				<-release
				return stale, nil
			}
			return *visible.Load(), nil
		}
		var stalePages atomic.Int32
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if req.Target.Type == stale.Types[0].Type {
				stalePages.Add(1)
				return estateTestPage(req, "stale-row", nil), nil
			}
			return estateTestPage(req, "current-row", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		owner := invocation.NewScope(invocation.TrustedUI)
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		select {
		case <-entered:
		case <-time.After(estateInventoryCatalogInterval + time.Second):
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
	stage, armed atomic.Bool
	entered      chan struct{}
	release      chan struct{}
}

func (g *estateAuthorityGate) block(stage bool) {
	if g.stage.Load() == stage && g.armed.CompareAndSwap(true, false) {
		close(g.entered)
		<-g.release
	}
}

func (g *estateAuthorityGate) OpenFile(name string, flag int, mode os.FileMode) (*os.File, error) {
	g.block(true)
	return g.authorityFileStore.OpenFile(name, flag, mode)
}

func (g *estateAuthorityGate) Rename(from, to string) error {
	g.block(false)
	return g.authorityFileStore.Rename(from, to)
}

func TestEstateInventoryCatalogPersistenceIsolation(t *testing.T) {
	for _, phase := range []string{"stage", "rename"} {
		t.Run(phase, func(t *testing.T) {
			ctrl, provider := estateTestProvider(t, "inventory", "ready", "fresh")
			const peerPlugin = "other-fixture"
			other := &mockProvider{StartConnectionFunc: provider.StartConnectionFunc, CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				return canonicalTestCatalog(peerPlugin, estateTestKind), nil
			}}
			registerMockPlugin(ctrl, peerPlugin, other)
			startedFresh := make(chan struct{})
			start := provider.StartConnectionFunc
			provider.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
				if id == "baseline-fresh" || id == "same-plugin-fresh" {
					time.Sleep(25 * time.Millisecond)
				}
				if id == "same-plugin-fresh" {
					close(startedFresh)
				}
				return start(ctx, id)
			}
			var installed atomic.Bool
			provider.CatalogFunc = func(_ context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				if req.Route.Connection == "inventory" && req.Refresh {
					installed.Store(true)
				}
				if req.Route.Connection == "inventory" && installed.Load() {
					catalog := canonicalTestCatalog(estateTestPlugin, "dynamic::Widget")
					catalog.Revision = "installed"
					return catalog, nil
				}
				return canonicalTestCatalog(estateTestPlugin, estateTestKind), nil
			}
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
			defer inv.Close()
			resolver := ctrl.finite.authorities[estateTestPlugin]
			gate := &estateAuthorityGate{authorityFileStore: resolver.root, entered: make(chan struct{}), release: make(chan struct{})}
			gate.stage.Store(phase == "stage")
			gate.armed.Store(true)
			resolver.root = gate
			resume := sync.OnceFunc(func() { close(gate.release) })
			defer resume()
			_, err := inv.Attach(invocation.NewScope(invocation.TrustedUI).Context(t.Context()))
			require.NoError(t, err)
			estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 3 })
			// Advance only the catalog lane's due time; the held I/O uses
			// wall time because a mutex wait does not advance synctest time.
			inv.mu.Lock()
			lane := inv.lanes[observedSearchRouteKey{estateTestPlugin, "inventory"}]
			now := time.Now()
			lane.catalogRefresh.after = now
			for _, batch := range lane.batches {
				batch.catalog.checkAt = now
			}
			inv.mu.Unlock()
			signalEstateInventory(inv.wake)
			select {
			case <-gate.entered:
			case <-time.After(time.Second):
				t.Fatal("catalog change never reached the authority commit")
			}

			// Release the artificial hold on regression rather than leaving a
			// stuck foreground call (which may be waiting for a lock).
			deadline := time.AfterFunc(time.Second, resume)
			defer deadline.Stop()
			declined, err := ctrl.RestartRunningConnection(testInvocationContext(), estateTestPlugin, "ready")
			require.NoError(t, err)
			require.False(t, declined)
			input := admittedGetRequest(t, ctrl, estateTestPlugin, "ready", estateTestKind, "foreground")
			record, err := ctrl.Get(testInvocationContext(), estateTestPlugin, input)
			require.NoError(t, err)
			require.Equal(t, "foreground", record.Record.Reference.Address.ID)

			// A new route needing durable authority can also start while the
			// write is staged, or on another plugin while rename is parked.
			plugin := estateTestPlugin
			if phase == "rename" {
				plugin = peerPlugin
			}
			fresh, err := ctrl.StartConnection(testInvocationContext(), plugin, "fresh")
			require.NoError(t, err)
			require.Equal(t, types.ConnectionStatusConnected, fresh.Status)
			require.True(t, deadline.Stop(), "independent foreground operations must finish while the commit is still parked")
			freshRoute := "fresh"
			if phase == "rename" {
				type outcome struct {
					status  types.ConnectionStatus
					elapsed time.Duration
					err     error
				}
				freshRoute = "same-plugin-fresh"
				finished := make(chan outcome, 1)
				go func() {
					began := time.Now()
					status, err := ctrl.StartConnection(testInvocationContext(), estateTestPlugin, freshRoute)
					finished <- outcome{status, time.Since(began), err}
				}()
				select {
				case <-startedFresh:
				case <-time.After(time.Second):
					t.Fatal("provider start did not run during the held rename")
				}
				var got outcome
				select {
				case got = <-finished:
				case <-time.After(250 * time.Millisecond):
					resume()
					select {
					case got = <-finished:
					case <-time.After(time.Second):
						t.Fatal("first start did not resume after the inventory rename")
					}
				}
				require.NoError(t, got.err)
				require.Equal(t, types.ConnectionStatusConnected, got.status.Status)
				t.Logf("same-plugin fresh start without inventory = %s, during parked inventory rename = %s (increment %s)", baseline, got.elapsed, got.elapsed-baseline)
			}
			resume()
			estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages > 3 && r.Running+r.Pending == 0 })
			store, err := ctrl.pluginStoreFn(estateTestPlugin)
			require.NoError(t, err)
			durable, err := NewAuthorityResolver(store)
			require.NoError(t, err)
			_, present := durable.Bound(estateTestPlugin, "inventory", estateTestPlugin, "dynamic::Widget")
			require.True(t, present, "inventory's committed authority must survive the competing start")
			_, present = durable.Bound(estateTestPlugin, freshRoute, estateTestPlugin, estateTestKind)
			require.True(t, present, "the new route's durable assignment must survive the competing inventory commit")
		})
	}
}

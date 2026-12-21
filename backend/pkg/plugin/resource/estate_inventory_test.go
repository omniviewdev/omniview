package resource

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

const estateTestPlugin, estateTestKind = "estate-fixture", "native::Pod"

func estateTestProvider(t *testing.T, routes ...string) (*controller, *mockProvider) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	useInventoryTestDisk(t, ctrl)
	provider := &mockProvider{
		CatalogFunc: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return canonicalTestCatalog(estateTestPlugin, estateTestKind), nil
		},
		StartConnectionFunc: func(_ context.Context, id string) (types.ConnectionStatus, error) {
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id}}, nil
		},
		StopConnectionFunc: func(_ context.Context, id string) (types.Connection, error) {
			return types.Connection{ID: id}, nil
		},
	}
	registerMockPlugin(ctrl, estateTestPlugin, provider)
	for _, id := range routes {
		ctrl.connections[estateTestPlugin] = append(ctrl.connections[estateTestPlugin], types.Connection{ID: id})
	}
	return ctrl, provider
}

func useInventoryTestDisk(t testing.TB, ctrl *controller) {
	t.Helper()
	if !ctrl.searchObservations.inventoryReady() {
		openInventoryTestDisk(t, ctrl, DefaultEstateDiskBytes)
	}
}

func openInventoryTestDisk(t testing.TB, ctrl *controller, maxBytes int64) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "inventory.db")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	require.NoError(t, err)
	require.NoError(t, ctrl.ConfigureEstateSearch(file, EstateSearchOptions{MaxDiskBytes: maxBytes, MaxCacheBytes: 0}))
	t.Cleanup(func() { require.NoError(t, ctrl.CloseEstateSearch()) })
}

func estateTestStart(t *testing.T, ctrl *controller, routes ...string) {
	t.Helper()
	for _, route := range routes {
		_, err := ctrl.StartConnection(testInvocationContext(), estateTestPlugin, route)
		require.NoError(t, err)
	}
}

func estateTestPolicy(rule EstateInventoryRule) EstateInventoryPolicy {
	return func(pluginID string) []EstateInventoryRule {
		if pluginID == rule.PluginID {
			return []EstateInventoryRule{rule}
		}
		return nil
	}
}

func estateTestRule() EstateInventoryRule {
	return EstateInventoryRule{PluginID: estateTestPlugin, ResourceType: estateTestKind, Representation: "native"}
}

func estateTestPage(req resourcev2.EnumerateRequest, id string, next *string) resourcev2.SourcePage {
	row := sourceTestRecord(req.Target, id, "uid-"+id)
	for _, constraint := range req.Target.Scope {
		if constraint.Dimension == "namespace" {
			row.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: constraint.Dimension, Value: (*constraint.Values)[0]}}
		}
	}
	return resourcev2.SourcePage{Records: []resourcev2.Record{row}, NextCursor: next, Count: resourcev2.Count{Kind: "unknown"}, Coverage: row.Coverage, Consistency: resourcev2.ConsistencyBestEffort}
}

func estateTestReport(t *testing.T, inv *EstateInventory, ready func(EstateInventoryReport) bool) EstateInventoryReport {
	t.Helper()
	return estateTestReportWithin(t, inv, time.Second, ready)
}

func estateTestReportWithin(t *testing.T, inv *EstateInventory, budget time.Duration, ready func(EstateInventoryReport) bool) EstateInventoryReport {
	t.Helper()
	timeout := time.NewTimer(budget)
	defer timeout.Stop()
	for {
		changed := inv.Changed()
		report := inv.Report()
		if ready(report) {
			return report
		}
		select {
		case <-changed:
		case <-timeout.C:
			t.Fatalf("inventory did not reach expected state: %+v", inv.Report())
		}
	}
}

func estateTestPartitionBoundary(namespaces map[invocation.Principal]string) *invocation.Boundary {
	return invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, target invocation.Target) error {
		if operation != "resource.Enumerate" {
			return nil
		}
		var scope resourcev2.QueryScope
		want := namespaces[p]
		if want == "" || json.Unmarshal([]byte(target.Scope["query-scope"]), &scope) != nil ||
			!slices.ContainsFunc(scope, func(c resourcev2.ScopeConstraint) bool {
				return c.Dimension == "namespace" && c.Match == resourcev2.ScopeOneOf && c.Values != nil && slices.Equal(*c.Values, []string{want})
			}) {
			return errors.New("partition denied")
		}
		return nil
	}))
}

func estateTestRecordPeak(peak *atomic.Int32, active int32) {
	for {
		old := peak.Load()
		if active <= old || peak.CompareAndSwap(old, active) {
			return
		}
	}
}

func TestEstateInventoryStartedRoutesAndExactPartitions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "started", "idle")
		planning := make(chan struct{})
		registerMockPlugin(ctrl, estateTestPlugin, &estateGrantedProvider{mockProvider: provider, onCall: func(call invocation.Request) {
			if call.Operation() == "resource.Catalog" {
				<-planning
			}
		}})
		catalog := provider.currentCatalog()
		provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			out, err := catalog(ctx, req)
			typ := &out.Types[0]
			typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
			typ.QueryDimensions = []resourcev2.Dimension{{Name: "namespace"}, {Name: "name"}}
			for i := range typ.Capabilities {
				typ.Capabilities[i].Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}, {Dimension: "name", Match: resourcev2.ScopeAny}}
			}
			return out, err
		})
		owner := invocation.NewScope(invocation.KindWindow)
		other := invocation.NewScope(invocation.KindWindow)
		namespaces := map[invocation.Principal]string{owner.Principal(): "blue", other.Principal(): "green"}
		var scopeCalls, pageCalls atomic.Int32
		provider.ScopeValuesFunc = func(ctx context.Context, route resourcev2.AccessRoute, dimension string) ([]string, error) {
			scopeCalls.Add(1)
			if actor, ok := invocation.FromContext(ctx); !ok || namespaces[actor.Principal()] == "" || route.Connection != "started" || dimension != "namespace" {
				return nil, errors.New("scope discovery did not use the admitted route and owner")
			}
			return []string{"not-selected", "green", "blue", "blue"}, nil
		}
		ctrl.boundary = estateTestPartitionBoundary(namespaces)
		provider.EnumerateFunc = func(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			pageCalls.Add(1)
			actor, _ := invocation.FromContext(ctx)
			want := namespaces[actor.Principal()]
			if want == "" || req.Target.Route.Connection != "started" || req.Target.Type != estateTestKind || req.Target.Scope[0].Match != resourcev2.ScopeOneOf || !slices.Equal(*req.Target.Scope[0].Values, []string{want}) {
				return resourcev2.SourcePage{}, errors.New("broadened enumeration")
			}
			return estateTestPage(req, want+"-visible", nil), nil
		}
		estateTestStart(t, ctrl, "started")
		rule := estateTestRule()
		rule.PartitionDimension = "namespace"
		rule.Scope = resourcev2.QueryScope{{Dimension: "name", Match: resourcev2.ScopeAny}, {Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{"blue", "green", "unadvertised"})}}
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(rule))
		defer inv.Close()
		_, err := inv.Attach(invocation.HostContext(t.Context()))
		require.Error(t, err)
		_, err = inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		_, err = inv.Attach(other.Context(t.Context()))
		require.NoError(t, err)
		synctest.Wait()
		close(planning)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted+r.Denied == 4 && r.Pending+r.Running == 0 })
		require.Equal(t, 2, report.Denied)
		require.Equal(t, 2, report.Retained)
		require.EqualValues(t, 1, scopeCalls.Load(), "the windows of a route discover its partitions once")
		require.EqualValues(t, 2, pageCalls.Load())
		search := NewObservedResourceSearch(ctrl, owner)
		results, err := search.SearchObservedResources(t.Context(), "blue-visible", 5, ObservedResourceScope{})
		require.NoError(t, err)
		require.Len(t, results.Hits, 1)
		foreignSearch := NewObservedResourceSearch(ctrl, other)
		require.Empty(t, searchObserved(t, foreignSearch, "blue-visible", ObservedResourceScope{ID: "blue-visible"}).Hits)
		require.Empty(t, searchObserved(t, search, "green-visible", ObservedResourceScope{ID: "green-visible"}).Hits)
		green := searchObserved(t, foreignSearch, "green-visible", ObservedResourceScope{}).Hits
		require.Len(t, green, 1)
		require.EqualValues(t, 2, pageCalls.Load(), "search cannot enumerate")
		provider.GetFunc = func(ctx context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			actor, _ := invocation.FromContext(ctx)
			require.Equal(t, owner.Principal(), actor.Principal())
			require.Equal(t, "started", req.Route.Connection)
			require.Equal(t, "native", req.Representation)
			require.Equal(t, "blue-visible", req.Reference.Address.ID)
			require.Equal(t, "uid-blue-visible", *req.Reference.Incarnation)
			require.Equal(t, []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "blue"}}, req.Reference.Address.Scope)
			a := req.Reference.Address
			row := canonicalTestRecord(a.Provider, a.Authority, a.Type, a.ID)
			row.Reference = req.Reference
			return row, nil
		}
		_, err = search.ResolveObservedResource(t.Context(), results.Hits[0].Handle)
		require.NoError(t, err)
		_, err = foreignSearch.ResolveObservedResource(t.Context(), results.Hits[0].Handle)
		require.Error(t, err)
		_, err = search.ResolveObservedResource(t.Context(), green[0].Handle)
		require.Error(t, err)
	})
}

func TestEstateInventoryWindowYieldsOnlyPendingPagesWithoutStarvation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lane := &estateInventoryLane{}
		s := &EstateInventory{lanes: map[observedSearchRouteKey]*estateInventoryLane{{"plugin", "route"}: lane}}
		batch := &estateInventoryBatch{lane: lane}
		page := &estateInventoryJob{state: estateInventoryPending}
		batch.planner.state = estateInventoryPending
		s.yieldToWindow("plugin", "other")
		var other estateInventoryPick
		other.consider(batch, page, time.Now())
		require.Same(t, page, other.job)

		s.yieldToWindow("plugin", "route")
		var pick estateInventoryPick
		pick.consider(batch, page, time.Now())
		require.Nil(t, pick.job)
		require.Equal(t, 100*time.Millisecond, time.Until(pick.next))
		pick.consider(batch, &batch.planner, time.Now())
		require.Same(t, &batch.planner, pick.job)

		time.Sleep(90 * time.Millisecond)
		s.yieldToWindow("plugin", "route")
		time.Sleep(10 * time.Millisecond)
		var resumed estateInventoryPick
		resumed.consider(batch, page, time.Now())
		require.Same(t, page, resumed.job)
	})
}

func TestEstateInventoryPacesRoutesAndBoundsRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "a", "b", "c", "d")
		estateTestStart(t, ctrl, "a", "b", "c", "d")
		type call struct {
			route, cursor string
			at            time.Time
		}
		var mu sync.Mutex
		var calls []call
		attempts := make(map[string]int)
		var running, peak atomic.Int32
		provider.EnumerateFunc = func(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			route := req.Target.Route.Connection
			cursor := ""
			if req.Cursor != nil {
				cursor = *req.Cursor
			}
			mu.Lock()
			calls = append(calls, call{route: route, cursor: cursor, at: time.Now()})
			attempts[route]++
			attempt := attempts[route]
			mu.Unlock()
			estateTestRecordPeak(&peak, running.Add(1))
			defer running.Add(-1)
			select {
			case <-time.After(time.Millisecond):
			case <-ctx.Done():
				return resourcev2.SourcePage{}, ctx.Err()
			}
			switch {
			case route == "a" && attempt == 2:
				return resourcev2.SourcePage{}, resourcev2.NewError("UNAVAILABLE", "transient")
			case route == "a" && attempt == 3:
				return resourcev2.SourcePage{}, resourcev2.NewError("RESET_REQUIRED", "stale cursor")
			case cursor == "":
				return estateTestPage(req, route+"-1", new("next")), nil
			case route == "b":
				return estateTestPage(req, route+"-2", new("next")), nil
			default:
				return estateTestPage(req, route+"-2", nil), nil
			}
		}
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err := inv.Attach(invocation.NewScope(invocation.KindWindow).Context(t.Context()))
		require.NoError(t, err)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted+r.Partial == 4 && r.Pending+r.Running == 0 })
		require.Equal(t, 3, report.Exhausted)
		require.Equal(t, 1, report.Partial)
		require.EqualValues(t, 1, report.Resets)
		require.EqualValues(t, 1, report.Retries)
		require.Equal(t, 1, report.PeakRouteRunning)
		require.LessOrEqual(t, int(peak.Load()), report.PeakRunning)
		require.Greater(t, report.PeakRunning, 1)
		require.Less(t, report.PeakRunning, 4)
		mu.Lock()
		defer mu.Unlock()
		require.GreaterOrEqual(t, len(calls), 4)
		prefix := make(map[string]struct{})
		for _, entry := range calls[:4] {
			require.Empty(t, entry.cursor, "every ready route starts before a continuation")
			prefix[entry.route] = struct{}{}
		}
		require.Len(t, prefix, 4)
		var a []call
		for _, c := range calls {
			if c.route == "a" {
				a = append(a, c)
			}
		}
		require.Len(t, a, 5)
		require.Equal(t, []string{"", "next", "next", "", "next"}, []string{a[0].cursor, a[1].cursor, a[2].cursor, a[3].cursor, a[4].cursor})
		require.GreaterOrEqual(t, a[1].at.Sub(a[0].at), 10*time.Millisecond)
		require.Greater(t, a[2].at.Sub(a[1].at), a[1].at.Sub(a[0].at))
		require.Equal(t, 2, attempts["b"], "cyclic cursors must not be dispatched again")
	})
}

func TestEstateInventoryBackoffLeavesOtherRoutesAndLiveSourcesRunning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		useInventoryTestDisk(t, ctrl)
		provider := demandOwnershipTestProvider()
		var failures atomic.Int32
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if req.Target.Route.Connection == "conn-1" {
				failures.Add(1)
				return resourcev2.SourcePage{}, context.DeadlineExceeded
			}
			return estateTestPage(req, "healthy", nil), nil
		}
		registerMockPlugin(ctrl, "p1", provider)
		ctrl.connections["p1"] = []types.Connection{{ID: "conn-1"}, {ID: "conn-2"}}
		for _, id := range []string{"conn-1", "conn-2"} {
			_, err := ctrl.StartConnection(testInvocationContext(), "p1", id)
			require.NoError(t, err)
		}
		target := admittedReadTarget(t, ctrl, "p1", "conn-1", estateTestKind)
		view := sourceTestOpen(t, ctrl, target)
		open := sourceNextOpen(t, provider.scriptedSourceProvider)
		rule := estateTestRule()
		rule.PluginID = "p1"
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(rule), EstateInventoryOptions{Workers: 1})
		defer inv.Close()
		estateSharedWindow(t, inv)
		estateTestReportWithin(t, inv, 90*time.Millisecond, func(r EstateInventoryReport) bool {
			return r.Exhausted == 1 && r.Retries == 1
		})
		time.Sleep(2 * estateInventoryTimeout)
		require.EqualValues(t, 3, failures.Load())
		require.Equal(t, 1, inv.Report().Retained)
		select {
		case <-open.stream.closed:
			t.Fatal("inventory failure closed a live source")
		default:
		}
		require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
		select {
		case <-open.stream.closed:
		case <-time.After(time.Second):
			t.Fatal("source survived its final interest")
		}
	})
}

func TestEstateInventoryStartFencesDelayedStoppedPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		foreground := invocation.NewScope(invocation.KindWindow)
		inventory := invocation.NewScope(invocation.KindWindow)
		entered := make(chan chan struct{})
		var pages atomic.Int32
		provider.EnumerateFunc = func(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			actor, _ := invocation.FromContext(ctx)
			if actor.Principal() == foreground.Principal() {
				return estateTestPage(req, "foreground-before-start", nil), nil
			}
			if pages.Add(1) == 1 {
				return estateTestPage(req, "inventory-before-start", new("next")), nil
			}
			release := make(chan struct{})
			select {
			case entered <- release:
			case <-ctx.Done():
				return resourcev2.SourcePage{}, ctx.Err()
			}
			select {
			case <-release:
				return resourcev2.SourcePage{}, resourcev2.NewError(scopeCodeConnectionNotStarted, "The connection stopped.")
			case <-ctx.Done():
				return resourcev2.SourcePage{}, ctx.Err()
			}
		}
		estateTestStart(t, ctrl, "route")
		ctx := foreground.Context(t.Context())
		target, err := ctrl.ResolveTarget(ctx, estateTestPlugin, ResolveTargetRequest{
			Route: resourcev2.AccessRoute{Connection: "route"}, Type: estateTestKind, Representation: "native",
		})
		require.NoError(t, err)
		_, err = ctrl.Enumerate(ctx, estateTestPlugin, HostEnumerateRequest{
			TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: target.Target, PageSize: 16},
		})
		require.NoError(t, err)
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err = inv.Attach(inventory.Context(t.Context()))
		require.NoError(t, err)
		waitStop := func() chan struct{} {
			t.Helper()
			select {
			case release := <-entered:
				return release
			case <-time.After(time.Second):
				t.Fatal("inventory did not dispatch its page")
				return nil
			}
		}
		assertEvidence := func(count int) {
			t.Helper()
			for _, evidence := range []struct {
				owner *invocation.Scope
				name  string
			}{
				{foreground, "foreground-before-start"},
				{inventory, "inventory-before-start"},
			} {
				search := NewObservedResourceSearch(ctrl, evidence.owner)
				result := searchObserved(t, search, evidence.name, ObservedResourceScope{ID: evidence.name})
				require.Len(t, result.Hits, count, evidence.name)
			}
		}
		delayed := waitStop()
		assertEvidence(1)
		estateTestStart(t, ctrl, "route")
		close(delayed)

		current := waitStop()
		assertEvidence(1) // No new positive read could have restored either proof.
		close(current)
		synctest.Wait()
		assertEvidence(0)
		time.Sleep(2 * estateInventoryRefresh)
		require.EqualValues(t, 3, pages.Load(), "a current stopped answer still parks the lane")
	})
}

func TestEstateInventoryCancelsSetupAndStopsLatePages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "setup", "page")
		estateTestStart(t, ctrl, "setup", "page")
		started := make(chan struct{})
		canceled := make(chan struct{})
		catalog := provider.currentCatalog()
		provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if req.Route.Connection != "setup" {
				return catalog(ctx, req)
			}
			close(started)
			<-ctx.Done()
			close(canceled)
			return resourcev2.Catalog{}, ctx.Err()
		})
		working := make(chan struct{})
		terminated := make(chan struct{})
		release := make(chan struct{})
		releasePage := sync.OnceFunc(func() { close(release) })
		defer releasePage()
		provider.EnumerateFunc = func(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			close(working)
			<-ctx.Done()
			close(terminated)
			<-release
			return estateTestPage(req, "late-row", new("late-cursor")), nil
		}
		owner := invocation.NewScope(invocation.KindWindow)
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		<-started
		<-working
		_, err = ctrl.StopConnection(testInvocationContext(), estateTestPlugin, "page")
		require.NoError(t, err)
		<-terminated
		releasePage()
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Running == 1 })
		results, err := NewObservedResourceSearch(ctrl, owner).SearchObservedResources(t.Context(), "late-row", 5, ObservedResourceScope{})
		require.NoError(t, err)
		require.Empty(t, results.Hits)
		ctrl.RetireSourceOwner(owner.Principal().Owner())
		<-canceled
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Running+r.Pending == 0 })
		require.Zero(t, report.Retained)
		require.Zero(t, report.Pages)
	})
}

func TestEstateInventoryRefreshRechecksAdvertisedPartitions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "a")
		catalog := provider.currentCatalog()
		provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			out, err := catalog(ctx, req)
			typ := &out.Types[0]
			typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
			typ.QueryDimensions = typ.IdentityDimensions
			wide := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
			typ.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: wide}, {Operation: resourcev2.OperationEnumerate, Scope: wide}}
			return out, err
		})
		available := atomic.Pointer[string]{}
		available.Store(new("old-namespace"))
		provider.ScopeValuesFunc = func(context.Context, resourcev2.AccessRoute, string) ([]string, error) {
			return []string{*available.Load()}, nil
		}
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return estateTestPage(req, (*req.Target.Scope[0].Values)[0]+"-row", nil), nil
		}
		owner := invocation.NewScope(invocation.KindWindow)
		rule := estateTestRule()
		rule.PartitionDimension = "namespace"
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(rule))
		defer inv.Close()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		synctest.Wait()
		require.Zero(t, inv.Report().Pages, "a configured connection is not a started route")
		estateTestStart(t, ctrl, "a")
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 1 })
		search := NewObservedResourceSearch(ctrl, owner)
		require.Len(t, searchObserved(t, search, "old-namespace-row", ObservedResourceScope{}).Hits, 1)

		available.Store(new("new-namespace"))
		time.Sleep(estateInventoryRefresh)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == 2 && r.Exhausted == 1 })
		require.EqualValues(t, 1, report.Refreshes)
		require.Equal(t, 1, report.Retained)
		require.Empty(t, searchObserved(t, search, "old-namespace-row", ObservedResourceScope{}).Hits)
		require.Len(t, searchObserved(t, search, "new-namespace-row", ObservedResourceScope{}).Hits, 1)
	})
}

func TestEstateInventorySetupTimeoutDoesNotBlockAnotherRoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "blocked", "healthy")
		estateTestStart(t, ctrl, "blocked", "healthy")
		catalog := provider.currentCatalog()
		var blocked atomic.Int32
		provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if req.Route.Connection == "blocked" {
				blocked.Add(1)
				<-ctx.Done()
				return resourcev2.Catalog{}, ctx.Err()
			}
			return catalog(ctx, req)
		})
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return estateTestPage(req, "healthy-row", nil), nil
		}
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err := inv.Attach(invocation.NewScope(invocation.KindWindow).Context(t.Context()))
		require.NoError(t, err)
		initial := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 1 })
		require.Equal(t, 1, initial.Running)
		time.Sleep(time.Duration(estateInventoryRetries+1)*estateInventoryTimeout + time.Second)
		report := inv.Report()
		require.Zero(t, report.Pending+report.Running)
		require.Equal(t, 1, report.Partial)
		require.Equal(t, 1, report.Retained)
		require.EqualValues(t, estateInventoryRetries, report.Retries)
		require.EqualValues(t, estateInventoryRetries+1, blocked.Load())
	})
}

func TestEstateInventoryNonQuotaOmissionDoesNotStopPaging(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "a")
		estateTestStart(t, ctrl, "a")
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if req.Cursor != nil {
				return estateTestPage(req, "admitted-row", new(strings.Repeat("x", estateInventoryMaxCursorBytes+1))), nil
			}
			page := estateTestPage(req, "row-without-incarnation", new("next"))
			page.Records[0].Reference.Incarnation = nil
			return page, nil
		}
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		owner := invocation.NewScope(invocation.KindWindow)
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Partial == 1 && r.Running+r.Pending == 0 })
		require.EqualValues(t, 2, report.Pages)
		require.EqualValues(t, 1, report.Omitted)
		require.Zero(t, report.Saturations)
		require.EqualValues(t, 1, report.Limited, "never dispatch an oversized continuation")
		require.Len(t, searchObserved(t, NewObservedResourceSearch(ctrl, owner), "admitted-row", ObservedResourceScope{}).Hits, 1)
	})
}

func TestEstateInventoryIndexesMoreThan8192InOneScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const records = 8193
		ctrl, provider := estateTestProvider(t, "large")
		estateTestStart(t, ctrl, "large")
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			offset := estateTestCursor(t, req)
			end := min(offset+int(req.PageSize), records)
			page := observedEvidencePage()
			page.Records = make([]resourcev2.Record, 0, end-offset)
			for i := offset; i < end; i++ {
				id := "native-pod-" + strconv.Itoa(i)
				page.Records = append(page.Records, sourceTestRecord(req.Target, id, "uid-"+id))
			}
			if end != records {
				page.NextCursor = new(strconv.Itoa(end))
			}
			return page, nil
		}
		owner := invocation.NewScope(invocation.KindWindow)
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted+r.Partial != 0 })
		require.Equal(t, 1, report.Exhausted)
		require.Equal(t, records, report.Retained)
		require.Zero(t, report.Omitted)
		exact := "native-pod-" + strconv.Itoa(records-1)
		hits := searchObserved(t, NewObservedResourceSearch(ctrl, owner), exact, ObservedResourceScope{ID: exact}).Hits
		require.Len(t, hits, 1)
		require.Equal(t, exact, hits[0].ID)
	})
}

func TestEstateInventorySlowScanPreservesEarlyPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "slow")
		estateTestStart(t, ctrl, "slow")
		const pages = int(observedSearchTTL/MaxEstateInventoryPagePace) + 2
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			i := estateTestCursor(t, req)
			var next *string
			if i+1 < pages {
				next = new(strconv.Itoa(i + 1))
			}
			return estateTestPage(req, "slow-pod-"+strconv.Itoa(i), next), nil
		}
		owner := invocation.NewScope(invocation.KindWindow)
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()), EstateInventoryOptions{Workers: 1, PageSize: 1, PagePace: MaxEstateInventoryPagePace})
		// Exercise the lifetime bound with a smaller scan than the full page
		// cap. Unchanged catalog probes still consume a paced job slot.
		inv.scanDuration = estateInventoryPacedScan(pages, MaxEstateInventoryPagePace) + estateInventoryTimeout
		defer inv.Close()
		began := time.Now()
		_, err := inv.Attach(owner.Context(t.Context()))
		require.NoError(t, err)
		time.Sleep(observedSearchTTL + MaxEstateInventoryPagePace)
		search := NewObservedResourceSearch(ctrl, owner)
		require.Len(t, searchObserved(t, search, "slow-pod-0", ObservedResourceScope{ID: "slow-pod-0"}).Hits, 1)
		completionBudget := time.Until(began.Add(inv.scanDuration + MaxEstateInventoryPagePace))
		report := estateTestReportWithin(t, inv, completionBudget, func(r EstateInventoryReport) bool { return r.Exhausted == 1 })
		require.Equal(t, 1, report.Exhausted)
		require.Zero(t, report.Partial)
		require.EqualValues(t, pages, report.Pages, "unchanged probes must not restart the cursor chain")
		require.Equal(t, pages, report.Retained)
		require.Len(t, searchObserved(t, search, "slow-pod-0", ObservedResourceScope{ID: "slow-pod-0"}).Hits, 1)
		late := "slow-pod-" + strconv.Itoa(pages-1)
		require.Len(t, searchObserved(t, search, late, ObservedResourceScope{ID: late}).Hits, 1)
	})
}

func estateTestCursor(t *testing.T, req resourcev2.EnumerateRequest) int {
	t.Helper()
	if req.Cursor == nil {
		return 0
	}
	cursor, err := strconv.Atoi(*req.Cursor)
	require.NoError(t, err)
	return cursor
}

func gateInventoryAcknowledgement(t *testing.T, ctrl *controller, owner invocation.Principal) (*atomic.Bool, <-chan struct{}, func()) {
	t.Helper()
	entered, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	t.Cleanup(resume)
	returned := new(atomic.Bool)
	var postReads atomic.Int32
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, _ invocation.Target) error {
		if p == owner && operation == inventoryAttachOperation && returned.Load() && postReads.Add(1) == 2 {
			close(entered)
			<-release
		}
		return nil
	}))
	return returned, entered, resume
}

func TestEstateInventoryReportExcludesProvisionalRows(t *testing.T) {
	ctrl, provider := estateTestProvider(t, "report")
	owner := invocation.NewScope(invocation.KindWindow)
	returned, entered, resume := gateInventoryAcknowledgement(t, ctrl, owner.Principal())
	provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		if req.Cursor == nil {
			return estateTestPage(req, "retained", new("next")), nil
		}
		returned.Store(true)
		return estateTestPage(req, "provisional", nil), nil
	}
	estateTestStart(t, ctrl, "report")
	inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
	detach, err := inv.Attach(owner.Context(t.Context()))
	require.NoError(t, err)
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("inventory never reached its provisional page")
	}
	report := inv.Report()
	require.EqualValues(t, 1, report.Pages)
	require.EqualValues(t, 1, report.Records)
	require.Equal(t, 1, report.Retained)
	require.Equal(t, 1, report.Running)
	detach()
	require.Zero(t, inv.Report().Retained, "retirement must not wait for acknowledgement")
	resume()
	estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Running == 0 })
	require.EqualValues(t, 1, inv.Report().Pages, "the retired page must never be counted")
}

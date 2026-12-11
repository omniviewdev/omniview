package resource

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
	timeout := time.NewTimer(time.Second)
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
		catalog := provider.CatalogFunc
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			out, err := catalog(ctx, req)
			typ := &out.Types[0]
			typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
			typ.QueryDimensions = []resourcev2.Dimension{{Name: "namespace"}, {Name: "name"}}
			for i := range typ.Capabilities {
				typ.Capabilities[i].Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}, {Dimension: "name", Match: resourcev2.ScopeAny}}
			}
			return out, err
		}
		owner := invocation.NewScope(invocation.TrustedUI)
		other := invocation.NewScope(invocation.TrustedUI)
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
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted+r.Denied == 4 && r.Pending+r.Running == 0 })
		require.Equal(t, 2, report.Denied)
		require.Equal(t, 2, report.Retained)
		require.EqualValues(t, 2, scopeCalls.Load())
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
		_, err := inv.Attach(invocation.NewScope(invocation.TrustedUI).Context(t.Context()))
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

func TestEstateInventoryCancelsSetupAndStopsLatePages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "setup", "page")
		estateTestStart(t, ctrl, "setup", "page")
		started := make(chan struct{})
		canceled := make(chan struct{})
		catalog := provider.CatalogFunc
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if req.Route.Connection != "setup" {
				return catalog(ctx, req)
			}
			close(started)
			<-ctx.Done()
			close(canceled)
			return resourcev2.Catalog{}, ctx.Err()
		}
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
		owner := invocation.NewScope(invocation.TrustedUI)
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
		catalog := provider.CatalogFunc
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			out, err := catalog(ctx, req)
			typ := &out.Types[0]
			typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
			typ.QueryDimensions = typ.IdentityDimensions
			wide := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
			typ.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: wide}, {Operation: resourcev2.OperationEnumerate, Scope: wide}}
			return out, err
		}
		available := atomic.Pointer[string]{}
		available.Store(new("old-namespace"))
		provider.ScopeValuesFunc = func(context.Context, resourcev2.AccessRoute, string) ([]string, error) {
			return []string{*available.Load()}, nil
		}
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return estateTestPage(req, (*req.Target.Scope[0].Values)[0]+"-row", nil), nil
		}
		owner := invocation.NewScope(invocation.TrustedUI)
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
		catalog := provider.CatalogFunc
		var blocked atomic.Int32
		provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			if req.Route.Connection == "blocked" {
				blocked.Add(1)
				<-ctx.Done()
				return resourcev2.Catalog{}, ctx.Err()
			}
			return catalog(ctx, req)
		}
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return estateTestPage(req, "healthy-row", nil), nil
		}
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err := inv.Attach(invocation.NewScope(invocation.TrustedUI).Context(t.Context()))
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
		owner := invocation.NewScope(invocation.TrustedUI)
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

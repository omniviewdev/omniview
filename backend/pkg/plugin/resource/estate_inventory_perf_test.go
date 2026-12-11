package resource

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	estatePerfPlugin     = "estate-perf"
	estatePerfType       = "native::Pod"
	estatePerfNamespace  = "fixtures"
	estatePerfPassive    = "payments-api-passive"
	estatePerfBodyMarker = "fixture-body-only-marker"
	estatePerfPageSize   = 128
	estatePerfTimeout    = 8 * time.Second
)

type estatePerfConfig struct {
	routes, rowsPerRoute, catalogTypes, payloadBytes int
}

func (c estatePerfConfig) rows() int { return c.routes * c.rowsPerRoute }

var estatePerfNames = [...]string{
	"payments-api-", "payments-worker-", "catalog-api-", "frontend-",
	"audit-store-", "metrics-collector-", "storage-controller-", "web-cache-",
}

func estatePerfName(n int) string { return estatePerfNames[n%len(estatePerfNames)] + strconv.Itoa(n) }

func estatePerfScope() resourcev2.QueryScope {
	return resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{estatePerfNamespace})}}
}

func estatePerfPolicy(pluginID string) []EstateInventoryRule {
	if pluginID != estatePerfPlugin {
		return nil
	}
	return []EstateInventoryRule{{PluginID: pluginID, ResourceType: estatePerfType, Representation: "native", Scope: estatePerfScope()}}
}

type estatePerfCounters struct {
	catalog, enumerate, get, native, connection, scope, rejected, records atomic.Uint64
	payload                                                              atomic.Uint64
}

type estatePerfCounts struct {
	catalog, enumerate, get, native, connection, scope, rejected, records uint64
	payload                                                              uint64
}

func (c *estatePerfCounters) load() estatePerfCounts {
	return estatePerfCounts{c.catalog.Load(), c.enumerate.Load(), c.get.Load(), c.native.Load(), c.connection.Load(), c.scope.Load(), c.rejected.Load(), c.records.Load(), c.payload.Load()}
}

func (c estatePerfCounts) upstream() uint64 {
	return c.catalog + c.enumerate + c.get + c.native + c.connection + c.scope
}

type estatePerfRoute struct{ next atomic.Int64 }

// Only the provider and native window event are fixtures. The controller loads
// and starts the routes, the scheduler acquires pages, and the shell search
// uses the same window realm, index, admission, and exact Get as production.
type estatePerfFixture struct {
	ctrl     *controller
	config   estatePerfConfig
	routes   map[string]*estatePerfRoute
	started  []string
	padding  string
	calls    estatePerfCounters
	owner    invocation.Principal
	pageGate func(context.Context, string) error
}

func newEstatePerfFixture(t testing.TB, cfg estatePerfConfig) *estatePerfFixture {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	f := &estatePerfFixture{ctrl: ctrl, config: cfg, routes: make(map[string]*estatePerfRoute, cfg.routes),
		padding: estatePerfBodyMarker + strings.Repeat("x", cfg.payloadBytes)}
	connections := make([]types.Connection, 0, cfg.routes+1)
	for i := range cfg.routes {
		id := fmt.Sprintf("cluster-%02d", i)
		f.routes[id] = new(estatePerfRoute)
		f.started = append(f.started, id)
		connections = append(connections, types.Connection{ID: id, Name: id})
	}
	connections = append(connections, types.Connection{ID: "stopped", Name: "Stopped"})
	catalog := canonicalTestCatalog(estatePerfPlugin, estatePerfType)
	pod := catalog.Types[0]
	pod.DisplayName = "Pod"
	pod.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
	pod.QueryDimensions = pod.IdentityDimensions
	pod.Capabilities = []resourcev2.Capability{
		{Operation: resourcev2.OperationEnumerate, Scope: estatePerfScope()},
		{Operation: resourcev2.OperationGet, Scope: estatePerfScope()},
		{Operation: resourcev2.OperationNativeQuery, Scope: estatePerfScope()},
	}
	catalog.Types = make([]resourcev2.ResourceType, cfg.catalogTypes)
	for i := range cfg.catalogTypes - 1 {
		d := pod
		d.Type = "native::Other" + strconv.Itoa(i)
		d.DisplayName = d.Type
		catalog.Types[i] = d
	}
	catalog.Types[cfg.catalogTypes-1] = pod
	provider := &mockProvider{
		CatalogFunc: func(_ context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			f.calls.catalog.Add(1)
			if f.routes[req.Route.Connection] == nil {
				return resourcev2.Catalog{}, f.reject("catalog on stopped or unknown route")
			}
			return catalog, nil
		},
		NativeConnectionsFunc: func(context.Context) ([]types.Connection, error) {
			f.calls.connection.Add(1)
			return slices.Clone(connections), nil
		},
		StartConnectionFunc: func(_ context.Context, id string) (types.ConnectionStatus, error) {
			f.calls.connection.Add(1)
			if f.routes[id] == nil {
				return types.ConnectionStatus{}, f.reject("start on stopped or unknown route")
			}
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id, Name: id}}, nil
		},
		CheckConnectionFunc: func(context.Context, string) (types.ConnectionStatus, error) {
			f.calls.connection.Add(1)
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
		},
		ScopeValuesFunc: func(context.Context, resourcev2.AccessRoute, string) ([]string, error) {
			f.calls.scope.Add(1)
			return nil, f.reject("scope probe for an exact fixed rule")
		},
		EnumerateFunc: f.enumerate,
		NativeQueryFunc: func(_ context.Context, req resourcev2.NativeQueryRequest) (resourcev2.SourcePage, error) {
			f.calls.native.Add(1)
			return observedEvidencePage(f.record(req.Target, estatePerfPassive)), nil
		},
		GetFunc: f.get,
	}
	registerMockPlugin(ctrl, estatePerfPlugin, provider)
	ctx := invocation.HostContext(t.Context())
	loaded, err := ctrl.LoadConnections(ctx, estatePerfPlugin)
	require.NoError(t, err)
	require.Len(t, loaded, cfg.routes+1)
	for _, id := range f.started {
		status, err := ctrl.StartConnection(ctx, estatePerfPlugin, id)
		require.NoError(t, err)
		require.Equal(t, types.ConnectionStatusConnected, status.Status)
	}
	return f
}

func (f *estatePerfFixture) reject(reason string) error {
	f.calls.rejected.Add(1)
	return resourcev2.NewError("INVALID_REQUEST", reason)
}

func (f *estatePerfFixture) enumerate(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	f.calls.enumerate.Add(1)
	if request, ok := invocation.FromContext(ctx); !ok || request.Principal() != f.owner {
		return resourcev2.SourcePage{}, f.reject("inventory did not use the authenticated window principal")
	}
	target := req.Target
	connection := target.Route.Connection
	route := f.routes[connection]
	if route == nil || target.Type != estatePerfType || target.Representation != "native" || len(target.Scope) != 1 ||
		target.Scope[0].Dimension != "namespace" || target.Scope[0].Match != resourcev2.ScopeOneOf ||
		target.Scope[0].Values == nil || !slices.Equal(*target.Scope[0].Values, []string{estatePerfNamespace}) {
		return resourcev2.SourcePage{}, f.reject("enumeration outside the exact inventory rule")
	}
	if req.PageSize == 0 || req.PageSize > estatePerfPageSize {
		return resourcev2.SourcePage{}, f.reject("unbounded inventory page")
	}
	start := 0
	if req.Cursor != nil {
		owner, offset, ok := strings.Cut(*req.Cursor, "/")
		n, err := strconv.Atoi(offset)
		if !ok || err != nil || owner != connection || n <= 0 || n >= f.config.rowsPerRoute {
			return resourcev2.SourcePage{}, f.reject("invalid inventory continuation")
		}
		start = n
	}
	end := min(start+int(req.PageSize), f.config.rowsPerRoute)
	if !route.next.CompareAndSwap(int64(start), int64(end)) {
		return resourcev2.SourcePage{}, f.reject("duplicate or out-of-order inventory page")
	}
	if f.pageGate != nil {
		if err := f.pageGate(ctx, connection); err != nil {
			return resourcev2.SourcePage{}, err
		}
	}
	records := make([]resourcev2.Record, end-start)
	payloadBytes := len(records) * (len(connection) + len(f.padding))
	for i := range records {
		id := estatePerfName(start + i)
		records[i] = f.record(target, id)
		payloadBytes += len(id)
	}
	page := observedEvidencePage(records...)
	if end < f.config.rowsPerRoute {
		page.NextCursor = new(connection + "/" + strconv.Itoa(end))
	}
	f.calls.records.Add(uint64(len(records)))
	f.calls.payload.Add(uint64(payloadBytes))
	return page, nil
}

func (f *estatePerfFixture) get(ctx context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
	f.calls.get.Add(1)
	if request, ok := invocation.FromContext(ctx); !ok || request.Principal() != f.owner {
		return resourcev2.Record{}, f.reject("Get did not use the authenticated window principal")
	}
	a := req.Reference.Address
	if f.routes[req.Route.Connection] == nil || a.Provider != estatePerfPlugin || a.Type != estatePerfType ||
		req.Representation != "native" || len(a.Scope) != 1 || a.Scope[0].Dimension != "namespace" || a.Scope[0].Value != estatePerfNamespace ||
		req.Reference.Incarnation == nil || *req.Reference.Incarnation != req.Route.Connection+"/"+a.ID {
		return resourcev2.Record{}, f.reject("Get did not carry the exact selected identity")
	}
	target := resourcev2.ReadTarget{Route: req.Route, Provider: a.Provider, Authority: a.Authority, Type: a.Type, Representation: req.Representation}
	return f.record(target, a.ID), nil
}

func (f *estatePerfFixture) record(target resourcev2.ReadTarget, id string) resourcev2.Record {
	record := sourceTestRecord(target, id, target.Route.Connection+"/"+id)
	record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: estatePerfNamespace}}
	// Build a distinct backing string per row. Shared payload buffers would mask accidental body retention.
	record.Body.Map["payload"] = resourcev2.Value{Kind: "string", String: target.Route.Connection + id + f.padding}
	return record
}

type estatePerfWindow struct {
	application.Window
	closing func(*application.WindowEvent)
}

func (*estatePerfWindow) ID() uint { return 1 }

func (w *estatePerfWindow) OnWindowEvent(_ events.WindowEventType, fn func(*application.WindowEvent)) func() {
	w.closing = fn
	return func() {}
}

func (f *estatePerfFixture) window(t testing.TB, seed bool) (*ObservedResourceSearch, context.Context, func()) {
	t.Helper()
	window := new(estatePerfWindow)
	realm := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(f.ctrl.RetireSourceOwner))
	ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	_, scope, err := realm.AdmitCaller(ctx)
	require.NoError(t, err)
	f.owner = scope.Principal()
	if seed {
		for _, connection := range f.started {
			target, err := f.ctrl.ResolveTarget(realm.Context(ctx), estatePerfPlugin, ResolveTargetRequest{
				Route: resourcev2.AccessRoute{Connection: connection}, Type: estatePerfType, Representation: "native", Scope: estatePerfScope(),
			})
			require.NoError(t, err)
			_, err = f.ctrl.NativeQuery(realm.Context(ctx), estatePerfPlugin, HostNativeQueryRequest{
				TargetID: target.TargetID, Request: resourcev2.NativeQueryRequest{Target: target.Target, Language: "fixture", Query: resourcev2.Value{Kind: "null"}},
			})
			require.NoError(t, err)
		}
	}
	return NewObservedResourceSearch(f.ctrl, realm), realm.Context(ctx), func() { window.closing(nil) }
}

func (f *estatePerfFixture) attach(t testing.TB, ctx context.Context, policy EstateInventoryPolicy) (*EstateInventory, func()) {
	t.Helper()
	s := f.ctrl.ConfigureEstateInventory(policy)
	detach, err := s.Attach(ctx)
	require.NoError(t, err)
	return s, func() { detach(); s.Close() }
}

func estatePerfWait(t testing.TB, ctx context.Context, s *EstateInventory, routes int) EstateInventoryReport {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, estatePerfTimeout)
	defer cancel()
	return estatePerfUntil(t, ctx, s, func(report EstateInventoryReport) bool {
		return report.Pending+report.Running == 0 && report.Exhausted+report.Partial+report.Denied == routes
	})
}

func estatePerfUntil(t testing.TB, ctx context.Context, s *EstateInventory, ready func(EstateInventoryReport) bool) EstateInventoryReport {
	t.Helper()
	for {
		changed := s.Changed()
		report := s.Report()
		if ready(report) {
			return report
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatalf("estate inventory did not reach expected state: %+v (%v)", report, ctx.Err())
		}
	}
}

func estatePerfQuery(t testing.TB, ctx context.Context, s *ObservedResourceSearch, name string, scope ObservedResourceScope, limit int) ObservedResourceSearchResult {
	t.Helper()
	result, err := s.SearchObservedResources(ctx, name, limit, scope)
	require.NoError(t, err)
	return result
}

func estatePerfExact(t testing.TB, ctx context.Context, s *ObservedResourceSearch, id, connection string, limit int) []ObservedResourceHit {
	t.Helper()
	scope := ObservedResourceScope{PluginID: estatePerfPlugin, ConnectionID: connection, ResourceKey: estatePerfType, ID: id}
	return estatePerfQuery(t, ctx, s, id, scope, limit).Hits
}

func TestHostEstateInventoryOffKeepsSearchPassive(t *testing.T) {
	f := newEstatePerfFixture(t, estatePerfConfig{2, 250, 32, 96})
	s, ctx, retire := f.window(t, true)
	defer retire()
	before := f.calls.load()
	_, off := f.attach(t, ctx, nil)
	defer off()
	require.Empty(t, estatePerfExact(t, ctx, s, estatePerfName(0), "", 5))
	require.Len(t, estatePerfExact(t, ctx, s, estatePerfPassive, "", 5), f.config.routes)
	off()
	require.Equal(t, before, f.calls.load(), "control and queries must not call the provider")
}

func TestHostEstateInventoryExhaustionPreservesPassiveEvidence(t *testing.T) {
	const routes, rowsPerRoute = 4, 250
	f := newEstatePerfFixture(t, estatePerfConfig{routes, rowsPerRoute, 128, 32 << 10})
	s, ctx, retire := f.window(t, true)
	defer retire()
	tail := estatePerfName(rowsPerRoute - 1)

	before := f.calls.load()
	inventory, stop := f.attach(t, ctx, estatePerfPolicy)
	defer stop()
	report := estatePerfWait(t, ctx, inventory, routes)
	require.Equal(t, routes, report.Exhausted, "best-effort cursors must reach their tail")
	require.Zero(t, report.Partial)
	require.EqualValues(t, routes*rowsPerRoute, report.Retained)
	after := f.calls.load()
	require.EqualValues(t, routes*rowsPerRoute, after.records-before.records)
	require.EqualValues(t, 2*routes, after.enumerate-before.enumerate, "no retries or extra cursor traversal")
	require.Zero(t, after.rejected)
	hits := estatePerfExact(t, ctx, s, tail, "", 5)
	require.Len(t, hits, routes, "equal names on distinct routes must remain distinct")
	foundRoutes := make([]string, len(hits))
	for i, hit := range hits {
		foundRoutes[i] = hit.ConnectionID
	}
	require.ElementsMatch(t, f.started, foundRoutes)
	for _, connection := range f.started {
		hit := estatePerfExact(t, ctx, s, tail, connection, 1)
		require.Len(t, hit, 1)
		require.Equal(t, tail, hit[0].ID)
		require.Equal(t, connection, hit[0].ConnectionID)
	}
	require.Empty(t, estatePerfQuery(t, ctx, s, estatePerfBodyMarker, ObservedResourceScope{}, 5).Hits)
	require.Len(t, estatePerfExact(t, ctx, s, estatePerfPassive, "", 5), routes, "cursor exhaustion does not assert absence")
	require.Equal(t, after, f.calls.load(), "settled searches are local")
	connection := f.started[len(f.started)-1]
	selected := estatePerfExact(t, ctx, s, tail, connection, 1)[0]
	resolved, err := s.ResolveObservedResource(ctx, selected.Handle)
	require.NoError(t, err)
	require.Equal(t, connection, resolved.Route.Connection)
	require.NotNil(t, resolved.Reference.Incarnation)
	require.Equal(t, connection+"/"+tail, *resolved.Reference.Incarnation)
	require.Equal(t, after.get+1, f.calls.load().get)
	require.Equal(t, after.enumerate, f.calls.load().enumerate)
	stop()
	require.Empty(t, estatePerfExact(t, ctx, s, tail, "", 5))
	require.Len(t, estatePerfExact(t, ctx, s, estatePerfPassive, "", 5), routes)
}

func TestHostEstateInventoryQuotaDoesNotClaimAbsence(t *testing.T) {
	synctest.Test(t, testEstatePerfQuota)
}

func testEstatePerfQuota(t *testing.T) {
	f := newEstatePerfFixture(t, estatePerfConfig{4, 2_500, 16, 96})
	s, ctx, retire := f.window(t, false)
	defer retire()
	before := f.calls.load()
	inventory, stop := f.attach(t, ctx, estatePerfPolicy)
	defer stop()
	report := estatePerfWait(t, ctx, inventory, f.config.routes)
	require.Positive(t, report.Partial)
	require.Greater(t, report.Retained, maxObservedInventoryActorRows/2)
	require.LessOrEqual(t, report.Retained, maxObservedInventoryActorRows)
	require.Zero(t, report.Retries, "quota must not restart cursor chains")
	calls := f.calls.load()
	require.Zero(t, calls.rejected)
	require.GreaterOrEqual(t, calls.records, uint64(report.Retained))
	require.LessOrEqual(t, calls.records-uint64(report.Retained), uint64(8*estatePerfPageSize),
		"quota must stop unproductive pages, allowing bounded in-flight overshoot")
	require.LessOrEqual(t, calls.catalog-before.catalog, calls.enumerate+uint64(2*f.config.routes),
		"acquisition must not perform catalog reads per record")
	unscanned := 0
	for _, route := range f.started {
		scope := ObservedResourceScope{ConnectionID: route}
		require.Len(t, estatePerfQuery(t, ctx, s, "payments", scope, 1).Hits, 1, "one connection must not monopolize retention")
		next := int(f.routes[route].next.Load())
		require.Positive(t, next, "each started route must make progress before quota stops continuations")
		if next < f.config.rowsPerRoute {
			unscanned++
			scope.ID = estatePerfName(next)
			miss := estatePerfQuery(t, ctx, s, scope.ID, scope, 1)
			require.Empty(t, miss.Hits)
			require.True(t, miss.Limited, "a known unscanned identity must not look authoritatively absent")
		}
	}
	require.Positive(t, unscanned, "exhausted capacity must leave unread pages")
	require.Equal(t, calls, f.calls.load(), "searching an omitted name cannot expand background work")

	// Let the provider accept a new cursor chain at the next scheduled scan.
	// The virtual clock drives pacing and refresh without a wall-time sleep.
	for _, route := range f.routes {
		route.next.Store(0)
	}
	time.Sleep(estateInventoryRefresh + time.Second)
	refreshed := estatePerfWait(t, ctx, inventory, f.config.routes)
	after := f.calls.load()
	require.Zero(t, after.rejected)
	require.Zero(t, refreshed.Retries, "refresh must not retry unretained work")
	require.LessOrEqual(t, after.records-calls.records, uint64(report.Retained+8*estatePerfPageSize),
		"refresh may replay retained rows, not scan the unread estate")
	for _, route := range f.started {
		require.Len(t, estatePerfExact(t, ctx, s, estatePerfName(0), route, 1), 1, "refresh must preserve cold discovery")
	}
}

func TestHostEstateInventoryPageDoesNotBlockQueriesOrExactGet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newEstatePerfFixture(t, estatePerfConfig{4, 250, 64, 256})
		s, ctx, retire := f.window(t, true)
		defer retire()
		entered := make(chan string, f.config.routes)
		var inProvider atomic.Int32
		f.pageGate = func(ctx context.Context, route string) error {
			inProvider.Add(1)
			defer inProvider.Add(-1)
			entered <- route
			<-ctx.Done()
			return ctx.Err()
		}
		inventory, stop := f.attach(t, ctx, estatePerfPolicy)
		defer stop()
		var connection string
		select {
		case connection = <-entered:
		case <-time.After(estatePerfTimeout):
			t.Fatal("scheduler never reached a provider page")
		}
		synctest.Wait()
		blocked := f.calls.load()
		require.Positive(t, blocked.enumerate)
		require.Zero(t, blocked.records, "provider page must still be blocked")

		const concurrent = 4
		type searchReply struct {
			result ObservedResourceSearchResult
			err    error
		}
		replies := make(chan searchReply, concurrent)
		for range concurrent {
			go func() {
				result, err := s.SearchObservedResources(ctx, estatePerfPassive, 5, ObservedResourceScope{})
				replies <- searchReply{result, err}
			}()
		}
		synctest.Wait()
		require.Len(t, replies, concurrent, "search waited for a blocked background page")
		var hit ObservedResourceHit
		for range concurrent {
			reply := <-replies
			require.NoError(t, reply.err)
			require.Len(t, reply.result.Hits, f.config.routes)
			for _, candidate := range reply.result.Hits {
				if candidate.ConnectionID == connection {
					hit = candidate
				}
			}
		}
		require.NotEmpty(t, hit.Handle)
		require.Equal(t, blocked, f.calls.load(), "concurrent queries made upstream calls")
		type getReply struct {
			result ObservedResourceResolution
			err    error
		}
		resolved := make(chan getReply, 1)
		go func() {
			result, err := s.ResolveObservedResource(ctx, hit.Handle)
			resolved <- getReply{result, err}
		}()
		synctest.Wait()
		require.Len(t, resolved, 1, "foreground Get waited for a blocked background page")
		got := <-resolved
		require.NoError(t, got.err)
		require.Equal(t, hit.ConnectionID, got.result.Route.Connection)
		require.NotNil(t, got.result.Reference.Incarnation)
		require.Equal(t, hit.ConnectionID+"/"+estatePerfPassive, *got.result.Reference.Incarnation)
		require.EqualValues(t, blocked.get+1, f.calls.load().get)
		require.Equal(t, blocked.enumerate, f.calls.load().enumerate)

		retire()
		synctest.Wait()
		require.Zero(t, inProvider.Load(), "retiring the window must finish canceled provider calls")
		state := inventory.Report()
		require.Zero(t, state.Windows+state.Running+state.Pending)
		store := &f.ctrl.searchObservations
		store.mu.Lock()
		actors, rows := len(store.actors), store.rows
		store.mu.Unlock()
		require.Zero(t, actors)
		require.Zero(t, rows)
	})
}

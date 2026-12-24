package resource

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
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
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	estatePerfPlugin     = "estate-perf"
	estatePerfType       = "native::Pod"
	estatePerfNamespace  = "fixtures"
	estatePerfPassive    = "payments-api-passive"
	estatePerfTail       = "quasar-relay-final"
	estatePerfFirst      = "beacon-sentinel-ready"
	estatePerfBodyMarker = "fixture-body-only-marker"
	estatePerfPageSize   = 128
	estatePerfTimeout    = 45 * time.Second
)

type estatePerfConfig struct {
	routes, rowsPerRoute, catalogTypes, payloadBytes int
}

func (c estatePerfConfig) rows() int { return c.routes * c.rowsPerRoute }

func (c estatePerfConfig) pages() int {
	return c.routes * ((c.rowsPerRoute + estatePerfPageSize - 1) / estatePerfPageSize)
}

func (f *estatePerfFixture) name(n int) string {
	switch n {
	case 0:
		return estatePerfFirst
	case f.config.rowsPerRoute - 1:
		return f.tail
	default:
		return estatePerfName(n)
	}
}

func estatePerfName(n int) string {
	names := [...]string{
		"payments-api-", "payments-worker-", "catalog-api-", "frontend-",
		"audit-store-", "metrics-collector-", "storage-controller-", "web-cache-",
	}
	return names[n%len(names)] + strconv.Itoa(n)
}

func estatePerfScope() resourcev2.QueryScope {
	return resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{estatePerfNamespace})}}
}

func estatePerfPolicy(pluginID string) []EstateInventoryRule {
	if pluginID != estatePerfPlugin {
		return nil
	}
	return []EstateInventoryRule{{PluginID: pluginID, ResourceType: estatePerfType, Representation: "native", Scope: estatePerfScope()}}
}

type estatePerfReadCounters struct {
	catalog, enumerate, scope, records, payload, connection atomic.Uint64
}

type estatePerfCounters struct {
	foreground, scheduled estatePerfReadCounters
	get, native, rejected atomic.Uint64
}

type estatePerfScheduledKey struct{}

func attachEstatePerfInventory(ctx context.Context, inventory *EstateInventory) (func(), error) {
	// Only the scheduler's window-lifetime context carries the marker. Search
	// and exact Get still use the original context for the same principal.
	return inventory.Attach(context.WithValue(ctx, estatePerfScheduledKey{}, true))
}

func (c *estatePerfCounters) reads(ctx context.Context) *estatePerfReadCounters {
	if ctx.Value(estatePerfScheduledKey{}) != nil {
		return &c.scheduled
	}
	return &c.foreground
}

func (c *estatePerfCounters) checkConnection(ctx context.Context, _ string) (types.ConnectionStatus, error) {
	// The connection health timer does not run through request admission.
	if _, admitted := invocation.FromContext(ctx); admitted {
		c.foreground.connection.Add(1)
	} else {
		c.scheduled.connection.Add(1)
	}
	return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
}

type estatePerfCounts struct {
	catalog, enumerate, get, native, connection, scope, rejected, records, payload uint64
}

func (c *estatePerfCounters) loadForeground() estatePerfCounts {
	return estatePerfCounts{
		catalog: c.foreground.catalog.Load(), enumerate: c.foreground.enumerate.Load(), scope: c.foreground.scope.Load(),
		records: c.foreground.records.Load(), payload: c.foreground.payload.Load(),
		get: c.get.Load(), native: c.native.Load(), connection: c.foreground.connection.Load(), rejected: c.rejected.Load(),
	}
}

func (c *estatePerfCounters) load() estatePerfCounts {
	counts := c.loadForeground()
	counts.catalog += c.scheduled.catalog.Load()
	counts.enumerate += c.scheduled.enumerate.Load()
	counts.scope += c.scheduled.scope.Load()
	counts.records += c.scheduled.records.Load()
	counts.payload += c.scheduled.payload.Load()
	counts.connection += c.scheduled.connection.Load()
	return counts
}

func (c estatePerfCounts) upstream() uint64 {
	return c.catalog + c.enumerate + c.get + c.native + c.connection + c.scope
}

func estatePerfRequireLocalTraffic(t testing.TB, before, after estatePerfCounts, gets uint64) {
	t.Helper()
	// Exact Get admits against a catalog, then validates the returned reference
	// against a fresh catalog. Search must fetch neither.
	before.catalog += 2 * gets
	before.get += gets
	require.Equal(t, before, after, "only exact Get may contact the provider")
}

type estatePerfRoute struct {
	next      atomic.Int64
	authority atomic.Pointer[string]
}

// Only the provider and native window event are fixtures. The controller loads
// and starts the routes, the scheduler acquires pages, and the shell search
// uses the same window realm, index, admission, and exact Get as production.
type estatePerfFixture struct {
	ctrl       *controller
	config     estatePerfConfig
	routes     map[string]*estatePerfRoute
	started    []string
	padding    string
	tail       string
	calls      estatePerfCounters
	realm      invocation.AuthenticatedWindows
	owners     map[invocation.Principal]string // Empty route means all explicitly started routes.
	windows    uint
	diskPath   string
	disk       *namesearch.DiskStore
	cacheBytes int64
	pageGate   func(context.Context, string) error
}

func newEstatePerfFixture(t testing.TB, cfg estatePerfConfig) *estatePerfFixture {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	f := &estatePerfFixture{
		ctrl:    ctrl,
		config:  cfg,
		routes:  make(map[string]*estatePerfRoute, cfg.routes),
		padding: estatePerfBodyMarker + strings.Repeat("x", cfg.payloadBytes),
		tail:    estatePerfTail,
		realm:   invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(ctrl.RetireSourceOwner)),
		owners:  make(map[invocation.Principal]string),
	}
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
		CatalogFunc: func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			f.calls.reads(ctx).catalog.Add(1)
			if f.routes[req.Route.Connection] == nil {
				return resourcev2.Catalog{}, f.reject("catalog on stopped or unknown route")
			}
			return catalog, nil
		},
		NativeConnectionsFunc: func(context.Context) ([]types.Connection, error) {
			f.calls.foreground.connection.Add(1)
			return slices.Clone(connections), nil
		},
		StartConnectionFunc: func(_ context.Context, id string) (types.ConnectionStatus, error) {
			f.calls.foreground.connection.Add(1)
			if f.routes[id] == nil {
				return types.ConnectionStatus{}, f.reject("start on stopped or unknown route")
			}
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id, Name: id}}, nil
		},
		CheckConnectionFunc: f.calls.checkConnection,
		ScopeValuesFunc: func(ctx context.Context, _ resourcev2.AccessRoute, _ string) ([]string, error) {
			f.calls.reads(ctx).scope.Add(1)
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
		status, startErr := ctrl.StartConnection(ctx, estatePerfPlugin, id)
		require.NoError(t, startErr)
		require.Equal(t, types.ConnectionStatusConnected, status.Status)
	}
	return f
}

func (f *estatePerfFixture) reject(reason string) error {
	f.calls.rejected.Add(1)
	return resourcev2.NewError("INVALID_REQUEST", reason)
}

func (f *estatePerfFixture) windowAllows(ctx context.Context, route string) bool {
	request, ok := invocation.FromContext(ctx)
	if !ok {
		return false
	}
	allowed, ok := f.owners[request.Principal()]
	return ok && (allowed == "" || allowed == route)
}

func (f *estatePerfFixture) enumerate(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
	calls := f.calls.reads(ctx)
	calls.enumerate.Add(1)
	connection := req.Target.Route.Connection
	if !f.windowAllows(ctx, connection) {
		return resourcev2.SourcePage{}, f.reject("enumeration did not use the authenticated window and granted route")
	}
	target := req.Target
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
	// A nil cursor can begin a new scan after a previous chain exhausted.
	if !route.next.CompareAndSwap(int64(start), int64(end)) &&
		(start != 0 || !route.next.CompareAndSwap(int64(f.config.rowsPerRoute), int64(end))) {
		return resourcev2.SourcePage{}, f.reject("duplicate or out-of-order inventory page")
	}
	if start == 0 {
		route.authority.CompareAndSwap(nil, new(target.Authority))
	}
	if f.pageGate != nil {
		if err := f.pageGate(ctx, connection); err != nil {
			return resourcev2.SourcePage{}, err
		}
	}
	records := make([]resourcev2.Record, end-start)
	payloadBytes := len(records) * (len(connection) + len(f.padding))
	for i := range records {
		id := f.name(start + i)
		records[i] = f.record(target, id)
		payloadBytes += len(id)
	}
	page := observedEvidencePage(records...)
	if end < f.config.rowsPerRoute {
		page.NextCursor = new(connection + "/" + strconv.Itoa(end))
	}
	calls.records.Add(uint64(len(records)))
	calls.payload.Add(uint64(payloadBytes))
	return page, nil
}

func (f *estatePerfFixture) get(ctx context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
	f.calls.get.Add(1)
	if !f.windowAllows(ctx, req.Route.Connection) {
		return resourcev2.Record{}, f.reject("Get did not use the authenticated window and granted route")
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
	id      uint
	closing func(*application.WindowEvent)

	mu   sync.Mutex
	told []application.CustomEvent
}

func (w *estatePerfWindow) DispatchWailsEvent(event *application.CustomEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.told = append(w.told, *event)
}

func (w *estatePerfWindow) ID() uint { return w.id }

func (w *estatePerfWindow) OnWindowEvent(_ events.WindowEventType, fn func(*application.WindowEvent)) func() {
	w.closing = fn
	return func() {}
}

func (f *estatePerfFixture) openWindow(t testing.TB) (context.Context, invocation.Principal, func()) {
	t.Helper()
	f.windows++
	window := &estatePerfWindow{id: f.windows}
	ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	_, scope, err := f.realm.AdmitCaller(ctx)
	require.NoError(t, err)
	return f.realm.Context(ctx), scope.Principal(), func() { window.closing(nil) }
}

func (f *estatePerfFixture) window(t testing.TB, seed bool) (*ObservedResourceSearch, context.Context, func()) {
	t.Helper()
	ctx, principal, retire := f.openWindow(t)
	f.owners[principal] = ""
	if seed {
		for _, connection := range f.started {
			target, err := f.ctrl.ResolveTarget(ctx, estatePerfPlugin, ResolveTargetRequest{
				Route: resourcev2.AccessRoute{Connection: connection}, Type: estatePerfType, Representation: "native", Scope: estatePerfScope(),
			})
			require.NoError(t, err)
			_, err = f.ctrl.NativeQuery(ctx, estatePerfPlugin, HostNativeQueryRequest{
				TargetID: target.TargetID, Request: resourcev2.NativeQueryRequest{Target: target.Target, Language: "fixture", Query: resourcev2.Value{Kind: "null"}},
			})
			require.NoError(t, err)
		}
	}
	return NewObservedResourceSearch(f.ctrl, f.realm), ctx, retire
}

func (f *estatePerfFixture) openDisk(t testing.TB, options EstateSearchOptions) {
	t.Helper()
	f.diskPath = filepath.Join(t.TempDir(), "estate.db")
	file, err := os.OpenFile(f.diskPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	require.NoError(t, err)
	require.NoError(t, f.ctrl.ConfigureEstateSearch(file, options))
	t.Cleanup(func() { require.NoError(t, f.ctrl.CloseEstateSearch()) })
	st := &f.ctrl.searchObservations
	st.mu.Lock()
	f.disk = st.inventory
	st.mu.Unlock()
	f.cacheBytes = options.MaxCacheBytes
}

func (f *estatePerfFixture) clearDiskCache() {
	if f.cacheBytes == 0 {
		return
	}
	f.disk.SetRowCacheBytes(0)
	f.disk.SetRowCacheBytes(f.cacheBytes)
}

func (f *estatePerfFixture) diskBytes(t testing.TB) int64 {
	t.Helper()
	if f.diskPath == "" {
		return 0
	}
	info, err := os.Stat(f.diskPath)
	require.NoError(t, err)
	return info.Size()
}

func (f *estatePerfFixture) attach(ctx context.Context, t testing.TB, policy EstateInventoryPolicy) (*EstateInventory, func()) {
	t.Helper()
	s := f.ctrl.ConfigureEstateInventory(policy)
	detach, err := attachEstatePerfInventory(ctx, s)
	require.NoError(t, err)
	return s, func() { detach(); s.Close() }
}

func estatePerfWait(ctx context.Context, t testing.TB, s *EstateInventory, routes int) EstateInventoryReport {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, estatePerfTimeout)
	defer cancel()
	return estatePerfUntil(ctx, t, s, func(report EstateInventoryReport) bool {
		return report.Pending+report.Running == 0 && report.Exhausted+report.Partial+report.Denied == routes
	})
}

func estatePerfUntil(ctx context.Context, t testing.TB, s *EstateInventory, ready func(EstateInventoryReport) bool) EstateInventoryReport {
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

func estatePerfQuery(ctx context.Context, t testing.TB, s *ObservedResourceSearch, name string, scope ObservedResourceScope, limit int) ObservedResourceSearchResult {
	t.Helper()
	result, err := s.SearchObservedResources(ctx, name, limit, scope)
	require.NoError(t, err)
	return result
}

func estatePerfComplete(t testing.TB, f *estatePerfFixture, report EstateInventoryReport, before estatePerfCounts) {
	t.Helper()
	if report.Exhausted != f.config.routes || report.Retained != f.config.rows() ||
		report.Partial+report.Denied != 0 || report.Omitted+report.Saturations+report.Limited+report.Retries != 0 {
		t.Fatalf("incomplete estate (%d rows, %d routes): %+v; disk file %d bytes; provider %+v",
			f.config.rows(), f.config.routes, report, f.diskBytes(t), f.calls.load())
	}
	pages := uint64(f.config.pages())
	calls := f.calls.load()
	require.Equal(t, pages, report.Pages)
	require.Equal(t, pages, calls.enumerate-before.enumerate)
	require.EqualValues(t, f.config.rows(), calls.records-before.records)
	require.Equal(t, before.rejected, calls.rejected)
}

func estatePerfExact(ctx context.Context, t testing.TB, s *ObservedResourceSearch, id, connection string, limit int) []ObservedResourceHit {
	t.Helper()
	scope := ObservedResourceScope{PluginID: estatePerfPlugin, ConnectionID: connection, ResourceKey: estatePerfType, ID: id}
	return estatePerfQuery(ctx, t, s, id, scope, limit).Hits
}

func TestHostEstateInventoryOffKeepsSearchPassive(t *testing.T) {
	f := newEstatePerfFixture(t, estatePerfConfig{2, 250, 32, 96})
	s, ctx, retire := f.window(t, true)
	defer retire()
	before := f.calls.load()
	require.Empty(t, estatePerfExact(ctx, t, s, estatePerfFirst, "", 5))
	require.Len(t, estatePerfExact(ctx, t, s, estatePerfPassive, "", 5), f.config.routes)
	require.Equal(t, before, f.calls.load(), "control and queries must not call the provider")
}

func TestHostEstateInventoryExhaustionPreservesPassiveEvidence(t *testing.T) {
	synctest.Test(t, testEstatePerfExhaustion)
}

func testEstatePerfExhaustion(t *testing.T) {
	const routes, rowsPerRoute = 4, 250
	f := newEstatePerfFixture(t, estatePerfConfig{routes, rowsPerRoute, 128, 96})
	f.openDisk(t, estateBenchDefault().search)
	s, ctx, retire := f.window(t, true)
	defer retire()
	tail := f.tail

	before := f.calls.load()
	inventory, stop := f.attach(ctx, t, estatePerfPolicy)
	defer stop()
	report := estatePerfWait(ctx, t, inventory, routes)
	estatePerfComplete(t, f, report, before)
	after := f.calls.loadForeground()
	hits := estatePerfExact(ctx, t, s, tail, "", 5)
	require.Len(t, hits, routes, "equal names on distinct routes must remain distinct")
	foundRoutes := make([]string, len(hits))
	for i, hit := range hits {
		foundRoutes[i] = hit.ConnectionID
	}
	require.ElementsMatch(t, f.started, foundRoutes)
	for _, connection := range f.started {
		hit := estatePerfExact(ctx, t, s, tail, connection, 1)
		require.Len(t, hit, 1)
		require.Equal(t, tail, hit[0].ID)
		require.Equal(t, connection, hit[0].ConnectionID)
	}
	require.Empty(t, estatePerfQuery(ctx, t, s, estatePerfBodyMarker, ObservedResourceScope{}, 5).Hits)
	require.Len(t, estatePerfExact(ctx, t, s, estatePerfPassive, "", 5), routes, "cursor exhaustion does not assert absence")
	estatePerfRequireLocalTraffic(t, after, f.calls.loadForeground(), 0)
	connection := f.started[len(f.started)-1]
	selected := estatePerfExact(ctx, t, s, tail, connection, 1)[0]
	resolved, err := s.ResolveObservedResource(ctx, selected.Handle)
	require.NoError(t, err)
	require.Equal(t, connection, resolved.Route.Connection)
	require.NotNil(t, resolved.Reference.Incarnation)
	require.Equal(t, connection+"/"+tail, *resolved.Reference.Incarnation)
	estatePerfRequireLocalTraffic(t, after, f.calls.loadForeground(), 1)

	beforeRefresh := f.calls.load()
	time.Sleep(estateInventoryRefresh)
	refreshed := estateTestReport(t, inventory, func(r EstateInventoryReport) bool {
		return r.Refreshes == routes && r.Exhausted == routes && r.Pending+r.Running == 0
	})
	refreshed.Pages -= report.Pages
	estatePerfComplete(t, f, refreshed, beforeRefresh)
	require.Len(t, estatePerfExact(ctx, t, s, tail, "", 5), routes)
	estatePerfRequireLocalTraffic(t, after, f.calls.loadForeground(), 1)
	stop()
	require.Empty(t, estatePerfExact(ctx, t, s, tail, "", 5))
	require.Len(t, estatePerfExact(ctx, t, s, estatePerfPassive, "", 5), routes)
}

func TestHostEstateInventoryColdLongNameTies(t *testing.T) {
	f := newEstatePerfFixture(t, estatePerfConfig{2, 129, 32, 96})
	f.openDisk(t, estateBenchTight().search)
	// Long, high-variety names stress the overlapping posting keys of one
	// identity without changing the comparable 100k corpus.
	const alphabet = "abcdefghijklmnopqrstuvwxyz"
	var name [253]byte
	random := rand.New(rand.NewPCG(103, 127))
	for i := range name {
		name[i] = alphabet[random.IntN(len(alphabet))]
	}
	f.tail = string(name[:])
	s, ctx, retire := f.window(t, false)
	defer retire()
	before := f.calls.load()
	inventory, stop := f.attach(ctx, t, estatePerfPolicy)
	defer stop()
	estatePerfComplete(t, f, estatePerfWait(ctx, t, inventory, f.config.routes), before)
	calls := f.calls.load()

	mid := len(name) / 2
	name[mid] = alphabet[(name[mid]-'a'+1)%byte(len(alphabet))]
	for _, probe := range []struct {
		query string
		tier  namesearch.Tier
	}{
		{f.tail, namesearch.Exact},
		{f.tail[:mid], namesearch.NamePrefix},
		{f.tail[mid : mid+12], namesearch.Substring},
		{string(name[:]), namesearch.Typo},
	} {
		hits := estatePerfCheckOracle(ctx, t, f, s, probe.query, ObservedResourceScope{})
		require.Len(t, hits, f.config.routes)
		for _, hit := range hits {
			require.Equal(t, f.tail, hit.ID)
			require.Equal(t, string(probe.tier), hit.Tier)
		}
	}
	require.Equal(t, calls, f.calls.load())
}

func TestHostEstateInventoryColdCoverage(t *testing.T) {
	config := estatePerfConfig{routes: 2, rowsPerRoute: estatePerfPageSize + 1, catalogTypes: 1}
	for _, profile := range [...]estateBenchProfile{estateBenchDefault(), estateBenchTight()} {
		t.Run(profile.name, func(t *testing.T) {
			f := newEstatePerfFixture(t, config)
			f.openDisk(t, profile.search)
			checkEstatePerfColdCoverage(t, f)
		})
	}
}

const estateWideRoute = "wide"

type estateCatalogTrial struct {
	ctx     context.Context
	search  *ObservedResourceSearch
	probes  []ObservedResourceScope
	calls   *estatePerfCounters
	settled time.Duration
}

func newEstateCatalogTrial(t testing.TB, width int) estateCatalogTrial {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	useInventoryTestDisk(t, ctrl)
	catalog := canonicalTestCatalog(estateTestPlugin, estateTestKind)
	prototype := catalog.Types[0]
	prototype.DefaultRepresentation = "native"
	catalog.Types = make([]resourcev2.ResourceType, width)
	names := make(map[string]string, width)
	probes := make([]ObservedResourceScope, width)
	for i := range catalog.Types {
		d := prototype
		d.Type = fmt.Sprintf("native::Wide%03d", i)
		d.DisplayName = d.Type
		catalog.Types[i] = d
		name := fmt.Sprintf("estate-wide-%03d", i)
		names[d.Type] = name
		probes[i] = ObservedResourceScope{PluginID: estateTestPlugin, ConnectionID: estateWideRoute, ResourceKey: d.Type, ID: name}
	}
	connection := types.Connection{ID: estateWideRoute, Name: estateWideRoute}
	calls := new(estatePerfCounters)
	registerMockPlugin(ctrl, estateTestPlugin, &mockProvider{
		NativeConnectionsFunc: func(context.Context) ([]types.Connection, error) {
			calls.foreground.connection.Add(1)
			return []types.Connection{connection}, nil
		},
		StartConnectionFunc: func(context.Context, string) (types.ConnectionStatus, error) {
			calls.foreground.connection.Add(1)
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &connection}, nil
		},
		CheckConnectionFunc: calls.checkConnection,
		CatalogFunc: func(ctx context.Context, _ resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			calls.reads(ctx).catalog.Add(1)
			return catalog, nil
		},
		EnumerateFunc: func(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			calls.reads(ctx).enumerate.Add(1)
			name := names[req.Target.Type]
			if req.Target.Route.Connection != estateWideRoute || name == "" || req.Target.Representation != "native" ||
				req.PageSize == 0 || req.PageSize > estatePerfPageSize || req.Cursor != nil {
				calls.rejected.Add(1)
				return resourcev2.SourcePage{}, resourcev2.NewError("INVALID_REQUEST", "unexpected catalog scan")
			}
			return estateTestPage(req, name, nil), nil
		},
		GetFunc: func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
			calls.get.Add(1)
			return resourcev2.Record{}, resourcev2.NewError("INVALID_REQUEST", "a search must not fetch objects")
		},
	})
	start := invocation.HostContext(t.Context())
	_, err := ctrl.LoadConnections(start, estateTestPlugin)
	require.NoError(t, err)
	_, err = ctrl.StartConnection(start, estateTestPlugin, estateWideRoute)
	require.NoError(t, err)
	principal := invocation.NewScope(invocation.KindWindow)
	ctx := principal.Context(t.Context())
	search := NewObservedResourceSearch(ctrl, principal)
	started := time.Now()
	inventory := ctrl.ConfigureEstateInventory(func(string) []EstateInventoryRule { return nil })
	t.Cleanup(inventory.Close)
	detach, err := attachEstatePerfInventory(ctx, inventory)
	require.NoError(t, err)
	t.Cleanup(detach)
	report := estatePerfWait(ctx, t, inventory, width)
	settled := time.Since(started)
	require.Equal(t, width, report.Retained)
	require.Equal(t, width, report.Exhausted)
	require.Zero(t, report.Omitted)
	after := calls.load()
	require.Zero(t, after.rejected)
	require.EqualValues(t, width, after.enumerate)
	return estateCatalogTrial{ctx: ctx, search: search, probes: probes, calls: calls, settled: settled}
}

func TestHostEstateInventoryColdCoverageAcrossCatalogTypes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		trial := newEstateCatalogTrial(t, 96)
		before := trial.calls.loadForeground()
		scheduled := trial.calls.scheduled.catalog.Load()
		time.Sleep(estateInventoryCatalogInterval)
		synctest.Wait()
		require.Greater(t, trial.calls.scheduled.catalog.Load(), scheduled, "a periodic catalog check must run during the trial")
		for _, scope := range trial.probes {
			hits := estatePerfQuery(trial.ctx, t, trial.search, scope.ID, scope, 1).Hits
			require.Len(t, hits, 1, "unsearchable catalog type %s", scope.ResourceKey)
			require.Equal(t, scope.ID, hits[0].ID)
		}
		estatePerfRequireLocalTraffic(t, before, trial.calls.loadForeground(), 0)
	})
}

// BenchmarkHostEstateInventoryCatalogWidth compares settled route-wide searches
// and reports the separately paced cold scan with no per-type policy.
func BenchmarkHostEstateInventoryCatalogWidth(b *testing.B) {
	for _, width := range []int{16, 96} {
		b.Run(strconv.Itoa(width), func(b *testing.B) {
			trial := newEstateCatalogTrial(b, width)
			before := trial.calls.loadForeground()
			pages := trial.calls.load().enumerate
			scope := ObservedResourceScope{PluginID: estateTestPlugin, ConnectionID: estateWideRoute}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				probe := trial.probes[i%width]
				found, err := trial.search.SearchObservedResources(trial.ctx, probe.ID, 1, scope)
				if err != nil || len(found.Hits) != 1 || found.Hits[0].ResourceKey != probe.ResourceKey || found.Hits[0].ID != probe.ID {
					b.Fatalf("catalog-width search did not find the exact object of %s: %v", probe.ResourceKey, err)
				}
				i++
			}
			estatePerfRequireLocalTraffic(b, before, trial.calls.loadForeground(), 0)
			b.ReportMetric(float64(trial.settled)/float64(time.Millisecond), "cold-scan-ms")
			b.ReportMetric(float64(pages), "inventory-pages")
		})
	}
}

func checkEstatePerfColdCoverage(t testing.TB, f *estatePerfFixture) {
	t.Helper()
	s, ctx, retire := f.window(t, false)
	defer retire()
	before := f.calls.load()
	inventory, stop := f.attach(ctx, t, estatePerfPolicy)
	defer stop()
	report := estatePerfWait(ctx, t, inventory, f.config.routes)
	estatePerfComplete(t, f, report, before)

	calls := f.calls.loadForeground()
	connection := f.started[len(f.started)-1]
	scoped := ObservedResourceScope{PluginID: estatePerfPlugin, ConnectionID: connection, ResourceKey: estatePerfType}
	warm := estatePerfExact(ctx, t, s, estatePerfTail, connection, 1)
	require.Len(t, warm, 1)
	for _, probe := range []struct {
		query string
		tier  namesearch.Tier
	}{
		{estatePerfTail, namesearch.Exact},
		{"quasar-rel", namesearch.NamePrefix},
		{"relay final", namesearch.TokenPhrase},
		{"asar", namesearch.Substring},
		{estateBenchRareTail, namesearch.Typo},
	} {
		f.clearDiskCache()
		hits := estatePerfCheckOracle(ctx, t, f, s, probe.query, scoped)
		require.Len(t, hits, 1, probe.query)
		require.Equal(t, estatePerfTail, hits[0].ID)
		require.Equal(t, string(probe.tier), hits[0].Tier)
	}
	f.clearDiskCache()
	require.Len(t, estatePerfCheckOracle(ctx, t, f, s, estatePerfTail, ObservedResourceScope{}), f.config.routes)
	f.clearDiskCache()
	require.Len(t, estatePerfCheckOracle(ctx, t, f, s, "payments", ObservedResourceScope{}), estateBenchLimit)
	require.Empty(t, estatePerfQuery(ctx, t, s, estatePerfBodyMarker, ObservedResourceScope{}, 5).Hits)
	estatePerfRequireLocalTraffic(t, calls, f.calls.loadForeground(), 0)

	f.clearDiskCache()
	got, err := s.ResolveObservedResource(ctx, warm[0].Handle)
	require.NoError(t, err)
	require.Equal(t, estatePerfTail, got.Reference.Address.ID)
	require.Equal(t, connection, got.Route.Connection)
	require.NotNil(t, got.Reference.Incarnation)
	require.Equal(t, connection+"/"+estatePerfTail, *got.Reference.Incarnation)
	estatePerfRequireLocalTraffic(t, calls, f.calls.loadForeground(), 1)
}

type estatePerfJudgment struct{ id, tier string }

// Feed each offered identity, not the retained index, to the exhaustive
// ranker. Keep only top-K; the oracle never builds its own resident index.
func estatePerfCheckOracle(ctx context.Context, t testing.TB, f *estatePerfFixture, s *ObservedResourceSearch, query string, scope ObservedResourceScope) []ObservedResourceHit {
	t.Helper()
	q := namesearch.Query{Text: query, Limit: estateBenchLimit + 1, Profile: namesearch.HostContextProfile, ExactPlugin: scope.PluginID,
		Filter: namesearch.Context{Connection: scope.ConnectionID, Kind: scope.ResourceKey}}
	want := namesearch.Select(q, func(yield func(namesearch.Document) bool) {
		partition := []resourcev2.ScopeEntry{{Dimension: "namespace", Value: estatePerfNamespace}}
		for _, connection := range f.started {
			if scope.ConnectionID != "" && scope.ConnectionID != connection {
				continue
			}
			authority := f.routes[connection].authority.Load()
			require.NotNil(t, authority)
			ref := resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
				Provider: estatePerfPlugin, Authority: *authority, Type: estatePerfType, Scope: partition,
			}}
			for i := range f.config.rowsPerRoute {
				name := f.name(i)
				ref.Address.ID = name
				key, err := sourceReferenceKey(ref)
				if err != nil {
					t.Fatal(err)
				}
				incarnation := connection + "/" + name
				stable := observedSearchOrderKey(observedSearchAddress{estatePerfPlugin, connection, key}, &incarnation)
				if !yield(namesearch.Document{ID: incarnation, StableKey: stable, Name: name,
					Plugin: estatePerfPlugin, Connection: connection, Kind: estatePerfType, Namespace: estatePerfNamespace,
					Aliases: namesearch.Context{Kind: "Pod"}}) {
					return
				}
			}
		}
	})
	result := estatePerfQuery(ctx, t, s, query, scope, estateBenchLimit)
	require.Equal(t, want.NameWordCount, result.NameWordCount, query)
	require.False(t, result.Incomplete, query)
	require.False(t, result.CoverageLimited, query)
	require.Equal(t, len(want.Hits) > estateBenchLimit, result.Limited, query)
	wantHits := want.Hits[:min(estateBenchLimit, len(want.Hits))]
	expected := make([]estatePerfJudgment, len(wantHits))
	for i, hit := range wantHits {
		expected[i] = estatePerfJudgment{hit.ID, string(hit.Tier)}
	}
	actual := make([]estatePerfJudgment, len(result.Hits))
	for i, hit := range result.Hits {
		actual[i] = estatePerfJudgment{hit.ConnectionID + "/" + hit.ID, hit.Tier}
	}
	require.Equal(t, expected, actual, query)
	return result.Hits
}

func TestHostEstateInventoryColdAuthorizedWindows(t *testing.T) {
	synctest.Test(t, testEstatePerfColdAuthorizedWindows)
}

func testEstatePerfColdAuthorizedWindows(t *testing.T) {
	f := newEstatePerfFixture(t, estatePerfConfig{2, 250, 32, 96})
	f.openDisk(t, estateBenchDefault().search)
	ctxA, ownerA, retireA := f.openWindow(t)
	defer retireA()
	ctxB, ownerB, retireB := f.openWindow(t)
	defer retireB()
	ctxPeer, ownerPeer, retirePeer := f.openWindow(t)
	defer retirePeer()
	routeA, routeB := f.started[0], f.started[1]
	f.owners[ownerA], f.owners[ownerB] = routeA, routeB
	f.owners[ownerPeer] = routeA
	var revoked atomic.Bool
	// Let the native start callbacks finish before installing a test policy.
	synctest.Wait()
	f.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(owner invocation.Principal, operation string, target invocation.Target) error {
		if target.Connection != "" && (operation == inventoryAttachOperation || operation == "resource.Enumerate") &&
			(target.Connection != f.owners[owner] || owner == ownerA && revoked.Load()) {
			return errors.New("route not granted to window")
		}
		return nil
	}))
	search := NewObservedResourceSearch(f.ctrl, f.realm)
	inventory, stop := f.attach(ctxA, t, estatePerfPolicy)
	defer stop()
	detachB, err := attachEstatePerfInventory(ctxB, inventory)
	require.NoError(t, err)
	defer detachB()
	report := estatePerfWait(ctxA, t, inventory, f.config.routes*2)
	require.Equal(t, 2, report.Exhausted)
	require.Equal(t, 2, report.Denied)
	require.Equal(t, f.config.rows(), report.Retained)
	f.clearDiskCache()
	calls := f.calls.load()
	require.Zero(t, calls.rejected)
	a := estatePerfExact(ctxA, t, search, estatePerfTail, "", 5)
	b := estatePerfExact(ctxB, t, search, estatePerfTail, "", 5)
	require.Len(t, a, 1)
	require.Len(t, b, 1)
	require.Equal(t, routeA, a[0].ConnectionID)
	require.Equal(t, routeB, b[0].ConnectionID)
	_, err = search.ResolveObservedResource(ctxB, a[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	_, err = search.ResolveObservedResource(ctxA, b[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	// Equal authority still cannot borrow another window's coverage or handle.
	require.Empty(t, estatePerfExact(ctxPeer, t, search, estatePerfTail, routeA, 5))
	_, err = search.ResolveObservedResource(ctxPeer, a[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	forged := invocation.WithNativeWindowID(ctxA, 2)
	_, err = search.SearchObservedResources(forged, estatePerfTail, 5, ObservedResourceScope{})
	require.Error(t, err)
	require.Equal(t, calls, f.calls.load(), "search and foreign handles must not call the provider")

	revoked.Store(true)
	f.clearDiskCache()
	_, err = search.ResolveObservedResource(ctxA, a[0].Handle)
	require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(err))
	require.Empty(t, estatePerfExact(ctxA, t, search, estatePerfTail, "", 5))
	require.Equal(t, calls, f.calls.load())
	require.Len(t, estatePerfExact(ctxB, t, search, estatePerfTail, "", 5), 1)
	resolved, err := search.ResolveObservedResource(ctxB, b[0].Handle)
	require.NoError(t, err)
	require.Equal(t, routeB, resolved.Route.Connection)
	require.Equal(t, estatePerfTail, resolved.Reference.Address.ID)
	require.Equal(t, calls.get+1, f.calls.load().get)
	require.Equal(t, calls.enumerate, f.calls.load().enumerate)
}

func TestHostEstateInventoryQuotaDoesNotClaimAbsence(t *testing.T) {
	synctest.Test(t, testEstatePerfQuota)
}

func testEstatePerfQuota(t *testing.T) {
	f := newEstatePerfFixture(t, estatePerfConfig{4, 6_250, 16, 96})
	f.openDisk(t, EstateSearchOptions{MaxDiskBytes: MinEstateDiskBytes})
	s, ctx, retire := f.window(t, false)
	defer retire()
	before := f.calls.load()
	inventory, stop := f.attach(ctx, t, estatePerfPolicy)
	defer stop()
	report := estatePerfWait(ctx, t, inventory, f.config.routes)
	require.Positive(t, report.Partial)
	require.Positive(t, report.Saturations, "the disk quota must reject a publication")
	require.Positive(t, report.Omitted)
	require.Positive(t, report.Retained, "a failed page must not erase committed pages")
	require.Less(t, report.Retained, f.config.rows())
	require.LessOrEqual(t, f.diskBytes(t), int64(MinEstateDiskBytes))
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
		require.Len(t, estatePerfQuery(ctx, t, s, "payments", scope, 1).Hits, 1, "one connection must not monopolize retention")
		next := int(f.routes[route].next.Load())
		require.Positive(t, next, "each started route must make progress before quota stops continuations")
		if next < f.config.rowsPerRoute {
			unscanned++
			scope.ID = f.name(next)
			miss := estatePerfQuery(ctx, t, s, scope.ID, scope, 1)
			require.Empty(t, miss.Hits)
			require.True(t, miss.Limited, "a known unscanned identity must not look authoritatively absent")
			require.True(t, miss.CoverageLimited)
		}
	}
	require.Positive(t, unscanned, "exhausted capacity must leave unread pages")
	require.LessOrEqual(t, report.Exhausted, f.config.routes-unscanned)
	require.Equal(t, calls, f.calls.load(), "searching an omitted name cannot expand background work")

	// Let the provider accept a new cursor chain at the next scheduled scan.
	// The virtual clock drives pacing and refresh without a wall-time sleep.
	for _, route := range f.routes {
		route.next.Store(0)
	}
	time.Sleep(estateInventoryRefresh + time.Second)
	refreshed := estatePerfWait(ctx, t, inventory, f.config.routes)
	after := f.calls.load()
	require.Zero(t, after.rejected)
	require.Zero(t, refreshed.Retries, "refresh must not retry unretained work")
	require.LessOrEqual(t, after.records-calls.records, uint64(report.Retained+8*estatePerfPageSize),
		"refresh may replay retained rows, not scan the unread estate")
	for _, route := range f.started {
		require.Len(t, estatePerfExact(ctx, t, s, estatePerfFirst, route, 1), 1, "refresh must preserve cold discovery")
	}
}

func TestHostEstateInventoryPageDoesNotBlockQueriesOrExactGet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newEstatePerfFixture(t, estatePerfConfig{1, 250, 64, 256})
		f.openDisk(t, estateBenchDefault().search)
		s, ctx, retire := f.window(t, false)
		defer retire()
		entered := make(chan string, f.config.routes)
		var inProvider atomic.Int32
		var pages atomic.Int32
		f.pageGate = func(ctx context.Context, route string) error {
			if pages.Add(1) == 1 {
				return nil
			}
			inProvider.Add(1)
			defer inProvider.Add(-1)
			entered <- route
			<-ctx.Done()
			return ctx.Err()
		}
		inventory, stop := f.attach(ctx, t, estatePerfPolicy)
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
		require.EqualValues(t, estatePerfPageSize, blocked.records, "exact Get must rely on the committed first page")
		f.clearDiskCache()

		const concurrent = 4
		type searchReply struct {
			result ObservedResourceSearchResult
			err    error
		}
		replies := make(chan searchReply, concurrent)
		for range concurrent {
			go func() {
				result, err := s.SearchObservedResources(ctx, estatePerfFirst, 5, ObservedResourceScope{ID: estatePerfFirst})
				replies <- searchReply{result, err}
			}()
		}
		synctest.Wait()
		require.Len(t, replies, concurrent, "search waited for a blocked background page")
		var hit ObservedResourceHit
		for range concurrent {
			reply := <-replies
			require.NoError(t, reply.err)
			require.Len(t, reply.result.Hits, 1)
			hit = reply.result.Hits[0]
			require.Equal(t, connection, hit.ConnectionID)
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
		require.Equal(t, hit.ConnectionID+"/"+estatePerfFirst, *got.result.Reference.Incarnation)
		require.Equal(t, blocked.get+1, f.calls.load().get)
		require.Equal(t, blocked.enumerate, f.calls.load().enumerate)

		retire()
		synctest.Wait()
		require.Zero(t, inProvider.Load(), "retiring the window must finish canceled provider calls")
		state := inventory.Report()
		require.Zero(t, state.Windows+state.Running+state.Pending+state.Retained)
	})
}

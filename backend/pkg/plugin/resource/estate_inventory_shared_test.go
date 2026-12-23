package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The provider can attest that two windows have the same connection grant.
// An ordinary in-process provider can see the caller and makes no such promise.
type estateGrantedProvider struct {
	*mockProvider
	grants map[invocation.Principal]string
	onCall func(invocation.Request)
}

func (p *estateGrantedProvider) InventoryGrantDigest(ctx context.Context, _ resourcev2.AccessRoute) ([sha256.Size]byte, bool) {
	request, ok := invocation.FromContext(ctx)
	if p.onCall != nil {
		p.onCall(request)
	}
	return sha256.Sum256([]byte(p.grants[request.Principal()])), ok
}

// estateSharedProvider counts what the provider is asked in a pass, whichever window asks.
type estateSharedProvider struct {
	catalogs, scopeValues, enumerations atomic.Int32
	mu                                  sync.Mutex
	pages                               map[string]int
	planning                            <-chan struct{}
	hold                                func(ctx context.Context, namespace string, page int) error
}

func (p *estateSharedProvider) enumerated(namespace string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pages[namespace]
}

// holdReads makes every read of a page wait for hold, which can fail it.
func (p *estateSharedProvider) holdReads(hold func(ctx context.Context, namespace string, page int) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hold = hold
}

// estateSharedFixture has one kind that is partitioned by namespace; each namespace holds pagesPerNamespace pages, and the page n of a namespace holds the row "<namespace>-row-<n>".
func estateSharedFixture(t *testing.T, namespaces []string, pagesPerNamespace int) (*controller, *EstateInventory, *estateSharedProvider) {
	t.Helper()
	return estateSharedFixtureBounded(t, namespaces, pagesPerNamespace, nil)
}

// estateSharedFixtureBounded installs the boundary before the connection starts, as the goroutines that start it read it.
func estateSharedFixtureBounded(t *testing.T, namespaces []string, pagesPerNamespace int, boundary *invocation.Boundary) (*controller, *EstateInventory, *estateSharedProvider) {
	t.Helper()
	ctrl, provider := estateTestProvider(t, "route")
	registerMockPlugin(ctrl, estateTestPlugin, &estateGrantedProvider{mockProvider: provider})
	if boundary != nil {
		ctrl.boundary = boundary
	}
	seen := new(estateSharedProvider)
	seen.pages = make(map[string]int)
	catalog := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		seen.catalogs.Add(1)
		seen.mu.Lock()
		planning := seen.planning
		seen.mu.Unlock()
		if planning != nil {
			<-planning
		}
		out, err := catalog(ctx, req)
		typ := &out.Types[0]
		typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
		typ.QueryDimensions = typ.IdentityDimensions
		wide := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
		typ.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: wide}, {Operation: resourcev2.OperationEnumerate, Scope: wide}}
		return out, err
	})
	provider.ScopeValuesFunc = func(context.Context, resourcev2.AccessRoute, string) ([]string, error) {
		seen.scopeValues.Add(1)
		return slices.Clone(namespaces), nil
	}
	provider.EnumerateFunc = func(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		seen.enumerations.Add(1)
		namespace := (*req.Target.Scope[0].Values)[0]
		page := 0
		if req.Cursor != nil {
			page, _ = strconv.Atoi(*req.Cursor)
		}
		seen.mu.Lock()
		seen.pages[namespace]++
		hold := seen.hold
		seen.mu.Unlock()
		if hold != nil {
			if err := hold(ctx, namespace, page); err != nil {
				return resourcev2.SourcePage{}, err
			}
		}
		var next *string
		if page+1 < pagesPerNamespace {
			next = new(strconv.Itoa(page + 1))
		}
		return estateTestPage(req, fmt.Sprintf("%s-row-%d", namespace, page), next), nil
	}
	estateTestStart(t, ctrl, "route")
	rule := estateTestRule()
	rule.PartitionDimension = "namespace"
	inv := ctrl.ConfigureEstateInventory(estateTestPolicy(rule))
	t.Cleanup(inv.Close)
	return ctrl, inv, seen
}

// estateReachBoundary lets each window enumerate only the namespaces it was given.
func estateReachBoundary(reach map[invocation.Principal][]string) *invocation.Boundary {
	return invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, target invocation.Target) error {
		if operation != "resource.Enumerate" {
			return nil
		}
		var scope resourcev2.QueryScope
		if json.Unmarshal([]byte(target.Scope["query-scope"]), &scope) != nil {
			return errors.New("scope unreadable")
		}
		for _, constraint := range scope {
			if constraint.Dimension == "namespace" && constraint.Match == resourcev2.ScopeOneOf && constraint.Values != nil &&
				len(*constraint.Values) == 1 && slices.Contains(reach[p], (*constraint.Values)[0]) {
				return nil
			}
		}
		return errors.New("namespace outside this window's reach")
	}))
}

func estateSharedWindow(t *testing.T, inv *EstateInventory) (*invocation.Scope, func()) {
	t.Helper()
	window := invocation.NewScope(invocation.KindWindow)
	leave, err := inv.Attach(window.Context(t.Context()))
	require.NoError(t, err)
	return window, leave
}

func estateSharedFinds(t *testing.T, ctrl *controller, window *invocation.Scope, row string) bool {
	t.Helper()
	return len(searchObserved(t, NewObservedResourceSearch(ctrl, window), row, ObservedResourceScope{}).Hits) == 1
}

// estateSharedWindows attaches count windows before any of them has planned, so that all of them wait for the reads of one pass. A window that attaches while the pass is under way does not take what
// was read before it came.
func estateSharedWindows(t *testing.T, inv *EstateInventory, seen *estateSharedProvider, count int) []*invocation.Scope {
	t.Helper()
	planning := make(chan struct{})
	seen.mu.Lock()
	seen.planning = planning
	seen.mu.Unlock()
	windows := make([]*invocation.Scope, count)
	for i := range windows {
		windows[i], _ = estateSharedWindow(t, inv)
	}
	synctest.Wait()
	close(planning)
	return windows
}

// What one pass asks of the provider must not depend on how many windows wait for it. Before the windows shared the pass, each of them read it again: with one, two and three windows the pass
// made 12, 24 and 36 reads of a page, 14, 27 and 40 reads of the catalog, and 1, 2 and 3 discoveries of the namespaces.
func TestEstateInventoryPassCostDoesNotGrowWithWindows(t *testing.T) {
	namespaces := []string{"a", "b", "c", "d", "e", "f"}
	type cost struct{ catalogs, scopeValues, enumerations int32 }
	var measured [4]cost
	for windows := 1; windows <= 3; windows++ {
		t.Run(fmt.Sprintf("%d windows", windows), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, inv, seen := estateSharedFixture(t, namespaces, 2)
				planning := make(chan struct{})
				seen.mu.Lock()
				seen.planning = planning
				seen.mu.Unlock()
				scopes := make([]*invocation.Scope, windows)
				for i := range scopes {
					scopes[i], _ = estateSharedWindow(t, inv)
				}
				synctest.Wait() // All windows are waiting on the same initial discovery.
				close(planning)
				estateTestReport(t, inv, func(r EstateInventoryReport) bool {
					return r.Exhausted == windows*len(namespaces) && r.Pending+r.Running == 0
				})
				measured[windows] = cost{seen.catalogs.Load(), seen.scopeValues.Load(), seen.enumerations.Load()}
				t.Logf("%d windows: catalog %d, scope values %d, enumerate %d", windows, measured[windows].catalogs, measured[windows].scopeValues, measured[windows].enumerations)
				for _, scope := range scopes {
					for _, row := range []string{"a-row-0", "c-row-1", "f-row-1"} {
						require.True(t, estateSharedFinds(t, ctrl, scope, row), row)
					}
				}
			})
		})
	}
	require.EqualValues(t, 12, measured[1].enumerations, "six namespaces of two pages")
	require.EqualValues(t, 1, measured[1].scopeValues)
	require.Equal(t, measured[1], measured[2])
	require.Equal(t, measured[1], measured[3])
}

func TestEstateInventoryProviderGrants(t *testing.T) {
	for _, first := range []string{"narrow", "wide"} {
		for _, proof := range []string{"different grants", "equal catalogs", "no attestation"} {
			t.Run(first+" first/"+proof, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) { testEstateInventoryProviderGrants(t, first, proof) })
			})
		}
	}
}

func testEstateInventoryProviderGrants(t *testing.T, first, proof string) {
	t.Helper()
	ctrl, provider := estateTestProvider(t, "route")
	wide, narrow := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	grants := map[invocation.Principal]string{narrow.Principal(): "narrow", wide.Principal(): "wide"}
	if proof != "no attestation" {
		registerMockPlugin(ctrl, estateTestPlugin, &estateGrantedProvider{mockProvider: provider, grants: grants})
	}
	grant := func(ctx context.Context) string {
		caller, _ := invocation.FromContext(ctx)
		return grants[caller.Principal()]
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		if grant(ctx) == first {
			once.Do(func() { close(entered); <-release })
		}
		catalog, err := estateTestMixedCatalog(ctx, req)
		if grant(ctx) == "narrow" || proof == "equal catalogs" {
			catalog.Types = catalog.Types[:1]
		}
		return catalog, err
	})
	provider.ScopeValuesFunc = func(ctx context.Context, _ resourcev2.AccessRoute, _ string) ([]string, error) {
		if grant(ctx) == "narrow" {
			return []string{"shared"}, nil
		}
		return []string{"shared", "private"}, nil
	}
	provider.EnumerateFunc = estateTestByNamespace(func(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		if req.Target.Type == estateTestFixedKind {
			return estateTestPage(req, "extra-kind", nil), nil
		}
		return estateTestPage(req, grant(ctx)+"-"+(*req.Target.Scope[0].Values)[0], nil), nil
	})
	estateTestStart(t, ctrl, "route")
	inv := ctrl.ConfigureEstateInventory(nil)
	defer inv.Close()
	a, b := narrow, wide
	if first == "wide" {
		a, b = b, a
	}
	_, err := inv.Attach(a.Context(t.Context()))
	require.NoError(t, err)
	<-entered
	_, err = inv.Attach(b.Context(t.Context()))
	require.NoError(t, err)
	synctest.Wait()
	close(release)
	estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pending+r.Running == 0 })
	require.True(t, estateSharedFinds(t, ctrl, narrow, "narrow-shared"))
	require.False(t, estateSharedFinds(t, ctrl, narrow, "narrow-private"))
	require.False(t, estateSharedFinds(t, ctrl, wide, "narrow-shared"))
	require.Equal(t, proof != "equal catalogs", estateSharedFinds(t, ctrl, wide, "extra-kind"))
	require.False(t, estateSharedFinds(t, ctrl, narrow, "extra-kind"))
	for _, id := range []string{"wide-shared", "wide-private"} {
		require.True(t, estateSharedFinds(t, ctrl, wide, id), id)
		require.False(t, estateSharedFinds(t, ctrl, narrow, id), id)
	}
}

func TestEstateInventorySharedPageCannotUndoLaterDelete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		registerMockPlugin(ctrl, estateTestPlugin, &estateGrantedProvider{mockProvider: provider})
		allowTestDelete(t, ctrl)
		var deleted atomic.Bool
		var old resourcev2.Record
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if deleted.Load() {
				return estateTestPage(req, "replacement", nil), nil
			}
			page := estateTestPage(req, "deleted-row", nil)
			old = page.Records[0]
			return page, nil
		}
		provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
			deleted.Store(true)
			return old, nil
		}
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		first, _ := estateSharedWindow(t, inv)
		synctest.Wait() // The first page is queued ahead of the next planner.
		second, _ := estateSharedWindow(t, inv)
		synctest.Wait()
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == 1 && r.Running == 0 })
		_, err := ctrl.Mutate(second.Context(t.Context()), estateTestPlugin, resourcev2.MutationRequest{
			Route: resourcev2.AccessRoute{Connection: "route"}, Reference: old.Reference, Operation: "delete", Input: resourcev2.Value{Kind: "null"},
		})
		require.NoError(t, err)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 2 && r.Running+r.Pending == 0 })
		require.True(t, estateSharedFinds(t, ctrl, first, "deleted-row"))
		require.False(t, estateSharedFinds(t, ctrl, second, "deleted-row"))
		require.True(t, estateSharedFinds(t, ctrl, second, "replacement"))
	})
}

func TestEstateInventoryDeniedProbeEndsPass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		denied := invocation.NewScope(invocation.KindWindow)
		var refuse atomic.Bool
		boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, op string, _ invocation.Target) error {
			if p == denied.Principal() && op == "resource.Catalog" && refuse.Load() {
				return errors.New("catalog access withdrawn")
			}
			return nil
		}))
		_, inv, seen := estateSharedFixtureBounded(t, []string{"team"}, 5, boundary)
		seen.holdReads(func(_ context.Context, _ string, page int) error {
			refuse.Store(true)
			if page < 3 {
				time.Sleep(6 * time.Second)
			}
			return nil
		})
		_, err := inv.Attach(denied.Context(t.Context()))
		require.NoError(t, err)
		synctest.Wait()
		estateSharedWindow(t, inv)
		estateTestReportWithin(t, inv, 25*time.Second, func(r EstateInventoryReport) bool {
			return r.Denied == 1 && r.Exhausted == 1 && r.Pending+r.Running == 0
		})
		seen.holdReads(nil)
		reads := seen.enumerations.Load()
		estateSharedWindow(t, inv)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 2 && r.Pending+r.Running == 0 })
		require.Equal(t, reads+5, seen.enumerations.Load(), "the denied cursor cannot keep an old pass alive")
	})
}

func TestEstateInventoryRotatingWindowsSeeCreate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		registerMockPlugin(ctrl, estateTestPlugin, &estateGrantedProvider{mockProvider: provider})
		catalog := canonicalTestCatalog(estateTestPlugin, estateTestKind)
		catalog.Types = make([]resourcev2.ResourceType, estateInventoryScopesPerRoute+1)
		for i := range catalog.Types {
			kind := fmt.Sprintf("rotating::Kind%03d", i)
			catalog.Types[i] = catalogInventoryType(kind, nil, nil, nil, nil)
			if i > 1 && i < estateInventoryScopesPerRoute {
				catalog.Types[i].Capabilities = catalog.Types[i].Capabilities[:1]
			}
		}
		provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return catalog, nil })
		var created atomic.Bool
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if created.Load() && req.Target.Type == catalog.Types[0].Type {
				return estateTestPage(req, "created-after-tour", nil), nil
			}
			return observedEvidencePage(), nil
		}
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		first, _ := estateSharedWindow(t, inv)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Pages == 1 })
		second, _ := estateSharedWindow(t, inv)
		time.Sleep(time.Second)
		require.EqualValues(t, 6, inv.Report().Pages, "a continuation cannot start the other window's next tour")
		created.Store(true)
		time.Sleep(estateInventoryRefresh + time.Second)
		for _, window := range []*invocation.Scope{first, second} {
			require.True(t, estateSharedFinds(t, ctrl, window, "created-after-tour"))
		}
	})
}

// A window whose reach is narrower is handed only the pages of what it may read, and its rows are only those: what the wider window read of the rest is not its to see.
func TestEstateInventoryNarrowerReachReceivesOnlyItsRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		namespaces := []string{"a", "b", "c", "d"}
		wide, narrow := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
		ctrl, inv, seen := estateSharedFixtureBounded(t, namespaces, 1, estateReachBoundary(map[invocation.Principal][]string{
			wide.Principal(): namespaces, narrow.Principal(): {"a", "b"},
		}))
		_, err := inv.Attach(wide.Context(t.Context()))
		require.NoError(t, err)
		_, err = inv.Attach(narrow.Context(t.Context()))
		require.NoError(t, err)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool {
			return r.Exhausted+r.Denied == 8 && r.Pending+r.Running == 0
		})
		require.Equal(t, 6, report.Exhausted)
		require.Equal(t, 2, report.Denied)
		for _, namespace := range namespaces {
			require.Equal(t, 1, seen.enumerated(namespace), namespace)
			require.True(t, estateSharedFinds(t, ctrl, wide, namespace+"-row-0"), namespace)
			require.Equal(t, slices.Contains([]string{"a", "b"}, namespace), estateSharedFinds(t, ctrl, narrow, namespace+"-row-0"), namespace)
		}
	})
}

// The window that reads a page for the pass does not decide who is given it: each window is asked again when the page reaches it. A window that lost its access while it was reading is given
// nothing, and the window that waited for the read is given the page.
func TestEstateInventoryHandOffAdmitsEachWindowAndNotTheOneThatStartedThePass(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		starter := invocation.NewScope(invocation.KindWindow)
		var revoked atomic.Bool
		ctrl, inv, seen := estateSharedFixtureBounded(t, []string{"a", "b", "c", "d"}, 1, invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, _ invocation.Target) error {
			if revoked.Load() && p == starter.Principal() && (operation == "resource.Enumerate" || operation == inventoryAttachOperation) {
				return errors.New("access revoked")
			}
			return nil
		})))
		entered, release := make(chan struct{}), make(chan struct{})
		var enteredOnce sync.Once
		seen.holdReads(func(ctx context.Context, namespace string, _ int) error {
			if namespace != "a" {
				return nil
			}
			enteredOnce.Do(func() { close(entered) })
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		_, err := inv.Attach(starter.Context(t.Context()))
		require.NoError(t, err)
		<-entered
		waiting, _ := estateSharedWindow(t, inv)
		synctest.Wait()
		revoked.Store(true)
		close(release)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool {
			return r.Exhausted == 4 && r.Denied == 4 && r.Pending+r.Running == 0
		})
		require.Equal(t, 4, report.Retained)
		require.EqualValues(t, 4, seen.enumerations.Load(), "the page the starter read is handed over, not read again")
		for _, row := range []string{"a-row-0", "b-row-0", "c-row-0", "d-row-0"} {
			require.True(t, estateSharedFinds(t, ctrl, waiting, row), row)
			require.False(t, estateSharedFinds(t, ctrl, starter, row), row)
		}
	})
}

// Pages completed before there was a second window were never kept. The read
// in flight at attach and all subsequent pages can still be handed off.
func TestEstateInventoryWindowJoiningMidPassSharesRemainingPages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, inv, seen := estateSharedFixture(t, []string{"a", "b", "c", "d"}, 2)
		entered, release := make(chan struct{}), make(chan struct{})
		var enteredOnce sync.Once
		seen.holdReads(func(ctx context.Context, namespace string, page int) error {
			if namespace != "c" || page != 1 {
				return nil
			}
			enteredOnce.Do(func() { close(entered) })
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		first, _ := estateSharedWindow(t, inv)
		<-entered
		finishedAlone := seen.enumerations.Load() - 1
		require.Positive(t, finishedAlone)
		second, _ := estateSharedWindow(t, inv)
		synctest.Wait()
		close(release)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 8 && r.Pending+r.Running == 0 })
		require.Equal(t, 8+finishedAlone, seen.enumerations.Load(), "only pages finished alone need a second read")
		for _, window := range []*invocation.Scope{first, second} {
			for _, row := range []string{"a-row-0", "b-row-1", "c-row-1", "d-row-1"} {
				require.True(t, estateSharedFinds(t, ctrl, window, row), row)
			}
		}
	})
}

// Leaving does not cut short a route read, but a single remaining window
// cannot keep answers for a future peer.
func TestEstateInventoryLeavingWindowDoesNotCancelAReadAnotherWaitsFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, inv, seen := estateSharedFixture(t, []string{"a", "b", "c", "d"}, 1)
		entered, release := make(chan struct{}), make(chan struct{})
		var enteredOnce sync.Once
		var canceled atomic.Bool
		seen.holdReads(func(ctx context.Context, namespace string, _ int) error {
			if namespace != "b" {
				return nil
			}
			enteredOnce.Do(func() { close(entered) })
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				canceled.Store(true)
				return ctx.Err()
			}
		})
		_, leave := estateSharedWindow(t, inv)
		<-entered
		staying, _ := estateSharedWindow(t, inv)
		synctest.Wait()
		leave()
		synctest.Wait()
		require.False(t, canceled.Load(), "the window that started the read left, and the other waits for it")
		close(release)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 4 && r.Pending+r.Running == 0 })
		require.EqualValues(t, 6, seen.enumerations.Load(), "both windows finished their first two reads alone")
		require.True(t, estateSharedFinds(t, ctrl, staying, "b-row-0"))
	})
}

func TestEstateInventoryLastWindowLeavingCancelsTheRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, inv, seen := estateSharedFixture(t, []string{"a", "b"}, 1)
		entered := make(chan struct{})
		var enteredOnce sync.Once
		var canceled atomic.Bool
		seen.holdReads(func(ctx context.Context, namespace string, _ int) error {
			if namespace != "b" {
				return nil
			}
			enteredOnce.Do(func() { close(entered) })
			<-ctx.Done()
			canceled.Store(true)
			return ctx.Err()
		})
		_, leaveFirst := estateSharedWindow(t, inv)
		<-entered
		_, leaveSecond := estateSharedWindow(t, inv)
		synctest.Wait()
		leaveFirst()
		synctest.Wait()
		require.False(t, canceled.Load(), "a window is still attached")
		leaveSecond()
		synctest.Wait()
		require.True(t, canceled.Load(), "nobody is left to wait for the read")
		report := inv.Report()
		require.Zero(t, report.Windows)
		require.Zero(t, report.Running)
	})
}

// A failure of the read that the windows share is taken by each of them as its own: each reports the scope as partial, and the provider was asked once. A window that retries asks again, and the
// windows that come to the page after it are given the answer of the retry.
func TestEstateInventoryFailureReachesEachWindowAsItsOwnState(t *testing.T) {
	t.Run("final", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			_, inv, seen := estateSharedFixture(t, []string{"a", "b", "c"}, 1)
			seen.holdReads(func(_ context.Context, namespace string, _ int) error {
				if namespace == "b" {
					return resourcev2.NewError("NOT_FOUND", "the kind is not served")
				}
				return nil
			})
			estateSharedWindows(t, inv, seen, 3)
			report := estateTestReport(t, inv, func(r EstateInventoryReport) bool {
				return r.Exhausted+r.Partial == 9 && r.Pending+r.Running == 0
			})
			require.Equal(t, 6, report.Exhausted)
			require.Equal(t, 3, report.Partial)
			require.EqualValues(t, 3, seen.enumerations.Load())
			require.Equal(t, 1, seen.enumerated("b"))
		})
	})
	t.Run("retried", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctrl, inv, seen := estateSharedFixture(t, []string{"a", "b", "c"}, 1)
			var attempts atomic.Int32
			seen.holdReads(func(_ context.Context, namespace string, _ int) error {
				if namespace == "b" && attempts.Add(1) == 1 {
					return resourcev2.NewError("UNAVAILABLE", "try again")
				}
				return nil
			})
			windows := estateSharedWindows(t, inv, seen, 2)
			report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 6 && r.Pending+r.Running == 0 })
			require.EqualValues(t, 2, report.Retries, "each window takes the failure as its own and retries")
			require.Equal(t, 2, seen.enumerated("b"), "the failure and the retry that the other window is given")
			for _, window := range windows {
				require.True(t, estateSharedFinds(t, ctrl, window, "b-row-0"))
			}
		})
	})
	t.Run("retried before the other window came", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctrl, inv, seen := estateSharedFixture(t, []string{"a", "b", "c"}, 1)
			var attempts atomic.Int32
			seen.holdReads(func(_ context.Context, namespace string, _ int) error {
				if namespace == "b" && attempts.Add(1) == 1 {
					return resourcev2.NewError("UNAVAILABLE", "try again")
				}
				return nil
			})
			first, _ := estateSharedWindow(t, inv)
			synctest.Wait() // The first has taken the failure and waits to retry.
			second, _ := estateSharedWindow(t, inv)
			report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 6 && r.Pending+r.Running == 0 })
			require.EqualValues(t, 1, report.Retries, "the window that came later is given the answer of the retry")
			require.Equal(t, 2, seen.enumerated("b"))
			for _, window := range []*invocation.Scope{first, second} {
				require.True(t, estateSharedFinds(t, ctrl, window, "b-row-0"))
			}
		})
	})
}

func TestEstateInventoryRouteBackoffAcrossPartitions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, inv, seen := estateSharedFixture(t, []string{"a", "b", "c", "d", "e", "f"}, 1)
		var down atomic.Bool
		down.Store(true)
		seen.holdReads(func(context.Context, string, int) error {
			if down.Load() {
				return resourcev2.NewError("UNAVAILABLE", "offline")
			}
			return nil
		})
		estateSharedWindow(t, inv)
		time.Sleep(time.Second)
		synctest.Wait()
		t.Logf("provider calls in first second: %d", seen.enumerations.Load())
		require.EqualValues(t, 4, seen.enumerations.Load())
		down.Store(false)
		report := estateTestReportWithin(t, inv, 700*time.Millisecond, func(r EstateInventoryReport) bool {
			return r.Exhausted == 6
		})
		require.EqualValues(t, 4, report.Retries)
		require.EqualValues(t, 10, seen.enumerations.Load())
	})
}

func TestEstateInventoryPersistentFailureCapsProbeDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, inv, seen := estateSharedFixture(t, []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m"}, 1)
		calls := make(chan time.Time, 13)
		seen.holdReads(func(context.Context, string, int) error {
			calls <- time.Now()
			return resourcev2.NewError("TIMEOUT", "offline")
		})
		estateSharedWindow(t, inv)
		previous := <-calls
		delay := 100 * time.Millisecond
		for range 12 {
			select {
			case now := <-calls:
				require.GreaterOrEqual(t, now.Sub(previous), delay)
				previous = now
				delay = min(2*delay, time.Minute)
			case <-time.After(delay + time.Second):
				t.Fatal("route did not probe within its bounded delay")
			}
		}
	})
}

func TestEstateInventorySharedDiscoveryFencesCatalogChanges(t *testing.T) {
	for _, op := range []string{"catalog", "values"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { testEstateInventoryDiscoveryFence(t, op) })
		})
	}
}

func testEstateInventoryDiscoveryFence(t *testing.T, op string) {
	t.Helper()
	ctrl, provider := estateTestProvider(t, "route")
	registerMockPlugin(ctrl, estateTestPlugin, &estateGrantedProvider{mockProvider: provider})
	entered, release := make(chan struct{}), make(chan struct{})
	var delayed, interim atomic.Bool
	delay := func(ctx context.Context, call string) bool {
		request, _ := invocation.FromContext(ctx)
		if request.Principal().Kind() != invocation.KindWindow || op != call || !delayed.CompareAndSwap(false, true) {
			return false
		}
		close(entered)
		<-release
		return true
	}
	provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := estateTestMixedCatalog(ctx, req)
		catalog.Types = catalog.Types[:1]
		if interim.Load() {
			catalog.Revision = "interim"
		}
		if delay(ctx, "catalog") {
			catalog.Types = nil
		}
		return catalog, err
	})
	provider.ScopeValuesFunc = func(ctx context.Context, _ resourcev2.AccessRoute, _ string) ([]string, error) {
		if delay(ctx, "values") {
			return []string{"stale"}, nil
		}
		return []string{"current"}, nil
	}
	provider.EnumerateFunc = estateTestByNamespace(func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		return estateTestPage(req, (*req.Target.Scope[0].Values)[0]+"-row", nil), nil
	})
	estateTestStart(t, ctrl, "route")
	inv := ctrl.ConfigureEstateInventory(nil)
	defer inv.Close()
	first, _ := estateSharedWindow(t, inv)
	<-entered
	second, _ := estateSharedWindow(t, inv)
	synctest.Wait()
	for _, changed := range []bool{true, false} {
		interim.Store(changed)
		_, _, err := ctrl.ObserveCatalog(testInvocationContext(), estateTestPlugin, resourcev2.AccessRoute{Connection: "route"})
		require.NoError(t, err)
	}
	close(release)
	estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 2 && r.Pending+r.Running == 0 })
	for _, window := range []*invocation.Scope{first, second} {
		require.True(t, estateSharedFinds(t, ctrl, window, "current-row"))
		require.False(t, estateSharedFinds(t, ctrl, window, "stale-row"))
	}
}

func TestEstateInventoryLastDetachBeforeProviderRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "route")
		entered, release := make(chan struct{}), make(chan struct{})
		starter := invocation.NewScope(invocation.KindWindow)
		registerMockPlugin(ctrl, estateTestPlugin, &estateGrantedProvider{mockProvider: provider, onCall: func(call invocation.Request) {
			if call.Principal() == starter.Principal() && call.Operation() == "resource.Catalog" {
				close(entered)
				<-release
			}
		}})
		read := provider.currentCatalog()
		provider.setCatalog(func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			call, _ := invocation.FromContext(ctx)
			if call.Principal() == starter.Principal() {
				<-ctx.Done()
				return resourcev2.Catalog{}, ctx.Err()
			}
			return read(ctx, req)
		})
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			return estateTestPage(req, "fresh-window", nil), nil
		}
		estateTestStart(t, ctrl, "route")
		inv := ctrl.ConfigureEstateInventory(nil)
		defer inv.Close()
		leave, err := inv.Attach(starter.Context(t.Context()))
		require.NoError(t, err)
		<-entered
		leave()
		fresh, _ := estateSharedWindow(t, inv)
		synctest.Wait()
		close(release)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 1 })
		require.True(t, estateSharedFinds(t, ctrl, fresh, "fresh-window"), "abandoned work must not hold the lane until timeout")
	})
}

func TestEstateInventoryOnlyPullsNormalTimers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var inv EstateInventory
		lane := &estateInventoryLane{share: newEstateInventoryShare(t.Context(), &inv.shared), batches: make(map[string]*estateInventoryBatch)}
		defer lane.share.close()
		now := time.Now()
		later := now.Add(time.Minute)
		add := func(owner string) *estateInventoryBatch {
			batch := &estateInventoryBatch{lane: lane, window: new(estateInventoryWindow)}
			lane.batches[owner] = batch
			inv.finishBatchLocked(batch, later)
			return batch
		}
		due, peer := add("due"), add("peer")
		due.refresh = time.Time{}
		inv.finishBatchLocked(due, now)
		pressure, denied, partial := add("pressure"), add("denied"), add("partial")
		pressure.window.saturatedUntil = later.Add(estateInventoryRefresh)
		denied.planner.state, partial.planner.state = estateInventoryDenied, estateInventoryPartial
		continuing := add("rotation")
		continuing.refresh = time.Time{}
		continuing.typeTurn.remaining = 1
		inv.finishBatchLocked(continuing, now)
		var pick estateInventoryPick
		inv.considerCatalogLocked(continuing, now, &pick)
		require.EqualValues(t, 1, inv.counts.Refreshes, "a rotation must not wake other windows")
		// Map order may queue a due catalog probe just before the peer's
		// scan timer is considered. The full refresh replaces that probe.
		peer.catalog.checkAt = now.Add(estateInventoryRefresh)
		inv.considerCatalogLocked(peer, now.Add(estateInventoryRefresh), &pick)
		require.True(t, peer.catalog.checkOnly)
		inv.considerCatalogLocked(due, now.Add(estateInventoryRefresh), &pick)
		require.Equal(t, estateInventoryPending, peer.planner.state)
		require.False(t, peer.catalog.checkOnly)
		require.True(t, peer.refresh.IsZero())
		for _, held := range []*estateInventoryBatch{pressure, denied, partial} {
			require.Equal(t, later.Add(estateInventoryRefresh), held.refresh)
		}
	})
}

func TestEstateInventorySharedPageLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var inv EstateInventory
		share := newEstateInventoryShare(t.Context(), &inv.shared)
		defer share.close()
		share.setMultiple(true)
		batch := &estateInventoryBatch{lane: &estateInventoryLane{share: share}}
		input := estateInventoryShared{ok: true}
		point := estateInventoryReadPoint{run: 1, at: time.Now()}
		share.keep(input, point, observedEvidencePage(), "", false)
		inv.refreshBatchLocked(batch)
		held, _ := share.lookup(input.key, batch.floor)
		require.Nil(t, held, "a new rotation must not consume an earlier page")
		held, _ = share.lookup(input.key, 0)
		require.NotNil(t, held, "a peer in the original pass may still take it")
		time.Sleep(estateInventoryRefresh)
		held, _ = share.lookup(input.key, 0)
		require.Nil(t, held, "even a late joiner cannot take an expired page")
	})
}

func TestEstateInventorySharedBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var budget estateInventoryBudget
		a, b := newEstateInventoryShare(t.Context(), &budget), newEstateInventoryShare(t.Context(), &budget)
		defer a.close()
		defer b.close()
		input := estateInventoryShared{ok: true}
		point := estateInventoryReadPoint{run: 1, at: time.Now()}
		keep := func(share *estateInventoryShare, failure string) uint64 {
			_, input.pass = share.lookup(input.key, 0)
			return share.keep(input, point, observedEvidencePage(), failure, false)
		}
		require.Zero(t, keep(a, ""), "a single window cannot retain pages")
		a.setMultiple(true)
		b.setMultiple(true)
		budget.used.entries = estateInventorySharedEntries - 1
		require.NotZero(t, keep(a, "UNAVAILABLE"))
		require.Zero(t, keep(b, ""), "a failure spent the instance's final entry")
		a.setMultiple(false)
		require.NotZero(t, keep(b, ""), "dropping to a single window returns the entry")
		require.Zero(t, keep(a, ""))
		b.reset()
		budget.used = estateInventoryCost{bytes: estateInventorySharedBytes - 1}
		a.setMultiple(true)
		require.Zero(t, keep(a, ""), "even empty pages must fit the byte budget")
		var calls int
		read := func(context.Context) ([]string, error) {
			calls++
			return []string{"namespace"}, nil
		}
		for range 2 {
			values, err := a.readValues(t.Context(), t.Context(), estateInventoryValuesKey{}, read)
			require.NoError(t, err)
			require.Equal(t, []string{"namespace"}, values)
		}
		require.Equal(t, 2, calls, "discovery also spends the instance budget")
	})
}

// The windows of a route are refreshed together: one that attached later does not make a pass of its own on its own time.
func TestEstateInventoryRefreshesTheWindowsOfARouteTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, inv, seen := estateSharedFixture(t, []string{"a", "b", "c"}, 1)
		estateSharedWindow(t, inv)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 3 && r.Pending+r.Running == 0 })
		time.Sleep(30 * time.Second)
		estateSharedWindow(t, inv)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 6 && r.Pending+r.Running == 0 })
		require.EqualValues(t, 6, seen.enumerations.Load(), "the first window had its pass, and the second its own when it attached")
		time.Sleep(estateInventoryRefresh + 10*time.Second)
		report := estateTestReport(t, inv, func(r EstateInventoryReport) bool {
			return r.Refreshes == 2 && r.Exhausted == 6 && r.Pending+r.Running == 0
		})
		require.EqualValues(t, 2, report.Refreshes)
		require.EqualValues(t, 9, seen.enumerations.Load(), "one refresh pass for both windows, when the first one was due")
	})
}

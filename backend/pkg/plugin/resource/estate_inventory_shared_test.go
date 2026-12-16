package resource

import (
	"context"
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

// estateSharedProvider counts what the provider is asked in a pass, whichever window asks.
type estateSharedProvider struct {
	catalogs, scopeValues, enumerations atomic.Int32
	mu                                  sync.Mutex
	pages                               map[string]int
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
	if boundary != nil {
		ctrl.boundary = boundary
	}
	seen := new(estateSharedProvider)
	seen.pages = make(map[string]int)
	catalog := provider.CatalogFunc
	provider.CatalogFunc = func(ctx context.Context, req resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		seen.catalogs.Add(1)
		out, err := catalog(ctx, req)
		typ := &out.Types[0]
		typ.IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
		typ.QueryDimensions = typ.IdentityDimensions
		wide := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
		typ.Capabilities = []resourcev2.Capability{{Operation: resourcev2.OperationGet, Scope: wide}, {Operation: resourcev2.OperationEnumerate, Scope: wide}}
		return out, err
	}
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
				scopes := make([]*invocation.Scope, windows)
				for i := range scopes {
					scopes[i], _ = estateSharedWindow(t, inv)
				}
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

// A window that attaches while the pass is under way is given the pages that were read before it came, and the ones that are read after: the provider is not read for it.
func TestEstateInventoryWindowJoiningMidPassGetsTheResultWithoutAnotherPass(t *testing.T) {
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
		require.Less(t, seen.enumerations.Load(), int32(8), "the pass is under way when the second window comes")
		second, _ := estateSharedWindow(t, inv)
		synctest.Wait()
		close(release)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 8 && r.Pending+r.Running == 0 })
		require.EqualValues(t, 8, seen.enumerations.Load(), "four namespaces of two pages: one pass for both windows")
		for _, window := range []*invocation.Scope{first, second} {
			for _, row := range []string{"a-row-0", "b-row-1", "c-row-1", "d-row-1"} {
				require.True(t, estateSharedFinds(t, ctrl, window, row), row)
			}
		}
	})
}

// A read that another window waits for goes on when the window that started it leaves, and the second window is given its answer. The read ends when the last window has left.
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
		require.EqualValues(t, 4, seen.enumerations.Load(), "the read that was under way is the read of the staying window")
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
			for range 3 {
				estateSharedWindow(t, inv)
			}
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
			first, _ := estateSharedWindow(t, inv)
			second, _ := estateSharedWindow(t, inv)
			report := estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 6 && r.Pending+r.Running == 0 })
			require.EqualValues(t, 2, report.Retries, "each window takes the failure as its own and retries")
			require.Equal(t, 2, seen.enumerated("b"), "the failure and the retry that the other window is given")
			for _, window := range []*invocation.Scope{first, second} {
				require.True(t, estateSharedFinds(t, ctrl, window, "b-row-0"))
			}
		})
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

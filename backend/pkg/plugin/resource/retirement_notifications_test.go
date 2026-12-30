package resource

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// retirementsOf subscribes to the retirements of ctrl and answers them in the order they are told.
func retirementsOf(t *testing.T, ctrl *controller) (<-chan authorityConnection, func()) {
	t.Helper()
	told := make(chan authorityConnection, 8)
	stop := ctrl.OnCatalogRetired(func(plugin, connection string) { told <- authorityConnection{plugin, connection} })
	t.Cleanup(stop)
	return told, stop
}

// newReadProvider serves one type, "objects", with one action.
func newReadProvider(t *testing.T) *actionAuthorityProvider {
	t.Helper()
	catalog := bindingTestCatalog(t, bindingTestEpoch(t), "unchanged", "backing")
	return newActionAuthorityProvider(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return catalog, nil
	})
}

func inProcessBackend(provider any) plugintypes.PluginBackend {
	return plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
}

type featurelessProvider struct{ *mockProvider }

func (featurelessProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	var none resourcev2.FeatureSet
	return none, errors.New("no features")
}

// A start, a start that fails and a stop retire every connection of the plugin, and each is told.
func TestAPluginLifecycleRetiresItsCatalogs(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	told, _ := retirementsOf(t, ctrl)
	whole := authorityConnection{"p1", ""}

	require.NoError(t, ctrl.OnPluginStart("p1", defaultMeta(), inProcessBackend(&mockProvider{})))
	require.Equal(t, whole, <-told)
	require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta()))
	require.Equal(t, whole, <-told)

	require.Error(t, ctrl.OnPluginStart("p1", defaultMeta(), inProcessBackend(featurelessProvider{&mockProvider{}})))
	require.Equal(t, whole, <-told, "the start")
	require.Equal(t, whole, <-told, "and its failure")
}

func TestAFatalTransportRetiresThePluginsCatalogs(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", &mockProvider{})
	told, _ := retirementsOf(t, ctrl)

	require.True(t, ctrl.retireFatalSourceTransport("p1", ctrl.plugins["p1"], errors.New("fatal transport")))
	require.Equal(t, authorityConnection{"p1", ""}, <-told)
}

// A removed profile is told once its route is open again, to a subscriber that may call into the controller. A catalog read
// of a connection with no binding retires registry entries, but is no retirement: a signal there would have a reader of the
// catalog wake itself.
func TestAProfileRemovalRetiresItsRouteAndACatalogReadDoesNot(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", newReadProvider(t))
	told := make(chan authorityConnection, 8)
	reads := make(chan error, 8)
	stop := ctrl.OnCatalogRetired(func(plugin, connection string) {
		_, err := ctrl.Catalog(testInvocationContext(), plugin, resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: connection}})
		reads <- err
		told <- authorityConnection{plugin, connection}
	})
	t.Cleanup(stop)

	_, err := ctrl.Catalog(testInvocationContext(), "p1", resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: "unbound"}})
	require.NoError(t, err)
	require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{"conn-1"}))

	require.Equal(t, authorityConnection{"p1", "conn-1"}, <-told, "the removal is the first retirement told")
	require.NoError(t, <-reads)
}

// A stop holds the lifecycle lock while it retires: a subscriber that takes it is told after the lock is released.
func TestARetirementSubscriberHoldsNoControllerLock(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", &mockProvider{})
	done := make(chan struct{})
	stop := ctrl.OnCatalogRetired(func(plugin, _ string) {
		ctrl.OnPluginInit(plugin, defaultMeta())
		close(done)
	})
	t.Cleanup(stop)

	require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta()))
	<-done
}

// A subscriber that does not return holds up its own signals and no one else's.
func TestABlockedRetirementSubscriberStallsNoOther(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	blocked := make(chan struct{}, 8)
	stop := ctrl.OnCatalogRetired(func(string, string) { blocked <- struct{}{}; <-release })
	t.Cleanup(stop)
	ctrl.queueCatalogRetirement("p1", "conn-0")
	<-blocked
	told, _ := retirementsOf(t, ctrl)

	for _, connection := range []string{"conn-1", "conn-2"} {
		ctrl.queueCatalogRetirement("p1", connection)
		require.Equal(t, authorityConnection{"p1", connection}, <-told)
	}
}

// A backlog that would pass its bound becomes one signal that names no plugin: everything may have changed.
func TestARetirementBacklogCollapsesToOneSignalForEverything(t *testing.T) {
	const backlog = 64
	ctrl, _ := newTestControllerWithEmitter(t)
	release := make(chan struct{})
	told := make(chan authorityConnection, 2*backlog)
	stop := ctrl.OnCatalogRetired(func(plugin, connection string) {
		told <- authorityConnection{plugin, connection}
		<-release
	})
	t.Cleanup(stop)
	ctrl.queueCatalogRetirement("p1", "held")
	require.Equal(t, authorityConnection{"p1", "held"}, <-told)

	for i := range backlog + 10 {
		ctrl.queueCatalogRetirement("p1", "conn-"+strconv.Itoa(i))
	}
	close(release)
	require.Equal(t, authorityConnection{"", ""}, <-told)
	ctrl.queueCatalogRetirement("p1", "after")
	require.Equal(t, authorityConnection{"p1", "after"}, <-told, "nothing of the collapsed backlog is told as well")
}

// A subscriber that panics is told the next signal as before, and what it panicked with is not logged.
func TestAPanickingRetirementSubscriberIsContained(t *testing.T) {
	ctrl, sink := newLoggedController(t)
	survived := make(chan struct{})
	stop := ctrl.OnCatalogRetired(func(_, connection string) {
		if connection == "conn-1" {
			panic("secret-value")
		}
		close(survived)
	})
	t.Cleanup(stop)

	ctrl.queueCatalogRetirement("p1", "conn-1")
	ctrl.queueCatalogRetirement("p1", "conn-2")
	<-survived

	logged := strings.Join(loggedLines(sink), "\n")
	require.Contains(t, logged, "catalog retirement subscriber panicked")
	require.NotContains(t, logged, "secret-value")
}

// A subscriber is told of the retirements made after it subscribed, and of none that was already waiting.
func TestASubscriberIsNotToldAnEarlierRetirement(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	release := make(chan struct{})
	held := make(chan struct{}, 8)
	stop := ctrl.OnCatalogRetired(func(string, string) { held <- struct{}{}; <-release })
	t.Cleanup(stop)
	ctrl.queueCatalogRetirement("p1", "running")
	<-held
	ctrl.queueCatalogRetirement("p1", "waiting")

	late, _ := retirementsOf(t, ctrl)
	close(release)
	ctrl.queueCatalogRetirement("p1", "later")
	require.Equal(t, authorityConnection{"p1", "later"}, <-late)
}

// Closing drops what waits, and returns once the delivery that runs has returned, or its context has ended.
func TestClosingTheRetirementsDropsTheBacklogAndJoinsTheDelivery(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var told []authorityConnection
		ctrl.OnCatalogRetired(func(plugin, connection string) {
			told = append(told, authorityConnection{plugin, connection})
			<-release
		})
		ctrl.queueCatalogRetirement("p1", "running")
		ctrl.queueCatalogRetirement("p1", "waiting")
		synctest.Wait()

		ended, cancel := context.WithCancel(t.Context())
		cancel()
		ctrl.catalogRetired.close(ended)
		closed := make(chan struct{})
		go func() {
			ctrl.catalogRetired.close(t.Context())
			close(closed)
		}()
		synctest.Wait()
		select {
		case <-closed:
			t.Error("close returned while a delivery runs")
		default:
		}
		close(release)
		<-closed

		ctrl.queueCatalogRetirement("p1", "after")
		synctest.Wait()
		require.Equal(t, []authorityConnection{{"p1", "running"}}, told)
	})
}

// A subscriber that never returns is left its own goroutine and no other: nothing that shutdown made to wait for it stays.
func TestClosingLeavesNoGoroutineOfItsOwn(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	held := make(chan struct{})
	ctrl.OnCatalogRetired(func(string, string) { close(held); <-release })
	ctrl.queueCatalogRetirement("p1", "")
	<-held

	ended, cancel := context.WithCancel(t.Context())
	cancel()
	ctrl.catalogRetired.close(ended)

	stacks := make([]byte, 1<<20)
	stacks = stacks[:runtime.Stack(stacks, true)]
	require.NotContains(t, string(stacks), "(*catalogRetirements).close")
}

func TestAShutDownControllerTellsNoRetirement(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var told atomic.Int32
	stop := ctrl.OnCatalogRetired(func(string, string) { told.Add(1) })
	t.Cleanup(stop)
	require.NoError(t, ctrl.ServiceShutdown())

	synctest.Test(t, func(t *testing.T) {
		ctrl.queueCatalogRetirement("p1", "")
		synctest.Wait()
		require.Zero(t, told.Load())
	})
}

// A stop holds its route closed until the plugin has answered it. The retirement is told once the route is open again, so
// that a subscriber can read it: a signal told earlier would be the only one, and its read would be refused.
func TestAStopTellsItsRetirementWhenItsFenceIsReleased(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", &mockProvider{})
	told := make(chan authorityConnection, 8)
	reads := make(chan error, 8)
	stop := ctrl.OnCatalogRetired(func(plugin, connection string) {
		if connection != "marker" {
			_, _, _, cleanup, err := ctrl.operationGeneration(testInvocationContext(), plugin, resourcev2.AccessRoute{Connection: connection})
			if err == nil {
				cleanup()
			}
			reads <- err
		}
		told <- authorityConnection{plugin, connection}
	})
	t.Cleanup(stop)

	release, err := ctrl.fenceStoppedRoute(nil, "p1", "conn-1", nil)
	require.NoError(t, err)
	// Signals are told in order: had the stop told its own already, it would come before this one.
	ctrl.queueCatalogRetirement("p1", "marker")
	require.Equal(t, authorityConnection{"p1", "marker"}, <-told)
	release()
	require.Equal(t, authorityConnection{"p1", "conn-1"}, <-told)
	require.NoError(t, <-reads)
}

// A profile retired while the catalog is read to confirm a listing moves the route's epoch and not the revision: the list
// was read from the source that retired, and is not confirmed.
func TestAnIndexListIsNotConfirmedWhenTheRouteRetiredDuringTheCatalogRead(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	catalog := bindingTestCatalog(t, bindingTestEpoch(t), "unchanged", "backing")
	var hold atomic.Bool
	reading, release := make(chan struct{}), make(chan struct{})
	registerMockPlugin(ctrl, "p1", newActionAuthorityProvider(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		if hold.Load() {
			reading <- struct{}{}
			<-release
		}
		return catalog, nil
	}))
	ctx := testInvocationContext()
	route := bindingTestRequest().Route
	read, err := ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err)

	_, listed, err := ctrl.IndexActions(ctx, "p1", route, "objects", read)
	require.NoError(t, err)
	hold.Store(true)
	answered := make(chan error, 1)
	go func() { answered <- ctrl.ConfirmIndex(ctx, "p1", route, read, listed) }()
	<-reading
	require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{route.Connection}))
	close(release)

	var refused *apperror.AppError
	require.ErrorAs(t, <-answered, &refused)
	require.Equal(t, scopeCodeResetRequired, refused.Code)
}

// A connection with no binding keeps no state that a catalog change would move, so the listing is held to the revision
// itself: actions read across a change of catalog are not confirmed.
func TestAnIndexListIsNotConfirmedWhenTheCatalogChangedUnderIt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	epoch := bindingTestEpoch(t)
	before, after := bindingTestCatalog(t, epoch, "before", "backing"), bindingTestCatalog(t, epoch, "after", "backing")
	catalog := before
	provider := newActionAuthorityProvider(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return catalog, nil
	})
	provider.GetActionsFunc = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
		catalog = after
		return []sdkaction.Descriptor{{ID: "inspect", Scope: sdkaction.ScopeInstance, Effect: sdkaction.EffectRead}}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	ctx := testInvocationContext()
	route := resourcev2.AccessRoute{Connection: "unbound"}
	read, err := ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: route})
	require.NoError(t, err)

	_, listed, err := ctrl.IndexActions(ctx, "p1", route, "objects", read)
	require.NoError(t, err)
	var refused *apperror.AppError
	require.ErrorAs(t, ctrl.ConfirmIndex(ctx, "p1", route, read, listed), &refused)
	require.Equal(t, scopeCodeResetRequired, refused.Code)
}

func TestAStoppedRetirementSubscriberIsNotTold(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", &mockProvider{})
	stopped, stop := retirementsOf(t, ctrl)
	kept, _ := retirementsOf(t, ctrl)
	stop()

	for _, connection := range []string{"conn-1", "conn-2"} {
		require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{connection}))
		require.Equal(t, authorityConnection{"p1", connection}, <-kept)
	}
	require.Empty(t, stopped)
}

// The host's index reads through the controller under the catalog the window's read answers, and a plan that was admitted
// before stays admitted.
func TestAnIndexReadThroughTheControllerKeepsAnAdmittedPlan(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", newReadProvider(t))
	route := bindingTestRequest().Route
	plan := prepareCachedAction(t, ctrl, admittedActionRequest(t, ctrl, "p1", route.Connection, "objects", "inspect"))
	ctx := testInvocationContext()

	for _, connection := range []resourcev2.AccessRoute{route, {Connection: "unbound"}} {
		catalog, err := ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: connection})
		require.NoError(t, err)
		list, _, err := ctrl.IndexActions(ctx, "p1", connection, "objects", catalog)
		require.NoError(t, err)
		require.Len(t, list, 1)
	}
	require.NoError(t, plan.Check(plan.Context))
}

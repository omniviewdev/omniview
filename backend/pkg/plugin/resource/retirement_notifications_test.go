package resource

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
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
		list, err := ctrl.IndexActions(ctx, "p1", connection, "objects", catalog)
		require.NoError(t, err)
		require.Len(t, list, 1)
	}
	require.NoError(t, plan.Check(plan.Context))
}

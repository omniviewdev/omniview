package resource

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// refusingStart is a provider whose start fails at its first question, with what a test does meanwhile.
type refusingStart struct {
	*mockProvider
	asked func()
}

func (p refusingStart) Features(context.Context) (resourcev2.FeatureSet, error) {
	p.asked()
	return resourcev2.FeatureSet{}, errors.New("no features")
}

// A plugin whose list the host has not read is left out of the answer to a window, where an empty list would say that every connection a tab
// names is gone. Of a list that a failure emptied, the connections that the host knows are said, each with the word that the list is not read.
func TestConnectionStatesSayWhichListsAreNotRead(t *testing.T) {
	states := func(t *testing.T, ctrl *controller) map[string][]ConnectionState {
		t.Helper()
		all, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		return all
	}

	t.Run("before its first list", func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		ctrl.OnPluginInit("plugin", defaultMeta())
		require.NotContains(t, states(t, ctrl), "plugin")
	})

	t.Run("once it listed none", func(t *testing.T) {
		ctrl, _ := listedFixture(t)
		all := states(t, ctrl)
		require.Contains(t, all, "plugin")
		require.Empty(t, all["plugin"])
	})

	t.Run("while a start that failed is taken back", func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		ctrl.OnPluginInit("plugin", defaultMeta())
		// The start cannot take back its state until the lock is let go.
		provider := refusingStart{mockProvider: &mockProvider{}, asked: ctrl.lifecycleMu.Lock}
		backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
		failed := make(chan error, 1)
		go func() { failed <- ctrl.OnPluginStart("plugin", defaultMeta(), backend) }()
		current := func() *pluginState {
			ctrl.pluginsMu.RLock()
			defer ctrl.pluginsMu.RUnlock()
			return ctrl.plugins["plugin"]
		}
		require.Eventually(t, func() bool { return current() != nil }, 10*time.Second, time.Millisecond)
		<-current().ctx.Done()
		during := states(t, ctrl)
		ctrl.lifecycleMu.Unlock()
		require.Error(t, <-failed)
		require.NotContains(t, during, "plugin")
		require.NotContains(t, states(t, ctrl), "plugin")
	})

	t.Run("after a load that failed, until one works", func(t *testing.T) {
		mock := connectionOverlayTestProvider()
		listing := []types.Connection{profileTestConnection("live", "A"), profileTestConnection("route", "A")}
		list := func(context.Context) ([]types.Connection, error) { return slices.Clone(listing), nil }
		mock.ListConnectionsFunc, mock.NativeConnectionsFunc, mock.LoadConnectionsFunc = list, list, list
		mock.setCatalog(lifecycleTestCatalog("objects"))
		ctrl, _ := newTestControllerWithEmitter(t)
		registerMockPlugin(ctrl, "plugin", &readinessTestProvider{mockProvider: mock, status: types.ConnectionStatus{Status: types.ConnectionStatusConnected}})
		_, err := ctrl.LoadConnections(testInvocationContext(), "plugin")
		require.NoError(t, err)
		require.False(t, listUnread(t, states(t, ctrl)["plugin"][0]))

		mock.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("load failed") }
		_, err = ctrl.LoadConnections(testInvocationContext(), "plugin")
		require.Error(t, err)
		// A start puts the connection it answers in the list.
		ctrl.connsMu.Lock()
		ctrl.connections["plugin"] = upsertEffectiveConnectionStatus(ctrl.connections["plugin"], listing[0])
		ctrl.connsMu.Unlock()
		for name, read := range map[string]func(*testing.T) map[string][]ConnectionState{
			"the window": func(t *testing.T) map[string][]ConnectionState { return states(t, ctrl) },
			"the relay": func(t *testing.T) map[string][]ConnectionState {
				all, readErr := ctrl.DiscoverConnectionStates(testInvocationContext(), "")
				require.NoError(t, readErr)
				return all
			},
		} {
			known := read(t)["plugin"]
			require.Len(t, known, 2, name)
			require.Equal(t, "live", known[0].Connection.ID, name)
			require.Equal(t, types.ConnectionStatusConnected, known[0].Readiness, name)
			require.True(t, listUnread(t, known[0]), name)
			require.Equal(t, "route", known[1].Connection.ID, name)
			require.Equal(t, types.ConnectionStatusUnknown, known[1].Readiness, "%s: it is not in the host's list, whatever the plugin says of it", name)
			require.True(t, listUnread(t, known[1]), name)
		}

		mock.LoadConnectionsFunc = list
		_, err = ctrl.LoadConnections(testInvocationContext(), "plugin")
		require.NoError(t, err)
		known := states(t, ctrl)["plugin"]
		require.Len(t, known, 2)
		require.False(t, listUnread(t, known[0]))
	})

	t.Run("where the first load failed and a connection was started since", func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		mock := connectionOverlayTestProvider()
		mock.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, errors.New("load failed") }
		registerMockPlugin(ctrl, "plugin", mock)
		_, err := ctrl.LoadConnections(testInvocationContext(), "plugin")
		require.Error(t, err)
		ctrl.connsMu.Lock()
		ctrl.connections["plugin"] = []types.Connection{profileTestConnection("live", "A")}
		ctrl.connsMu.Unlock()
		known := states(t, ctrl)["plugin"]
		require.Len(t, known, 1)
		require.True(t, listUnread(t, known[0]))
	})
}

// listUnread is what a window is told in the state of a connection.
func listUnread(t *testing.T, state ConnectionState) bool {
	t.Helper()
	data, err := json.Marshal(state)
	require.NoError(t, err)
	var told struct {
		ListUnread bool `json:"listUnread"`
	}
	require.NoError(t, json.Unmarshal(data, &told))
	return told.ListUnread
}

// The start of a plugin that lists no connection is told to the windows, which may have read before it that the list is not known.
func TestAStartThatListsNoConnectionIsToldToTheWindows(t *testing.T) {
	provider, err := resourcev2.NewController(resourcev2.Config[struct{}]{
		Catalog: func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return canonicalTestCatalog("p1", "objects"), nil
		},
		Lifecycle: &resourcev2.Lifecycle[struct{}]{
			LoadConnections: func(context.Context) ([]types.Connection, error) { return []types.Connection{}, nil },
			CreateClient:    func(context.Context, types.Connection) (*struct{}, error) { return &struct{}{}, nil },
			DestroyClient:   func(context.Context, *struct{}) error { return nil },
			CheckConnection: func(context.Context, types.Connection, *struct{}) (types.ConnectionStatus, error) {
				return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
			},
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, provider.Close()) })
	ctrl, events := newTestControllerWithEmitter(t)
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": setupGRPCProvider(t, provider)}})
	require.NoError(t, ctrl.OnPluginStart("p1", defaultMeta(), backend))
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginShutdown("p1", defaultMeta())) })
	require.NotEmpty(t, events.EventsWithKey("p1/connection/sync"))
}

// A request that names a connection the plugin does not list is refused by every read and action of the service that windows, agents and the command line
// share, and is never answered by the connection that is started.
func TestNoRequestOfAnUnlistedConnectionIsAnsweredByAnother(t *testing.T) {
	plugin, ctrl, _, target := newPointWidgetPlugin(t, false)
	ctx := testInvocationContext()
	gone := resourcev2.AccessRoute{Connection: "gone"}
	read := target.Target
	read.Route = gone
	reference := resourcev2.ResourceReference{Address: pointWidgetAddress(target.Target, "w1")}
	get := resourcev2.GetRequest{Route: gone, Reference: reference, Representation: target.Target.Representation}
	action := resourcev2.ActionRequest{Route: gone, Reference: reference, Action: "act", Input: resourcev2.Value{Kind: "null"}}

	for name, call := range map[string]func() error{
		"Catalog": func() error { _, err := ctrl.Catalog(ctx, "p1", resourcev2.CatalogRequest{Route: gone}); return err },
		"ResolveTarget": func() error {
			_, err := ctrl.ResolveTarget(ctx, "p1", ResolveTargetRequest{Route: gone, Type: pointWidgetType, Representation: read.Representation, Scope: read.Scope})
			return err
		},
		"ResolveToolTarget": func() error { _, err := ctrl.ResolveToolTarget(ctx, "p1", gone, pointWidgetType); return err },
		"Get": func() error {
			_, err := ctrl.Get(ctx, "p1", HostGetRequest{TargetID: target.TargetID, Request: get})
			return err
		},
		"Enumerate": func() error {
			_, err := ctrl.Enumerate(ctx, "p1", HostEnumerateRequest{TargetID: target.TargetID, Request: resourcev2.EnumerateRequest{Target: read, PageSize: 10}})
			return err
		},
		"NativeQuery": func() error {
			_, err := ctrl.NativeQuery(ctx, "p1", HostNativeQueryRequest{TargetID: target.TargetID, Request: resourcev2.NativeQueryRequest{Target: read}})
			return err
		},
		"a live view": func() error {
			_, window := windowScope(t, ctrl)
			_, err := ctrl.ViewArm().Open(window, pointWidgetBinding(read, "w1"), viewdata.Reader{})
			return err
		},
		"GetActions":    func() error { _, err := ctrl.GetActions(ctx, "p1", gone, pointWidgetType); return err },
		"Action":        func() error { _, err := ctrl.Action(ctx, "p1", action); return err },
		"RunPageAction": func() error { _, _, err := ctrl.RunPageAction(ctx, "p1", action); return err },
		"StreamAction":  func() error { _, err := ctrl.StreamAction(ctx, "p1", action); return err },
		"Preview":       func() error { _, _, err := ctrl.Preview(ctx, "p1", action); return err },
		"RunBulk": func() error {
			_, err := ctrl.RunBulk(ctx, "p1", actions.BulkRequest{Requests: []resourcev2.ActionRequest{action}})
			return err
		},
		"Mutate": func() error {
			_, err := ctrl.Mutate(ctx, "p1", resourcev2.MutationRequest{Route: gone, Operation: "delete", Reference: reference})
			return err
		},
		"StartConnection":  func() error { _, err := ctrl.StartConnection(ctx, "p1", gone.Connection); return err },
		"CheckConnection":  func() error { _, err := ctrl.CheckConnection(ctx, "p1", gone.Connection); return err },
		"RemoveConnection": func() error { return ctrl.RemoveConnection(ctx, "p1", gone.Connection) },
	} {
		require.Error(t, call(), name)
	}
	sources, err := ctrl.GetSourceStates(ctx, "p1", gone)
	require.NoError(t, err)
	require.Empty(t, sources.Types, "the host holds no source of it")
	_, err = ctrl.GetConnection(ctx, "p1", gone.Connection)
	require.Equal(t, apperror.TypeConnectionNotFound, requireAppError(t, err).Type)
	require.Zero(t, plugin.gets.Load())
	require.Zero(t, plugin.enumerates.Load())
}

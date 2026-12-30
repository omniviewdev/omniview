package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestTheConnectionsObserverHearsWhatTheWindowsAreTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		heard := 0
		require.NoError(t, OnConnectionsChange(rig.ctrl, func() { heard++ }))

		rig.ctrl.emitConnectionSync("p1")
		rig.ctrl.emitConnectionStatus(ConnectionStatusPayload{PluginID: "p1", ConnectionID: checkRigConnection})

		require.Equal(t, 2, heard)
		require.Error(t, OnConnectionsChange(nil, func() {}))
	})
}

func TestOnePluginsConnectionStatesAreAnErrorWhereItCannotSayThem(t *testing.T) {
	ctrl, _ := listedFixture(t, profileTestConnection("route", "A"))
	states, err := PluginConnectionStates(testInvocationContext(), ctrl, "plugin")
	require.NoError(t, err)
	require.Len(t, states, 1)

	failing := &failingReadinessProvider{mockProvider: connectionOverlayTestProvider()}
	failing.setCatalog(lifecycleTestCatalog("objects"))
	registerMockPlugin(ctrl, "plugin", failing)
	_, err = PluginConnectionStates(testInvocationContext(), ctrl, "plugin")

	require.Error(t, err)
}

func TestTheConnectionsObserverHearsOfAPluginThatStops(t *testing.T) {
	ctrl, provider := listedFixture(t, profileTestConnection("route", "A"))
	require.Len(t, ListedConnections(ctrl)["plugin"], 1)
	provider.mock.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{Status: types.ConnectionStatusUnauthorized}, nil
	}
	_, err := ctrl.StartConnection(testInvocationContext(), "plugin", "route")
	require.NoError(t, err)
	var heard atomic.Int32
	// Heard once the plugin is gone from the lists, so that what reads then reads none of it.
	require.NoError(t, OnConnectionsChange(ctrl, func() {
		if len(ListedConnections(ctrl)["plugin"]) == 0 {
			heard.Add(1)
		}
	}))

	require.NoError(t, ctrl.OnPluginStop("plugin", defaultMeta()))

	require.Positive(t, heard.Load())
}

func TestTheConnectionsObserverHearsOfALoadThatListsNone(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	provider.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) { return nil, nil }
	var heard atomic.Int32
	require.NoError(t, OnConnectionsChange(ctrl, func() { heard.Add(1) }))
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})

	require.NoError(t, ctrl.OnPluginStart("p1", defaultMeta(), backend))
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta())) })

	require.Positive(t, heard.Load())
}

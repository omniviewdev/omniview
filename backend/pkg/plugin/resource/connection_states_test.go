package resource

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

func TestAPluginThatDoesNotSayItsStatesCostsItsOwnRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		for plugin, status := range map[string]func(context.Context, string) (types.ConnectionStatus, error){
			"hung": func(ctx context.Context, _ string) (types.ConnectionStatus, error) {
				<-ctx.Done()
				return types.ConnectionStatus{}, ctx.Err()
			},
			"other": func(context.Context, string) (types.ConnectionStatus, error) {
				return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
			},
		} {
			provider := &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: status}
			registerMockPlugin(ctrl, plugin, provider)
			ctrl.connections[plugin] = []types.Connection{{ID: "one", Name: "one"}, {ID: "two", Name: "two"}}
		}

		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.Len(t, states["hung"], 2)
		for _, state := range states["hung"] {
			require.Equal(t, types.ConnectionStatusFailed, state.Readiness)
			require.Equal(t, pluginSilent, state.ReadinessError.Detail)
		}
		require.Len(t, states["other"], 2)
		for _, state := range states["other"] {
			require.Equal(t, types.ConnectionStatusConnected, state.Readiness)
		}

		// The host's availability view does without what it could not read.
		discovered, err := ctrl.DiscoverConnectionStates(testInvocationContext(), "hung")
		require.NoError(t, err)
		require.NotContains(t, discovered, "hung")
	})
}

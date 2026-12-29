package resource

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A plugin that is started anew during a read has listed nothing yet: its rows stay, where none would say that the
// connections its tabs name are gone.
func TestAPluginThatIsStartedAnewDuringAReadKeepsItsRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plugin := newLoadingPlugin(t, 0, nil)
		ctrl := plugin.ctrl

		listing := make(chan struct{})
		next := &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: answersConnected}
		next.LoadConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
			close(listing)
			<-ctx.Done() // The first list of the new process does not come.
			return nil, ctx.Err()
		}
		backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": next}})
		started := make(chan error, 1)
		running, ok := ctrl.plugins["loading"].provider.(*readinessTestProvider)
		require.True(t, ok)
		running.statusFunc = func(context.Context, string) (types.ConnectionStatus, error) {
			if err := ctrl.OnPluginStop("loading", defaultMeta()); err != nil {
				started <- err
				return types.ConnectionStatus{}, err
			}
			ctrl.OnPluginInit("loading", defaultMeta())
			go func() { started <- ctrl.OnPluginStart("loading", defaultMeta(), backend) }()
			<-listing
			return types.ConnectionStatus{}, errors.New("transport is closing")
		}

		states, err := ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.NoError(t, <-started)
		require.Len(t, states["other"], 2)
		require.Len(t, states["loading"], 2)
		for i, id := range []string{"one", "two"} {
			require.Equal(t, id, states["loading"][i].Connection.ID)
			require.Equal(t, types.ConnectionStatusUnknown, states["loading"][i].Readiness, id)
		}

		require.NoError(t, ctrl.OnPluginStop("loading", defaultMeta()))
		synctest.Wait()
	})
}

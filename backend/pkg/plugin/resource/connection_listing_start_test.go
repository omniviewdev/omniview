package resource

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// startedListing starts a plugin "p1" whose first list is what listed answers when release is closed.
func startedListing(t *testing.T, listed []types.Connection, failure error) (*controller, *mockProvider, chan struct{}) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	ctrl.profiles.startWait = 20 * time.Millisecond
	release := make(chan struct{})
	provider := integrationProvider("pods")
	provider.LoadConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
		select {
		case <-release:
			return listed, failure
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
	begun := time.Now()
	require.NoError(t, ctrl.OnPluginStart("p1", defaultMeta(), backend))
	require.Less(t, time.Since(begun), listingTimeout/2, "the start waited the list out")
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta())) })
	return ctrl, provider, release
}

func stillReading(t *testing.T, ctrl *controller) []string {
	t.Helper()
	plugins, err := ctrl.ReadingConnections(testInvocationContext())
	require.NoError(t, err)
	return plugins
}

// The start of a plugin does not wait out a list that takes long, and what the host does with the list waits for it.
func TestAPluginRunsBeforeASlowFirstListHasCome(t *testing.T) {
	auto := types.Connection{ID: "c1", Name: "one", Lifecycle: types.ConnectionLifecycle{AutoConnect: &types.ConnectionAutoConnect{
		Enabled: true, Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerPluginStart},
	}}}
	ctrl, provider, release := startedListing(t, []types.Connection{auto}, nil)
	started := make(chan string, 1)
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		started <- id
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
	}

	assert.Equal(t, []string{"p1"}, stillReading(t, ctrl))
	// The window's read answers, with no row; the host's availability view says nothing of the plugin.
	states, err := ctrl.GetAllConnectionStates(testInvocationContext())
	require.NoError(t, err)
	assert.Empty(t, states["p1"])
	discovered, err := ctrl.DiscoverConnectionStates(testInvocationContext(), "p1")
	require.NoError(t, err)
	assert.NotContains(t, discovered, "p1")
	require.Empty(t, started)

	close(release)
	require.Eventually(t, func() bool { return len(stillReading(t, ctrl)) == 0 }, callTimeout, 5*time.Millisecond)
	assert.Len(t, heldList(t, ctrl, "p1"), 1)
	select {
	case id := <-started:
		assert.Equal(t, "c1", id)
	case <-time.After(callTimeout):
		t.Fatal("the connection that connects with its plugin was not started")
	}
}

// A plugin whose first list will not come is not said to be at it for good.
func TestAPluginWhoseFirstListFailsIsNotReadingAnyMore(t *testing.T) {
	ctrl, _, release := startedListing(t, nil, errors.New("no list"))
	assert.Equal(t, []string{"p1"}, stillReading(t, ctrl))
	close(release)
	require.Eventually(t, func() bool { return len(stillReading(t, ctrl)) == 0 }, callTimeout, 5*time.Millisecond)
}

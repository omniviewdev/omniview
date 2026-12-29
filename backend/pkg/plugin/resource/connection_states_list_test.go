package resource

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// loadingPlugin is the plugin "loading", which the host lists with the connections one and two, both running, beside the
// plugin "other". Each of its loads takes `takes` and then answers `loaded`, or fails where that is nil. Like the SDK, it
// answers NOT_FOUND for a connection that a load dropped, and goes on running what it had where a load failed.
type loadingPlugin struct {
	ctrl   *controller
	events func() int

	mu    sync.Mutex
	asked []string
}

func newLoadingPlugin(t *testing.T, takes time.Duration, loaded []types.Connection) *loadingPlugin {
	t.Helper()
	ctrl, emitter := newTestControllerWithEmitter(t)
	plugin := &loadingPlugin{ctrl: ctrl, events: func() int { return emitter.CountEvents("loading/connection/sync") }}
	provider := &readinessTestProvider{mockProvider: connectionOverlayTestProvider()}
	provider.statusFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		plugin.mu.Lock()
		plugin.asked = append(plugin.asked, id)
		plugin.mu.Unlock()
		if loaded != nil && !slices.ContainsFunc(loaded, hasID(id)) {
			return types.ConnectionStatus{}, resourcev2.NewError("NOT_FOUND", "Connection was not loaded.")
		}
		return answersConnected(ctx, id)
	}
	list := func(context.Context) ([]types.Connection, error) { return slices.Clone(loaded), nil }
	provider.NativeConnectionsFunc, provider.ListConnectionsFunc = list, list
	provider.LoadConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
		time.Sleep(takes)
		if loaded == nil {
			return nil, errors.New("load failed")
		}
		return list(ctx)
	}
	registerMockPlugin(ctrl, "loading", provider)
	registerMockPlugin(ctrl, "other", &readinessTestProvider{mockProvider: connectionOverlayTestProvider(), statusFunc: answersConnected})
	for _, id := range []string{"loading", "other"} {
		ctrl.connections[id] = []types.Connection{{ID: "one", Name: "one"}, {ID: "two", Name: "two"}}
		takenToRun(ctrl, id, "one", "two")
	}
	return plugin
}

// load begins a load and returns once it is under way. The channel says how it ended.
func (p *loadingPlugin) load() <-chan error {
	ended := make(chan error, 1)
	go func() {
		_, err := p.ctrl.LoadConnections(testInvocationContext(), "loading")
		ended <- err
	}()
	synctest.Wait()
	return ended
}

func (p *loadingPlugin) askedOf() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.asked)
}

// A read that waits out a load that fails asks the plugin nothing of what the host does not list any more.
func TestAReadThatOutlastsAFailedLoadTellsNoConnectionConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plugin := newLoadingPlugin(t, 2*time.Second, nil)
		ended := plugin.load()

		states, err := plugin.ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.Error(t, <-ended)
		require.Empty(t, plugin.ctrl.getConnections("loading"))
		require.Len(t, states["loading"], 2)
		for _, state := range states["loading"] {
			require.Equal(t, types.ConnectionStatusUnknown, state.Readiness, state.Connection.ID)
			require.True(t, state.ListUnread, state.Connection.ID)
		}
		require.Empty(t, plugin.askedOf())
	})
}

// A connection that a load dropped while a window read costs no other row, of its plugin or of another.
func TestAConnectionDroppedDuringAReadCostsNoOtherRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plugin := newLoadingPlugin(t, 2*time.Second, []types.Connection{{ID: "two", Name: "two"}})
		ended := plugin.load()

		states, err := plugin.ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.NoError(t, <-ended)
		require.Len(t, states["other"], 2)
		for _, state := range states["other"] {
			require.Equal(t, types.ConnectionStatusConnected, state.Readiness, state.Connection.ID)
		}
		// The one that is gone has no row either: nothing would correct it.
		require.Len(t, states["loading"], 1)
		require.Equal(t, "two", states["loading"][0].Connection.ID)
		require.Equal(t, types.ConnectionStatusConnected, states["loading"][0].Readiness)
		require.Equal(t, []string{"two"}, plugin.askedOf())
	})
}

// The ask that follows a silent read asks the plugin nothing of a connection that is not listed, and has the windows
// read again once the change is over.
func TestTheAskAfterASilentReadLeavesOutAnUnlistedConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plugin := newLoadingPlugin(t, connectionReadTimeout+2*time.Second, nil)
		require.Error(t, <-plugin.load())
		ended := plugin.load()

		_, err := plugin.ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		told := plugin.events()
		require.Error(t, <-ended)
		time.Sleep(silenceFollowTimeout) // The clock of the bubble: the ask that follows is over.
		synctest.Wait()

		require.Empty(t, plugin.askedOf())
		require.Equal(t, told+1, plugin.events())
		states, err := plugin.ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.Len(t, states["loading"], 2)
		for _, state := range states["loading"] {
			require.Equal(t, types.ConnectionStatusUnknown, state.Readiness, state.Connection.ID)
		}
	})
}

// The rows of a list that could not be read cost a silent plugin no time of their own, however many they are.
func TestManyUnlistedRowsOfASilentPluginCostNoOtherPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		plugin := newLoadingPlugin(t, 2*connectionInventoryTimeout, nil)
		many := make([]types.Connection, 60)
		for i := range many {
			many[i] = types.Connection{ID: strconv.Itoa(i), Name: strconv.Itoa(i)}
		}
		plugin.ctrl.connections["loading"] = many
		require.Error(t, <-plugin.load())
		ended := plugin.load()

		states, err := plugin.ctrl.GetAllConnectionStates(testInvocationContext())
		require.NoError(t, err)
		require.Len(t, states["other"], 2)
		require.Len(t, states["loading"], len(many))
		for _, state := range states["loading"] {
			require.Equal(t, types.ConnectionStatusUnknown, state.Readiness, state.Connection.ID)
		}
		require.Error(t, <-ended)
	})
}

// connectionlessProvider is a plugin that has no connections.
type connectionlessProvider struct{ *mockProvider }

func (connectionlessProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{}, nil
}

// A read between the init and the start of a plugin without connections does not leave it out of every later answer.
func TestAReadBeforeAPluginStartsDoesNotForgetIt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctrl.OnPluginInit("plugin", defaultMeta())
	_, err := ctrl.DiscoverConnectionStates(testInvocationContext(), "plugin")
	require.NoError(t, err)

	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{
		Providers: map[string]interface{}{"resource": connectionlessProvider{&mockProvider{}}},
	})
	require.NoError(t, ctrl.OnPluginStart("plugin", defaultMeta(), backend))
	states, err := ctrl.GetAllConnectionStates(testInvocationContext())
	require.NoError(t, err)
	require.Contains(t, states, "plugin")
	require.Empty(t, states["plugin"])
}

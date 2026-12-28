package resource

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// hangingPlugins is a plugin "hung" and a plugin "other", each listing the connection "route", and both loaded.
func hangingPlugins(t *testing.T) (*controller, *mockProvider, *mockProvider) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	hung, other := lockScopeProvider("route"), lockScopeProvider("route")
	registerMockPlugin(ctrl, "hung", hung)
	registerMockPlugin(ctrl, "other", other)
	for _, plugin := range []string{"hung", "other"} {
		_, err := ctrl.LoadConnections(testInvocationContext(), plugin)
		require.NoError(t, err)
	}
	return ctrl, hung, other
}

// A plugin that does not answer what its connections are holds up nothing of another plugin.
func TestAPluginThatDoesNotListHoldsNoOtherPlugin(t *testing.T) {
	for name, hang := range map[string]func(*controller, *mockProvider, *providerHold) error{
		"at a load": func(ctrl *controller, hung *mockProvider, hold *providerHold) error {
			hung.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) {
				hold.wait(context.Background())
				return nil, nil
			}
			_, err := ctrl.LoadConnections(testInvocationContext(), "hung")
			return err
		},
		"at the list of its profiles": func(ctrl *controller, hung *mockProvider, hold *providerHold) error {
			hung.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) {
				hold.wait(context.Background())
				return nil, nil
			}
			_, err := ctrl.ListConnectionProfiles(testInvocationContext(), "hung")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, hung, other := hangingPlugins(t)
			scope := newCallScope(t)
			hold := scope.hold("listing")
			held := scope.goCall(func() error { return hang(ctrl, hung, hold) })
			awaitSignal(t, hold.entered, "the plugin to be asked")

			for _, operation := range []struct {
				name string
				call func() error
			}{
				{"StartConnection", startCall(ctrl, "other", "route")},
				{"StopConnection", stopCall(ctrl, "other", "route")},
				{"LoadConnections", func() error { _, err := ctrl.LoadConnections(testInvocationContext(), "other"); return err }},
				{"ListConnectionProfiles", func() error { _, err := ctrl.ListConnectionProfiles(testInvocationContext(), "other"); return err }},
				{"SaveConnectionProfile", saveCall(ctrl, "other", profileTestConnection("route", "changed"))},
				{"a watched list", func() error {
					_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "other", other, ctrl.plugins["other"])
					return err
				}},
				{"RemoveConnection", func() error { return ctrl.RemoveConnection(testInvocationContext(), "other", "route") }},
			} {
				require.NoError(t, awaitDone(t, scope.goCall(operation.call), operation.name+" of the other plugin"))
			}
			requireStillWaiting(t, held, "the plugin that does not answer")
		})
	}
}

// Its own starts wait for the list it has not given, no longer than their callers do.
func TestAStartOfAPluginThatDoesNotListEndsWithItsCaller(t *testing.T) {
	ctrl, hung, _ := hangingPlugins(t)
	scope := newCallScope(t)
	hold := scope.hold("listing")
	hung.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		hold.wait(context.Background())
		return nil, nil
	}
	load := scope.goCall(func() error { _, err := ctrl.LoadConnections(testInvocationContext(), "hung"); return err })
	awaitSignal(t, hold.entered, "the plugin to be asked")

	ctx, cancel := context.WithTimeout(testInvocationContext(), 50*time.Millisecond)
	defer cancel()
	start := scope.goCall(func() error { _, err := ctrl.StartConnection(ctx, "hung", "route"); return err })
	require.ErrorIs(t, awaitDone(t, start, "a start with a deadline"), context.DeadlineExceeded)
	requireStillWaiting(t, load, "the load")
}

// A list that the host gives up waiting for says nothing about what the plugin lists: the one that the host holds stays,
// and what waited for the plugin goes on.
func TestAListThatDoesNotComeInTimeKeepsTheOneHeld(t *testing.T) {
	never := func(entered chan<- struct{}) func(context.Context) ([]types.Connection, error) {
		var once sync.Once
		return func(ctx context.Context) ([]types.Connection, error) {
			once.Do(func() { close(entered) })
			<-ctx.Done()
			return nil, ctx.Err()
		}
	}
	for name, list := range map[string]func(*controller, *mockProvider, chan<- struct{}) error{
		"at a load": func(ctrl *controller, hung *mockProvider, entered chan<- struct{}) error {
			hung.LoadConnectionsFunc = never(entered)
			_, err := ctrl.LoadConnections(testInvocationContext(), "hung")
			return err
		},
		"at the replay of the saved profiles": func(ctrl *controller, hung *mockProvider, entered chan<- struct{}) error {
			hung.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) {
				return []types.Connection{profileTestConnection("route", "endpoint")}, nil
			}
			hung.NativeConnectionsFunc = never(entered)
			_, err := ctrl.LoadConnections(testInvocationContext(), "hung")
			return err
		},
		"at a watched change": func(ctrl *controller, hung *mockProvider, entered chan<- struct{}) error {
			hung.ListConnectionsFunc = never(entered)
			_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "hung", hung, ctrl.plugins["hung"])
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, hung, _ := hangingPlugins(t)
			ctrl.profiles.listingWait = 100 * time.Millisecond
			scope := newCallScope(t)
			entered := make(chan struct{})
			// The start is held inside the plugin, so that the list is read before its answer is in it.
			hold := scope.hold("start")
			connect := hung.StartConnectionFunc
			hung.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
				hold.wait(context.Background())
				return connect(ctx, id)
			}
			listing := scope.goCall(func() error { return list(ctrl, hung, entered) })
			awaitSignal(t, entered, "the plugin to be asked")
			start := scope.goCall(startCall(ctrl, "hung", "route"))

			require.Equal(t, "TIMEOUT", resourcev2.ErrorCode(awaitDone(t, listing, "the listing")))
			awaitSignal(t, hold.entered, "the start that waited behind the listing to reach the plugin")
			require.Equal(t, "endpoint", cachedConnection(t, ctrl, "hung", "route").Data["endpoint"])
			hold.releaseRPC()
			require.NoError(t, awaitDone(t, start, "the start"))
		})
	}
}

// What a process answers after it was replaced is not taken: it retires no route of the process that replaced it.
func TestTheLateListOfAReplacedProcessIsNotTaken(t *testing.T) {
	ctrl, hung, _ := hangingPlugins(t)
	scope := newCallScope(t)
	hold := scope.hold("listing")
	hung.LoadConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		hold.wait(context.Background())
		return []types.Connection{profileTestConnection("route", "moved"), profileTestConnection("late", "endpoint")}, nil
	}
	load := scope.goCall(func() error { _, err := ctrl.LoadConnections(testInvocationContext(), "hung"); return err })
	awaitSignal(t, hold.entered, "the plugin to be asked")

	registerMockPlugin(ctrl, "hung", lockScopeProvider("route"))
	epochs := func() uint64 {
		ctrl.pluginsMu.RLock()
		defer ctrl.pluginsMu.RUnlock()
		return ctrl.plugins["hung"].sourceEpoch["route"]
	}
	before := epochs()
	hold.releaseRPC()

	require.Error(t, awaitDone(t, load, "the load of the replaced process"))
	require.Equal(t, before, epochs(), "the source of the new process was retired")
	require.Equal(t, "endpoint", cachedConnection(t, ctrl, "hung", "route").Data["endpoint"])
}

type closingProvider struct {
	*mockProvider
	close func()
}

func (p closingProvider) Close() error {
	p.close()
	return nil
}

// A plugin that does not answer the close of its source holds up the stop of no other plugin.
func TestAPluginThatDoesNotCloseHoldsNoOtherPlugin(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	scope := newCallScope(t)
	hold := scope.hold("close")
	registerMockPlugin(ctrl, "hung", closingProvider{mockProvider: &mockProvider{}, close: func() { hold.wait(context.Background()) }})
	registerMockPlugin(ctrl, "other", &mockProvider{})
	stopping := scope.goCall(func() error { return ctrl.OnPluginStop("hung", defaultMeta()) })
	awaitSignal(t, hold.entered, "the close of the source")

	require.NoError(t, awaitDone(t, scope.goCall(func() error { return ctrl.OnPluginStop("other", defaultMeta()) }), "the stop of the other plugin"))
	requireStillWaiting(t, stopping, "the stop that closes")
}

// What the controller keeps of the list of each plugin is read for one while it is written for another.
func TestWhatIsKeptOfOnePluginIsReadWhileAnotherIsListed(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "listing", lockScopeProvider("route"))
	registerMockPlugin(ctrl, "watched", lockScopeProvider("route"))
	listed := make(chan struct{})
	go func() {
		defer close(listed)
		for range 200 {
			_, err := ctrl.LoadConnections(testInvocationContext(), "listing")
			assert.NoError(t, err)
		}
	}()
	for {
		ctrl.watchedNative(testInvocationContext(), "watched")
		select {
		case <-listed:
			return
		default:
		}
	}
}

// The first lists of many plugins are published beside each other, as they are when the host starts.
func TestTheFirstListsOfManyPluginsArePublishedBesideEachOther(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var wg sync.WaitGroup
	for i := range 50 {
		plugin := "plugin-" + strconv.Itoa(i)
		registerMockPlugin(ctrl, plugin, lockScopeProvider("route"))
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := ctrl.LoadConnections(testInvocationContext(), plugin)
			assert.NoError(t, err)
		}()
	}
	wg.Wait()
}

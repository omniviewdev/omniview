package resource

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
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
			ctrl.profileLocks.listingWait = 100 * time.Millisecond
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
		_, err := ctrl.watchedNative(testInvocationContext(), "watched")
		require.NoError(t, err)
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

// slowFirst is a list that does not come the first times it is asked for, and then comes.
func slowFirst(times int32, listed ...types.Connection) func(context.Context) ([]types.Connection, error) {
	var asked atomic.Int32
	return func(ctx context.Context) ([]types.Connection, error) {
		if asked.Add(1) <= times {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return listed, nil
	}
}

func heldList(t *testing.T, ctrl *controller, pluginID string) []string {
	t.Helper()
	listed, err := ctrl.ListConnections(testInvocationContext(), pluginID)
	require.NoError(t, err)
	out := make([]string, len(listed))
	for i, connection := range listed {
		out[i] = fmt.Sprint(connection.ID, " ", connection.Data["endpoint"])
	}
	return out
}

// A plugin that is told the deadline can report it before the host's own timer has fired: it is given up all the same.
func TestADeadlineThatThePluginReportsFirstIsAGiveUp(t *testing.T) {
	locks := &profileLocks{listingWait: 2 * time.Millisecond}
	for range 200 {
		_, err := locks.listing(locks.budgeted(context.Background()), func(ctx context.Context) ([]types.Connection, error) {
			deadline, _ := ctx.Deadline()
			for time.Now().Before(deadline) {
				runtime.Gosched()
			}
			return nil, context.DeadlineExceeded
		})
		require.Same(t, errListingTimeout, err)
	}
}

// The reads of one transaction wait for their plugin no longer than one of them may.
func TestTheReadsOfATransactionShareOneWait(t *testing.T) {
	locks := &profileLocks{listingWait: 200 * time.Millisecond}
	ctx := locks.budgeted(context.Background())
	slow := func(ctx context.Context) ([]types.Connection, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(150 * time.Millisecond):
			return nil, nil
		}
	}
	_, err := locks.listing(ctx, slow)
	require.NoError(t, err)
	_, err = locks.listing(ctx, slow)
	require.Same(t, errListingTimeout, err)
}

// What a transaction retired before it gave up waiting is put back: the host lists what it listed.
func TestAGiveUpPutsBackWhatTheTransactionRetired(t *testing.T) {
	never := func(ctx context.Context) ([]types.Connection, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	moved := []types.Connection{profileTestConnection("route", "moved")}
	answers := func(context.Context) ([]types.Connection, error) { return moved, nil }
	// then is a list that comes the first time and never again.
	then := func(listed []types.Connection) func(context.Context) ([]types.Connection, error) {
		var asked atomic.Int32
		return func(ctx context.Context) ([]types.Connection, error) {
			if asked.Add(1) == 1 {
				return listed, nil
			}
			return never(ctx)
		}
	}
	for name, give := range map[string]func(*controller, *mockProvider) string{
		"at the replay of a load that moved it": func(ctrl *controller, hung *mockProvider) string {
			hung.LoadConnectionsFunc = answers
			hung.NativeConnectionsFunc = never
			_, err := ctrl.LoadConnections(testInvocationContext(), "hung")
			return resourcev2.ErrorCode(err)
		},
		"at a watched change that moved it": func(ctrl *controller, hung *mockProvider) string {
			generation := ctrl.plugins["hung"]
			generation.features = resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureConnections, resourcev2.FeatureConnectionFormerIDs, resourcev2.FeatureConnectionOverlay}}
			generation.featuresReady = true
			generation.laid = nil // The saved profiles are laid over the list anew, which retires the route before the list is read again.
			hung.NativeConnectionsFunc = answers
			hung.ListConnectionsFunc = then([]types.Connection{profileTestConnection("route", "endpoint")})
			_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "hung", hung, generation)
			return resourcev2.ErrorCode(err)
		},
		"at a save that its caller gives up while the overlay hangs": func(ctrl *controller, hung *mockProvider) string {
			hung.ApplyConnectionOverlayFunc = func(ctx context.Context, _ resourcev2.ConnectionOverlay) error {
				<-ctx.Done()
				return ctx.Err()
			}
			ctx, cancel := context.WithTimeout(testInvocationContext(), 100*time.Millisecond)
			defer cancel()
			_, err := ctrl.SaveConnectionProfile(ctx, "hung", profileTestConnection("route", "saved"), nil)
			return resourcev2.ErrorCode(err)
		},
		"at the list after a save": func(ctrl *controller, hung *mockProvider) string {
			hung.ListConnectionsFunc = then([]types.Connection{profileTestConnection("route", "endpoint")})
			_, err := ctrl.SaveConnectionProfile(testInvocationContext(), "hung", profileTestConnection("route", "saved"), nil)
			return resourcev2.ErrorCode(err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctrl, hung, _ := hangingPlugins(t)
			ctrl.profileLocks.listingWait = 100 * time.Millisecond
			code := give(ctrl, hung)
			require.Contains(t, []string{"TIMEOUT", "CONFLICT"}, code)
			require.Equal(t, []string{"route endpoint"}, heldList(t, ctrl, "hung"))
		})
	}
}

// A caller that gives up says nothing about what the plugin lists either.
func TestALoadThatItsCallerGivesUpKeepsTheList(t *testing.T) {
	ctrl, hung, _ := hangingPlugins(t)
	hung.LoadConnectionsFunc = slowFirst(1)
	ctx, cancel := context.WithTimeout(testInvocationContext(), 50*time.Millisecond)
	defer cancel()
	_, err := ctrl.LoadConnections(ctx, "hung")
	require.Error(t, err)
	require.Equal(t, []string{"route endpoint"}, heldList(t, ctrl, "hung"))
}

// Nothing else asks again for a list that did not come in time: the host does, and gives a plugin that is only slow longer.
func TestAListThatDidNotComeIsAskedAgain(t *testing.T) {
	// Longer than one wait, shorter than the next.
	slow := func(ctx context.Context) ([]types.Connection, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(150 * time.Millisecond):
			return []types.Connection{profileTestConnection("late", "endpoint")}, nil
		}
	}
	t.Run("at the start of the plugin", func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		ctrl.profileLocks.listingWait = 100 * time.Millisecond
		provider := integrationProvider("pods")
		provider.LoadConnectionsFunc = slow
		backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
		require.NoError(t, ctrl.OnPluginStart("p1", defaultMeta(), backend))
		t.Cleanup(func() { require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta())) })
		require.Eventually(t, func() bool { return len(ctrl.getConnections("p1")) == 1 }, callTimeout, 10*time.Millisecond)
	})
	t.Run("after a watched change", func(t *testing.T) {
		ctrl, hung, _ := hangingPlugins(t)
		ctrl.profileLocks.listingWait = 100 * time.Millisecond
		hung.ListConnectionsFunc = slow
		hung.WatchConnectionsFunc = func(ctx context.Context, stream chan<- []types.Connection) error {
			stream <- nil
			<-ctx.Done()
			return ctx.Err()
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			ctrl.listenForConnectionEvents(ctx, "hung", hung, ctrl.plugins["hung"])
		}()
		defer func() { cancel(); <-done }()
		require.Eventually(t, func() bool {
			listed := ctrl.getConnections("hung")
			return len(listed) == 1 && listed[0].ID == "late"
		}, callTimeout, 10*time.Millisecond)
	})
}

// A read of what the plugin lists itself that did not come says nothing: no list is published without it.
func TestAWatchedChangeWithoutThePluginsOwnListIsNotPublished(t *testing.T) {
	ctrl, hung, _ := hangingPlugins(t)
	ctrl.profileLocks.listingWait = 100 * time.Millisecond
	generation := ctrl.plugins["hung"]
	generation.features = resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureConnections, resourcev2.FeatureConnectionFormerIDs, resourcev2.FeatureConnectionOverlay}}
	generation.featuresReady = true
	var asked atomic.Int32
	native := hung.NativeConnectionsFunc
	hung.NativeConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
		if asked.Add(1) == 1 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return native(ctx)
	}
	_, err := ctrl.refreshWatchedConnections(testInvocationContext(), "hung", hung, generation)
	require.Equal(t, "TIMEOUT", resourcev2.ErrorCode(err))
}

// A change that is taken back waits for the plugin no longer than a listing does: the profile lock is held meanwhile.
func TestARollbackThatHangsIsGivenUp(t *testing.T) {
	ctrl, hung, _ := hangingPlugins(t)
	ctrl.profileLocks.listingWait = 100 * time.Millisecond
	var applied, listed atomic.Int32
	hung.ApplyConnectionOverlayFunc = func(ctx context.Context, _ resourcev2.ConnectionOverlay) error {
		if applied.Add(1) == 1 {
			return nil
		}
		<-ctx.Done()
		return ctx.Err()
	}
	hung.ListConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		if listed.Add(1) == 1 {
			return []types.Connection{profileTestConnection("route", "endpoint")}, nil
		}
		return nil, errors.New("no list")
	}
	scope := newCallScope(t)
	save := scope.goCall(saveCall(ctrl, "hung", profileTestConnection("route", "saved")))
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(awaitDone(t, save, "the save")))
}

// Nothing is left of an id that is no plugin's, however often it is asked for.
func TestAProfileLockIsGoneWithItsLastUser(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	for i := range 100 {
		id := "nobody-" + strconv.Itoa(i)
		_, _ = ctrl.StartConnection(testInvocationContext(), id, "route")
		_, _ = ctrl.ListConnectionProfiles(testInvocationContext(), id)
		_, _ = ctrl.LoadConnections(testInvocationContext(), id)
	}
	require.Empty(t, ctrl.profileLocks.of)
}

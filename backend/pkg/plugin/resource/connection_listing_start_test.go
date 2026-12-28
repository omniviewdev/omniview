package resource

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// startedListing starts a plugin "p1" whose first list is what listed answers when release is closed, and tells which
// connections were started. start is how the plugin is started; nil is OnPluginStart.
func startedListing(
	t *testing.T, listed []types.Connection, failure error,
	start func(*controller, string, config.PluginMeta, plugintypes.PluginBackend) error,
) (*controller, chan struct{}, chan string) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	ctrl.profiles.startWait = 20 * time.Millisecond
	release := make(chan struct{})
	provider, started := startsTold(integrationProvider("pods"))
	provider.LoadConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
		select {
		case <-release:
			return listed, failure
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if start == nil {
		start = (*controller).OnPluginStart
	}
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
	begun := time.Now()
	require.NoError(t, start(ctrl, "p1", defaultMeta(), backend))
	require.Less(t, time.Since(begun), listingTimeout/2, "the start waited the list out")
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta())) })
	return ctrl, release, started
}

// startsTold is provider with each connection start said on the channel.
func startsTold(provider *mockProvider) (*mockProvider, chan string) {
	started := make(chan string, 8)
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		started <- id
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected}, nil
	}
	return provider, started
}

// connectsItself is a connection "c1" that connects with its plugin.
func connectsItself() []types.Connection {
	return []types.Connection{{ID: "c1", Name: "one", Lifecycle: types.ConnectionLifecycle{AutoConnect: &types.ConnectionAutoConnect{
		Enabled: true, Triggers: []types.ConnectionAutoConnectTrigger{types.ConnectionAutoConnectTriggerPluginStart},
	}}}}
}

func requireStarted(t *testing.T, started <-chan string, within time.Duration) {
	t.Helper()
	select {
	case id := <-started:
		assert.Equal(t, "c1", id)
	case <-time.After(within):
		t.Fatal("the connection that connects with its plugin was not started")
	}
}

func stillReading(t *testing.T, ctrl *controller) []string {
	t.Helper()
	plugins, err := ctrl.ReadingConnections(testInvocationContext())
	require.NoError(t, err)
	return plugins
}

// The start of a plugin does not wait out a list that takes long, and what the host does with the list waits for it.
func TestAPluginRunsBeforeASlowFirstListHasCome(t *testing.T) {
	ctrl, release, started := startedListing(t, connectsItself(), nil, nil)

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
	requireStarted(t, started, callTimeout)
}

// A plugin whose first list will not come is not said to be at it for good.
func TestAPluginWhoseFirstListFailsIsNotReadingAnyMore(t *testing.T) {
	ctrl, release, _ := startedListing(t, nil, errors.New("no list"), nil)
	assert.Equal(t, []string{"p1"}, stillReading(t, ctrl))
	close(release)
	require.Eventually(t, func() bool { return len(stillReading(t, ctrl)) == 0 }, callTimeout, 5*time.Millisecond)
}

// A plugin started for another is connected to nothing by itself, until it is asked for itself: also while its first list is
// still read.
func TestAPromotedDependencyConnectsWithAListThatComesLater(t *testing.T) {
	for name, promoted := range map[string]bool{"asked for itself": true, "started for another alone": false} {
		t.Run(name, func(t *testing.T) {
			ctrl, release, started := startedListing(t, connectsItself(), nil, (*controller).OnPluginStartWithoutAutoConnect)
			if promoted {
				ctrl.PromoteDependencyStart("p1")
			}
			close(release)
			if promoted {
				requireStarted(t, started, callTimeout)
				return
			}
			require.Eventually(t, func() bool { return len(stillReading(t, ctrl)) == 0 }, callTimeout, 5*time.Millisecond)
			select {
			case <-started:
				t.Fatal("a plugin that was started for another connected by itself")
			case <-time.After(100 * time.Millisecond):
			}
		})
	}
}

// A list that a person's Refresh brought while the host pauses before it asks again ends the reading, and what waits for the
// first list runs then.
func TestAListHadByAnotherWayEndsTheReading(t *testing.T) {
	const wait = 2 * time.Second
	ctrl, _ := newTestControllerWithEmitter(t)
	ctrl.profiles.startWait, ctrl.profiles.listingWait = 20*time.Millisecond, wait
	provider, started := startsTold(integrationProvider("pods"))
	var asked atomic.Int32
	gaveUp := make(chan struct{})
	provider.LoadConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
		if asked.Add(1) == 1 {
			<-ctx.Done()
			close(gaveUp)
			return nil, ctx.Err()
		}
		return connectsItself(), nil
	}
	backend := plugintypes.NewInProcessBackend(plugintypes.InProcessBackendConfig{Providers: map[string]interface{}{"resource": provider}})
	require.NoError(t, ctrl.OnPluginStart("p1", defaultMeta(), backend))
	t.Cleanup(func() { require.NoError(t, ctrl.OnPluginStop("p1", defaultMeta())) })
	<-gaveUp

	_, err := ctrl.LoadConnections(testInvocationContext(), "p1")
	require.NoError(t, err)
	assert.Empty(t, stillReading(t, ctrl))
	requireStarted(t, started, wait*3/4) // Before the pause is over.
}

// What follows the first list runs beside a stop of the plugin. Where the generation has ended, its list is gone with it, and
// that says nothing of the connections the host owes a start, or holds.
func TestWhatFollowsAListForgetsNothingOfAPluginThatStopped(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	generation := &pluginState{ctx: ended}
	ctrl.comebacks.plugins = map[string]*comeback{"p1": {on: map[string]bool{"owed": true}}}
	ctrl.bringBack("p1", generation, []returning{{id: "owed", expected: ctrl.expectStart("p1", "owed", false)}}, 0)
	assert.Contains(t, ctrl.comebacks.plugins["p1"].on, "owed")
	assert.False(t, ctrl.FirstStartRuns("p1", "owed"), "nothing is said to be starting")

	ctrl.held.Store(heldConnection{"p1", "held"}, struct{}{})
	ctrl.holdStopped("p1", generation, []string{"held"})
	_, held := ctrl.held.Load(heldConnection{"p1", "held"})
	assert.True(t, held)
}

// A person's call does not wait for an ask that is given longer than any other has: the ask gives way, and is made again.
func TestAPatientAskGivesWayToWhoWantsTheLock(t *testing.T) {
	locks := &profileLocks{listingWait: 10 * time.Millisecond}
	ctx, stop := context.WithCancel(t.Context())
	var asks atomic.Int32
	holding := make(chan struct{}, 1)
	ended := make(chan error, 1)
	go func() {
		ended <- locks.askAgain(ctx, nil, func(ctx context.Context) error {
			lock, err := locks.take(ctx, "p1")
			if err != nil {
				return err
			}
			defer lock.release()
			asks.Add(1)
			select {
			case holding <- struct{}{}:
			default:
			}
			<-ctx.Done() // A plugin that does not answer, for as long as it is let.
			return ctx.Err()
		})
	}()
	<-holding

	waiting, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	lock, err := locks.take(waiting, "p1")
	require.NoError(t, err, "a person's call waited for the ask")
	lock.release()
	require.Eventually(t, func() bool { return asks.Load() >= 2 }, callTimeout, 5*time.Millisecond)
	stop()
	require.ErrorIs(t, <-ended, context.Canceled)
}

// An ask that gets the lock ahead of a person who waited before it did gives it up too.
func TestAPatientAskThatGetsTheLockAheadOfAWaiterGivesItUp(t *testing.T) {
	locks := &profileLocks{}
	holder, err := locks.take(t.Context(), "p1")
	require.NoError(t, err)
	queued := func(users int) {
		require.Eventually(t, func() bool {
			locks.mu.Lock()
			defer locks.mu.Unlock()
			return locks.of["p1"].users == users
		}, callTimeout, time.Millisecond)
		time.Sleep(20 * time.Millisecond) // From counted to waiting on the channel, which serves in that order.
	}
	asking, done := patiently(t.Context())
	defer done()
	go func() {
		lock, refused := locks.take(asking, "p1")
		if refused != nil {
			return
		}
		<-asking.Done()
		lock.release()
	}()
	queued(2)
	got := make(chan error, 1)
	go func() {
		waiting, cancel := context.WithTimeout(t.Context(), callTimeout)
		defer cancel()
		lock, refused := locks.take(waiting, "p1")
		if refused == nil {
			lock.release()
		}
		got <- refused
	}()
	// The one who waits came after the ask, so nothing told the ask of it while it did not hold the lock.
	queued(3)
	holder.release()
	require.NoError(t, <-got)
}

// A connection that did not come back because its login was refused keeps no refusal for the plugin that is installed after
// an uninstall under its id.
func TestAComebackRefusedAfterAnUninstallKeepsNoRefusal(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := lockScopeProvider("route")
	asked, release := make(chan struct{}), make(chan struct{})
	provider.StartConnectionFunc = func(context.Context, string) (types.ConnectionStatus, error) {
		close(asked)
		<-release
		return types.ConnectionStatus{Status: types.ConnectionStatusUnauthorized}, nil
	}
	registerMockPlugin(ctrl, "p1", provider)
	_, err := ctrl.LoadConnections(testInvocationContext(), "p1")
	require.NoError(t, err)
	done := make(chan struct{})
	generation := ctrl.plugins["p1"]
	go func() {
		defer close(done)
		ctrl.bringOneBack(context.Background(), "p1", generation, returning{id: "route", expected: ctrl.expectStart("p1", "route", false)})
	}()
	<-asked
	require.NoError(t, ctrl.OnPluginUninstalled("p1"))
	close(release)
	<-done
	assert.Empty(t, ctrl.refusedLogins["p1"])
}

// However often a person asks for something, an ask that is made again keeps its pace, and after a few times it keeps the lock
// to its end: a plugin that is only slow is heard.
func TestAnAskThatKeepsGivingWayIsMadeToItsEnd(t *testing.T) {
	locks := &profileLocks{listingWait: 5 * time.Millisecond}
	waits := make(chan time.Duration, 2*givesWay)
	answer := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		ended <- locks.askAgain(t.Context(), nil, func(ctx context.Context) error {
			lock, err := locks.take(ctx, "p1")
			if err != nil {
				return err
			}
			defer lock.release()
			waits <- locks.wait(ctx)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-answer:
				return nil
			}
		})
	}()
	person := func(patience time.Duration) error {
		waiting, cancel := context.WithTimeout(t.Context(), patience)
		defer cancel()
		lock, err := locks.take(waiting, "p1")
		if err == nil {
			lock.release()
		}
		return err
	}
	first := <-waits
	for range givesWay {
		require.NoError(t, person(callTimeout))
		assert.Equal(t, first, <-waits, "a give-way lengthened what comes next")
	}
	require.ErrorIs(t, person(50*time.Millisecond), context.DeadlineExceeded, "the ask gave way once more")
	close(answer)
	require.NoError(t, <-ended)
}

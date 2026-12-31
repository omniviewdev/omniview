package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// A load from inside a start of a connection of the plugin is refused at once, also while the first list is asked for: that
// ask waits for the very start.
func TestALoadFromInsideAStartDoesNotWaitForTheAskForTheFirstList(t *testing.T) {
	ctrl, _, p1 := lifecycleCallFixture(t)
	ctrl.profileLocks.listingWait = 100 * time.Millisecond
	state := ctrl.plugins["p1"]
	state.listed.Store(false)
	state.asking.Store(&firstList{over: make(chan struct{}), ranOut: false})
	var refused error
	p1.StartConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		_, refused = ctrl.LoadConnections(ctx, "p1")
		return lockScopeConnected(id), nil
	}
	require.NoError(t, startCall(ctrl, "p1", "lease")())
	requireReentryError(t, "a load from inside a start", refused)
}

// A stop that comes while the held list is read is no empty list.
func TestAStopWhileTheHeldListIsReadIsNoSuccess(t *testing.T) {
	ended, stop := context.WithCancel(t.Context())
	state := &pluginState{ctx: ended}
	state.listed.Store(true)
	_, err := state.firstListFor(t.Context(), time.Hour, nil, func() []types.Connection {
		stop()
		return nil
	})
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
}

// An ask that waits for the lock while another brings the list asks the plugin no more.
func TestAQueuedAskTakesAListThatAnotherBrought(t *testing.T) {
	const wait = 200 * time.Millisecond
	ctrl, _, _ := askedForAgain(t, wait)
	state := ctrl.plugins["p1"]
	provider, ok := state.provider.(*mockProvider)
	require.True(t, ok)
	holder, err := ctrl.profileLocks.take(t.Context(), "p1") // The ask gives way, and comes again after its pause.
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		ctrl.profileLocks.mu.Lock()
		defer ctrl.profileLocks.mu.Unlock()
		return ctrl.profileLocks.of["p1"].users == 2
	}, callTimeout, time.Millisecond, "the ask did not come again")
	var asked atomic.Int32
	list := provider.LoadConnectionsFunc
	provider.LoadConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
		asked.Add(1)
		return list(ctx)
	}
	require.NoError(t, ctrl.publishListedConnections(testInvocationContext(), "p1", state, nil, connectsItself()))
	holder.release()
	require.Eventually(t, func() bool { return len(stillReading(t, ctrl)) == 0 }, callTimeout, 5*time.Millisecond)
	assert.Never(t, func() bool { return asked.Load() != 0 }, wait, 5*time.Millisecond, "the plugin was asked again")
}

// A watched change that gives way after it retired a route puts back what it retired.
func TestAWatchedChangeThatGivesWayPutsBackWhatItRetired(t *testing.T) {
	ctrl, hung, _ := hangingPlugins(t)
	generation := ctrl.plugins["hung"]
	generation.features = resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureConnections, resourcev2.FeatureConnectionFormerIDs, resourcev2.FeatureConnectionOverlay}}
	generation.featuresReady = true
	generation.laid = nil // The saved profiles are laid over the list anew, which retires the route before the list is read again.
	hung.NativeConnectionsFunc = func(context.Context) ([]types.Connection, error) {
		return []types.Connection{profileTestConnection("route", "moved")}, nil
	}
	var asked atomic.Int32
	released := make(chan struct{})
	hung.ListConnectionsFunc = func(ctx context.Context) ([]types.Connection, error) {
		if asked.Add(1) == 1 {
			return []types.Connection{profileTestConnection("route", "endpoint")}, nil
		}
		go func() {
			defer close(released)
			if lock, err := ctrl.profileLocks.take(t.Context(), "hung"); err == nil {
				lock.release()
			}
		}()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	asking, done := patiently(testInvocationContext())
	defer done()
	_, err := ctrl.refreshWatchedConnections(asking, "hung", hung, generation)
	require.Error(t, err)
	<-released
	require.Equal(t, []string{"route endpoint"}, heldList(t, ctrl, "hung"))
}

// A death that is noted while the plugin of before is brought back keeps its pause.
func TestADeathDuringAComebackKeepsItsPause(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	// Two deaths are told apart by when they were, and the clock of Windows does not move between two calls made at once: each reading here is later than the one before.
	start, readings := time.Now(), atomic.Int64{}
	ctrl.health.now = func() time.Time { return start.Add(time.Duration(readings.Add(1)) * time.Second) }
	registerMockPlugin(ctrl, "p1", lockScopeProvider("route"))
	ctrl.PluginGone("p1", true)
	generation := ctrl.plugins["p1"]
	ctrl.comingBack("p1", generation)
	ctrl.PluginGone("p1", true) // Told before the generation is ended.
	ctrl.bringBack("p1", generation, nil, 0)
	ctrl.comebacks.mu.Lock()
	defer ctrl.comebacks.mu.Unlock()
	assert.True(t, ctrl.comebacks.plugins["p1"].afterDeath)
}

// A plugin that is replaced while its predecessor's connections are said to be held says nothing of them.
func TestAHoldOfAReplacedPluginSaysNothing(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", lockScopeProvider("route"))
	ctrl.connections["p1"] = []types.Connection{{ID: "route", Name: "route"}}
	generation := ctrl.plugins["p1"]
	ctrl.pluginsMu.Lock() // The hold has looked at its generation by the time it waits for this.
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctrl.holdStopped("p1", generation, []string{"route"})
	}()
	time.Sleep(50 * time.Millisecond)
	generation.cancel()
	ctrl.plugins["p1"] = &pluginState{ctx: t.Context()}
	ctrl.pluginsMu.Unlock()
	<-done
	ctrl.connsMu.RLock()
	defer ctrl.connsMu.RUnlock()
	assert.Empty(t, ctrl.startFailures["p1"])
}

// A stop ends the generation before it takes its rows and then the plugin: what gives up in between puts no row back.
func TestAListThatIsGivenUpDuringAStopPutsNoRowBack(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", lockScopeProvider("route"))
	generation := ctrl.plugins["p1"]
	held := []types.Connection{{ID: "route", Name: "route"}}
	generation.cancel()
	delete(ctrl.connections, "p1")
	ctrl.settleFailedList("p1", generation, true, held, held)
	assert.Empty(t, ctrl.connections["p1"])
}

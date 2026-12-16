package plugin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
)

func TestPhaseWatchTellsEverySubscriberUntilItStops(t *testing.T) {
	var watch phaseWatch
	var first, second int
	stopFirst := watch.subscribe(func() { first++ })
	watch.subscribe(func() { second++ })

	watch.notify()
	require.Equal(t, [2]int{1, 1}, [2]int{first, second})

	stopFirst()
	stopFirst()
	watch.notify()
	require.Equal(t, [2]int{1, 2}, [2]int{first, second}, "a subscriber that stopped is not told, and stopping twice does no harm")
}

func TestPhaseWatchHoldsNoLockWhileASubscriberIsTold(t *testing.T) {
	var watch phaseWatch
	var stop func()
	late := 0
	stop = watch.subscribe(func() {
		stop() // a subscriber that stops itself, and one that subscribes, in its own call
		watch.subscribe(func() { late++ })
	})

	watch.notify()
	require.Zero(t, late, "the subscriber that was added while the others were told is told of the next change")
	watch.notify()
	require.Equal(t, 1, late)
}

// What a plugin may borrow follows the phase of the plugins (BorrowedConnections reads which run), so a transition of any plugin's state machine tells the subscribers, and one that stopped is not told.
func TestAPluginsTransitionsTellThePhaseSubscribers(t *testing.T) {
	pm := &pluginManager{logger: testLogger(t), emitter: testNoopEmitter{}}
	sm := lifecycle.NewPluginStateMachine("lender", lifecycle.PhaseStarting)
	told := 0
	stop := pm.OnPluginPhaseChange(func() { told++ })
	pm.registerStateObserver("lender", sm)

	require.NoError(t, sm.TransitionTo(lifecycle.PhaseRunning, "started"))
	require.Equal(t, 1, told)
	sm.ForcePhase(lifecycle.PhaseStopped, "unloaded")
	require.Equal(t, 2, told)

	stop()
	sm.ForcePhase(lifecycle.PhaseRunning, "loaded again")
	require.Equal(t, 2, told)
}

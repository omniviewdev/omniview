package plugin

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

func TestPhaseWatchTellsEverySubscriberUntilItStops(t *testing.T) {
	var watch phaseWatch
	var first, second int
	stopFirst := watch.subscribe(func() { first++ })
	watch.subscribe(func() { second++ })

	watch.notify(testLogger(t))
	require.Equal(t, [2]int{1, 1}, [2]int{first, second})

	stopFirst()
	stopFirst()
	watch.notify(testLogger(t))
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

	watch.notify(testLogger(t))
	require.Zero(t, late, "the subscriber that was added while the others were told is told of the next change")
	watch.notify(testLogger(t))
	require.Equal(t, 1, late)
}

func TestPhaseWatchCanReadManagerAndPhaseDuringCrashAndQuarantine(t *testing.T) {
	hc, pm := newTestHealthChecker(t)
	pm.healthChecker = hc
	const id = "lender"
	record := plugintypes.NewPluginRecord(id, config.PluginMeta{ID: id}, lifecycle.PhaseRunning)
	pm.records[id] = record
	pm.registerStateObserver(id, record.StateMachine)
	hc.crashBudgets[id] = &crashBudget{count: maxTotalCrashes, windowStart: time.Now()}

	var phases []lifecycle.PluginPhase
	pm.OnPluginPhaseChange(func() {
		meta, err := pm.GetPluginMeta(id)
		if err != nil || meta.ID != id {
			t.Errorf("cannot read plugin during transition: %v, %v", meta, err)
		}
		_ = hc.IsInCrashCycle(id)
		phases = append(phases, record.StateMachine.Phase())
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		pm.handleProbedCrash(id, record, nil)
	}()
	select {
	case <-done:
		require.Equal(t, []lifecycle.PluginPhase{lifecycle.PhaseRecovering, lifecycle.PhaseFailed}, phases)
	case <-time.After(2 * time.Second):
		t.Fatal("phase observer blocked reading the plugin that changed")
	}
}

func TestPhaseWatchIsolatesPanickingSubscriber(t *testing.T) {
	pm := joined(&pluginManager{emitter: testNoopEmitter{}})
	sink := installRecordingLogger(pm)
	sm := lifecycle.NewPluginStateMachine("lender", lifecycle.PhaseStarting)
	pm.registerStateObserver("lender", sm)
	var calls int
	pm.OnPluginPhaseChange(func() { panic("private observer detail") })
	pm.OnPluginPhaseChange(func() { calls++ })

	notice, err := sm.CollectTransition(lifecycle.PhaseRunning, "started")
	require.NoError(t, err)
	notice.Notify()
	require.Equal(t, 1, calls)
	require.Equal(t, lifecycle.PhaseRunning, sm.Phase())
	records := sink.Records()
	require.Len(t, records, 1)
	require.Equal(t, "plugin phase observer panicked", records[0].Message)
}

// What a plugin may borrow follows the phase of the plugins (BorrowedConnections reads which run), so a transition of any plugin's state machine tells the subscribers, and one that stopped is not told.
func TestAPluginsTransitionsTellThePhaseSubscribers(t *testing.T) {
	pm := joined(&pluginManager{logger: testLogger(t), emitter: testNoopEmitter{}})
	sm := lifecycle.NewPluginStateMachine("lender", lifecycle.PhaseStarting)
	told := 0
	stop := pm.OnPluginPhaseChange(func() { told++ })
	pm.registerStateObserver("lender", sm)

	notice, err := sm.CollectTransition(lifecycle.PhaseRunning, "started")
	require.NoError(t, err)
	notice.Notify()
	require.Equal(t, 1, told)
	sm.ForcePhase(lifecycle.PhaseStopped, "unloaded")
	require.Equal(t, 2, told)

	stop()
	sm.ForcePhase(lifecycle.PhaseRunning, "loaded again")
	require.Equal(t, 2, told)
}

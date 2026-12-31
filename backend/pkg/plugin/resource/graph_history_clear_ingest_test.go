package resource

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a clearing does to the connections that record the history: their sources end and reset what they wrote before the history is
// asked for the instant, nothing reads the history or is written into it until it is done, and then every connection that records it
// lists again, which is the first of what the history holds from then on.

// clearingHistory is the history the connections share, which also clears: it forgets what it kept and says it is done, and writes down
// what its sink held when it was asked to.
type clearingHistory struct {
	*sharedHistory
	cmu     sync.Mutex
	asked   []graphhistory.ClearRequest
	atClear []ingestFrame
	// entered says of which type a snapshot began, so that a test knows a listing is under way.
	entered chan string
}

func (h *clearingHistory) BeginSnapshot(population graphhistory.Population) error {
	select {
	case h.entered <- population.Type:
	default:
	}
	return h.sharedHistory.BeginSnapshot(population)
}

func (h *clearingHistory) Clear(_ context.Context, request graphhistory.ClearRequest) (graphhistory.ClearResult, error) {
	h.cmu.Lock()
	h.asked = append(h.asked, request)
	h.atClear = h.sink.all()
	h.cmu.Unlock()
	h.mu.Lock()
	removed := len(h.nodes)
	clear(h.nodes)
	h.links = nil
	h.mu.Unlock()
	return graphhistory.ClearResult{Removed: removed, More: false, Before: clearedInstant}, nil
}

func (h *clearingHistory) clearRequests() []graphhistory.ClearRequest {
	h.cmu.Lock()
	defer h.cmu.Unlock()
	return append([]graphhistory.ClearRequest(nil), h.asked...)
}

func (h *clearingHistory) framesAtClear() []ingestFrame {
	h.cmu.Lock()
	defer h.cmu.Unlock()
	return append([]ingestFrame(nil), h.atClear...)
}

// clearReachRig is the reach rig over a history that clears, with a record of the host in a state root of the test.
type clearReachRig struct {
	*reachRig
	history *clearingHistory
	details *GraphHistoryDetailsRecord
}

func newClearReachRig(t *testing.T, root *appstate.ScopedRoot) *clearReachRig {
	t.Helper()
	rig := newReachRig(t, resourcev2.QueryScope{})
	history := &clearingHistory{sharedHistory: rig.history, entered: make(chan string, 64)}
	rig.ingest = newGraphIngest(rig.ctrl, history, rig.settings, logging.NewNop(), rig.clock)
	rig.ctrl.graphIngest.Store(rig.ingest)
	details := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	rig.ingest.details = details
	admission := NewGraphHistoryAdmission(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		invocation.NewScope(invocation.KindWindow), ingestAdmitAll(), rig.settings, rig.ingest, logging.NewNop())
	policy := access.New(rig.ingest)
	rig.service, rig.admin = NewGraphQueryService(admission, NewGraphHub(history, admission, policy, nil), policy, nil), adminOver(admission, history, nil)
	return &clearReachRig{reachRig: rig, history: history, details: details}
}

// listsAgain makes the plugin answer the sessions of a connection that opened with a listing of a node and a pod of the names it is given.
func (r *clearReachRig) listsAgain(t *testing.T, connection, node, pod string) {
	t.Helper()
	nodes, pods := r.session(t, connection, "nodes"), r.session(t, connection, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, node, "uid-"+node, map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, pod, "uid-"+pod, ingestNodeName(node), nil))
}

// opened says whether the plugin was asked for a session since the last call.
func (r *clearReachRig) opened() bool {
	select {
	case open := <-r.provider.opens:
		r.sessions[open.request.Target.Route.Connection+"/"+open.request.Target.Type] = open
		return true
	default:
		return false
	}
}

// state is what the record holds of the clearing of a history.
func (r *clearReachRig) state(t *testing.T, environment graphhistory.Environment) detailsClear {
	t.Helper()
	held, found := clearStateOf(r.details, environment)
	require.True(t, found, "the record holds the clearing")
	return held
}

func TestAClearingEndsEverySourceThatRecordsTheHistoryAndNothingReadsOrWritesItUntilItIsDoneAndThenEveryConnectionListsAgain(t *testing.T) {
	rig := newClearReachRig(t, appstate.NewTestService(t).RootDir())
	rig.recordFull(t)
	rig.ingest.connectionReady("p1", reachRestricted)
	rig.listsAgain(t, reachRestricted, "node-1", "pod-1")
	rig.listed(t, "pods", 2)
	rig.observes(t, reachFull, "pods")
	rig.observes(t, reachRestricted, "pods")
	require.NoError(t, rig.reads(reachFull)["find"](), "the control: the history is read before the choice")
	before := rig.ingest.recording("p1", reachFull)
	require.True(t, before.Environment)
	require.Empty(t, before.Cleared)
	require.False(t, before.Clearing)
	ctx := context.Background()

	answer, err := rig.admin.ClearHistory(ctx, clearRequestOf("p1", reachFull, "p1/"+reachRestricted))

	require.NoError(t, err)
	require.Equal(t, GraphHistoryClearing, answer.State)
	// At once, and for both connections: nothing reads the history, and the window is told when it was chosen.
	reads := rig.history.readCount()
	for _, connection := range []string{reachFull, reachRestricted} {
		for name, read := range rig.reads(connection) {
			require.Error(t, read(), connection+": "+name)
		}
		recording := rig.ingest.recording("p1", connection)
		assert.False(t, recording.Environment, connection+": the history is not there to read")
		assert.NotEmpty(t, recording.Cleared, connection+": and the window is told the instant the person chose")
		assert.True(t, recording.Clearing, connection+": it is being cleared, which is not what a history that is starting says")
		for _, recorded := range recording.Types {
			assert.Equal(t, GraphHistoryTypeStarting, recorded.State, connection+": "+recorded.Type)
		}
	}
	assert.Equal(t, reads, rig.history.readCount(), "no read reached the history")

	// Every source of the history ends, the last of each type resets it as stopped, and none begins while the history is being cleared.
	require.Eventually(t, func() bool {
		return len(rig.history.sink.of("reset", "pods")) == 1 && len(rig.history.sink.of("reset", "nodes")) == 1
	}, 10*time.Second, time.Millisecond, "the types of the history are reset")
	for _, typ := range []string{"nodes", "pods"} {
		for _, frame := range rig.history.sink.of("reset", typ) {
			assert.Equal(t, graphhistory.ResetStopped, frame.reason, typ)
		}
	}
	settled := len(rig.history.sink.all())
	require.Never(t, func() bool { return len(rig.history.sink.all()) != settled || rig.opened() }, 200*time.Millisecond, 5*time.Millisecond, "nothing is written into the history, and no session is opened for it, while it is being cleared")

	again := rig.admin.maintainClears(ctx)

	assert.False(t, again)
	require.Len(t, rig.history.clearRequests(), 1)
	assert.Equal(t, graphhistory.Environment("env-1"), rig.history.clearRequests()[0].Environment)
	assert.Empty(t, rig.history.clearRequests()[0].Before, "the history names the instant")
	held := rig.state(t, "env-1")
	assert.Equal(t, GraphHistoryCleared, held.State)
	assert.Equal(t, clearedInstant, held.Before)
	assert.Positive(t, held.Removed)

	// Every connection that records the history lists it again: that listing is the first of what it holds from then on.
	rig.listsAgain(t, reachFull, "node-2", "pod-2")
	rig.listsAgain(t, reachRestricted, "node-2", "pod-2")
	rig.listed(t, "pods", 4)
	rig.observes(t, reachFull, "pods")
	rig.observes(t, reachRestricted, "pods")
	require.NoError(t, rig.reads(reachFull)["find"](), "the history is read again")
	after := rig.ingest.recording("p1", reachFull)
	assert.True(t, after.Environment)
	assert.NotEmpty(t, after.Cleared, "and the window that drew what the history held before is told that it holds what was recorded since")
	assert.False(t, after.Clearing, "and it is not being cleared any more")
	assert.Empty(t, before.Cleared, "the control: nothing was chosen when the window first asked")
}

func TestAListingThatWasUnderWayWhenTheChoiceWasMadeIsResetBeforeTheHistoryNamesTheInstantAndTheClearingWaitsForIt(t *testing.T) {
	rig := newClearReachRig(t, appstate.NewTestService(t).RootDir())
	rig.ingest.connectionReady("p1", reachFull)
	nodes, pods := rig.session(t, reachFull, "nodes"), rig.session(t, reachFull, "pods")
	release := rig.history.hold("pods")
	defer release()
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "uid-n1", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-p1", ingestNodeName("node-1"), nil))
	require.Eventually(t, func() bool {
		for {
			select {
			case entered := <-rig.history.entered:
				if entered == "pods" {
					return true
				}
			default:
				return false
			}
		}
	}, 10*time.Second, time.Millisecond, "the listing of the pods began and waits in the history")
	ctx := context.Background()
	_, err := rig.admin.ClearHistory(ctx, clearRequestOf("p1", reachFull))
	require.NoError(t, err)

	done := make(chan bool, 1)
	go func() { done <- rig.admin.maintainClears(ctx) }()

	select {
	case <-done:
		t.Fatal("the clearing went on while a source that writes into the history was still under way")
	case <-time.After(200 * time.Millisecond):
	}
	assert.Empty(t, rig.history.clearRequests(), "the history was not asked to clear before the source ended")
	release()
	select {
	case again := <-done:
		assert.False(t, again)
	case <-time.After(10 * time.Second):
		t.Fatal("the clearing did not end")
	}
	at := rig.history.framesAtClear()
	begins, resets := 0, 0
	for _, frame := range at {
		if frame.population.Type != "pods" {
			continue
		}
		switch frame.kind {
		case "begin":
			begins++
		case "reset":
			resets++
			assert.Equal(t, graphhistory.ResetStopped, frame.reason)
		}
	}
	assert.Equal(t, begins, resets, "every listing that began before the instant was reset before it: nothing a source wrote is left to be written after")
	assert.Equal(t, GraphHistoryCleared, rig.state(t, "env-1").State)
}

func TestAClearingThatARestartCutHoldsTheSourcesOfItsHistoryOffUntilTheLoopHasDoneItAndTheyListAgain(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	first := newClearReachRig(t, root)
	first.recordFull(t)
	first.observes(t, reachFull, "pods")
	_, err := first.admin.ClearHistory(context.Background(), clearRequestOf("p1", reachFull))
	require.NoError(t, err)

	// The host starts again: its record says the history is being cleared, and the connection that recorded it connects.
	second := newClearReachRig(t, root)
	second.ingest.connectionReady("p1", reachFull)

	require.Never(t, second.opened, 200*time.Millisecond, 5*time.Millisecond, "a connection of a history that a clearing holds does not start its sources")
	recording := second.ingest.recording("p1", reachFull)
	assert.False(t, recording.Environment)
	assert.NotEmpty(t, recording.Cleared)
	assert.Zero(t, second.history.readCount())

	assert.False(t, second.admin.maintainClears(context.Background()), "the loop looks, and does it")

	require.Len(t, second.history.clearRequests(), 1)
	assert.Equal(t, GraphHistoryCleared, second.state(t, "env-1").State)
	second.listsAgain(t, reachFull, "node-2", "pod-2")
	second.listed(t, "pods", 1)
	second.observes(t, reachFull, "pods")
	assert.True(t, second.ingest.recording("p1", reachFull).Environment, "and the sources list the connection again")
}

func TestADecisionThatPlannedBeforeTheChoiceRegistersNoSourceForTheHistoryWhenItFindsItClosed(t *testing.T) {
	rig := newClearReachRig(t, appstate.NewTestService(t).RootDir())
	rig.recordFull(t)
	rig.observes(t, reachFull, "pods")
	held := rig.ingest.connection("p1", reachFull)
	require.NotNil(t, held)
	held.mu.Lock()
	plan, handles := held.plan, held.handles
	held.mu.Unlock()
	require.NotEmpty(t, plan.types)
	_, err := rig.admin.ClearHistory(context.Background(), clearRequestOf("p1", reachFull))
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(held.running()) == 0 }, 10*time.Second, time.Millisecond, "the choice ended every source of the history")

	// The decision that was under way read its plan before the choice, and registers its sources now.
	held.sync(plan, handles)

	assert.Empty(t, held.running(), "a source of a history that is being cleared is not registered, so that nothing can write into it")
}

// The switch is what counts, not when the decision was begun: one that planned while the connection was recorded, and waited for its
// plugin until the person turned the recording off, registers nothing.
func TestADecisionThatPlannedBeforeTheRecordingWasTurnedOffRegistersNoSource(t *testing.T) {
	rig := newClearReachRig(t, appstate.NewTestService(t).RootDir())
	rig.recordFull(t)
	rig.observes(t, reachFull, "pods")
	held := rig.ingest.connection("p1", reachFull)
	require.NotNil(t, held)
	held.mu.Lock()
	plan, handles := held.plan, held.handles
	held.mu.Unlock()
	require.NotEmpty(t, plan.types)
	rig.settings.enabled.Store(false)
	rig.ingest.SettingsChanged()
	require.Eventually(t, func() bool { return len(held.running()) == 0 }, 10*time.Second, time.Millisecond, "the switch ended every source")

	held.sync(plan, handles)

	assert.Empty(t, held.running())
}

// A decision that waited for its plugin asks the switch again: nothing of a connection that is not recorded any more is named to the history or noted by the host.
func TestADecisionThatWaitedForItsPluginNamesNothingOnceTheRecordingIsOff(t *testing.T) {
	rig := newClearReachRig(t, appstate.NewTestService(t).RootDir())
	plugin := rig.slowsDown(t)
	plugin.hold.Store(true)
	rig.ingest.connectionReady("p1", reachFull)
	plugin.waiting(t)
	rig.settings.enabled.Store(false)
	rig.ingest.SettingsChanged()

	plugin.answer()

	held := rig.ingest.connection("p1", reachFull)
	require.Eventually(t, held.planned.Load, 10*time.Second, time.Millisecond, "the decision ended")
	rig.history.sink.mu.Lock()
	named := len(rig.history.sink.ensured)
	rig.history.sink.mu.Unlock()
	assert.Zero(t, named, "no environment is named to the history")
	assert.Empty(t, historiesKnown(rig.details, "p1", reachFull), "and the record says the connection recorded into no history")
}

func TestRecordingTurnedOffWhileTheHistoryIsBeingClearedStaysOffWhenItIsCleared(t *testing.T) {
	rig := newClearReachRig(t, appstate.NewTestService(t).RootDir())
	rig.recordFull(t)
	rig.observes(t, reachFull, "pods")
	_, err := rig.admin.ClearHistory(context.Background(), clearRequestOf("p1", reachFull))
	require.NoError(t, err)
	rig.settings.enabled.Store(false)
	rig.ingest.SettingsChanged()

	assert.False(t, rig.admin.maintainClears(context.Background()))

	assert.Equal(t, GraphHistoryCleared, rig.state(t, "env-1").State, "the history is cleared whatever the person did with the recording")
	require.Never(t, rig.opened, 300*time.Millisecond, 5*time.Millisecond, "and no source starts again: the person turned the recording off")
}

func TestAClearingOfOneHistoryLeavesTheSourcesOfAnotherHistoryAsTheyWere(t *testing.T) {
	rig := newClearReachRig(t, appstate.NewTestService(t).RootDir())
	rig.recordFull(t)
	rig.observes(t, reachFull, "pods")
	// A history that no connection records is the one a person clears: the record knows it from an earlier run, and nothing writes into it.
	recordsInto(rig.details, "p1", "elsewhere", "env-other", GraphHistoryDetailsRecorded, "pods")
	_, err := rig.admin.ClearHistory(context.Background(), clearRequestOf("p1", "elsewhere"))
	require.NoError(t, err)

	rig.admin.maintainClears(context.Background())

	assert.Equal(t, graphhistory.Environment("env-other"), rig.history.clearRequests()[0].Environment)
	assert.False(t, rig.ingest.clearing("env-1"))
	assert.True(t, rig.ingest.recording("p1", reachFull).Environment, "the connection of the other history reads it still")
	assert.True(t, rig.reaches(reachFull, "pods"), "and its source was not ended")
	assert.Empty(t, rig.history.sink.of("reset", "pods"))
}

func TestAClearingWaitsForTheSourcesOfAConnectionThatWasStoppedAtTheSameTime(t *testing.T) {
	rig := newClearReachRig(t, appstate.NewTestService(t).RootDir())
	rig.ingest.connectionReady("p1", reachFull)
	nodes, pods := rig.session(t, reachFull, "nodes"), rig.session(t, reachFull, "pods")
	release := rig.history.hold("pods")
	defer release()
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "uid-n1", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-p1", ingestNodeName("node-1"), nil))
	require.Eventually(t, func() bool {
		for {
			select {
			case entered := <-rig.history.entered:
				if entered == "pods" {
					return true
				}
			default:
				return false
			}
		}
	}, 10*time.Second, time.Millisecond, "the listing of the pods began and waits in the history")
	// The connection disconnects at the moment the clearing begins: it is out of the ones the ingest tracks, and its sources have not ended.
	rig.ingest.connectionStopped("p1", reachFull)

	stopped := make(chan struct{})
	go func() {
		rig.ingest.stopRecordingIn("env-1")
		close(stopped)
	}()

	select {
	case <-stopped:
		t.Fatal("the clearing went on while a source of a connection that was stopping was still under way: what it resets would come after the instant")
	case <-time.After(200 * time.Millisecond):
	}
	release()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("the clearing did not go on when the source ended")
	}
	require.Eventually(t, func() bool {
		rig.ingest.mu.Lock()
		defer rig.ingest.mu.Unlock()
		return len(rig.ingest.ending) == 0
	}, 10*time.Second, time.Millisecond, "and a connection that has ended is not waited for any more")
}

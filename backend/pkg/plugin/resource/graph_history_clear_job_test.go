package resource

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The clearing of a history is paced work of the loop that maintains the history: one bounded step, then a wait that grows with what the
// step cost, on a clock the test steps. Nothing is cleared before a person chooses, and what the host did is in its record.

// clearStep is what the history answers to one step of a clearing.
type clearStep struct {
	result graphhistory.ClearResult
	err    error
	// during runs inside the step, as another goroutine would act while it runs.
	during func()
	// hold makes the step wait until its context ends, as a step that is cut by the end of the host does.
	hold bool
	// noInstant makes the step answer with no instant, as an implementation that breaks its contract does.
	noInstant bool
}

// clearBackend is a history that answers each step of a clearing, and of a removal of details, as the test scripted it, and remembers what
// it was asked.
type clearBackend struct {
	*removalBackend
	clearMu     sync.Mutex
	clearScript []clearStep
	cleared     []graphhistory.ClearRequest
}

// clearedInstant is the instant the fake history names when a pass leaves it to it: not the clock of the host.
const clearedInstant graphhistory.Instant = "1772500000000000"

func (b *clearBackend) Clear(ctx context.Context, request graphhistory.ClearRequest) (graphhistory.ClearResult, error) {
	b.clearMu.Lock()
	b.cleared = append(b.cleared, request)
	var step clearStep
	if len(b.clearScript) > 0 {
		step, b.clearScript = b.clearScript[0], b.clearScript[1:]
	}
	b.clearMu.Unlock()
	b.note("clear")
	if step.during != nil {
		step.during()
	}
	if step.hold {
		<-ctx.Done()
		return graphhistory.ClearResult{}, ctx.Err()
	}
	b.clock.advance(b.cost)
	result := step.result
	if result.Before == "" && !step.noInstant {
		// The first call of a pass leaves the instant to the history, whose own clock is not the host's.
		result.Before = request.Before
		if result.Before == "" {
			result.Before = clearedInstant
		}
	}
	return result, step.err
}

func (b *clearBackend) clearRequests() []graphhistory.ClearRequest {
	b.clearMu.Lock()
	defer b.clearMu.Unlock()
	return append([]graphhistory.ClearRequest(nil), b.cleared...)
}

func (b *clearBackend) pushClear(steps ...clearStep) {
	b.clearMu.Lock()
	b.clearScript = append(b.clearScript, steps...)
	b.clearMu.Unlock()
}

// clearSettings turns recording on for every connection but the ones a test turns off.
type clearSettings struct {
	mu  sync.Mutex
	off map[string]bool
}

func (s *clearSettings) Enabled(plugin, connection string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.off[plugin+"/"+connection]
}

func (s *clearSettings) turnOff(plugin, connection string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.off[plugin+"/"+connection] = true
}

func (s *clearSettings) Active() bool                         { return true }
func (s *clearSettings) NeighbourhoodDepth() int              { return 2 }
func (s *clearSettings) RetentionDays() int                   { return 30 }
func (s *clearSettings) MaxSizeBytes() int64                  { return 1 << 30 }
func (s *clearSettings) Promptness() graphhistory.Promptness  { return graphhistory.PromptnessLive }
func (s *clearSettings) Recording() func(string, string) bool { return s.Enabled }

// clearRig is a service over a history that clears as scripted, a record in a state root of the test, and the clock the loop waits on.
type clearRig struct {
	service  *GraphHistoryAdminService
	history  *clearBackend
	clock    *maintenanceClock
	activity *activityRecord
	ingest   *GraphIngest
	details  *GraphHistoryDetailsRecord
	root     *appstate.ScopedRoot
	settings *clearSettings
}

func newClearRig(t *testing.T, root *appstate.ScopedRoot, now time.Time, realm invocation.ContextScope) *clearRig {
	t.Helper()
	settings := &clearSettings{off: make(map[string]bool)}
	clock := &maintenanceClock{now: now}
	history := &clearBackend{removalBackend: &removalBackend{maintenanceBackend: &maintenanceBackend{historyBackend: newHistoryBackend(), clock: clock, cost: 2 * time.Second}}}
	activity := &activityRecord{}
	ingest := newGraphIngest(nil, newIngestSink(), settings, logging.NewNop(), clock)
	details := NewGraphHistoryDetailsRecord(root, logging.NewNop())
	ingest.details = details
	service := adminOver(NewGraphHistoryAdmission(func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		realm, invocation.NewBoundary(nil), settings, ingest, logging.NewNop()), history, activity)
	service.clock = clock
	return &clearRig{service: service, history: history, clock: clock, activity: activity, ingest: ingest, details: details, root: root, settings: settings}
}

func newClearRigOf(t *testing.T) *clearRig {
	t.Helper()
	return newClearRig(t, appstate.NewTestService(t).RootDir(), maintenanceNow(), invocation.NewScope(invocation.KindWindow))
}

// records makes a connection record types into the history env-1, as the ingest tells the record when the connection plans them.
func (r *clearRig) records(plugin, connection string, types ...string) {
	recordsInto(r.details, plugin, connection, "env-1", GraphHistoryDetailsRecorded, types...)
}

// request is what a window sends when its person chooses to clear the history of a connection, naming the others shown as sharing it as
// "plugin/connection".
func clearRequestOf(plugin, connection string, also ...string) GraphHistoryClearRequest {
	others := make([]GraphHistoryCoveredConnection, 0, len(also))
	for _, name := range also {
		covered := coversOf(name)[0]
		others = append(others, GraphHistoryCoveredConnection{PluginID: covered.Plugin, Connection: covered.Connection})
	}
	return GraphHistoryClearRequest{Target: graphquery.Target{PluginID: plugin, Route: resourcev2.AccessRoute{Connection: connection}, Reference: nil}, Also: others}
}

// choose is the person's choice to clear the history of a connection that records alone.
func (r *clearRig) choose(t *testing.T, plugin, connection string) {
	t.Helper()
	_, err := r.service.ClearHistory(context.Background(), clearRequestOf(plugin, connection))
	require.NoError(t, err)
}

// state is what the record holds of the clearing of a history.
func (r *clearRig) state(t *testing.T, environment graphhistory.Environment) detailsClear {
	t.Helper()
	held, found := clearStateOf(r.details, environment)
	require.True(t, found, "the record holds the clearing")
	return held
}

// run does the maintenance of the clearings in a goroutine, ends the first `pauses` waits it makes, and returns when it is done.
func (r *clearRig) run(ctx context.Context, t *testing.T, pauses int) bool {
	t.Helper()
	more := make(chan bool, 1)
	go func() {
		more <- r.service.maintainClears(ctx)
	}()
	for range pauses {
		require.Eventually(t, func() bool { return r.clock.waiting() == 1 }, 10*time.Second, time.Millisecond, "the loop waits between two steps")
		r.clock.fire()
	}
	select {
	case again := <-more:
		return again
	case <-time.After(10 * time.Second):
		t.Fatal("the clearing did not end")
		return false
	}
}

// runRemoval does the maintenance of the older details in a goroutine, ends the first `pauses` waits it makes, and returns when it is done.
func (r *clearRig) runRemoval(ctx context.Context, t *testing.T, pauses int) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.service.maintainDetails(ctx)
	}()
	for range pauses {
		require.Eventually(t, func() bool { return r.clock.waiting() == 1 }, 10*time.Second, time.Millisecond, "the loop waits between two steps")
		r.clock.fire()
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the removal did not end")
	}
}

// asks makes the plugin of the connection declare each type sensitive after the host recorded its details: what the person is then asked about.
func (r *clearRig) asks(types ...string) {
	for _, mode := range []GraphHistoryDetails{GraphHistoryDetailsRecorded, GraphHistoryDetailsSensitive} {
		seen := make([]detailsSeen, 0, len(types))
		for _, typ := range types {
			seen = append(seen, detailsSeen{typ: typ, name: typ, environment: "env-1", mode: mode})
		}
		minutes := -60
		if mode == GraphHistoryDetailsSensitive {
			minutes = -30
		}
		r.details.observe("acme", "east", seen, r.clock.Now().Add(time.Duration(minutes)*time.Minute))
	}
}

// removes is the person's choice to remove the older details of types of the connection.
func (r *clearRig) removes(t *testing.T, types ...string) {
	t.Helper()
	r.clock.advance(time.Minute)
	require.NoError(t, decideAs(r.details, "acme", "east", types, detailsRemove, r.clock.Now()))
}

func TestAClearingGoesOnInBoundedPacedStepsUntilTheHistorySaysItIsDone(t *testing.T) {
	for name, cost := range map[string]time.Duration{"a step that costs a few seconds": 2 * time.Second, "a step that costs a tenth of a second": 100 * time.Millisecond} {
		rig := newClearRigOf(t)
		rig.history.cost = cost
		rig.records("acme", "east", "pods")
		rig.choose(t, "acme", "east")
		chosen := rig.clock.Now()
		rig.clock.advance(time.Hour)
		// A step may find none to delete and still say that more is left: it stopped at a bound of its own.
		rig.history.pushClear(
			clearStep{result: graphhistory.ClearResult{Removed: 1000, More: true}},
			clearStep{result: graphhistory.ClearResult{Removed: 0, More: true}},
			clearStep{result: graphhistory.ClearResult{Removed: 40, More: false}},
		)

		again := rig.run(context.Background(), t, 2)

		assert.False(t, again, name+": a clearing that ended leaves the loop nothing to come back for")
		requests := rig.history.clearRequests()
		require.Len(t, requests, 3, name+": a clearing goes on while the history says there is more, and a step that deleted none is not the end")
		for i, request := range requests {
			assert.Equal(t, graphhistory.Environment("env-1"), request.Environment, name)
			assert.Equal(t, graphhistory.DefaultClearRows, request.MaxRows, name+": a bounded step")
			wanted := clearedInstant
			if i == 0 {
				wanted = ""
			}
			assert.Equal(t, wanted, request.Before, name+": the first step leaves the instant to the history, and every other step of the pass carries the one it named")
			require.NoError(t, request.Validate(), name)
		}
		assert.NotEqual(t, graphhistory.InstantOf(chosen), requests[1].Before, name+": whatever the clock of the host says")
		assert.Equal(t, []string{"flush", "clear", "clear", "clear"}, rig.history.called(), name+": what the sink holds is written before the instant is taken, once")
		pause := max(graphHistoryPauseLeast, graphHistoryPauseFactor*cost)
		assert.Equal(t, []time.Duration{pause, pause}, rig.clock.delaysSoFar(), name+": the writers are given back three times the cost of a step, and at least a second, and no wait follows the last step")
		held := rig.state(t, "env-1")
		assert.Equal(t, GraphHistoryCleared, held.State)
		assert.Equal(t, 1040, held.Removed)
		assert.Equal(t, clearedInstant, held.Before, name+": the history names the instant, not the clock of the host")
		assert.Equal(t, graphhistory.InstantOf(rig.clock.Now()), held.Finished)
		assert.Equal(t, graphhistory.InstantOf(chosen), held.Decided)
		assert.Equal(t, []string{graphHistoryClearTitle}, rig.activity.begun, name+": a clearing is in the activity list, once")
		assert.Equal(t, []bool{true}, rig.activity.ended)
		listed, err := rig.service.ListClearable(context.Background())
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.Equal(t, GraphHistoryCleared, listed[0].State, name+": and the window is told so")
		assert.Equal(t, 1040, listed[0].Removed)
	}
}

func TestAHistoryNobodyChoseToClearIsNotEvenWritten(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")

	again := rig.run(context.Background(), t, 0)

	assert.False(t, again)
	assert.Empty(t, rig.history.called(), "nothing is written, flushed or cleared before a person chooses")
	assert.Empty(t, rig.activity.begun, "and it is no work")

	rig.choose(t, "acme", "east")
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 3, More: false}})
	rig.run(context.Background(), t, 0)
	assert.Equal(t, []string{"flush", "clear"}, rig.history.called(), "the control: it is cleared when a person chose")
}

func TestAClearingThatARestartCutGoesOnWithTheInstantItKept(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	rig := newClearRig(t, root, maintenanceNow(), invocation.NewScope(invocation.KindWindow))
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 1000, More: true}}, clearStep{hold: true})
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- rig.service.maintainClears(ctx) }()
	require.Eventually(t, func() bool { return rig.clock.waiting() == 1 }, 10*time.Second, time.Millisecond, "the loop waits after the first step")
	rig.clock.fire()
	require.Eventually(t, func() bool { return len(rig.history.clearRequests()) == 2 }, 10*time.Second, time.Millisecond, "and begins the second, which the end of the host cuts")
	stop()
	require.False(t, <-done)
	cut := rig.state(t, "env-1")
	require.Equal(t, GraphHistoryClearing, cut.State)
	require.Equal(t, 1000, cut.Removed)
	require.Equal(t, clearedInstant, cut.Before)
	assert.Empty(t, cut.Failure, "a step that the end of the host cut is no failure of the clearing")

	// The host starts again: its record is read from the state root, and the loop finds the clearing.
	next := newClearRig(t, root, maintenanceNow().Add(time.Hour), invocation.NewScope(invocation.KindWindow))
	require.True(t, next.ingest.clearing("env-1"), "the sources of the history wait for it from the first decision of the new run")
	next.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 24, More: false}})
	next.run(context.Background(), t, 0)

	requests := next.history.clearRequests()
	require.Len(t, requests, 1)
	assert.Equal(t, clearedInstant, requests[0].Before, "it goes on with the instant it kept, so that what was recorded since the first step is not cleared and what was before it is")
	assert.Equal(t, []string{"clear"}, next.history.called(), "and writes nothing first: the sources of the history have not written since the host started")
	held := next.state(t, "env-1")
	assert.Equal(t, GraphHistoryCleared, held.State)
	assert.Equal(t, 1024, held.Removed, "the rows the first run deleted count in all")
	assert.False(t, next.ingest.clearing("env-1"))
}

func TestAClearingCutBeforeItKeptTheInstantBeginsAgainWithALaterOne(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	rig := newClearRig(t, root, maintenanceNow(), invocation.NewScope(invocation.KindWindow))
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.pushClear(clearStep{hold: true})
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- rig.service.maintainClears(ctx) }()
	require.Eventually(t, func() bool { return len(rig.history.clearRequests()) == 1 }, 10*time.Second, time.Millisecond)
	stop()
	<-done
	require.Empty(t, rig.state(t, "env-1").Before, "the history told the host no instant")

	next := newClearRig(t, root, maintenanceNow().Add(time.Hour), invocation.NewScope(invocation.KindWindow))
	next.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 9, More: false, Before: "1772600000000000"}})
	next.run(context.Background(), t, 0)

	assert.Equal(t, []string{"flush", "clear"}, next.history.called(), "it is a pass of its own: the sources are ended, the sink is written and the history names an instant")
	assert.Empty(t, next.history.clearRequests()[0].Before)
	assert.Equal(t, graphhistory.Instant("1772600000000000"), next.state(t, "env-1").Before)
}

func TestAStepOfAClearingThatFailsIsRecordedInTheWordsOfTheRecordAndTriedAgainAtTheNextLook(t *testing.T) {
	for name, test := range map[string]struct {
		err     error
		failure GraphHistoryRemovalFailure
	}{
		"a history that is not available": {err: graphhistory.Unavailable(graphhistory.ReasonFile), failure: GraphHistoryRemovalUnavailable},
		"a history that is closed":        {err: graphhistory.ErrClosed, failure: GraphHistoryRemovalUnavailable},
		"no room on the disk":             {err: graphhistory.ErrLimit, failure: GraphHistoryRemovalLimit},
		"a step that took too long":       {err: context.DeadlineExceeded, failure: GraphHistoryRemovalTimedOut},
		"anything else":                   {err: errors.New("a path /home/someone/graph.db"), failure: GraphHistoryRemovalFailed},
	} {
		rig := newClearRigOf(t)
		rig.records("acme", "east", "pods")
		rig.choose(t, "acme", "east")
		rig.history.pushClear(clearStep{err: test.err}, clearStep{result: graphhistory.ClearResult{Removed: 7, More: false}})

		again := rig.run(context.Background(), t, 0)

		assert.False(t, again, name+": a clearing that failed is not tried again before the next look")
		held := rig.state(t, "env-1")
		assert.Equal(t, GraphHistoryClearing, held.State, name)
		assert.Equal(t, test.failure, held.Failure, name)
		assert.Len(t, rig.history.clearRequests(), 1, name)
		listed, err := rig.service.ListClearable(context.Background())
		require.NoError(t, err)
		assert.Equal(t, test.failure, listed[0].Failure, name+": the window says why")
		assert.True(t, rig.ingest.clearing("env-1"), name+": and the history stays closed: it is half deleted")
		assert.Equal(t, []bool{false}, rig.activity.ended, name)

		rig.run(context.Background(), t, 0)

		held = rig.state(t, "env-1")
		assert.Equal(t, GraphHistoryCleared, held.State, name+": the next look goes on")
		assert.Empty(t, held.Failure, name)
		assert.Equal(t, 7, held.Removed, name+": the first call is told again, with the instant it never named, because it failed before it did")
		assert.Len(t, rig.history.clearRequests(), 2, name)
	}
}

func TestAHistoryThatTheStoreDoesNotHoldIsClearedAtOnce(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.pushClear(clearStep{err: graphhistory.ErrNotFound})

	rig.run(context.Background(), t, 0)

	held := rig.state(t, "env-1")
	assert.Equal(t, GraphHistoryCleared, held.State, "an environment that the history does not hold has nothing left to clear")
	assert.Empty(t, held.Failure)
	assert.Zero(t, held.Removed)
	assert.False(t, rig.ingest.clearing("env-1"))
}

func TestAStepThatNamesNoInstantIsAFailureOfTheClearing(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.pushClear(clearStep{noInstant: true, result: graphhistory.ClearResult{Removed: 1, More: true}})

	rig.run(context.Background(), t, 0)

	held := rig.state(t, "env-1")
	assert.Equal(t, GraphHistoryRemovalFailed, held.Failure, "a history that does not name the pass breaks its contract: nothing is recorded as done")
	assert.Zero(t, held.Removed)
	assert.Empty(t, held.Before)
}

func TestAClearingGivesTheLoopBackAfterItsBudgetAndGoesOnAtTheNextLook(t *testing.T) {
	rig := newClearRigOf(t)
	rig.history.cost = 30 * time.Second
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.pushClear(
		clearStep{result: graphhistory.ClearResult{Removed: 1000, More: true}},
		clearStep{result: graphhistory.ClearResult{Removed: 1000, More: true}},
		clearStep{result: graphhistory.ClearResult{Removed: 5, More: false}},
	)

	again := rig.run(context.Background(), t, 1)

	assert.True(t, again, "the loop is given back after a minute of clearing, to keep the retention, and comes back at once")
	assert.Len(t, rig.history.clearRequests(), 2)
	assert.Equal(t, GraphHistoryClearing, rig.state(t, "env-1").State)

	again = rig.run(context.Background(), t, 0)

	assert.False(t, again)
	assert.Equal(t, GraphHistoryCleared, rig.state(t, "env-1").State)
	assert.Equal(t, clearedInstant, rig.history.clearRequests()[2].Before, "with the instant of the pass, and no new first step")
	assert.Equal(t, []string{"flush", "clear", "clear", "clear"}, rig.history.called())
}

func TestAClearingWaitsWhileTheHistoryCannotBeUsedAndSaysSo(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	unavailable := true
	rig.history.info = func() (graphhistory.Info, error) {
		if unavailable {
			return graphhistory.Info{Available: false, Reason: graphhistory.ReasonFile}, nil
		}
		return graphhistory.Info{Available: true}, nil
	}

	rig.run(context.Background(), t, 0)

	assert.Empty(t, rig.history.called(), "nothing is asked of a history that cannot be used")
	assert.Equal(t, GraphHistoryRemovalUnavailable, rig.state(t, "env-1").Failure)
	assert.Equal(t, GraphHistoryClearing, rig.state(t, "env-1").State)

	unavailable = false
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 2, More: false}})
	rig.run(context.Background(), t, 0)
	assert.Equal(t, GraphHistoryCleared, rig.state(t, "env-1").State, "and goes on when it can")
}

func TestAClearingThatCannotWriteWhatTheSinkHoldsIsNotBegunAndTheHistoryIsNotAskedForAnInstant(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "pods")
	rig.choose(t, "acme", "east")
	rig.history.flushErr = graphhistory.ErrStopped

	rig.run(context.Background(), t, 0)

	assert.Equal(t, GraphHistoryRemovalLimit, rig.state(t, "env-1").Failure, "a sink that cannot write stops the clearing before the history is asked for an instant: what it holds would be written after the instant and survive")
	assert.Empty(t, rig.history.clearRequests())

	rig.history.flushErr = nil
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 1, More: false}})
	rig.run(context.Background(), t, 0)
	assert.Equal(t, GraphHistoryCleared, rig.state(t, "env-1").State, "and it goes on at the next look")
}

func TestAClearingGoesBeforeAnOlderDetailsRemovalAndCancelsTheOneThatIsUnderWay(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "secrets")
	rig.asks("secrets")
	rig.removes(t, "secrets")
	rig.history.push(
		removalStep{result: graphhistory.RedactResult{Removed: 1000, More: true}, during: func() {
			// A person chooses to clear the history while a step of the removal is under way.
			rig.choose(t, "acme", "east")
		}},
		removalStep{result: graphhistory.RedactResult{Removed: 5, More: false}},
	)
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 4000, More: false}})

	rig.runRemoval(context.Background(), t, 0)

	assert.Len(t, rig.history.requests(), 1, "the step that was under way ended, and the removal took no other: the history it was about is closed")
	assert.Nil(t, rig.details.olderOf("acme", "east", "secrets"), "and what the person chose about its older details is gone with them")
	_, removing := rig.details.nextRemoval(nil)
	assert.False(t, removing)

	rig.run(context.Background(), t, 0)

	assert.Equal(t, []string{"flush", "redact", "flush", "clear"}, rig.history.called(), "the clearing follows, whole: nothing of the older details is left to remove")
	assert.Equal(t, GraphHistoryCleared, rig.state(t, "env-1").State)
	assert.Nil(t, rig.details.olderOf("acme", "east", "secrets"))

	control := newClearRigOf(t)
	control.records("acme", "east", "secrets")
	control.asks("secrets")
	control.removes(t, "secrets")
	control.history.push(
		removalStep{result: graphhistory.RedactResult{Removed: 1000, More: true}},
		removalStep{result: graphhistory.RedactResult{Removed: 5, More: false}},
	)
	control.runRemoval(context.Background(), t, 1)
	assert.Len(t, control.history.requests(), 2, "the control: without a choice to clear, the same removal takes both steps")
}

func TestNoRemovalOfDetailsIsMadeFromAHistoryThatWasCleared(t *testing.T) {
	rig := newClearRigOf(t)
	rig.records("acme", "east", "secrets")
	rig.asks("secrets")
	rig.removes(t, "secrets")
	rig.choose(t, "acme", "east")
	rig.history.pushClear(clearStep{result: graphhistory.ClearResult{Removed: 1, More: false}})

	rig.run(context.Background(), t, 0)
	rig.runRemoval(context.Background(), t, 0)

	assert.Empty(t, rig.history.requests(), "the removal the person chose before the clearing is not made: the history holds none of what it was about")
}

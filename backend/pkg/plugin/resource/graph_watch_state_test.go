package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The state feed and what a window that follows the state of a connection is told, through the whole path: the hooks of the ingest, the feed that compares what the host says, the registry
// of watches of the hub, and the window's own nudge. The ingest's clock is the test's, so is the registry's: an interval passes when the test says so.

const statePlugin = "acme"

// stateRig is an ingest that holds connections whose sources observe what the test says, the hub's registry over it, and two windows that take watches through the service: the
// first reads every connection, the policy of the host refuses the second the connection "south".
type stateRig struct {
	t        testing.TB
	ingest   *GraphIngest
	sink     *ingestSink
	settings *ingestSettings
	details  *GraphHistoryDetailsRecord
	clock    *ingestFakeClock
	registry *watchClock
	hub      *graphquery.Hub
	state    *graphWatchState
	boundary *invocation.Boundary
	policy   *access.Policy
	a, b     *watchCaller
	flushes  int
}

func newStateRig(t testing.TB) *stateRig { return newStateRigWith(t, &ingestFakeClock{}) }

// newStateRigWith is a rig on the clock the test chooses: a benchmark gives it the system's, and then the clock the rig steps is not the one the ingest reads.
func newStateRigWith(t testing.TB, clock ingestClock) *stateRig {
	t.Helper()
	history := graphhistorytest.NewReference()
	t.Cleanup(func() {
		closing, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		assert.NoError(t, history.Close(closing))
	})
	rig := &stateRig{
		t: t, sink: newIngestSink(), settings: &ingestSettings{}, clock: &ingestFakeClock{},
		registry: &watchClock{mu: sync.Mutex{}, now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), timers: nil},
	}
	rig.ingest = newGraphIngest(nil, rig.sink, rig.settings, logging.NewNop(), clock)
	if stepped, fake := clock.(*ingestFakeClock); fake {
		rig.clock = stepped
	}
	rig.details = NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	rig.ingest.details, rig.details.notify = rig.details, rig.ingest.stateChanged
	scopeA, scopeB := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	rig.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, _ string, target invocation.Target) error {
		if principal == scopeB.Principal() && target.Connection == "south" {
			return errors.New("the policy of the host refuses this window the connection")
		}
		return nil
	}))
	rig.policy = access.New(rig.ingest)
	rig.hub = newGraphHub(history, rig.admissionOf(invocation.NewScope(invocation.KindHost)), rig.policy, rig.registry, nil)
	rig.state = rig.ingest.watchFeed().state
	rig.state.counted()
	// The first commit of an environment says more than a commit does (see TestGraphWatchStateTheFirstCommitOfAnEnvironmentSaysThatInfoChanged): the tests that are about commits
	// begin with env-1 written to, as a host that has run a while is.
	rig.state.written["env-1"] = struct{}{}
	windowA, windowB := newWatchWindow(1), newWatchWindow(2)
	rig.a, rig.b = rig.callerOf(scopeA, windowA), rig.callerOf(scopeB, windowB)
	t.Cleanup(func() { require.NoError(t, rig.ingest.Shutdown(context.Background())) })
	return rig
}

func (r *stateRig) admissionOf(scope *invocation.Scope) *GraphHistoryAdmission {
	valid := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }
	return NewGraphHistoryAdmission(valid, scope, r.boundary, r.settings, r.ingest, logging.NewNop())
}

// callerOf makes a window of the host that calls the service, and records what it is told.
func (r *stateRig) callerOf(scope *invocation.Scope, window *watchWindow) *watchCaller {
	return &watchCaller{
		service: NewGraphQueryService(r.admissionOf(scope), r.hub, r.policy), ctx: context.WithValue(context.Background(), application.WindowKey, application.Window(window)),
		scope: scope, window: window, principal: scope.Principal(),
	}
}

// connect holds a connection whose sources observe, in environment env-1, the scopes the test names of each type.
func (r *stateRig) connect(connection string, observing map[string][]string) map[string]*ingestSource {
	r.t.Helper()
	return r.connectIn("env-1", connection, observing)
}

// connectIn holds a connection whose sources observe, in the environment the test names, the scopes it names of each type.
func (r *stateRig) connectIn(environment graphhistory.Environment, connection string, observing map[string][]string) map[string]*ingestSource {
	r.t.Helper()
	key := ingestConnectionKey{pluginID: statePlugin, connection: connection}
	held := &ingestConnection{ctx: context.Background(), ingest: r.ingest, key: key, sources: make(map[string]*ingestSource)}
	sources := make(map[string]*ingestSource, len(observing))
	for typ, units := range observing {
		source := newIngestSource(held, ingestType{typ: typ}, environment, "r1", nil)
		r.t.Cleanup(source.cancel)
		source.listingTaken(source.requested(), units, true)
		held.sources[typ] = source
		sources[typ] = source
	}
	r.ingest.mu.Lock()
	r.ingest.connections[key] = held
	r.ingest.mu.Unlock()
	return sources
}

// idle says that nothing waits to be compared: no connection was poked since the pump last looked at it, and nothing that all of them share was.
func (s *graphWatchState) idle() bool {
	if s.dirtyAll.Load() {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, conn := range s.conns {
		if conn.dirty {
			return false
		}
	}
	return true
}

func (r *stateRig) eventually(condition func() bool) {
	r.t.Helper()
	require.Eventually(r.t, condition, 10*time.Second, time.Millisecond)
}

// follow takes a watch of a window of the state of a connection, and of its data when the test says so, and returns once the pump has compared the state of the host, or has put the
// comparison off to the end of the interval: what changes after that is compared an interval later, as the pump does while one runs.
func (r *stateRig) follow(window *watchCaller, connection string, data bool) graphquery.Watch {
	r.t.Helper()
	request := GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: statePlugin, Connection: connection}, Load: "load-" + connection, Replaces: "", Cursor: ""}
	if data {
		request.Changes = &graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: statePlugin, Connection: connection, Types: nil}}, Root: nil}
	}
	return r.take(window, request)
}

// followEvery takes a watch of a window of the state of every connection, as the Settings pages do.
func (r *stateRig) followEvery(window *watchCaller) graphquery.Watch {
	r.t.Helper()
	return r.take(window, GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: "", Connection: ""}, Load: "load-settings", Replaces: "", Cursor: ""})
}

func (r *stateRig) take(window *watchCaller, request GraphWatchRequest) graphquery.Watch {
	r.t.Helper()
	watched, err := window.service.Watch(window.ctx, request)
	require.NoError(r.t, err)
	r.eventually(func() bool { return r.state.idle() || r.clock.waiting() > 0 })
	return watched
}

func (r *stateRig) commit(populations ...graphhistory.Population) {
	r.sink.emit(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: populations})
}

func statePopulation(typ, scope string) graphhistory.Population {
	return graphhistory.Population{Environment: "env-1", Type: typ, Scope: scope}
}

// heard puts together what a window was told through a watch.
func heard(window *watchCaller, token string) graphquery.Nudge {
	total := graphquery.Nudge{Token: token, Data: false, Recording: false, Record: false, Ended: ""}
	for _, nudge := range window.window.nudges() {
		if nudge.Token == token {
			total.Data, total.Recording, total.Record = total.Data || nudge.Data, total.Recording || nudge.Recording, total.Record || nudge.Record
		}
	}
	return total
}

// heardCount counts what a window was told through a watch.
func heardCount(window *watchCaller, token string) int {
	count := 0
	for _, nudge := range window.window.nudges() {
		if nudge.Token == token {
			count++
		}
	}
	return count
}

func (r *stateRig) toldCount(window *watchCaller, watched graphquery.Watch, count int) {
	r.t.Helper()
	r.eventually(func() bool { return heardCount(window, watched.Token) == count })
}

// interval lets one interval pass: the pump of the feed waits for it, and so does the registry.
func (r *stateRig) interval() {
	r.t.Helper()
	r.eventually(func() bool { return r.clock.waiting() > 0 })
	r.pass()
}

// pass lets an interval pass without waiting for the pump of the feed to hold a timer for it.
func (r *stateRig) pass() {
	r.clock.move(graphquery.WatchInterval)
	r.clock.fire()
	r.registry.advance(graphquery.WatchInterval)
}

// flush returns when the pump of the feed and the registry have handled everything that was marked before. The pump of the feed is woken twice, and each time the test waits for a turn that
// began after the wake, so that what was marked before is compared and told to the registry; a watch of a connection of its own is then told by the registry that its state changed, which
// the registry applies together with, or after, everything the feed told it before, and the first nudge of a watch goes at once.
func (r *stateRig) flush() {
	r.t.Helper()
	r.state.barrier(r.t)
	r.flushes++
	name := fmt.Sprintf("flush-%d", r.flushes)
	watched := r.follow(r.a, name, false)
	r.ingest.watchFeed().upkeep.StateChanged(statePlugin, name, graphquery.StateFlags{Recording: true, Record: false})
	r.eventually(func() bool { return heard(r.a, watched.Token).Recording })
}

// followEveryConnection takes the watch of a window of the state of every connection over an ingest that has none of the rig's, as the Settings window does, and returns its feed.
func followEveryConnection(t testing.TB, ingest *GraphIngest, settings GraphHistorySettings) *graphWatchState {
	t.Helper()
	history := graphhistorytest.NewReference()
	t.Cleanup(func() {
		closing, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		assert.NoError(t, history.Close(closing))
	})
	valid := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }
	admission := NewGraphHistoryAdmission(valid, invocation.NewScope(invocation.KindWindow), invocation.NewBoundary(nil), settings, ingest, logging.NewNop())
	policy := access.New(ingest)
	service := NewGraphQueryService(admission, newGraphHub(history, admission, policy, nil, nil), policy)
	_, err := service.Watch(context.Background(), GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: "", Connection: ""}, Load: "load", Replaces: "", Cursor: ""})
	require.NoError(t, err)
	return ingest.watchFeed().state
}

func TestGraphWatchStateNothingRunsForAHistoryNobodyFollows(t *testing.T) {
	before := registryGoroutines(t)
	rig := newStateRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})

	for range 100 {
		rig.commit(statePopulation("widgets", ""))
	}
	rig.ingest.stateChanged()
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: statePlugin, connection: "north"})
	rig.ingest.historyMoved()
	rig.ingest.infoChanged()

	rig.ingest.mu.Lock()
	started := rig.state.started
	rig.ingest.mu.Unlock()
	assert.False(t, started, "the pump starts with the first state watch and not before")
	assert.False(t, rig.ingest.watchFeed().upkeep.StateWatched())
	assert.Zero(t, rig.state.passes.Load())
	assert.Zero(t, rig.clock.waiting())
	assert.Equal(t, before, registryGoroutines(t), "and nothing of the registry runs")
	assert.Empty(t, rig.a.window.nudges())
}

func TestGraphWatchStateAWatchThatEndsLeavesNothingHeldForItsConnection(t *testing.T) {
	rig := newStateRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	watched := rig.follow(rig.a, "north", false)
	rig.state.mu.Lock()
	held := len(rig.state.conns)
	rig.state.mu.Unlock()
	require.Equal(t, 1, held)

	require.NoError(t, rig.a.service.Unwatch(rig.a.ctx, watched.Token))
	assert.False(t, rig.ingest.watchFeed().upkeep.StateWatched(), "no state watch is held")
	rig.ingest.stateChanged()
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: statePlugin, connection: "north"})
	assert.True(t, rig.state.idle(), "a connection that nobody follows is poked for nothing")
}

func TestGraphWatchStateTellsRecordingWhenWhatAConnectionObservesChangesAndNotWhenARelistEndsAsItBegan(t *testing.T) {
	rig := newStateRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	watched := rig.follow(rig.a, "north", false)
	// Something pokes: the pump compares at once and holds the next comparison back for the interval.
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: statePlugin, connection: "north"})
	rig.eventually(func() bool { return rig.clock.waiting() > 0 })

	source := sources["widgets"]
	source.relistSoon()
	source.listingTaken(source.requested(), []string{""}, true)
	rig.interval()
	rig.flush()
	assert.Zero(t, heardCount(rig.a, watched.Token), "a relist that ends as it began changes no type or scope, so what Info says of the connection is as it was")

	source.unobserved()
	rig.interval()
	rig.toldCount(rig.a, watched, 1)
	assert.Equal(t, graphquery.Nudge{Token: watched.Token, Data: false, Recording: true, Record: false, Ended: ""}, heard(rig.a, watched.Token),
		"what a connection observes is what Info says of it, and a window that follows no data is told of that alone")
}

// Whether a change of one connection is told at once must not depend on whether another connection changed in the interval before: a window that follows north could otherwise read
// the activity of south from the time a nudge of its own takes.
func TestGraphWatchStateAnotherConnectionsActivityDoesNotMoveTheTimeOfAConnection(t *testing.T) {
	for _, otherBusy := range []bool{false, true} {
		t.Run(fmt.Sprintf("south busy %v", otherBusy), func(t *testing.T) {
			rig := newStateRig(t)
			north := rig.connect("north", map[string][]string{"widgets": {""}})
			south := rig.connect("south", map[string][]string{"gadgets": {""}})
			northWatch := rig.follow(rig.a, "north", false)
			southWatch := rig.follow(rig.a, "south", false)
			// A long quiet time: every interval has passed.
			rig.clock.move(time.Hour)
			rig.clock.fire()
			rig.registry.advance(time.Hour)

			if otherBusy {
				south["gadgets"].unobserved()
				rig.toldCount(rig.a, southWatch, 1)
			}
			north["widgets"].unobserved()
			rig.toldCount(rig.a, northWatch, 1)
			assert.Equal(t, graphquery.Nudge{Token: northWatch.Token, Data: false, Recording: true, Record: false, Ended: ""}, heard(rig.a, northWatch.Token),
				"north's change is told at once, whatever south did a moment before")
		})
	}
}

// A poke of a connection that nobody follows costs the host a lookup and wakes nothing.
func TestGraphWatchStateAPokeOfAConnectionNobodyFollowsWakesNothing(t *testing.T) {
	rig := newStateRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.connect("south", map[string][]string{"gadgets": {""}})
	rig.follow(rig.a, "north", true)
	rig.eventually(func() bool { return rig.state.idle() })
	passes := rig.state.passes.Load()

	for range 100 {
		rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: statePlugin, connection: "south"})
	}
	rig.state.mu.Lock()
	_, tracked := rig.state.conns[ingestConnectionKey{pluginID: statePlugin, connection: "south"}]
	rig.state.mu.Unlock()
	assert.False(t, tracked, "a connection no window follows is not held because it was poked")
	assert.True(t, rig.state.idle())
	assert.Equal(t, passes, rig.state.passes.Load(), "and no comparison was made for it")
}

// What every connection shares (the settings, the host's record, a plugin that stopped) is compared for every connection somebody follows. A connection that was compared less than an
// interval ago waits for the end of its own interval all the same: a poke that something else raised is no reason to tell it earlier than its own changes would be told, and the moment
// it is told would say that something else happened.
func TestGraphWatchStateAPokeOfWhatConnectionsShareMovesNoConnectionsTimeEarlier(t *testing.T) {
	rig := newStateRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	watched := rig.follow(rig.a, "north", false)
	rig.flush() // the pump has compared the connection: what changes next waits for its interval
	sources["widgets"].unobserved()
	rig.ingest.stateChanged()
	rig.flush()
	assert.Zero(t, heardCount(rig.a, watched.Token), "a poke of what every connection shares does not tell north before its own interval ends")

	rig.interval()
	rig.toldCount(rig.a, watched, 1)
	assert.Equal(t, graphquery.Nudge{Token: watched.Token, Data: false, Recording: true, Record: false, Ended: ""}, heard(rig.a, watched.Token), "and its own change is told when it does")
}

// The history start that Info says of a connection is the first write of its environment. A window that follows the recording alone, as the Graph page does until it reads data, is told
// of nothing else: the commit of a population is a change of data, which such a window does not follow.
func TestGraphWatchStateTheFirstCommitOfAnEnvironmentSaysThatInfoChanged(t *testing.T) {
	rig := newStateRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.connectIn("env-2", "east", map[string][]string{"gadgets": {""}})
	north := rig.follow(rig.a, "north", false)
	east := rig.follow(rig.a, "east", false)
	rig.ingest.environmentCleared("env-1")

	rig.commit(statePopulation("widgets", ""))
	rig.toldCount(rig.a, north, 1)
	assert.Equal(t, graphquery.Nudge{Token: north.Token, Data: false, Recording: true, Record: false, Ended: ""}, heard(rig.a, north.Token),
		"the first write of an environment sets the history start that Info says of it")
	rig.flush()
	assert.Zero(t, heardCount(rig.a, east.Token), "a connection that observes none of the environment is told nothing of its beginning")

	rig.commit(statePopulation("widgets", ""))
	rig.flush()
	assert.Equal(t, 1, heardCount(rig.a, north.Token), "the second commit of the environment changes data, which this window does not follow")

	rig.pass()
	rig.ingest.environmentCleared("env-1")
	rig.commit(statePopulation("widgets", ""))
	rig.toldCount(rig.a, north, 2)
	assert.True(t, heard(rig.a, north.Token).Recording, "and so is the first write after the history of the environment was cleared")
}

func TestGraphWatchStateComparisonsAreMadeOncePerIntervalWhateverPokesThem(t *testing.T) {
	rig := newStateRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	watched := rig.follow(rig.a, "north", true)
	// A poke that comes right after the first comparison waits for the interval: once the pump holds a timer for it, the first is done.
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: statePlugin, connection: "north"})
	rig.eventually(func() bool { return rig.clock.waiting() > 0 })
	passes := rig.state.passes.Load()
	require.NotZero(t, passes, "the first change after a quiet interval is compared at once")

	for range 1000 {
		sources["widgets"].relistSoon()
		sources["widgets"].listingTaken(sources["widgets"].requested(), []string{""}, true)
	}
	rig.eventually(func() bool { return rig.clock.waiting() > 0 })
	assert.Equal(t, passes, rig.state.passes.Load(), "a storm of pokes that comes while the interval runs is not compared until it ends")

	rig.interval()
	rig.eventually(func() bool { return rig.state.passes.Load() == passes+1 })
	rig.eventually(func() bool { return rig.state.idle() })
	assert.Equal(t, passes+1, rig.state.passes.Load(), "one comparison for the whole storm")
	rig.flush()
	assert.False(t, heard(rig.a, watched.Token).Recording, "a storm of relists that ends as it began says nothing of what Info says")
	rig.clock.mu.Lock()
	timers := len(rig.clock.delays)
	rig.clock.mu.Unlock()
	assert.LessOrEqual(t, timers, 6, "a storm does not start a timer for each poke")
}

func TestGraphWatchStateTheSettingsWindowHearsRecordingAndTheRecordOfEveryConnectionAndNeverData(t *testing.T) {
	rig := newStateRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.connect("south", map[string][]string{"gadgets": {""}})
	settings := rig.followEvery(rig.a)

	rig.commit(statePopulation("widgets", ""))
	rig.flush()
	assert.False(t, heard(rig.a, settings.Token).Data, "a window that follows no connection's data hears none of it")

	seen := func(mode GraphHistoryDetails) []detailsSeen {
		return []detailsSeen{{typ: "keys", name: "Keys", environment: "env-1", mode: mode}}
	}
	rig.details.observe(statePlugin, "north", seen(GraphHistoryDetailsRecorded), rig.clock.Now().Add(-time.Hour))
	rig.details.observe(statePlugin, "north", seen(GraphHistoryDetailsSensitive), rig.clock.Now().Add(-time.Minute))
	rig.interval()
	rig.eventually(func() bool { return heard(rig.a, settings.Token).Record })
	assert.False(t, heard(rig.a, settings.Token).Data, "a question about older details is what the record says of the connection, and it is not data")
}

func TestGraphWatchStateThePromptnessIsGivenAtStartAndWhenTheSettingChanges(t *testing.T) {
	rig := newStateRig(t)
	assert.Equal(t, []graphhistory.Promptness{graphhistory.PromptnessLive}, rig.sink.promptnesses(), "the level the person chose is given when the ingest starts: live unless they chose economy")
	rig.connect("north", map[string][]string{"widgets": {""}})
	watched := rig.follow(rig.a, "north", false)
	before := rig.state.epoch.Load()

	rig.ingest.SettingsChanged()
	assert.Equal(t, before, rig.state.epoch.Load(), "the same level is no change that a window is told of")
	rig.flush()
	assert.Zero(t, heardCount(rig.a, watched.Token), "north waits for its own interval to end, and nothing is told")

	rig.settings.level.Store(graphhistory.PromptnessEconomy)
	rig.ingest.SettingsChanged()
	assert.Equal(t, []graphhistory.Promptness{graphhistory.PromptnessLive, graphhistory.PromptnessLive, graphhistory.PromptnessEconomy}, rig.sink.promptnesses())
	rig.interval()
	rig.toldCount(rig.a, watched, 1)
	assert.Equal(t, graphquery.Nudge{Token: watched.Token, Data: false, Recording: true, Record: false, Ended: ""}, heard(rig.a, watched.Token),
		"what Info says of the connection changed, and a window that reads no data is told of that alone")
}

func TestGraphWatchStateTheExpiryOfOldHistoryAndAFailureTellEveryFollowerThatInfoChanged(t *testing.T) {
	rig := newStateRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.connect("south", map[string][]string{"gadgets": {""}})
	north := rig.follow(rig.a, "north", false)
	south := rig.follow(rig.a, "south", false)
	rig.clock.move(time.Hour)
	rig.clock.fire()

	rig.ingest.historyMoved()
	rig.eventually(func() bool { return heard(rig.a, north.Token).Recording && heard(rig.a, south.Token).Recording })
	assert.False(t, heard(rig.a, north.Token).Record, "and nothing of the record")
}

// A watch of state alone computes no reach and reads no history, so it waits for no slot: a window that holds none can still ask to be told what the host says of a connection.
func TestGraphWatchStateAWatchOfStateWaitsForNoSlotAndALimitLeavesNothingHeld(t *testing.T) {
	rig := newStateRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.connect("south", map[string][]string{"gadgets": {""}})
	service := rig.a.service
	for range cap(service.slots) {
		service.slots <- struct{}{}
	}
	var held []graphquery.Watch
	for range graphquery.MaxWatchesWindow {
		watched, err := service.Watch(rig.a.ctx, GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: statePlugin, Connection: "north"}, Load: "load-a", Replaces: "", Cursor: ""})
		require.NoError(t, err, "every slot is held by a read, and a window can still ask to be told: nothing a read waits for is in the way")
		held = append(held, watched)
	}
	assert.Len(t, service.slots, cap(service.slots), "no call took a slot")

	_, err := service.Watch(rig.a.ctx, GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: statePlugin, Connection: "south"}, Load: "load-a", Replaces: "", Cursor: ""})
	require.Error(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, err), "a window at its limit, with no older load to let go of, is refused")
	rig.state.mu.Lock()
	_, southHeld := rig.state.conns[ingestConnectionKey{pluginID: statePlugin, connection: "south"}]
	rig.state.mu.Unlock()
	assert.False(t, southHeld, "and what was taken for the refused watch is let go of")

	for _, watched := range held {
		require.NoError(t, service.Unwatch(rig.a.ctx, watched.Token), "it can let go of what it asked")
	}
	assert.False(t, rig.ingest.watchFeed().upkeep.StateWatched())
}

// The Settings window follows the recording and the record of every connection, so it asks with no connection. The follower of the runtime sends the request below; the arguments of the
// call decode into the request that the service takes.
func TestGraphWatchStateTheSettingsWindowAsksToFollowEveryConnectionWithNoConnection(t *testing.T) {
	rig := newStateRig(t)
	var request GraphWatchRequest
	require.NoError(t, json.Unmarshal([]byte(`{"state":{"pluginID":"","connection":""},"load":"7b3f6d0e-8a5f-4c2e-9d57-1f1c0c0b9a11","replaces":"","cursor":""}`), &request))
	watched, err := rig.a.service.Watch(rig.a.ctx, request)
	require.NoError(t, err, "a window that follows every connection is admitted with no connection")
	require.NotEmpty(t, watched.Token)
	assert.Empty(t, watched.Cursor, "it follows no changes, so it has none to begin at")
	assert.True(t, rig.ingest.watchFeed().upkeep.StateWatched())
}

func TestGraphWatchStateAWatchNamesAConnectionAndALoad(t *testing.T) {
	rig := newStateRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	long := strings.Repeat("x", graphquery.MaxWatchLoad+1)
	named := &graphquery.WatchState{PluginID: statePlugin, Connection: "north"}
	for name, test := range map[string]struct {
		request GraphWatchRequest
		valid   bool
	}{
		"a connection with data":      {GraphWatchRequest{Changes: &graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: statePlugin, Connection: "north", Types: nil}}}, State: named, Load: "a"}, true},
		"a connection, no data":       {GraphWatchRequest{State: named, Load: "a"}, true},
		"every connection, no data":   {GraphWatchRequest{State: &graphquery.WatchState{}, Load: "a", Replaces: "b"}, true},
		"nothing to follow":           {GraphWatchRequest{Load: "a"}, false},
		"a plugin and no connection":  {GraphWatchRequest{State: &graphquery.WatchState{PluginID: statePlugin}, Load: "a"}, false},
		"no load":                     {GraphWatchRequest{State: named, Load: ""}, false},
		"a load that is too long":     {GraphWatchRequest{State: named, Load: long}, false},
		"a load of control letters":   {GraphWatchRequest{State: named, Load: "a\nb"}, false},
		"a replaced load that is bad": {GraphWatchRequest{State: named, Load: "a", Replaces: long}, false},
		"a cursor of no changes":      {GraphWatchRequest{State: named, Load: "a", Cursor: "c"}, false},
	} {
		watched, err := rig.a.service.Watch(rig.a.ctx, test.request)
		if test.valid {
			assert.NoError(t, err, name)
			assert.NoError(t, rig.a.service.Unwatch(rig.a.ctx, watched.Token), name)
		} else {
			assert.Error(t, err, name)
		}
	}
}

// turnClock counts the times the pump of the feed reads the time, which it does once at the start of each turn, so that a test can tell that a turn began after it woke the pump.
type turnClock struct {
	ingestClock
	turns atomic.Uint64
}

func (c *turnClock) Now() time.Time {
	c.turns.Add(1)
	return c.ingestClock.Now()
}

// counted puts a clock that counts the turns of the pump in the place of the feed's own. It is called before the pump starts, which is with the first state watch.
func (s *graphWatchState) counted() { s.clock = &turnClock{ingestClock: s.clock} }

// barrier returns when every poke that was made before it has been compared and told to the registry: the pump is woken twice, and each time the test waits for a turn that began after the wake;
// the second turn begins only when the first, which began after the pokes, has ended.
func (s *graphWatchState) barrier(t testing.TB) {
	t.Helper()
	counter, counting := s.clock.(*turnClock)
	require.True(t, counting, "the feed's clock counts turns")
	for range 2 {
		turns := counter.turns.Load()
		s.wakeUp()
		require.Eventually(t, func() bool { return counter.turns.Load() > turns }, 10*time.Second, time.Millisecond)
	}
}

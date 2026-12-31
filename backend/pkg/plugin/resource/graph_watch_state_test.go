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
	"testing/synctest"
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
	// withdrawn says that the host no longer lets the first window read the connection "north".
	withdrawn atomic.Bool
}

func newStateRig(t testing.TB) *stateRig { return newStateRigWith(t, &ingestFakeClock{}) }

// newStateRigWith is a rig on the clock the test chooses: a benchmark gives it the system's, and then the clock the rig steps is not the one the ingest reads.
func newStateRigWith(t testing.TB, clock ingestClock) *stateRig {
	t.Helper()
	return newStateRigOver(t, clock, nil)
}

func newStateRigOver(t testing.TB, clock ingestClock, sources access.Sources) *stateRig {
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
	rig.settings.enabled.Store(true)
	rig.ingest = newGraphIngest(nil, rig.sink, rig.settings, logging.NewNop(), clock)
	if stepped, fake := clock.(*ingestFakeClock); fake {
		rig.clock = stepped
	}
	rig.details = NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	rig.ingest.details, rig.details.notify = rig.details, rig.ingest.stateChanged
	scopeA, scopeB := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	rig.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, _ string, target invocation.Target) error {
		if principal == scopeB.Principal() && target.Connection == "south" || principal == scopeA.Principal() && target.Connection == "north" && rig.withdrawn.Load() {
			return errors.New("the policy of the host refuses this window the connection")
		}
		return nil
	}))
	if sources == nil {
		sources = rig.ingest
	}
	rig.policy = access.New(sources)
	rig.hub = newGraphHub(history, rig.admissionOf(invocation.NewScope(invocation.KindHost)), rig.policy, rig.registry, nil)
	rig.state = rig.ingest.watchFeed().state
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
		service: NewGraphQueryService(r.admissionOf(scope), r.hub, r.policy, nil), ctx: context.WithValue(context.Background(), application.WindowKey, application.Window(window)),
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
	if s.joined.Load() || s.dirtyAll.Load() {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, conn := range s.conns {
		if conn.dirty || conn.deferred {
			return false
		}
	}
	return true
}

func (r *stateRig) eventually(condition func() bool) {
	r.t.Helper()
	require.Eventually(r.t, condition, 10*time.Second, time.Millisecond)
}

// follow takes a watch of a connection's state, and of its data when the test says so.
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

// pass lets an interval pass without waiting for the pump of the feed to hold a timer for it. The test runs in a synctest bubble.
func (r *stateRig) pass() {
	r.clock.move(graphquery.WatchInterval)
	r.clock.fire()
	// What the feed says now is armed by the registry before its time moves.
	synctest.Wait()
	r.registry.advance(graphquery.WatchInterval)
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
	service := NewGraphQueryService(admission, newGraphHub(history, admission, policy, nil, nil), policy, nil)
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
	require.True(t, rig.ingest.watchFeed().upkeep.StateFollowed(statePlugin, "north"))

	require.NoError(t, rig.a.service.Unwatch(rig.a.ctx, watched.Token))
	assert.False(t, rig.ingest.watchFeed().upkeep.StateWatched(), "no state watch is held")
	rig.ingest.stateChanged()
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: statePlugin, connection: "north"})
	assert.True(t, rig.state.idle(), "a connection that nobody follows is poked for nothing")
}

func TestGraphWatchStateTellsRecordingWhenWhatAConnectionObservesChangesAndNotWhenARelistEndsAsItBegan(t *testing.T) {
	synctest.Test(t, testGraphWatchRelist)
}

func testGraphWatchRelist(t *testing.T) {
	rig := newStateRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	watched := rig.follow(rig.a, "north", false)
	// Something pokes: the pump compares at once and holds the next comparison back for the interval.
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: statePlugin, connection: "north"})
	synctest.Wait()

	source := sources["widgets"]
	source.relistSoon()
	source.listingTaken(source.requested(), []string{""}, true)
	rig.interval()
	synctest.Wait()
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
	synctest.Test(t, testGraphWatchSharedPoke)
}

func testGraphWatchSharedPoke(t *testing.T) {
	rig := newStateRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	watched := rig.follow(rig.a, "north", false)
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: statePlugin, connection: "north"})
	synctest.Wait() // the pump has compared the connection: what changes next waits for its interval
	sources["widgets"].unobserved()
	rig.ingest.stateChanged()
	synctest.Wait()
	assert.Zero(t, heardCount(rig.a, watched.Token), "a poke of what every connection shares does not tell north before its own interval ends")

	rig.interval()
	rig.toldCount(rig.a, watched, 1)
	assert.Equal(t, graphquery.Nudge{Token: watched.Token, Data: false, Recording: true, Record: false, Ended: ""}, heard(rig.a, watched.Token), "and its own change is told when it does")
}

// The history start that Info says of a connection is the first write of its environment. A window that follows the recording alone, as the Graph page does until it reads data, is told
// of nothing else: the commit of a population is a change of data, which such a window does not follow.
func TestGraphWatchStateTheFirstCommitOfAnEnvironmentSaysThatInfoChanged(t *testing.T) {
	synctest.Test(t, testGraphWatchFirstCommit)
}

func testGraphWatchFirstCommit(t *testing.T) {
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
	synctest.Wait()
	assert.Zero(t, heardCount(rig.a, east.Token), "a connection that observes none of the environment is told nothing of its beginning")

	rig.commit(statePopulation("widgets", ""))
	synctest.Wait()
	assert.Equal(t, 1, heardCount(rig.a, north.Token), "the second commit of the environment changes data, which this window does not follow")

	rig.pass()
	rig.ingest.environmentCleared("env-1")
	rig.commit(statePopulation("widgets", ""))
	rig.toldCount(rig.a, north, 2)
	assert.True(t, heard(rig.a, north.Token).Recording, "and so is the first write after the history of the environment was cleared")
}

func TestGraphWatchStateComparisonsAreMadeOncePerIntervalWhateverPokesThem(t *testing.T) {
	synctest.Test(t, testGraphWatchComparisons)
}

func testGraphWatchComparisons(t *testing.T) {
	rig := newStateRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	watched := rig.follow(rig.a, "north", true)
	// Prime the source's clock with its first comparison. Registration does not use it.
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: statePlugin, connection: "north"})
	synctest.Wait()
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
	synctest.Wait()
	assert.False(t, heard(rig.a, watched.Token).Recording, "a storm of relists that ends as it began says nothing of what Info says")
	rig.clock.mu.Lock()
	timers := len(rig.clock.delays)
	rig.clock.mu.Unlock()
	assert.LessOrEqual(t, timers, 6, "a storm does not start a timer for each poke")
}

func TestGraphWatchStateTheSettingsWindowHearsRecordingAndTheRecordOfEveryConnectionAndNeverData(t *testing.T) {
	synctest.Test(t, testGraphWatchSettings)
}

func testGraphWatchSettings(t *testing.T) {
	rig := newStateRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.connect("south", map[string][]string{"gadgets": {""}})
	settings := rig.followEvery(rig.a)

	rig.commit(statePopulation("widgets", ""))
	synctest.Wait()
	assert.False(t, heard(rig.a, settings.Token).Data, "a window that follows no connection's data hears none of it")

	seen := func(mode GraphHistoryDetails) []detailsSeen {
		return []detailsSeen{{typ: "keys", name: "Keys", environment: "env-1", mode: mode}}
	}
	rig.details.observe(statePlugin, "north", seen(GraphHistoryDetailsRecorded), rig.clock.Now().Add(-time.Hour))
	rig.details.observe(statePlugin, "north", seen(GraphHistoryDetailsSensitive), rig.clock.Now().Add(-time.Minute))
	synctest.Wait()
	assert.True(t, heard(rig.a, settings.Token).Record)
	assert.False(t, heard(rig.a, settings.Token).Data, "a question about older details is what the record says of the connection, and it is not data")
}

func TestGraphWatchStateThePromptnessIsGivenAtStartAndWhenTheSettingChanges(t *testing.T) {
	synctest.Test(t, testGraphWatchPromptness)
}

func testGraphWatchPromptness(t *testing.T) {
	rig := newStateRig(t)
	assert.Equal(t, []graphhistory.Promptness{graphhistory.PromptnessLive}, rig.sink.promptnesses(), "the level the person chose is given when the ingest starts: live unless they chose economy")
	rig.connect("north", map[string][]string{"widgets": {""}})
	watched := rig.follow(rig.a, "north", false)
	before := rig.state.epoch.Load()

	rig.ingest.SettingsChanged()
	assert.Equal(t, before, rig.state.epoch.Load(), "the same level is no change that a window is told of")
	synctest.Wait()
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

func TestGraphWatchStateSharedHistoryOnlyNamesPermittedSharers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newStateRig(t)
		rig.connect("north", map[string][]string{"keys": {""}})
		held := rig.ingest.connection(statePlugin, "north")
		held.plan.types = []ingestType{{typ: "keys"}}
		held.handles = map[string]graphhistory.Environment{"keys": "env-1"}
		seen := []detailsSeen{{typ: "keys", name: "Keys", environment: "env-1", mode: GraphHistoryDetailsRecorded}}
		rig.details.observe(statePlugin, "north", seen, rig.clock.Now().Add(-time.Hour))
		seen[0].mode = GraphHistoryDetailsSensitive
		rig.details.observe(statePlugin, "north", seen, rig.clock.Now().Add(-time.Minute))
		full := rig.follow(rig.a, "north", false)
		limited := rig.follow(rig.b, "north", false)
		settings := rig.followEvery(rig.b)
		synctest.Wait()
		rig.pass()
		synctest.Wait()

		rig.details.observe(statePlugin, "south", seen, rig.clock.Now())
		synctest.Wait()
		rig.pass()
		synctest.Wait()
		require.Len(t, rig.details.clearOf(statePlugin, "north").Also, 1)
		require.Len(t, rig.details.olderOf(statePlugin, "north", "keys").Also, 1)
		assert.Equal(t, graphquery.Nudge{Token: full.Token, Recording: true, Record: true}, heard(rig.a, full.Token))
		for _, watch := range []graphquery.Watch{limited, settings} {
			assert.Zero(t, heardCount(rig.b, watch.Token), "south may not change either view of north for this window")
			delta, err := rig.b.service.WatchNext(rig.b.ctx, watch.Token, "")
			require.NoError(t, err)
			assert.Empty(t, delta.State)
		}
	})
}

func TestGraphWatchStateFileFactsRequireARecordedConnection(t *testing.T) {
	for _, event := range []string{"compaction", "expiry"} {
		t.Run(event, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newStateRig(t)
				rig.connect("south", map[string][]string{"widgets": {""}})
				recorded := rig.follow(rig.a, "south", false)
				invented := rig.follow(rig.b, "invented", false)
				settings := rig.followEvery(rig.b)
				synctest.Wait()
				rig.pass()
				synctest.Wait()
				switch event {
				case "compaction":
					rig.ingest.infoChanged()
				case "expiry":
					rig.ingest.historyMoved()
				}
				synctest.Wait()
				rig.pass()
				synctest.Wait()
				assert.Equal(t, graphquery.Nudge{Token: recorded.Token, Recording: true}, heard(rig.a, recorded.Token))
				assert.Zero(t, heardCount(rig.b, invented.Token))
				assert.Zero(t, heardCount(rig.b, settings.Token), "no readable connection records in the file")
			})
		})
	}
}

// A failure is not a fact about one connection's history: it is told to every state watch, whether or not the connection it follows records, or any does. A watch of a connection that its window may not read is told nothing.
func TestGraphWatchStateAFailureIsToldToEveryStateWatch(t *testing.T) {
	for _, connected := range []string{"none", "south"} {
		t.Run(connected, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newStateRig(t)
				if connected != "none" {
					rig.connect(connected, map[string][]string{"widgets": {""}})
				}
				named := rig.follow(rig.a, "south", false)
				invented := rig.follow(rig.b, "invented", false)
				settings := rig.followEvery(rig.b)
				lost := rig.follow(rig.a, "north", false)
				synctest.Wait()
				rig.pass()
				synctest.Wait()
				rig.withdrawn.Store(true)
				rig.sink.emit(graphhistory.Event{Kind: graphhistory.EventFailed, Err: errors.New("unavailable")})
				synctest.Wait()
				rig.pass()
				synctest.Wait()
				assert.Equal(t, graphquery.Nudge{Token: named.Token, Recording: true}, heard(rig.a, named.Token))
				assert.Equal(t, graphquery.Nudge{Token: invented.Token, Recording: true}, heard(rig.b, invented.Token))
				assert.Equal(t, graphquery.Nudge{Token: settings.Token, Recording: true}, heard(rig.b, settings.Token))
				assert.Zero(t, heardCount(rig.a, lost.Token), "the host no longer lets this window read the connection")
			})
		})
	}
}

func TestGraphWatchStateSharedRecordDoesNotDelayAQuietSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newStateRig(t)
		north := rig.connect("north", map[string][]string{"widgets": {""}})
		watched := rig.follow(rig.b, "north", false)
		synctest.Wait()
		rig.pass()
		rig.details.observe(statePlugin, "south", []detailsSeen{{typ: "keys", environment: "env-2", mode: GraphHistoryDetailsRecorded}}, rig.clock.Now())
		synctest.Wait()
		require.Zero(t, heardCount(rig.b, watched.Token))
		north["widgets"].unobserved()
		synctest.Wait()
		assert.Equal(t, graphquery.Nudge{Token: watched.Token, Recording: true}, heard(rig.b, watched.Token), "no interval elapsed after south's update")
	})
}

func TestGraphWatchStateAnotherWindowJoiningDoesNotDelayAQuietSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newStateRig(t)
		north := rig.connect("north", map[string][]string{"widgets": {""}})
		watched := rig.follow(rig.a, "north", false)
		synctest.Wait()
		rig.pass()
		rig.follow(rig.b, "north", false)
		synctest.Wait()
		north["widgets"].unobserved()
		synctest.Wait()
		assert.Equal(t, graphquery.Nudge{Token: watched.Token, Recording: true}, heard(rig.a, watched.Token), "a second registration is not source activity")
	})
}

func TestGraphWatchStateRejectedNamesLeaveNoBaselineBesideSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newStateRig(t)
		settings := rig.followEvery(rig.a)
		synctest.Wait()
		for i := range 8 {
			_, err := rig.a.service.Watch(rig.a.ctx, GraphWatchRequest{
				State: &graphquery.WatchState{PluginID: statePlugin, Connection: fmt.Sprintf("invented-%d", i)}, Load: "load", Cursor: "invalid",
			})
			require.Error(t, err)
			assert.Equal(t, "INVALID_REQUEST", codeOf(t, err))
		}
		rig.pass()
		synctest.Wait()
		assert.Empty(t, rig.state.conns)
		assert.Zero(t, heardCount(rig.a, settings.Token))
	})
}

// Hold the changes part of a combined registration between its reservation and admission.
type pendingStateSources struct {
	entered chan struct{}
	release chan struct{}
}

func (*pendingStateSources) Connected() []access.Key { return nil }

func (s *pendingStateSources) Observe(ctx context.Context, _, connection string) (access.Observation, error) {
	if connection == "cold" {
		close(s.entered)
		select {
		case <-s.release:
		case <-ctx.Done():
			return access.Observation{}, ctx.Err()
		}
	}
	return access.Observation{}, access.ErrNotConnected
}

func TestGraphWatchStateARefusalCannotDropAPendingWatchesBaseline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := &pendingStateSources{entered: make(chan struct{}), release: make(chan struct{})}
		rig := newStateRigOver(t, &ingestFakeClock{}, gate)
		var watched graphquery.Watch
		result := make(chan error, 1)
		go func() {
			var err error
			watched, err = rig.a.service.Watch(rig.a.ctx, GraphWatchRequest{
				State:   &graphquery.WatchState{PluginID: statePlugin, Connection: "north"},
				Changes: &graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: statePlugin, Connection: "cold"}}}, Load: "pending",
			})
			result <- err
		}()
		<-gate.entered
		_, err := rig.b.service.Watch(rig.b.ctx, GraphWatchRequest{State: &graphquery.WatchState{PluginID: statePlugin, Connection: "east"}, Load: "bad", Cursor: "invalid"})
		require.Error(t, err)
		close(gate.release)
		require.NoError(t, <-result)
		synctest.Wait()
		rig.pass()
		rig.details.observe(statePlugin, "north", []detailsSeen{{typ: "keys", environment: "env-1", mode: GraphHistoryDetailsRecorded}}, rig.clock.Now())
		synctest.Wait()
		rig.pass()
		synctest.Wait()
		assert.Equal(t, graphquery.Nudge{Token: watched.Token, Record: true}, heard(rig.a, watched.Token))
	})
}

func TestGraphWatchStateAJoiningFollowerHasItsOwnBaseline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newStateRig(t)
		sources := rig.connect("north", map[string][]string{"widgets": {""}})
		first := rig.follow(rig.a, "north", false)
		rig.ingest.stateChanged()
		synctest.Wait()
		rig.settings.enabled.Store(false)
		rig.ingest.SettingsChanged()
		second := rig.follow(rig.b, "north", false)
		require.False(t, rig.settings.Enabled(statePlugin, "north"))
		synctest.Wait()
		// The switch ended the sources. This rig has no planner, which would follow the connection again: they stand in for the new ones.
		for _, source := range sources {
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			source.ctx, source.cancel = ctx, cancel
		}
		rig.settings.enabled.Store(true)
		rig.ingest.SettingsChanged()
		synctest.Wait()
		rig.pass()
		synctest.Wait()
		assert.Zero(t, heardCount(rig.a, first.Token), "north still matches the first view")
		assert.Equal(t, graphquery.Nudge{Token: second.Token, Recording: true}, heard(rig.b, second.Token), "the joining window read off")
	})
}

// The same switch with a planner that decides for the connection: a window that followed it from before and one that joined while it was off are both told, also while the
// planner waits for a plugin that does not answer.
func TestGraphWatchStateWindowsAreToldOfTheSwitchWithARealPlanner(t *testing.T) {
	for name, hangs := range map[string]bool{"the plugin answers": false, "the plugin does not answer": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				connected := newIngestRig(t, resourcev2.QueryScope{})
				plugin := connected.slowsDown(t)
				history := graphhistorytest.NewReference()
				t.Cleanup(func() { assert.NoError(t, history.Close(context.Background())) })
				rig := &stateRig{
					t: t, ingest: connected.ingest, sink: connected.sink, settings: connected.settings, clock: connected.clock,
					registry: &watchClock{mu: sync.Mutex{}, now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), timers: nil},
					boundary: invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })),
				}
				rig.policy = access.New(rig.ingest)
				rig.hub = newGraphHub(history, rig.admissionOf(invocation.NewScope(invocation.KindHost)), rig.policy, rig.registry, nil)
				rig.state = rig.ingest.watchFeed().state
				first := rig.callerOf(invocation.NewScope(invocation.KindWindow), newWatchWindow(1))
				second := rig.callerOf(invocation.NewScope(invocation.KindWindow), newWatchWindow(2))
				follow := func(window *watchCaller, load string) graphquery.Watch {
					return rig.take(window, GraphWatchRequest{Changes: nil, State: &graphquery.WatchState{PluginID: "p1", Connection: "conn-1"}, Load: load, Replaces: "", Cursor: ""})
				}
				passed := func() {
					synctest.Wait()
					rig.pass()
					synctest.Wait()
				}
				ingestBaselineOfBoth(t, connected)
				before := follow(first, "before")
				// As the Settings window follows: every connection.
				every := rig.followEvery(first)
				passed()
				if hangs {
					plugin.hold.Store(true)
					rig.ingest.decideAgain()
					plugin.waiting(t)
				}
				told := heardCount(first, before.Token)

				rig.settings.enabled.Store(false)
				rig.ingest.SettingsChanged()
				passed()

				assert.Greater(t, heardCount(first, before.Token), told, "the window that followed is told of the recording turned off")
				assert.True(t, heard(first, before.Token).Recording)
				joined := follow(second, "joined")
				passed()
				told, toldJoined := heardCount(first, before.Token), heardCount(second, joined.Token)

				rig.settings.enabled.Store(true)
				rig.ingest.SettingsChanged()
				passed()

				assert.Greater(t, heardCount(first, before.Token), told, "and of it turned on")
				assert.Greater(t, heardCount(second, joined.Token), toldJoined, "as is the window that joined while it was off")
				for _, recorded := range rig.ingest.recording("p1", "conn-1").Types {
					assert.Equal(t, GraphHistoryTypeStarting, recorded.State, recorded.Type)
				}
				told, toldEvery := heardCount(first, before.Token), heardCount(first, every.Token)

				plugin.answer()
				nodes, pods := connected.open(t, "nodes"), connected.open(t, "pods")
				ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
				ingestSnapshot(pods, resourcev2.EnumerationExhausted)
				connected.waitFrames(t, "listed again", func(sink *ingestSink) bool {
					return len(sink.of("end", "nodes")) == 2 && len(sink.of("end", "pods")) == 2
				})
				passed()
				passed()

				assert.Greater(t, heardCount(first, before.Token), told, "and of the types recording again")
				assert.Greater(t, heardCount(first, every.Token), toldEvery, "as is the window that follows every connection")
				for _, recorded := range rig.ingest.recording("p1", "conn-1").Types {
					assert.Equal(t, GraphHistoryTypeRecording, recorded.State, recorded.Type)
				}
			})
		})
	}
}

func TestGraphWatchStateQuietRecordingHearsDiskPauseAndResume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newStateRig(t)
		rig.connect("north", map[string][]string{"widgets": {""}})
		watched := rig.follow(rig.a, "north", false)
		synctest.Wait()
		for i, kind := range []graphhistory.EventKind{graphhistory.EventStopped, graphhistory.EventResumed} {
			rig.pass()
			synctest.Wait()
			rig.sink.emit(graphhistory.Event{Kind: kind})
			synctest.Wait()
			assert.Equal(t, i+1, heardCount(rig.a, watched.Token))
			delta, err := rig.a.service.WatchNext(rig.a.ctx, watched.Token, "")
			require.NoError(t, err)
			assert.Equal(t, graphquery.StateFlags{Recording: true}, delta.State)
		}
	})
}

package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

const signalPlugin = "acme"

// signalRig is an ingest that holds connections whose sources observe what the test says, the interests of windows, and the signals it raised.
// The clock is the test's: an interval passes when the test says so.
type signalRig struct {
	t        testing.TB
	ingest   *GraphIngest
	sink     *ingestSink
	settings *ingestSettings
	clock    *ingestFakeClock
	flushes  int

	mu    sync.Mutex
	heard []GraphHistoryChangedPayload
}

func newSignalRig(t testing.TB) *signalRig {
	t.Helper()
	return newSignalRigWith(t, &ingestFakeClock{})
}

// newSignalRigWith is a rig on the clock the test chooses: a benchmark gives it the system's, and then the clock the rig steps is not the one the
// ingest reads.
func newSignalRigWith(t testing.TB, clock ingestClock) *signalRig {
	t.Helper()
	rig := &signalRig{t: t, sink: newIngestSink(), settings: &ingestSettings{}, clock: &ingestFakeClock{}}
	rig.ingest = newGraphIngest(nil, rig.sink, rig.settings, logging.NewNop(), clock)
	if stepped, fake := clock.(*ingestFakeClock); fake {
		rig.clock = stepped
	}
	// The first commit of an environment says more than a commit does (see TestGraphHistorySignalsTheFirstCommitOfAnEnvironment...): the tests that are
	// about commits begin with env-1 written to, as a host that has run a while is.
	rig.ingest.signals.written["env-1"] = struct{}{}
	rig.ingest.signals.emit = func(payload GraphHistoryChangedPayload) {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		rig.heard = append(rig.heard, payload)
	}
	t.Cleanup(func() { require.NoError(t, rig.ingest.Shutdown(context.Background())) })
	return rig
}

// connect holds a connection whose sources observe, in environment env-1, the scopes the test names of each type.
func (r *signalRig) connect(connection string, observing map[string][]string) map[string]*ingestSource {
	r.t.Helper()
	return r.connectIn("env-1", connection, observing)
}

// connectIn holds a connection whose sources observe, in the environment the test names, the scopes it names of each type.
func (r *signalRig) connectIn(environment graphhistory.Environment, connection string, observing map[string][]string) map[string]*ingestSource {
	r.t.Helper()
	key := ingestConnectionKey{pluginID: signalPlugin, connection: connection}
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
func (s *graphHistorySignals) idle() bool {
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

// follow takes an interest of a window in a connection, and returns once the pump has compared the state of the host, or has put the
// comparison off to the end of the interval: what changes after that is compared an interval later, as the pump does while one runs.
func (r *signalRig) follow(owner, connection string, data bool) string {
	r.t.Helper()
	id, err := r.ingest.signals.subscribe(owner, subscribeRequest{key: ingestConnectionKey{pluginID: signalPlugin, connection: connection}, data: data, load: "load-" + owner})
	require.NoError(r.t, err)
	r.eventually(func() bool { return r.ingest.signals.idle() || r.clock.waiting() > 0 })
	return id
}

func (r *signalRig) commit(populations ...graphhistory.Population) {
	r.sink.emit(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: populations})
}

func signalPopulation(typ, scope string) graphhistory.Population {
	return graphhistory.Population{Environment: "env-1", Type: typ, Scope: scope}
}

func (r *signalRig) heardOf(connection string) []GraphHistoryChangedPayload {
	r.mu.Lock()
	defer r.mu.Unlock()
	var found []GraphHistoryChangedPayload
	for _, payload := range r.heard {
		if payload.ConnectionID == connection {
			found = append(found, payload)
		}
	}
	return found
}

func (r *signalRig) eventually(condition func() bool) {
	r.t.Helper()
	require.Eventually(r.t, condition, 10*time.Second, time.Millisecond)
}

func (r *signalRig) heardCount(connection string, count int) {
	r.t.Helper()
	r.eventually(func() bool { return len(r.heardOf(connection)) == count })
}

// interval lets one interval pass: once the pump waits for it, the wait ends.
func (r *signalRig) interval() {
	r.t.Helper()
	r.eventually(func() bool { return r.clock.waiting() > 0 })
	r.clock.move(graphHistorySignalInterval)
	r.clock.fire()
}

// flush returns when the pump has handled everything that was marked before: a connection of its own is committed to, which the pump
// raises at once, and every signal that was due is raised with it.
func (r *signalRig) flush() {
	r.t.Helper()
	r.flushes++
	name := fmt.Sprintf("flush-%d", r.flushes)
	r.connect(name, map[string][]string{name: {""}})
	r.follow("flusher", name, true)
	r.commit(signalPopulation(name, ""))
	r.heardCount(name, 1)
}

func dataSignal() GraphHistoryChangedPayload {
	return GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: "", Data: true, Recording: false, Record: false}
}

func signalAbout(connection string, payload GraphHistoryChangedPayload) GraphHistoryChangedPayload {
	payload.ConnectionID = connection
	return payload
}

func TestGraphHistorySignalsAreAtMostOnePerIntervalWhateverIsCommitted(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.follow("window", "north", true)

	rig.commit(signalPopulation("widgets", ""))
	rig.heardCount("north", 1)
	for range 50 {
		rig.commit(signalPopulation("widgets", ""))
	}
	rig.eventually(func() bool { return rig.clock.waiting() > 0 })
	assert.Len(t, rig.heardOf("north"), 1, "a burst raises one signal at once and merges the rest")

	const intervals = 10
	for i := range intervals {
		for range 100 {
			rig.commit(signalPopulation("widgets", ""))
		}
		rig.interval()
		rig.heardCount("north", i+2)
	}
	limit := int(math.Ceil(float64(intervals*graphHistorySignalInterval)/float64(graphHistorySignalInterval))) + 1
	assert.LessOrEqual(t, len(rig.heardOf("north")), limit, "a signal at once, and at most one for each interval that passed")
	for _, payload := range rig.heardOf("north") {
		assert.Equal(t, signalAbout("north", dataSignal()), payload, "what a commit says is that data changed, and nothing else")
	}
}

func TestGraphHistorySignalsRaiseNothingForACommitOutsideTheReachOfTheConnection(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {"ns-a"}})
	rig.connect("south", map[string][]string{"gadgets": {""}})
	rig.follow("window", "north", true)
	rig.follow("window", "south", true)

	rig.commit(signalPopulation("widgets", "ns-b"))
	rig.commit(signalPopulation("sprockets", ""))
	rig.commit(graphhistory.Population{Environment: "env-9", Type: "widgets", Scope: ""})
	rig.flush()
	assert.Empty(t, rig.heardOf("north"), "a population of a scope or a type or an environment that the connection does not observe is none of its reach")
	assert.Empty(t, rig.heardOf("south"))

	rig.commit(signalPopulation("gadgets", ""))
	rig.heardCount("south", 1)
	rig.commit(signalPopulation("widgets", "ns-a"))
	rig.heardCount("north", 1)
	rig.commit(signalPopulation("widgets", ""))
	rig.flush()
	assert.Len(t, rig.heardOf("south"), 1, "a commit that reached one connection did not reach the other")
}

func TestGraphHistorySignalsFollowTheReachAsItChanges(t *testing.T) {
	rig := newSignalRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	sources["widgets"].unobserved()
	rig.follow("window", "north", true)

	rig.commit(signalPopulation("widgets", ""))
	rig.flush()
	assert.Empty(t, rig.heardOf("north"), "a connection that does not observe the type hears nothing of it, however much is committed")

	sources["widgets"].listingTaken(sources["widgets"].requested(), []string{""}, true)
	rig.heardCount("north", 1)
	assert.Equal(t, signalAbout("north", dataSignal()), rig.heardOf("north")[0], "a listing that the history took says that data changed, at once: it is what the commits heard before it could not say")
	rig.interval()
	rig.heardCount("north", 2)
	assert.Equal(t, GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: "north", Data: true, Recording: true, Record: false}, rig.heardOf("north")[1],
		"what a connection observes is what its reads return and what Info says of it")

	rig.commit(signalPopulation("widgets", ""))
	rig.interval()
	rig.heardCount("north", 3)
	assert.Equal(t, signalAbout("north", dataSignal()), rig.heardOf("north")[2], "from then on a commit of the type reaches it")

	sources["widgets"].relistSoon()
	rig.interval()
	rig.heardCount("north", 4)
	rig.commit(signalPopulation("widgets", ""))
	rig.flush()
	assert.Len(t, rig.heardOf("north"), 4, "a connection that lost its listing is out of reach again from that moment")
}

func TestGraphHistorySignalsMaintenanceChangesWhatReadsReturn(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.connect("south", map[string][]string{"gadgets": {""}})
	rig.follow("window", "north", true)
	rig.follow("window", "south", true)

	rig.ingest.maintained(signalPopulation("widgets", ""))
	rig.heardCount("north", 1)
	rig.flush()
	assert.Empty(t, rig.heardOf("south"), "a step of a removal reaches the connections that observe the type it removed from, and no other")
	assert.Equal(t, signalAbout("north", dataSignal()), rig.heardOf("north")[0])

	rig.ingest.historyMoved()
	rig.flush()
	rig.interval()
	// Both flags are told to every connection; whether the data and what Info says go out in one signal or in two depends on which of them the pump
	// finds first, so what is asserted is what each connection heard in all.
	rig.eventually(func() bool { heard := rig.flagsHeard("north"); return heard.Data && heard.Recording })
	rig.eventually(func() bool { heard := rig.flagsHeard("south"); return heard.Data && heard.Recording })
	assert.Equal(t, GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: "north", Data: true, Recording: true, Record: false}, rig.heardOf("north")[len(rig.heardOf("north"))-1],
		"the expiry of old history changes what every read returns and where the history starts, and a connection that was told a moment ago hears both together")
	assert.LessOrEqual(t, len(rig.heardOf("south")), 2, "a connection that was not told for an interval hears the data at once, and what Info says with it or an interval after")
	assert.False(t, rig.flagsHeard("south").Record, "and nothing of the record")
}

func TestGraphHistorySignalsAnOverflowReachesEveryConnectionThatObservesPartOfTheEnvironment(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.follow("window", "north", true)

	rig.sink.emit(graphhistory.Event{Kind: graphhistory.EventCommitted, Overflow: []graphhistory.Environment{"env-9"}})
	rig.flush()
	assert.Empty(t, rig.heardOf("north"), "an overflow of an environment that the connection observes nothing of is none of its business")

	rig.sink.emit(graphhistory.Event{Kind: graphhistory.EventCommitted, Overflow: []graphhistory.Environment{"env-1"}})
	rig.heardCount("north", 1)

	many := make([]graphhistory.Population, 0, graphhistory.MaxAllow+1)
	for i := range graphhistory.MaxAllow + 1 {
		many = append(many, signalPopulation(fmt.Sprintf("type-%d", i), ""))
	}
	rig.commit(many...)
	rig.interval()
	rig.heardCount("north", 2)
	assert.Equal(t, signalAbout("north", dataSignal()), rig.heardOf("north")[1], "more populations than a notice may name are an overflow of their environments")
}

func TestGraphHistoryNothingRunsForAHistoryNobodyFollows(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})

	for range 100 {
		rig.commit(signalPopulation("widgets", ""))
	}
	rig.ingest.stateChanged()
	rig.ingest.historyMoved()

	rig.ingest.mu.Lock()
	started := rig.ingest.signals.started
	rig.ingest.mu.Unlock()
	assert.False(t, started, "the pump starts with the first interest and not before")
	assert.Zero(t, rig.ingest.signals.listening.Load())
	assert.Zero(t, rig.clock.waiting())
	assert.Empty(t, rig.heardOf("north"))
}

func TestGraphHistoryInterestsEndWithTheirWindowAndTheirLoad(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	signals := rig.ingest.signals
	key := ingestConnectionKey{pluginID: signalPlugin, connection: "north"}
	take := func(owner, load, replaces string) (string, error) {
		return signals.subscribe(owner, subscribeRequest{key: key, data: true, load: load, replaces: replaces})
	}

	first, err := take("window-1", "load-a", "")
	require.NoError(t, err)
	_, err = take("window-1", "load-a", "")
	require.NoError(t, err)
	_, err = take("window-2", "load-a", "")
	require.NoError(t, err)
	assert.Equal(t, 2, signals.interestsOf("window-1"))

	signals.unsubscribe("window-2", first)
	assert.Equal(t, 2, signals.interestsOf("window-1"), "an identifier of another window is no effect")
	signals.unsubscribe("window-1", first)
	assert.Equal(t, 1, signals.interestsOf("window-1"))

	_, err = take("window-1", "load-b", "load-a")
	require.NoError(t, err)
	assert.Equal(t, 1, signals.interestsOf("window-1"), "a page that is loaded again lets go of what the load it replaced left behind")
	assert.Equal(t, 1, signals.interestsOf("window-2"), "and of no other window's")

	signals.retireOwner("window-1")
	assert.Zero(t, signals.interestsOf("window-1"))
	_, err = take("window-1", "load-c", "")
	require.Error(t, err, "a window that was retired takes no interest")
	signals.retireOwner("window-2")
	assert.Zero(t, signals.listening.Load(), "every interest was let go: the host holds none")
}

func TestGraphHistoryAWindowThatIsLoadedAgainAndAgainNeverMeetsTheBound(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	signals := rig.ingest.signals
	key := ingestConnectionKey{pluginID: signalPlugin, connection: "north"}

	for load := range 5 * maxGraphHistoryInterestsPerOwner {
		_, err := signals.subscribe("window", subscribeRequest{key: key, data: true, load: fmt.Sprintf("load-%d", load), replaces: ""})
		require.NoError(t, err, "interests of earlier loads are let go to make room for the load that asks")
	}
	assert.LessOrEqual(t, signals.interestsOf("window"), maxGraphHistoryInterestsPerOwner)

	for range maxGraphHistoryInterestsPerOwner {
		_, _ = signals.subscribe("window", subscribeRequest{key: key, data: true, load: "one-load", replaces: ""})
	}
	_, err := signals.subscribe("window", subscribeRequest{key: key, data: true, load: "one-load", replaces: ""})
	require.Error(t, err, "one load that asks for more than the bound is refused")
	assert.Equal(t, maxGraphHistoryInterestsPerOwner, signals.interestsOf("window"))
}

// lostHeard lists the interests the signals said were let go of, in the order they were said.
func (r *signalRig) lostHeard() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var lost []string
	for _, payload := range r.heard {
		lost = append(lost, payload.Lost...)
	}
	return lost
}

// Two page loads that share an owner (the main window's, and a remote session's that falls back to it) share its bound. A load whose interests are all
// older than the asker's was replaced by it, and is let go of; its page is told which interests the host let go of, by the identifiers the host made,
// so that it does not believe it is told of changes when it never will be again, and so that a window cannot make a page drop an interest by naming a
// load of its own choosing: the identifier of a page load is chosen by the page, and an interest's is not.
func TestGraphHistoryAnOwnerAtItsBoundLetsGoOfAWhollyOlderLoadAndNamesTheInterestsItLetGoOf(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	signals := rig.ingest.signals
	key := ingestConnectionKey{pluginID: signalPlugin, connection: "north"}
	take := func(load string) (string, error) {
		return signals.subscribe("window", subscribeRequest{key: key, data: true, load: load, replaces: ""})
	}

	old, err := take("old")
	require.NoError(t, err)
	var kept []string
	for range maxGraphHistoryInterestsPerOwner - 1 {
		id, taken := take("new")
		require.NoError(t, taken)
		kept = append(kept, id)
	}
	assert.Equal(t, maxGraphHistoryInterestsPerOwner, signals.interestsOf("window"))

	_, err = take("new")
	require.NoError(t, err, "the load that asks is newer than everything the old one holds")
	assert.Equal(t, maxGraphHistoryInterestsPerOwner, signals.interestsOf("window"), "the old load's interest went, and the new load's came")
	rig.eventually(func() bool { return slices.Equal(rig.lostHeard(), []string{old}) })
	assert.NotContains(t, rig.lostHeard(), "old", "the host names the interest it made, and not the load that the page chose the identifier of")
	for _, id := range kept {
		assert.NotContains(t, rig.lostHeard(), id, "an interest that was kept is not named")
	}
	for _, payload := range rig.heardOf("") {
		assert.False(t, payload.Data || payload.Recording || payload.Record, "a payload that tells of interests names no connection and says nothing changed")
	}
}

// Loads whose interests are as recent as each other's may be as alive: nothing is let go of for the asker, which is refused, and so shows that it is not
// told of changes. Nothing is told to any page, since no page lost anything.
func TestGraphHistoryAnOwnerAtItsBoundKeepsLoadsAsRecentAsTheAskerAndRefusesIt(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	signals := rig.ingest.signals
	key := ingestConnectionKey{pluginID: signalPlugin, connection: "north"}
	take := func(load string) error {
		_, err := signals.subscribe("window", subscribeRequest{key: key, data: true, load: load, replaces: ""})
		return err
	}

	for range maxGraphHistoryInterestsPerOwner / 2 {
		require.NoError(t, take("main"))
		require.NoError(t, take("remote"))
	}
	for _, load := range []string{"main", "remote"} {
		err := take(load)
		require.Error(t, err, "a page whose interests are as recent as the other's is refused and not given room at the other's cost")
		assert.Contains(t, err.Error(), "limit")
	}
	assert.Equal(t, maxGraphHistoryInterestsPerOwner, signals.interestsOf("window"))
	rig.flush()
	assert.Empty(t, rig.lostHeard(), "no page lost anything")
}

// A page that is gone without saying so makes no call after it went. Of the loads that an asker may let go of, the one heard from longest ago goes: a
// load that let go of an interest lately is there, whatever the ages of its interests say, and the one that has been silent since it asked is not.
func TestGraphHistoryAnOwnerAtItsBoundLetsGoOfTheLoadThatWasHeardFromLongestAgo(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	signals := rig.ingest.signals
	key := ingestConnectionKey{pluginID: signalPlugin, connection: "north"}
	take := func(load string, count int) []string {
		ids := make([]string, 0, count)
		for range count {
			id, err := signals.subscribe("window", subscribeRequest{key: key, data: true, load: load, replaces: ""})
			require.NoError(t, err)
			ids = append(ids, id)
		}
		return ids
	}

	first := take("first", 5)
	second := take("second", maxGraphHistoryInterestsPerOwner-5)
	signals.unsubscribe("window", first[0]) // the first load is heard from: a page that lets go of something is there
	take("third", 1)
	require.Equal(t, maxGraphHistoryInterestsPerOwner, signals.interestsOf("window"))

	take("fresh", 1)
	rig.eventually(func() bool { return len(rig.lostHeard()) == len(second) })
	assert.ElementsMatch(t, second, rig.lostHeard(), "the second load asked longest ago and is let go of, and not the first, whose interests are the oldest")
}

// A host that lets go of more interests in an interval than a signal names says so in one word, and never lets go of an interest without its page being
// told: the page asks again for everything it holds.
func TestGraphHistoryMoreInterestsLetGoOfThanASignalNamesAreToldAsEverything(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	signals := rig.ingest.signals
	key := ingestConnectionKey{pluginID: signalPlugin, connection: "north"}
	take := func(owner, load string, count int) []string {
		ids := make([]string, 0, count)
		for range count {
			id, err := signals.subscribe(owner, subscribeRequest{key: key, data: true, load: load, replaces: ""})
			require.NoError(t, err)
			ids = append(ids, id)
		}
		return ids
	}

	// One small eviction first, which is told at once: what follows comes within the interval that keeps the next signal back.
	small := take("owner-0", "old", 1)
	take("owner-0", "kept", maxGraphHistoryInterestsPerOwner-1)
	take("owner-0", "new", 1)
	rig.eventually(func() bool { return slices.Equal(rig.lostHeard(), small) })

	for owner := 1; owner <= maxGraphHistoryLostPending/maxGraphHistoryInterestsPerOwner+1; owner++ {
		name := fmt.Sprintf("owner-%d", owner)
		take(name, "old", maxGraphHistoryInterestsPerOwner)
		take(name, "new", 1)
	}
	rig.interval()
	rig.eventually(func() bool {
		return slices.Equal(rig.lostHeard(), append(slices.Clone(small), graphHistoryLostEverything))
	})
}

func TestGraphHistoryTheSettingsWindowHearsRecordingAndTheRecordOfEveryConnection(t *testing.T) {
	rig := newSignalRig(t)
	details := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	rig.ingest.details, details.notify = details, rig.ingest.stateChanged
	rig.connect("north", map[string][]string{"widgets": {""}})
	id, err := rig.ingest.signals.subscribe("settings", subscribeRequest{global: true, data: false, load: "load-settings", replaces: ""})
	require.NoError(t, err)
	rig.eventually(func() bool { return rig.ingest.signals.idle() || rig.clock.waiting() > 0 })

	rig.commit(signalPopulation("widgets", ""))
	rig.ingest.signals.mu.Lock()
	pending := rig.ingest.signals.conns[ingestConnectionKey{pluginID: signalPlugin, connection: "north"}].pending
	rig.ingest.signals.mu.Unlock()
	assert.Zero(t, pending, "nothing of data is marked for a window that asked for none")
	assert.Empty(t, rig.heardOf("north"), "a window that follows no connection's data hears none of it")

	seen := func(mode GraphHistoryDetails) []detailsSeen {
		return []detailsSeen{{typ: "keys", name: "Keys", environment: "env-1", mode: mode}}
	}
	details.observe(signalPlugin, "north", seen(GraphHistoryDetailsRecorded), rig.clock.Now().Add(-time.Hour))
	details.observe(signalPlugin, "north", seen(GraphHistoryDetailsSensitive), rig.clock.Now().Add(-time.Minute))
	rig.interval()
	rig.heardCount("north", 1)
	assert.Equal(t, GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: "north", Data: false, Recording: false, Record: true}, rig.heardOf("north")[0],
		"a question about older details is what the record says of the connection")

	rig.ingest.signals.unsubscribe("settings", id)
	assert.Zero(t, rig.ingest.signals.listening.Load())
}

func TestGraphHistoryThePromptnessIsGivenAtStartAndWhenTheSettingChanges(t *testing.T) {
	rig := newSignalRig(t)
	assert.Equal(t, []graphhistory.Promptness{graphhistory.PromptnessLive}, rig.sink.promptnesses(), "the level the person chose is given when the ingest starts: live unless they chose economy")
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.follow("window", "north", false)
	before := rig.ingest.signals.epoch.Load()

	rig.ingest.SettingsChanged()
	assert.Equal(t, before, rig.ingest.signals.epoch.Load(), "the same level is no change that a window is told of")
	rig.flush() // the pump has handled the poke: north waits for its own interval to end, and nothing is told

	rig.settings.level.Store(graphhistory.PromptnessEconomy)
	rig.ingest.SettingsChanged()
	assert.Equal(t, []graphhistory.Promptness{graphhistory.PromptnessLive, graphhistory.PromptnessLive, graphhistory.PromptnessEconomy}, rig.sink.promptnesses())
	rig.interval()
	rig.heardCount("north", 1)
	assert.Equal(t, GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: "north", Data: false, Recording: true, Record: false}, rig.heardOf("north")[0],
		"what Info says of the connection changed, and a window that reads no data is told of that alone")
}

func TestGraphHistoryChangedPayloadCarriesNoInstantNoCountAndNoPopulation(t *testing.T) {
	payload := reflect.TypeFor[GraphHistoryChangedPayload]()
	names := make([]string, 0, payload.NumField())
	for i := range payload.NumField() {
		field := payload.Field(i)
		names = append(names, strings.Split(field.Tag.Get("json"), ",")[0])
		if field.Name == "Lost" {
			assert.Equal(t, reflect.TypeFor[[]string](), field.Type, "the identifiers of the interests the host let go of, which it made itself and which hold nothing now, and nothing else")
			continue
		}
		assert.Contains(t, []reflect.Kind{reflect.String, reflect.Bool}, field.Type.Kind(), "%s is an identifier or a flag, never an instant, a count, a list or a population", field.Name)
	}
	assert.ElementsMatch(t, []string{"pluginID", "connectionID", "data", "recording", "record", "lost"}, names)

	encoded, err := json.Marshal(GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: "north", Data: true, Recording: true, Record: true})
	require.NoError(t, err)
	var keys map[string]any
	require.NoError(t, json.Unmarshal(encoded, &keys))
	assert.Len(t, keys, 5)
}

func TestGraphHistoryASubscriptionNamesAConnectionAndALoad(t *testing.T) {
	named := graphquery.Target{PluginID: signalPlugin, Route: historyConnection().Route, Reference: nil}
	long := strings.Repeat("x", maxGraphHistoryLoad+1)
	for name, test := range map[string]struct {
		request GraphHistorySubscribeRequest
		valid   bool
	}{
		"a connection with data":      {GraphHistorySubscribeRequest{Target: named, Data: true, Load: "a", Replaces: ""}, true},
		"every connection, no data":   {GraphHistorySubscribeRequest{Target: graphquery.Target{}, Data: false, Load: "a", Replaces: "b"}, true},
		"data of no connection":       {GraphHistorySubscribeRequest{Target: graphquery.Target{}, Data: true, Load: "a", Replaces: ""}, false},
		"a plugin and no connection":  {GraphHistorySubscribeRequest{Target: graphquery.Target{PluginID: signalPlugin}, Data: false, Load: "a", Replaces: ""}, false},
		"no load":                     {GraphHistorySubscribeRequest{Target: named, Data: true, Load: "", Replaces: ""}, false},
		"a load that is too long":     {GraphHistorySubscribeRequest{Target: named, Data: true, Load: long, Replaces: ""}, false},
		"a load of control letters":   {GraphHistorySubscribeRequest{Target: named, Data: true, Load: "a\nb", Replaces: ""}, false},
		"a replaced load that is bad": {GraphHistorySubscribeRequest{Target: named, Data: true, Load: "a", Replaces: long}, false},
	} {
		err := validSubscription(test.request)
		if test.valid {
			assert.NoError(t, err, name)
		} else {
			assert.Error(t, err, name)
		}
	}
}

func holdOneSlot(t *testing.T, fixture historyFixture) (func(), <-chan error, *ingestFakeClock) {
	t.Helper()
	clock := &ingestFakeClock{}
	fixture.service.clock = clock
	fixture.service.slots = make(chan struct{}, 1)
	entered, release := make(chan struct{}), make(chan struct{})
	fixture.backend.history = func(graphhistory.HistoryQuery) (graphhistory.HistoryResult, error) {
		close(entered)
		<-release
		return graphhistory.HistoryResult{}, nil
	}
	finished := make(chan error, 1)
	go func() {
		_, err := fixture.service.History(context.Background(), graphquery.HistoryRequest{Target: historyTarget("web-0")})
		finished <- err
	}()
	<-entered
	return func() { close(release) }, finished, clock
}

func TestGraphHistoryACallPastItsConcurrencyBoundWaitsForASlotBeforeItIsRefused(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	release, finished, clock := holdOneSlot(t, fixture)

	refused := make(chan error, 1)
	go func() {
		_, err := fixture.service.Catalog(context.Background(), graphquery.CatalogRequest{Target: historyConnection()})
		refused <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	clock.mu.Lock()
	delays := slices.Clone(clock.delays)
	clock.mu.Unlock()
	assert.Equal(t, []time.Duration{graphHistorySlotWait}, delays, "a call that finds every slot taken waits for one, for the time the host chose")
	select {
	case err := <-refused:
		t.Fatalf("the call was refused before the wait ended: %v", err)
	default:
	}

	clock.fire()
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, <-refused), "no slot was let go in that time")
	release()
	require.NoError(t, <-finished)
	_, err := fixture.service.Catalog(context.Background(), graphquery.CatalogRequest{Target: historyConnection()})
	assert.NotEqual(t, "RESOURCE_LIMIT", codeOfOrEmpty(err), "the slot is free again once the call ends")
}

func TestGraphHistoryACallThatWaitsForASlotTakesOneThatIsLetGoInTime(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	release, finished, clock := holdOneSlot(t, fixture)

	taken := make(chan error, 1)
	go func() {
		_, err := fixture.service.Catalog(context.Background(), graphquery.CatalogRequest{Target: historyConnection()})
		taken <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	release()
	require.NoError(t, <-finished)
	assert.NotEqual(t, "RESOURCE_LIMIT", codeOfOrEmpty(<-taken), "a slot that was let go within the wait is the waiting call's")
}

func TestGraphHistoryASlotWaitNeverOutlastsTheDeadlineOfTheCall(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	clock := &ingestFakeClock{}
	fixture.service.clock = clock
	fixture.service.slots = make(chan struct{}, 1)
	fixture.service.slots <- struct{}{}
	caller := invocation.NewScope(invocation.KindWindow).Principal()

	refused := make(chan error, 1)
	go func() {
		_, err := fixture.service.takeSlot(context.Background(), caller, 40*time.Millisecond)
		refused <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	clock.mu.Lock()
	delays := slices.Clone(clock.delays)
	clock.mu.Unlock()
	assert.Equal(t, []time.Duration{40 * time.Millisecond}, delays)
	clock.fire()
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, <-refused))

	leaving, leave := context.WithCancel(context.Background())
	gone := make(chan error, 1)
	go func() {
		_, err := fixture.service.takeSlot(leaving, caller, time.Minute)
		gone <- err
	}()
	require.Eventually(t, func() bool { return clock.waiting() == 1 }, 10*time.Second, time.Millisecond)
	leave()
	assert.ErrorIs(t, <-gone, context.Canceled, "a caller that leaves does not wait on")
}

func TestGraphHistoryTakingAndLettingGoOfAnInterestWaitForNoSlot(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	fixture.service.ingest = rig.ingest
	for range cap(fixture.service.slots) {
		fixture.service.slots <- struct{}{}
	}
	ctx := context.Background()
	named := graphquery.Target{PluginID: signalPlugin, Route: historyConnection().Route, Reference: nil}
	named.Route.Connection = "north"

	id, err := fixture.service.Subscribe(ctx, GraphHistorySubscribeRequest{Target: named, Data: true, Load: "load-a", Replaces: ""})
	require.NoError(t, err, "every slot is held by a read, and a window can still ask to be told: nothing a read waits for is in the way")
	require.NotEmpty(t, id)
	assert.EqualValues(t, 1, rig.ingest.signals.listening.Load())
	assert.Len(t, fixture.service.slots, cap(fixture.service.slots), "the call took no slot and gave none back")

	require.NoError(t, fixture.service.Unsubscribe(ctx, id), "and it can let go of what it asked")
	assert.Zero(t, rig.ingest.signals.listening.Load(), "a refused letting go would leave the interest to the end of the page load")
	assert.Len(t, fixture.service.slots, cap(fixture.service.slots))
}

// The Settings window follows the recording and the record of every connection, so it asks with no connection. Wails decodes the arguments of a call
// into the request before the service is asked, and a route is decoded as a route of the host, which has a connection: a request that carries
// `route: { connection: "" }` is refused there, as an invalid request, and the window's call answers 422 and no interest is taken. The request that
// names none leaves the target out, which is what the follower of the runtime sends (graph-history-changes.production.test.ts holds its shape).
func TestGraphHistoryTheSettingsWindowAsksToFollowEveryConnectionWithNoTarget(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	rig := newSignalRig(t)
	fixture.service.ingest = rig.ingest

	var request GraphHistorySubscribeRequest
	require.NoError(t, json.Unmarshal([]byte(`{"data":false,"load":"7b3f6d0e-8a5f-4c2e-9d57-1f1c0c0b9a11","replaces":""}`), &request),
		"the arguments of the call decode into the request that the service takes")
	id, err := fixture.service.Subscribe(context.Background(), request)
	require.NoError(t, err, "a window that follows every connection is admitted with no target")
	require.NotEmpty(t, id)
	assert.EqualValues(t, 1, rig.ingest.signals.listening.Load())

	var refused GraphHistorySubscribeRequest
	err = json.Unmarshal([]byte(`{"target":{"pluginID":"","route":{"connection":""}},"data":false,"load":"7b3f6d0e-8a5f-4c2e-9d57-1f1c0c0b9a11","replaces":""}`), &refused)
	require.Error(t, err, "an empty route is refused when the arguments are decoded, before the service is asked: a request must leave the target out")
}

// Whether a change of one connection is told at once must not depend on whether another connection changed in the interval before: a window that
// follows north could otherwise read the activity of south from the time a signal of its own takes.
func TestGraphHistorySignalsAnotherConnectionsActivityDoesNotMoveTheSignal(t *testing.T) {
	for _, otherBusy := range []bool{false, true} {
		t.Run(fmt.Sprintf("south busy %v", otherBusy), func(t *testing.T) {
			rig := newSignalRig(t)
			north := rig.connect("north", map[string][]string{"widgets": {""}})
			south := rig.connect("south", map[string][]string{"gadgets": {""}})
			rig.follow("window", "north", false)
			rig.follow("window", "south", false)
			// A long quiet time: every interval has passed.
			rig.clock.move(time.Hour)
			rig.clock.fire()

			if otherBusy {
				south["gadgets"].unobserved()
				rig.heardCount("south", 1)
			}
			north["widgets"].unobserved()
			rig.heardCount("north", 1)
			assert.Equal(t, GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: "north", Data: false, Recording: true, Record: false}, rig.heardOf("north")[0],
				"north's change is told at once, whatever south did a moment before")
		})
	}
}

// A poke of a connection that nobody follows costs the host a lookup and wakes nothing.
func TestGraphHistorySignalsAPokeOfAConnectionNobodyFollowsWakesNothing(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.connect("south", map[string][]string{"gadgets": {""}})
	rig.follow("window", "north", true)
	rig.eventually(func() bool { return rig.ingest.signals.idle() })
	passes := rig.ingest.signals.passes.Load()

	for range 100 {
		rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: signalPlugin, connection: "south"})
	}
	rig.ingest.signals.mu.Lock()
	_, tracked := rig.ingest.signals.conns[ingestConnectionKey{pluginID: signalPlugin, connection: "south"}]
	rig.ingest.signals.mu.Unlock()
	assert.False(t, tracked, "a connection no window follows is not held because it was poked")
	assert.True(t, rig.ingest.signals.idle())
	assert.Equal(t, passes, rig.ingest.signals.passes.Load(), "and no comparison was made for it")
}

// A relist commits its snapshot before the source observes the type again, so the notice of that commit is heard while the connection observes
// nothing of the type and reaches no connection. What a read returns changed all the same, and the window must be told when the listing is taken, whether
// or not the comparison of the connection has run in between.
func TestGraphHistorySignalsACommitHeardWhileASourceRelistsIsToldWhenItsListingIsTaken(t *testing.T) {
	rig := newSignalRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	rig.follow("window", "north", true)
	// Something pokes: the pump compares at once and holds the next comparison back for the interval.
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: signalPlugin, connection: "north"})
	rig.eventually(func() bool { return rig.clock.waiting() > 0 })

	source := sources["widgets"]
	source.relistSoon()
	rig.commit(signalPopulation("widgets", ""))
	assert.Empty(t, rig.heardOf("north"), "the notice is heard while the connection observes nothing of the type: it reaches nobody")

	source.listingTaken(source.requested(), []string{""}, true)
	rig.heardCount("north", 1)
	assert.Equal(t, signalAbout("north", dataSignal()), rig.heardOf("north")[0], "a listing that was taken again says that data changed, at once")
}

// A relist that ends as it began changes data and nothing that Info says: the comparison of the connection that follows finds the same types and the
// same scopes, so a window that follows the recording is not told that Info changed for every relist of every type of every connection.
func TestGraphHistorySignalsARelistThatEndsAsItBeganTellsDataAndNotRecording(t *testing.T) {
	rig := newSignalRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	rig.follow("window", "north", true)
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: signalPlugin, connection: "north"})
	rig.eventually(func() bool { return rig.clock.waiting() > 0 })

	source := sources["widgets"]
	source.relistSoon()
	source.listingTaken(source.requested(), []string{""}, true)
	rig.heardCount("north", 1)
	assert.Equal(t, signalAbout("north", dataSignal()), rig.heardOf("north")[0], "the listing taken says that data changed")

	rig.interval()
	rig.flush()
	rig.flush()
	assert.Len(t, rig.heardOf("north"), 1, "and the comparison that follows, which finds the same types and scopes, says nothing of what Info says")
}

// A commit of what a connection's sources wrote can be heard while its plan is outdated by a catalog of another revision: the connection observes nothing
// then, so the notice reaches nobody. A plan that keeps every source lists nothing again and changes no type or scope, so only the plan that replaces
// the outdated one can tell the windows that read the connection's data.
func TestGraphHistorySignalsACommitHeardWhileThePlanIsOutdatedIsToldWhenAPlanThatKeepsEverySourceReplacesIt(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	held := rig.ingest.connection(signalPlugin, "north")
	require.NotNil(t, held)
	plan := func(revision string) ingestPlan {
		return ingestPlan{revision: revision, types: []ingestType{{typ: "widgets"}}}
	}
	environments := map[string]graphhistory.Environment{"widgets": "env-1"}
	held.sync(plan("r1"), environments)
	rig.follow("window", "north", true)
	rig.flush() // the pump has compared the connection as it observes now: what comes next is compared an interval later

	require.True(t, held.revisionChanged("r2"), "a catalog of another revision outdates the plan: the connection observes nothing")
	rig.commit(signalPopulation("widgets", ""))
	assert.Empty(t, rig.heardOf("north"), "the notice is heard while the plan is outdated: it reaches nobody")

	held.sync(plan("r2"), environments)
	rig.flush()
	assert.Equal(t, []GraphHistoryChangedPayload{signalAbout("north", dataSignal())}, rig.heardOf("north"), "the plan that replaces the outdated one says that data changed")

	rig.interval()
	rig.flush()
	assert.Len(t, rig.heardOf("north"), 1, "and the comparison that follows finds the same types and scopes, and says nothing more")
}

// What every connection shares (the settings, the host's record, a plugin that stopped) is compared for every connection somebody follows. A connection that
// was compared less than an interval ago waits for the end of its own interval all the same: a poke that something else raised is no reason to tell it
// earlier than its own changes would be told, and the moment it is told would say that something else happened.
func TestGraphHistorySignalsAPokeOfWhatConnectionsShareMovesNoConnectionsSignalEarlier(t *testing.T) {
	rig := newSignalRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	rig.follow("window", "north", true)
	rig.flush() // the pump has compared the connection: what changes next waits for its interval
	sources["widgets"].unobserved()
	rig.ingest.stateChanged()
	rig.flush()
	assert.Empty(t, rig.heardOf("north"), "a poke of what every connection shares does not tell north before its own interval ends")

	rig.interval()
	rig.heardCount("north", 1)
	assert.Equal(t, signalAbout("north", GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: "", Data: true, Recording: true, Record: false, Lost: nil}), rig.heardOf("north")[0],
		"and its own change is told when it does")
}

// The history start that Info says of a connection is the first write of its environment. A window that follows the recording alone, as the Graph page
// does until it reads data, is told of nothing else: the commit of a population is a change of data, which such a window does not follow.
func TestGraphHistorySignalsTheFirstCommitOfAnEnvironmentSaysThatInfoChanged(t *testing.T) {
	rig := newSignalRig(t)
	rig.connect("north", map[string][]string{"widgets": {""}})
	rig.connectIn("env-2", "east", map[string][]string{"gadgets": {""}})
	rig.follow("window", "north", false)
	rig.follow("window", "east", false)
	rig.ingest.environmentCleared("env-1")

	rig.commit(signalPopulation("widgets", ""))
	rig.heardCount("north", 1)
	assert.Equal(t, GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: "north", Data: false, Recording: true, Record: false}, rig.heardOf("north")[0],
		"the first write of an environment sets the history start that Info says of it")
	rig.flush()
	assert.Empty(t, rig.heardOf("east"), "a connection that observes none of the environment is told nothing of its beginning")

	rig.commit(signalPopulation("widgets", ""))
	rig.flush()
	assert.Len(t, rig.heardOf("north"), 1, "the second commit of the environment changes data, which this window does not follow")

	rig.ingest.environmentCleared("env-1")
	rig.commit(signalPopulation("widgets", ""))
	rig.interval()
	rig.heardCount("north", 2)
	assert.Equal(t, GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: "north", Data: false, Recording: true, Record: false}, rig.heardOf("north")[1],
		"and so is the first write after the history of the environment was cleared")
}

func TestGraphHistorySignalsComparisonsAreMadeOncePerIntervalWhateverPokesThem(t *testing.T) {
	rig := newSignalRig(t)
	sources := rig.connect("north", map[string][]string{"widgets": {""}})
	rig.follow("window", "north", true)
	// A poke that comes right after the first comparison waits for the interval: once the pump holds a timer for it, the first is done.
	rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: signalPlugin, connection: "north"})
	rig.eventually(func() bool { return rig.clock.waiting() > 0 })
	passes := rig.ingest.signals.passes.Load()
	require.NotZero(t, passes, "the first change after a quiet interval is compared at once")

	for range 1000 {
		sources["widgets"].relistSoon()
		sources["widgets"].listingTaken(sources["widgets"].requested(), []string{""}, true)
	}
	rig.eventually(func() bool { return rig.clock.waiting() > 0 })
	assert.Equal(t, passes, rig.ingest.signals.passes.Load(), "a storm of pokes that comes while the interval runs is not compared until it ends")

	rig.interval()
	rig.eventually(func() bool { return rig.ingest.signals.passes.Load() == passes+1 })
	rig.eventually(func() bool { return rig.ingest.signals.idle() })
	assert.Equal(t, passes+1, rig.ingest.signals.passes.Load(), "one comparison for the whole storm")
	rig.eventually(func() bool { return rig.flagsHeard("north").Data })
	assert.False(t, rig.flagsHeard("north").Recording, "a storm of relists that ends as it began says that data changed and nothing of what Info says")
	assert.LessOrEqual(t, len(rig.heardOf("north")), 2, "a storm of relists is told once at the start and once together at the end, and not once for each")
	rig.clock.mu.Lock()
	timers := len(rig.clock.delays)
	rig.clock.mu.Unlock()
	assert.LessOrEqual(t, timers, 6, "a storm does not start a timer for each poke")
}

// flagsHeard puts together what the signals a connection heard say changed.
func (r *signalRig) flagsHeard(connection string) GraphHistoryChangedPayload {
	total := GraphHistoryChangedPayload{PluginID: signalPlugin, ConnectionID: connection, Data: false, Recording: false, Record: false}
	for _, payload := range r.heardOf(connection) {
		total.Data, total.Recording, total.Record = total.Data || payload.Data, total.Recording || payload.Recording, total.Record || payload.Record
	}
	return total
}

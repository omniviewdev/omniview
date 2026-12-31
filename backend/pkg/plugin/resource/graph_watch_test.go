package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"runtime/pprof"
	"slices"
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

// The host's wiring of the hub's registry of watches, over the reference history: the ingest tells the registry what the history commits and what a connection observes, the services
// take, read and let go of watches for a window, and the nudge is told to the window that holds the watch and to no other.

// watchWindow is a window of the host as Wails builds it, to the extent that a nudge reaches it: a native window is told through its own, and records what it was told.
type watchWindow struct {
	application.Window
	id uint

	mu      sync.Mutex
	told    []graphquery.Nudge
	named   []string
	emitted []graphquery.Nudge
}

func newWatchWindow(id uint) *watchWindow {
	return &watchWindow{Window: nil, id: id, mu: sync.Mutex{}, told: nil, named: nil, emitted: nil}
}

func (w *watchWindow) ID() uint { return w.id }

func (w *watchWindow) DispatchWailsEvent(event *application.CustomEvent) {
	nudge, _ := event.Data.(graphquery.Nudge)
	w.mu.Lock()
	w.told, w.named = append(w.told, nudge), append(w.named, event.Name)
	w.mu.Unlock()
}

// nudges lists what the window was told, in order.
func (w *watchWindow) nudges() []graphquery.Nudge {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.told)
}

// emittedNudges lists what the window emitted, which is what a page is told: in order.
func (w *watchWindow) emittedNudges() []graphquery.Nudge {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.emitted)
}

// watchPage is the page of a browser: Wails names it by a client, cannot address it, and sends what it emits to every page.
type watchPage struct {
	*watchWindow
	client string
}

func (p *watchPage) ClientID() string { return p.client }

func (p *watchPage) EmitEvent(name string, data ...any) bool {
	nudge, _ := data[0].(graphquery.Nudge)
	p.mu.Lock()
	p.emitted, p.named = append(p.emitted, nudge), append(p.named, name)
	p.mu.Unlock()
	return true
}

// watchClock is the time the registry of watches reads and waits on, which a test moves.
type watchClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*watchTimer
}

type watchTimer struct {
	clock *watchClock
	at    time.Time
	call  func()
}

func (c *watchClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *watchClock) AfterFunc(d time.Duration, f func()) graphquery.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &watchTimer{clock: c, at: c.now.Add(d), call: f}
	c.timers = append(c.timers, timer)
	return timer
}

func (t *watchTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	before := len(t.clock.timers)
	t.clock.timers = slices.DeleteFunc(t.clock.timers, func(other *watchTimer) bool { return other == t })
	return len(t.clock.timers) < before
}

// armed counts the timers that fire d from now.
func (c *watchClock) armed(d time.Duration) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	due := c.now.Add(d)
	return len(slices.DeleteFunc(slices.Clone(c.timers), func(timer *watchTimer) bool { return !timer.at.Equal(due) }))
}

// advance moves the time on and calls the timers that fell due.
func (c *watchClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*watchTimer
	c.timers = slices.DeleteFunc(c.timers, func(timer *watchTimer) bool {
		if timer.at.After(c.now) {
			return false
		}
		due = append(due, timer)
		return true
	})
	c.mu.Unlock()
	for _, timer := range due {
		timer.call()
	}
}

// watchCaller is a window of the host that calls the service: its own scope, and the window object that Wails puts in the context of its calls.
type watchCaller struct {
	service   *GraphQueryService
	ctx       context.Context
	scope     *invocation.Scope
	window    *watchWindow
	principal invocation.Principal
}

// watchHostRig is two connections of one plugin recorded into the reference history by the ingest, the hub over it, and two windows that call the service of the hub.
type watchHostRig struct {
	*capPathRig
	history *graphhistorytest.Reference
	// served is the history as the hub reads it: the reference until a test says that it failed.
	served *servedHistory
	hub    *graphquery.Hub
	clock  *watchClock
	a, b   *watchCaller
	// boundary and policy are what the callers of the service stand on.
	boundary *invocation.Boundary
	policy   *access.Policy
	busy     graphhistory.Environment
	quiet    graphhistory.Environment
	// changes counts the changes of the pod of each connection.
	changes map[string]int
	// details is the host's record of what the person decided about older details, which the state of a connection says part of.
	details *GraphHistoryDetailsRecord
}

// servedHistory is the reference history that a test can fail, as a file found damaged fails a real one.
type servedHistory struct {
	*graphhistorytest.Reference
	failed atomic.Bool
}

func (h *servedHistory) Info(ctx context.Context) (graphhistory.Info, error) {
	if h.failed.Load() {
		return graphhistory.NewUnavailable(graphhistory.ReasonFile).Info(ctx)
	}
	return h.Reference.Info(ctx)
}

// historyFails fails the history as a write of the host that finds its file damaged does.
func (r *watchHostRig) historyFails() {
	r.served.failed.Store(true)
	r.ingest.fail(graphhistory.Unavailable(graphhistory.ReasonFile))
}

// newWatchHostRig records the connections busy and quiet, one pod each, and builds the hub over the history. The second window may not read the connection busy: the boundary refuses
// it, as a policy of the host may refuse a window a connection.
func newWatchHostRig(t testing.TB, options ...access.Option) *watchHostRig {
	t.Helper()
	return watchHostRigFor(t, false, options...)
}

func newWatchHostRigSetup(t testing.TB, setup func(*GraphIngest), options ...access.Option) *watchHostRig {
	t.Helper()
	return watchHostRigWith(t, false, setup, options...)
}

func watchHostRigFor(t testing.TB, native bool, options ...access.Option) *watchHostRig {
	t.Helper()
	return watchHostRigWith(t, native, nil, options...)
}

func watchHostRigWith(t testing.TB, native bool, setup func(*GraphIngest), options ...access.Option) *watchHostRig {
	t.Helper()
	history := graphhistorytest.NewReference()
	t.Cleanup(func() {
		closing, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		assert.NoError(t, history.Close(closing))
	})
	rig := &watchHostRig{
		capPathRig: newCapPathRig(t, history), history: history, clock: &watchClock{mu: sync.Mutex{}, now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), timers: nil},
		changes: make(map[string]int),
	}
	rig.settings.maxSize.Store(int64(1) << 30)
	rig.served = &servedHistory{Reference: history, failed: atomic.Bool{}}
	rig.details = NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	rig.ingest.details, rig.details.notify = rig.details, rig.ingest.stateChanged
	if setup != nil {
		setup(rig.ingest)
	}
	for _, connection := range []string{"busy", "quiet"} {
		rig.ingest.connectionReady("p1", connection)
	}
	for _, connection := range []string{"busy", "quiet"} {
		nodes, pods := rig.session(t, connection, "nodes"), rig.session(t, connection, "pods")
		ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
		ingestSnapshot(pods, resourcev2.EnumerationExhausted, rig.pod(connection, "0"))
	}
	rig.busy, rig.quiet = rig.sink.named("busy"), rig.sink.named("quiet")
	require.NotEmpty(t, rig.busy)
	require.NotEmpty(t, rig.quiet)
	for _, environment := range []graphhistory.Environment{rig.busy, rig.quiet} {
		require.Eventually(t, func() bool { return rig.sink.listed(environment) >= 2 }, 10*time.Second, time.Millisecond, "the history takes the listings")
	}
	for _, connection := range []string{"busy", "quiet"} {
		for _, typ := range []string{"nodes", "pods"} {
			require.Eventually(t, func() bool { return rig.observed(connection, typ) }, 10*time.Second, time.Millisecond, "%s observes %s", connection, typ)
		}
	}

	windowA, windowB := newWatchWindow(1), newWatchWindow(2)
	var scopeA, scopeB *invocation.Scope
	if native {
		var create func(application.Window)
		realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }))
		for _, window := range []*watchWindow{windowA, windowB} {
			window.Window = &estatePerfWindow{id: window.ID()}
			create(window)
		}
		scopeA, scopeB = realm.ScopeForWindow(windowA), realm.ScopeForWindow(windowB)
		options = append(options, access.WithWindows(invocation.NewAuthenticatedWindows(realm)), access.WithHostWindows(realm))
	} else {
		scopeA, scopeB = invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	}
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, _ string, target invocation.Target) error {
		if principal == scopeB.Principal() && target.Connection == "busy" {
			return errors.New("the policy of the host refuses this window the connection")
		}
		return nil
	}))
	valid := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }
	policy := access.New(rig.ingest, options...)
	rig.hub = newGraphHub(rig.served, NewGraphHistoryAdmission(valid, invocation.NewScope(invocation.KindHost), boundary, rig.settings, rig.ingest, logging.NewNop()), policy, rig.clock, nil)
	t.Cleanup(func() { rig.ingest.closeWatches() })
	rig.boundary, rig.policy = boundary, policy
	rig.a, rig.b = rig.callerOf(scopeA, windowA, windowA), rig.callerOf(scopeB, windowB, windowB)
	if native {
		rig.a.ctx = invocation.WithNativeWindowID(rig.a.ctx, windowA.ID())
		rig.b.ctx = invocation.WithNativeWindowID(rig.b.ctx, windowB.ID())
	}
	return rig
}

// callerOf makes a window of the host that calls the service: its own scope, and the window object that Wails puts in the context of its calls, which the recorder records what it is told
// through.
func (r *watchHostRig) callerOf(scope *invocation.Scope, window application.Window, recorder *watchWindow) *watchCaller {
	valid := func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil }
	admission := NewGraphHistoryAdmission(valid, scope, r.boundary, r.settings, r.ingest, logging.NewNop())
	return &watchCaller{
		service: NewGraphQueryService(admission, r.hub, r.policy, nil), ctx: context.WithValue(context.Background(), application.WindowKey, window),
		scope: scope, window: recorder, principal: scope.Principal(),
	}
}

// page makes a caller that is the page of a browser.
func (r *watchHostRig) page(id uint, client string) *watchCaller {
	page := &watchPage{watchWindow: newWatchWindow(id), client: client}
	return r.callerOf(invocation.NewScope(invocation.KindWindow), page, page.watchWindow)
}

// observed says whether a connection observes a type now.
func (r *watchHostRig) observed(connection, typ string) bool {
	held := r.ingest.connection("p1", connection)
	if held == nil {
		return false
	}
	_, _, sources := held.decided()
	source := sources[typ]
	if source == nil {
		return false
	}
	_, observing := source.observing()
	return observing
}

// changePod gives the pod of a connection another revision, and waits until the history has taken it and told the hub.
func (r *watchHostRig) changePod(t *testing.T, connection string, environment graphhistory.Environment) {
	t.Helper()
	r.history.Advance(time.Minute)
	r.changes[connection]++
	changed := r.pod(connection, string(rune('a'+r.changes[connection])))
	sourceSend(r.sessions[connection+"/pods"].stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &changed}}}})
	require.Eventually(t, func() bool { return r.sink.recorded(environment) >= r.changes[connection] }, 10*time.Second, time.Millisecond, "the history takes the change")
	require.True(t, r.history.Drain(time.Minute), "the history told the hub of every commit")
}

func watchOf(connection string, load string) GraphWatchRequest {
	return GraphWatchRequest{
		Changes: &graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: "p1", Connection: connection, Types: nil}}, Root: nil}, Load: load, Replaces: "", Cursor: "",
	}
}

func (c *watchCaller) told(t *testing.T, n int) []graphquery.Nudge {
	t.Helper()
	require.Eventually(t, func() bool { return len(c.window.nudges()) >= n }, 30*time.Second, time.Millisecond, "the window is told")
	return c.window.nudges()
}

// registryStacks lists the goroutines of the hub's registry of watches: its pump, its workers and the ones that tell its nudges.
func registryStacks(t *testing.T) []string {
	t.Helper()
	var dump bytes.Buffer
	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&dump, 2))
	var stacks []string
	for _, stack := range strings.Split(dump.String(), "\n\n") {
		if strings.Contains(stack, "graphquery.(*registry)") {
			stacks = append(stacks, stack)
		}
	}
	return stacks
}

func registryGoroutines(t *testing.T) int { return len(registryStacks(t)) }

func TestGraphWatchAWindowFollowsAConnectionAndIsToldOnceOfACommitAndReadsTheChange(t *testing.T) {
	before := registryGoroutines(t)
	rig := newWatchHostRig(t)
	require.Equal(t, before, registryGoroutines(t), "nothing runs for a history that nobody follows")
	watched, err := rig.a.service.Watch(rig.a.ctx, watchOf("busy", "load-a"))
	require.NoError(t, err)
	require.NotEmpty(t, watched.Token)
	assert.NotEmpty(t, watched.Cursor, "the watch begins where the history stands")
	require.Empty(t, rig.a.window.nudges(), "a watch is told of what changes after it was taken")

	rig.changePod(t, "busy", rig.busy)
	told := rig.a.told(t, 1)
	require.Len(t, told, 1, "one commit, one nudge: the first after a quiet interval goes at once, and what comes in the interval is merged")
	assert.Equal(t, graphquery.Nudge{Token: watched.Token, Data: true, Recording: false, Record: false, Ended: ""}, told[0])
	assert.Equal(t, []string{EventGraphWatchChanged}, rig.a.window.named)

	delta, err := rig.a.service.WatchNext(rig.a.ctx, watched.Token, watched.Cursor)
	require.NoError(t, err)
	require.Nil(t, delta.Reset)
	require.NotEmpty(t, delta.Nodes, "the change of the pod is read, under the reach of the window")
	assert.Equal(t, graphquery.ChangeModified, delta.Nodes[0].Kind)
	assert.Equal(t, "pod-busy", delta.Nodes[0].Resource.Reference.Address.ID)
	assert.NotEmpty(t, delta.Cursor)

	again, err := rig.a.service.WatchNext(rig.a.ctx, watched.Token, delta.Cursor)
	require.NoError(t, err)
	assert.Empty(t, again.Nodes, "what was read is not told again")
	assert.Len(t, rig.a.window.nudges(), 1, "and the read told nobody")

	// Another change, an interval later, is one more nudge.
	rig.clock.advance(graphquery.WatchInterval)
	rig.changePod(t, "busy", rig.busy)
	require.Len(t, rig.a.told(t, 2), 2)
	assert.Empty(t, rig.b.window.nudges(), "a window that took no watch is told nothing")
}

func TestGraphWatchResetsWhenOnlyEdgeFactsWereRemovedInTheFinalStep(t *testing.T) {
	rig := newWatchHostRig(t)
	removal := newRemovalRigOf(t)
	for _, mode := range []GraphHistoryDetails{GraphHistoryDetailsRecorded, GraphHistoryDetailsSensitive} {
		removal.details.observe("acme", "east", []detailsSeen{{typ: "pods", name: "pods", environment: rig.busy, mode: mode}}, removal.clock.Now())
		removal.clock.advance(time.Minute)
	}
	removal.choose(detailsRemove, "pods")
	removal.history.push(
		removalStep{result: graphhistory.RedactResult{Removed: 1, More: true}},
		removalStep{result: graphhistory.RedactResult{Edges: 1}},
	)
	pass, found := removal.details.nextRemoval(nil)
	require.True(t, found)
	outcome, _ := removal.service.removalStep(t.Context(), removal.details, pass)
	require.Equal(t, removalMore, outcome)

	// Between steps a connection starts observing this population. Its read
	// may still have the old facts, even though the versions are now bare.
	removal.service.ingest = rig.ingest
	watched, err := rig.a.service.Watch(rig.a.ctx, watchOf("busy", "load-a"))
	require.NoError(t, err)
	pass, found = removal.details.nextRemoval(nil)
	require.True(t, found)
	outcome, _ = removal.service.removalStep(t.Context(), removal.details, pass)
	require.Equal(t, removalDone, outcome)
	require.Equal(t, 1, removal.older("pods").Removed, "the UI reports versions, not intervals")
	require.Len(t, rig.a.told(t, 1), 1)
	delta, err := rig.a.service.WatchNext(rig.a.ctx, watched.Token, watched.Cursor)
	require.NoError(t, err)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, graphquery.ResetExpired, delta.Reset.Cause)
}

func TestGraphWatchWhatTheIngestSaysOfMaintenanceAndOfAConnectionReachesTheWatchAsAReset(t *testing.T) {
	synctest.Test(t, testGraphWatchIngestResets)
}

func testGraphWatchIngestResets(t *testing.T) {
	rig := newWatchHostRig(t)
	watched, err := rig.a.service.Watch(rig.a.ctx, watchOf("busy", "load-a"))
	require.NoError(t, err)
	cursor := watched.Cursor
	told := 0
	// nudged lets an interval pass and answers how many nudges came since the last answer.
	nudged := func() int {
		// The registry arms its timer for what is left of the interval from the time its turn began: the clock moves once that turn is over.
		synctest.Wait()
		rig.clock.advance(graphquery.WatchInterval)
		synctest.Wait()
		before := told
		told = len(rig.a.window.nudges())
		return told - before
	}
	reads := func(cause graphquery.ResetCause) {
		t.Helper()
		delta, readErr := rig.a.service.WatchNext(rig.a.ctx, watched.Token, cursor)
		require.NoError(t, readErr)
		require.NotNil(t, delta.Reset, "the window reads again what it follows")
		assert.Equal(t, cause, delta.Reset.Cause)
		cursor = delta.Cursor
	}

	// Maintenance removed the older details of a type the connection observes.
	rig.ingest.maintained(graphhistory.Population{Environment: rig.busy, Type: "pods", Scope: ""})
	require.Equal(t, 1, nudged(), "one nudge for what the ingest said")
	reads(graphquery.ResetExpired)
	// The person cleared the history of the environment.
	rig.ingest.environmentCleared(rig.busy)
	require.Equal(t, 1, nudged(), "one nudge for what the ingest said")
	reads(graphquery.ResetCleared)
	// The expiry of old history moved where the history starts.
	rig.ingest.historyMoved()
	require.Equal(t, 1, nudged(), "one nudge for what the ingest said")
	reads(graphquery.ResetExpired)
	// The connection stopped: what the window may read of it is another.
	rig.ingest.connectionStopped("p1", "busy")
	// A stop reaches the watch by more than one way (its sessions, what it reaches), and what comes after the first nudge is told when the interval ends.
	require.Contains(t, []int{1, 2}, nudged(), "the window is told of the stop")
	reads(graphquery.ResetReach)
	assert.Empty(t, rig.b.window.nudges(), "a window that follows nothing is told nothing of any of it")
}

func TestGraphWatchOneBroadcastPerInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWatchHostRig(t)
		pages := []*watchCaller{rig.page(3, "one"), rig.page(4, "two"), rig.page(5, "three")}
		for _, page := range pages {
			_, err := page.service.Watch(page.ctx, watchOf("busy", "load"))
			require.NoError(t, err)
		}
		broadcasts := func() []graphquery.Nudge {
			synctest.Wait()
			var all []graphquery.Nudge
			for _, page := range pages {
				all = append(all, page.window.emittedNudges()...)
			}
			return all
		}
		commit := func() {
			rig.ingest.watchCommitted(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{{Environment: rig.busy, Type: "pods"}}})
			synctest.Wait()
		}
		commit()
		rig.clock.advance(graphquery.WatchInterval)
		assert.Equal(t, []graphquery.Nudge{{}}, broadcasts(), "three pages share one bare event")
		commit()
		rig.clock.advance(graphquery.WatchInterval - time.Nanosecond)
		assert.Len(t, broadcasts(), 1)
		rig.clock.advance(time.Nanosecond)
		assert.Equal(t, []graphquery.Nudge{{}, {}}, broadcasts(), "a later change is not lost")
	})
}

func TestGraphWatchBoundsBeforeTargetAdmission(t *testing.T) {
	connections := make([]graphquery.WatchConnection, graphquery.MaxWatchTargets+1)
	for i := range connections {
		connections[i] = graphquery.WatchConnection{PluginID: "p1", Connection: "denied"}
	}
	request := GraphWatchRequest{Changes: &graphquery.WatchChanges{Connections: connections}, Load: "load"}
	ctx := t.Context()
	outsider := newHistoryFixture(t, fixtureOptions{realm: invocation.NewScope(invocation.KindHost)})
	_, err := outsider.service.Watch(ctx, request)
	require.Equal(t, "FORBIDDEN", codeOf(t, err), "authenticate the caller before checking the list")
	window := newHistoryFixture(t, fixtureOptions{deny: func(target invocation.Target) bool { return target.Connection != "" }})
	check := func() {
		t.Helper()
		_, err = window.service.Watch(ctx, request)
		assert.Equal(t, "INVALID_REQUEST", codeOf(t, err))
		for _, target := range *window.admitted {
			assert.Empty(t, target.Connection, "a request over the bound must not visit even its first connection")
		}
	}
	check()
	request.Changes.Connections = connections[:1]
	request.Changes.Connections[0].Types = make([]string, graphquery.MaxWatchTargets+1)
	check()
}

func TestGraphWatchNextUsesCurrentDetail(t *testing.T) {
	windows, open := newActionTestWindows(t.Context(), t, nil)
	rig := newWatchHostRig(t, access.WithWindows(windows), access.WithHostWindows(windows))
	ctx := open(1)
	fixture := newHistoryFixture(t, fixtureOptions{realm: windows.WindowRealm, windows: windows})
	full := NewGraphQueryService(fixture.admission, rig.hub, rig.policy, nil)
	trimmed := NewGraphQueryService(fixture.admission, rig.hub, access.New(rig.ingest), nil)
	watched, err := full.Watch(ctx, watchOf("busy", "load"))
	require.NoError(t, err)
	limited, err := trimmed.Watch(ctx, watchOf("busy", "load"))
	require.NoError(t, err)

	rig.history.Advance(time.Second)
	run := historyActionRun("uid-busy")
	run.Environment, run.PluginID = rig.busy, "p1"
	run.Started, run.Finished = rig.history.Clock(), rig.history.Clock()
	run.Links[0].Node = graphhistory.Ref{Environment: rig.busy, Type: "pods", Name: "pod-busy"}
	require.NoError(t, rig.history.RecordActionRun(ctx, run))
	read := func(service *GraphQueryService, w graphquery.Watch) graphquery.RunChange {
		t.Helper()
		delta, readErr := service.WatchNext(ctx, w.Token, w.Cursor)
		require.NoError(t, readErr)
		require.Len(t, delta.Runs, 1)
		return delta.Runs[0]
	}
	assert.Equal(t, run.SessionLabel, read(full, watched).SessionLabel)
	for _, short := range []graphquery.RunChange{read(trimmed, watched), read(full, limited)} {
		assert.Empty(t, short.SessionLabel)
		assert.NotEqual(t, run.RunID, short.RunID)
	}
}

func TestGraphWatchEveryFiltersBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWatchHostRig(t)
		all := GraphWatchRequest{Changes: &graphquery.WatchChanges{Connections: nil, Root: nil}, Load: "all"}
		_, err := rig.a.service.Watch(rig.a.ctx, all)
		require.NoError(t, err)
		watched, err := rig.b.service.Watch(rig.b.ctx, all)
		require.NoError(t, err)
		rig.changePod(t, "busy", rig.busy)
		synctest.Wait()
		assert.Len(t, rig.a.window.nudges(), 1)
		assert.Empty(t, rig.b.window.nudges(), "the two windows have different boundary permissions")
		delta, err := rig.b.service.WatchNext(rig.b.ctx, watched.Token, watched.Cursor)
		require.NoError(t, err, "the denied row must never reach translation")
		assert.Empty(t, delta.Nodes)
		assert.Empty(t, delta.Coverage.Skipped, "an expanded watch cannot name a boundary-denied connection")

		rig.ingest.stateChangedOf(ingestConnectionKey{pluginID: "p1", connection: "busy"})
		synctest.Wait()
		rig.clock.advance(graphquery.WatchInterval)
		rig.changePod(t, "busy", rig.busy)
		synctest.Wait()
		assert.Empty(t, rig.b.window.nudges(), "a refresh cannot put the denied connection back in the index")
		rig.changePod(t, "quiet", rig.quiet)
		synctest.Wait()
		require.Len(t, rig.b.window.nudges(), 1)
		delta, err = rig.b.service.WatchNext(rig.b.ctx, watched.Token, delta.Cursor)
		require.NoError(t, err)
		require.Len(t, delta.Nodes, 1)
		assert.Equal(t, "pod-quiet", delta.Nodes[0].Resource.Reference.Address.ID)
	})
}

func TestGraphWatchChargesCallPlaces(t *testing.T) {
	for _, guest := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			windows, open := newActionTestWindows(t.Context(), t, nil)
			ctx := open(1)
			fixture := newHistoryFixture(t, fixtureOptions{realm: windows.WindowRealm, windows: windows})
			_, scope, err := windows.AdmitCaller(ctx)
			require.NoError(t, err)
			occupied, limit := scope.Principal(), access.CallLimit(invocation.KindWindow)
			if guest {
				fixture = newHistoryFixture(t, fixtureOptions{})
				occupied, limit = invocation.NewScope(invocation.KindWindow).Principal(), access.GuestPool
			}
			service := fixture.service
			request := GraphWatchRequest{Changes: &graphquery.WatchChanges{Connections: nil, Root: nil}, Load: "load"}
			held, err := service.Watch(ctx, request)
			require.NoError(t, err)
			for range limit {
				release, takeErr := service.calls.Take(ctx, occupied, nil)
				require.NoError(t, takeErr)
				defer release()
			}
			_, err = service.Watch(ctx, request)
			if assert.Error(t, err, "a registration must not bypass the caller or guest limit (guest=%t)", guest) {
				assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, err))
			}
			require.NoError(t, service.Unwatch(ctx, held.Token), "releasing an interest does not read")
		})
	}
}

func TestGraphWatchAPageOfABrowserIsToldByANudgeThatCarriesNothingAndReadsWhatItHolds(t *testing.T) {
	synctest.Test(t, testGraphWatchPage)
}

func testGraphWatchPage(t *testing.T) {
	rig := newWatchHostRig(t)
	page := rig.page(3, "page-1")
	watched, err := page.service.Watch(page.ctx, watchOf("busy", "load-p"))
	require.NoError(t, err)
	require.NotEmpty(t, watched.Token)

	rig.changePod(t, "busy", rig.busy)
	synctest.Wait()
	rig.clock.advance(graphquery.WatchInterval)
	emitted := page.window.emittedNudges()
	require.Len(t, emitted, 1, "one commit, one nudge")
	assert.Equal(t, graphquery.Nudge{Token: "", Data: false, Recording: false, Record: false, Ended: ""}, emitted[0], "what Wails sends to every page carries no token and no flag")
	encoded, err := json.Marshal(emitted[0])
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(encoded), "nothing at all is on the wire")
	assert.Equal(t, []string{EventGraphWatchChanged}, page.window.named)
	assert.Empty(t, page.window.nudges(), "and nothing is dispatched to a window that Wails cannot address")
	assert.Empty(t, rig.a.window.nudges(), "a native window is told nothing of a page's watch")

	delta, err := page.service.WatchNext(page.ctx, watched.Token, watched.Cursor)
	require.NoError(t, err, "the page reads what it holds with its own token")
	require.NotEmpty(t, delta.Nodes)
	assert.Equal(t, "pod-busy", delta.Nodes[0].Resource.Reference.Address.ID)

	// A watch of the page that ended is told by the words of an unknown token, which is how a page that was told nothing of which watch ended learns it.
	require.NoError(t, page.service.Unwatch(page.ctx, watched.Token))
	_, err = page.service.WatchNext(page.ctx, watched.Token, delta.Cursor)
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(t, err))
}

func TestGraphWatchAWindowThatMayNotReadAConnectionIsRefusedItAndIsToldNothingOfIt(t *testing.T) {
	rig := newWatchHostRig(t)
	watched, err := rig.a.service.Watch(rig.a.ctx, watchOf("busy", "load-a"))
	require.NoError(t, err)

	_, err = rig.b.service.Watch(rig.b.ctx, watchOf("busy", "load-b"))
	require.Error(t, err)
	assert.Equal(t, "FORBIDDEN", codeOf(t, err), "the policy of the host refuses the window the connection before a watch is held")
	_, err = rig.b.service.Watch(rig.b.ctx, GraphWatchRequest{
		Changes: &graphquery.WatchChanges{Connections: []graphquery.WatchConnection{{PluginID: "p1", Connection: "quiet", Types: nil}, {PluginID: "p1", Connection: "busy", Types: nil}}, Root: nil},
		Load:    "load-b", Replaces: "", Cursor: "",
	})
	require.Error(t, err)
	assert.Equal(t, "FORBIDDEN", codeOf(t, err), "and so does a watch that names the connection among others")

	quiet, err := rig.b.service.Watch(rig.b.ctx, watchOf("quiet", "load-b"))
	require.NoError(t, err, "it may watch the connection it may read")

	rig.changePod(t, "busy", rig.busy)
	rig.a.told(t, 1)
	assert.Empty(t, rig.b.window.nudges(), "a commit of the connection it may not read is told to it by no nudge, whatever the registry marks")
	_, err = rig.b.service.WatchNext(rig.b.ctx, watched.Token, "")
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(t, err), "and the token of the other window reads nothing for it: it is told what an unknown token is told")
	delta, err := rig.b.service.WatchNext(rig.b.ctx, quiet.Token, quiet.Cursor)
	require.NoError(t, err)
	assert.Empty(t, delta.Nodes, "the watch it holds has nothing of the connection it may not read")
	require.NoError(t, rig.b.service.Unwatch(rig.b.ctx, watched.Token), "letting go of the token of another window is no error")
	delta, err = rig.a.service.WatchNext(rig.a.ctx, watched.Token, watched.Cursor)
	require.NoError(t, err, "and has no effect: the window that holds it still reads it")
	assert.NotEmpty(t, delta.Nodes)
}

func TestGraphWatchTheWindowsOfTheHostAreTheOnlyCallersOfTheCalls(t *testing.T) {
	for name, realm := range map[string]invocation.ContextScope{
		"host":       invocation.NewScope(invocation.KindHost),
		"plugin-ui":  invocation.ForPluginUI("kubernetes", invocation.ForWindow(nil, "", nil).Principal()),
		"plugin":     invocation.ForPlugin("kubernetes"),
		"agent":      invocation.ForAgent("session-1"),
		"automation": invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", "kubernetes", "c1")),
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newHistoryFixture(t, fixtureOptions{realm: realm})
			for range cap(fixture.admission.slots) {
				fixture.admission.slots <- struct{}{}
			}
			ctx := context.Background()
			_, err := fixture.service.Watch(ctx, watchOf("c1", "load-a"))
			assert.Equal(t, "FORBIDDEN", codeOf(t, err), "Watch")
			_, err = fixture.service.WatchNext(ctx, "token", "")
			assert.Equal(t, "FORBIDDEN", codeOf(t, err), "WatchNext")
			assert.Equal(t, "FORBIDDEN", codeOf(t, fixture.service.Unwatch(ctx, "token")), "Unwatch")
			assert.Zero(t, fixture.backend.readCount(), "the history is asked nothing")
			assert.Empty(t, *fixture.validated)
		})
	}
}

func TestGraphWatchBeforeObservationAndUnwatchWithoutASlot(t *testing.T) {
	fixture := newHistoryFixture(t, fixtureOptions{})
	ctx := context.Background()
	watched, err := fixture.service.Watch(ctx, watchOf("not-connected", "load-a"))
	require.NoError(t, err, "the connection is not even open, and the watch is told when it starts to observe")
	require.NotEmpty(t, watched.Token)
	assert.Empty(t, fixture.service.slots, "registration gives its slot back")
	for range cap(fixture.service.slots) {
		fixture.service.slots <- struct{}{}
	}
	require.NoError(t, fixture.service.Unwatch(ctx, watched.Token), "and it can let go of what it asked")
	assert.Len(t, fixture.service.slots, cap(fixture.service.slots))

	_, err = fixture.service.Watch(ctx, GraphWatchRequest{Changes: &graphquery.WatchChanges{Connections: nil, Root: nil}, Load: "", Replaces: "", Cursor: ""})
	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", codeOf(t, err), "a watch of a window names the page load that takes it")
}

func TestGraphWatchAWindowHoldsAtMostItsLimitAndTheOlderLoadGoesFirst(t *testing.T) {
	rig := newWatchHostRig(t)
	for range graphquery.MaxWatchesWindow {
		_, err := rig.a.service.Watch(rig.a.ctx, watchOf("busy", "load-a"))
		require.NoError(t, err)
	}
	_, err := rig.a.service.Watch(rig.a.ctx, watchOf("busy", "load-a"))
	require.Error(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(t, err), "a window at its limit that has no older page load to let go of is refused")
	require.Empty(t, rig.a.window.nudges())

	_, err = rig.a.service.Watch(rig.a.ctx, watchOf("busy", "load-b"))
	require.NoError(t, err, "a page that is loaded again takes the place of the load it had: the older load goes")
	ended := rig.a.told(t, graphquery.MaxWatchesWindow)
	require.Len(t, ended, graphquery.MaxWatchesWindow)
	for _, nudge := range ended {
		assert.Equal(t, graphquery.EndRoom, nudge.Ended, "each watch that was let go of is told, on its own")
		assert.False(t, nudge.Data)
	}
}

func TestGraphWatchAWindowThatIsRetiredLosesItsWatchesAndTakesNoMoreAndNothingIsLeftRunning(t *testing.T) {
	rig := newWatchHostRig(t)
	before := registryGoroutines(t)
	watched, err := rig.a.service.Watch(rig.a.ctx, watchOf("busy", "load-a"))
	require.NoError(t, err)
	_, err = rig.b.service.Watch(rig.b.ctx, watchOf("quiet", "load-b"))
	require.NoError(t, err)
	assert.Greater(t, registryGoroutines(t), before, "the registry runs for as long as a watch is held")

	// What the source coordinator does when the realm retires the window.
	rig.ingest.retireWatches(rig.a.principal.Owner())
	_, err = rig.a.service.Watch(rig.a.ctx, watchOf("busy", "load-a"))
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(t, err), "a call of the window that was still running when it retired takes no watch")
	_, err = rig.a.service.WatchNext(rig.a.ctx, watched.Token, "")
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", codeOf(t, err), "its watch is gone")
	assert.Empty(t, rig.a.window.nudges(), "a window that is gone is told nothing")
	rig.changePod(t, "busy", rig.busy)
	assert.Empty(t, rig.a.window.nudges())

	rig.changePod(t, "quiet", rig.quiet)
	rig.b.told(t, 1)

	// The host is closing: the registry ends, and no goroutine of it is left.
	require.NoError(t, rig.ingest.Shutdown(context.Background()))
	if !assert.Eventually(t, func() bool { return registryGoroutines(t) <= before }, 30*time.Second, time.Millisecond, "no goroutine of the registry is left") {
		t.Fatalf("what is left: %s", strings.Join(registryStacks(t), "\n\n"))
	}
	_, err = rig.b.service.Watch(rig.b.ctx, watchOf("quiet", "load-c"))
	require.Error(t, err, "a registry that is closed takes no watch")
}

func TestGraphWatchTheNudgeIsToldToTheWindowThatHoldsTheWatchAndCarriesNothingButFlagsAndAToken(t *testing.T) {
	native := &watchWindow{Window: nil, id: 1, mu: sync.Mutex{}, told: nil, named: nil, emitted: nil}
	page := &watchPage{watchWindow: &watchWindow{Window: nil, id: 2, mu: sync.Mutex{}, told: nil, named: nil, emitted: nil}, client: "page-1"}
	clock := &watchClock{now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)}
	windows := newGraphWatchWindows(clock)
	nativeScope, pageScope := invocation.NewScope(invocation.KindWindow), invocation.NewScope(invocation.KindWindow)
	windows.remember(nativeScope.Principal(), native)
	windows.remember(pageScope.Principal(), page)

	nudge := graphquery.Nudge{Token: "token", Data: true, Recording: true, Record: true, Ended: graphquery.EndRoom}
	windows.tell(nativeScope.Principal().Owner(), nudge)
	windows.tell(pageScope.Principal().Owner(), nudge)
	windows.tell("an owner that took no watch", nudge)
	clock.advance(graphquery.WatchInterval)
	assert.Equal(t, []graphquery.Nudge{nudge}, native.nudges(), "a native window is told through its own, with the token and the flags and the end of its watch")
	assert.Empty(t, native.emitted, "and what reaches every page is not what it is told")
	assert.Empty(t, page.nudges(), "a page is not told through the window that Wails would dispatch to")
	assert.Equal(t, []graphquery.Nudge{{Token: "", Data: false, Recording: false, Record: false, Ended: ""}}, page.emitted,
		"it is told by the one way that reaches it: an event that Wails sends to every page, and so carries no token and no flag, whatever the nudge was for")

	windows.forget(nativeScope.Principal().Owner())
	windows.tell(nativeScope.Principal().Owner(), nudge)
	assert.Len(t, native.nudges(), 1, "a window that was let go of is told nothing")

	// What it carries: a token, three flags and the cause of an end, and no instant, no count, no resource and no population.
	payload := reflect.TypeFor[graphquery.Nudge]()
	names := make([]string, 0, payload.NumField())
	for i := range payload.NumField() {
		field := payload.Field(i)
		names = append(names, strings.Split(field.Tag.Get("json"), ",")[0])
		assert.Contains(t, []reflect.Kind{reflect.String, reflect.Bool}, field.Type.Kind(), "%s is a token, a flag or a cause, never an instant, a count, a list or a population", field.Name)
	}
	assert.ElementsMatch(t, []string{"token", "data", "recording", "record", "ended"}, names)
	encoded, err := json.Marshal(graphquery.Nudge{Token: "token", Data: true, Recording: true, Record: true, Ended: graphquery.EndRetired})
	require.NoError(t, err)
	var keys map[string]any
	require.NoError(t, json.Unmarshal(encoded, &keys))
	assert.Len(t, keys, 5)
}

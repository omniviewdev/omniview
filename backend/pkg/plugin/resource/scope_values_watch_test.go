package resource

import (
	"context"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The live values of a scope dimension (SC1, S5b). A window that shows the control of a dimension asks the host to watch it (WatchScopeValues); the plugin's side says THAT the values changed (resource.ScopeValuesWatcher) and the host
// passes it on as one event without values (EventScopeValuesChanged). These tests play the plugin: every call of its WatchScopeValues is handed to the test, which signals, ends it, or lets its context end it, and every wait the host
// would make before it opens a watch again is the test's to end (`reopenClock`). Nothing here waits on time to decide a result.

func zoneRoute() resource.AccessRoute { return resource.AccessRoute{Connection: "conn-1"} }

// zoneChanged is what the event says when the values of the dimension of the one connection of these tests changed.
func zoneChanged() ScopeValuesChangedPayload {
	return ScopeValuesChangedPayload{PluginID: "p1", ConnectionID: "conn-1", Dimension: "zone"}
}

func zoneKey() scopeValuesKey {
	return scopeValuesKey{pluginID: "p1", route: zoneRoute(), dimension: "zone"}
}

// scopeWatchCall is one call of the provider's WatchScopeValues, as the plugin's side of it: what the host gave it (the context, with the revision of the catalog it pinned, and the callback to signal with), the way to end it, and `returned`,
// which closes when the plugin's call has returned.
type scopeWatchCall struct {
	ctx       context.Context
	route     resource.AccessRoute
	dimension string
	revision  string
	changed   func()
	end       chan error
	returned  chan struct{}
}

// scopeWatchProvider is a provider that watches the values of a scope dimension. A plugin over the wire ends a watch the host cancelled with its own CANCELLED, which is no context error (`wire`).
type scopeWatchProvider struct {
	*mockProvider
	calls chan *scopeWatchCall
	wire  bool
}

func newScopeWatchProvider() *scopeWatchProvider {
	return &scopeWatchProvider{mockProvider: &mockProvider{CatalogFunc: scopeValuesCatalog("zone")}, calls: make(chan *scopeWatchCall, 16), wire: false}
}

// cancelled is how the plugin's side answers when the context it was given ended.
func (p *scopeWatchProvider) cancelled(ctx context.Context) error {
	if p.wire {
		return resource.NewError("CANCELLED", "The watch was cancelled.")
	}
	return ctx.Err()
}

func (p *scopeWatchProvider) WatchScopeValues(ctx context.Context, route resource.AccessRoute, dimension string, changed func()) error {
	revision, _ := resource.CatalogRevisionFromContext(ctx)
	call := &scopeWatchCall{ctx: ctx, route: route, dimension: dimension, revision: revision, changed: changed, end: make(chan error, 1), returned: make(chan struct{})}
	defer close(call.returned)
	select {
	case p.calls <- call:
	case <-ctx.Done():
		return p.cancelled(ctx)
	}
	select {
	case err := <-call.end:
		return err
	case <-ctx.Done():
		return p.cancelled(ctx)
	}
}

// next is the plugin's side of the call the host opened next. The wait only bounds a test that failed: it decides nothing.
func (p *scopeWatchProvider) next(t *testing.T) *scopeWatchCall {
	t.Helper()
	select {
	case call := <-p.calls:
		return call
	case <-time.After(5 * time.Second):
		t.Fatal("the host opened no watch")
		return nil
	}
}

// reopenClock is the host's clock for the wait before it opens a watch again: each wait it asks for is told to the test (`asked`) and ends when the test sends on `fire`. Its time (`now`) moves only when the test says so
// (`advance`, and `tick`, which moves it on with each read): a pass lives as long as the test makes it.
type reopenClock struct {
	asked chan time.Duration
	fire  chan time.Time
	mu    sync.Mutex
	at    time.Time
	// reads, once tellReads has been called, is told of every read of the time.
	reads chan struct{}
	// step is how far each read of the time moves it on (tick).
	step time.Duration
}

func (c *reopenClock) after(wait time.Duration) <-chan time.Time {
	c.asked <- wait
	return c.fire
}

func (c *reopenClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reads != nil {
		select {
		case c.reads <- struct{}{}:
		default:
		}
	}
	at := c.at
	c.at = c.at.Add(c.step)
	return at
}

// tellReads is the channel that is told of every read of the time from now on: the reads that find it full are not told.
func (c *reopenClock) tellReads() <-chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads = make(chan struct{}, 16)
	return c.reads
}

// tick makes each read of the time move it on by step, so that two reads one after the other are not at the same time.
func (c *reopenClock) tick(step time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.step = step
}

func (c *reopenClock) advance(by time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(by)
}

type scopeWatchFixture struct {
	ctrl     *controller
	events   *recordingEmitter
	provider *scopeWatchProvider
	clock    *reopenClock
}

// newScopeWatchFixture is a host with one plugin, p1, whose provider watches the dimension zone of every connection, and a clock the test fires.
func newScopeWatchFixture(t *testing.T) *scopeWatchFixture {
	t.Helper()
	ctrl, events := newTestControllerWithEmitter(t)
	provider := newScopeWatchProvider()
	registerMockPlugin(ctrl, "p1", provider)
	clock := &reopenClock{asked: make(chan time.Duration, 8), fire: make(chan time.Time), at: time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)}
	ctrl.scopeWatches.after = clock.after
	ctrl.scopeWatches.now = clock.now
	t.Cleanup(ctrl.scopeWatches.stopAll)
	return &scopeWatchFixture{ctrl: ctrl, events: events, provider: provider, clock: clock}
}

func windowContext(window *invocation.Scope) context.Context {
	return window.Context(context.Background())
}

func newWindow() *invocation.Scope { return invocation.NewScope(invocation.KindWindow) }

// watch is a window's interest in the values of zone in conn-1, which the host admitted.
func (f *scopeWatchFixture) watch(t *testing.T, window *invocation.Scope) string {
	t.Helper()
	id, err := f.ctrl.WatchScopeValues(windowContext(window), "p1", zoneRoute(), "zone")
	require.NoError(t, err)
	require.NotEmpty(t, id)
	return id
}

func (f *scopeWatchFixture) unwatch(t *testing.T, window *invocation.Scope, id string) {
	t.Helper()
	require.NoError(t, f.ctrl.CloseScopeValuesWatch(windowContext(window), "p1", id))
}

// registered is how many watches and interests the host holds.
func (f *scopeWatchFixture) registered() (int, int) {
	f.ctrl.scopeWatches.mu.Lock()
	defer f.ctrl.scopeWatches.mu.Unlock()
	return len(f.ctrl.scopeWatches.watches), len(f.ctrl.scopeWatches.interests)
}

func (f *scopeWatchFixture) watchOf(key scopeValuesKey) *scopeValuesWatch {
	f.ctrl.scopeWatches.mu.Lock()
	defer f.ctrl.scopeWatches.mu.Unlock()
	return f.ctrl.scopeWatches.watches[key]
}

func (f *scopeWatchFixture) changes() int { return f.events.CountEvents(EventScopeValuesChanged) }

func (f *scopeWatchFixture) waitChanges(t *testing.T, n int) {
	t.Helper()
	for _, event := range f.events.WaitForNEvents(t, EventScopeValuesChanged, n, 5*time.Second) {
		assert.Equal(t, []any{zoneChanged()}, event.Data)
	}
}

// retire is what the plugin starting again does to the generation a watch was opened on: it is retired, and a provider takes its place.
func (f *scopeWatchFixture) retire() *scopeWatchProvider {
	successor := newScopeWatchProvider()
	registerMockPlugin(f.ctrl, "p1", successor)
	return successor
}

// generation is the generation of the plugin that is current.
func (f *scopeWatchFixture) generation() *pluginState {
	f.ctrl.pluginsMu.RLock()
	defer f.ctrl.pluginsMu.RUnlock()
	return f.ctrl.plugins["p1"]
}

// unavailableAfter is the end of a plugin's call that returned, with an error, the given time after now.
func (f *scopeWatchFixture) unavailableAfter(after time.Duration) scopeWatchEnd {
	return scopeWatchEnd{err: resource.NewError("UNAVAILABLE", "The plugin cannot watch now."), at: f.clock.now().Add(after)}
}

func waitFor(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not happen", what)
	}
}

func (f *scopeWatchFixture) waitAsked(t *testing.T) time.Duration {
	t.Helper()
	select {
	case wait := <-f.clock.asked:
		return wait
	case <-time.After(5 * time.Second):
		t.Fatal("the host asked the clock for no wait")
		return 0
	}
}

func (f *scopeWatchFixture) fire(t *testing.T) {
	t.Helper()
	select {
	case f.clock.fire <- time.Time{}:
	case <-time.After(5 * time.Second):
		t.Fatal("the host waits for no clock")
	}
}

func TestScopeValuesWatch_OneWatchServesEveryInterestAndEndsWithTheLast(t *testing.T) {
	f := newScopeWatchFixture(t)
	first, second := newWindow(), newWindow()

	idFirst := f.watch(t, first)
	call := f.provider.next(t)
	assert.Equal(t, zoneRoute(), call.route)
	assert.Equal(t, "zone", call.dimension)
	catalog, err := f.ctrl.Catalog(testInvocationContext(), "p1", resource.CatalogRequest{Route: zoneRoute()})
	require.NoError(t, err)
	assert.Equal(t, catalog.Revision, call.revision, "the watch pins the revision of the route's catalog")

	idSecond := f.watch(t, second)
	assert.NotEqual(t, idFirst, idSecond)
	watches, interests := f.registered()
	assert.Equal(t, 1, watches, "two interests in one dimension of one connection are one watch")
	assert.Equal(t, 2, interests)
	watch := f.watchOf(zoneKey())
	require.NotNil(t, watch)

	// One of the two lets go: the watch stays, and the signal still tells the windows.
	f.unwatch(t, first, idFirst)
	require.NoError(t, call.ctx.Err())
	call.changed()
	f.waitChanges(t, 1)

	// The last lets go: the watch ends and nothing opens it again.
	f.unwatch(t, second, idSecond)
	waitFor(t, call.ctx.Done(), "the end of the plugin's watch")
	waitFor(t, watch.done, "the end of the host's watch")
	assert.Empty(t, f.provider.calls, "the watch was opened once")
	assert.Empty(t, f.clock.asked)
	watches, interests = f.registered()
	assert.Zero(t, watches)
	assert.Zero(t, interests)
	assert.Equal(t, 1, f.changes(), "the host says nothing of its own: one signal is one event")
}

// A burst of signals must not hold the plugin's callback: the SDK calls it on the goroutine that reads the stream. The consumer of the signals is held in the event here, as it is when the app delivers events slowly.
func TestScopeValuesWatch_ChangedNeverBlocksTheProvider(t *testing.T) {
	f := newScopeWatchFixture(t)
	held := newHeldEmitter(t, f.events)
	held.holding.Store(true)
	f.ctrl.emitter = held
	f.watch(t, newWindow())
	call := f.provider.next(t)

	call.changed()
	waitFor(t, held.entered, "the consumer's first event")
	burst := make(chan struct{})
	go func() {
		defer close(burst)
		for range 1000 {
			call.changed()
		}
	}()
	waitFor(t, burst, "a burst of signals")

	held.letGoOfAll()
	f.waitChanges(t, 2)
	assert.Equal(t, 2, f.changes(), "the burst while an event was held is one more event, not a thousand")
}

// heldEmitter holds each event it is given while `holding` is set, until the test lets it go: a send on `release` lets one go, and letGoOfAll lets every one go from then on. It registers letGoOfAll as a cleanup of the test, so a test that fails
// with an event held does not leave the consumer of the signals blocked in it for good, and the plugin's callback behind it.
type heldEmitter struct {
	inner   *recordingEmitter
	holding atomic.Bool
	entered chan struct{}
	release chan struct{}
	letGo   sync.Once
}

func newHeldEmitter(t *testing.T, inner *recordingEmitter) *heldEmitter {
	t.Helper()
	held := &heldEmitter{inner: inner, entered: make(chan struct{}, 4), release: make(chan struct{})}
	t.Cleanup(held.letGoOfAll)
	return held
}

func (e *heldEmitter) letGoOfAll() {
	e.holding.Store(false)
	e.letGo.Do(func() { close(e.release) })
}

func (e *heldEmitter) Emit(key string, data ...any) {
	if e.holding.Load() {
		e.entered <- struct{}{}
		<-e.release
	}
	e.inner.Emit(key, data...)
}

// A change the plugin signalled just before its call returned is pending when the pass handles the end (it calls changed before it returns), and a select that finds both ready may take the end first. The change is told before the end is handled:
// after an outage that was told already nothing else tells the windows, and a window that was never told of a change reads it only when a picker opens. The pass is handed the change and the end both already there, which is the end-first order,
// so that nothing about when the plugin's call returned decides whether this path is taken.
func TestScopeValuesWatch_AChangeSignalledJustBeforeTheEndIsToldBeforeTheEndIsHandled(t *testing.T) {
	f := newScopeWatchFixture(t)
	signalled := make(chan struct{}, 1)
	signalled <- struct{}{}
	var liveSince time.Time

	liveFor, err := f.ctrl.endScopeValuesPass(context.Background(), zoneKey(), f.generation(), f.clock.now, &liveSince, signalled, f.unavailableAfter(time.Second))

	assert.Equal(t, "UNAVAILABLE", resource.ErrorCode(err), "the end is the plugin's own")
	assert.Equal(t, 1, f.changes(), "the change signalled just before the end is told")
	assert.Equal(t, time.Second, liveFor, "and it showed the watch was live, from then to the end")
	assert.Empty(t, signalled, "and the mark is taken")
}

// The relay takes the end the same way whichever of a change that is pending and the end it looks at first, which is chance when both are there: each of many passes tells the change once and answers the end.
func TestScopeValuesWatch_TheRelayTellsAChangePendingWithTheEndWhicheverItTakesFirst(t *testing.T) {
	f := newScopeWatchFixture(t)
	generation := f.generation()
	for throw := 1; throw <= 64; throw++ {
		signalled, ended := make(chan struct{}, 1), make(chan scopeWatchEnd, 1)
		signalled <- struct{}{}
		ended <- f.unavailableAfter(time.Second)

		liveFor, err := f.ctrl.relayScopeValuesWatch(context.Background(), context.Background(), zoneKey(), generation, f.clock.now, signalled, ended)

		require.Equal(t, "UNAVAILABLE", resource.ErrorCode(err), "throw %d", throw)
		require.Equal(t, throw, f.changes(), "throw %d: the change is told once", throw)
		require.Equal(t, time.Second, liveFor, "throw %d", throw)
	}
}

// passResult is what one pass of a watch answers: how long the watch was live, from its first signal that was told to its end (zero when it never was), and how it ended.
type passResult struct {
	liveFor time.Duration
	err     error
}

// runPass runs one pass of the watch of zone on its own, with no loop around it, so that what it answers and what it tells are all there is to see. Its result is sent when it ends.
func (f *scopeWatchFixture) runPass() <-chan passResult {
	done := make(chan passResult, 1)
	go func() {
		_, liveFor, err := f.ctrl.openScopeValuesWatch(invocation.HostContext(context.Background()), zoneKey(), f.clock.now)
		done <- passResult{liveFor: liveFor, err: err}
	}()
	return done
}

func waitPass(t *testing.T, done <-chan passResult) passResult {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(5 * time.Second):
		t.Fatal("the pass did not end")
		return passResult{}
	}
}

// What is pending with the end of a watch goes through the checks any signal does: a change of a generation that was retired says nothing and does not show that the watch was live, and the answer is that the generation is gone, whichever of the change
// and the end the host looks at first.
func TestScopeValuesWatch_AChangeSignalledJustBeforeTheEndOfARetiredGenerationIsNotTold(t *testing.T) {
	f := newScopeWatchFixture(t)
	generation := f.generation()
	f.retire()

	t.Run("the end is handled with the change pending", func(t *testing.T) {
		signalled := make(chan struct{}, 1)
		signalled <- struct{}{}
		var liveSince time.Time

		liveFor, err := f.ctrl.endScopeValuesPass(context.Background(), zoneKey(), generation, f.clock.now, &liveSince, signalled, f.unavailableAfter(time.Second))

		assert.Equal(t, "RESET_REQUIRED", resource.ErrorCode(err), "the generation is gone, and that is the answer, not the plugin's own end")
		assert.Zero(t, f.changes())
		assert.Zero(t, liveFor, "a change that was not told does not show the watch was live")
	})
	t.Run("the relay takes either first", func(t *testing.T) {
		for throw := 1; throw <= 64; throw++ {
			signalled, ended := make(chan struct{}, 1), make(chan scopeWatchEnd, 1)
			signalled <- struct{}{}
			ended <- f.unavailableAfter(time.Second)

			liveFor, err := f.ctrl.relayScopeValuesWatch(context.Background(), context.Background(), zoneKey(), generation, f.clock.now, signalled, ended)

			require.Equal(t, "RESET_REQUIRED", resource.ErrorCode(err), "throw %d", throw)
			require.Zero(t, f.changes(), "throw %d: nothing of the generation that was retired is told", throw)
			require.Zero(t, liveFor, "throw %d", throw)
		}
	})
}

// A watch is live from the moment it signalled, and not from when the windows were told: the consumer of the events can be slow, and what it takes is no time the watch was not live.
func TestScopeValuesWatch_AWatchIsLiveFromTheMomentItSignalledNotFromWhenTheWindowsWereTold(t *testing.T) {
	f := newScopeWatchFixture(t)
	held := newHeldEmitter(t, f.events)
	f.ctrl.emitter = held
	done := f.runPass()
	call := f.provider.next(t)
	held.holding.Store(true)
	call.changed()
	waitFor(t, held.entered, "the first signal in the consumer")

	f.clock.advance(time.Minute)
	held.letGoOfAll()
	call.end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")

	assert.Equal(t, time.Minute, waitPass(t, done).liveFor)
}

// A signal that is stale (its connection's configuration moved on) says nothing, and so it does not show that the watch was live either.
func TestScopeValuesWatch_AStaleFirstSignalDoesNotShowTheWatchWasLive(t *testing.T) {
	f := newScopeWatchFixture(t)
	f.clock.tick(time.Second)
	done := f.runPass()
	call := f.provider.next(t)
	f.ctrl.pluginsMu.Lock()
	f.ctrl.plugins["p1"].sourceEpoch = map[string]uint64{"conn-1": 7}
	f.ctrl.pluginsMu.Unlock()

	call.changed()

	result := waitPass(t, done)
	assert.Equal(t, "RESET_REQUIRED", resource.ErrorCode(result.err))
	assert.Zero(t, result.liveFor, "the watch was never live")
	assert.Zero(t, f.changes())
}

func TestScopeValuesWatch_OpensNothingWhereThePluginStatesNoWatch(t *testing.T) {
	t.Run("a provider that implements the watch but whose plugin did not state the trait", func(t *testing.T) {
		// A transport client satisfies the interface whatever the plugin behind it says: the host asks the features it negotiated, never the type.
		f := newScopeWatchFixture(t)
		f.ctrl.pluginsMu.Lock()
		state := f.ctrl.plugins["p1"]
		state.features, state.featuresReady = resource.FeatureSet{Traits: []resource.Feature{resource.FeatureScopeValues}}, true
		f.ctrl.pluginsMu.Unlock()

		_, err := f.ctrl.WatchScopeValues(windowContext(newWindow()), "p1", zoneRoute(), "zone")

		require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
		watches, interests := f.registered()
		assert.Zero(t, watches)
		assert.Zero(t, interests)
		assert.Empty(t, f.provider.calls)
	})
	t.Run("a provider that cannot watch", func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		registerMockPlugin(ctrl, "plain", &mockProvider{CatalogFunc: scopeValuesCatalog("zone")})

		_, err := ctrl.WatchScopeValues(windowContext(newWindow()), "plain", zoneRoute(), "zone")

		require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
		assert.Empty(t, ctrl.scopeWatches.watches)
	})
}

func TestScopeValuesWatch_RefusesADimensionTheRouteDoesNotDeclare(t *testing.T) {
	f := newScopeWatchFixture(t)

	_, err := f.ctrl.WatchScopeValues(windowContext(newWindow()), "p1", zoneRoute(), "band")

	require.Equal(t, "UNSUPPORTED", requireAppError(t, err).Code)
	watches, interests := f.registered()
	assert.Zero(t, watches)
	assert.Zero(t, interests)
	assert.Empty(t, f.provider.calls, "the provider is asked to watch a dimension its catalog does not declare")
}

func TestScopeValuesWatch_AdmissionRefusesAForeignPluginAndConnection(t *testing.T) {
	f := newScopeWatchFixture(t)
	foreign := newScopeWatchProvider()
	registerMockPlugin(f.ctrl, "p2", foreign)
	var open atomic.Bool
	open.Store(true)
	f.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if !open.Load() || target.Provider != "p1" || target.Connection != "conn-1" || target.Scope["dimension"] != "zone" {
			return errors.New("denied")
		}
		return nil
	}))
	window := newWindow()

	_, err := f.ctrl.WatchScopeValues(windowContext(window), "p2", zoneRoute(), "zone")
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	_, err = f.ctrl.WatchScopeValues(windowContext(window), "p1", resource.AccessRoute{Connection: "conn-2"}, "zone")
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
	watches, interests := f.registered()
	assert.Zero(t, watches)
	assert.Zero(t, interests)
	assert.Empty(t, foreign.calls)
	assert.Empty(t, f.provider.calls)

	id := f.watch(t, window)
	f.provider.next(t)

	// Letting go is admitted as the interest's own target is: a refusal leaves the interest where it was.
	open.Store(false)
	require.Equal(t, "FORBIDDEN", requireAppError(t, f.ctrl.CloseScopeValuesWatch(windowContext(window), "p1", id)).Code)
	_, interests = f.registered()
	assert.Equal(t, 1, interests)
}

func TestScopeValuesWatch_RetiringAWindowReleasesItsInterestsAndNoOthers(t *testing.T) {
	f := newScopeWatchFixture(t)
	leaving, staying := newWindow(), newWindow()
	f.watch(t, leaving)
	f.watch(t, leaving)
	f.watch(t, staying)
	call := f.provider.next(t)
	watch := f.watchOf(zoneKey())

	f.ctrl.RetireSourceOwner("")
	f.ctrl.RetireSourceOwner("unknown-owner")
	f.ctrl.RetireSourceOwner(leaving.Principal().Owner())
	f.ctrl.RetireSourceOwner(leaving.Principal().Owner())

	watches, interests := f.registered()
	assert.Equal(t, 1, watches)
	assert.Equal(t, 1, interests, "the window's two interests are gone and the other window's is not")
	require.NoError(t, call.ctx.Err())
	call.changed()
	f.waitChanges(t, 1)

	// A call of the retired window that was still running cannot take an interest after its window is gone.
	_, err := f.ctrl.WatchScopeValues(windowContext(leaving), "p1", zoneRoute(), "zone")
	require.Equal(t, "NOT_FOUND", requireAppError(t, err).Code)

	f.ctrl.RetireSourceOwner(staying.Principal().Owner())
	waitFor(t, call.ctx.Done(), "the end of the plugin's watch")
	waitFor(t, watch.done, "the end of the host's watch")
	watches, interests = f.registered()
	assert.Zero(t, watches)
	assert.Zero(t, interests)
}

func TestScopeValuesWatch_ThePageOfAWindowThatIsOverLeavesNoInterestAndTheNextTakesItsOwn(t *testing.T) {
	f := newScopeWatchFixture(t)
	reloading, other := newWindow(), newWindow()
	f.watch(t, other)
	f.provider.next(t)
	for range 10 {
		f.watch(t, reloading)
		f.ctrl.EndSourcePage(reloading.Principal().Owner())
	}
	_, interests := f.registered()
	assert.Equal(t, 1, interests, "the other window's")
	f.watch(t, reloading)
	_, interests = f.registered()
	assert.Equal(t, 2, interests)
}

func TestScopeValuesWatch_ALetGoTouchesOnlyTheCallersOwnInterestInThePluginItNames(t *testing.T) {
	f := newScopeWatchFixture(t)
	owner, other := newWindow(), newWindow()
	id := f.watch(t, owner)
	call := f.provider.next(t)

	require.NoError(t, f.ctrl.CloseScopeValuesWatch(windowContext(other), "p1", id), "another window's let go is no error and no effect")
	require.NoError(t, f.ctrl.CloseScopeValuesWatch(windowContext(owner), "p2", id), "an id is the interest of one plugin")
	require.NoError(t, f.ctrl.CloseScopeValuesWatch(windowContext(owner), "p1", "no-such-interest"))
	_, interests := f.registered()
	assert.Equal(t, 1, interests)
	require.NoError(t, call.ctx.Err())

	f.unwatch(t, owner, id)
	f.unwatch(t, owner, id)
	waitFor(t, call.ctx.Done(), "the end of the plugin's watch")
}

func TestScopeValuesWatch_AWindowAsksForAtMostSomeWatches(t *testing.T) {
	f := newScopeWatchFixture(t)
	window, other := newWindow(), newWindow()
	var ids []string
	for range maxScopeValuesInterestsPerOwner {
		ids = append(ids, f.watch(t, window))
	}

	_, err := f.ctrl.WatchScopeValues(windowContext(window), "p1", zoneRoute(), "zone")
	require.Equal(t, "RESOURCE_LIMIT", requireAppError(t, err).Code)
	f.watch(t, other)
	f.unwatch(t, window, ids[0])
	f.watch(t, window)
}

func TestScopeValuesWatch_GenerationRetirementCancelsTheWatchAndTheNextGenerationGetsOne(t *testing.T) {
	f := newScopeWatchFixture(t)
	f.watch(t, newWindow())
	call := f.provider.next(t)

	successor := f.retire()

	waitFor(t, call.ctx.Done(), "the cancel of the retired generation's watch")
	// The list may have changed while the plugin was away: the windows are told once, and the host asks for the wait.
	assert.Equal(t, time.Second, f.waitAsked(t))
	f.waitChanges(t, 1)
	assert.Equal(t, 1, f.changes())
	f.fire(t)
	again := successor.next(t)
	assert.Equal(t, zoneRoute(), again.route)
	again.changed()
	f.waitChanges(t, 2)
}

func TestScopeValuesWatch_AnAbnormalEndIsToldOnceAndOpenedAgainOnTheClock(t *testing.T) {
	f := newScopeWatchFixture(t)
	f.watch(t, newWindow())

	// An error before the watch was ever live: told once, then the host waits as long as it said it would and opens it again.
	f.provider.next(t).end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")
	assert.Equal(t, time.Second, f.waitAsked(t))
	assert.Equal(t, 1, f.changes())
	assert.Empty(t, f.provider.calls, "the host does not open the watch before its clock says so")
	f.fire(t)

	// The next one fails too, and the host waits longer. Nothing is told again while the watch is not live: one outage is one event.
	f.provider.next(t).end <- errors.New("transport closed")
	assert.Equal(t, 5*time.Second, f.waitAsked(t))
	assert.Equal(t, 1, f.changes())
	f.fire(t)

	// A watch that went live and stayed so as long as the longest wait is a new beginning: its signal is told, and when it ends without an error (a plugin that ends it on its own) that is an outage again, told once, with the first wait.
	live := f.provider.next(t)
	live.changed()
	f.waitChanges(t, 2)
	f.clock.advance(scopeValuesReopenSlowest)
	live.end <- nil
	assert.Equal(t, time.Second, f.waitAsked(t))
	assert.Equal(t, 3, f.changes())
	f.fire(t)
	f.provider.next(t)
}

// A watch that says it is live and then ends, over and over (the plugin's health monitor is unhealthy, say), is one outage that goes on: it does not begin again with every signal. The waits grow to the longest and stay
// there, and the windows are told of the outage once, besides each signal.
func TestScopeValuesWatch_AWatchThatSignalsAndEndsIsOneOutageThatGoesOn(t *testing.T) {
	f := newScopeWatchFixture(t)
	f.watch(t, newWindow())

	for pass, wait := range []time.Duration{time.Second, 5 * time.Second, 15 * time.Second, 15 * time.Second, 15 * time.Second, 15 * time.Second} {
		call := f.provider.next(t)
		call.changed()
		// The signals so far, and the outage, which is told when the first pass ends.
		told := 0
		if pass > 0 {
			told = 1
		}
		f.waitChanges(t, pass+1+told)
		call.end <- resource.NewError("UNAVAILABLE", "The plugin's health monitor is unhealthy.")
		assert.Equal(t, wait, f.waitAsked(t), "the wait after the end of pass %d", pass+1)
		assert.Equal(t, pass+2, f.changes(), "the signals of the passes so far, and the outage once")
		f.fire(t)
	}
}

// A watch is a new beginning only if it was live and stayed open for as long as the longest wait. A pass that ended sooner is the outage going on, whatever it said; one that never said it was live shows nothing healthy,
// however long it ran.
func TestScopeValuesWatch_OnlyAWatchThatStayedLiveAsLongAsTheLongestWaitIsANewBeginning(t *testing.T) {
	for _, pass := range []struct {
		name   string
		signal bool
		lived  time.Duration
		fresh  bool
	}{
		{"live, a moment short of the longest wait", true, scopeValuesReopenSlowest - time.Nanosecond, false},
		{"live, as long as the longest wait", true, scopeValuesReopenSlowest, true},
		{"live, much longer", true, 100 * scopeValuesReopenSlowest, true},
		{"never live, however long", false, 100 * scopeValuesReopenSlowest, false},
	} {
		t.Run(pass.name, func(t *testing.T) {
			f := newScopeWatchFixture(t)
			f.watch(t, newWindow())
			// An outage: told once, and its first wait is over.
			f.provider.next(t).end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")
			assert.Equal(t, time.Second, f.waitAsked(t))
			f.fire(t)

			call := f.provider.next(t)
			signals := 0
			if pass.signal {
				call.changed()
				signals = 1
				f.waitChanges(t, 1+signals)
			}
			f.clock.advance(pass.lived)
			call.end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")

			if pass.fresh {
				assert.Equal(t, time.Second, f.waitAsked(t), "a new beginning waits as the first outage did")
				assert.Equal(t, 1+signals+1, f.changes(), "and is told as a new outage")
			} else {
				assert.Equal(t, 5*time.Second, f.waitAsked(t), "the outage goes on")
				assert.Equal(t, 1+signals, f.changes(), "and is not told again")
			}
		})
	}
}

// slowToPrepare makes the preparation of the next pass of a watch (it reads the route's catalog) take all but one second of the longest wait on the fixture's clock, once, when `slow` is set.
func (f *scopeWatchFixture) slowToPrepare(slow *atomic.Bool) func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
	return func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
		if slow.CompareAndSwap(true, false) {
			f.clock.advance(scopeValuesReopenSlowest - time.Second)
		}
		return scopeValuesCatalog("zone")(ctx, request)
	}
}

// A watch is live from its first signal, and that is where "as long as the longest wait" is counted from: a pass whose opening was slow (the plugin took its time to answer the catalog) and whose watch then ends a second after it signalled was
// live for a second, and the outage goes on. Counted from before the opening it would be a new beginning: the waits would start again at one second, the outage would be told again, and a reset would be pinned again at once.
func TestScopeValuesWatch_HowLongAWatchStayedLiveIsCountedFromItsFirstSignalNotFromBeforeItsOpening(t *testing.T) {
	t.Run("an ordinary end goes on waiting longer and is not told again", func(t *testing.T) {
		f := newScopeWatchFixture(t)
		var slow atomic.Bool
		f.provider.setCatalog(f.slowToPrepare(&slow))
		f.watch(t, newWindow())

		// An outage: told once, and its first wait is over.
		f.provider.next(t).end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")
		assert.Equal(t, time.Second, f.waitAsked(t))
		assert.Equal(t, 1, f.changes())
		slow.Store(true)
		f.fire(t)

		// The next pass takes 14 s to prepare, its watch signals, and it ends a second later.
		call := f.provider.next(t)
		call.changed()
		f.waitChanges(t, 2)
		f.clock.advance(time.Second)
		call.end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")

		assert.Equal(t, 5*time.Second, f.waitAsked(t), "the outage goes on")
		assert.Equal(t, 2, f.changes(), "and is not told again")
	})
	t.Run("a reset after the stale pin is waited out and is not pinned again at once", func(t *testing.T) {
		f := newScopeWatchFixture(t)
		var slow atomic.Bool
		f.provider.setCatalog(f.slowToPrepare(&slow))
		f.watch(t, newWindow())

		// The first reset of an outage is a stale pin: pinned again at once, with no wait and nothing told. The next pass is the slow one: it is armed once this one is open.
		first := f.provider.next(t)
		slow.Store(true)
		first.end <- resource.NewError("RESET_REQUIRED", "The catalog revision is stale.")
		call := f.provider.next(t)
		assert.Empty(t, f.clock.asked)
		assert.Zero(t, f.changes())

		// That pass takes 14 s to prepare, its watch signals, and it is reset a second later: the pin was used.
		call.changed()
		f.waitChanges(t, 1)
		f.clock.advance(time.Second)
		call.end <- resource.NewError("RESET_REQUIRED", "The catalog revision is stale.")

		assert.Equal(t, time.Second, f.waitAsked(t), "the second reset of the outage waits")
		assert.Equal(t, 2, f.changes(), "and is told")
	})
	t.Run("a watch that signalled again later was live from its first signal", func(t *testing.T) {
		f := newScopeWatchFixture(t)
		f.watch(t, newWindow())
		f.provider.next(t).end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")
		assert.Equal(t, time.Second, f.waitAsked(t))
		f.fire(t)

		// It signals when it is live, and again 14 s later, and it ends a second after that: it stayed live for the whole of the longest wait.
		call := f.provider.next(t)
		call.changed()
		f.waitChanges(t, 2)
		f.clock.advance(scopeValuesReopenSlowest - time.Second)
		call.changed()
		f.waitChanges(t, 3)
		f.clock.advance(time.Second)
		call.end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")

		assert.Equal(t, time.Second, f.waitAsked(t), "a new beginning waits as the first outage did")
		assert.Equal(t, 4, f.changes(), "and is told as a new outage")
	})
}

// How long a watch stayed live is counted to where the plugin's call returned, and not to when the host got round to its end, which a consumer of the events that is slow can put long after: a watch that signalled and ended a second later was
// live for a second, however long the consumer held the host in the event, and the outage goes on. Counted to when the host got round to the end, it would be a new beginning: the waits would start again at one second and the outage
// would be told again.
func TestScopeValuesWatch_HowLongAWatchStayedLiveIsCountedToWhereItsCallReturnedNotToWhenTheHostGotRoundToTheEnd(t *testing.T) {
	f := newScopeWatchFixture(t)
	held := newHeldEmitter(t, f.events)
	f.ctrl.emitter = held
	f.watch(t, newWindow())

	// An outage: told once, and its first wait is over.
	f.provider.next(t).end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")
	assert.Equal(t, time.Second, f.waitAsked(t))
	f.fire(t)

	// The next pass signals, and the consumer of the event is held in it. The plugin's call returns a second later, and the consumer is let go fifteen seconds after that.
	call := f.provider.next(t)
	held.holding.Store(true)
	call.changed()
	waitFor(t, held.entered, "the signal in the consumer")
	reads := f.clock.tellReads()
	f.clock.advance(time.Second)
	call.end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")
	waitFor(t, reads, "the host's read of the time where the plugin's call returned")
	f.clock.advance(scopeValuesReopenSlowest)
	held.letGoOfAll()

	assert.Equal(t, 5*time.Second, f.waitAsked(t), "the outage goes on")
	assert.Equal(t, 2, f.changes(), "and is not told again")
}

// Whether an end is the host's own is for the host's context to say. The plugin's CANCELLED, which a stopped connection ends its watch with, is an error like another over the wire; and the plugin's answer to
// a watch the host cancelled is that CANCELLED too, which is no outage.
func TestScopeValuesWatch_OnlyTheHostsOwnContextMakesAnEndItsOwn(t *testing.T) {
	f := newScopeWatchFixture(t)
	f.provider.wire = true
	window := newWindow()
	id := f.watch(t, window)
	watch := f.watchOf(zoneKey())

	// The plugin ends it with CANCELLED while a window still asks: the host did not cancel it, so it is an end like another.
	f.provider.next(t).end <- resource.NewError("CANCELLED", "The connection stopped.")
	assert.Equal(t, time.Second, f.waitAsked(t))
	assert.Equal(t, 1, f.changes())
	f.fire(t)
	second := f.provider.next(t)

	// The host cancels it, and the plugin answers with its CANCELLED: no event, no wait, and the loop is over.
	f.unwatch(t, window, id)
	waitFor(t, second.ctx.Done(), "the end of the plugin's watch")
	waitFor(t, watch.done, "the end of the host's watch")
	assert.Empty(t, f.clock.asked)
	assert.Equal(t, 1, f.changes())
}

func TestScopeValuesWatch_ResetRequiredPinsTheCatalogAgainAndOpensAtOnce(t *testing.T) {
	f := newScopeWatchFixture(t)
	var revision atomic.Int32
	revision.Store(1)
	f.provider.setCatalog(func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
		catalog, err := scopeValuesCatalog("zone")(ctx, request)
		catalog.Revision = "r" + strconv.Itoa(int(revision.Load()))
		return catalog, err
	})
	f.watch(t, newWindow())
	first := f.provider.next(t)

	// The plugin's catalog moved on: the revision the watch was opened with is stale. The host pins the current one and opens it again, with no wait and no event: the new watch's own signal tells the windows.
	revision.Store(2)
	first.end <- resource.NewError("RESET_REQUIRED", "The catalog revision is stale.")
	second := f.provider.next(t)
	current, err := f.ctrl.Catalog(testInvocationContext(), "p1", resource.CatalogRequest{Route: zoneRoute()})
	require.NoError(t, err)
	assert.NotEqual(t, first.revision, second.revision)
	assert.Equal(t, current.Revision, second.revision)
	assert.Empty(t, f.clock.asked)
	assert.Zero(t, f.changes())

	// A second reset in a row, with no signal between, is not a stale pin any more: it waits, and is told.
	second.end <- resource.NewError("RESET_REQUIRED", "Still stale.")
	assert.Equal(t, time.Second, f.waitAsked(t))
	assert.Equal(t, 1, f.changes())
	f.fire(t)

	// Once a watch has been live for as long as the longest wait, the next reset is a stale pin again.
	third := f.provider.next(t)
	third.changed()
	f.waitChanges(t, 2)
	f.clock.advance(scopeValuesReopenSlowest)
	third.end <- resource.NewError("RESET_REQUIRED", "Stale again.")
	f.provider.next(t)
	assert.Empty(t, f.clock.asked)
}

// A catalog that moved on is pinned again at once, once: the host cannot tell it was the catalog until the next pass says it was not. A watch that signals and is reset over and over is waited out, and the outage is
// told once.
func TestScopeValuesWatch_ASignalThenResetRequiredIsPinnedAgainOncePerOutageAndThenWaitedOut(t *testing.T) {
	f := newScopeWatchFixture(t)
	f.watch(t, newWindow())

	first := f.provider.next(t)
	first.changed()
	f.waitChanges(t, 1)
	first.end <- resource.NewError("RESET_REQUIRED", "The catalog revision is stale.")
	second := f.provider.next(t)
	assert.Empty(t, f.clock.asked, "the first reset pins again at once")
	assert.Equal(t, 1, f.changes(), "and says nothing")

	second.changed()
	f.waitChanges(t, 2)
	second.end <- resource.NewError("RESET_REQUIRED", "Still stale.")
	assert.Equal(t, time.Second, f.waitAsked(t), "the second is no stale pin: it waits")
	assert.Equal(t, 3, f.changes(), "and the outage is told, once")
	f.fire(t)

	third := f.provider.next(t)
	third.changed()
	f.waitChanges(t, 4)
	third.end <- resource.NewError("RESET_REQUIRED", "Still stale.")
	assert.Equal(t, 5*time.Second, f.waitAsked(t), "and waits longer the next time")
	assert.Equal(t, 4, f.changes(), "without telling the outage again")
}

// A signal of a watch whose connection's configuration moved on says nothing, and the watch does not stay deaf: its pass ends and the next one pins the catalog anew, so what the plugin says from then on is heard.
func TestScopeValuesWatch_ASignalAfterTheConnectionsConfigurationMovedEndsThePassAndOpensItAnew(t *testing.T) {
	f := newScopeWatchFixture(t)
	f.watch(t, newWindow())
	first := f.provider.next(t)

	f.ctrl.pluginsMu.Lock()
	f.ctrl.plugins["p1"].sourceEpoch = map[string]uint64{"conn-1": 7}
	f.ctrl.pluginsMu.Unlock()
	first.changed()

	waitFor(t, first.ctx.Done(), "the end of the stale pass")
	second := f.provider.next(t)
	assert.Empty(t, f.clock.asked)
	assert.Zero(t, f.changes(), "what the stale pass signalled is not told")
	second.changed()
	f.waitChanges(t, 1)
}

// A refusal that waiting does not change is not asked again on a timer, or all the time: a user who may not list the values is refused on every open, and a connection that was stopped answers INVALID_REQUEST in a
// moment. The watch waits for what may change that: another window's interest, the connection starting, a new generation. Nothing is told, and the clock is never asked.
func TestScopeValuesWatch_ARefusalIsNotAskedAgainOnATimerOnlyWhenSomethingMayHaveChanged(t *testing.T) {
	for _, refusal := range []struct {
		name string
		err  error
	}{
		{"a permission refusal", resource.NewError("FORBIDDEN", "You may not list these.")},
		{"unauthorized", resource.NewError("UNAUTHORIZED", "Sign in.")},
		{"permission denied", resource.NewError("PERMISSION_DENIED", "Denied.")},
		{"a connection that is not started", resource.NewError("INVALID_REQUEST", "Connection is not started.")},
		{"the connection that is not started, by its own code", resource.NewError("CONNECTION_NOT_STARTED", "The connection is not started.")},
		{"a dimension the plugin does not watch", resource.NewError("UNSUPPORTED", "This dimension is not watched.")},
	} {
		t.Run(refusal.name, func(t *testing.T) {
			f := newScopeWatchFixture(t)
			f.watch(t, newWindow())
			f.provider.next(t).end <- refusal.err

			// Another window asks for the same: that is one more reason to try, and one try.
			f.watch(t, newWindow())
			second := f.provider.next(t)
			second.end <- refusal.err

			// The connection starts.
			f.ctrl.scopeWatches.connectionReady("p1", "conn-1")
			third := f.provider.next(t)
			third.end <- refusal.err

			// The connection starts once more, and what is asked now is refused before the plugin's watch is called (its catalog is refused): the watch is parked by a refusal that no call of the plugin is left to race with, which a retirement
			// of the generation that came right after the end of a call would be. Then the plugin starts again: the generation that refused it is over.
			refused := make(chan struct{}, 4)
			f.provider.setCatalog(func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
				refused <- struct{}{}
				return resource.Catalog{}, refusal.err
			})
			f.ctrl.scopeWatches.connectionReady("p1", "conn-1")
			waitFor(t, refused, "the refusal of the catalog")
			successor := f.retire()
			fourth := successor.next(t)

			assert.Equal(t, zoneRoute(), fourth.route)
			assert.Empty(t, f.clock.asked, "a refusal is not waited out on a timer")
			assert.Zero(t, f.changes(), "a refusal says nothing changed")
			assert.Empty(t, f.provider.calls)
		})
	}
}

// The story of a stopped connection, through the host's own start: the plugin ends the watch with its CANCELLED (told once, one wait), the reopen finds the connection stopped and is refused in a moment, and then
// nothing is asked until the connection starts. Its start opens the watch again, and the watch's first signal tells the windows, so they read what the plugin has now.
func TestScopeValuesWatch_AStoppedConnectionIsNotAskedAgainUntilItStarts(t *testing.T) {
	f := newScopeWatchFixture(t)
	var started atomic.Bool
	started.Store(true)
	refused := make(chan struct{}, 8)
	f.provider.setCatalog(func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
		if !started.Load() {
			refused <- struct{}{}
			return resource.Catalog{}, resource.NewError("INVALID_REQUEST", "Connection is not started.")
		}
		return scopeValuesCatalog("zone")(ctx, request)
	})
	f.provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		started.Store(true)
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &types.Connection{ID: id, Name: "north"}}, nil
	}
	f.watch(t, newWindow())
	first := f.provider.next(t)
	first.changed()
	f.waitChanges(t, 1)

	started.Store(false)
	first.end <- resource.NewError("CANCELLED", "The connection stopped.")
	assert.Equal(t, time.Second, f.waitAsked(t))
	f.waitChanges(t, 2)
	f.fire(t)
	waitFor(t, refused, "the refusal of the reopen by the stopped connection")

	status, err := f.ctrl.StartConnection(testInvocationContext(), "p1", "conn-1")
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusConnected, status.Status)

	second := f.provider.next(t)
	assert.Empty(t, f.clock.asked, "the refused reopen is not waited out on a timer")
	second.changed()
	f.waitChanges(t, 3)
}

// A connection starting wakes the watches of that connection of that plugin, and no other.
func TestScopeValuesWatch_AConnectionStartingWakesOnlyItsOwnWatches(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	mine := &scopeValuesWatch{key: zoneKey(), cancel: func() {}, wake: make(chan struct{}, 1), done: make(chan struct{}), refs: 1}
	otherConnection := &scopeValuesWatch{key: scopeValuesKey{pluginID: "p1", route: resource.AccessRoute{Connection: "conn-2"}, dimension: "zone"}, cancel: func() {}, wake: make(chan struct{}, 1), done: make(chan struct{}), refs: 1}
	otherPlugin := &scopeValuesWatch{key: scopeValuesKey{pluginID: "p2", route: zoneRoute(), dimension: "zone"}, cancel: func() {}, wake: make(chan struct{}, 1), done: make(chan struct{}), refs: 1}
	for _, watch := range []*scopeValuesWatch{mine, otherConnection, otherPlugin} {
		ctrl.scopeWatches.watches[watch.key] = watch
	}

	ctrl.scopeWatches.connectionReady("p1", "conn-1")

	assert.Len(t, mine.wake, 1)
	assert.Empty(t, otherConnection.wake)
	assert.Empty(t, otherPlugin.wake)
}

func TestScopeValuesWatch_ASignalOfARetiredGenerationIsNotDelivered(t *testing.T) {
	f := newScopeWatchFixture(t)
	f.ctrl.pluginsMu.RLock()
	generation := f.ctrl.plugins["p1"]
	f.ctrl.pluginsMu.RUnlock()

	require.NoError(t, f.ctrl.deliverScopeValuesChanged(context.Background(), zoneKey(), generation))
	f.waitChanges(t, 1)

	// The connection's configuration moved on since the watch was opened: what it says is of the old one.
	moved := context.WithValue(context.Background(), sourceEpochKey{}, sourceEpochSnapshot{Connection: "conn-1", Epoch: 7})
	require.Equal(t, "RESET_REQUIRED", resource.ErrorCode(f.ctrl.deliverScopeValuesChanged(moved, zoneKey(), generation)))
	assert.Equal(t, 1, f.changes())

	f.retire()
	require.Equal(t, "RESET_REQUIRED", resource.ErrorCode(f.ctrl.deliverScopeValuesChanged(context.Background(), zoneKey(), generation)))
	assert.Equal(t, 1, f.changes())
}

// How long a window of the stress test asks and lets go: the rounds after which it says it is warm, and the rounds it makes after the retirement has begun.
const (
	stressWarmupRounds = 5
	stressRoundsAfter  = 10
)

// askAndLetGo is the rounds of one window of the stress test: it asks for the watch and lets go of it, calls warm once it has made the warmup rounds, and goes on until `retired` is set and then makes the rounds after it. It answers the error the
// window was refused with, or nil when it never was.
func (f *scopeWatchFixture) askAndLetGo(t *testing.T, window *invocation.Scope, warm func(), retired *atomic.Bool) error {
	t.Helper()
	after := 0
	for round := 0; ; round++ {
		if round == stressWarmupRounds {
			warm()
		}
		if retired.Load() {
			if after++; after > stressRoundsAfter {
				return nil
			}
		}
		id, err := f.ctrl.WatchScopeValues(windowContext(window), "p1", zoneRoute(), "zone")
		if err != nil {
			return err
		}
		assert.NoError(t, f.ctrl.CloseScopeValuesWatch(windowContext(window), "p1", id))
	}
}

// Windows ask and let go from many goroutines at once, and one of them retires among them: from then on it is refused (NOT_FOUND) and no other window ever is, and nothing is left over. The retirement begins when every window has made some rounds and
// is not waited for: the others are asking and letting go while it runs, and each of them makes more rounds after it. The race detector has nothing to say.
func TestScopeValuesWatch_ManyWindowsAskAndLetGoTogether(t *testing.T) {
	const windowCount = 4
	f := newScopeWatchFixture(t)
	windows := make([]*invocation.Scope, windowCount)
	for i := range windows {
		windows[i] = newWindow()
	}
	var warmed sync.WaitGroup
	warmed.Add(windowCount)
	var retired atomic.Bool
	refused := make([]error, windowCount)
	var group sync.WaitGroup
	for i, window := range windows {
		group.Add(1)
		go func() {
			defer group.Done()
			warm := sync.OnceFunc(warmed.Done)
			defer warm()
			refused[i] = f.askAndLetGo(t, window, warm, &retired)
		}()
	}
	group.Add(1)
	go func() {
		defer group.Done()
		warmed.Wait()
		f.ctrl.RetireSourceOwner(windows[0].Principal().Owner())
		retired.Store(true)
	}()
	group.Wait()

	// Only the window that was retired is refused, and with NOT_FOUND: every other window made all its rounds, before and after the retirement.
	require.Error(t, refused[0], "the retired window was never refused")
	assert.Equal(t, "NOT_FOUND", resource.ErrorCode(refused[0]))
	for i := 1; i < windowCount; i++ {
		require.NoError(t, refused[i], "window %d was not retired and was refused", i)
	}
	// Nothing is left over, and this is read before any window that is left is retired for cleanup: that would hide an interest one of them did not let go of.
	watches, interests := f.registered()
	assert.Zero(t, watches)
	assert.Zero(t, interests)
}

// deafScopeWatchProvider is a plugin whose watch never looks at the context it was given: it returns only when the test lets it (letGoOfIt), and then it signals once more, as a plugin whose pass is long gone might, and returns without an error.
// `returned` closes when the call has returned.
type deafScopeWatchProvider struct {
	*mockProvider
	entered  chan struct{}
	release  chan struct{}
	returned chan struct{}
	letGo    sync.Once
	finish   sync.Once
}

// newDeafScopeWatchProvider is a deaf plugin that is let go of when its test ends, so that the call it holds does not outlive the test.
func newDeafScopeWatchProvider(t *testing.T) *deafScopeWatchProvider {
	t.Helper()
	p := &deafScopeWatchProvider{mockProvider: &mockProvider{CatalogFunc: scopeValuesCatalog("zone")}, entered: make(chan struct{}, 4), release: make(chan struct{}), returned: make(chan struct{})}
	t.Cleanup(p.letGoOfIt)
	return p
}

func (p *deafScopeWatchProvider) letGoOfIt() { p.letGo.Do(func() { close(p.release) }) }

func (p *deafScopeWatchProvider) WatchScopeValues(_ context.Context, _ resource.AccessRoute, _ string, changed func()) error {
	defer p.finish.Do(func() { close(p.returned) })
	p.entered <- struct{}{}
	<-p.release
	changed()
	return nil
}

// A plugin that ignores the context it was given cannot hold the host's watch: the host's own cancel (its last interest let go) ends the pass and the loop with the plugin's call still running, and is no outage.
func TestScopeValuesWatch_ALetGoDoesNotWaitForAPluginThatIgnoresItsContext(t *testing.T) {
	f := newScopeWatchFixture(t)
	deaf := newDeafScopeWatchProvider(t)
	registerMockPlugin(f.ctrl, "p1", deaf)
	window := newWindow()
	id := f.watch(t, window)
	watch := f.watchOf(zoneKey())
	waitFor(t, deaf.entered, "the plugin's watch")

	f.unwatch(t, window, id)

	waitFor(t, watch.done, "the end of the host's watch, with the plugin's call still running")
	assert.Empty(t, f.clock.asked, "the host's own end is no outage")
	assert.Zero(t, f.changes())
}

// scopeWatchCallGoroutines is how many goroutines wait for a call of a plugin's watch: each pass of a watch starts one, and it ends when the plugin's call does, whenever that is.
func scopeWatchCallGoroutines() int {
	var dump string
	for size := 1 << 16; ; size *= 2 {
		buffer := make([]byte, size)
		if written := runtime.Stack(buffer, true); written < size {
			dump = string(buffer[:written])
			break
		}
	}
	return strings.Count(dump, "(*controller).openScopeValuesWatch in goroutine")
}

// requireScopeWatchCallGoroutines waits until there are as many as want, which is as long as the plugin's calls take to return: the time it is given is only the backstop that fails the test.
func requireScopeWatchCallGoroutines(t *testing.T, want int, what string) {
	t.Helper()
	require.Eventually(t, func() bool { return scopeWatchCallGoroutines() == want }, 5*time.Second, time.Millisecond, "%s: there are not %d goroutines of the plugin's calls", what, want)
}

// A plugin that ignores the context it was given, and says nothing, cannot keep the host's watch from the generation that takes its plugin's place: the pass ends when its generation retires, with the plugin's call still running, and the loop opens the
// watch again on the generation that is current. The call that is left is the plugin's alone, and it is bounded by it: one goroutine for each pass that ended without it, which ends when the call returns, whenever that is. And what the call does then,
// signal or return, reaches nothing of the passes after it.
func TestScopeValuesWatch_AGenerationThatRetiresEndsThePassOfAPluginThatIgnoresItsContext(t *testing.T) {
	f := newScopeWatchFixture(t)
	requireScopeWatchCallGoroutines(t, 0, "before the test: the calls of the tests before it have ended")
	deaf := []*deafScopeWatchProvider{newDeafScopeWatchProvider(t), newDeafScopeWatchProvider(t), newDeafScopeWatchProvider(t)}
	registerMockPlugin(f.ctrl, "p1", deaf[0])
	f.watch(t, newWindow())
	waitFor(t, deaf[0].entered, "the plugin's watch")

	// Each generation retires in turn, and the one that takes its place is as deaf: the pass ends with the plugin's call still running, the host asks for its wait, and opens the watch again on the generation that is current. One call is left for each
	// retirement, and the open pass has its own.
	for next := 1; next < len(deaf); next++ {
		registerMockPlugin(f.ctrl, "p1", deaf[next])
		f.waitAsked(t)
		f.fire(t)
		waitFor(t, deaf[next].entered, "the plugin's watch on the generation that took the place of the retired one")
		requireScopeWatchCallGoroutines(t, next+1, "one for each call that was left and one for the open pass")
	}
	successor := f.retire()
	f.waitAsked(t)
	f.fire(t)
	live := successor.next(t)
	requireScopeWatchCallGoroutines(t, len(deaf)+1, "one for each call that was left and one for the open pass")
	for _, left := range deaf {
		select {
		case <-left.returned:
			t.Fatal("a call that was left returned before the test let it")
		default:
		}
	}

	// The calls that were left return at last, each with a change of its own and no error. The passes that waited for them are gone, and nobody is told.
	told := f.changes()
	for _, left := range deaf {
		left.letGoOfIt()
		waitFor(t, left.returned, "the return of a call that was left")
	}
	live.changed()
	f.waitChanges(t, told+1)
	assert.Equal(t, told+1, f.changes(), "only the change of the pass that is open is told")
	assert.Empty(t, f.clock.asked, "and no end of a call that was left ends it")
	requireScopeWatchCallGoroutines(t, 1, "only the call of the open pass is left: the others ended when their calls returned")
}

// A watch that was live as long as the longest wait is a new beginning when its generation retires, whether or not the plugin's call returns: the pass answers how long the watch was live when it ended.
func TestScopeValuesWatch_ThePassOfARetiredGenerationAnswersHowLongTheWatchWasLive(t *testing.T) {
	f := newScopeWatchFixture(t)
	opened, retire := context.WithCancel(context.Background())
	signalled, ended := make(chan struct{}, 1), make(chan scopeWatchEnd, 1)
	done := make(chan passResult, 1)
	go func() {
		liveFor, err := f.ctrl.relayScopeValuesWatch(context.Background(), opened, zoneKey(), f.generation(), f.clock.now, signalled, ended)
		done <- passResult{liveFor: liveFor, err: err}
	}()
	signalled <- struct{}{}
	f.waitChanges(t, 1)
	f.clock.advance(scopeValuesReopenSlowest)
	retire()

	result := waitPass(t, done)
	assert.Equal(t, scopeValuesReopenSlowest, result.liveFor)
	assert.ErrorIs(t, result.err, context.Canceled)
}

// The wait before a watch that keeps ending is opened again grows to the longest and stays there: one, five, fifteen and fifteen seconds for four ends in a row, and the outage is told once.
func TestScopeValuesWatch_EndsInARowAreWaitedOutLongerUpToTheLongestWait(t *testing.T) {
	f := newScopeWatchFixture(t)
	f.watch(t, newWindow())

	for end, wait := range []time.Duration{time.Second, 5 * time.Second, 15 * time.Second, 15 * time.Second} {
		f.provider.next(t).end <- resource.NewError("UNAVAILABLE", "The plugin cannot watch now.")
		assert.Equal(t, wait, f.waitAsked(t), "the wait after end %d", end+1)
		f.fire(t)
	}
	assert.Equal(t, 1, f.changes(), "one outage is one event")
}

// givesUpOnInterest is a context that reports itself cancelled from the moment the registry holds an interest: its caller gave up right after the host took the interest, however the two are timed.
type givesUpOnInterest struct {
	context.Context
	watches *scopeValuesWatches
}

func (c *givesUpOnInterest) Err() error {
	c.watches.mu.Lock()
	defer c.watches.mu.Unlock()
	if len(c.watches.interests) > 0 {
		return context.Canceled
	}
	return c.Context.Err()
}

// A caller that gives up right after the host took its interest is answered an error, and the id of the interest never reaches anybody who could let it go with: the interest must not outlive the call.
func TestScopeValuesWatch_ACallerThatGivesUpAfterTheInterestWasTakenLeavesNoInterest(t *testing.T) {
	f := newScopeWatchFixture(t)
	caller := &givesUpOnInterest{Context: windowContext(newWindow()), watches: f.ctrl.scopeWatches}

	_, err := f.ctrl.WatchScopeValues(caller, "p1", zoneRoute(), "zone")

	require.Error(t, err)
	watches, interests := f.registered()
	assert.Zero(t, watches, "no watch is left for an interest nobody can let go of")
	assert.Zero(t, interests)
}

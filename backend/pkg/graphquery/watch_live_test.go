package graphquery

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Live ticks: a population that the history does not record is followed in its source, and the watch that names it is nudged when the source changes. The tests run over the rig of the
// watches and a host that is scripted: the source of a population is a function that the test calls, and the time is the clock of the rig.

// fakeFollow is one interest that the host was asked to take.
type fakeFollow struct {
	principal invocation.Principal
	pop       LivePopulation
	tick      func()
	ended     func()
	released  int
}

// fakeTicks is the host's means to follow sources, scripted: it keeps what it was asked for and lets a test say that a source changed.
type fakeTicks struct {
	mu      sync.Mutex
	follows []*fakeFollow
	failure error
}

func (f *fakeTicks) Follow(_ context.Context, principal invocation.Principal, pop LivePopulation, tick, ended func()) (func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failure != nil {
		return nil, f.failure
	}
	follow := &fakeFollow{principal: principal, pop: pop, tick: tick, ended: nil, released: 0}
	// The host lets go of an interest that it ends by itself before it says so.
	follow.ended = func() {
		f.mu.Lock()
		follow.released++
		f.mu.Unlock()
		ended()
	}
	f.follows = append(f.follows, follow)
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		follow.released++
	}, nil
}

func (f *fakeTicks) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failure = err
}

// held lists the interests that were taken and not let go of.
func (f *fakeTicks) held() []*fakeFollow {
	f.mu.Lock()
	defer f.mu.Unlock()
	var held []*fakeFollow
	for _, follow := range f.follows {
		if follow.released == 0 {
			held = append(held, follow)
		}
	}
	return held
}

// asked is how many interests were taken in all, and let go of or not.
func (f *fakeTicks) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.follows)
}

// rolesWatch names a type that the rig's connection does not observe.
func rolesWatch(types ...string) WatchRequest {
	return WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: types}}, Root: nil}, State: nil,
		Notify: true, Load: "", Replaces: "", Cursor: "",
	}
}

func newLiveRig(t *testing.T) (*watchRig, *fakeTicks) {
	t.Helper()
	ticks := new(fakeTicks)
	return newWatchRigWith(t, true, ticks), ticks
}

func TestWatchLiveATypeTheHistoryDoesNotRecordIsFollowedInItsSource(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	_, err := rig.hub.Watch(ctx, window, rolesWatch("pods", "roles"), DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	held := ticks.held()
	require.Len(t, held, 1, "pods are recorded, so that the history tells of them, and roles are not")
	assert.Equal(t, LivePopulation{Plugin: rigPlugin, Connection: rigConnection, Type: "roles", Scope: nil}, held[0].pop)
	assert.Equal(t, window, held[0].principal, "the source is followed for the caller that took the watch")
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchLiveAWatchOfWhatTheHistoryRecordsFollowsNoSource(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	_, err := rig.hub.Watch(ctx, window, rolesWatch("pods"), DetailTrimmed)
	require.NoError(t, err)
	_, err = rig.hub.Watch(ctx, window, rolesWatch(), DetailTrimmed)
	require.NoError(t, err, "a connection that names no type follows what the history records of it")
	rig.step()
	assert.Zero(t, ticks.asked())
}

// A watch that follows recorded state alone opens no source, whatever it names, and shares nothing with the watch of the same selection that does.
func TestWatchLiveAWatchOfRecordedStateAloneFollowsNoSource(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	recorded := rolesWatch("roles")
	recorded.Changes.Recorded = true
	_, err := rig.hub.Watch(ctx, window, recorded, DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	assert.Zero(t, ticks.asked())

	_, err = rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	assert.Len(t, ticks.held(), 1, "the other watch of the same selection still follows the source")
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchLiveATickNudgesTheWatchAndTheDeltaSaysToReadAgain(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	watched, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	require.Len(t, ticks.held(), 1)
	assert.Empty(t, rig.log.of(watched.Token), "a source that has not changed tells nothing")

	ticks.held()[0].tick()
	rig.step()
	require.Equal(t, []Nudge{{Token: watched.Token, Data: true}}, rig.log.of(watched.Token), "the nudge holds the token and a flag, and nothing of the source")

	delta := rig.next(window, ctx, watched, watched.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetLive, delta.Reset.Cause)
	assert.Equal(t, []WatchedConnection{{Plugin: rigPlugin, Connection: rigConnection}}, delta.Reset.Connections, "the connection the watcher reads again, which the history does not read")
	assert.Empty(t, delta.Nodes, "no history holds what changed")
	assert.True(t, rig.next(window, ctx, watched, delta.Cursor).quiet(), "the reset is told once")
}

func TestWatchLiveTicksAreMergedAndAtMostOneNudgeForEachInterval(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	watched, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	tick := ticks.held()[0].tick

	tick()
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1, "the first tick after a quiet interval is told at once")
	for range 5 {
		tick()
	}
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1, "ticks that come while the interval runs wait for its end")
	rig.advance(WatchInterval - time.Millisecond)
	require.Len(t, rig.log.of(watched.Token), 1)
	rig.advance(time.Millisecond)
	require.Len(t, rig.log.of(watched.Token), 2, "and are told by one nudge when it ends")
	rig.advance(10 * WatchInterval)
	assert.Len(t, rig.log.of(watched.Token), 2)
	assert.Zero(t, rig.clock.armed(), "nothing is armed while no source changes: no poll, no timer")
}

func TestWatchLiveTheInterestEndsWithTheWatch(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	watched, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	follow := ticks.held()[0]

	require.NoError(t, rig.hub.Unwatch(ctx, window, watched.Token))
	rig.step()
	assert.Equal(t, 1, follow.released, "the source is let go of once")
	assert.Empty(t, ticks.held())

	follow.tick()
	rig.step()
	assert.Empty(t, rig.log.of(watched.Token), "a tick that comes after the end marks nothing")
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchLiveAnOwnerThatIsRetiredLetsGoOfItsSources(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	_, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	follow := ticks.held()[0]

	rig.hub.RetireOwner(window.Owner())
	rig.step()
	assert.Equal(t, 1, follow.released)
}

func TestWatchLiveOnlyHostAndAuthenticatedNativeWindowTakeInterests(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	changes := *rolesWatch("roles").Changes
	first, err := rig.hub.WatchFollow(ctx, window, changes)
	require.NoError(t, err)
	second, err := rig.hub.WatchFollow(ctx, window, changes)
	require.NoError(t, err)
	require.Len(t, ticks.held(), 1)
	require.NoError(t, rig.hub.Unwatch(ctx, window, first.Token))
	rig.step()
	require.Len(t, ticks.held(), 1)

	refused := func(principal invocation.Principal, call context.Context) {
		_, watchErr := rig.hub.Watch(call, principal, rolesWatch("roles"), DetailTrimmed)
		require.NoError(t, watchErr)
		_, followErr := rig.hub.WatchFollow(call, principal, changes)
		require.ErrorIs(t, followErr, ErrFollowNotCovered)
	}
	refused(rig.principal(invocation.KindPlugin, rigPlugin))
	refused(rig.principal(invocation.KindWindow, ""))
	_, scope, err := rig.windows.AdmitCaller(ctx)
	require.NoError(t, err)
	_, unstamped := rig.admitted(scope)
	refused(window, unstamped)
	_, err = rig.hub.Next(unstamped, window, second.Token, second.Cursor, 0, DetailTrimmed)
	require.Error(t, err)
	require.Equal(t, "NOT_FOUND", codeOf(err), "a call without the native transport stamp cannot read or re-prove a native watch")
	rig.hub.policy = access.New(rig.sources, access.WithWindows(rig.windows), access.WithHostWindows(stateHostWindow{}))
	refused(window, ctx) // Authenticated, but not a host-created window.
	require.NoError(t, rig.hub.Unwatch(ctx, window, second.Token))
	host, hostCtx := rig.principal(invocation.KindHost, "")
	_, err = rig.hub.WatchFollow(hostCtx, host, changes)
	require.NoError(t, err)
	rig.step()
	require.Len(t, ticks.held(), 1)
	require.Equal(t, host, ticks.held()[0].principal)
	require.Equal(t, 2, ticks.asked())
}

func TestWatchLiveTheSourceFollowsTheReach(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	watched, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	first := ticks.held()[0]
	key := access.Key{Plugin: rigPlugin, Connection: rigConnection}

	rig.sources.remove(key)
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	assert.Equal(t, 1, first.released, "a connection that is not open is followed no more")

	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods", "nodes"))
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	require.Empty(t, ticks.held(), "the worker has no caller admission to prove the new reach")
	rig.next(window, ctx, watched, "")
	rig.step()
	require.Len(t, ticks.held(), 1, "the next admitted read proves the new reach")
	second := ticks.held()[0]
	require.NotSame(t, first, second)

	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods", "nodes", "roles"))
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	assert.Equal(t, 1, second.released, "a type that the history records now is told by the history")
	second.tick()
	rig.step()
	delta := rig.next(window, ctx, watched, "")
	if delta.Reset != nil {
		assert.NotEqual(t, ResetLive, delta.Reset.Cause, "a tick that comes after the interest was let go of marks nothing")
	}
}

func TestWatchLiveASourceThatCannotBeFollowedIsAskedAgainWhenTheReachIsApplied(t *testing.T) {
	rig, ticks := newLiveRig(t)
	ticks.fail(errors.New("the connection is not ready"))
	window, ctx := rig.window()
	watched, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err, "a watch is granted whether or not its sources can be followed")
	rig.step()
	assert.Zero(t, ticks.asked())
	rig.step()
	assert.Zero(t, ticks.asked(), "and nothing asks again by itself: no timer")

	ticks.fail(nil)
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	rig.next(window, ctx, watched, "")
	rig.step()
	require.Empty(t, ticks.held(), "an unchanged reach does not retry a refusal")
	connection := accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods")
	connection.Unobserved = []access.Unobserved{{Type: "roles", Reason: access.Pending}}
	rig.sources.set(connection)
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	rig.next(window, ctx, watched, "")
	rig.step()
	assert.Len(t, ticks.held(), 1)
}

func TestWatchLiveASourceThatTheHostEndsIsToldAndTakenAgainWhenTheReachIsApplied(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	watched, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	follow := ticks.held()[0]

	follow.ended()
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1, "what the source held is gone with it: the watcher reads again")
	assert.Equal(t, ResetLive, rig.next(window, ctx, watched, "").Reset.Cause)
	rig.advance(10 * WatchInterval)
	assert.Equal(t, 1, ticks.asked(), "nothing asks again by itself: no timer, and no loop of an interest that ends as it is taken")

	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	require.Equal(t, 1, ticks.asked(), "a retry of the same reach does not reopen a terminal source")
	connection := accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods")
	connection.Unobserved = []access.Unobserved{{Type: "roles", Reason: access.Pending}}
	rig.sources.set(connection)
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	rig.next(window, ctx, watched, "")
	rig.step()
	assert.Equal(t, 2, ticks.asked(), "a different reach and a fresh proof allow another attempt")
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchLiveAWatchThatNamesAScopeFollowsThatScope(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	scope := resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &[]string{"kube-system"}}}
	request := rolesWatch("roles")
	request.Changes.Connections[0].Scope = scope
	_, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	require.Len(t, ticks.held(), 1)
	assert.Equal(t, scope, ticks.held()[0].pop.Scope)
}

func TestWatchLiveTheNeighbourhoodOfAResourceTheHistoryDoesNotRecordFollowsTheSourceOfItsType(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	root := Target{
		PluginID: rigPlugin, Route: connectionRoute(rigConnection),
		Reference: &resourcev2.ResourceReference{
			Address: resourcev2.ResourceAddress{
				Provider: rigPlugin, Authority: "authority-of-" + rigConnection, Type: "roles", Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: rigNamespace}}, ID: "admin",
			},
			Incarnation: nil,
		},
	}
	watched, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: nil, Root: &WatchRoot{Target: root, Up: 1, Down: 1, Relationships: nil, Links: false}}, State: nil,
		Notify: true, Load: "", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	require.Len(t, ticks.held(), 1)
	assert.Equal(t, "roles", ticks.held()[0].pop.Type)
	assert.Equal(t, queryScopeOf(root.Reference.Address.Scope), ticks.held()[0].pop.Scope, "the root is followed in its own scope, and not in every namespace")

	ticks.held()[0].tick()
	rig.step()
	assert.Len(t, rig.log.of(watched.Token), 1, "a root that no history holds is told by its source, with no read of the history for it")
	assert.Zero(t, rig.reader.calls("Changes"))
}

func TestWatchLiveTicksOfOneWatchMarkNothingOfAnother(t *testing.T) {
	rig, ticks := newLiveRig(t)
	rig.sources.set(accesstest.Observing(rigOther, rigOtherConn, rig.other, "nodes"))
	window, ctx := rig.window()
	other := rolesWatch("roles")
	other.Changes.Connections[0].PluginID, other.Changes.Connections[0].Connection = rigOther, rigOtherConn
	mine, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err)
	theirs, err := rig.hub.Watch(ctx, window, other, DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	require.Len(t, ticks.held(), 2)
	var theirsFollow *fakeFollow
	for _, follow := range ticks.held() {
		if follow.pop.Plugin == rigOther {
			theirsFollow = follow
		}
	}
	require.NotNil(t, theirsFollow)

	theirsFollow.tick()
	rig.step()
	assert.Len(t, rig.log.of(theirs.Token), 1)
	assert.Empty(t, rig.log.of(mine.Token), "what happens to another connection moves nothing for a watch that does not follow it, nor the time of its nudge")
	rig.hub.watches.mu.Lock()
	assert.Zero(t, rig.hub.watches.tokens[mine.Token].resets)
	assert.True(t, rig.hub.watches.tokens[mine.Token].last.IsZero())
	rig.hub.watches.mu.Unlock()
}

func TestWatchLiveACallerThatMayNotReadTheConnectionFollowsNothingOfIt(t *testing.T) {
	rig, ticks := newLiveRig(t)
	plugin, ctx := rig.principal(invocation.KindPlugin, rigOther)
	_, err := rig.hub.Watch(ctx, plugin, rolesWatch("roles"), DetailTrimmed)
	require.Error(t, err, "a plugin reads its own connections, and the watch of another plugin's is refused")
	rig.step()
	assert.Zero(t, ticks.asked(), "no source is opened for what the caller may not read")
}

func TestWatchLiveAHubWithNoMeansFollowsNothing(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	watched, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	assert.True(t, rig.next(window, ctx, watched, "").quiet())
	_, err = rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
	require.ErrorIs(t, err, ErrFollowNotCovered, "a follow that nothing can tell is not covered")
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchLiveAFollowOfATypeTheHistoryDoesNotRecordIsCoveredByItsSource(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	watched, err := rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
	require.NoError(t, err)
	require.Len(t, ticks.held(), 1, "the source is followed before the call answers: a follow must know that a change will tell it")

	ticks.held()[0].tick()
	delta, err := rig.hub.NextFollow(ctx, window, watched.Token, watched.Cursor)
	require.NoError(t, err)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetLive, delta.Reset.Cause)

	rig.sources.remove(access.Key{Plugin: rigPlugin, Connection: rigConnection})
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	assert.Empty(t, ticks.held())
	_, err = rig.hub.NextFollow(ctx, window, watched.Token, delta.Cursor)
	require.ErrorIs(t, err, ErrFollowNotCovered, "coverage lapses with the source: a follow that nothing can tell says so")
}

func TestWatchLiveAFollowIsRefusedWhenTheSourceCannotBeFollowed(t *testing.T) {
	rig, ticks := newLiveRig(t)
	ticks.fail(errors.New("refused"))
	window, ctx := rig.window()
	_, err := rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
	require.ErrorIs(t, err, ErrFollowNotCovered)
	rig.step()
	assert.Zero(t, rig.hub.watches.listening.Load(), "the refused follow leaves no watch behind")
	require.NoError(t, rig.hub.watches.invariants())
}

type tickCall func(context.Context, LivePopulation, func(), func()) (func(), error)

func (call tickCall) Follow(ctx context.Context, _ invocation.Principal, pop LivePopulation, changed, ended func()) (func(), error) {
	return call(ctx, pop, changed, ended)
}

func TestWatchLiveProofUsesTheAdmittedCallAndIsRevocable(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	request := rolesWatch("roles")
	request.Changes.Connections[0].Scope = resourcev2.QueryScope{oneOf("namespace", "a")}
	rig.hub.wholePopulation = nil
	watched, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	require.Empty(t, ticks.held())
	allowed := true
	rig.hub.wholePopulation = func(call context.Context, operation string, location access.Location) bool {
		admission, ok := invocation.FromContext(call)
		return allowed && ok && admission.OwnedBy(call) && admission.Principal() == window && operation == OperationWatch &&
			location.PluginID == rigPlugin && location.Route.Connection == rigConnection && location.Reference.Address.Type == "roles" &&
			len(location.Reference.Address.Scope) == 1 && location.Reference.Address.Scope[0].Value == "a"
	}
	rig.next(window, ctx, watched, "")
	rig.step()
	require.Len(t, ticks.held(), 1)
	ticks.held()[0].tick()
	allowed = false
	require.Nil(t, rig.next(window, ctx, watched, "").Reset)
	rig.step()
	require.Empty(t, ticks.held())
	require.Empty(t, rig.log.of(watched.Token))
}

func TestWatchLiveScopeCoverageIsNotBorrowedFromAnotherSelection(t *testing.T) {
	for _, scope := range []resourcev2.QueryScope{{oneOf("namespace", "b")}, {oneOf("namespace", "a", "b")}} {
		rig, ticks := newLiveRig(t)
		window, ctx := rig.window()
		rig.sources.set(accesstest.Connection{
			Key: access.Key{Plugin: rigPlugin, Connection: rigConnection}, Provider: rigPlugin,
			Observed: []access.Observed{{Type: "pods", Authority: "authority", Environment: rig.env, Scopes: []string{namespaceKey("a")}}},
		})
		changes := WatchChanges{Connections: []WatchConnection{
			{PluginID: rigPlugin, Connection: rigConnection, Types: []string{"pods"}, Scope: resourcev2.QueryScope{oneOf("namespace", "a")}},
			{PluginID: rigPlugin, Connection: rigConnection, Types: []string{"pods"}, Scope: scope},
		}}
		watched, err := rig.hub.WatchFollow(ctx, window, changes)
		require.NoError(t, err)
		require.Len(t, ticks.held(), 1)
		require.Equal(t, scope, ticks.held()[0].pop.Scope)
		ticks.held()[0].ended()
		_, err = rig.hub.NextFollow(ctx, window, watched.Token, watched.Cursor)
		require.ErrorIs(t, err, ErrFollowNotCovered)
	}
}

func TestWatchLiveEmptyDemandIsNotCoverage(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	rig.gate.set(func(g *scriptedGate) { g.off = true })
	_, err := rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
	require.ErrorIs(t, err, ErrFollowNotCovered)
	rig.gate.set(func(g *scriptedGate) { g.off, g.disabled = false, true })
	_, err = rig.hub.WatchFollow(ctx, window, *rolesWatch("pods").Changes)
	require.ErrorIs(t, err, ErrFollowNotCovered)
	rig.gate.set(func(g *scriptedGate) { g.disabled = false })
	rig.sources.remove(access.Key{Plugin: rigPlugin, Connection: rigConnection})
	_, err = rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
	require.ErrorIs(t, err, ErrFollowNotCovered)
	changes := rolesWatch().Changes
	changes.Connections = append(changes.Connections, WatchConnection{PluginID: rigOther, Connection: rigOtherConn})
	_, err = rig.hub.WatchFollow(ctx, window, *changes)
	require.ErrorIs(t, err, ErrFollowNotCovered)
	rig.step()
	require.Zero(t, ticks.asked())
	require.Zero(t, rig.hub.watches.listening.Load())
}

func TestWatchLiveEarlyEndCannotInstallADeadInterest(t *testing.T) {
	rig := newWatchRigWith(t, true, tickCall(func(_ context.Context, _ LivePopulation, _, ended func()) (func(), error) {
		ended()
		return func() {}, nil
	}))
	window, ctx := rig.window()
	watched, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	delta := rig.next(window, ctx, watched, "")
	require.NotNil(t, delta.Reset)
	require.Equal(t, ResetLive, delta.Reset.Cause)
	_, err = rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
	require.ErrorIs(t, err, ErrFollowNotCovered)
}

func TestWatchLiveSuspendedAndUnreadTicksAreFencedBySource(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	request := rolesWatch("roles")
	request.Changes.Connections = append(request.Changes.Connections, WatchConnection{PluginID: rigOther, Connection: rigOtherConn, Types: []string{"roles"}})
	watched, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	var source *fakeFollow
	for _, f := range ticks.held() {
		if f.pop.Plugin == rigPlugin {
			source = f
		}
	}
	require.NotNil(t, source)
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	source.tick()
	require.Nil(t, rig.next(window, ctx, watched, "").Reset)
	rig.step()
	require.Equal(t, ResetLive, rig.next(window, ctx, watched, "").Reset.Cause)
	source.tick()
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	source.tick()
	rig.sources.remove(access.Key{Plugin: rigPlugin, Connection: rigConnection})
	if reset := rig.next(window, ctx, watched, "").Reset; reset != nil {
		require.NotEqual(t, ResetLive, reset.Cause)
	}
	rig.step()
	rig.advance(WatchInterval)
	if reset := rig.next(window, ctx, watched, "").Reset; reset != nil {
		require.NotEqual(t, ResetLive, reset.Cause)
	}
}

func TestWatchLiveRenewalSurvivesLossOfAnotherType(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	request := rolesWatch("roles")
	request.Changes.Connections = append(request.Changes.Connections, WatchConnection{PluginID: rigOther, Connection: rigOtherConn, Types: []string{"secrets"}})
	watched, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
	require.NoError(t, err)
	rig.step()
	require.Len(t, ticks.held(), 2)
	ticks.held()[0].tick()
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1)
	require.NotNil(t, rig.next(window, ctx, watched, "").Reset)

	// Both connections have an empty historical signature. The first type
	// returns inside the nudge interval; the second disappears before delivery.
	rig.sources.remove(access.Key{Plugin: rigPlugin, Connection: rigConnection})
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods"))
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1)
	rig.sources.remove(access.Key{Plugin: rigOther, Connection: rigOtherConn})
	rig.hub.ReachChanged(rigOther, rigOtherConn)
	rig.step()
	require.Empty(t, ticks.held(), "the pump cannot certify the returning population")
	rig.advance(WatchInterval)
	require.Len(t, rig.log.of(watched.Token), 2, "the renewal still prompts the page to read")
	delta := rig.next(window, ctx, watched, "")
	require.NotNil(t, delta.Reset)
	require.Equal(t, ResetLive, delta.Reset.Cause)
	rig.step()
	require.Len(t, ticks.held(), 1)
	require.Equal(t, "roles", ticks.held()[0].pop.Type)
}

func TestWatchLiveCoveredFollowDoesNotJoinAnObsoleteListing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finish := make(chan struct{})
		defer close(finish)
		rig := newWatchRigWith(t, true, tickCall(func(ctx context.Context, pop LivePopulation, _, _ func()) (func(), error) {
			if pop.Type == "pods" {
				<-finish
				return nil, ctx.Err()
			}
			return func() {}, nil
		}))
		window, ctx := rig.window()
		rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env))
		request := rolesWatch("a", "pods")
		_, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
		require.NoError(t, err)
		synctest.Wait()

		// The next caller already has history for pods. The cancelled open
		// has not returned, but the reader needs only the active stream of a.
		rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods"))
		call, err := invocation.NewBoundary(nil).Admit(ctx, OperationWatch, invocation.Target{})
		require.NoError(t, err)
		answer := make(chan error, 1)
		go func() {
			_, watchErr := rig.hub.WatchFollow(call, window, *request.Changes)
			answer <- watchErr
		}()
		synctest.Wait()
		require.NotEmpty(t, answer)
		require.NoError(t, <-answer)
	})
}

func TestWatchLiveLostCoverageWakesAParkedFollow(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			rig, ticks := newLiveRig(t)
			window, ctx := rig.window()
			rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env))
			watched, watchErr := rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
			require.NoError(t, watchErr)
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			answer := make(chan error, 1)
			go func() {
				_, err := rig.hub.NextFollow(ctx, window, watched.Token, "")
				answer <- err
			}()
			synctest.Wait()
			if terminal {
				ticks.held()[0].ended()
			} else {
				rig.sources.remove(access.Key{Plugin: rigPlugin, Connection: rigConnection})
				rig.hub.ReachChanged(rigPlugin, rigConnection)
				rig.step()
			}
			synctest.Wait()
			select {
			case err := <-answer:
				require.ErrorIs(t, err, ErrFollowNotCovered)
			default:
				t.Fatal("coverage was lost but NextFollow is still parked")
			}
		})
	}
}

func liveTypes(prefix string, n int) []string {
	types := make([]string, n)
	for i := range types {
		types[i] = prefix + strconv.Itoa(i)
	}
	return types
}

func TestWatchLiveCapsPrecedeAnyHostLookup(t *testing.T) {
	rig, ticks := newLiveRig(t)
	window, ctx := rig.window()
	var full []Watch
	for _, prefix := range []string{"window", "other"} {
		watch, err := rig.hub.WatchFollow(ctx, window, *rolesWatch(liveTypes(prefix, 32)...).Changes)
		require.NoError(t, err)
		full = append(full, watch)
	}
	_, err := rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
	var capacity *FollowCapacityError
	require.ErrorAs(t, err, &capacity)
	require.Equal(t, 64, ticks.asked())
	// A held follow can hit the same limit when recording stops.
	recorded, err := rig.hub.WatchFollow(ctx, window, *rolesWatch("pods").Changes)
	require.NoError(t, err)
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "nodes"))
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	_, err = rig.hub.NextFollow(ctx, window, recorded.Token, recorded.Cursor)
	require.ErrorAs(t, err, &capacity)
	require.NoError(t, rig.hub.Unwatch(ctx, window, recorded.Token))
	for _, watch := range full {
		require.NoError(t, rig.hub.Unwatch(ctx, window, watch.Token))
	}
	rig.step()
	host, call := rig.principal(invocation.KindHost, "")
	for i := range 8 {
		_, err = rig.hub.WatchFollow(call, host, *rolesWatch(liveTypes("host"+strconv.Itoa(i)+"-", 32)...).Changes)
		require.NoError(t, err)
	}
	_, err = rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
	require.ErrorAs(t, err, &capacity)
	require.Equal(t, 64+256, ticks.asked())
}

func TestWatchLiveCapacityWaitNeedsRoomForTheWholeFollow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig, _ := newLiveRig(t)
		window, ctx := rig.window()
		first, err := rig.hub.WatchFollow(ctx, window, *rolesWatch(liveTypes("a", 32)...).Changes)
		require.NoError(t, err)
		_, err = rig.hub.WatchFollow(ctx, window, *rolesWatch(liveTypes("b", 31)...).Changes)
		require.NoError(t, err)
		_, err = rig.hub.WatchFollow(ctx, window, *rolesWatch("roles", "jobs").Changes)
		var capacity *FollowCapacityError
		require.ErrorAs(t, err, &capacity)
		ready := make(chan bool, 1)
		go func() { ready <- capacity.Wait(ctx) }()
		synctest.Wait()
		require.Empty(t, ready, "releasing the refused follow's own partial set is not enough")
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		require.False(t, capacity.Wait(cancelled))
		require.NoError(t, rig.hub.Unwatch(ctx, window, first.Token))
		synctest.Wait()
		require.NotEmpty(t, ready)
		require.True(t, <-ready)
		require.True(t, capacity.Wait(ctx), "a slot returned before Wait must not be missed")
	})
}

func TestWatchLiveCancellationStopsAllOpensAndKeepsSlotsThroughRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opened := make(chan string, 64)
		releasing, finish := make(chan struct{}), make(chan struct{})
		defer close(finish)
		rig := newWatchRigWith(t, true, tickCall(func(ctx context.Context, p LivePopulation, _, _ func()) (func(), error) {
			opened <- p.Type
			if p.Type == "b" {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return func() {
				if p.Type == "a" {
					close(releasing)
					<-finish
				}
			}, nil
		}))
		window, ctx := rig.window()
		watched, err := rig.hub.Watch(ctx, window, rolesWatch("a", "b", "c"), DetailTrimmed)
		require.NoError(t, err)
		synctest.Wait()
		require.Len(t, opened, 3)
		require.ElementsMatch(t, []string{"a", "b", "c"}, []string{<-opened, <-opened, <-opened})
		require.NoError(t, rig.hub.Unwatch(ctx, window, watched.Token))
		synctest.Wait()
		select {
		case <-releasing:
		default:
			t.Fatal("cancellation did not release the earlier interest")
		}
		_, err = rig.hub.Watch(ctx, window, rolesWatch(liveTypes("first", 32)...), DetailTrimmed)
		require.NoError(t, err)
		more := rolesWatch(liveTypes("more", 32)...)
		_, err = rig.hub.Watch(ctx, window, more, DetailTrimmed)
		require.NoError(t, err)
		synctest.Wait()
		require.Len(t, opened, 63, "only the slot still in release is charged")
		_, err = rig.hub.WatchFollow(ctx, window, *more.Changes)
		var capacity *FollowCapacityError
		require.ErrorAs(t, err, &capacity)
	})
}

func TestWatchLiveCloseJoinsEstablishAndCancelsItsOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started, cancelled, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
		rig := newWatchRigWith(t, true, tickCall(func(ctx context.Context, _ LivePopulation, _, _ func()) (func(), error) {
			close(started)
			<-ctx.Done()
			close(cancelled)
			<-finish
			return nil, ctx.Err()
		}))
		window, ctx := rig.window()
		answer := make(chan error, 1)
		go func() {
			_, err := rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
			answer <- err
		}()
		<-started
		closed := make(chan struct{})
		go func() { rig.hub.Close(); close(closed) }()
		synctest.Wait()
		select {
		case <-closed:
			t.Error("close did not join the open")
		default:
		}
		close(finish)
		<-cancelled
		<-closed
		require.ErrorIs(t, <-answer, ErrFollowNotCovered)
	})
}

func TestWatchLiveCallbacksCanReenterTheSameEntry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var reenter func()
		rig := newWatchRigWith(t, true, tickCall(func(_ context.Context, _ LivePopulation, _, _ func()) (func(), error) {
			reenter()
			return reenter, nil
		}))
		window, ctx := rig.window()
		calls := make(chan error, 2)
		reenter = func() {
			_, err := rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
			calls <- err
		}
		_, err := rig.hub.WatchFollow(ctx, window, *rolesWatch("roles").Changes)
		require.NoError(t, err)
		require.ErrorIs(t, <-calls, ErrFollowNotCovered, "the pending interest is not active")
		rig.sources.remove(access.Key{Plugin: rigPlugin, Connection: rigConnection})
		rig.hub.ReachChanged(rigPlugin, rigConnection)
		rig.step()
		require.ErrorIs(t, <-calls, ErrFollowNotCovered)
	})
}

func TestWatchLiveConcurrentTicksAndWatchesEndWithNothingHeld(t *testing.T) {
	ticks := new(fakeTicks)
	rig := newWatchRigWith(t, false, ticks)
	var wg sync.WaitGroup
	for range 8 {
		window, ctx := rig.window()
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				watched, err := rig.hub.Watch(ctx, window, rolesWatch("roles"), DetailTrimmed)
				if err != nil {
					continue
				}
				for _, follow := range ticks.held() {
					follow.tick()
				}
				_ = rig.hub.Unwatch(ctx, window, watched.Token)
			}
		}()
	}
	wg.Wait()
	rig.hub.watches.workers.Wait()
	assert.Empty(t, ticks.held(), "every interest that was taken is let go of")
	require.NoError(t, rig.hub.watches.invariants())
}

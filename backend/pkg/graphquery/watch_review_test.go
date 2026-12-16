package graphquery

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The promises that the review of the registry held it to: a watch is told of what its caller may read and of nothing else, not even by when; a neighbourhood hears what maintenance
// changed; a reach that changes while a watch is taken, or while a watch is gone, is told; every call that waits for a watch is woken, and one that outlives its watch is told so;
// and no turn of the pump, no window and no host that does not answer holds up the other watches.

// watchEvery takes a watch of every connection the caller may read, which names none.
//
//nolint:revive // The principal and the context of a caller go together, as every test names them.
func (r *watchRig) watchEvery(principal invocation.Principal, ctx context.Context, load string) Watch {
	r.t.Helper()
	watched, err := r.hub.Watch(ctx, principal, WatchRequest{
		Changes: &WatchChanges{Connections: nil, Root: nil}, State: nil, Notify: true, Load: load, Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(r.t, err)
	return watched
}

// outcome is what a call of Next that waited answered.
type outcome struct {
	delta Delta
	err   error
}

// awaiting starts a call of Next that waits for the watch from the cursor it was given, and says where its outcome arrives.
//
//nolint:revive // The principal and the context of a caller go together, as every test names them.
func (r *watchRig) awaiting(principal invocation.Principal, ctx context.Context, watched Watch, results chan<- outcome) {
	go func() {
		delta, err := r.hub.Next(ctx, principal, watched.Token, watched.Cursor, MaxWatchWait, DetailTrimmed)
		results <- outcome{delta: delta, err: err}
	}()
}

func TestWatchACallerThatCannotReadAConnectionIsToldNothingOfWhatHappensToIt(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
	watched := rig.watchEvery(plugin, ctx, "a")
	followed, err := rig.hub.Watch(ctx, plugin, WatchRequest{
		Changes: nil, State: &WatchState{PluginID: "", Connection: ""}, Notify: true, Load: "b", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)
	waiting := make(chan outcome, 1)
	rig.awaiting(plugin, ctx, watched, waiting)
	rig.clock.waitArmed(1)

	other := access.Key{Plugin: rigOther, Connection: rigOtherConn}
	for _, happening := range []struct {
		name string
		do   func()
	}{
		{"it is listed", func() {
			rig.sources.set(accesstest.Observing(rigOther, rigOtherConn, rig.other, "nodes", "pods"))
			rig.hub.ReachChanged(rigOther, rigOtherConn)
		}},
		{"its nodes commit", func() {
			rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.foreignNodes()}})
		}},
		{"its history is expired", func() {
			rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired, Populations: nil, Environments: []graphhistory.Environment{rig.other}})
		}},
		{"its recording is switched", func() { rig.hub.StateChanged(rigOther, rigOtherConn, StateFlags{Recording: true, Record: false}) }},
		{"it stops", func() {
			rig.sources.remove(other)
			rig.hub.ReachChanged(rigOther, rigOtherConn)
		}},
	} {
		happening.do()
		rig.advance(WatchInterval)
		assert.Empty(t, rig.log.of(watched.Token), "the watch is told nothing when %s", happening.name)
		assert.Empty(t, rig.log.of(followed.Token), "the state watch is told nothing when %s", happening.name)
	}

	registry := rig.hub.watches
	registry.mu.Lock()
	assert.Empty(t, registry.pending, "nothing was queued to be told, or to wake a call that waits")
	assert.Empty(t, registry.marked)
	assert.Empty(t, registry.dirty)
	for _, w := range registry.tokens {
		assert.Zero(t, w.nudge)
		assert.Zero(t, w.unread)
		assert.Zero(t, w.resets)
	}
	registry.mu.Unlock()

	rig.clock.Advance(MaxWatchWait)
	answered := <-waiting
	require.NoError(t, answered.err)
	assert.True(t, answered.delta.quiet(), "the call that waited was told nothing")
	assert.Equal(t, rig.positionOfCursor(plugin, watched, watched.Cursor), rig.positionOfCursor(plugin, watched, answered.delta.Cursor), "and its cursor did not move")
}

func TestWatchAWatchThatNamesAConnectionTheCallerMayNotReadIsRefusedAndNeverHeld(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
	readable := WatchConnection{PluginID: rigPlugin, Connection: rigConnection, Types: nil}
	unreadable := WatchConnection{PluginID: rigOther, Connection: rigOtherConn, Types: nil}
	reads := rig.reader.calls("PopulationChanges")
	for name, changes := range map[string]*WatchChanges{
		"beside one it reads":                   {Connections: []WatchConnection{readable, unreadable}, Root: nil},
		"a type of one beside one it reads":     {Connections: []WatchConnection{readable, {PluginID: rigOther, Connection: rigOtherConn, Types: []string{"nodes"}}}, Root: nil},
		"beside the neighbourhood of a pod":     rig.rootOf("web-0", false, unreadable),
		"alone, which is what a read refuses":   {Connections: []WatchConnection{unreadable}, Root: nil},
		"first, before one that it reads":       {Connections: []WatchConnection{unreadable, readable}, Root: nil},
		"twice, with a type that it would read": {Connections: []WatchConnection{unreadable, unreadable}, Root: nil},
	} {
		_, err := rig.hub.Watch(ctx, plugin, WatchRequest{Changes: changes, State: nil, Notify: true, Load: "a", Replaces: "", Cursor: ""}, DetailTrimmed)
		require.Error(t, err, name)
		assert.Equal(t, "FORBIDDEN", resourcev2Code(err), name)
	}
	registry := rig.hub.watches
	assert.Zero(t, registry.listening.Load(), "no watch was held")
	assert.Empty(t, registry.entries)
	assert.Empty(t, registry.conns, "and no connection that the caller may not read is indexed")
	assert.Equal(t, reads, rig.reader.calls("PopulationChanges"), "a call that is refused costs the history no read")
}

func TestWatchAWatchOfANeighbourhoodHearsWhatMaintenanceChangedAndReadsNothingToHearIt(t *testing.T) {
	for _, links := range []bool{false, true} {
		for kind, cause := range map[MaintenanceKind]ResetCause{MaintenanceExpired: ResetExpired, MaintenanceCleared: ResetCleared, MaintenanceRules: ResetRules} {
			t.Run(fmt.Sprintf("links=%t/%s", links, cause), func(t *testing.T) {
				rig := newWatchRig(t, true)
				rig.listPods("web-0")
				rig.settle()
				window, ctx := rig.window()
				watched := rig.watchRoot(window, ctx, rig.rootOf("web-0", links))
				reads := rig.reader.calls("Changes") + rig.reader.calls("PopulationChanges")

				rig.hub.Maintained(Maintenance{Kind: kind, Populations: []graphhistory.Population{rig.pods()}, Environments: nil})
				rig.step()

				require.Len(t, rig.log.of(watched.Token), 1, "the watch is told that it must read again, though nothing changed in its neighbourhood")
				assert.Equal(t, reads, rig.reader.calls("Changes")+rig.reader.calls("PopulationChanges"), "and the history is asked nothing to tell it")
				delta := rig.next(window, ctx, watched, watched.Cursor)
				require.NotNil(t, delta.Reset)
				assert.Equal(t, cause, delta.Reset.Cause)
			})
		}
	}
}

func TestWatchAReachThatChangesWhileAWatchIsBeingTakenIsComputedAgainAndTold(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods"))
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	// The host says that the connection observes nodes too after the call has computed its reach, and before the registry holds the watch: between the two the gate is asked what was
	// cleared, and nothing else is.
	rig.gate.set(func(g *scriptedGate) {
		g.onClearedIn = func() {
			rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods", "nodes"))
			rig.hub.ReachChanged(rigPlugin, rigConnection)
		}
	})
	watched := rig.watchConnection(window, ctx, "a")
	rig.step()

	require.Len(t, rig.log.of(watched.Token), 1, "the reach the watch was taken under is not the reach of the connection now: the watch is told")
	delta := rig.next(window, ctx, watched, watched.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetReach, delta.Reset.Cause)

	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.nodes()}})
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(watched.Token), 2, "and what the connection came to observe is told when it commits: the entry is held by the reach of now")
}

func TestWatchAWatchThatContinuesACursorIsToldOfAReachThatChangedWhileItWasGoneAndEveryTimeItIsAsked(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	first := rig.watchConnection(window, ctx, "a")
	require.NoError(t, rig.hub.Unwatch(ctx, window, first.Token))

	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods"))
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	resumed, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "b", Replaces: "", Cursor: first.Cursor,
	}, DetailTrimmed)
	require.NoError(t, err)
	assert.Equal(t, first.Cursor, resumed.Cursor)
	rig.step()
	assert.Len(t, rig.log.of(resumed.Token), 1, "a watch that continues a cursor is told at once")

	delta := rig.next(window, ctx, resumed, first.Cursor)
	require.NotNil(t, delta.Reset, "the reach changed while nobody followed")
	assert.Equal(t, ResetReach, delta.Reset.Cause)
	assert.NotEqual(t, first.Cursor, delta.Cursor)
	lost := rig.next(window, ctx, resumed, first.Cursor)
	require.NotNil(t, lost.Reset, "a call that comes back with the cursor it had, because the answer was lost, is told the same again")
	assert.Equal(t, ResetReach, lost.Reset.Cause)
	assert.True(t, rig.next(window, ctx, resumed, delta.Cursor).quiet(), "and the cursor that the reset gave is under the reach of now")
}

func TestWatchAPositionHoldsTheReachItWasMadeUnderAndNothingElseIsAcceptedAsOne(t *testing.T) {
	position := watchPosition{
		reach: math.MaxUint64, grants: math.MaxUint64, after: "1700000000000000", end: "1700000000000009",
		nodes: feedPosition{state: feedMore, cursor: "seam:1"}, runs: feedPosition{state: feedDone, cursor: ""},
	}
	parsed, ok := parsePosition(position.text())
	require.True(t, ok)
	assert.Equal(t, position, parsed)

	rest := strings.TrimPrefix(position.text(), "18446744073709551615")
	for name, text := range map[string]string{
		"no reach":                     rest[1:],
		"a reach that has a zero":      "0" + position.text(),
		"a reach that is not a number": "x" + rest,
		"a reach that is too large":    "18446744073709551616" + rest,
		"a negative reach":             "-1" + rest,
	} {
		_, accepted := parsePosition(text)
		assert.False(t, accepted, name)
	}

	longest := watchPosition{
		reach: math.MaxUint64, grants: math.MaxUint64, after: graphhistory.Instant(strings.Repeat("9", maxInstantChars)), end: graphhistory.Instant(strings.Repeat("9", maxInstantChars)),
		nodes: feedPosition{state: feedMore, cursor: strings.Repeat("a", graphhistory.MaxCursorBytes)}, runs: feedPosition{state: feedMore, cursor: strings.Repeat("b", graphhistory.MaxCursorBytes)},
	}
	assert.LessOrEqual(t, len(longest.text()), maxPositionBytes, "the longest position that a window can be given fits the bound of its cursor")
}

func TestWatchEveryCallThatWaitsForAWatchIsWokenByAChangeAndByTheEndOfTheWatch(t *testing.T) {
	t.Run("a change wakes every call that waits", func(t *testing.T) {
		rig := newWatchRig(t, true)
		rig.listPods("web-0")
		rig.settle()
		window, ctx := rig.window()
		watched := rig.watchConnection(window, ctx, "a")
		results := make(chan outcome, 2)
		for range 2 {
			rig.awaiting(window, ctx, watched, results)
		}
		rig.clock.waitArmed(2)

		rig.updatePod("web-0", "2")
		rig.settle()
		rig.step()
		for range 2 {
			answered := <-results
			require.NoError(t, answered.err)
			assert.Equal(t, []string{"modified web-0"}, changedNames(answered.delta), "each call that waited is woken by the change and told it, and the clock has not moved")
		}
	})

	t.Run("a call whose wait is over reads once more", func(t *testing.T) {
		rig := newWatchRig(t, true)
		rig.listPods("web-0")
		rig.settle()
		window, ctx := rig.window()
		watched := rig.watchConnection(window, ctx, "a")
		results := make(chan outcome, 1)
		rig.awaiting(window, ctx, watched, results)
		rig.clock.waitArmed(1)

		rig.updatePod("web-0", "2")
		rig.settle()
		rig.clock.Advance(MaxWatchWait)
		answered := <-results
		require.NoError(t, answered.err)
		assert.Equal(t, []string{"modified web-0"}, changedNames(answered.delta), "the pump has not told the call, and a change that is there when the wait ends is not answered as nothing")
	})

	t.Run("the end of the watch is told to every call that waits", func(t *testing.T) {
		rig := newWatchRig(t, true)
		rig.listPods("web-0")
		rig.settle()
		window, ctx := rig.window()
		watched := rig.watchConnection(window, ctx, "a")
		results := make(chan outcome, 2)
		for range 2 {
			rig.awaiting(window, ctx, watched, results)
		}
		rig.clock.waitArmed(2)

		require.NoError(t, rig.hub.Unwatch(ctx, window, watched.Token))
		for range 2 {
			answered := <-results
			require.Error(t, answered.err, "a call that waited for a watch that is gone is not answered as if nothing changed")
			assert.Equal(t, "NOT_FOUND", resourcev2Code(answered.err))
		}
	})

	t.Run("a watch has as many calls that wait as it may", func(t *testing.T) {
		rig := newWatchRig(t, true)
		rig.listPods("web-0")
		rig.settle()
		window, ctx := rig.window()
		watched := rig.watchConnection(window, ctx, "a")
		results := make(chan outcome, MaxWatchWaiters)
		for range MaxWatchWaiters {
			rig.awaiting(window, ctx, watched, results)
		}
		rig.clock.waitArmed(MaxWatchWaiters)

		_, err := rig.hub.Next(ctx, window, watched.Token, watched.Cursor, MaxWatchWait, DetailTrimmed)
		require.Error(t, err)
		assert.Equal(t, "RESOURCE_LIMIT", resourcev2Code(err), "one call more is refused at once, and holds no goroutine and no timer")
		require.NoError(t, rig.hub.Unwatch(ctx, window, watched.Token))
		for range MaxWatchWaiters {
			require.Error(t, (<-results).err)
		}
	})
}

func TestWatchATurnOfThePumpReadsAtMostAFewNeighbourhoodsAndServesTheOneServedLongestAgoFirst(t *testing.T) {
	rig := newWatchRig(t, true)
	const watching = MaxPeeksPerStep + 2
	names := make([]string, watching+1)
	for i := range names {
		names[i] = fmt.Sprintf("pod-%02d", i)
	}
	rig.listPods(names...)
	rig.settle()
	window, ctx := rig.window()
	for _, name := range names[:watching] {
		rig.watchRoot(window, ctx, rig.rootOf(name, false))
	}
	registry := rig.hub.watches
	reads := func() int { return rig.reader.calls("Changes") + rig.reader.calls("PopulationChanges") }
	marked := func() int {
		registry.mu.Lock()
		defer registry.mu.Unlock()
		return len(registry.marked)
	}
	commit := graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}}

	rig.hub.Committed(commit)
	require.Equal(t, watching, marked(), "one commit of pods marks every neighbourhood of a pod")
	select {
	case <-registry.wake:
	default:
	}
	before := reads()
	rig.step()
	assert.Equal(t, MaxPeeksPerStep, reads()-before, "a turn makes no more reads than it may")
	assert.Equal(t, watching-MaxPeeksPerStep, marked(), "and leaves the rest marked")
	assert.Len(t, registry.wake, 1, "for the turn that follows, which nothing else would wake")
	rig.step()
	assert.Equal(t, watching, reads()-before, "the turn that follows reads what is left, and every entry was read once")
	assert.Zero(t, marked())

	rig.clock.Advance(WatchInterval)
	late := rig.watchRoot(window, ctx, rig.rootOf(names[watching], false))
	rig.hub.Committed(commit)
	rig.step()
	registry.mu.Lock()
	served := registry.tokens[late.Token].entry.last
	registry.mu.Unlock()
	assert.Equal(t, rig.clock.Now(), served, "the entry that was never served is read first although it was marked last")
	assert.Equal(t, watching+1-MaxPeeksPerStep, marked())
}

func TestWatchAWindowThatDoesNotHearHoldsUpItsOwnNudgesAndNobodyElses(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.log.settle = nil
	rig.listPods("web-0")
	rig.settle()
	deaf, deafCtx := rig.window()
	heard, heardCtx := rig.window()
	deafWatch := rig.watchConnection(deaf, deafCtx, "a")
	heardWatch := rig.watchConnection(heard, heardCtx, "a")
	release := make(chan struct{})
	entered := make(chan struct{}, 4)
	registry := rig.hub.watches
	registry.nudge = func(owner string, n Nudge) {
		if n.Token == deafWatch.Token {
			entered <- struct{}{}
			<-release
		}
		rig.log.add(owner, n)
	}
	told := func(token string) int {
		rig.log.mu.Lock()
		defer rig.log.mu.Unlock()
		count := 0
		for _, nudge := range rig.log.sent {
			if nudge.Token == token {
				count++
			}
		}
		return count
	}

	rig.updatePod("web-0", "2")
	rig.settle()
	registry.step(context.Background())
	<-entered
	rig.log.wait(1)
	assert.Equal(t, 1, told(heardWatch.Token), "the window that hears is told while the one that does not hear is held in the host's emitter")
	assert.Zero(t, told(deafWatch.Token))

	for i := range 5 {
		rig.updatePod("web-0", fmt.Sprintf("later-%d", i))
		rig.settle()
		rig.clock.Advance(WatchInterval)
		registry.step(context.Background())
		// An interval of the host is a quarter of a second, in which the goroutine of the window that hears has told its nudge. The steps of a test follow one another at once, and a
		// nudge that is handed over while the last of its token still waits for that goroutine is merged into it (which is the promise of the queue, and no count to wait for), so
		// the test lets the window hear the nudge of each step before the next.
		rig.log.wait(2 + i)
	}
	assert.Equal(t, 6, told(heardWatch.Token), "the pump went on being told, and told the window that hears at each interval")
	registry.mu.Lock()
	box := registry.outboxes[deaf.Owner()]
	require.NotNil(t, box)
	assert.Len(t, box.tokens, 1, "what waits for the window that does not hear is one nudge: a nudge carries no data, so those that come are merged")
	assert.Equal(t, Nudge{Token: deafWatch.Token, Data: true}, box.nudges[deafWatch.Token].Nudge)
	registry.mu.Unlock()

	rig.hub.Close()
	close(release)
	registry.senders.Wait()
	assert.Equal(t, 1, told(deafWatch.Token), "the closing did not wait for the emitter, and after it nothing was told: the nudge that was held is the only one")
	assert.Equal(t, 6, told(heardWatch.Token))
}

func TestWatchAWindowThatDoesNotHearAndTakesAndLetsGoOfWatchesLeavesNothingBehindInItsQueue(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.log.settle = nil
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	registry := rig.hub.watches
	registry.nudge = func(string, Nudge) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	}
	tokens := make([]string, 0, 24)
	for i := range 24 {
		tokens = append(tokens, rig.watchConnection(window, ctx, fmt.Sprintf("load-%d", i)).Token)
	}
	rig.updatePod("web-0", "2")
	rig.settle()
	registry.step(context.Background())
	<-entered
	registry.mu.Lock()
	queued := len(registry.outboxes[window.Owner()].tokens)
	registry.mu.Unlock()
	assert.Equal(t, len(tokens)-1, queued, "one nudge is in the emitter, which does not hear, and each of the others waits for it")

	for _, token := range tokens {
		require.NoError(t, rig.hub.Unwatch(ctx, window, token))
	}
	registry.mu.Lock()
	assert.Empty(t, registry.outboxes[window.Owner()].tokens, "a watch that was let go of has nothing left to be told")
	assert.Empty(t, registry.outboxes[window.Owner()].nudges)
	registry.mu.Unlock()
	close(release)
	registry.senders.Wait()
	require.NoError(t, registry.invariants())
}

func TestWatchAWindowThatDoesNotHearAndLetsGoOfWatchesCannotRefuseAnotherWindowRoomForItsWatches(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.log.settle = nil
	deaf, deafCtx := rig.window()
	heard, heardCtx := rig.window()
	registry := rig.hub.watches
	release := make(chan struct{})
	var mu sync.Mutex
	deafTokens := make(map[string]struct{})
	registry.nudge = func(owner string, n Nudge) {
		mu.Lock()
		_, isDeaf := deafTokens[n.Token]
		mu.Unlock()
		if isDeaf {
			<-release
		}
		rig.log.add(owner, n)
	}
	take := func(principal invocation.Principal, ctx context.Context, load int, deafOwner bool) error {
		watched, err := rig.hub.Watch(ctx, principal, WatchRequest{
			Changes: nil, State: &WatchState{PluginID: "", Connection: ""}, Notify: true, Load: fmt.Sprintf("load-%d", load), Replaces: "", Cursor: "",
		}, DetailTrimmed)
		if err == nil && deafOwner {
			mu.Lock()
			deafTokens[watched.Token] = struct{}{}
			mu.Unlock()
		}
		return err
	}

	// The window that does not hear holds as many as it may, and lets go of one for each it takes, as a page that is loaded again and again does: every one it lets go of is told to
	// it, and none is heard, until it has as many waiting as the registry holds for one window.
	for load := range MaxWatchesWindow {
		require.NoError(t, take(deaf, deafCtx, load, true))
	}
	granted := 0
	var refused error
	for load := MaxWatchesWindow; load < MaxWatchesWindow+maxEndedPending+100 && refused == nil; load++ {
		if refused = take(deaf, deafCtx, load, true); refused == nil {
			granted++
		}
	}
	require.Error(t, refused, "a window with that many nudges waiting is refused room")
	assert.Equal(t, "RESOURCE_LIMIT", resourcev2Code(refused))
	assert.GreaterOrEqual(t, granted, maxEndedPending-1)

	// Another window, at its limit, is given room all the same: what one window does not hear is its own.
	for load := range MaxWatchesWindow {
		require.NoError(t, take(heard, heardCtx, load, false))
	}
	require.NoError(t, take(heard, heardCtx, MaxWatchesWindow, false), "a window that hears is not refused room for what another does not hear")
	close(release)
	registry.senders.Wait()
	require.NoError(t, registry.invariants())
}

func TestWatchAHostThatDoesNotAnswerWhatAConnectionObservesIsGivenUpOnAtTheDeadline(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")
	registry := rig.hub.watches
	registry.mu.Lock()
	signature := registry.tokens[watched.Token].entry.signature
	registry.mu.Unlock()

	rig.sources.stall(access.Key{Plugin: rigPlugin, Connection: rigConnection}, true)
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	registry.step(context.Background())
	rig.clock.waitArmed(1)
	rig.clock.Advance(pumpReadTimeout)
	registry.workers.Wait()
	rig.sources.stall(access.Key{Plugin: rigPlugin, Connection: rigConnection}, false)

	registry.mu.Lock()
	assert.Equal(t, signature, registry.tokens[watched.Token].entry.signature, "a failed refresh is not a new empty reach")
	assert.True(t, registry.tokens[watched.Token].entry.suspended())
	registry.mu.Unlock()
	assert.Empty(t, rig.log.of(watched.Token))
}

func TestWatchAKindOfCallerHoldsNoMoreWatchesThanItsBudgetForAllItsOwnersTogetherAndStarvesNoOtherKind(t *testing.T) {
	rig := newWatchRig(t, true)
	state := func(load int) WatchRequest {
		return WatchRequest{Changes: nil, State: &WatchState{PluginID: "", Connection: ""}, Notify: true, Load: fmt.Sprintf("load-%d", load%8), Replaces: "", Cursor: ""}
	}
	var first Watch
	var firstOwner invocation.Principal
	var firstCtx context.Context
	for window := range MaxWatchesAllWindows / MaxWatchesWindow {
		principal, ctx := rig.window()
		for i := range MaxWatchesWindow {
			watched, err := rig.hub.Watch(ctx, principal, state(i), DetailTrimmed)
			require.NoError(t, err)
			if window == 0 && i == 0 {
				first, firstOwner, firstCtx = watched, principal, ctx
			}
		}
	}
	require.Equal(t, MaxWatchesAllWindows, int(rig.hub.watches.listening.Load()))
	extra, extraCtx := rig.window()
	_, err := rig.hub.Watch(extraCtx, extra, state(0), DetailTrimmed)
	require.Error(t, err, "a window that holds none is refused when the windows hold as many as they may")
	assert.Equal(t, "RESOURCE_LIMIT", resourcev2Code(err))
	require.NoError(t, rig.hub.watches.invariants())

	host, hostCtx := rig.principal(invocation.KindHost, "")
	for i := range MaxWatchesAllHost {
		_, err = rig.hub.Watch(hostCtx, host, state(i), DetailTrimmed)
		require.NoError(t, err, "the host's own watches are not starved by the windows: it holds %d while they hold as many as they may", i)
	}
	plugin, pluginCtx := rig.principal(invocation.KindPlugin, rigPlugin)
	_, err = rig.hub.Watch(pluginCtx, plugin, state(0), DetailTrimmed)
	require.NoError(t, err, "nor is a plugin's")
	_, err = rig.hub.Watch(hostCtx, host, state(0), DetailTrimmed)
	require.Error(t, err, "and the host is held to its own budget")
	assert.Equal(t, "RESOURCE_LIMIT", resourcev2Code(err))
	require.NoError(t, rig.hub.watches.invariants())

	require.NoError(t, rig.hub.Unwatch(firstCtx, firstOwner, first.Token))
	_, err = rig.hub.Watch(extraCtx, extra, state(0), DetailTrimmed)
	require.NoError(t, err, "and a window is granted one when another is let go of")
}

type stateHostWindow struct{ native invocation.Principal }

func (w stateHostWindow) HostWindow(caller invocation.Principal) bool { return w.native == caller }

func TestWatchStateEveryConnectionUsesTheOwnersHostPermission(t *testing.T) {
	rig := newWatchRig(t, true)
	page, pageCtx := rig.window()
	native, nativeCtx := rig.window()
	rig.hub.policy = access.New(rig.sources, access.WithHostWindows(stateHostWindow{native: native}))
	request := WatchRequest{State: &WatchState{}, Load: "settings", Notify: true}
	browser, err := rig.hub.Watch(pageCtx, page, request, DetailTrimmed)
	require.NoError(t, err)
	window, err := rig.hub.Watch(nativeCtx, native, request, DetailTrimmed)
	require.NoError(t, err)
	rig.hub.StateChanged(access.HostPlugin, access.HostConnection, StateFlags{Recording: true, Record: true})
	rig.step()
	assert.Equal(t, []Nudge{{Token: window.Token, Recording: true, Record: true}}, rig.log.of(window.Token))
	assert.Empty(t, rig.log.of(browser.Token))
	assert.Empty(t, rig.next(page, pageCtx, browser, "").State)
}

func TestWatchStateRechecksWindowBoundaryBeforeMarking(t *testing.T) {
	rig := newWatchRig(t, true)
	scope := invocation.NewScope(invocation.KindWindow)
	denied := false
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if denied && target.Connection == rigConnection {
			return access.ErrNotPermitted
		}
		return nil
	}))
	ctx, err := boundary.Admit(scope.Context(t.Context()), OperationWatch, invocation.Target{})
	require.NoError(t, err)
	for _, target := range []*WatchState{{PluginID: rigPlugin, Connection: rigConnection}, {}} {
		_, err = rig.hub.Watch(ctx, scope.Principal(), WatchRequest{State: target, Notify: true}, DetailTrimmed)
		require.NoError(t, err)
	}
	denied = true
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Record: true})
	rig.step()
	assert.Empty(t, rig.log.all())
}

func TestWatchStateJoiningBetweenEventsSeesOnlyLaterFlags(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	request := WatchRequest{State: &WatchState{}, Notify: true, Load: "settings"}
	first, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
	require.NoError(t, err)
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Record: true})
	second, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
	require.NoError(t, err)
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Recording: true})
	rig.step()
	assert.Equal(t, []Nudge{{Token: first.Token, Recording: true, Record: true}}, rig.log.of(first.Token))
	assert.Equal(t, []Nudge{{Token: second.Token, Recording: true}}, rig.log.of(second.Token))
}

func TestWatchStateAdmissionNeverObservesTheConnection(t *testing.T) {
	rig := newWatchRig(t, true)
	principal, ctx := rig.window()
	var observed []access.Key
	rig.sources.observed = func(key access.Key) { observed = append(observed, key) }
	request := WatchRequest{State: &WatchState{PluginID: rigPlugin, Connection: rigConnection}, Load: "state"}
	watched, err := rig.hub.Watch(ctx, principal, request, DetailTrimmed)
	require.NoError(t, err)
	assert.Empty(t, watched.Cursor)
	assert.Empty(t, observed, "slot-free admission cannot ask for a plugin catalog")
	assert.Zero(t, rig.reader.calls("PopulationChanges"))
}

type stateAdmissionGate struct {
	entered chan struct{}
	release chan struct{}
}

func (*stateAdmissionGate) SessionCurrent(session string) bool { return session != "" }

func (g *stateAdmissionGate) Reads(string, string, string) bool {
	g.entered <- struct{}{}
	<-g.release
	return true
}

func TestWatchStateSlotFreeAdmissionsAreBounded(t *testing.T) {
	for _, owners := range []int{1, MaxStateAdmissions / MaxStateAdmissionsOwner} {
		synctest.Test(t, func(t *testing.T) { testStateAdmissions(t, owners) })
	}
}

func testStateAdmissions(t *testing.T, owners int) {
	rig := newWatchRig(t, true)
	limit := MaxStateAdmissionsOwner * owners
	gate := &stateAdmissionGate{entered: make(chan struct{}, limit+1), release: make(chan struct{})}
	rig.hub.policy = access.New(rig.sources, access.WithAgents(gate))
	result := make(chan error, limit+1)
	request := WatchRequest{State: &WatchState{PluginID: rigPlugin, Connection: rigConnection}}
	agent := func(id int) func() {
		caller, ctx := rig.principal(invocation.KindAgent, fmt.Sprintf("agent-%d", id))
		return func() {
			_, err := rig.hub.Watch(ctx, caller, request, DetailTrimmed)
			result <- err
		}
	}
	var ask func()
	for i := range owners {
		for range MaxStateAdmissionsOwner {
			go agent(i)()
		}
		ask = agent(i) // A fresh principal of this session shares its admission bound.
	}
	synctest.Wait()
	if owners > 1 {
		ask = agent(owners) // The global limit must refuse even a fresh owner.
	}
	go ask()
	synctest.Wait()
	assert.Len(t, gate.entered, limit)
	close(gate.release)
	refused := 0
	for range limit + 1 {
		if err := <-result; err != nil {
			assert.Equal(t, "RESOURCE_LIMIT", resourcev2Code(err))
			refused++
		}
	}
	assert.Equal(t, 1, refused)
}

func TestWatchRetirementPinsAdmission(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	taken, resume := rig.holdObservation()
	result := make(chan error, 1)
	go func() {
		_, err := rig.hub.Watch(ctx, window, WatchRequest{Changes: &WatchChanges{}, Load: "load"}, DetailTrimmed)
		result <- err
	}()
	<-taken
	rig.hub.RetireOwner(window.Owner())
	for i := range MaxRetiredOwners {
		rig.hub.RetireOwner(fmt.Sprintf("other-%d", i))
	}
	resume()
	err := <-result
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", resourcev2Code(err))
	assert.Empty(t, rig.hub.watches.tokens)
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchFailedAdmissionKeepsOldLoad(t *testing.T) {
	for _, replaces := range []string{"", "old"} {
		t.Run("replaces="+replaces, func(t *testing.T) {
			rig := newWatchRig(t, true)
			window, ctx := rig.window()
			old := rig.watchConnection(window, ctx, "old")
			for range MaxWatchesWindow - 1 {
				rig.watchConnection(window, ctx, "current")
			}
			request := WatchRequest{Changes: &WatchChanges{}, Load: "new", Replaces: replaces, Cursor: "bad-cursor"}
			_, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
			require.Error(t, err)
			rig.step()
			assert.Empty(t, rig.log.of(old.Token), "a rejected watch cannot end another load")
			_, err = rig.hub.Next(ctx, window, old.Token, old.Cursor, 0, DetailTrimmed)
			require.NoError(t, err, "even an explicit replacement is conditional on admission")
			require.NoError(t, rig.hub.watches.invariants())
		})
	}
}

func TestWatchReservesBeforeReach(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	for range MaxWatchesWindow - 1 {
		_, err := rig.hub.Watch(ctx, window, WatchRequest{State: &WatchState{}, Load: "load"}, DetailTrimmed)
		require.NoError(t, err)
	}
	request := WatchRequest{Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection}}}, Load: "load"}
	taken, resume := rig.holdObservation()
	last := make(chan error, 1)
	go func() {
		_, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
		last <- err
	}()
	<-taken
	observations := 0
	rig.sources.observed = func(access.Key) { observations++ }
	ask := func() {
		t.Helper()
		_, err := rig.hub.Watch(ctx, window, request, DetailTrimmed)
		if assert.Error(t, err) {
			assert.Equal(t, "RESOURCE_LIMIT", resourcev2Code(err))
		}
		assert.Zero(t, observations, "a full owner cannot force a catalog fetch")
	}
	ask()
	resume()
	require.NoError(t, <-last)
	ask()
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchACallThatTheRegistryRefusesCostsTheHistoryNoRead(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	request := func(load string) WatchRequest {
		return WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
			Notify: true, Load: load, Replaces: "", Cursor: "",
		}
	}
	reads := rig.reader.calls("PopulationChanges")

	retired, retiredCtx := rig.window()
	rig.hub.RetireOwner(retired.Owner())
	_, err := rig.hub.Watch(retiredCtx, retired, request("a"), DetailTrimmed)
	require.Error(t, err)
	assert.Equal(t, "NOT_FOUND", resourcev2Code(err), "an owner that was retired takes no watch")
	assert.Equal(t, reads, rig.reader.calls("PopulationChanges"), "and the history was not asked where it would begin")

	full, fullCtx := rig.window()
	for range MaxWatchesWindow {
		_, err = rig.hub.Watch(fullCtx, full, WatchRequest{Changes: nil, State: &WatchState{PluginID: "", Connection: ""}, Notify: true, Load: "same", Replaces: "", Cursor: ""}, DetailTrimmed)
		require.NoError(t, err)
	}
	_, err = rig.hub.Watch(fullCtx, full, request("same"), DetailTrimmed)
	require.Error(t, err)
	assert.Equal(t, "RESOURCE_LIMIT", resourcev2Code(err), "a window at its limit that has no older page load to let go of is refused")
	assert.Equal(t, reads, rig.reader.calls("PopulationChanges"), "and the history was not asked either")

	rig.hub.Close()
	_, err = rig.hub.Watch(fullCtx, full, request("other"), DetailTrimmed)
	require.Error(t, err)
	assert.Equal(t, "UNAVAILABLE", resourcev2Code(err), "a registry that is closed takes no watch")
	assert.Equal(t, reads, rig.reader.calls("PopulationChanges"))
}

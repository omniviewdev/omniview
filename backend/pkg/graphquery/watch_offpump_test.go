package graphquery

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// What a plugin does, or does not do, in answering the host holds up what the registry tells of a connection that has nothing to do with it: the pump never asks it.

// turnWithoutWaiting runs a turn of the pump on a goroutine, and fails the test if the turn waits for something that nobody answers. The guard is a failure detector and never an
// outcome: a turn that does not wait returns at once.
func (r *watchRig) turnWithoutWaiting(release func()) {
	r.t.Helper()
	done := make(chan struct{})
	go func() {
		r.hub.watches.step(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		release()
		<-done
		r.t.Fatal("a turn of the pump waited for the host")
	}
	r.log.flush()
}

// holdObservation blocks the first answer after the host has taken its snapshot. Later calls see the current sources.
func (r *watchRig) holdObservation() (<-chan struct{}, func()) {
	taken, release := make(chan struct{}), make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	r.t.Cleanup(resume)
	r.sources.observed = func(access.Key) {
		r.sources.mu.Lock()
		first := r.sources.observed != nil
		r.sources.observed = nil
		r.sources.mu.Unlock()
		if first {
			close(taken)
			<-release
		}
	}
	return taken, resume
}

func TestWatchSuspendingAnUnsentNudgeDoesNotSpendItsInterval(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "load")
	settings, err := rig.hub.Watch(ctx, window, WatchRequest{State: &WatchState{}, Notify: true, Load: "settings"}, DetailTrimmed)
	require.NoError(t, err)
	registry := rig.hub.watches
	entered, release := make(chan struct{}), make(chan struct{})
	registry.nudge = func(owner string, n Nudge) {
		if n.Token == settings.Token {
			close(entered)
			<-release
		}
		rig.log.add(owner, n)
	}
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Record: true})
	registry.step(ctx)
	<-entered

	// A commit queues a data nudge behind the state nudge. A relist suspends it before the owner can hear it.
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}})
	registry.step(ctx)
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	close(release)
	registry.senders.Wait()
	assert.Empty(t, rig.log.of(watched.Token))

	// The relist confirms the reach. The first real notification is due now, not one more interval later.
	registry.step(ctx)
	registry.workers.Wait()
	rig.step()
	assert.Equal(t, []Nudge{{Token: watched.Token, Data: true}}, rig.log.of(watched.Token))
}

func TestWatchSuspendsLostPopulation(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "load")
	registry := rig.hub.watches
	waiting := make(chan outcome, 1)
	rig.awaiting(window, ctx, watched, waiting)
	rig.clock.waitArmed(1)
	wake := registry.listen(registry.tokens[watched.Token])

	rig.sources.remove(access.Key{Plugin: rigPlugin, Connection: rigConnection})
	taken, resume := rig.holdObservation()
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	registry.step(ctx)
	<-taken
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}})
	registry.step(ctx)
	assert.Empty(t, rig.log.of(watched.Token), "the previous index must not announce a commit")
	select {
	case <-wake:
		t.Error("the commit woke a reader while the reach was unknown")
	default:
	}
	resume()
	registry.workers.Wait()
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1)
	result := <-waiting
	require.NoError(t, result.err)
	require.NotNil(t, result.delta.Reset)
	assert.Equal(t, ResetReach, result.delta.Reset.Cause)
	assert.Empty(t, result.delta.Reset.Connections)
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}})
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(watched.Token), 1, "no further news of the lost population")
}

func TestWatchRefreshReplaysOnlyRetainedMarks(t *testing.T) {
	for _, kept := range []bool{true, false} {
		t.Run(fmt.Sprintf("kept=%t", kept), func(t *testing.T) {
			rig := newWatchRig(t, true)
			window, ctx := rig.window()
			watched := rig.watchConnection(window, ctx, "load")
			registry := rig.hub.watches
			taken, resume := rig.holdObservation()
			rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods"))
			rig.hub.ReachChanged(rigPlugin, rigConnection)
			registry.step(ctx)
			<-taken
			gap := rig.next(window, ctx, watched, watched.Cursor)
			require.NotNil(t, gap.Reset)
			require.Equal(t, ResetReach, gap.Reset.Cause)
			population := rig.nodes()
			if kept {
				population = rig.pods()
			}
			rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{population}})
			registry.step(ctx)
			assert.Empty(t, rig.log.of(watched.Token))
			resume()
			registry.workers.Wait()
			rig.step()
			if kept {
				assert.Len(t, rig.log.of(watched.Token), 1, "a commit the new reach still includes must not be lost")
			} else {
				assert.Empty(t, rig.log.of(watched.Token), "the caller already read the narrower reach")
			}
		})
	}
}

func TestWatchSkipsStalledCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWatchRig(t, true)
		// Both the pump's deadline and the host's observation run on the bubble clock.
		rig.hub.watches.clock = systemClock{}
		rig.listPods("web-0")
		rig.settle()
		window, ctx := rig.window()
		watched := rig.watchEvery(window, ctx, "a")
		key := access.Key{Plugin: rigOther, Connection: rigOtherConn}
		rig.sources.stall(key, true)
		asked := 0
		rig.sources.observed = func(k access.Key) {
			if k == key {
				asked++
			}
		}
		rig.hub.ReachChanged(rigOther, rigOtherConn)
		rig.updatePod("web-0", "2")
		rig.settle()
		rig.step()
		require.Len(t, rig.log.of(watched.Token), 1, "the healthy connection is not suspended by the stalled catalog")

		read, cancel := context.WithTimeout(ctx, pumpReadTimeout)
		defer cancel()
		delta := rig.next(window, read, watched, watched.Cursor)
		require.NotNil(t, delta.Reset)
		assert.Equal(t, ResetReach, delta.Reset.Cause)
		assert.Equal(t, []WatchedConnection{{Plugin: rigPlugin, Connection: rigConnection}}, delta.Reset.Connections)
		assert.Equal(t, []Skipped{{Plugin: rigOther, Connection: rigOtherConn, Reason: SkipNotObserved}}, delta.Coverage.Skipped)
		rig.hub.ReachChanged(rigOther, rigOtherConn)
		rig.step()
		assert.Equal(t, 1, asked, "neither Next nor another change bypasses the connection's backoff")

		rig.sources.stall(key, false)
		<-time.After(pumpReadTimeout)
		rig.step()
		require.Len(t, rig.log.of(watched.Token), 2, "the restored connection is reported after the backoff")
		next := rig.next(window, ctx, watched, delta.Cursor)
		require.NotNil(t, next.Reset)
		assert.Len(t, next.Reset.Connections, 2)
		assert.Empty(t, next.Coverage.Skipped)
	})
}

func TestWatchBudgetShareCannotBackOffSingleRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWatchRig(t, true)
		rig.hub.watches.clock = systemClock{}
		rig.listPods("web-0")
		rig.settle()
		for i := range 18 {
			rig.sources.set(accesstest.Observing(rigOther, fmt.Sprintf("extra-%d", i), rig.other, "nodes"))
		}
		// A catalog that takes 300 ms outlasts the 200 ms share of a twenty-connection watch.
		key := access.Key{Plugin: rigPlugin, Connection: rigConnection}
		ready := time.After(300 * time.Millisecond)
		rig.sources.stall(key, true)
		window, ctx := rig.window()
		rig.watchEvery(window, ctx, "wide")
		rig.sources.stall(key, false)
		rig.sources.observed = func(k access.Key) {
			if k == key {
				<-ready
			}
		}
		page, read := rig.window()
		answer, err := rig.hub.Catalog(read, page, CatalogRequest{Target: Target{PluginID: rigPlugin, Route: connectionRoute(rigConnection)}})
		require.NoError(t, err, "the Graph page has its own full observation budget")
		assert.NotEmpty(t, answer.Types)
	})
}

func TestWatchPartialRetryKeepsHealthyNudgesLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWatchRig(t, true)
		registry := rig.hub.watches
		registry.clock = systemClock{}
		rig.listPods("web-0")
		rig.settle()
		key := access.Key{Plugin: rigOther, Connection: rigOtherConn}
		rig.sources.stall(key, true)
		window, ctx := rig.window()
		watched := rig.watchEvery(window, ctx, "partial")
		rig.step()
		retrying := make(chan struct{})
		rig.sources.observed = func(k access.Key) {
			if k == key {
				close(retrying)
			}
		}
		<-time.After(time.Second)
		registry.step(ctx)
		<-retrying
		rig.updatePod("web-0", "2")
		rig.settle()
		registry.step(ctx)
		assert.Len(t, rig.log.of(watched.Token), 1, "the healthy commit is delivered while the skipped catalog is still pending")
		registry.workers.Wait()
	})
}

func TestWatchPartialRetryRestoresRacingRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWatchRig(t, true)
		rig.hub.watches.clock = systemClock{}
		rig.listPods("web-0")
		rig.settle()
		window, ctx := rig.window()
		watched := rig.watchEvery(window, ctx, "full")
		key := access.Key{Plugin: rigPlugin, Connection: rigConnection}
		rig.sources.stall(key, true)
		rig.hub.ReachChanged(rigPlugin, rigConnection)
		rig.step()
		require.Len(t, rig.log.of(watched.Token), 1)

		// Next skips the first connection in backoff, then pauses on the second. The retry
		// restores the original reach before this read can record its narrower one.
		<-time.After(WatchInterval)
		taken, resume := rig.holdObservation()
		result := make(chan outcome, 1)
		go func() {
			delta, err := rig.hub.Next(ctx, window, watched.Token, watched.Cursor, 0, DetailTrimmed)
			result <- outcome{delta: delta, err: err}
		}()
		<-taken
		rig.sources.stall(key, false)
		<-time.After(time.Second - WatchInterval)
		rig.step()
		assert.Len(t, rig.log.of(watched.Token), 1)
		resume()
		read := <-result
		require.NoError(t, read.err)
		require.NotNil(t, read.delta.Reset)
		assert.Equal(t, []WatchedConnection{{Plugin: rigOther, Connection: rigOtherConn}}, read.delta.Reset.Connections)
		rig.step()
		assert.Len(t, rig.log.of(watched.Token), 2, "a restored reach must be announced after the narrower read returns")
	})
}

func TestWatchForeignConnectionsCannotShortenObservation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		delay := func(hidden int) time.Duration {
			rig := newWatchRig(t, true)
			plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
			for i := range hidden {
				rig.sources.set(accesstest.Observing(rigOther, fmt.Sprintf("hidden-%d", i), rig.other, "nodes"))
			}
			rig.sources.stall(access.Key{Plugin: rigPlugin, Connection: rigConnection}, true)
			start := time.Now()
			reach, err := rig.hub.policy.Reach(ctx, plugin, nil)
			require.NoError(t, err)
			require.Empty(t, reach.Allow())
			return time.Since(start)
		}
		assert.Equal(t, delay(0), delay(MaxWatchTargets), "the timeout cannot reveal the number of other connections")
	})
}

func TestWatchShortReadCannotBackOffOtherCallers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newWatchRig(t, true)
		window, ctx := rig.window()
		key := access.Key{Plugin: rigOther, Connection: rigOtherConn}
		rig.sources.stall(key, true)
		short, cancel := context.WithTimeout(ctx, WatchInterval)
		defer cancel()
		reach, err := rig.hub.policy.Reach(short, window, nil)
		require.NoError(t, err)
		assert.NotContains(t, reach.Allow(), rig.foreignNodes())
		rig.sources.stall(key, false)
		other, otherCtx := rig.window()
		reach, err = rig.hub.policy.Reach(otherCtx, other, nil)
		require.NoError(t, err)
		assert.Contains(t, reach.Allow(), rig.foreignNodes(), "one caller's short deadline is not a shared catalog failure")
	})
}

func TestWatchReachChangeKeepsFailureBackoff(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")
	registry := rig.hub.watches
	key := access.Key{Plugin: rigPlugin, Connection: rigConnection}
	rig.sources.stall(key, true)
	taken, resume := rig.holdObservation()
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	registry.step(ctx)
	<-taken
	rig.clock.Advance(pumpReadTimeout)
	resume()
	registry.workers.Wait()
	rig.sources.stall(key, false)
	rig.sources.remove(key)
	rig.step()
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	rig.step()
	assert.Empty(t, rig.log.of(watched.Token), "a change cannot take another worker before the retry is due")
	rig.advance(WatchInterval)
	require.Len(t, rig.log.of(watched.Token), 1)
}

func TestWatchForeignChangeDoesNotSuspendEvery(t *testing.T) {
	rig := newWatchRig(t, true)
	plugin, ctx := rig.principal(invocation.KindPlugin, rigPlugin)
	own := rig.watchEvery(plugin, ctx, "own")
	scope := scopeOf(invocation.KindWindow, "")
	onlyOwn := invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if target.Connection == rigOtherConn {
			return access.ErrDenied
		}
		return nil
	}))
	admitted, err := onlyOwn.Admit(scope.Context(t.Context()), OperationWatch, invocation.Target{})
	require.NoError(t, err)
	limited := rig.watchEvery(scope.Principal(), admitted, "limited")
	rig.hub.ReachChanged(rigOther, rigOtherConn)
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}})
	// A healthy mark must be delivered on the same turn, without waiting for a reach result.
	rig.hub.watches.step(ctx)
	rig.hub.watches.workers.Wait()
	assert.Len(t, rig.log.of(own.Token), 1, "a plugin cannot see another plugin's activity in the timing of its nudges")
	assert.Len(t, rig.log.of(limited.Token), 1, "neither can a window the boundary refused")
}

func TestWatchTimeoutStaysSuspended(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "load")
	key := access.Key{Plugin: rigPlugin, Connection: rigConnection}
	registry := rig.hub.watches
	rig.sources.stall(key, true)
	taken, resume := rig.holdObservation()
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	registry.step(ctx)
	<-taken
	resume()
	rig.clock.Advance(pumpReadTimeout)
	registry.workers.Wait()
	rig.sources.stall(key, false)
	rig.sources.remove(key)
	registry.step(ctx)
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}})
	registry.step(ctx)
	assert.Empty(t, rig.log.of(watched.Token), "a deadline cannot restore the old reach")
	require.Equal(t, 1, rig.clock.armed(), "the pump must retry without waiting for another change")
	rig.advance(WatchInterval)
	require.Len(t, rig.log.of(watched.Token), 1)
	delta := rig.next(window, ctx, watched, watched.Cursor)
	require.NotNil(t, delta.Reset)
	assert.Equal(t, ResetReach, delta.Reset.Cause)
	assert.Zero(t, rig.clock.armed(), "a successful refresh does not poll")
}

func TestWatchDiscardsSupersededReach(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "load")
	registry := rig.hub.watches
	taken, resume := rig.holdObservation()
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "nodes"))
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	registry.step(ctx)
	<-taken
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods", "nodes"))
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	resume()
	registry.workers.Wait()
	rig.step()
	rig.advance(WatchInterval)
	assert.Empty(t, rig.log.of(watched.Token), "even a single worker must discard a stale answer")
}

func TestWatchRestoresLastReadReach(t *testing.T) {
	for _, commit := range []bool{true, false} {
		t.Run(fmt.Sprintf("commit=%t", commit), func(t *testing.T) {
			rig := newWatchRig(t, true)
			window, ctx := rig.window()
			watched := rig.watchConnection(window, ctx, "load")
			other := rig.watchConnection(window, ctx, "load")
			registry := rig.hub.watches
			slow := access.Key{Plugin: rigOther, Connection: rigOtherConn}
			for i := range MaxReachWorkers {
				_, err := rig.hub.Watch(ctx, window, WatchRequest{
					Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: slow.Plugin, Connection: slow.Connection, Types: []string{fmt.Sprintf("type-%d", i)}}}},
					Load:    "slow",
				}, DetailTrimmed)
				require.NoError(t, err)
			}
			rig.sources.stall(slow, true)
			rig.hub.ReachChanged(slow.Plugin, slow.Connection)
			registry.step(ctx)
			rig.clock.waitArmed(MaxReachWorkers)

			// The plan is out of date. A page can read in the gap even without its own nudge, e.g. on a bare broadcast.
			rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env))
			rig.hub.ReachChanged(rigPlugin, rigConnection)
			if commit {
				rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}})
			}
			registry.step(ctx)
			before := len(rig.log.of(watched.Token))
			gap := rig.next(window, ctx, watched, watched.Cursor)
			require.NotNil(t, gap.Reset)
			require.Equal(t, ResetReach, gap.Reset.Cause)
			require.Empty(t, gap.Reset.Connections)

			rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods", "nodes"))
			rig.hub.ReachChanged(rigPlugin, rigConnection)
			rig.clock.Advance(pumpReadTimeout)
			registry.workers.Wait()
			rig.sources.stall(slow, false)
			rig.step()
			assert.Len(t, rig.log.of(watched.Token), before+1, "the entry is unchanged, but the cursor is not")
			if !commit {
				assert.Empty(t, rig.log.of(other.Token), "a watch with the current cursor has nothing to learn")
			}
			back := rig.next(window, ctx, watched, gap.Cursor)
			require.NotNil(t, back.Reset)
			assert.Equal(t, []WatchedConnection{{Plugin: rigPlugin, Connection: rigConnection}}, back.Reset.Connections)
		})
	}
}

func TestWatchAReachThatTheHostIsSlowToAnswerHoldsUpNoNudgeOfAnotherWatch(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	other, otherCtx := rig.window()
	fast := rig.watchConnection(window, ctx, "fast")
	slow, err := rig.hub.Watch(otherCtx, other, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigOther, Connection: rigOtherConn, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "slow", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.NoError(t, err)

	slowKey := access.Key{Plugin: rigOther, Connection: rigOtherConn}
	release := func() {
		rig.sources.stall(slowKey, false)
		rig.clock.Advance(pumpReadTimeout)
	}
	rig.sources.stall(slowKey, true)
	t.Cleanup(release)
	rig.hub.ReachChanged(rigOther, rigOtherConn)
	rig.updatePod("web-0", "2")
	rig.settle()

	rig.turnWithoutWaiting(release)
	assert.Len(t, rig.log.of(fast.Token), 1, "the watch of the connection that did not change is told while the host is still being asked what the other observes")
	assert.Empty(t, rig.log.of(slow.Token))
	rig.hub.watches.mu.Lock()
	assert.Equal(t, 1, rig.hub.watches.reaching, "and the reach of the other is being computed, off the pump")
	rig.hub.watches.mu.Unlock()

	// The host gives up on the answer at the deadline, and the watch stays suspended.
	rig.clock.waitArmed(1)
	rig.clock.Advance(pumpReadTimeout)
	rig.hub.watches.workers.Wait()
	rig.sources.stall(slowKey, false)
	rig.step()
	assert.Empty(t, rig.log.of(slow.Token), "a reach that was not computed is no reach that is none")

	// When the host says that the connection changed again, the reach is computed, and the watch is told.
	rig.sources.set(accesstest.Observing(rigOther, rigOtherConn, rig.other, "nodes", "pods"))
	rig.hub.ReachChanged(rigOther, rigOtherConn)
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(slow.Token), 1)
	require.NoError(t, rig.hub.watches.invariants())
}

func TestWatchAConnectionThatChangesWhileItsReachIsComputedIsComputedOnceMoreAndNotOnceForEachChange(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")
	registry := rig.hub.watches
	key := access.Key{Plugin: rigPlugin, Connection: rigConnection}

	rig.sources.stall(key, true)
	t.Cleanup(func() { rig.sources.stall(key, false) })
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	registry.step(context.Background())
	rig.clock.waitArmed(1)
	for range 50 {
		rig.hub.ReachChanged(rigPlugin, rigConnection)
		registry.step(context.Background())
	}
	registry.mu.Lock()
	assert.Equal(t, 1, registry.reaching, "the entry is computed by one worker, however often the host says that its connection changed")
	assert.Len(t, registry.dirty, 1, "and it waits to be computed once more, once")
	registry.mu.Unlock()

	rig.sources.stall(key, false)
	rig.sources.set(accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods", "nodes", "services"))
	rig.clock.Advance(pumpReadTimeout)
	registry.workers.Wait()
	rig.step()
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(watched.Token), 1, "the watch is told once, of the reach that it ends with")
	registry.mu.Lock()
	assert.Zero(t, registry.reaching)
	assert.Empty(t, registry.dirty)
	registry.mu.Unlock()
	require.NoError(t, registry.invariants())
}

func TestWatchTheStateOfAConnectionIsToldToAWatchOfEveryConnectionFromTheRulesAloneAndNeverWaitsForTheHost(t *testing.T) {
	rig := newWatchRig(t, true)
	every := func(principal invocation.Principal, ctx context.Context) Watch {
		watched, err := rig.hub.Watch(ctx, principal, WatchRequest{Changes: nil, State: &WatchState{PluginID: "", Connection: ""}, Notify: true, Load: "settings", Replaces: "", Cursor: ""}, DetailTrimmed)
		require.NoError(t, err)
		return watched
	}
	window, windowCtx := rig.window()
	ownPlugin, ownPluginCtx := rig.principal(invocation.KindPlugin, rigPlugin)
	windowWatch, pluginWatch := every(window, windowCtx), every(ownPlugin, ownPluginCtx)

	slowKey := access.Key{Plugin: rigOther, Connection: rigOtherConn}
	release := func() {
		rig.sources.stall(slowKey, false)
		rig.clock.Advance(pumpReadTimeout)
	}
	rig.sources.stall(slowKey, true)
	t.Cleanup(release)
	rig.hub.StateChanged(rigOther, rigOtherConn, StateFlags{Recording: true})
	rig.turnWithoutWaiting(release)
	require.Len(t, rig.log.of(windowWatch.Token), 1, "a window is told of the state of a connection whose host does not answer")
	assert.Equal(t, Nudge{Token: windowWatch.Token, Recording: true}, rig.log.of(windowWatch.Token)[0])
	assert.Empty(t, rig.log.of(pluginWatch.Token), "a plugin is not told of the state of another plugin's connection: its rules refuse the connection")

	rig.advance(WatchInterval)
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Record: true})
	rig.advance(WatchInterval)
	assert.Len(t, rig.log.of(windowWatch.Token), 2)
	require.Len(t, rig.log.of(pluginWatch.Token), 1, "and is told of the state of its own")
	assert.Equal(t, Nudge{Token: pluginWatch.Token, Record: true}, rig.log.of(pluginWatch.Token)[0])
}

func TestWatchAWatchThatIsBeingTakenIsCountedBeforeTheRegistryHoldsIt(t *testing.T) {
	rig := newWatchRig(t, true)
	window, ctx := rig.window()
	registry := rig.hub.watches

	// The registry is busy: a call that takes a watch waits for its lock. The input of the host that says that a connection changed returns at once when no watch is counted, so
	// the call must be counted by then, or a change that lands after it compared the reach it computed and before it was counted would be lost for the first watch.
	var release sync.Once
	unlock := func() { release.Do(registry.mu.Unlock) }
	registry.mu.Lock()
	t.Cleanup(unlock)
	taken := make(chan error, 1)
	go func() {
		_, err := rig.hub.Watch(ctx, window, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
			Notify: true, Load: "a", Replaces: "", Cursor: "",
		}, DetailTrimmed)
		taken <- err
	}()
	require.Eventually(t, func() bool { return registry.listening.Load() == 1 }, 30*time.Second, time.Millisecond, "a call that takes a watch counts it before it takes the lock of the registry")
	unlock()
	require.NoError(t, <-taken)
	assert.Equal(t, int64(1), registry.listening.Load())

	// A call that the registry refuses gives the count back.
	rig.hub.Close()
	_, err := rig.hub.Watch(ctx, window, WatchRequest{
		Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}, State: nil,
		Notify: true, Load: "b", Replaces: "", Cursor: "",
	}, DetailTrimmed)
	require.Error(t, err)
	assert.Zero(t, registry.listening.Load(), "a watch that was not taken is not counted")
}

func TestWatchTwoAutomationsOfDifferentGrantsShareNoEntryAndNoCursorAndEachReadsItsOwnConnectionOnly(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	one, oneCtx := rig.automation("grant-0001", rigPlugin, rigConnection)
	two, twoCtx := rig.automation("grant-0002", rigOther, rigOtherConn)
	again, againCtx := rig.automation("grant-0003", rigPlugin, rigConnection)
	every := WatchRequest{Changes: &WatchChanges{Connections: nil, Root: nil}, State: nil, Notify: true, Load: "", Replaces: "", Cursor: ""}
	first, err := rig.hub.Watch(oneCtx, one, every, DetailTrimmed)
	require.NoError(t, err)
	second, err := rig.hub.Watch(twoCtx, two, every, DetailTrimmed)
	require.NoError(t, err)
	third, err := rig.hub.Watch(againCtx, again, every, DetailTrimmed)
	require.NoError(t, err)
	require.Len(t, rig.hub.watches.entries, 2, "the connection of a grant is a fact of the reach: two grants for two connections share no entry, and two for one connection do")

	registry := rig.hub.watches
	registry.mu.Lock()
	reads := func(token string) []graphhistory.Environment {
		var environments []graphhistory.Environment
		for _, population := range registry.tokens[token].entry.reach.Allow() {
			if !slices.Contains(environments, population.Environment) {
				environments = append(environments, population.Environment)
			}
		}
		return environments
	}
	assert.Equal(t, []graphhistory.Environment{rig.env}, reads(first.Token), "an automation reads the connection of its grant")
	assert.Equal(t, []graphhistory.Environment{rig.other}, reads(second.Token), "and no other: the watch that began on the same request reads what its own grant says")
	assert.Equal(t, reads(first.Token), reads(third.Token))
	registry.mu.Unlock()

	_, err = rig.hub.Next(twoCtx, two, second.Token, first.Cursor, 0, DetailTrimmed)
	require.Error(t, err, "a cursor of one grant is refused for another")
	assert.Equal(t, "INVALID_REQUEST", resourcev2Code(err))
	_, err = rig.hub.Next(againCtx, again, third.Token, first.Cursor, 0, DetailTrimmed)
	require.NoError(t, err, "and continues for a grant of the same connection")
}

func TestWatchAWindowThatNeverReadsItsResetDoesNotKeepTheWatchesThatShareItsEntryNudged(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0", "web-1")
	rig.settle()
	changes := rig.rootOf("web-0", false)
	never, neverCtx := rig.window()
	reads, readsCtx := rig.window()
	neverWatch := rig.watchRoot(never, neverCtx, changes)
	readsWatch := rig.watchRoot(reads, readsCtx, changes)
	require.Len(t, rig.hub.watches.entries, 1, "the two windows share an entry")

	rig.hub.Maintained(Maintenance{Kind: MaintenanceExpired, Populations: []graphhistory.Population{rig.pods()}})
	rig.step()
	assert.Len(t, rig.log.of(neverWatch.Token), 1, "both are told that what they read may have changed")
	assert.Len(t, rig.log.of(readsWatch.Token), 1)
	delta := rig.next(reads, readsCtx, readsWatch, readsWatch.Cursor)
	require.NotNil(t, delta.Reset, "one reads it, and the other never does")
	assert.Equal(t, ResetExpired, delta.Reset.Cause)

	// Something is committed in the connection, outside the neighbourhood of the root.
	reads0 := rig.reader.calls("Changes")
	rig.advance(WatchInterval)
	rig.updatePod("web-1", "2")
	rig.settle()
	rig.step()
	assert.Len(t, rig.log.of(neverWatch.Token), 2, "the watch that holds a reset it has not read is told of it again")
	assert.Len(t, rig.log.of(readsWatch.Token), 1, "and the watch that reads is not told: the neighbourhood did not change")
	assert.Equal(t, 1, rig.reader.calls("Changes")-reads0, "the history is read once for the others, and said so")

	// The root itself changes: the watch that reads is told.
	rig.advance(WatchInterval)
	rig.updatePod("web-0", "2")
	rig.settle()
	rig.step()
	assert.Len(t, rig.log.of(readsWatch.Token), 2)
	delta = rig.next(reads, readsCtx, readsWatch, delta.Cursor)
	assert.Equal(t, []string{"modified web-0"}, changedNames(delta))
	require.NoError(t, rig.hub.watches.invariants())
}

// A relist commits its snapshot while the connection observes nothing of it, and then observes again as it did before: the reach is the same before and after, and the commit heard in
// between was held back while the reach was being computed. It is told when the equal reach is applied (replayLocked with changed false marks every mark that was held).
func TestWatchACommitHeardWhileTheReachIsComputedIsToldWhenTheReachComesBackEqual(t *testing.T) {
	rig := newWatchRig(t, true)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "load")
	registry := rig.hub.watches

	taken, resume := rig.holdObservation()
	rig.hub.ReachChanged(rigPlugin, rigConnection)
	registry.step(ctx)
	<-taken
	rig.hub.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Populations: []graphhistory.Population{rig.pods()}})
	registry.step(ctx)
	assert.Empty(t, rig.log.of(watched.Token), "nothing is told while the reach is unknown")
	resume()
	registry.workers.Wait()
	rig.step()
	require.Len(t, rig.log.of(watched.Token), 1, "the commit that was heard meanwhile is told when the same reach is applied")
	delta := rig.next(window, ctx, watched, watched.Cursor)
	assert.Nil(t, delta.Reset, "the reach did not change, so the watcher applies the delta and does not read again")
}

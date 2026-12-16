package graphquery

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A call that waits for a change must hold no place of the pool that bounds the calls that read while it waits, and a window that was read to its last page must be followed from where it
// ended: these are what an agent's tool needs of the hub, and no more.

// countedPool is a pool that counts the reads it runs, and how many run now.
type countedPool struct {
	mu     sync.Mutex
	runs   int
	inside int
	refuse error
}

func (p *countedPool) run(ctx context.Context, read func(context.Context) error) error {
	p.mu.Lock()
	if p.refuse != nil {
		err := p.refuse
		p.mu.Unlock()
		return err
	}
	p.runs++
	p.inside++
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.inside--
		p.mu.Unlock()
	}()
	return read(ctx)
}

func (p *countedPool) counts() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.runs, p.inside
}

func TestNextInRunsEachReadInThePoolAndTheWaitInNone(t *testing.T) {
	rig := newWatchRig(t, false)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")
	pool := &countedPool{}

	done := make(chan Delta, 1)
	go func() {
		delta, err := rig.hub.NextIn(ctx, window, watched.Token, watched.Cursor, MaxWatchWait, DetailTrimmed, pool.run, nil)
		assert.NoError(t, err)
		done <- delta
	}()
	rig.clock.waitArmed(1)
	runs, inside := pool.counts()
	assert.Equal(t, 1, runs, "the read that finds nothing is run in the pool")
	assert.Zero(t, inside, "and the call that waits holds no place of it")

	rig.updatePod("web-0", "2")
	rig.settle()
	delta := <-done
	assert.Equal(t, []string{"modified web-0"}, changedNames(delta))
	runs, inside = pool.counts()
	assert.Equal(t, 2, runs, "the read that follows the wait is run in the pool as well")
	assert.Zero(t, inside)
}

func TestNextInLeavesTheWatchAsItWasWhenThePoolRefusesTheRead(t *testing.T) {
	rig := newWatchRig(t, false)
	rig.listPods("web-0")
	rig.settle()
	window, ctx := rig.window()
	watched := rig.watchConnection(window, ctx, "a")
	busy := errors.New("the pool is full")
	pool := &countedPool{refuse: busy}

	_, err := rig.hub.NextIn(ctx, window, watched.Token, watched.Cursor, MaxWatchWait, DetailTrimmed, pool.run, nil)
	require.ErrorIs(t, err, busy, "a read that the pool refuses is no read")
	rig.hub.watches.mu.Lock()
	waiters := rig.hub.watches.tokens[watched.Token].waiters
	rig.hub.watches.mu.Unlock()
	assert.Zero(t, waiters, "and the call is no waiter of the watch")
	rig.updatePod("web-0", "2")
	rig.settle()
	assert.Equal(t, []string{"modified web-0"}, changedNames(rig.next(window, ctx, watched, watched.Cursor)), "the watch tells what it was going to")
}

// A watch that names a scope of a connection reads in that scope through NextIn, as it does through Next: what changes in another scope of the connection is not told to it, though it is told to a
// watch that names none, and what changes in its own scope is. Each read is made in the pool.
func TestNextInReadsInTheScopeTheWatchNames(t *testing.T) {
	rig := newWatchRig(t, false)
	here, elsewhere := namespaceKey("ns1"), namespaceKey("ns2")
	rig.sources.set(accesstest.Connection{
		Key: access.Key{Plugin: "scoped", Connection: "s1"}, Provider: "scoped",
		Observed: []access.Observed{{Type: "pods", Authority: "authority-of-s1", Environment: rig.env, Scopes: []string{here, elsewhere}}},
	})
	populationOf := func(scope string) graphhistory.Population {
		return graphhistory.Population{Environment: rig.env, Type: "pods", Scope: scope}
	}
	for scope, name := range map[string]string{here: "in-ns1", elsewhere: "in-ns2"} {
		require.NoError(t, rig.ref.BeginSnapshot(populationOf(scope)))
		require.NoError(t, rig.ref.SnapshotPart(populationOf(scope), []graphhistory.Upsert{upsertOf(scope, name, "1", "uid-"+name)}))
		require.NoError(t, rig.ref.EndSnapshot(populationOf(scope), true))
	}
	rig.settle()
	window, ctx := rig.window()
	follow := func(scope resourcev2.QueryScope) Watch {
		watched, err := rig.hub.Watch(ctx, window, WatchRequest{
			Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: "scoped", Connection: "s1", Types: []string{"pods"}, Scope: scope}}, Root: nil}, State: nil,
			Notify: false, Load: "", Replaces: "", Cursor: "",
		}, DetailTrimmed)
		require.NoError(t, err)
		return watched
	}
	narrowed, wide := follow(resourcev2.QueryScope{oneOf("namespace", "ns1")}), follow(nil)
	pool := &countedPool{}
	read := func(watched Watch) []string {
		delta, err := rig.hub.NextIn(ctx, window, watched.Token, watched.Cursor, 0, DetailTrimmed, pool.run, nil)
		require.NoError(t, err)
		return changedNames(delta)
	}
	update := func(scope, name string) {
		rig.ref.Pass()
		require.NoError(t, rig.ref.Update(populationOf(scope), []graphhistory.Upsert{upsertOf(scope, name, "2", "uid-"+name)}, nil))
		rig.settle()
	}

	update(elsewhere, "in-ns2")
	assert.Empty(t, read(narrowed), "a change in another scope of the connection is not told to a watch that names one")
	assert.Equal(t, []string{"modified in-ns2"}, read(wide), "and is told to a watch that names none")
	update(here, "in-ns1")
	assert.Equal(t, []string{"modified in-ns1"}, read(narrowed), "a change in its own scope is told")
	runs, inside := pool.counts()
	assert.Equal(t, 3, runs, "each read ran in the pool")
	assert.Zero(t, inside)
}

// followRig is a hub that lets the session first read the connection of the rig, as the relay does, over a reference that holds a pod.
func followRig(t *testing.T) *watchRig {
	t.Helper()
	rig := newWatchRig(t, false)
	key := access.Key{Plugin: rigPlugin, Connection: rigConnection}
	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("first", key).Also("second", key)))
	rig.listPods("web-0")
	rig.settle()
	return rig
}

// Sixteen follows that wait, two for each of eight sessions, run nothing between commits: the registry takes no turn and no timer is armed but each wait's own, however much time passes before
// the ends of the waits. One commit wakes every one of them, and each tells it.
func TestParkedFollowsRunNothingBetweenCommits(t *testing.T) {
	rig := newWatchRig(t, false)
	key := access.Key{Plugin: rigPlugin, Connection: rigConnection}
	const sessions = 8
	agents := accesstest.NewAgents("s0", key)
	for i := 1; i < sessions; i++ {
		agents.Also("s"+strconv.Itoa(i), key)
	}
	rig.hub.policy = access.New(rig.sources, access.WithAgents(agents))
	rig.listPods("web-0")
	rig.settle()
	changes := rigChanges()

	told := make(chan []string, sessions*access.SessionWaits)
	for i := range sessions {
		for range access.SessionWaits {
			caller, ctx := rig.principal(invocation.KindAgent, "s"+strconv.Itoa(i))
			watched, err := rig.hub.Watch(ctx, caller, WatchRequest{Changes: &changes}, DetailTrimmed)
			require.NoError(t, err)
			go func() {
				delta, readErr := rig.hub.NextIn(ctx, caller, watched.Token, watched.Cursor, MaxWatchWait, DetailTrimmed, nil, nil)
				assert.NoError(t, readErr)
				told <- changedNames(delta)
			}()
		}
	}
	rig.clock.waitArmed(sessions * access.SessionWaits)
	turns := rig.hub.watches.turns.Load()
	for range 29 {
		rig.clock.Advance(time.Second)
	}
	assert.Equal(t, turns, rig.hub.watches.turns.Load(), "nothing ran for the sixteen that wait")
	assert.Equal(t, sessions*access.SessionWaits, rig.clock.armed(), "and no timer but the ends of their waits is armed")

	rig.updatePod("web-0", "2")
	rig.settle()
	for range sessions * access.SessionWaits {
		assert.Equal(t, []string{"modified web-0"}, <-told)
	}
}

func rigChanges() WatchChanges {
	return WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: nil}}, Root: nil}
}

// The first feed has already admitted its nodes when the second feed starts. Neither
// a live session nor another route to the population authorizes the old address.
type duringRunRead struct {
	Reader
	change func()
}

func (r duringRunRead) PopulationActionRuns(ctx context.Context, query graphhistory.PopulationActionRunsQuery) (graphhistory.PopulationActionRunsResult, error) {
	r.change()
	return r.Reader.PopulationActionRuns(ctx, query)
}

func TestAgentChangesRecheckAfterReadingRuns(t *testing.T) {
	for _, revoke := range []string{"stopped", "denied", "new authority"} {
		for _, follow := range []bool{true, false} {
			t.Run(revoke+"/follow="+strconv.FormatBool(follow), func(t *testing.T) {
				rig := followRig(t)
				p, ctx := rig.principal(invocation.KindAgent, "first")
				changes := rigChanges()
				watched, err := rig.hub.Watch(ctx, p, WatchRequest{Changes: &changes}, DetailTrimmed)
				require.NoError(t, err)
				rig.updatePod("web-0", "2")
				rig.settle()
				rig.hub.reader = duringRunRead{Reader: rig.reader, change: func() {
					switch revoke {
					case "stopped":
						rig.sources.remove(fixtureKey())
					case "denied":
						rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("first")))
					case "new authority":
						source := accesstest.Observing(rigPlugin, rigConnection, rig.env, "pods", "nodes")
						for i := range source.Observed {
							source.Observed[i].Authority = "another"
						}
						rig.sources.set(source)
					}
				}}
				if follow {
					delta, readErr := rig.hub.Next(ctx, p, watched.Token, watched.Cursor, 0, DetailTrimmed)
					require.Error(t, readErr)
					require.Equal(t, "FORBIDDEN", codeOf(readErr))
					require.Zero(t, delta)
				} else {
					page, readErr := rig.hub.Changes(agentRead(ctx, t, OperationChanges), p, ChangesRequest{Connections: changes.Connections, Runs: true})
					require.Error(t, readErr)
					require.Equal(t, "FORBIDDEN", codeOf(readErr))
					require.Zero(t, page)
				}
			})
		}
	}
}

// The cursor that FollowAfter seals for the Settled of a window's last page begins a watch that goes on where the window ended: a change that commits after the window, and before the cursor is
// made, is the first thing the watch tells, and nothing of the window is told again. A watch that begins when it is taken would miss it.
func TestFollowAfterBeginsAWatchWhereAWindowEnded(t *testing.T) {
	rig := followRig(t)
	caller, ctx := rig.principal(invocation.KindAgent, "first")
	reads := agentRead(ctx, t, OperationChanges)
	changes := rigChanges()
	window, err := rig.hub.Changes(reads, caller, ChangesRequest{Connections: changes.Connections})
	require.NoError(t, err)
	require.Empty(t, window.Next)
	require.Equal(t, []string{"added web-0"}, nodeNames(window), "the window holds the listing")
	require.NotEmpty(t, window.Settled)

	rig.updatePod("web-0", "2")
	rig.settle()
	cursor, err := rig.hub.FollowAfter(reads, caller, changes, window.Position, window.Settled)
	require.NoError(t, err)

	another, anotherCtx := rig.principal(invocation.KindAgent, "first")
	watched, err := rig.hub.Watch(anotherCtx, another, WatchRequest{Changes: &changes, Cursor: cursor}, DetailTrimmed)
	require.NoError(t, err, "another call of the session takes a watch from it")
	delta, err := rig.hub.Next(anotherCtx, another, watched.Token, cursor, 0, DetailTrimmed)
	require.NoError(t, err)
	assert.Equal(t, []string{"modified web-0"}, changedNames(delta), "the change after the window, and none of the window")

	fresh := rig.watchConnection(another, anotherCtx, "")
	assert.Empty(t, changedNames(rig.next(another, anotherCtx, fresh, fresh.Cursor)), "a watch that begins now does not hold it")
}

func TestFollowAfterKeepsTheReachOfTheWindow(t *testing.T) {
	rig := followRig(t)
	caller, ctx := rig.principal(invocation.KindAgent, "first")
	reads := agentRead(ctx, t, OperationChanges)
	changes := WatchChanges{}
	window, err := rig.hub.Changes(reads, caller, ChangesRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, window.Settled)

	// A second connection becomes readable after the window, before sealing.
	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("first",
		access.Key{Plugin: rigPlugin, Connection: rigConnection}, access.Key{Plugin: rigOther, Connection: rigOtherConn})))
	cursor, err := rig.hub.FollowAfter(reads, caller, changes, window.Position, window.Settled)
	require.NoError(t, err)
	watched, err := rig.hub.Watch(ctx, caller, WatchRequest{Changes: &changes, Cursor: cursor}, DetailTrimmed)
	require.NoError(t, err)
	delta, err := rig.hub.Next(ctx, caller, watched.Token, cursor, 0, DetailTrimmed)
	require.NoError(t, err)
	require.NotNil(t, delta.Reset)
	require.Equal(t, ResetReach, delta.Reset.Cause)
	require.Empty(t, changedNames(delta))
}

func nodeNames(changes Changes) []string {
	return changedNames(Delta{Nodes: changes.Nodes})
}

// The cursor is the session's and the changes': no other session, no watch of other changes and no call that asks for it of what it may not read is given one.
func TestFollowAfterSealsForTheSessionAndTheChangesAndRefusesWhatCannotBeRead(t *testing.T) {
	rig := followRig(t)
	caller, ctx := rig.principal(invocation.KindAgent, "first")
	reads := agentRead(ctx, t, OperationChanges)
	changes := rigChanges()
	window, err := rig.hub.Changes(reads, caller, ChangesRequest{Connections: changes.Connections})
	require.NoError(t, err)
	cursor, err := rig.hub.FollowAfter(reads, caller, changes, window.Position, window.Settled)
	require.NoError(t, err)

	other, otherCtx := rig.principal(invocation.KindAgent, "second")
	_, err = rig.hub.Watch(otherCtx, other, WatchRequest{Changes: &changes, Cursor: cursor}, DetailTrimmed)
	require.EqualError(t, err, refusedCursor().Error(), "another session")
	elsewhere := WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection, Types: []string{"pods"}}}, Root: nil}
	sameSession, sameCtx := rig.principal(invocation.KindAgent, "first")
	_, err = rig.hub.Watch(sameCtx, sameSession, WatchRequest{Changes: &elsewhere, Cursor: cursor}, DetailTrimmed)
	require.EqualError(t, err, refusedCursor().Error(), "other changes")
	win, winCtx := rig.window()
	_, err = rig.hub.Watch(winCtx, win, WatchRequest{Changes: &changes, Cursor: cursor}, DetailTrimmed)
	require.EqualError(t, err, refusedCursor().Error(), "a window")
	plugin, pluginCtx := rig.principal(invocation.KindPlugin, rigPlugin)
	_, err = rig.hub.Watch(pluginCtx, plugin, WatchRequest{Changes: &changes, Cursor: cursor}, DetailTrimmed)
	require.EqualError(t, err, refusedCursor().Error(), "a plugin")

	_, err = rig.hub.FollowAfter(reads, caller, changes, window.Position, "")
	require.Error(t, err, "a window that cannot say where it ended gives no cursor")
	_, err = rig.hub.FollowAfter(ctx, caller, changes, window.Position, window.Settled)
	require.Error(t, err, "and the call is the window's: it is admitted for the read of changes")

	hidden := WatchChanges{Connections: []WatchConnection{{PluginID: rigOther, Connection: rigOtherConn, Types: nil}}, Root: nil}
	before := rig.reader.calls("PopulationChanges")
	_, err = rig.hub.FollowAfter(reads, caller, hidden, window.Position, window.Settled)
	require.Error(t, err, "a connection that the session may not read")
	assert.Equal(t, "FORBIDDEN", codeOf(err))
	assert.Equal(t, before, rig.reader.calls("PopulationChanges"), "costs the history nothing")

	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("second", access.Key{Plugin: rigPlugin, Connection: rigConnection})))
	rig.hub.AgentReachChanged("first")
	ended, endedCtx := rig.principal(invocation.KindAgent, "first")
	_, err = rig.hub.Watch(endedCtx, ended, WatchRequest{Changes: &changes, Cursor: cursor}, DetailTrimmed)
	require.Error(t, err, "a session that ended continues nothing")
}

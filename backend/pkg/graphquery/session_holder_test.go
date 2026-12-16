package graphquery

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The cursors and the watches of an agent are its session's: each call of an agent is a principal of its own, and what one call was given another call of the session continues.

// callAs is a call that a boundary admitted for a scope, and the principal the scope issued. Two scopes that name one session are two calls of it.
func (f *fixture) callAs(scope *invocation.Scope) (context.Context, invocation.Principal) {
	f.t.Helper()
	admitAll := invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil })
	ctx, err := invocation.NewBoundary(admitAll).Admit(scope.Context(context.Background()), OperationFind, invocation.Target{Provider: "kubernetes", Connection: "c1"})
	require.NoError(f.t, err)
	return ctx, scope.Principal()
}

// sessionsFixture is an agent fixture with what every read that pages needs to have a second page, whose policy lets two sessions read the connection of the fixture.
func sessionsFixture(t *testing.T) *fixture {
	t.Helper()
	f := newAgentFixture(t, false)
	f.recordSecondRun()
	f.hub.policy = access.New(f, access.WithAgents(accesstest.NewAgents("session-1", fixtureKey()).Also("session-2", fixtureKey())))
	return f
}

// fixtureKey is the connection of the fixture.
func fixtureKey() access.Key { return access.Key{Plugin: "kubernetes", Connection: "c1"} }

// A cursor that an agent was given in one call is the session's: another call of the session continues the page with it, and no other session, no window, no plugin and no host does,
// whichever way they ask. The session that the relay no longer lets read has no use for it. Every refusal of the cursor is the one answer to a forged one, and costs the history nothing.
func TestTheCursorOfAnAgentIsItsSessionsAndNotTheCallsItWasGivenIn(t *testing.T) {
	for _, read := range pagedReads {
		t.Run(read.name, func(t *testing.T) {
			f := sessionsFixture(t)
			first, err := read.read(f, f.ctx, f.principal, "", false)
			require.NoError(t, err)
			require.NotEmpty(t, first.next, "a page of one has a page after it")
			nextCtx, next := f.callAs(invocation.ForAgent("session-1"))
			require.NotEqual(t, f.principal.Owner(), next.Owner(), "the next call of the session is a principal of its own")
			require.Equal(t, f.principal.Session(), next.Session())

			second, err := read.read(f, nextCtx, next, first.next, false)
			require.NoError(t, err, "the cursor continues the page for another call of the session it was given to")
			assert.NotEqual(t, first.body, second.body, "and the page it asks for is the next one")
			_, err = read.read(f, f.ctx, f.principal, first.next, false)
			require.NoError(t, err, "the call it was given in still continues it")

			anotherCtx, another := f.callAs(invocation.ForAgent("session-2"))
			windowCtx, window := f.callAs(invocation.NewScope(invocation.KindWindow))
			pluginCtx, plugin := f.callAs(invocation.ForPlugin("kubernetes"))
			hostCtx, host := f.callAs(invocation.NewScope(invocation.KindHost))
			refusals := map[string]func() error{
				"another session of the relay": func() error { _, askErr := read.read(f, anotherCtx, another, first.next, false); return askErr },
				"a window":                     func() error { _, askErr := read.read(f, windowCtx, window, first.next, false); return askErr },
				"a plugin":                     func() error { _, askErr := read.read(f, pluginCtx, plugin, first.next, false); return askErr },
				"the host":                     func() error { _, askErr := read.read(f, hostCtx, host, first.next, false); return askErr },
				"another request of the session": func() error {
					_, askErr := read.read(f, nextCtx, next, first.next, true)
					return askErr
				},
			}
			calls, computed := f.reader.callCount(), f.reaches
			words := make(map[string]bool)
			for name, refuse := range refusals {
				refusal := refuse()
				require.Error(t, refusal, name)
				assert.Equal(t, "INVALID_REQUEST", codeOf(refusal), name)
				words[refusal.Error()] = true
			}
			assert.Len(t, words, 1, "whoever asks, and whatever for, the words of the refusal are the same")
			assert.Equal(t, calls, f.reader.callCount(), "a cursor that does not open costs no call of the history of any kind")
			switch read.name {
			case "changes", "changesOfPopulations":
				assert.Greater(t, f.reaches, computed, "agent changes check reach before opening a cursor")
			default:
				assert.Equal(t, computed, f.reaches, "and no computation of what the caller may read")
			}

			f.hub.policy = access.New(f, access.WithAgents(accesstest.NewAgents("session-2", fixtureKey())))
			_, err = read.read(f, nextCtx, next, first.next, false)
			require.Error(t, err, "a session that the relay no longer lets read reads nothing with it")
			assert.Equal(t, "FORBIDDEN", codeOf(err))
		})
	}
}

func TestAgentPageCursorDoesNotSurviveRegrantWithoutWatches(t *testing.T) {
	f := sessionsFixture(t)
	f.ctx = agentRead(f.ctx, t, OperationHistory)
	upkeep := &Upkeep{registry: f.hub.watches}
	request := HistoryRequest{Target: f.pod("web-0"), Limit: 1}
	page, err := f.hub.History(f.ctx, f.principal, request)
	require.NoError(t, err)
	require.NotEmpty(t, page.Next)
	request.Cursor = page.Next
	upkeep.AgentReachChanged("session-2")
	_, err = f.hub.History(f.ctx, f.principal, request)
	require.NoError(t, err, "another session ending does not change this grant")

	f.hub.policy = access.New(f, access.WithAgents(accesstest.NewAgents("session-1")))
	upkeep.AgentReachChanged("")
	f.hub.policy = access.New(f, access.WithAgents(accesstest.NewAgents("session-1", fixtureKey())))
	upkeep.AgentReachChanged("")
	before := f.reader.callCount()
	_, err = f.hub.History(f.ctx, f.principal, request)
	require.EqualError(t, err, refusedCursor().Error())
	require.Equal(t, before, f.reader.callCount())
	request.Cursor = ""
	page, err = f.hub.History(f.ctx, f.principal, request)
	require.NoError(t, err)
	request.Cursor = page.Next
	_, err = f.hub.History(f.ctx, f.principal, request)
	require.NoError(t, err, "new cursors belong to the new grant")
}

func TestAgentRunWindowCursorBelongsToTheSessionAndGrant(t *testing.T) {
	for name, build := range windowForms() {
		t.Run(name, func(t *testing.T) {
			f := sessionsFixture(t)
			request := build(f)
			request.Limit = 1
			page, err := f.hub.Changes(agentRead(f.ctx, t, OperationChanges), f.principal, request)
			require.NoError(t, err)
			require.NotEmpty(t, page.Next)
			request.Cursor = page.Next
			ctx, next := f.callAs(invocation.ForAgent("session-1"))
			ctx = agentRead(ctx, t, OperationChanges)
			_, err = f.hub.Changes(ctx, next, request)
			require.NoError(t, err, "another call in the same session continues the window")

			before := f.reader.callCount()
			otherCtx, other := f.callAs(invocation.ForAgent("session-2"))
			_, err = f.hub.Changes(agentRead(otherCtx, t, OperationChanges), other, request)
			require.EqualError(t, err, refusedCursor().Error())
			upkeep := &Upkeep{registry: f.hub.watches}
			upkeep.AgentReachChanged("")
			_, err = f.hub.Changes(ctx, next, request)
			require.EqualError(t, err, refusedCursor().Error())
			assert.Equal(t, before, f.reader.callCount(), "neither refusal reaches either feed")
		})
	}
}

func TestAgentWatchCursorDoesNotSurviveRegrant(t *testing.T) {
	rig := agentWatchRig(t)
	p, ctx := rig.principal(invocation.KindAgent, "first")
	w := rig.watchConnection(p, ctx, "")
	require.NotEmpty(t, w.Cursor)
	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("first")))
	rig.hub.AgentReachChanged("")
	require.Zero(t, rig.hub.watches.listening.Load())
	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("first", fixtureKey())))
	rig.hub.AgentReachChanged("")
	resume := WatchRequest{Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection}}}, Cursor: w.Cursor}
	_, err := rig.hub.Watch(ctx, p, resume, DetailTrimmed)
	require.EqualError(t, err, refusedCursor().Error())
	require.Zero(t, rig.hub.watches.listening.Load())
}

func TestExpandedWatchCannotReuseAPositionAfterRegrant(t *testing.T) {
	rig := agentWatchRig(t)
	caller, ctx := rig.principal(invocation.KindAgent, "first")
	keep := access.Key{Plugin: rigOther, Connection: rigOtherConn}
	both := accesstest.NewAgents("first", keep, access.Key{Plugin: rigPlugin, Connection: rigConnection})
	rig.hub.policy = access.New(rig.sources, access.WithAgents(both))
	watched, err := rig.hub.Watch(ctx, caller, WatchRequest{Changes: &WatchChanges{}}, DetailTrimmed)
	require.NoError(t, err)
	require.NotEmpty(t, watched.Cursor)

	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("first", keep)))
	rig.hub.AgentReachChanged("")
	rig.updatePod("web-0", "2")
	rig.settle()
	rig.hub.policy = access.New(rig.sources, access.WithAgents(both))
	rig.hub.AgentReachChanged("")
	page, err := rig.hub.Next(ctx, caller, watched.Token, watched.Cursor, 0, DetailTrimmed)
	require.EqualError(t, err, refusedCursor().Error())
	require.Empty(t, page)
}

func TestEndedSessionDropsGlobalStateWaitingForDelivery(t *testing.T) {
	rig := agentWatchRig(t)
	caller, ctx := rig.principal(invocation.KindAgent, "first")
	data := rig.watchConnection(caller, ctx, "")
	state, err := rig.hub.Watch(ctx, caller, WatchRequest{State: &WatchState{}, Notify: true}, DetailTrimmed)
	require.NoError(t, err)
	entered, release := make(chan struct{}), make(chan struct{})
	registry := rig.hub.watches
	registry.nudge = func(owner string, n Nudge) {
		if n.Token == data.Token {
			close(entered)
			<-release
		}
		rig.log.add(owner, n)
	}
	rig.updatePod("web-0", "2")
	rig.settle()
	registry.step(ctx)
	<-entered
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Recording: true})
	registry.step(ctx)
	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("second")))
	close(release)

	require.Empty(t, rig.log.of(state.Token))
	require.Zero(t, registry.listening.Load(), "delivery learned of the session end before the relay's notification")
}

func TestEndedSessionCannotCollectGlobalStateBeforeNotification(t *testing.T) {
	rig := agentWatchRig(t)
	p, ctx := rig.principal(invocation.KindAgent, "first")
	state, err := rig.hub.Watch(ctx, p, WatchRequest{State: &WatchState{}}, DetailTrimmed)
	require.NoError(t, err)
	rig.hub.StateChanged(rigPlugin, rigConnection, StateFlags{Recording: true})
	rig.step()
	// The authority has ended the session but has not called the registry yet.
	rig.hub.policy = access.New(rig.sources, access.WithAgents(accesstest.NewAgents("second", fixtureKey())))
	got, err := rig.hub.Next(ctx, p, state.Token, "", 0, DetailTrimmed)
	require.EqualError(t, err, unknownWatch().Error())
	require.Empty(t, got)
	require.False(t, rig.hub.StateWatched())
}

// A watch that an agent took in one call is the session's: any call of the session reads it and lets go of it, and no other caller does. A caller that does not hold it is told what it is told of a token
// that names no watch, and what it lets go of is not let go of.
func TestAWatchOfAnAgentIsHeldByItsSessionAndReadByEveryCallOfIt(t *testing.T) {
	rig := agentWatchRig(t)
	taker, takerCtx := rig.principal(invocation.KindAgent, "first")
	watched := rig.watchConnection(taker, takerCtx, "")
	rig.updatePod("web-0", "2")
	rig.settle()

	reader, readerCtx := rig.principal(invocation.KindAgent, "first")
	require.NotEqual(t, taker.Owner(), reader.Owner(), "the next call of the session is a principal of its own")
	delta, err := rig.hub.Next(readerCtx, reader, watched.Token, watched.Cursor, 0, DetailFull)
	require.NoError(t, err, "another call of the session reads the watch")
	assert.Equal(t, []string{"modified web-0"}, changedNames(delta))

	_, unknown := rig.hub.Next(readerCtx, reader, "a token that names no watch", "", 0, DetailFull)
	require.Error(t, unknown)
	strangers := map[string]func() (invocation.Principal, context.Context){
		"another session": func() (invocation.Principal, context.Context) { return rig.principal(invocation.KindAgent, "second") },
		"a window":        rig.window,
		"a plugin":        func() (invocation.Principal, context.Context) { return rig.principal(invocation.KindPlugin, rigPlugin) },
		"the host":        func() (invocation.Principal, context.Context) { return rig.principal(invocation.KindHost, "") },
	}
	for name, who := range strangers {
		stranger, strangerCtx := who()
		_, readErr := rig.hub.Next(strangerCtx, stranger, watched.Token, watched.Cursor, 0, DetailFull)
		require.EqualError(t, readErr, unknown.Error(), name)
		require.NoError(t, rig.hub.Unwatch(strangerCtx, stranger, watched.Token), name)
	}
	_, err = rig.hub.Next(readerCtx, reader, watched.Token, delta.Cursor, 0, DetailFull)
	require.NoError(t, err, "what no other caller could let go of is still held")

	require.NoError(t, rig.hub.Unwatch(readerCtx, reader, watched.Token))
	_, err = rig.hub.Next(takerCtx, taker, watched.Token, delta.Cursor, 0, DetailFull)
	require.EqualError(t, err, unknown.Error(), "a call of the session let go of the watch that another call took")
	assert.Empty(t, rig.hub.watches.agents, "a session that holds nothing has no record")
	require.NoError(t, rig.hub.watches.invariants())
}

// The cursor that a delta gives is the session's too: another call of the session takes a watch that continues from it, and no other session, no window and no plugin does, in the one answer to a
// cursor that this hub did not give for them.
func TestTheCursorOfAWatchOfAnAgentContinuesInAnotherCallOfItsSessionAndInNoOther(t *testing.T) {
	rig := agentWatchRig(t)
	taker, takerCtx := rig.principal(invocation.KindAgent, "first")
	watched := rig.watchConnection(taker, takerCtx, "")
	rig.updatePod("web-0", "2")
	rig.settle()
	delta := rig.next(taker, takerCtx, watched, watched.Cursor)
	require.NotEmpty(t, delta.Cursor)
	resume := WatchRequest{Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection}}}, Cursor: delta.Cursor}

	next, nextCtx := rig.principal(invocation.KindAgent, "first")
	resumed, err := rig.hub.Watch(nextCtx, next, resume, DetailTrimmed)
	require.NoError(t, err, "another call of the session continues from the cursor")
	assert.NotEmpty(t, resumed.Token)

	words := make(map[string]bool)
	for name, who := range map[string]func() (invocation.Principal, context.Context){
		"another session": func() (invocation.Principal, context.Context) { return rig.principal(invocation.KindAgent, "second") },
		"a window":        rig.window,
		"a plugin":        func() (invocation.Principal, context.Context) { return rig.principal(invocation.KindPlugin, rigPlugin) },
	} {
		stranger, strangerCtx := who()
		_, watchErr := rig.hub.Watch(strangerCtx, stranger, resume, DetailTrimmed)
		require.Error(t, watchErr, name)
		assert.Equal(t, "INVALID_REQUEST", codeOf(watchErr), name)
		words[watchErr.Error()] = true
	}
	assert.Len(t, words, 1, "whoever asks, the words are those of a cursor that this call was not given")
	require.NoError(t, rig.hub.watches.invariants())
}

// The places of a session are counted together whichever call asked: the watches it holds, and the reservations of the watches that are being taken, which no call of the session may exceed.
func TestTheWatchesOfASessionAreCountedTogetherWhicheverCallTookThem(t *testing.T) {
	rig := agentWatchRig(t)
	for range MaxWatchesGuest {
		p, ctx := rig.principal(invocation.KindAgent, "first")
		rig.watchConnection(p, ctx, "")
	}
	over, overCtx := rig.principal(invocation.KindAgent, "first")
	_, err := rig.hub.Watch(overCtx, over, WatchRequest{Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection}}}}, DetailTrimmed)
	require.Error(t, err, "the session holds as many watches as it may, taken by as many calls")
	assert.Equal(t, "RESOURCE_LIMIT", codeOf(err))
	assert.Len(t, rig.hub.watches.owners, 1, "they are one owner's")

	free, freeCtx := rig.principal(invocation.KindAgent, "second")
	rig.watchConnection(free, freeCtx, "")
	require.NoError(t, rig.hub.watches.invariants())
}

// A follow that waits for a change ends with its session: the end of the session, whichever way the hub is told of it, lets go of the watch the call waits for, which wakes the call, and the call
// returns the words of a watch that is gone, with its timer stopped and nothing of the session left in the registry. The call that waits is not the call that took the watch.
func TestTheWaitOfAFollowEndsWithItsSession(t *testing.T) {
	for name, end := range map[string]func(*rigHub){
		"the relay says the session ended": func(hub *rigHub) { hub.AgentReachChanged("first") },
		"the family retires the session":   func(hub *rigHub) { hub.RetireOwner("first") },
		"both, one after the other":        func(hub *rigHub) { hub.RetireOwner("first"); hub.AgentReachChanged("first") },
	} {
		t.Run(name, func(t *testing.T) {
			rig := agentWatchRig(t)
			taker, takerCtx := rig.principal(invocation.KindAgent, "first")
			watched := rig.watchConnection(taker, takerCtx, "")
			waiter, waiterCtx := rig.principal(invocation.KindAgent, "first")
			result := make(chan error, 1)
			go func() {
				_, err := rig.hub.Next(waiterCtx, waiter, watched.Token, watched.Cursor, MaxWatchWait, DetailTrimmed)
				result <- err
			}()
			rig.clock.waitArmed(1)

			end(rig.hub)

			require.EqualError(t, <-result, unknownWatch().Error())
			assert.Zero(t, rig.clock.armed(), "the timer of the wait was stopped")
			assert.Empty(t, rig.hub.watches.agents, "and the registry keeps nothing of the session")
			require.NoError(t, rig.hub.watches.invariants())
		})
	}
}

// Retiring a session lets go of every watch of it, whichever call took them, and keeps it from taking another. A session that is not retired keeps its own.
func TestRetiringASessionLetsGoOfEveryWatchOfItAndRefusesAnother(t *testing.T) {
	rig := agentWatchRig(t)
	var held []Watch
	for range 3 {
		p, ctx := rig.principal(invocation.KindAgent, "first")
		held = append(held, rig.watchConnection(p, ctx, ""))
	}
	other, otherCtx := rig.principal(invocation.KindAgent, "second")
	kept := rig.watchConnection(other, otherCtx, "")

	rig.hub.RetireOwner("first")
	rig.hub.AgentReachChanged("first")
	require.Empty(t, rig.log.all(), "retirement before the relay's notification must also be silent")

	reader, readerCtx := rig.principal(invocation.KindAgent, "first")
	for _, w := range held {
		_, err := rig.hub.Next(readerCtx, reader, w.Token, w.Cursor, 0, DetailFull)
		require.EqualError(t, err, unknownWatch().Error())
	}
	_, err := rig.hub.Watch(readerCtx, reader, WatchRequest{Changes: &WatchChanges{Connections: []WatchConnection{{PluginID: rigPlugin, Connection: rigConnection}}}}, DetailTrimmed)
	require.Error(t, err, "a session that was retired takes no other watch")
	assert.Equal(t, "NOT_FOUND", codeOf(err))
	assert.Contains(t, err.Error(), "retired")
	_, err = rig.hub.Next(otherCtx, other, kept.Token, kept.Cursor, 0, DetailFull)
	require.NoError(t, err, "and another session keeps its own")
	assert.Len(t, rig.hub.watches.agents, 1, "the registry keeps nothing of the session that was retired")
	require.NoError(t, rig.hub.watches.invariants())
}

package graphtools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The changes tool reads a window of changes, and follows what changes after it in calls that are turns apart. These tests hold it to the hub's own words: a cursor belongs to a session and a
// request, a call that waits holds no place of the pool, and what a session may not read is in no answer, a follow's included.

// called is the reply of a call that ran on a goroutine of its own.
type called struct {
	reply toolcatalog.HostResult
	err   error
}

// callAsync starts a call that waits, and answers the channel of its reply. The call runs as the agent of ctx.
func (w *world) callAsync(ctx context.Context, verb string, arguments any) <-chan called {
	w.t.Helper()
	encoded, err := json.Marshal(arguments)
	require.NoError(w.t, err)
	handler := w.tool(verb).Handler
	finished := make(chan called, 1)
	go func() {
		reply, callErr := handler(ctx, encoded)
		finished <- called{reply: reply, err: callErr}
	}()
	return finished
}

// with is the arguments of a call with others added.
func with(base, more map[string]any) map[string]any {
	merged := maps.Clone(base)
	maps.Copy(merged, more)
	return merged
}

// changedOf lists what the nodes of an answer say changed, in order, as the kind and the name of each.
func changedOf(t *testing.T, read map[string]any) []string {
	t.Helper()
	names := []string{}
	for _, n := range asList(t, read["nodes"]) {
		change := asObject(t, n)
		names = append(names, fmt.Sprintf("%s %s", change["kind"], asObject(t, change["resource"])["name"]))
	}
	return names
}

// commit changes the revision of a pod and waits until the history has told the hub.
func (w *world) commit(name, revision string) {
	w.t.Helper()
	w.update(name, revision)
	require.True(w.t, w.ref.Drain(time.Minute), "the history told the hub of the commit")
}

// update changes the revision of a pod, which the history announces to the hub on a goroutine of its own.
func (w *world) update(name, revision string) {
	w.t.Helper()
	scope := defaultScope()
	set := graphhistory.Ref{Environment: w.env, Type: "replicasets", Scope: scope, Name: "rs-1"}
	node := graphhistory.Ref{Environment: w.env, Type: "nodes", Scope: "", Name: "node-1"}
	owns, runsOn := edgeOf(set, "owns", graphhistory.SenseInverse), edgeOf(node, "runs_on", graphhistory.SenseForward)
	w.ref.Advance(time.Second)
	require.NoError(w.t, w.ref.Update(population(w.env, "pods"), []graphhistory.Upsert{upsertOf(scope, name, revision, "uid-"+name, owns, runsOn)}, nil))
}

// window reads a window of the arguments to its last page, and answers the last page.
func (w *world) window(arguments map[string]any) map[string]any {
	w.t.Helper()
	args := maps.Clone(arguments)
	for {
		page := answer(w.t, w.call("changes", args))
		if page["cursor"] == nil {
			return page
		}
		args["cursor"] = page["cursor"]
	}
}

// followOf is the follow cursor of an answer.
func followOf(t *testing.T, read map[string]any) string {
	t.Helper()
	follow, _ := read["follow"].(string)
	require.NotEmpty(t, follow, "the answer has a follow cursor")
	return follow
}

func connectionScope() map[string]any { return map[string]any{"connections": connectionsArg(readable)} }

// A policy refusal, a boundary refusal, and a missing source are indistinguishable
// anywhere in the list. Only the randomized cursor bytes vary between calls.
func TestChangesAdmitEachConnectionIndependently(t *testing.T) {
	w := newWorld(t, false)
	for _, first := range []bool{true, false} {
		var window, delta string
		for _, id := range []string{hidden, absent, "not-allowed"} {
			ids := []string{readable, id}
			if first {
				ids[0], ids[1] = ids[1], ids[0]
			}
			args := map[string]any{"connections": connectionsArg(ids...)}
			reply := w.call("changes", args)
			page := answer(t, reply)
			require.NotEmpty(t, changedOf(t, page))
			require.NotContains(t, quoted(reply), "db-0")
			require.Contains(t, asObject(t, page["coverage"])["note"], "connections")
			follow := followOf(t, page)
			got := w.call("changes", with(args, map[string]any{"follow": follow, "wait_seconds": 0}))
			next := answer(t, got)
			require.NotEmpty(t, followOf(t, next))
			require.Contains(t, asObject(t, next["coverage"])["note"], "connections")
			if window == "" {
				window, delta = masked(quoted(reply)), masked(quoted(got))
			}
			require.Equal(t, window, masked(quoted(reply)))
			require.Equal(t, delta, masked(quoted(got)))
		}
	}
}

func TestChangesRefuseUnreadableScopesBeforeOpeningCursors(t *testing.T) {
	w := newWorld(t, false)
	refusal := w.call("changes", map[string]any{"connections": connectionsArg(hidden)})
	require.Equal(t, "FORBIDDEN", refusal.ErrorCode)
	for _, id := range []string{hidden, absent, "not-allowed"} {
		pod := podArg("web-0")
		pod.ConnectionID = id
		for _, args := range []map[string]any{
			{"connections": connectionsArg(id)},
			{"connections": connectionsArg(id, absent)},
			{"target": pod},
		} {
			for _, key := range []string{"cursor", "follow"} {
				require.Equal(t, refusal, w.call("changes", with(args, map[string]any{key: "forged"})))
			}
		}
	}
	require.Zero(t, w.reader.reached())
}

// A window that ends now gives, on its last page and nowhere else, the cursor of a watch that begins where the window ends: a change that commits after the window is the first thing the follow
// tells, and nothing the window held is told again.
func TestAWindowEndsInAFollowThatMissesNothingAndRepeatsNothing(t *testing.T) {
	w := newWorld(t, false)
	args := with(connectionScope(), map[string]any{"limit": 2})
	var last map[string]any
	pages := 0
	for {
		last = answer(t, w.call("changes", args))
		pages++
		if last["cursor"] == nil {
			break
		}
		require.NotContains(t, last, "follow", "only the last page gives a follow cursor")
		args["cursor"] = last["cursor"]
	}
	require.Greater(t, pages, 1, "the window has more than one page of two")
	follow := followOf(t, last)

	w.commit("web-1", "2")
	delta := answer(t, w.call("changes", with(connectionScope(), map[string]any{"follow": follow})))
	require.Equal(t, []string{"modified web-1"}, changedOf(t, delta), "the change after the window, and none of the window")
	require.NotContains(t, delta, "more")
	again := answer(t, w.call("changes", with(connectionScope(), map[string]any{"follow": followOf(t, delta), "wait_seconds": 0})))
	require.Empty(t, changedOf(t, again), "a follow that goes on from the last one is told nothing twice")
}

// A reader that comes back with the cursor of its last answer misses nothing and repeats nothing, over three commits and however many turns.
func TestAReaderThatComesBackWithItsLastCursorMissesNothing(t *testing.T) {
	w := newWorld(t, false)
	follow := followOf(t, w.window(connectionScope()))
	read := func() []string {
		delta := answer(t, w.call("changes", with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 0})))
		follow = followOf(t, delta)
		return changedOf(t, delta)
	}
	w.commit("web-1", "2")
	require.Equal(t, []string{"modified web-1"}, read())
	w.commit("web-0", "9")
	w.commit("web-1", "3")
	require.Equal(t, []string{"modified web-0", "modified web-1"}, read())
	require.Empty(t, read())
}

// A window that is asked to end at a time of its own gives no follow: it would skip what came after that time.
func TestAWindowThatEndsAtATimeOfItsOwnGivesNoFollow(t *testing.T) {
	w := newWorld(t, false)
	read := answer(t, w.call("changes", with(connectionScope(), map[string]any{"to": rfc3339(graphquery.Instant(w.began))})))
	require.NotContains(t, read, "follow")
	require.NotContains(t, read, "cursor")
}

// Exercise the real feeds and pump. Drain the bubble after each input, before
// moving the clock, so a premature return cannot race the assertion.
func TestFollowOnlyReturnsForProjectedChanges(t *testing.T) {
	for _, input := range []string{"hidden run", "withheld resource", "key", "overflow"} {
		t.Run(input, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, false)
				w.pool.limit = access.CallLimit(invocation.KindAgent)
				follow := followOf(t, w.window(connectionScope()))
				args := with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 30})
				run := func(hiddenInput bool) (toolcatalog.HostResult, time.Duration) {
					start := w.clock.Now()
					finished := w.callAsync(agent(), "changes", args)
					synctest.Wait()
					w.clock.Advance(7 * time.Second)
					free := w.fillPool(t, input)
					if hiddenInput {
						w.hiddenChange(input)
					}
					synctest.Wait()
					close(free)
					synctest.Wait()
					w.clock.Advance(23*time.Second - time.Microsecond)
					synctest.Wait()
					select {
					case got := <-finished:
						t.Fatalf("returned before the deadline: %v", got)
					default:
					}
					w.clock.Advance(time.Microsecond)
					synctest.Wait()
					select {
					case got := <-finished:
						require.NoError(t, got.err)
						require.Empty(t, changedOf(t, answer(t, got.reply)))
						return got.reply, w.clock.Now().Sub(start)
					default:
						t.Fatal("the original deadline was extended")
						return toolcatalog.HostResult{}, 0
					}
				}
				without, quiet := run(false)
				withHidden, elapsed := run(true)
				require.Equal(t, 30*time.Second, quiet)
				require.Equal(t, quiet, elapsed)
				require.Equal(t, without, withHidden)
			})
		})
	}
}

func (w *world) fillPool(t *testing.T, input string) chan struct{} {
	t.Helper()
	free := make(chan struct{})
	if input != "hidden run" {
		return free
	}
	for range w.pool.limit {
		go func() {
			_ = w.pool.Run(t.Context(), func(context.Context) error {
				<-free
				return nil
			})
		}()
	}
	synctest.Wait()
	require.Equal(t, w.pool.limit, w.pool.held())
	return free
}

func (w *world) hiddenChange(input string) {
	w.t.Helper()
	w.ref.Advance(time.Second)
	switch input {
	case "hidden run":
		digest := strings.Repeat("c", 64)
		require.NoError(w.t, w.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
			Environment: w.env, RunID: "hidden", PluginID: "kubernetes", ActionID: "rotate", DescriptorDigest: digest, ParamsHash: digest,
			ActorKind: "agent", SessionLabel: "a1b2c3d4", Outcome: "succeeded", Started: w.ref.Clock(), Finished: w.ref.Clock(),
			Links: []graphhistory.ActionLink{
				{Node: graphhistory.Ref{Environment: w.env, Type: "secrets", Scope: defaultScope(), Name: "token"}, Incarnation: "secret", Role: graphhistory.ActionRoleTarget},
				{Node: podRef(w.env, "web-1"), Incarnation: "uid-web-1", Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted},
			},
		}))
	case "withheld resource", "key":
		set := graphhistory.Ref{Environment: w.env, Type: "replicasets", Scope: defaultScope(), Name: "rs-1"}
		owns := edgeOf(set, "owns", graphhistory.SenseInverse)
		pod := upsertOf(defaultScope(), credentialName, "2", "uid-key", owns)
		if input == "key" {
			node := graphhistory.Ref{Environment: w.env, Type: "nodes", Name: "node-1"}
			pod = upsertOf(defaultScope(), "web-1", "1", "uid-web-1", owns, edgeOf(node, "runs_on", graphhistory.SenseForward))
			pod.Keys = []graphhistory.Key{{Kind: "acme.serial", Value: "internal"}}
		}
		require.NoError(w.t, w.ref.Update(population(w.env, "pods"), []graphhistory.Upsert{pod}, nil))
	case "overflow":
		listing(w.t, w.ref, population(w.env, "secrets"), upsertOf(defaultScope(), "token", "1", "uid-token"))
		w.upkeep.Committed(graphhistory.Event{Kind: graphhistory.EventCommitted, Overflow: []graphhistory.Environment{w.env}, At: w.ref.Clock()})
	}
	require.True(w.t, w.ref.Drain(time.Minute))
}

func TestFollowVisibleChangeAfterTentativeWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, false)
		follow := followOf(t, w.window(connectionScope()))
		finished := w.callAsync(agent(), "changes", with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 30}))
		synctest.Wait()
		w.hiddenChange("withheld resource")
		synctest.Wait()
		w.commit("web-1", "2")
		synctest.Wait()
		select {
		case got := <-finished:
			require.NoError(t, got.err)
			page := answer(t, got.reply)
			require.Equal(t, []string{"modified web-1"}, changedOf(t, page))
			require.NotContains(t, asObject(t, page["coverage"]), "note")
		default:
			t.Fatal("an invisible change delayed the visible commit")
		}
	})
}

func TestFollowHiddenOverflowDoesNotChangeAnOlderVisibleDelta(t *testing.T) {
	w := newWorld(t, false)
	follow := followOf(t, w.window(connectionScope()))
	args := with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 0})
	answer(t, w.call("changes", args))
	w.commit("web-1", "2")
	visible := w.call("changes", args)
	require.Equal(t, []string{"modified web-1"}, changedOf(t, answer(t, visible)))
	w.hiddenChange("overflow")
	replayed := w.call("changes", args)
	require.Equal(t, masked(quoted(visible)), masked(quoted(replayed)))
}

func TestFollowOverflowWithVisibleDataResets(t *testing.T) {
	w := newWorld(t, false)
	follow := followOf(t, w.window(connectionScope()))
	args := with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 0})
	answer(t, w.call("changes", args))
	w.ref.SetEventHandler(func(event graphhistory.Event) {
		event.Populations, event.Overflow = nil, []graphhistory.Environment{w.env}
		w.upkeep.Committed(event)
	})
	w.commit("web-1", "2")
	page := answer(t, w.call("changes", args))
	require.Equal(t, "overflow", asObject(t, page["reset"])["cause"])
	require.Empty(t, changedOf(t, page))
}

// A follow that finds nothing waits, and is told by the commit that lands. It holds no place of the pool while it waits: a read of the pool's own goes through, which is the whole of the pool
// when the pool has one place.
func TestAFollowWaitsForAChangeAndHoldsNoPlaceWhileItDoes(t *testing.T) {
	w := newWorld(t, false)
	follow := followOf(t, w.window(connectionScope()))
	w.pool.limit = 1
	finished := w.callAsync(agent(), "changes", with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 30}))
	w.clock.waitArmed(1)
	require.Zero(t, w.pool.held(), "a call that waits takes no place of the pool")
	require.False(t, w.call("history", map[string]any{"target": podArg("web-0")}).IsError, "and another read of the session takes the one place there is")

	w.commit("web-1", "2")
	got := <-finished
	require.NoError(t, got.err)
	require.Equal(t, []string{"modified web-1"}, changedOf(t, answer(t, got.reply)), "the call that waited is told of the commit that woke it")
	require.Zero(t, w.pool.held())
}

func TestFollowDefaultsToTwentySeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, false)
		follow := followOf(t, w.window(connectionScope()))
		args := with(connectionScope(), map[string]any{"follow": follow})
		immediate := w.call("changes", with(args, map[string]any{"wait_seconds": 0}))
		require.False(t, immediate.IsError)
		waiting := w.callAsync(agent(), "changes", args)
		synctest.Wait()
		w.clock.Advance(20*time.Second - time.Microsecond)
		synctest.Wait()
		select {
		case <-waiting:
			t.Fatal("a follow with no wait_seconds polled")
		default:
		}
		w.clock.Advance(time.Microsecond)
		synctest.Wait()
		select {
		case got := <-waiting:
			require.NoError(t, got.err)
			require.Equal(t, immediate, got.reply)
		default:
			t.Fatal("the default wait exceeded 20 seconds")
		}
	})
}

type slowRegistration struct {
	Reads
	release chan struct{}
}

func (s slowRegistration) Run(ctx context.Context, run func(context.Context) error) error {
	select {
	case <-s.release:
		return s.Reads.Run(ctx, run)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestFollowBoundsAndCancelsQueuedRegistrations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, false)
		follow := followOf(t, w.window(connectionScope()))
		args := with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 0})
		release := make(chan struct{})
		w.family.reads = slowRegistration{Reads: w.pool, release: release}
		first := w.callAsync(agent(), "changes", args)
		synctest.Wait()
		ctx, cancel := context.WithCancel(agent())
		second := w.callAsync(ctx, "changes", args)
		synctest.Wait()
		third := w.callAsync(agent(), "changes", args)
		synctest.Wait()
		select {
		case got := <-third:
			require.NoError(t, got.err)
			require.Equal(t, "RESOURCE_LIMIT", got.reply.ErrorCode)
		default:
			t.Fatal("a third registration queued behind the stalled watch")
		}
		cancel()
		synctest.Wait()
		select {
		case got := <-second:
			require.ErrorIs(t, got.err, context.Canceled)
		default:
			t.Fatal("a canceled registration remained queued")
		}
		next := w.callAsync(agent(), "changes", args)
		close(release)
		for _, reply := range []<-chan called{first, next} {
			got := <-reply
			require.NoError(t, got.err)
			require.Empty(t, changedOf(t, answer(t, got.reply)))
		}
	})
}

// A follow that finds nothing for as long as it may wait returns empty, with the cursor to go on from, when the wait ends.
func TestAFollowReturnsEmptyWhenItsWaitEnds(t *testing.T) {
	w := newWorld(t, false)
	follow := followOf(t, w.window(connectionScope()))
	finished := w.callAsync(agent(), "changes", with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 30}))
	w.clock.waitArmed(1)
	w.clock.Advance(30 * time.Second)
	got := <-finished
	require.NoError(t, got.err)
	read := answer(t, got.reply)
	require.Empty(t, changedOf(t, read))
	require.NotEmpty(t, followOf(t, read))
}

// At most two follows of a session wait at once: the third is refused, in the words of a pool that is full, and the two go on waiting.
func TestAThirdWaitingFollowOfASessionIsRefusedAsBusy(t *testing.T) {
	w := newWorld(t, false)
	follow := followOf(t, w.window(connectionScope()))
	arguments := with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 30})
	waiting := []<-chan called{w.callAsync(agent(), "changes", arguments), w.callAsync(agent(), "changes", arguments)}
	w.clock.waitArmed(access.SessionWaits)
	reply := w.call("changes", arguments)
	require.True(t, reply.IsError)
	require.Equal(t, "RESOURCE_LIMIT", reply.ErrorCode)
	require.NotContains(t, quoted(reply), follow)

	w.commit("web-1", "2")
	for _, finished := range waiting {
		got := <-finished
		require.NoError(t, got.err)
		require.Equal(t, []string{"modified web-1"}, changedOf(t, answer(t, got.reply)))
	}
}

// The end of a session wakes the calls of it that wait, which end with no answer, leaves no timer armed and no name behind, and keeps the session from taking another watch.
func TestTheEndOfASessionEndsItsWaits(t *testing.T) {
	w := newWorld(t, false)
	follow := followOf(t, w.window(connectionScope()))
	arguments := with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 30})
	finished := w.callAsync(agent(), "changes", arguments)
	w.clock.waitArmed(1)
	w.family.SessionEnded(session)
	got := <-finished
	require.NoError(t, got.err)
	require.True(t, got.reply.IsError, "the session is gone, and so is the wait")
	w.family.follows.mu.Lock()
	require.Empty(t, w.family.follows.sessions, "the family keeps no name for the session")
	w.family.follows.mu.Unlock()
	w.clock.mu.Lock()
	require.Empty(t, w.clock.timers, "no timer is left armed")
	w.clock.mu.Unlock()
	require.True(t, w.call("changes", arguments).IsError, "a call of the session that was still on its way takes no watch")
	w.family.follows.mu.Lock()
	require.Empty(t, w.family.follows.sessions)
	w.family.follows.mu.Unlock()
}

// switchable is the relay's say of what the session of an agent may read, which a test changes while the session follows.
type switchable struct {
	mu      sync.Mutex
	allowed map[access.Key]bool
}

func (s *switchable) allow(keys ...access.Key) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.allowed = make(map[access.Key]bool, len(keys))
	for _, key := range keys {
		s.allowed[key] = true
	}
}

func (s *switchable) SessionCurrent(who string) bool { return who == session }

func (s *switchable) Reads(who, plugin, connection string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return who == session && s.allowed[access.Key{Plugin: plugin, Connection: connection}]
}

// A connection that the person switches off for the session is gone from the next delta, which says that what it follows changed and names the connections that it reads now: the follow reads in
// the reach of the moment, and what commits in the connection after that is not told.
func TestAConnectionSwitchedOffForTheSessionIsGoneFromTheNextDelta(t *testing.T) {
	relay := &switchable{}
	one, two := access.Key{Plugin: "kubernetes", Connection: readable}, access.Key{Plugin: "kubernetes", Connection: hidden}
	relay.allow(one, two)
	w := newWorldWith(t, false, func(context.Context, string, access.Location) error { return nil }, relay)
	everything := map[string]any{}
	first := w.window(everything)
	require.Contains(t, quoted(w.call("changes", everything)), "db-0", "the session reads both connections")
	follow := followOf(t, first)
	// The first follow takes the watch that the next ones read.
	delta := answer(t, w.call("changes", map[string]any{"follow": follow, "wait_seconds": 0}))
	require.Empty(t, changedOf(t, delta))
	follow = followOf(t, delta)

	relay.allow(one)
	w.upkeep.AgentReachChanged("")
	delta = answer(t, w.call("changes", map[string]any{"follow": follow}))
	reset := asObject(t, delta["reset"])
	require.Equal(t, "reach", reset["cause"])
	require.Equal(t, []any{map[string]any{"plugin": "kubernetes", "connection_id": readable}}, asList(t, reset["connections"]))
	require.Contains(t, reset["note"], "Read it again")
	require.Empty(t, changedOf(t, delta), "an answer that says to read again holds no change")

	w.ref.Advance(time.Second)
	require.NoError(t, w.ref.Update(population(w.other, "pods"), []graphhistory.Upsert{upsertOf(defaultScope(), "db-0", "2", "uid-db-0")}, nil))
	w.commit("web-1", "2")
	later := answer(t, w.call("changes", map[string]any{"follow": followOf(t, delta)}))
	require.Equal(t, []string{"modified web-1"}, changedOf(t, later), "what commits in the connection it may not read is not told")
	require.NotContains(t, quoted(w.call("changes", map[string]any{"follow": followOf(t, later), "wait_seconds": 0})), "db-0")
}

// A cursor of a follow is the session's and the request's: another session, and the same session asking for something else, are refused with the one answer that a cursor that was never given gets.
func TestAFollowCursorIsOfOneSessionAndOneRequest(t *testing.T) {
	both := accesstest.NewAgents(session, access.Key{Plugin: "kubernetes", Connection: readable}).Also("session-2", access.Key{Plugin: "kubernetes", Connection: readable})
	w := newWorldWith(t, false, func(context.Context, string, access.Location) error { return nil }, both)
	follow := followOf(t, w.window(connectionScope()))
	forged := w.call("changes", with(connectionScope(), map[string]any{"follow": "ZZTOP-not-a-cursor"}))
	require.True(t, forged.IsError)
	require.Equal(t, "INVALID_REQUEST", forged.ErrorCode)

	other := invocation.ForAgent("session-2").Context(context.Background())
	elsewhere := w.callAs(other, "changes", with(connectionScope(), map[string]any{"follow": follow}))
	require.Equal(t, quoted(forged), quoted(elsewhere), "another session is told what a forged cursor is told")
	another := w.call("changes", map[string]any{"target": podArg("web-0"), "follow": follow})
	require.Equal(t, quoted(forged), quoted(another), "so is a follow of another request")
	require.False(t, w.call("changes", with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 0})).IsError, "and the session that was given it follows it")
}

// A follow of connections tells the runs of actions that touched them, in the shape of every other run: what ran and how it ended, with the resources it touched, and not who ran it or with what.
func TestARunInADeltaIsTrimmed(t *testing.T) {
	w := newWorld(t, false)
	follow := followOf(t, w.window(connectionScope()))
	w.ref.Advance(time.Second)
	digest := strings.Repeat("b", 64)
	require.NoError(t, w.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
		Environment: w.env, RunID: "run-2", PluginID: "kubernetes", ActionID: "restart", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "agent", SessionLabel: "e5f6a7b8",
		Outcome: "succeeded", Started: w.ref.Clock(), Finished: w.ref.Clock(),
		Links: []graphhistory.ActionLink{{Node: podRef(w.env, "web-0"), Incarnation: "uid-web-0", Role: graphhistory.ActionRoleTarget, Disposition: ""}},
	}))
	w.commit("web-1", "2")
	reply := w.call("changes", with(connectionScope(), map[string]any{"follow": follow}))
	runs := asList(t, answer(t, reply)["runs"])
	require.Len(t, runs, 1)
	run := asObject(t, runs[0])
	allowed := []string{"at", "run_id", "action_id", "actor_kind", "started", "finished", "outcome", "incomplete", "links"}
	for key := range run {
		require.Contains(t, allowed, key)
	}
	require.Equal(t, "restart", run["action_id"])
	links := asList(t, run["links"])
	require.Len(t, links, 1)
	require.Equal(t, "target", asObject(t, links[0])["role"])
	require.Equal(t, "web-0", asObject(t, links[0])["name"])
	for _, left := range []string{"e5f6a7b8", digest, "run-2", "session", "params"} {
		require.NotContains(t, quoted(reply), left)
	}
}

// A follow around a resource is read like one of connections, and an answer that holds a credential, or a name that would end the envelope of data, is made safe like every other.
func TestAFollowAroundAResourceTellsWhatChangedAroundIt(t *testing.T) {
	w := newWorld(t, false)
	scope := map[string]any{"target": resourceArg("replicasets", "rs-1", ""), "up": 0, "down": 1}
	follow := followOf(t, w.window(scope))
	w.commit("web-1", "2")
	read := answer(t, w.call("changes", with(scope, map[string]any{"follow": follow})))
	require.Equal(t, []string{"modified web-1"}, changedOf(t, read))
	require.NotContains(t, read, "runs", "a follow around a resource tells no runs")
	text := quoted(w.call("changes", with(scope, map[string]any{"follow": followOf(t, read), "wait_seconds": 0})))
	require.NotContains(t, text, "</omniview-data>", "the family's text holds no tag that could end the envelope the relay puts it in")
	require.NotContains(t, text, credentialName)
}

// A session follows a few things at a time, and the hub lets it hold sixteen watches: a seventeenth follow lets go of the one read longest ago and is served, and the one that was let go of is
// served again, from its cursor.
func TestASessionMayFollowMoreThanItMayHoldAtOnce(t *testing.T) {
	w := newWorld(t, false)
	requests := make([]map[string]any, 0, graphquery.MaxWatchesGuest+1)
	follows := make([]string, 0, graphquery.MaxWatchesGuest+1)
	for i := range graphquery.MaxWatchesGuest + 1 {
		scope := map[string]any{"target": resourceArg("replicasets", "rs-1", ""), "relationships": []string{"related-" + strconv.Itoa(i)}}
		requests = append(requests, scope)
		follows = append(follows, followOf(t, w.window(scope)))
	}
	w.commit("web-1", "2")
	for i, scope := range requests {
		reply := w.call("changes", with(scope, map[string]any{"follow": follows[i], "wait_seconds": 0}))
		require.False(t, reply.IsError, "follow %d: %s", i, quoted(reply))
	}
	reply := w.call("changes", with(requests[0], map[string]any{"follow": follows[0], "wait_seconds": 0}))
	require.False(t, reply.IsError, "the follow that was let go of is served again: %s", quoted(reply))
	w.family.follows.mu.Lock()
	defer w.family.follows.mu.Unlock()
	require.LessOrEqual(t, len(w.family.follows.sessions[session].held), graphquery.MaxWatchesGuest)
}

// A watch that the hub let go of behind the family's back is taken again from the cursor, once, and the follow is served as if nothing happened.
func TestAWatchTheHubLetGoOfIsTakenAgainFromTheCursor(t *testing.T) {
	w := newWorld(t, false)
	follow := followOf(t, w.window(connectionScope()))
	delta := answer(t, w.call("changes", with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 0})))
	follow = followOf(t, delta)

	w.family.follows.mu.Lock()
	var token string
	for _, held := range w.family.follows.sessions[session].held {
		token = held.token
	}
	w.family.follows.mu.Unlock()
	require.NotEmpty(t, token, "the first follow took a watch")
	ctx, err := w.family.boundary.Admit(agent(), graphquery.OperationWatch, invocation.Target{Provider: "kubernetes", Connection: readable})
	require.NoError(t, err)
	request, _ := invocation.FromContext(ctx)
	require.NoError(t, w.hub.Unwatch(ctx, request.Principal(), token))

	w.commit("web-1", "2")
	read := answer(t, w.call("changes", with(connectionScope(), map[string]any{"follow": follow})))
	require.Equal(t, []string{"modified web-1"}, changedOf(t, read))
}

func TestCutFollowResumesAtLastKeptInstant(t *testing.T) {
	w := newWorld(t, false)
	scope := connectionScope()
	first := w.window(scope)
	follow := followOf(t, first)
	var want, seen []any
	for i := range 170 {
		w.update("web-1", strconv.Itoa(i+2))
	}
	require.True(t, w.ref.Drain(time.Minute))
	// Compare with a paged window. Clock fences writes; it is not a row's stamp.
	args := with(scope, map[string]any{"from": first["settled"], "limit": 30})
	for {
		page := answer(t, w.call("changes", args))
		for _, entry := range asList(t, page["nodes"]) {
			want = append(want, asObject(t, entry)["at"])
		}
		if page["cursor"] == nil {
			break
		}
		args["cursor"] = page["cursor"]
	}
	require.Len(t, want, 170)
	for {
		page := answer(t, w.call("changes", with(scope, map[string]any{"follow": follow, "wait_seconds": 0})))
		nodes := asList(t, page["nodes"])
		require.NotEmpty(t, nodes)
		for _, entry := range nodes {
			seen = append(seen, asObject(t, entry)["at"])
		}
		require.LessOrEqual(t, len(seen), len(want))
		require.Equal(t, want[:len(seen)], seen)
		if page["more"] != true {
			require.Equal(t, want, seen)
			break
		}
		require.NotNil(t, page["omitted"])
		require.Equal(t, seen[len(seen)-1], page["settled"])
		follow = followOf(t, page)
	}
}

// A single instant can itself span several replies and several history pages.
func TestCutFollowResumesWithinOversizedInstantAndCutWindowRestarts(t *testing.T) {
	w := newWorld(t, false)
	scope := connectionScope()
	before := w.window(scope)
	follow := followOf(t, before)
	w.addCrowd(graphquery.MaxNeighbourhoodNodes, 0)
	require.True(t, w.ref.Drain(time.Minute))

	reply := w.call("changes", with(scope, map[string]any{"follow": follow}))
	read := answer(t, reply)
	require.LessOrEqual(t, len(quoted(reply)), agentout.DefaultResponseBytes)
	left := asObject(t, read["omitted"])
	require.Positive(t, asNumber(t, left["nodes"]), "the delta of a crowd does not fit a reply")
	require.Equal(t, true, read["more"])
	require.Contains(t, left["note"], "follow")
	names := changedOf(t, read)
	require.Equal(t, []string{"added rs-big"}, names, "cut before the next instant")
	require.Equal(t, asObject(t, asList(t, read["nodes"])[0])["at"], read["settled"])
	edges := 0
	for read["more"] == true {
		if len(names) == 1 {
			// A replay of the split page must retain its original upper bound.
			w.commit("web-1", "2")
		}
		read = answer(t, w.call("changes", with(scope, map[string]any{"follow": followOf(t, read), "wait_seconds": 0})))
		next, links := changedOf(t, read), asList(t, read["edges"])
		require.Positive(t, len(next)+len(links))
		names = append(names, next...)
		edges += len(links)
		require.LessOrEqual(t, len(names)+edges, 2*graphquery.MaxNeighbourhoodNodes+1)
	}
	require.Equal(t, graphquery.MaxNeighbourhoodNodes, edges)
	want := []string{"added rs-big"}
	for i := range graphquery.MaxNeighbourhoodNodes {
		want = append(want, fmt.Sprintf("added big-%03d", i))
	}
	require.ElementsMatch(t, want, names)
	later := answer(t, w.call("changes", with(scope, map[string]any{"follow": followOf(t, read), "wait_seconds": 0})))
	require.Equal(t, []string{"modified web-1"}, changedOf(t, later))

	pages := map[string]any{"from": before["settled"], "limit": 20}
	nodes := 0
	for {
		page := answer(t, w.call("changes", with(scope, pages)))
		require.NotContains(t, page, "omitted", "a smaller limit fits")
		nodes += len(asList(t, page["nodes"]))
		if page["cursor"] == nil {
			require.NotEmpty(t, followOf(t, page), "the last page of the window gives a follow cursor again")
			break
		}
		pages["cursor"] = page["cursor"]
	}
	require.Equal(t, graphquery.MaxNeighbourhoodNodes+2, nodes, "the set, every pod, and the later change")

	big := answer(t, w.call("changes", with(scope, map[string]any{"from": before["settled"], "limit": graphquery.MaxChangeEntries})))
	require.NotContains(t, big, "cursor")
	require.NotContains(t, big, "follow", "the last page of a window that was cut gives no follow cursor")
	require.Contains(t, asObject(t, big["omitted"])["note"], "without the cursor")
}

// A single run that is larger than a reply, a run of the most resources that a delta lists with names as long as a name may be, must not stop the follow at it for good. It is told with the links
// that fit and says that rows cut it, as the hub says of a run that touched more resources than a delta lists, and the follow goes on past it to what came after.
func TestAFollowTellsARunThatIsLargerThanAReplyWithTheLinksThatFit(t *testing.T) {
	w := newWorld(t, false)
	scope := connectionScope()
	names := make([]string, graphquery.MaxWatchRunLinks)
	upserts := make([]graphhistory.Upsert, len(names))
	for i := range names {
		// A name that is shown as it is, so that nothing of it is withheld.
		names[i] = fmt.Sprintf("workload-%02d-%s", i, strings.Repeat("name-", 90))
		require.Equal(t, names[i], agentout.Redact(names[i]))
		upserts[i] = upsertOf(defaultScope(), names[i], "1", "uid-"+names[i])
	}
	require.NoError(t, w.ref.Update(population(w.env, "pods"), upserts, nil))
	require.True(t, w.ref.Drain(time.Minute))
	// The window holds the pods with their long names, which a page of five holds.
	follow := followOf(t, w.window(with(scope, map[string]any{"limit": 5})))

	links := make([]graphhistory.ActionLink, len(names))
	for i, name := range names {
		links[i] = graphhistory.ActionLink{Node: podRef(w.env, name), Incarnation: "uid-" + name, Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted}
	}
	links[0].Role, links[0].Disposition = graphhistory.ActionRoleTarget, ""
	w.ref.Advance(time.Second)
	digest := strings.Repeat("d", 64)
	require.NoError(t, w.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
		Environment: w.env, RunID: "run-wide", PluginID: "kubernetes", ActionID: "scale", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "agent", SessionLabel: "0a1b2c3d",
		Outcome: "succeeded", Started: w.ref.Clock(), Finished: w.ref.Clock(), Links: links,
	}))
	w.commit("web-1", "2")

	reply := w.call("changes", with(scope, map[string]any{"follow": follow, "wait_seconds": 0}))
	read := answer(t, reply)
	require.LessOrEqual(t, len(quoted(reply)), agentout.DefaultResponseBytes)
	runs := asList(t, read["runs"])
	require.Len(t, runs, 1, "the run is told")
	told := []string{}
	for _, link := range asList(t, asObject(t, runs[0])["links"]) {
		name, isText := asObject(t, link)["name"].(string)
		require.True(t, isText)
		told = append(told, name)
	}
	require.NotEmpty(t, told)
	require.Less(t, len(told), len(names), "with the links that fit")
	require.Subset(t, names, told)
	cut := asObject(t, read["truncation"])
	require.Equal(t, true, cut["truncated"], "and it says that it was cut")
	require.Contains(t, asList(t, cut["causes"]), "rows")
	require.Equal(t, true, read["more"])
	require.Empty(t, changedOf(t, read), "what came after the run waits for the next call")

	next := answer(t, w.call("changes", with(scope, map[string]any{"follow": followOf(t, read), "wait_seconds": 0})))
	require.Equal(t, []string{"modified web-1"}, changedOf(t, next), "the follow went on past the run")
	require.NotContains(t, next, "runs")
	require.NotContains(t, next, "more")
	require.Equal(t, false, asObject(t, next["truncation"])["truncated"])
}

// When the run that was trimmed is the only change there is, nothing is left for another call: the follow says no more and goes on from the cursor that the history gave, and not from one
// that was cut into the run.
func TestAFollowThatTrimsTheOnlyRunHasNothingMore(t *testing.T) {
	w := newWorld(t, false)
	scope := connectionScope()
	names := make([]string, graphquery.MaxWatchRunLinks)
	upserts := make([]graphhistory.Upsert, len(names))
	for i := range names {
		names[i] = fmt.Sprintf("workload-%02d-%s", i, strings.Repeat("name-", 90))
		upserts[i] = upsertOf(defaultScope(), names[i], "1", "uid-"+names[i])
	}
	require.NoError(t, w.ref.Update(population(w.env, "pods"), upserts, nil))
	require.True(t, w.ref.Drain(time.Minute))
	follow := followOf(t, w.window(with(scope, map[string]any{"limit": 5})))

	links := make([]graphhistory.ActionLink, len(names))
	for i, name := range names {
		links[i] = graphhistory.ActionLink{Node: podRef(w.env, name), Incarnation: "uid-" + name, Role: graphhistory.ActionRoleAffected, Disposition: graphhistory.ActionDispositionAccepted}
	}
	links[0].Role, links[0].Disposition = graphhistory.ActionRoleTarget, ""
	w.ref.Advance(time.Second)
	digest := strings.Repeat("d", 64)
	require.NoError(t, w.ref.RecordActionRun(context.Background(), graphhistory.ActionRun{
		Environment: w.env, RunID: "run-wide", PluginID: "kubernetes", ActionID: "scale", DescriptorDigest: digest, ParamsHash: digest, ActorKind: "agent", SessionLabel: "0a1b2c3d",
		Outcome: "succeeded", Started: w.ref.Clock(), Finished: w.ref.Clock(), Links: links,
	}))

	read := answer(t, w.call("changes", with(scope, map[string]any{"follow": follow, "wait_seconds": 0})))
	require.Len(t, asList(t, read["runs"]), 1, "the run is told")
	require.Equal(t, true, asObject(t, read["truncation"])["truncated"], "with the links that fit, and it says so")
	require.NotContains(t, read, "more", "nothing is left for another call")
	next := answer(t, w.call("changes", with(scope, map[string]any{"follow": followOf(t, read), "wait_seconds": 0})))
	require.Empty(t, changedOf(t, next))
	require.NotContains(t, next, "runs")
}

// What no read would accept is refused in the host's words, before the history is asked.
func TestChangesRefusesWhatNoReadWouldAccept(t *testing.T) {
	w := newWorld(t, false)
	follow := followOf(t, w.window(connectionScope()))
	pod := podArg("web-0")
	cases := map[string]map[string]any{
		"a wait without a follow":            with(connectionScope(), map[string]any{"wait_seconds": 5}),
		"a wait over the most":               with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": 31}),
		"a negative wait":                    with(connectionScope(), map[string]any{"follow": follow, "wait_seconds": -1}),
		"a follow with a window":             with(connectionScope(), map[string]any{"follow": follow, "from": rfc3339(graphquery.Instant(w.began))}),
		"a follow with a cursor":             with(connectionScope(), map[string]any{"follow": follow, "cursor": "ZZTOP"}),
		"a follow with a limit":              with(connectionScope(), map[string]any{"follow": follow, "limit": 1}),
		"a resource and connections":         {"target": pod, "connections": connectionsArg(readable)},
		"a depth for connections":            with(connectionScope(), map[string]any{"up": 1}),
		"relationships for connections":      with(connectionScope(), map[string]any{"relationships": []string{"owns"}}),
		"a window that does not end":         with(connectionScope(), map[string]any{"from": rfc3339(graphquery.Instant(w.began)), "to": "ZZTOP-tomorrow"}),
		"more connections than may be named": {"connections": connectionsArg(manyConnections(access.MaxConnections + 1)...)},
	}
	for name, arguments := range cases {
		reply := w.call("changes", arguments)
		require.True(t, reply.IsError, name)
		require.Equal(t, "INVALID_REQUEST", reply.ErrorCode, name)
		require.NotContains(t, quoted(reply), "ZZTOP", name)
		require.Equal(t, sdkaction.OutcomeFailed, reply.Outcome, name)
	}
}

func manyConnections(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = "c" + strconv.Itoa(i+100)
	}
	return ids
}

// Only an agent follows: a window and a call that no caller made are refused, and read nothing and take no place.
func TestOnlyAnAgentFollows(t *testing.T) {
	w := newWorld(t, false)
	arguments := with(connectionScope(), map[string]any{"follow": "ZZTOP", "wait_seconds": 1})
	for name, ctx := range map[string]context.Context{
		"a window": invocation.NewScope(invocation.KindWindow).Context(context.Background()),
		"nobody":   context.Background(),
	} {
		reply := w.callAs(ctx, "changes", arguments)
		require.True(t, reply.IsError, name)
	}
	require.Zero(t, w.reader.reached())
	require.Zero(t, w.pool.runs)
}

// The runs of the connections of a plugin are listed oldest first, with the resources each touched, trimmed like the runs of one resource, and a window pages through them.
func TestActionRunsListTheRunsOfConnections(t *testing.T) {
	w := newWorld(t, false)
	reply := w.call("action_runs", map[string]any{"connections": connectionsArg(readable)})
	read := answer(t, reply)
	runs := asList(t, read["runs"])
	require.Len(t, runs, 1)
	run := asObject(t, runs[0])
	allowed := []string{"run_id", "action_id", "actor_kind", "origin", "started", "finished", "outcome", "role", "disposition", "incomplete", "links"}
	for key := range run {
		require.Contains(t, allowed, key)
	}
	links := asList(t, run["links"])
	require.Len(t, links, 1)
	require.Equal(t, "web-0", asObject(t, links[0])["name"])
	require.NotEmpty(t, read["settled"], "the runs of connections say what they are complete up to")
	for _, left := range []string{"a1b2c3d4", strings.Repeat("a", 64), "session", "params"} {
		require.NotContains(t, quoted(reply), left)
	}
	require.Equal(t, sdkaction.OutcomeSucceeded, reply.Outcome)
	require.Equal(t, structured(t, reply), quoted(reply), "the text is the structured content: the relay quotes it")

	later := answer(t, w.call("action_runs", map[string]any{"connections": connectionsArg(readable), "from": read["settled"]}))
	require.Empty(t, asList(t, later["runs"]), "a window that begins where another settled holds no run twice")
}

// The population form names a plugin's own connections and one form at a time.
func TestActionRunsRefusesWhatItCannotRead(t *testing.T) {
	w := newWorld(t, false)
	cases := map[string]map[string]any{
		"neither form":                  {},
		"both forms":                    {"target": podArg("web-0"), "connections": connectionsArg(readable)},
		"connections of two plugins":    {"connections": []connectionArg{{Plugin: "kubernetes", ConnectionID: readable}, {Plugin: "other", ConnectionID: "c5"}}},
		"a window that does not start":  {"connections": connectionsArg(readable), "from": "ZZTOP-yesterday"},
		"a cursor that was never given": {"connections": connectionsArg(readable), "cursor": "ZZTOP"},
	}
	for name, arguments := range cases {
		reply := w.call("action_runs", arguments)
		require.True(t, reply.IsError, name)
		require.Equal(t, "INVALID_REQUEST", reply.ErrorCode, name)
		require.NotContains(t, quoted(reply), "ZZTOP", name)
	}
}

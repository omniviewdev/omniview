package mcprelay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// waitUntil waits for something that another goroutine does and that nothing signals. It spins on the condition; only a hang
// ends it any other way.
func waitUntil(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(eventTimeout)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
		runtime.Gosched()
	}
}

// parkedIn says whether a goroutine is inside a function whose name holds symbol: a request that waits for the table is parked in it.
// It lets a test that something waits wait for that, and for nothing else.
func parkedIn(t *testing.T, symbol string) bool {
	t.Helper()
	var dump bytes.Buffer
	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&dump, 2))
	return strings.Contains(dump.String(), symbol)
}

// held is how many subscriptions, keys and sessions the relay's table holds.
func (f *subscriptionsFixture) held() (int, int, int) {
	f.relay.subs.mu.Lock()
	defer f.relay.subs.mu.Unlock()
	return f.relay.subs.total, len(f.relay.subs.byKey), len(f.relay.subs.bySession)
}

// stopped waits for the provider's functions that the relay calls to end watches, and says how many watches are still live.
func (f *subscriptionsFixture) stopped(t *testing.T) int {
	t.Helper()
	waitIdle(t, f.relay.subs)
	return f.watched.liveWatches()
}

// ---- the table ----

func TestSubscriptionsFirstChangeAfterAQuietIntervalIsToldAtOnce(t *testing.T) {
	f := newTableFixture(t, nil)
	watch, sub := f.subscribe(t, f.session(t), "omniview://context/a")
	require.Zero(t, f.clock.Started(), "a subscription arms no timer")

	watch.updated()
	require.Equal(t, sub.key, f.next(t))
	require.Zero(t, f.clock.Started(), "the first change waits for nothing")

	f.clock.Advance(resourceUpdateInterval)
	watch.updated()
	require.Equal(t, sub.key, f.next(t), "a change after a quiet interval is told at once as well")
	require.Zero(t, f.clock.Started())
	require.Zero(t, f.sentCount())
}

func TestSubscriptionsChangesInsideTheIntervalAreOneSendWhenItEnds(t *testing.T) {
	f := newTableFixture(t, nil)
	watch, sub := f.subscribe(t, f.session(t), "omniview://context/a")
	watch.updated()
	f.next(t)

	var flood sync.WaitGroup
	for range 8 {
		flood.Go(func() {
			for range 1000 {
				watch.updated()
			}
		})
	}
	flood.Wait()
	require.Equal(t, 1, f.clock.Armed(), "a flood arms one timer")
	require.Equal(t, 1, f.clock.Started())
	require.Zero(t, f.sentCount())

	f.clock.Advance(resourceUpdateInterval - time.Nanosecond)
	require.Zero(t, f.sentCount(), "nothing is told before the interval ends")
	f.clock.Advance(time.Nanosecond)
	require.Equal(t, sub.key, f.next(t))
	require.Zero(t, f.sentCount(), "the changes of the interval are one send")
	require.Zero(t, f.clock.Armed(), "no timer is left once the change is told")
}

func TestSubscriptionsTheIntervalRunsFromTheLastSend(t *testing.T) {
	f := newTableFixture(t, nil)
	watch, _ := f.subscribe(t, f.session(t), "omniview://context/a")
	watch.updated()
	f.next(t)

	f.clock.Advance(400 * time.Millisecond)
	watch.updated()
	f.clock.Advance(599 * time.Millisecond)
	require.Zero(t, f.sentCount())
	f.clock.Advance(time.Millisecond)
	f.next(t)

	f.clock.Advance(300 * time.Millisecond)
	watch.updated()
	require.Equal(t, 1, f.clock.Armed(), "the interval that is left is the one that the last send started")
	f.clock.Advance(699 * time.Millisecond)
	require.Zero(t, f.sentCount())
	f.clock.Advance(time.Millisecond)
	f.next(t)
	require.Zero(t, f.clock.Armed())
}

func TestSubscriptionsNothingChangedNothingIsSentAndNoTimerRuns(t *testing.T) {
	f := newTableFixture(t, nil)
	f.subscribe(t, f.session(t), "omniview://context/a")
	f.clock.Advance(time.Hour)
	require.Zero(t, f.sentCount())
	require.Zero(t, f.clock.Started(), "a subscription that nothing changes arms no timer, whatever the time")
}

func TestSubscriptionsEachSubscriptionHasItsOwnWindow(t *testing.T) {
	f := newTableFixture(t, nil)
	const uri = "omniview://context/a"
	a, b := f.session(t), f.session(t)
	watchA, subA := f.subscribe(t, a, uri)
	watchA.updated()
	require.Equal(t, subA.key, f.next(t))
	watchA.updated() // Inside A's interval: it waits on A's timer.
	require.Equal(t, 1, f.clock.Armed())

	// What A was told, and what it waits for, is nothing of B's: B's first change is told at once, and arms no timer for A's sake.
	watchB, subB := f.subscribe(t, b, uri)
	watchB.updated()
	require.Equal(t, subB.key, f.next(t), "a session is told of its first change at once, whatever another session was told")
	require.Equal(t, 1, f.clock.Started(), "B waits on nothing that A started")

	// B's window runs from B's send. Both end when their own interval does.
	f.clock.Advance(500 * time.Millisecond)
	watchB.updated()
	require.Equal(t, 2, f.clock.Armed())
	f.clock.Advance(500 * time.Millisecond)
	require.ElementsMatch(t, []string{subA.key, subB.key}, []string{f.next(t), f.next(t)})
	require.Zero(t, f.sentCount())
	require.Zero(t, f.clock.Armed())
}

func TestSubscriptionsASessionIsToldOnlyOfWhatChangedAfterItSubscribed(t *testing.T) {
	f := newTableFixture(t, nil)
	const uri = "omniview://context/a"
	watchA, subA := f.subscribe(t, f.session(t), uri)
	watchA.updated()
	f.next(t)
	watchA.updated() // A's second change waits for the interval to end.

	_, subB := f.subscribe(t, f.session(t), uri) // B subscribes after that change.
	f.clock.Advance(resourceUpdateInterval)
	require.Equal(t, subA.key, f.next(t))
	require.Zero(t, f.sentCount(), "a session is not told of a change that came before it subscribed")
	require.NotEqual(t, subA.key, subB.key)
}

func TestSubscriptionsEverySubscriptionStartsItsOwnWatchAndPaysForIt(t *testing.T) {
	f := newTableFixture(t, nil)
	const uri = "omniview://context/a"
	a, b := f.session(t), f.session(t)
	watchA, subA := f.subscribe(t, a, uri)

	slow := newRecordedWatch(uri)
	slow.block = make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(slow.block) }) }
	t.Cleanup(release)
	var holdErr error
	var done sync.WaitGroup
	done.Go(func() { _, _, holdErr = f.hold(t, b, uri, testSource(), slow) })
	<-slow.begun // The second subscription called the provider's watch, though the first one's is up: the same path and the same cost.

	watchA.updated() // A is held up by nothing of B's.
	require.Equal(t, subA.key, f.next(t))
	release()
	done.Wait()
	require.NoError(t, holdErr)

	f.leave(a, uri)()
	watchA.waitStopped(t)
	require.False(t, slow.isStopped(), "a subscription gives up its own watch and no other")
	f.leave(b, uri)()
	slow.waitStopped(t)
}

func TestSubscriptionsADuplicateRequestAwaitsTheStartOfTheFirst(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprintf("fails=%v", fails), func(t *testing.T) {
			f := newTableFixture(t, nil)
			const uri = "omniview://context/a"
			s := f.session(t)
			first := newRecordedWatch(uri)
			first.block, first.panics = make(chan struct{}), fails
			var firstErr, duplicateErr error
			var done sync.WaitGroup
			done.Go(func() { _, _, firstErr = f.hold(t, s, uri, testSource(), first) })
			<-first.begun
			sub, created, err := f.table.reserve(s.server, s.owner, uri, testSource(), 0)
			require.NoError(t, err)
			require.False(t, created, "the session holds it already")
			done.Go(func() { duplicateErr = f.table.await(t.Context(), sub) })
			close(first.block)
			done.Wait()
			total, keys, sessions := f.held()
			if fails {
				var panicked *providerPanicError
				require.ErrorAs(t, firstErr, &panicked)
				require.ErrorAs(t, duplicateErr, &panicked, "a duplicate of a subscription whose watch panics is not told that it holds one")
				require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
				return
			}
			require.NoError(t, firstErr)
			require.NoError(t, duplicateErr)
			require.Equal(t, [3]int{1, 1, 1}, [3]int{total, keys, sessions})
		})
	}
}

// TestSubscriptionsARequestForASubscriptionThatIsBeingAdmittedAgainAwaitsThatAdmission: a change of the policy takes a subscription out of
// service until its provider has been asked to watch again, under the bound read of the policy of then. A request for the same
// subscription that comes meanwhile is told how that admission went, and not how the first one did, which was over long ago: the
// provider may be about to refuse, and the client is not told that it subscribed to what it will not be told of.
func TestSubscriptionsARequestForASubscriptionThatIsBeingAdmittedAgainAwaitsThatAdmission(t *testing.T) {
	const uri = "omniview://context/a"
	cfg := DefaultConfig("token")
	lists := providerLists{exact: map[string]string{uri: ""}}
	served := func(string) (source, bool) { return testSource(), true }
	cases := []struct {
		name string
		// settle ends the admission that is in progress. waiting notes whether the request has been told anything yet.
		settle func(t *testing.T, f *tableFixture, s *tableSession, sub *subscription, waiting func())
		// told checks what the request is told, and holds is how many subscriptions, keys and sessions the table holds then.
		told  func(t *testing.T, err error)
		holds [3]int
	}{
		{"the provider watches", func(t *testing.T, f *tableFixture, _ *tableSession, sub *subscription, _ func()) {
			require.NoError(t, f.table.restart(t.Context(), sub, 5, newRecordedWatch(uri).start))
		}, func(t *testing.T, err error) { require.NoError(t, err) }, [3]int{1, 1, 1}},
		{"the provider refuses", func(t *testing.T, f *tableFixture, _ *tableSession, sub *subscription, _ func()) {
			again := newRecordedWatch(uri)
			again.refuses = ErrNotFound
			require.ErrorIs(t, f.table.restart(t.Context(), sub, 5, again.start), ErrNotFound)
		}, func(t *testing.T, err error) { require.ErrorIs(t, err, ErrNotFound) }, [3]int{0, 0, 0}},
		{"the provider cannot watch just now", func(t *testing.T, f *tableFixture, _ *tableSession, sub *subscription, _ func()) {
			again := newRecordedWatch(uri)
			again.refuses = ErrUnavailable
			require.ErrorIs(t, f.table.restart(t.Context(), sub, 5, again.start), ErrUnavailable)
		}, func(t *testing.T, err error) { require.ErrorIs(t, err, ErrUnavailable) }, [3]int{0, 0, 0}},
		{"the table refuses it before the provider is asked", func(_ *testing.T, f *tableFixture, _ *tableSession, sub *subscription, _ func()) {
			f.table.refuse(sub)
		}, func(t *testing.T, err error) { require.ErrorIs(t, err, ErrNotFound) }, [3]int{0, 0, 0}},
		{"its session ends meanwhile", func(t *testing.T, f *tableFixture, s *tableSession, sub *subscription, _ func()) {
			s.end()
			waitUntil(t, "the subscription of the session ends", func() bool {
				total, _, _ := f.held()
				return total == 0
			})
			f.table.refuse(sub) // The place that the hand-over holds is given back.
		}, func(t *testing.T, err error) { require.ErrorIs(t, err, errAuthority) }, [3]int{0, 0, 0}},
		{"the policy changes again while it waits", func(t *testing.T, f *tableFixture, _ *tableSession, sub *subscription, waiting func()) {
			f.revision.Store(6)
			stale := newRecordedWatch(uri)
			require.NoError(t, f.table.restart(t.Context(), sub, 5, stale.start), "a watch under a policy that is not the policy is stopped, and its subscription waits for its turn")
			stale.waitStopped(t)
			require.Same(t, sub, f.nextReadmission(t))
			waiting() // The admission that the request awaits is still not over.
			require.NoError(t, f.table.restart(t.Context(), sub, 6, newRecordedWatch(uri).start))
		}, func(t *testing.T, err error) { require.NoError(t, err) }, [3]int{1, 1, 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newTableFixture(t, nil)
			f.policy = 4
			s := f.session(t)
			first, sub := f.subscribe(t, s, uri)
			f.table.revalidate(served, &lists, &cfg, 5)
			first.waitStopped(t)
			require.Same(t, sub, f.nextReadmission(t), "the subscription waits to be admitted again")

			var finished, early atomic.Bool
			var told error
			var done sync.WaitGroup
			done.Go(func() {
				told = f.table.await(t.Context(), sub)
				finished.Store(true)
			})
			waitUntil(t, "a request for the subscription awaits its admission", func() bool { return finished.Load() || parkedIn(t, "(*subscriptions).await(") })
			// The admission is settled whatever is found, so that the place that the table holds for it is given back and the table closes.
			waiting := func() {
				if finished.Load() {
					early.Store(true)
				}
			}
			waiting()

			c.settle(t, f, s, sub, waiting)
			done.Wait()
			require.False(t, early.Load(), "a request for a subscription that is being admitted again is told nothing until that admission is over")
			c.told(t, told)
			total, keys, sessions := f.held()
			held := [3]int{total, keys, sessions}
			require.Equal(t, c.holds, held)
		})
	}

	t.Run("a request that comes when no admission is in progress is told at once", func(t *testing.T) {
		f := newTableFixture(t, nil)
		s := f.session(t)
		_, sub := f.subscribe(t, s, uri)
		require.NoError(t, f.table.await(t.Context(), sub))
		f.table.revalidate(served, &lists, &cfg, 5)
		again := f.nextReadmission(t)
		require.NoError(t, f.table.restart(t.Context(), again, 5, newRecordedWatch(uri).start))
		require.NoError(t, f.table.await(t.Context(), sub), "the admission that was in progress is over")
	})
}

// TestSubscriptionsADuplicateSubscribeAwaitsTheAdmissionAgainThatALoweredKeyBegan is that, as a client sees it, for the change that
// reaches it: a person lowers the level of context sharing, the subscription to what the person has open is admitted again under the
// level of now, and its provider, which shows nothing at that level, is about to refuse. A client that subscribes again meanwhile is not
// told that it subscribed: it is told what a read of that content is told, and its first subscription ends with nothing sent.
func TestSubscriptionsADuplicateSubscribeAwaitsTheAdmissionAgainThatALoweredKeyBegan(t *testing.T) {
	f := newSubscriptionsFixture(t)
	f.watched.refuse = func(call BoundRead, uri string) error {
		if uri == fixtureContext && call.Sharing() == SharingOff {
			return ErrNotFound
		}
		return nil
	}
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	first := f.watched.next(t)
	f.quiet(t, c)

	entered, gate := make(chan struct{}), make(chan struct{})
	var enter, release sync.Once
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	f.watched.watchHook = func(string, func()) {
		enter.Do(func() { close(entered) })
		<-gate
	}
	apply(f.settingsCtx, t, f.service, sharingLevel(SharingOff))
	select {
	case <-entered: // The new watch is in its provider, under the lowered level.
	case <-time.After(eventTimeout):
		t.Fatal("the subscription was not admitted again")
	}
	first.wait(t)

	duplicate := make(chan error, 1)
	go func() { duplicate <- c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureContext}) }()
	waitUntil(t, "the duplicate subscribe awaits the admission", func() bool { return len(duplicate) > 0 || parkedIn(t, "(*subscriptions).await(") })
	require.Empty(t, duplicate, "the client is not told that it subscribed while the admission that decides it is not over")

	release.Do(func() { close(gate) }) // The provider refuses.
	var told error
	select {
	case told = <-duplicate:
	case <-time.After(eventTimeout):
		t.Fatal("the duplicate subscribe was never answered")
	}
	require.Error(t, told)
	code, message, data := toldOf(t, told, fixtureContext)
	neverCode, neverMessage, neverData := toldOf(t, c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: "omniview://context/never-existed"}), "omniview://context/never-existed")
	require.Equal(t, [3]any{neverCode, neverMessage, neverData}, [3]any{code, message, data}, "content that the policy keeps from an agent is told as content that does not exist")

	f.relay.subs.attempts.Wait()
	f.quiet(t, c) // Its first subscription ended with nothing sent.
	f.watched.none(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
}

func TestSubscriptionsAChangeReportedBeforeTheServerHoldsTheSubscriptionIsToldOnceItDoes(t *testing.T) {
	f := newTableFixture(t, nil)
	const uri = "omniview://context/a"
	s := f.session(t)
	watch := newRecordedWatch(uri)
	watch.nudges = 2 // The provider says that the resource changed from inside Watch.
	sub, created, err := f.hold(t, s, uri, testSource(), watch)
	require.NoError(t, err)
	require.True(t, created)
	require.Zero(t, f.sentCount(), "the server would tell no one: nothing is sent, and no window is used")
	require.Zero(t, f.clock.Started())

	watch.updated() // And again, after the watch started and before the server recorded the subscription.
	require.Zero(t, f.sentCount())
	f.table.establish(sub)
	require.Equal(t, sub.key, f.next(t))
	require.Zero(t, f.sentCount(), "what was reported meanwhile is one send")
	require.Zero(t, f.clock.Started(), "the window starts with the send, not before")
	watch.updated()
	require.Equal(t, 1, f.clock.Armed())
}

func TestSubscriptionsAreBoundedForASessionAndForTheRelayWithRoomForSessionsThatHoldFew(t *testing.T) {
	f := newTableFixture(t, nil)
	take := func(s *tableSession, prefix string, count int) error {
		for i := range count {
			uri := fmt.Sprintf("omniview://context/%s-%d", prefix, i)
			if _, _, err := f.hold(t, s, uri, testSource(), newRecordedWatch(uri)); err != nil {
				return err
			}
		}
		return nil
	}
	first := f.session(t)
	require.NoError(t, take(first, "first", maxSessionSubscriptions))
	_, created, err := f.hold(t, first, "omniview://context/over", testSource(), newRecordedWatch("omniview://context/over"))
	require.ErrorIs(t, err, errSubscriptionLimit)
	require.False(t, created)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{maxSessionSubscriptions, maxSessionSubscriptions, 1}, [3]int{total, keys, sessions}, "a subscription that is refused leaves nothing")
	_, created, err = f.hold(t, first, "omniview://context/first-0", testSource(), newRecordedWatch("omniview://context/first-0"))
	require.NoError(t, err)
	require.False(t, created, "a subscription that is held again costs no room, even at the limit")
	f.leave(first, "omniview://context/first-0")()
	require.NoError(t, take(first, "again", 1), "a subscription that is given up makes room")

	// Fill the relay up to the point where the room that is kept starts.
	const threshold = maxSubscriptions - reservedSubscriptions
	full := make([]*tableSession, 0, threshold/maxSessionSubscriptions)
	full = append(full, first)
	for i := 1; i < threshold/maxSessionSubscriptions; i++ {
		s := f.session(t)
		require.NoError(t, take(s, fmt.Sprintf("full%d", i), maxSessionSubscriptions))
		full = append(full, s)
	}
	total, _, _ = f.held()
	require.Equal(t, threshold, total)

	// A session that holds as many as its fair share is refused more; one that holds fewer is not, until the relay is full.
	require.ErrorIs(t, take(full[0], "more", 1), errSubscriptionLimit)
	middling := f.session(t)
	require.NoError(t, take(middling, "middling", fairShareSubscriptions))
	require.ErrorIs(t, take(middling, "middling-more", 1), errSubscriptionLimit, "it holds its fair share now")
	for i := range reservedSubscriptions/fairShareSubscriptions - 1 {
		require.NoError(t, take(f.session(t), fmt.Sprintf("few%d", i), fairShareSubscriptions), "room is kept for sessions that hold few")
	}
	total, keys, _ = f.held()
	require.Equal(t, [2]int{maxSubscriptions, maxSubscriptions}, [2]int{total, keys})
	require.ErrorIs(t, take(f.session(t), "none", 1), errSubscriptionLimit, "the relay holds no more than its bound, whoever asks")
	total, _, _ = f.held()
	require.Equal(t, maxSubscriptions, total)
}

func TestSubscriptionsKeysAreASetAsLargeAsTheBoundAndAKeyWaitsForItsSend(t *testing.T) {
	t.Run("the set", func(t *testing.T) {
		f := newTableFixture(t, nil)
		// The relay holds its bound when sessions that hold the most a session may fill it up to the room that is kept, and sessions
		// that hold few the rest.
		sizes := slices.Concat(
			slices.Repeat([]int{maxSessionSubscriptions}, (maxSubscriptions-reservedSubscriptions)/maxSessionSubscriptions),
			slices.Repeat([]int{fairShareSubscriptions}, reservedSubscriptions/fairShareSubscriptions))
		seen := map[string]struct{}{}
		for round := range 3 {
			var held []*tableSession
			for i, size := range sizes {
				s := f.session(t)
				held = append(held, s)
				for j := range size {
					_, sub := f.subscribe(t, s, fmt.Sprintf("omniview://context/r%d-%d-%d", round, i, j))
					seen[sub.key] = struct{}{}
				}
			}
			total, _, _ := f.held()
			require.Equal(t, maxSubscriptions, total)
			for _, s := range held {
				s.end()
			}
			waitUntil(t, "the sessions ended", func() bool { left, _, _ := f.held(); return left == 0 })
			waitIdle(t, f.table) // The calls that stop the watches are counted, and the next round starts when they are done.
		}
		require.Len(t, seen, maxSubscriptions, "however many URIs clients make up, the server is given a set of keys of the size of the bound")
	})
	t.Run("a send holds its key", func(t *testing.T) {
		entered, release := make(chan struct{}, 4), make(chan struct{})
		var once sync.Once
		f := newTableFixture(t, func(string) {
			entered <- struct{}{}
			<-release
		})
		t.Cleanup(func() { once.Do(func() { close(release) }) }) // Runs before the table's close, which waits for the send.
		a, b := f.session(t), f.session(t)
		watchA, subA := f.subscribe(t, a, "omniview://context/a")
		watchA.updated()
		<-entered
		f.leave(a, "omniview://context/a")()
		_, subB := f.subscribe(t, b, "omniview://context/b")
		require.NotEqual(t, subA.key, subB.key, "the key of a send that runs is not given to another subscription")
		once.Do(func() { close(release) })
		f.table.sends.Wait()
		_, subC := f.subscribe(t, f.session(t), "omniview://context/c")
		require.Equal(t, subA.key, subC.key, "the key goes back to the set when the send ends, and the next subscription takes it")
	})
}

func TestSubscriptionsASessionThatEndsLeavesNothing(t *testing.T) {
	f := newTableFixture(t, nil)
	const shared, own = "omniview://context/shared", "omniview://context/own"
	first, second := f.session(t), f.session(t)
	firstShared, _ := f.subscribe(t, first, shared)
	secondShared, _ := f.subscribe(t, second, shared)
	ownWatch, _ := f.subscribe(t, first, own)

	first.end()
	firstShared.waitStopped(t)
	ownWatch.waitStopped(t)
	require.False(t, secondShared.isStopped(), "another session's subscription is its own")
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, keys, sessions})
	second.end()
	secondShared.waitStopped(t)
	total, keys, sessions = f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions}, "the sessions that ended hold nothing")
}

func TestSubscriptionsRevalidateEndsWhatAReadWouldRefuseOrAnotherEntryServes(t *testing.T) {
	f := newTableFixture(t, nil)
	s := f.session(t)
	const kept, hidden, gone, moved = "omniview://plugins/other-plugin/doc", "omniview://plugins/fixture-plugin/doc", "omniview://plugins/never-existed/doc", "omniview://plugins/other-plugin/moved"
	lists := providerLists{exact: map[string]string{kept: otherPlugin, hidden: fixturePlugin, moved: otherPlugin}}
	cfg := DefaultConfig("token")
	cfg.PluginEnabled = map[string]bool{fixturePlugin: false}
	entry := func(uri string, plugin string) source { return source{provider: 0, entry: uri, plugin: plugin} }
	pinned := map[string]source{kept: entry(kept, otherPlugin), hidden: entry(hidden, fixturePlugin), gone: entry(gone, otherPlugin), moved: entry(moved, otherPlugin)}
	watches := map[string]*recordedWatch{}
	for uri, src := range pinned {
		watch := newRecordedWatch(uri)
		_, _, err := f.hold(t, s, uri, src, watch)
		require.NoError(t, err)
		watches[uri] = watch
	}
	watches[hidden].updated()
	watches[hidden].updated() // Nothing is told until the server holds a subscription: nothing waits on a timer either.
	served := map[string]source{kept: pinned[kept], hidden: pinned[hidden], moved: {provider: 1, entry: "omniview://plugins/{id}/moved", plugin: otherPlugin}}

	f.table.revalidate(func(uri string) (source, bool) { src, ok := served[uri]; return src, ok }, &lists, &cfg, 0)
	for _, uri := range []string{hidden, gone, moved} {
		watches[uri].waitStopped(t)
	}
	waitIdle(t, f.table)
	require.False(t, watches[kept].isStopped(), "what is still admitted and still served by the entry it was admitted for stays")
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, keys, sessions})
}

func TestSubscriptionsEverySubscriptionIsAdmittedAgainWhenThePolicyIsNotTheOneItWasAdmittedUnder(t *testing.T) {
	f := newTableFixture(t, nil)
	f.policy = 4
	s := f.session(t)
	const host, plugin = "omniview://context/host", "omniview://plugins/other-plugin/doc"
	lists := providerLists{exact: map[string]string{host: "", plugin: otherPlugin}}
	cfg := DefaultConfig("token")
	entry := func(uri string) source { return source{provider: 0, entry: uri, plugin: lists.exact[uri]} }
	watches := map[string]*recordedWatch{}
	subs := map[string]*subscription{}
	for uri := range lists.exact {
		watch := newRecordedWatch(uri)
		sub, _, err := f.hold(t, s, uri, entry(uri), watch)
		require.NoError(t, err)
		f.table.establish(sub)
		watches[uri], subs[uri] = watch, sub
	}
	served := func(uri string) (source, bool) { return entry(uri), true }

	f.table.revalidate(served, &lists, &cfg, 4)
	for uri, watch := range watches {
		require.False(t, watch.isStopped(), "the policy is the one that the subscription was admitted under: %s", uri)
	}
	f.table.revalidate(served, &lists, &cfg, 5)
	for _, watch := range watches {
		watch.waitStopped(t) // A watch holds a bound read of a policy that is not the policy now: a plugin's entry as the host's.
	}
	handed := map[*subscription]bool{}
	for range watches {
		handed[f.nextReadmission(t)] = true
	}
	require.Equal(t, map[*subscription]bool{subs[host]: true, subs[plugin]: true}, handed)

	again := map[string]*recordedWatch{}
	for uri, sub := range subs {
		again[uri] = newRecordedWatch(uri)
		require.NoError(t, f.table.restart(t.Context(), sub, 5, again[uri].start))
	}
	require.ElementsMatch(t, []string{subs[host].key, subs[plugin].key}, []string{f.next(t), f.next(t)}, "each client is told once, to read again")
	require.Zero(t, f.sentCount())
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{2, 2, 1}, [3]int{total, keys, sessions}, "a subscription that is admitted again is the same subscription")
	f.table.mu.Lock()
	for uri, sub := range subs {
		require.Equal(t, uint64(5), sub.policy, uri)
		require.False(t, sub.readmitting, uri)
	}
	f.table.mu.Unlock()

	// What the new watch reports is told as ever, once the interval of the notification that was just sent ends, and the old one's
	// is not.
	watches[host].updated()
	again[host].updated()
	require.Equal(t, 1, f.clock.Armed())
	f.clock.Advance(resourceUpdateInterval)
	require.Equal(t, subs[host].key, f.next(t))
	require.Zero(t, f.sentCount())
}

func TestSubscriptionsASecondPolicyChangeWhileTheWatchOfAnAdmissionAgainStartsAdmitsTheSubscriptionAgain(t *testing.T) {
	for _, swept := range []bool{false, true} {
		t.Run(fmt.Sprintf("the sweep has seen the second change=%v", swept), func(t *testing.T) {
			f := newTableFixture(t, nil)
			f.policy = 1
			f.revision.Store(1)
			const host = "omniview://context/host"
			lists := providerLists{exact: map[string]string{host: ""}}
			cfg := DefaultConfig("token")
			src := source{provider: 0, entry: host, plugin: ""}
			served := func(string) (source, bool) { return src, true }
			old := newRecordedWatch(host)
			sub, _, err := f.hold(t, f.session(t), host, src, old)
			require.NoError(t, err)
			f.table.establish(sub)
			f.revision.Store(2)
			f.table.revalidate(served, &lists, &cfg, 2)
			old.waitStopped(t)
			require.Same(t, sub, f.nextReadmission(t))

			// The watch of the admission again starts, and waits for its provider.
			slow := newRecordedWatch(host)
			slow.block = make(chan struct{})
			var unblock sync.Once
			t.Cleanup(func() { unblock.Do(func() { close(slow.block) }) }) // Runs before the table's close, which waits for the call.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var restarted error
			var done sync.WaitGroup
			done.Go(func() { restarted = f.table.restart(ctx, sub, 2, slow.start) })
			<-slow.begun
			// The policy changes again, which cancels the bound read that the watch started under. The sweep that follows the change
			// has not necessarily run.
			f.revision.Store(3)
			if swept {
				f.table.revalidate(served, &lists, &cfg, 3)
			}
			cancel()
			done.Wait()
			require.NoError(t, restarted, "a bound read that the policy cancelled is no reason to end the subscription")
			total, keys, sessions := f.held()
			require.Equal(t, [3]int{1, 1, 1}, [3]int{total, keys, sessions})
			require.Same(t, sub, f.nextReadmission(t), "the subscription waits for its turn again")
			unblock.Do(func() { close(slow.block) })
			slow.waitStopped(t) // The watch that returned late is stopped as it comes.

			require.NoError(t, f.table.restart(t.Context(), sub, 3, newRecordedWatch(host).start))
			require.Equal(t, sub.key, f.next(t), "the client is told once, to read again")
			require.Zero(t, f.sentCount())
		})
	}
}

func TestSubscriptionsNothingLeavesBetweenAPolicyChangeAndTheAdmissionAgain(t *testing.T) {
	hold, entered := make(chan struct{}), make(chan struct{}, 4)
	var once sync.Once
	f := newTableFixture(t, func(string) {
		entered <- struct{}{}
		<-hold
	})
	t.Cleanup(func() { once.Do(func() { close(hold) }) }) // Runs before the table's close, which waits for the send.
	f.policy = 1
	const host = "omniview://context/host"
	lists := providerLists{exact: map[string]string{host: ""}}
	cfg := DefaultConfig("token")
	served := func(string) (source, bool) { return source{provider: 0, entry: host, plugin: ""}, true }
	s := f.session(t)
	old := newRecordedWatch(host)
	sub, _, err := f.hold(t, s, host, source{provider: 0, entry: host, plugin: ""}, old)
	require.NoError(t, err)
	f.table.establish(sub)
	old.updated()
	<-entered // A send is under way, for the bound read that the watch holds.
	_, told := f.table.target(s.server, sub.key)
	require.True(t, told)

	f.table.revalidate(served, &lists, &cfg, 2)
	_, told = f.table.target(s.server, sub.key)
	require.False(t, told, "what the old bound read made is held back once the policy changed")
	once.Do(func() { close(hold) })
	require.Equal(t, sub.key, f.next(t))
	old.updated()
	require.Zero(t, f.sentCount(), "and what its watch reports meanwhile is ignored, whether it waits for its place or not")
	require.Equal(t, 0, f.clock.Started())

	require.Same(t, sub, f.nextReadmission(t))
	require.NoError(t, f.table.restart(t.Context(), sub, 2, newRecordedWatch(host).start))
	require.Equal(t, 1, f.clock.Armed(), "it is told through the window that the send that was held back started")
	f.clock.Advance(resourceUpdateInterval)
	require.Equal(t, sub.key, f.next(t), "once, when it is admitted again")
	require.Zero(t, f.sentCount())
}

// withinPlaces says that the table holds no more places for the calls of watches than the caps allow, and that it holds want of
// them if want is not negative.
func (f *tableFixture) withinPlaces(t *testing.T, want int) {
	t.Helper()
	f.table.mu.Lock()
	defer f.table.mu.Unlock()
	places := 0
	for session, n := range f.table.watching {
		require.LessOrEqual(t, n, maxSessionProviderCalls, "a session holds no more places than its share: %p", session)
		places += n
	}
	require.LessOrEqual(t, places, maxProviderCalls)
	if want >= 0 {
		require.Equal(t, want, places)
	}
}

// holdHostEntries makes each of sessions sessions hold a subscription to each of its each entries of the host's, with watches that
// the test keeps. It answers the lists that serve them.
func (f *tableFixture) holdHostEntries(t *testing.T, sessions, each int) (providerLists, []*recordedWatch) {
	t.Helper()
	lists := providerLists{exact: map[string]string{}}
	var watches []*recordedWatch
	for i := range sessions {
		s := f.session(t)
		for j := range each {
			uri := fmt.Sprintf("omniview://context/%d-%d", i, j)
			lists.exact[uri] = ""
			watch := newRecordedWatch(uri)
			sub, _, err := f.hold(t, s, uri, source{provider: 0, entry: uri, plugin: ""}, watch)
			require.NoError(t, err)
			f.table.establish(sub)
			watches = append(watches, watch)
		}
	}
	return lists, watches
}

func TestSubscriptionsAdmittedAgainAtOnceStayWithinTheCapsAndNoneIsDropped(t *testing.T) {
	for _, c := range []struct {
		name                string
		sessions, each, now int
	}{
		{name: "the share of a session", sessions: 4, each: 25, now: 4 * maxSessionProviderCalls},
		{name: "the share of the relay", sessions: 25, each: 8, now: maxProviderCalls},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newTableFixture(t, nil)
			f.policy = 1
			lists, watches := f.holdHostEntries(t, c.sessions, c.each)
			total := len(watches)
			cfg := DefaultConfig("token")
			served := func(uri string) (source, bool) { return source{provider: 0, entry: uri, plugin: ""}, true }
			f.table.revalidate(served, &lists, &cfg, 2)
			for _, watch := range watches {
				watch.waitStopped(t) // Every subscription gave up its watch, and waits for its turn.
			}

			handed := map[string]bool{}
			receive := func() *subscription {
				sub := f.nextReadmission(t)
				require.False(t, handed[sub.uri], "a subscription is admitted again once: %s", sub.uri)
				handed[sub.uri] = true
				return sub
			}
			admit := func(sub *subscription) {
				require.NoError(t, f.table.restart(t.Context(), sub, 2, newRecordedWatch(sub.uri).start))
			}
			first := make([]*subscription, c.now)
			for i := range first {
				first[i] = receive()
			}
			f.withinPlaces(t, c.now) // The caps allow this many calls at once, and no more subscription has its turn.
			for _, sub := range first {
				admit(sub)
				f.withinPlaces(t, -1)
			}
			for len(handed) < total { // The ones that waited get their turn as places are given back.
				sub := receive()
				f.withinPlaces(t, -1)
				admit(sub)
			}
			f.table.sends.Wait()
			require.Len(t, f.sent, total, "each subscription is told once, to read again")
			f.table.mu.Lock()
			defer f.table.mu.Unlock()
			for _, sub := range f.table.byKey {
				require.False(t, sub.readmitting, sub.uri)
				require.Equal(t, uint64(2), sub.policy, sub.uri)
			}
		})
	}
}

func TestSubscriptionsAnEntryThatEndsWhileItsWatchStartsIsStoppedByTheCallThatStartedIt(t *testing.T) {
	f := newTableFixture(t, nil)
	const uri = "omniview://plugins/fixture-plugin/doc"
	s := f.session(t)
	watch := newRecordedWatch(uri)
	watch.block = make(chan struct{})
	var err error
	var done sync.WaitGroup
	done.Go(func() { _, _, err = f.hold(t, s, uri, testSource(), watch) })
	<-watch.begun
	cfg := DefaultConfig("token")
	cfg.PluginEnabled = map[string]bool{fixturePlugin: false}
	f.table.revalidate(func(string) (source, bool) { return testSource(), true }, &providerLists{exact: map[string]string{uri: fixturePlugin}}, &cfg, 0)
	close(watch.block)
	done.Wait()
	require.ErrorIs(t, err, errAuthority)
	watch.waitStopped(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
}

func TestSubscriptionsCloseEndsEveryWatchAndEveryTimer(t *testing.T) {
	f := newTableFixture(t, nil)
	first, second := f.session(t), f.session(t)
	var watches []*recordedWatch
	for i, s := range []*tableSession{first, first, second} {
		watch, _ := f.subscribe(t, s, fmt.Sprintf("omniview://context/%d", i))
		watch.updated()
		f.next(t)
		watch.updated()
		watches = append(watches, watch)
	}
	require.Equal(t, 3, f.clock.Armed())

	f.table.close()
	for _, watch := range watches {
		watch.waitStopped(t)
	}
	require.Zero(t, f.clock.Armed(), "no timer outlives the table")
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
	_, _, err := f.hold(t, second, "omniview://context/late", testSource(), newRecordedWatch("omniview://context/late"))
	require.ErrorIs(t, err, errAuthority, "a closed table holds no new subscription")
}

func TestSubscriptionsCloseGivesUpOnAProviderThatDoesNotReturnAndCountsIt(t *testing.T) {
	f := newTableFixture(t, nil)
	s := f.session(t)
	watch := newRecordedWatch("omniview://context/a")
	watch.cancelBlock = make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(watch.cancelBlock) }) })
	_, _, err := f.hold(t, s, watch.uri, testSource(), watch)
	require.NoError(t, err)

	closed := make(chan struct{})
	go func() {
		f.table.close()
		close(closed)
	}()
	watch.waitStopped(t) // The provider's function that stops the watch is called, and does not return.
	waitUntil(t, "the table waits for the provider with a timer of the clock", func() bool { return f.clock.Armed() == 1 })
	select {
	case <-closed:
		t.Fatal("the table returned before the provider's code did, or the time ran out")
	default:
	}
	f.clock.Advance(f.table.closeTimeout)
	require.Equal(t, 1, <-f.abandoned, "what the table gave up waiting for is counted")
	select {
	case <-closed:
	case <-time.After(eventTimeout):
		t.Fatal("the table never gave up")
	}
	once.Do(func() { close(watch.cancelBlock) })
	waitIdle(t, f.table)
}

func TestSubscriptionsOutstandingCallsOfAProvidersCodeAreBoundedAndEndWhenTheyReturn(t *testing.T) {
	f := newTableFixture(t, nil)
	block := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(block) }) })
	var stuck []*recordedWatch
	for i := range maxProviderCalls {
		stuck = append(stuck, f.stick(t, f.session(t), fmt.Sprintf("omniview://context/stuck-%d", i), block))
	}
	total, _, _ := f.held()
	require.Zero(t, total, "the subscriptions whose watch did not return hold nothing")

	s := f.session(t)
	refused := newRecordedWatch("omniview://context/refused")
	_, _, err := f.hold(t, s, refused.uri, testSource(), refused)
	require.ErrorIs(t, err, ErrUnavailable, "a provider that holds this many calls is asked for no more")
	require.False(t, refused.wasStarted(), "the provider was not called")
	f.table.mu.Lock()
	calls := f.table.calls
	f.table.mu.Unlock()
	require.Equal(t, maxProviderCalls, calls)

	once.Do(func() { close(block) })
	for _, watch := range stuck {
		watch.waitStopped(t) // A watch that returns late is stopped as it comes.
	}
	waitIdle(t, f.table)
	_, _, err = f.hold(t, s, refused.uri, testSource(), newRecordedWatch(refused.uri))
	require.NoError(t, err, "the provider is asked again once its calls returned")
}

func TestSubscriptionsAWatchThatPanicsOrCannotBeStoppedIsReportedAndTheTableGoesOn(t *testing.T) {
	f := newTableFixture(t, nil)
	s := f.session(t)
	watch := newRecordedWatch("omniview://context/a")
	watch.panics = true
	_, _, err := f.hold(t, s, watch.uri, testSource(), watch)
	var panicked *providerPanicError
	require.ErrorAs(t, err, &panicked)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions}, "a watch that panics holds no subscription")

	stopsBadly := newRecordedWatch("omniview://context/b")
	stopsBadly.cancelPanics = true
	_, _, err = f.hold(t, s, stopsBadly.uri, testSource(), stopsBadly)
	require.NoError(t, err)
	f.leave(s, stopsBadly.uri)()
	stopsBadly.waitStopped(t)
	require.ErrorAs(t, <-f.faults, &panicked)
	f.subscribe(t, s, "omniview://context/c")
}

func TestSubscriptionsASessionThatIsRevokedIsToldNothingBeforeItsSubscriptionsAreGivenUp(t *testing.T) {
	hold, entered := make(chan struct{}), make(chan struct{}, 4)
	var once sync.Once
	f := newTableFixture(t, func(string) {
		entered <- struct{}{}
		<-hold
	})
	t.Cleanup(func() { once.Do(func() { close(hold) }) }) // Runs before the table's close, which waits for the send.
	const uri = "omniview://context/a"
	life := newRevocableContext()
	t.Cleanup(life.announce)
	s := &tableSession{server: new(mcp.ServerSession), owner: &authoritySession{id: "revoked", epoch: 0, ctx: life, cancel: func() {}}, end: life.announce}
	watch, sub := f.subscribe(t, s, uri)
	watch.updated()
	<-entered // A send is under way: the server is about to ask who the notification is for.
	_, told := f.table.target(s.server, sub.key)
	require.True(t, told, "a session that lives is told")

	life.revoke() // The authority cancelled the session; the goroutine that gives up its subscriptions has not run.
	_, told = f.table.target(s.server, sub.key)
	require.False(t, told, "a notification for a session that was revoked is held back, whenever its subscriptions are given up")
	once.Do(func() { close(hold) })
	require.Equal(t, sub.key, f.next(t))
	f.clock.Advance(resourceUpdateInterval)
	watch.updated()
	require.Zero(t, f.sentCount(), "and none is started")

	life.announce()
	watch.waitStopped(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
}

func TestSubscriptionsAKeyThatASessionGaveUpIsNotGivenBackToItUntilTheServerForgotIt(t *testing.T) {
	f := newTableFixture(t, nil)
	s := f.session(t)
	_, given := f.subscribe(t, s, "omniview://context/x")
	forgotten := f.leave(s, "omniview://context/x")
	// The server forgets what the session held under the key after the handler of the unsubscribe returns. The session may ask for
	// another subscription meanwhile: the server would record it under the key, and then forget it.
	_, other := f.subscribe(t, s, "omniview://context/y")
	require.NotEqual(t, given.key, other.key, "the key of a subscription that the session gave up is not the key of its next")
	forgotten()
	_, again := f.subscribe(t, s, "omniview://context/z")
	require.Equal(t, given.key, again.key, "the key is in the set again once the server forgot it")
}

func TestSubscriptionsATimerThatFiresLateDoesNotUndoTheOneThatReplacedIt(t *testing.T) {
	hold, entered := make(chan struct{}), make(chan struct{}, 1)
	var sends atomic.Int32
	var once sync.Once
	f := newTableFixture(t, func(string) {
		if sends.Add(1) == 2 {
			entered <- struct{}{}
			<-hold
		}
	})
	t.Cleanup(func() { once.Do(func() { close(hold) }) }) // Runs before the table's close, which waits for the send.
	watch, sub := f.subscribe(t, f.session(t), "omniview://context/a")
	watch.updated()
	require.Equal(t, sub.key, f.next(t))
	watch.updated() // Inside the interval: the change waits on a timer.
	require.Equal(t, 1, f.clock.Armed())
	late := f.clock.Expire(0) // The timer expired, and its function waits for the lock of the table.

	watch.updated() // The interval is over: this is told at once, and the timer that expired is of no use.
	<-entered
	watch.updated() // Another change comes while it is told.
	once.Do(func() { close(hold) })
	require.Equal(t, sub.key, f.next(t))
	require.Equal(t, 1, f.clock.Armed(), "the change that came meanwhile waits on a new timer")

	late()
	require.Equal(t, 1, f.clock.Armed(), "a timer that fires late neither takes the handle of the one that replaced it nor arms another")
	f.clock.Advance(resourceUpdateInterval)
	require.Equal(t, sub.key, f.next(t))
	watch.updated()
	require.Equal(t, 1, f.clock.Armed())
	f.table.close()
	require.Zero(t, f.clock.Armed(), "no timer outlives the table")
}

func TestSubscriptionsOneSessionCannotHoldMoreThanItsShareOfTheProvidersCalls(t *testing.T) {
	f := newTableFixture(t, nil)
	block := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(block) }) })
	a, b := f.session(t), f.session(t)
	var stuck []*recordedWatch
	for i := range maxSessionProviderCalls {
		stuck = append(stuck, f.stick(t, a, fmt.Sprintf("omniview://context/stuck-%d", i), block))
	}
	refused := newRecordedWatch("omniview://context/refused")
	_, _, err := f.hold(t, a, refused.uri, testSource(), refused)
	require.ErrorIs(t, err, ErrUnavailable, "a session whose calls have not returned is asked for no more")
	require.False(t, refused.wasStarted(), "the provider was not called")
	other := newRecordedWatch("omniview://context/other")
	_, _, err = f.hold(t, b, other.uri, testSource(), other)
	require.NoError(t, err, "what one session holds is none of another's")

	once.Do(func() { close(block) })
	for _, watch := range stuck {
		watch.waitStopped(t)
	}
	waitIdle(t, f.table)
	_, _, err = f.hold(t, a, refused.uri, testSource(), newRecordedWatch(refused.uri))
	require.NoError(t, err, "the session is asked again once its calls returned")
}

// ---- routing and the requests of a client ----

func TestSubscriptionsRoutingIsTheSDKs(t *testing.T) {
	templates := []string{
		"omniview://skills/fixture-plugin/{name}",
		"omniview://skills/fixture-plugin/{kind}/{name}",
		"omniview://skills/{plugin}-{name}",
		"omniview://plugins/{id}/instructions",
	}
	uris := []string{
		"omniview://skills/fixture-plugin/crashloop", "omniview://skills/fixture-plugin/a/b", "omniview://skills/fixture-plugin/",
		"omniview://skills/fixture-plugin/%41", "omniview://skills/fixture-plugin/%zz", "omniview://skills/fixture-plugin/a b",
		"omniview://skills/fixture-plugin/a?b", "omniview://skills/fixture-plugin/a#b", "omniview://skills/fixture-plugin/a:b",
		"omniview://skills/fixture-plugin/é", "omniview://skills/x-y", "omniview://skills/x-y-z", "omniview://skills/-",
		"omniview://plugins/p/instructions", "omniview://plugins/p/q/instructions", "omniview://plugins//instructions",
		"omniview://skills/fixture-plugin/a/b/c",
	}
	wider := 0
	for _, template := range templates {
		var routed atomic.Bool
		server := mcp.NewServer(&mcp.Implementation{Name: "sdk", Version: "0"}, nil)
		server.AddResourceTemplate(&mcp.ResourceTemplate{URITemplate: template, Name: "template"}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			routed.Store(true)
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, Text: "content"}}}, nil
		})
		clientTransport, serverTransport := mcp.NewInMemoryTransports()
		serverSession, err := server.Connect(t.Context(), serverTransport, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = serverSession.Close() })
		client, err := mcp.NewClient(&mcp.Implementation{Name: "sdk-client", Version: "0"}, nil).Connect(t.Context(), clientTransport, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		route := sdkRoute(template)
		require.NotNil(t, route)
		for _, uri := range uris {
			routed.Store(false)
			_, _ = client.ReadResource(t.Context(), readParams(uri))
			require.Equal(t, routed.Load(), route.MatchString(uri), "%s against %s: the relay decides which entry serves a URI as the SDK does", template, uri)
			if matchesPattern(uriPattern(template), uri) && !routed.Load() {
				wider++
			}
		}
	}
	require.NotZero(t, wider, "the wider reading of a template, which holds a URI to the policy, matches URIs that the SDK does not route")
}

func TestSubscriptionsAListenRequestIsBoundedBeforeTheServerDispatchesIt(t *testing.T) {
	f := newSubscriptionsFixture(t)
	var seen *mcp.SubscriptionsListenParams
	middleware := f.relay.subscriptionRequests()(func(_ context.Context, _ string, req mcp.Request) (mcp.Result, error) {
		seen, _ = req.GetParams().(*mcp.SubscriptionsListenParams)
		return nil, nil
	})
	listen := func(params *mcp.SubscriptionsListenParams) error {
		seen = nil
		_, err := middleware(t.Context(), listenMethod, &mcp.ServerRequest[*mcp.SubscriptionsListenParams]{Session: nil, Params: params})
		return err
	}
	uris := func(names ...string) *mcp.SubscriptionsListenParams {
		return &mcp.SubscriptionsListenParams{Notifications: &mcp.NotificationSubscriptions{ResourceSubscriptions: names}}
	}

	require.NoError(t, listen(uris(slices.Repeat([]string{fixtureContext}, 20000)...)))
	require.Equal(t, []string{fixtureContext}, seen.Notifications.ResourceSubscriptions, "a name that a request repeats is named once")
	require.NoError(t, listen(uris("a", "b", "a", "c", "b")))
	require.Equal(t, []string{"a", "b", "c"}, seen.Notifications.ResourceSubscriptions)
	distinct := make([]string, maxSessionSubscriptions+1)
	for i := range distinct {
		distinct[i] = fmt.Sprintf("omniview://context/%d", i)
	}
	require.NoError(t, listen(uris(distinct[:maxSessionSubscriptions]...)))
	err := listen(uris(distinct...))
	require.Nil(t, seen, "a request for more than a session may hold is not dispatched")
	var refused *jsonrpc.Error
	require.ErrorAs(t, err, &refused)
	require.EqualValues(t, jsonrpc.CodeInvalidParams, refused.Code)
	require.Equal(t, subscribeLimitSentence, refused.Message)
	require.NoError(t, listen(&mcp.SubscriptionsListenParams{}))
	require.NotNil(t, seen)
}

func TestSubscriptionsTheServerIsToldWhichSubscriptionItHolds(t *testing.T) {
	f := newSubscriptionsFixture(t)
	s := &tableSession{server: new(mcp.ServerSession)}
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	s.owner = &authoritySession{id: "held", epoch: 0, ctx: life, cancel: end}
	sub, created, err := f.relay.subs.reserve(s.server, s.owner, fixtureContext, testSource(), 0)
	require.NoError(t, err)
	require.True(t, created)
	require.NoError(t, f.relay.subs.start(t.Context(), sub, func(func()) (func(), error) { return func() {}, nil }))
	established := func() bool {
		f.relay.subs.mu.Lock()
		defer f.relay.subs.mu.Unlock()
		return sub.established
	}
	require.False(t, established())

	// The handler of the server holds the subscription in the scope of its request when it admits it, and the server records it
	// after the handler returns.
	handler := func(holds bool, answer error) mcp.MethodHandler {
		return func(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
			if scope, ok := ctx.Value(heldScopeKey{}).(*heldScope); ok && holds {
				scope.sub = sub
			}
			return nil, answer
		}
	}
	request := &mcp.ServerRequest[*mcp.SubscribeParams]{Session: s.server, Params: &mcp.SubscribeParams{URI: sub.key}}
	_, err = f.relay.subscriptionRequests()(handler(false, context.Canceled))(t.Context(), subscribeMethod, request)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, established(), "a subscription that the server did not record is not held")
	_, err = f.relay.subscriptionRequests()(handler(true, nil))(t.Context(), subscribeMethod, request)
	require.NoError(t, err)
	require.True(t, established())
}

func TestSubscriptionsAKeyThatIsGivenAgainDoesNotEstablishTheSubscriptionThatTakesIt(t *testing.T) {
	f := newTableFixture(t, nil)
	s := f.session(t)
	first := newRecordedWatch("omniview://context/x")
	given, _, err := f.hold(t, s, first.uri, testSource(), first) // The request that made it has not said that the server holds it.
	require.NoError(t, err)
	f.table.end(given) // It ends before: the key is in the set again.
	second := newRecordedWatch("omniview://context/y")
	second.nudges = 1 // Its watch reported a change before the server holds it.
	taken, _, err := f.hold(t, s, second.uri, testSource(), second)
	require.NoError(t, err)
	require.Equal(t, given.key, taken.key)

	f.table.establish(given) // The request of the first says that the server holds what it held.
	require.Zero(t, f.sentCount(), "the server does not hold the second yet: what its watch reported would be sent to no one")
	f.table.establish(taken)
	require.Equal(t, taken.key, f.next(t))
}

// ---- the relay ----

func TestSubscriptionsAreAdvertisedOnlyWhenAProviderCanWatch(t *testing.T) {
	plain := func() ResourceProvider {
		return newFakeResources(ResourceSpec{Area: AreaChecks, Plugin: ident.HostPlugin, URI: "omniview://checks/summary", Name: "summary", MIMEType: "text/plain"})
	}
	cases := []struct {
		name      string
		resources []ResourceProvider
		want      string
		// subscribes says that the server takes a subscription to the context resource, which the fixture's watcher serves.
		subscribes bool
	}{
		{name: "no provider", want: `{"logging":{},"tools":{"listChanged":true}}`},
		{name: "a provider that cannot watch", resources: []ResourceProvider{newFakeResources(fixtureResources()...)},
			want: `{"logging":{},"resources":{"listChanged":true},"tools":{"listChanged":true}}`},
		{name: "a watcher", resources: []ResourceProvider{newWatchedResources(fixtureResources()...)}, subscribes: true,
			want: `{"logging":{},"resources":{"listChanged":true,"subscribe":true},"tools":{"listChanged":true}}`},
		{name: "a watcher with none listed yet", resources: []ResourceProvider{newWatchedResources()},
			want: `{"logging":{},"resources":{"listChanged":true,"subscribe":true},"tools":{"listChanged":true}}`},
		{name: "one of two providers can watch", resources: []ResourceProvider{plain(), newWatchedResources(fixtureResources()...)}, subscribes: true,
			want: `{"logging":{},"resources":{"listChanged":true,"subscribe":true},"tools":{"listChanged":true}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarnessWith(t, func(o *Options) { o.Resources = c.resources })
			session := h.connect(t, nil)
			got, err := json.Marshal(session.InitializeResult().Capabilities)
			require.NoError(t, err)
			if len(c.resources) == 0 {
				require.Equal(t, c.want, string(got), "with no provider the answer is the one the relay gave before providers")
			} else {
				require.JSONEq(t, c.want, string(got))
			}
			err = session.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureContext})
			if c.subscribes {
				require.NoError(t, err)
				require.NoError(t, session.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: fixtureContext}))
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestSubscriptionsAResourceThatCannotBeWatchedIsRefusedWithAFixedSentence(t *testing.T) {
	const summary, hiddenDoc = "omniview://checks/summary", "omniview://checks/other-plugin-doc"
	plain := newFakeResources(
		ResourceSpec{Area: AreaChecks, Plugin: ident.HostPlugin, URI: summary, Name: "summary"},
		ResourceSpec{Area: AreaChecks, Plugin: otherPlugin, URI: hiddenDoc, Name: "doc"})
	f := newSubscriptionsFixture(t, func(o *Options) { o.Resources = append(o.Resources, plain) })
	c := f.connectWatching(t, "")

	err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: summary})
	code, message, _ := toldOf(t, err, summary)
	require.EqualValues(t, jsonrpc.CodeInvalidParams, code)
	require.Equal(t, subscribeUnwatchableSentence, message)

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, false))
	hiddenErr := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: hiddenDoc})
	neverErr := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: "omniview://checks/never-existed"})
	hiddenCode, hiddenMessage, hiddenData := toldOf(t, hiddenErr, hiddenDoc)
	neverCode, neverMessage, neverData := toldOf(t, neverErr, "omniview://checks/never-existed")
	require.Equal(t, [3]any{neverCode, neverMessage, neverData}, [3]any{hiddenCode, hiddenMessage, hiddenData},
		"what a person switched off is told as what does not exist, by a provider that cannot watch as well")
	f.watched.none(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
}

func TestSubscriptionsToldOncePerIntervalWithNoContent(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	require.Equal(t, fixtureContext, f.watched.next(t).uri)
	for range 50 {
		f.watched.touch(fixtureContext)
	}
	c.expect(t, fixtureContext)
	f.quiet(t, c)
	require.Equal(t, 1, f.clock.Armed(), "the changes of an interval wait on one timer")

	f.clock.Advance(resourceUpdateInterval)
	c.expect(t, fixtureContext)
	f.quiet(t, c)
	require.Zero(t, f.clock.Armed())
	f.clock.Advance(time.Hour)
	f.quiet(t, c)
	require.Equal(t, 1, f.clock.Started(), "no timer is armed unless a change waits")
}

func TestSubscriptionsAFloodingWatcherIsCoalescedWhateverTheNumberOfGoroutines(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	watch := f.watched.next(t)
	var flood sync.WaitGroup
	for range 8 {
		flood.Go(func() {
			for range 1000 {
				watch.updated()
			}
		})
	}
	flood.Wait()
	c.expect(t, fixtureContext)
	f.quiet(t, c)
	require.Equal(t, 1, f.clock.Armed())
	f.clock.Advance(resourceUpdateInterval)
	c.expect(t, fixtureContext)
	f.quiet(t, c)
	require.Zero(t, f.clock.Armed())
}

func TestSubscriptionsOnlyTheSessionsThatSubscribedAreToldOfTheURIsTheyAskedFor(t *testing.T) {
	f := newSubscriptionsFixture(t)
	a, b, bystander := f.connectWatching(t, ""), f.connectWatching(t, ""), f.connectWatching(t, "")
	a.subscribe(t, fixtureContext)
	f.watched.next(t)
	b.subscribe(t, fixtureInstructions)
	f.watched.next(t)

	for range 100 {
		f.watched.touch(fixtureInstructions)
	}
	b.expect(t, fixtureInstructions)
	f.watched.touch(fixtureContext)
	a.expect(t, fixtureContext)
	f.relay.subs.sends.Wait()
	require.Equal(t, 1, f.clock.Armed(), "what changes for another session neither delays nor advances this one: the flood of one URI waits on the timer of its subscription")
	for _, c := range []*watchingClient{a, b, bystander} {
		f.quiet(t, c)
	}
}

func TestSubscriptionsTwoSessionsOnOneURIAreToldEachByItsOwnWindow(t *testing.T) {
	f := newSubscriptionsFixture(t)
	a, b := f.connectWatching(t, ""), f.connectWatching(t, "")
	a.subscribe(t, fixtureContext)
	watchA := f.watched.next(t)
	watchA.updated()
	a.expect(t, fixtureContext)
	f.relay.subs.sends.Wait()
	watchA.updated() // A's second change waits for A's interval.
	require.Equal(t, 1, f.clock.Armed())

	b.subscribe(t, fixtureContext) // B subscribes after, and its watch is its own.
	watchB := f.watched.next(t)
	f.quiet(t, b)
	watchB.updated()
	b.expect(t, fixtureContext) // At once: nothing that A was told, or waits for, is in B's window.
	require.Equal(t, 1, f.clock.Started())
	f.clock.Advance(resourceUpdateInterval)
	a.expect(t, fixtureContext)
	f.quiet(t, a)
	f.quiet(t, b)
}

// asked is what a client was told, and what the audit holds, of a request.
type asked struct {
	err    error
	events []AuditEvent
}

func TestSubscriptionsAreAdmittedAsAReadIs(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	const never, neverTemplate, slashed = "omniview://plugins/never-existed/instructions", "omniview://skills/never-existed/crashloop", "omniview://skills/fixture-plugin/a/b"
	const skill = "omniview://skills/fixture-plugin/crashloop"
	ask := func(uri string) (asked, asked) {
		var read, subscribe asked
		f.audited()
		_, read.err = c.ReadResource(t.Context(), readParams(uri))
		read.events = f.audited()
		subscribe.err = c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: uri})
		subscribe.events = f.audited()
		return read, subscribe
	}
	// agree asks for a read and for a subscription, checks that they are admitted, told and audited alike, and answers what the
	// client was told of the subscription.
	agree := func(state, uri string) [3]any {
		read, subscribe := ask(uri)
		require.Equal(t, read.err == nil, subscribe.err == nil, "%s: %s", state, uri)
		require.Equal(t, outcomesOf(read.events), outcomesOf(subscribe.events), "%s: %s: the audit of a subscription is that of a read", state, uri)
		for i, event := range subscribe.events {
			require.Equal(t, string(ResourcesSubscribe), event.Operation)
			require.Equal(t, read.events[i].Tool, event.Tool, "%s: %s", state, uri)
			require.Equal(t, read.events[i].PluginID, event.PluginID, "%s: %s", state, uri)
		}
		if read.err == nil {
			return [3]any{nil, "", ""}
		}
		readCode, readMessage, readData := toldOf(t, read.err, uri)
		code, message, data := toldOf(t, subscribe.err, uri)
		require.Equal(t, [3]any{readCode, readMessage, readData}, [3]any{code, message, data}, "%s: %s: refused as a read is", state, uri)
		return [3]any{code, message, data}
	}

	for _, uri := range []string{fixtureContext, fixtureInstructions, skill} {
		require.Nil(t, agree("plugin on", uri)[0], uri)
	}
	require.NotNil(t, agree("plugin on", never)[0])
	require.NotNil(t, agree("plugin on", neverTemplate)[0])
	require.NotNil(t, agree("plugin on", slashed)[0], "an expression of a template does not stand for a text with a slash: the SDK does not route it to the entry, and a subscription is not admitted to what a read is not")
	require.Equal(t, 3, f.watched.liveWatches())
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{3, 3, 1}, [3]int{total, keys, sessions}, "the URIs that nothing serves leave no entry")

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, false))
	f.relay.subs.attempts.Wait()
	require.Equal(t, 1, f.stopped(t), "switching a plugin off ends the subscriptions to its content, and the host's own entry is admitted again, with a watch of its own")
	total, keys, sessions = f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, keys, sessions})
	neverTold := agree("plugin off", never)
	for _, uri := range []string{fixtureInstructions, skill} {
		require.Equal(t, neverTold, agree("plugin off", uri), "content a person switched off cannot be told from content that does not exist: %s", uri)
	}
	require.Nil(t, agree("plugin off", fixtureContext)[0], "the host's own content stays")
}

func TestSubscriptionsAreRefusedAsAReadIsBeforeTheProjectionCatchesUp(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	cfg := f.relay.authority.cfg.clone()
	cfg.PluginEnabled[fixturePlugin] = false
	f.relay.authority.UpdatePolicy(cfg) // The authority has the new document and the server still holds the resource.
	f.audited()
	err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureInstructions})
	code, message, _ := toldOf(t, err, fixtureInstructions)
	require.EqualValues(t, jsonrpc.CodeInvalidParams, code)
	require.Equal(t, "Resource not found", message)
	events := f.audited()
	require.Equal(t, []string{auditRefused}, outcomesOf(events))
	require.Equal(t, string(ResourcesSubscribe), events[0].Operation)
	require.Equal(t, string(AreaPlugins), events[0].Tool)
	require.Equal(t, fixturePlugin, events[0].PluginID)
	f.watched.none(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
}

func TestSubscriptionsAreAdmittedAndRecordedInOneStep(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	const skill = "omniview://skills/fixture-plugin/crashloop"
	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, false))
	entered, gate := make(chan struct{}), make(chan struct{})
	var once, release sync.Once
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	// The request is labelled for the audit as it comes and admitted by the authority. Hold it there: the entry that serves the URI
	// was found, and the subscription is not recorded.
	f.relay.authority.SetAudit(func(event AuditEvent) {
		if event.Operation == string(ResourcesSubscribe) && event.Outcome == auditAdmitted {
			once.Do(func() { close(entered) })
			<-gate
		}
		f.events <- event
	})
	errs := make(chan error, 1)
	go func() { errs <- c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: skill}) }()
	<-entered
	// The lists change meanwhile: a template of a plugin that is off overlaps the one that serves the URI, and nothing serves it now.
	f.watched.set(append(fixtureResources(), ResourceSpec{Area: AreaSkills, Plugin: otherPlugin, URITemplate: "omniview://skills/{plugin}/crashloop", Name: "other"})...)
	f.refreshed()
	_, _, listed := f.relay.servedBy(skill)
	require.False(t, listed, "nothing serves the URI now")
	release.Do(func() { close(gate) })
	require.Error(t, <-errs, "what the lists say when the subscription is recorded decides, not what they said when the request came")
	f.watched.none(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
}

func TestSubscriptionsThatAreRefusedLeaveNoEntry(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	for i := range maxSessionSubscriptions {
		c.subscribe(t, fmt.Sprintf("omniview://skills/fixture-plugin/n-%d", i))
	}
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{maxSessionSubscriptions, maxSessionSubscriptions, 1}, [3]int{total, keys, sessions})
	for range maxSessionSubscriptions {
		f.watched.next(t)
	}
	f.watched.none(t)

	for name, refused := range map[string]struct {
		uri      string
		sentence string
	}{
		"one over the bound of the session": {"omniview://skills/fixture-plugin/over", subscribeLimitSentence},
		"a URI that is too long":            {"omniview://skills/fixture-plugin/" + strings.Repeat("x", maxSubscribedURIBytes), subscribeURITooLongSentence},
	} {
		err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: refused.uri})
		code, message, _ := toldOf(t, err, refused.uri)
		require.EqualValues(t, jsonrpc.CodeInvalidParams, code, name)
		require.Equal(t, refused.sentence, message, name)
	}
	f.watched.none(t)
	total, keys, sessions = f.held()
	require.Equal(t, [3]int{maxSessionSubscriptions, maxSessionSubscriptions, 1}, [3]int{total, keys, sessions}, "a refused subscription is not held")
	require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: "omniview://skills/fixture-plugin/n-0"}))
	c.subscribe(t, "omniview://skills/fixture-plugin/over")
	f.watched.next(t)
}

func TestSubscriptionsAreGivenUpByTheClientAndNeedNoAdmission(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	f.audited()
	c.subscribe(t, fixtureContext)
	first := f.watched.next(t)
	subscribed := f.audited()
	require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: fixtureContext}))
	first.wait(t)
	given := f.audited()
	require.Equal(t, []string{auditAdmitted, auditSucceeded}, outcomesOf(subscribed))
	require.Equal(t, []string{auditAdmitted, auditSucceeded}, outcomesOf(given))
	require.Equal(t, string(ResourcesUnsubscribe), given[0].Operation)
	require.Equal(t, string(AreaContext), given[0].Tool)
	f.watched.touch(fixtureContext)
	f.quiet(t, c)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, false))
	for _, uri := range []string{fixtureContext, "omniview://context/never-existed", fixtureInstructions} {
		require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: uri}), "giving up what is not held, or what is hidden, is no error: %s", uri)
	}
	c.subscribe(t, fixtureContext)
	require.NotSame(t, first, f.watched.next(t), "a client that subscribes again gets a watch of its own")
}

func TestSubscriptionsAnUnsubscribeThatTheServerHasNotFinishedDoesNotTakeAwayANewSubscription(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureInstructions)
	first := f.watched.next(t)
	entered, gate := make(chan struct{}), make(chan struct{})
	var once, release sync.Once
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	// The unsubscribe gives its subscription up first, and the server forgets what the session held under the key when the handler
	// returns. Hold the request where it is audited, between the two.
	f.relay.authority.SetAudit(func(event AuditEvent) {
		if event.Operation == string(ResourcesUnsubscribe) && event.Outcome == auditAdmitted {
			once.Do(func() { close(entered) })
			<-gate
		}
		f.events <- event
	})
	unsubscribed := make(chan error, 1)
	go func() { unsubscribed <- c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: fixtureInstructions}) }()
	<-entered
	c.subscribe(t, fixtureContext) // The same session asks for another subscription meanwhile.
	second := f.watched.next(t)
	release.Do(func() { close(gate) })
	require.NoError(t, <-unsubscribed)
	first.wait(t)

	second.updated()
	c.expect(t, fixtureContext)
}

// TestSubscriptionsAnEntryOfTheHostIsAdmittedAgainWhenThePolicyChanges tests an entry of the host's that serves the content of a
// plugin (the context resource, here): the relay cannot tell what its provider may report, so when the policy changes the
// subscription is admitted again, with the bound read of the policy of then, and the client is told once to read again.
func TestSubscriptionsAnEntryOfTheHostIsAdmittedAgainWhenThePolicyChanges(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	first := f.watched.next(t)
	f.quiet(t, c)

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, false))
	second := f.watched.next(t) // Admitted again: the watch that the provider is given the bound read of the policy of now.
	first.wait(t)
	require.Greater(t, second.call.policy, first.call.policy)
	c.expect(t, fixtureContext) // The content may be other than what the client has: told once.
	f.quiet(t, c)
	first.updated() // A watch that was stopped reports nothing.
	f.quiet(t, c)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, keys, sessions})

	second.updated() // What changes after is told as ever, once the interval of the notification that was just sent ends.
	f.quiet(t, c)
	require.Equal(t, 1, f.clock.Armed())
	f.clock.Advance(resourceUpdateInterval)
	c.expect(t, fixtureContext)
	f.quiet(t, c)
}

func TestSubscriptionsASecondPolicyChangeWhileASubscriptionIsAdmittedAgainAdmitsItAgainAndEndsNothing(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	f.watched.next(t)
	f.quiet(t, c)

	entered, gate := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(gate) }) })
	f.watched.watchHook = func(string, func()) {
		if calls.Add(1) == 1 {
			close(entered)
			<-gate
		}
	}
	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, false)) // The watch of the first admission again waits in its provider.
	<-entered
	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, true)) // The policy changes again: that watch's bound read is cancelled.
	release.Do(func() { close(gate) })
	f.relay.subs.attempts.Wait()

	require.Equal(t, 1, f.stopped(t), "the watch of the last admission is the one that is live, and the late one was stopped")
	var live *fakeWatch
	for range 2 { // The one that the first admission started late, and the one that the last started.
		if watch := f.watched.next(t); !watch.isStopped() {
			live = watch
		}
	}
	require.NotNil(t, live)
	require.Equal(t, f.relay.authority.policyRevision(), live.call.policy, "its bound read is the policy of now")
	c.expect(t, fixtureContext) // Told once, to read again.
	f.quiet(t, c)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, keys, sessions})
}

// TestSubscriptionsAnEntryOfAPluginIsAdmittedAgainWhenAConnectionIsBlocked tests an entry of a plugin whose provider asks the bound
// read what it may report of a connection: the plugin stays on when the connection is blocked, so the relay's own check passes.
func TestSubscriptionsAnEntryOfAPluginIsAdmittedAgainWhenAConnectionIsBlocked(t *testing.T) {
	f := newSubscriptionsFixture(t)
	const connection = "connection-1"
	f.watched.refuse = func(call BoundRead, uri string) error {
		if uri == fixtureInstructions && !call.Sees(fixturePlugin, connection) {
			return ErrNotFound
		}
		return nil
	}
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureInstructions)
	first := f.watched.next(t)
	require.True(t, first.call.Sees(fixturePlugin, connection), "the connection is allowed")
	f.quiet(t, c)

	require.NoError(t, f.service.SetConnectionAccess(f.settingsCtx, fixturePlugin, "", connection, actions.AccessBlocked))
	first.wait(t) // Its bound read no longer says what the policy says: the subscription is admitted again, and its provider refuses.
	f.relay.subs.attempts.Wait()
	first.updated()
	f.quiet(t, c) // The client is told nothing, and the changes of the connection are not told.
	f.watched.none(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
}

// TestSubscriptionsAnEntryIsAdmittedAgainWhenAConnectionIsBlockedThroughAFormerID tests the block that a view of the
// connections brings: the connection states the id that the person blocked as one that it had before. That view is no new
// revision of the policy, and the watch holds a bound read of the view before it.
func TestSubscriptionsAnEntryIsAdmittedAgainWhenAConnectionIsBlockedThroughAFormerID(t *testing.T) {
	const before, now = "connection-before", "connection-now"
	listed := func(former ...string) idView {
		return viewOf(map[string][]resource.ConnectionIdentity{fixturePlugin: {{ID: now, Stated: true, FormerIDs: former}}})
	}
	f := newSubscriptionsFixture(t)
	f.watched.refuse = func(call BoundRead, uri string) error {
		if uri == fixtureInstructions && !call.Sees(fixturePlugin, now) {
			return ErrNotFound
		}
		return nil
	}
	require.NoError(t, f.service.SetConnectionAccess(f.settingsCtx, fixturePlugin, "", before, actions.AccessBlocked))
	rediscover(f.relay) // So that nothing reads the connections of the host again after the views below.
	f.relay.takeView(listed())
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureInstructions)
	first := f.watched.next(t)
	require.True(t, first.call.Sees(fixturePlugin, now), "nothing says yet that the block is this connection's")
	f.quiet(t, c)

	f.relay.takeView(listed(before))

	first.wait(t)
	f.relay.subs.attempts.Wait()
	first.updated()
	f.quiet(t, c) // The client is told nothing, and the changes of the connection are not told.
	f.watched.none(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
}

// TestSubscriptionsAnEntryIsAdmittedAgainWhenAViewOfTheConnectionsGivesAnAnswerBack tests a connection that is listed
// from now on: before, it took the block of an id that is listed by nobody, and listed it takes none. The view is no new
// revision of the policy and takes nothing away.
func TestSubscriptionsAnEntryIsAdmittedAgainWhenAViewOfTheConnectionsGivesAnAnswerBack(t *testing.T) {
	const gone, now, other = "connection-gone", "connection-now", "connection-other"
	listed := func(ids ...string) idView {
		var connections []resource.ConnectionIdentity
		for _, id := range ids {
			connections = append(connections, resource.ConnectionIdentity{ID: id, Stated: true})
		}
		return viewOf(map[string][]resource.ConnectionIdentity{fixturePlugin: connections})
	}
	f := newSubscriptionsFixture(t)
	require.NoError(t, f.service.SetConnectionAccess(f.settingsCtx, fixturePlugin, "", gone, actions.AccessBlocked))
	rediscover(f.relay) // So that nothing reads the connections of the host again after the views below.
	f.relay.takeView(listed(other))
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureInstructions)
	first := f.watched.next(t)
	require.False(t, first.call.Sees(fixturePlugin, now), "an id that is not listed takes the block of one that is gone")
	f.quiet(t, c)

	f.relay.takeView(listed(other, now))

	first.wait(t)
	second := f.watched.next(t)
	require.True(t, second.call.Sees(fixturePlugin, now))
	c.expect(t, fixtureInstructions) // Told once, to read again.
	f.quiet(t, c)
}

// TestSubscriptionsAnEntryOfTheHostThatItsProviderRefusesEndsWhenThePolicyChanges tests the entry of the host's that serves the
// content of a plugin, whose provider asks the bound read that it is given: when the plugin is switched off the subscription is
// admitted again and refused, and the client is told nothing.
func TestSubscriptionsAnEntryOfTheHostThatItsProviderRefusesEndsWhenThePolicyChanges(t *testing.T) {
	f := newSubscriptionsFixture(t)
	f.watched.refuse = func(call BoundRead, _ string) error {
		if !call.PluginContent(fixturePlugin) {
			return ErrNotFound
		}
		return nil
	}
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	first := f.watched.next(t)
	f.quiet(t, c)

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, false))
	first.wait(t)
	f.relay.subs.attempts.Wait()
	first.updated()
	f.quiet(t, c) // Nothing was told: not that it ended, and not what its old watch reported.
	f.watched.none(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})

	// A client that subscribes while the plugin is off is refused as a read is: the content is not found.
	hidden := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureContext})
	never := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: "omniview://context/never-existed"})
	hiddenCode, hiddenMessage, hiddenData := toldOf(t, hidden, fixtureContext)
	neverCode, neverMessage, neverData := toldOf(t, never, "omniview://context/never-existed")
	require.Equal(t, [3]any{neverCode, neverMessage, neverData}, [3]any{hiddenCode, hiddenMessage, hiddenData})
	f.watched.none(t)
}

func TestSubscriptionsAPolicyChangeEndsWhatAReadWouldRefuse(t *testing.T) {
	f := newSubscriptionsFixture(t)
	a, b := f.connectWatching(t, ""), f.connectWatching(t, "")
	a.subscribe(t, fixtureInstructions)
	instructions := f.watched.next(t)

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, false))
	readmitted := f.watched.next(t) // A change of the policy that touches neither the plugin nor the URI admits its entry again.
	instructions.wait(t)
	a.expect(t, fixtureInstructions) // The client is told once, to read again.
	f.quiet(t, a)
	require.Equal(t, 1, f.stopped(t))
	f.clock.Advance(resourceUpdateInterval) // The interval of that notification ends.
	f.watched.touch(fixtureInstructions)
	a.expect(t, fixtureInstructions)
	f.quiet(t, a)

	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, false))
	readmitted.wait(t)
	require.Zero(t, f.stopped(t))
	require.Zero(t, f.clock.Started(), "no change waited for an interval, and the subscription that ended arms no timer")
	readmitted.updated() // A provider that kept the function: the subscription is over.
	require.Zero(t, f.clock.Started())
	f.quiet(t, a)

	// The plugin is on again. The session that subscribed before is not told: its subscription ended. The one that subscribes now is,
	// though the server still holds the first one under a key of its own for the URI.
	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, fixturePlugin, true))
	b.subscribe(t, fixtureInstructions)
	second := f.watched.next(t)
	require.NotSame(t, readmitted, second)
	readmitted.updated()
	second.updated()
	b.expect(t, fixtureInstructions)
	f.quiet(t, b)
	f.quiet(t, a)
}

func TestSubscriptionsEndWhenTheListNoLongerServesTheURI(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureInstructions)
	instructions := f.watched.next(t)
	c.subscribe(t, fixtureContext)
	hostOwn := f.watched.next(t)

	f.watched.set(fixtureResources()[0])
	f.refreshed()
	instructions.wait(t)
	require.False(t, hostOwn.isStopped())
	instructions.updated()
	f.quiet(t, c)
}

func TestSubscriptionsEndWhenAnotherEntryServesTheURI(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureInstructions) // The entry of fixture-plugin serves it.
	old := f.watched.next(t)

	// The entry goes, and a template of a plugin that is on serves the same URI now: the URI is admitted still, and what the old
	// watch watched is not what serves it.
	f.watched.set(fixtureResources()[0], ResourceSpec{Area: AreaPlugins, Plugin: otherPlugin, URITemplate: "omniview://plugins/{id}/instructions", Name: "instructions"})
	f.refreshed()
	_, _, listed := f.relay.servedBy(fixtureInstructions)
	require.True(t, listed, "another entry serves the URI and a read of it is admitted")
	old.wait(t)
	total, _, _ := f.held()
	require.Zero(t, total)
	old.updated()
	f.quiet(t, c)

	c.subscribe(t, fixtureInstructions)
	f.watched.next(t)
}

// TestSubscriptionsGateHoldsBackWhatIsNotForASession tests the last place that decides who is told. The server keeps its own list
// of the sessions that it holds under a key and sends to all of them, a session whose subscription the relay ended included.
func TestSubscriptionsGateHoldsBackWhatIsNotForASession(t *testing.T) {
	f := newSubscriptionsFixture(t)
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	f.relay.subs.notify = func(string) { <-release } // A send that is under way: the sends of this test are held where they ask the server.
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	owner := &authoritySession{id: "gate", epoch: 0, ctx: life, cancel: end}
	session, other := new(mcp.ServerSession), new(mcp.ServerSession)
	sending, _, err := f.relay.holdSubscription(t.Context(), BoundRead{}, session, owner, fixtureInstructions)
	require.NoError(t, err)
	waiting, _, err := f.relay.holdSubscription(t.Context(), BoundRead{}, session, owner, fixtureContext)
	require.NoError(t, err)
	f.relay.subs.establish(sending)
	f.relay.subs.establish(waiting)
	watch := f.watched.next(t)
	require.Equal(t, fixtureInstructions, watch.uri)
	watch.updated() // The subscription to the instructions is sending; the one to the context was never told to.

	var passed []*mcp.ResourceUpdatedNotificationParams
	gate := f.relay.gateResourceUpdates()(func(_ context.Context, _ string, req mcp.Request) (mcp.Result, error) {
		if params, ok := req.GetParams().(*mcp.ResourceUpdatedNotificationParams); ok {
			passed = append(passed, params)
		}
		return nil, nil
	})
	send := func(to *mcp.ServerSession, method, key string) {
		t.Helper()
		params := new(mcp.ResourceUpdatedNotificationParams)
		params.URI = key
		result, sendErr := gate(t.Context(), method, &mcp.ServerRequest[*mcp.ResourceUpdatedNotificationParams]{Session: to, Params: params})
		require.NoError(t, sendErr)
		require.Nil(t, result)
	}
	send(session, resourceUpdatedMethod, sending.key)
	require.Len(t, passed, 1)
	require.Equal(t, fixtureInstructions, passed[0].URI, "the client is told the URI that it subscribed to, not the key that the server holds")
	passed = nil
	send(other, resourceUpdatedMethod, sending.key)      // A session that did not subscribe.
	send(session, resourceUpdatedMethod, waiting.key)    // A subscription that is not sending: the server sends to what it holds under a key.
	send(session, resourceUpdatedMethod, "not-a-key")    // A key that no subscription has.
	send(session, resourceUpdatedMethod, fixtureContext) // A URI that a client made up is not a key.
	require.Empty(t, passed)
	send(session, "notifications/message", fixtureContext)
	require.Len(t, passed, 1, "what is not a notification that a resource changed is none of the gate's")
	passed = nil

	// The policy of now decides as well: the plugin is off in the relay's document and the sweep has not run.
	f.relay.mu.Lock()
	f.relay.cfg.PluginEnabled = map[string]bool{fixturePlugin: false}
	f.relay.mu.Unlock()
	send(session, resourceUpdatedMethod, sending.key)
	require.Empty(t, passed, "a notification of content that the policy keeps from agents is held back, whoever subscribed")
	f.relay.mu.Lock()
	f.relay.cfg.PluginEnabled = map[string]bool{fixturePlugin: true}
	f.relay.mu.Unlock()
	send(session, resourceUpdatedMethod, sending.key)
	require.Len(t, passed, 1, "and it goes again when the policy admits it again: it was never given up")
}

func TestSubscriptionsAnAcknowledgementEstablishesOnlyTheSubscriptionsItNames(t *testing.T) {
	f := newSubscriptionsFixture(t)
	sent := make(chan string, 8)
	f.relay.subs.notify = func(key string) { sent <- key }
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	owner := &authoritySession{id: "ack", epoch: 0, ctx: life, cancel: end}
	session := new(mcp.ServerSession)
	named := f.hold(t, session, owner, fixtureContext)
	direct := f.hold(t, session, owner, fixtureInstructions)
	watches := map[string]*fakeWatch{}
	for range 2 {
		watch := f.watched.next(t)
		watches[watch.uri] = watch
	}
	receive := func() string {
		t.Helper()
		select {
		case key := <-sent:
			return key
		case <-time.After(eventTimeout):
			t.Fatal("nothing was sent")
			return ""
		}
	}
	watches[fixtureInstructions].updated() // The watch of a subscription that the server has not recorded yet reports a change.

	gate := f.relay.gateResourceUpdates()(func(context.Context, string, mcp.Request) (mcp.Result, error) { return nil, nil })
	ack := &mcp.ServerRequest[*mcp.SubscriptionsAcknowledgedParams]{Session: session, Params: &mcp.SubscriptionsAcknowledgedParams{
		Notifications: mcp.NotificationSubscriptions{ResourceSubscriptions: []string{fixtureContext}},
	}}
	_, err := gate(t.Context(), subscriptionsAckMethod, ack)
	require.NoError(t, err)
	f.relay.subs.sends.Wait()
	require.Empty(t, sent, "an acknowledgement is for the subscriptions that it names, and what the others reported is not told to no one")
	watches[fixtureContext].updated()
	require.Equal(t, named.key, receive())

	f.relay.subs.establish(direct)
	require.Equal(t, direct.key, receive(), "what the other subscription reported is told once the server recorded it")
}

func TestSubscriptionsAnEndedSubscriptionIsNotRevivedByThePolicyComingBack(t *testing.T) {
	f := newSubscriptionsFixture(t)
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	f.relay.subs.notify = func(string) { <-release }
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	owner := &authoritySession{id: "revived", epoch: 0, ctx: life, cancel: end}
	session := new(mcp.ServerSession)
	sub, _, err := f.relay.holdSubscription(t.Context(), BoundRead{}, session, owner, fixtureInstructions)
	require.NoError(t, err)
	f.relay.subs.establish(sub)
	f.watched.next(t).updated()

	// The plugin is switched off, and the projection that follows ends the subscription; the plugin is switched on again.
	f.relay.mu.Lock()
	f.relay.cfg.PluginEnabled = map[string]bool{fixturePlugin: false}
	f.relay.subs.revalidate(f.relay.servedSource, &f.relay.lists, &f.relay.cfg, f.relay.authority.policyRevision())
	f.relay.cfg.PluginEnabled = map[string]bool{fixturePlugin: true}
	f.relay.mu.Unlock()
	_, ok := f.relay.deliverable(session, sub.key)
	require.False(t, ok, "a grant that was revoked is not given back by the policy changing back")
}

func TestSubscriptionsTheGateDecidesInOneStepUnderTheRelaysLock(t *testing.T) {
	f := newSubscriptionsFixture(t)
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	f.relay.subs.notify = func(string) { <-release }
	life, end := context.WithCancel(context.Background())
	t.Cleanup(end)
	owner := &authoritySession{id: "step", epoch: 0, ctx: life, cancel: end}
	session := new(mcp.ServerSession)
	sub, _, err := f.relay.holdSubscription(t.Context(), BoundRead{}, session, owner, fixtureInstructions)
	require.NoError(t, err)
	f.relay.subs.establish(sub)
	f.watched.next(t).updated()

	// The gate asks the table about the subscription while it holds the relay's lock, which the sweep of the policy needs to end a
	// subscription: no sweep and no change of the policy comes between what it learns of the subscription and what it learns of the
	// policy. Hold the table, and see that the gate that waits for it already holds the relay's lock.
	f.relay.subs.mu.Lock()
	decided := make(chan bool, 1)
	go func() {
		_, ok := f.relay.deliverable(session, sub.key)
		decided <- ok
	}()
	waitUntil(t, "the gate holds the relay's lock while it waits for the table", func() bool {
		if f.relay.mu.TryLock() {
			f.relay.mu.Unlock()
			return false
		}
		return true
	})
	f.relay.subs.mu.Unlock()
	require.True(t, <-decided)
}

func TestSubscriptionsEndWithTheirSessionAndWithTheRelaysStop(t *testing.T) {
	f := newSubscriptionsFixture(t)
	a, b := f.connectWatching(t, ""), f.connectWatching(t, "")
	a.subscribe(t, fixtureContext)
	aWatch := f.watched.next(t)
	b.subscribe(t, fixtureContext)
	bWatch := f.watched.next(t)
	b.subscribe(t, fixtureInstructions)
	own := f.watched.next(t)
	f.watched.none(t)
	f.watched.touch(fixtureContext)
	f.relay.subs.sends.Wait()
	f.watched.touch(fixtureContext)
	require.Equal(t, 2, f.clock.Armed(), "each subscription waits on its own timer")

	require.NoError(t, a.Close())
	aWatch.wait(t)
	require.False(t, bWatch.isStopped(), "another session's subscription is its own")
	waitUntil(t, "the session that ended gave up its subscription", func() bool { total, _, _ := f.held(); return total == 2 })

	require.NoError(t, f.service.SetEnabled(f.settingsCtx, false))
	bWatch.wait(t)
	own.wait(t)
	f.relay.subs.attempts.Wait() // The admission again of the host's entry is refused: the relay is off.
	require.Zero(t, f.stopped(t))
	require.Zero(t, f.clock.Armed(), "stopping the relay stops the timers")
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
}

func TestSubscriptionsShutdownLeavesNothingRunning(t *testing.T) {
	f := newSubscriptionsFixture(t)
	var watches []*fakeWatch
	for _, uri := range []string{fixtureContext, fixtureInstructions, "omniview://skills/fixture-plugin/a"} {
		c := f.connectWatching(t, "")
		c.subscribe(t, uri)
		watches = append(watches, f.watched.next(t))
		f.watched.touch(uri)
		f.relay.subs.sends.Wait()
		f.watched.touch(uri)
	}
	require.Equal(t, 3, f.clock.Armed())

	require.NoError(t, f.relay.ServiceShutdown())
	for _, w := range watches {
		w.wait(t)
	}
	waitIdle(t, f.relay.subs)
	f.relay.subs.sends.Wait()
	require.Zero(t, f.clock.Armed())
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
	started := f.clock.Started()
	f.watched.touch(fixtureContext)
	require.Equal(t, started, f.clock.Started(), "a change after the stop arms no timer")
}

func TestSubscriptionsTheServerHoldsOnlyKeysOfTheRelaysChoosing(t *testing.T) {
	f := newSubscriptionsFixture(t)
	for cycle := range 20 {
		c := f.connectWatching(t, "")
		for i := range maxSessionSubscriptions {
			c.subscribe(t, fmt.Sprintf("omniview://skills/fixture-plugin/c%d-%d", cycle, i))
		}
		f.audited() // The fixture's audit sink holds 256 events and the requests wait for room in it.
		require.NoError(t, c.Close())
		waitUntil(t, "the session ended and its subscriptions with it", func() bool { total, _, _ := f.held(); return total == 0 })
	}
	waitUntil(t, "the server forgot its sessions", func() bool {
		sessions := 0
		for range f.relay.gens.newestServer().Sessions() {
			sessions++
		}
		return sessions == 0
	})
	// The server keeps a key for each URI that a client subscribed to, and keeps it when the session ends: here are what it holds.
	held := reflect.ValueOf(f.relay.gens.newestServer()).Elem().FieldByName("resourceSubscriptions")
	require.LessOrEqual(t, held.Len(), maxSubscriptions, "20 clients subscribed to 1,280 URIs that they made up, and the server holds no more keys than the relay allows subscriptions")
	for _, key := range held.MapKeys() {
		require.True(t, strings.HasPrefix(key.String(), subscriptionKeyPrefix), "the server holds a key that a client chose: %s", key.String())
	}
}

func TestSubscriptionsIdleRelayHoldsNoTimerAndNoGoroutineOfItsOwn(t *testing.T) {
	f := newSubscriptionsFixture(t)
	f.watched.set(manyResources(20, 50)...)
	f.prompts.set(manyPrompts(20, 50)...)
	f.refreshed()
	clients := make([]*watchingClient, 32)
	for i := range clients {
		clients[i] = f.connectWatching(t, "")
		listed, err := clients[i].ListResources(t.Context(), nil)
		require.NoError(t, err)
		require.Len(t, listed.Resources, 1000)
	}
	require.Zero(t, f.clock.Started(), "a relay that nothing subscribed to arms no timer")

	for i, c := range clients {
		c.subscribe(t, "omniview://plugins/fixture-plugin-00/doc-0000")
		c.subscribe(t, fmt.Sprintf("omniview://plugins/fixture-plugin-%02d/doc-%04d", i%20, i+1))
	}
	// The goroutines that the relay starts for subscriptions are the calls of the provider's watch functions and the sends, and each
	// ends by itself: the table says when none is left. A subscription holds none.
	waitIdle(t, f.relay.subs)
	f.relay.subs.sends.Wait()
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{64, 64, 32}, [3]int{total, keys, sessions})
	require.Zero(t, f.clock.Started(), "subscriptions that nothing changes arm no timer")
	require.Zero(t, f.clock.Armed())
	f.relay.subs.mu.Lock()
	require.Zero(t, f.relay.subs.calls)
	f.relay.subs.mu.Unlock()
}

// TestSubscriptionsOnTheStatelessProtocol runs the subscription over the protocol that opens a stream for each subscription
// (subscriptions/listen), which reaches the same handlers. The relay's listener speaks only the classic protocol to a client, so
// this connects over memory as an authenticated client.
func TestSubscriptionsOnTheStatelessProtocol(t *testing.T) {
	f := newSubscriptionsFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	server, err := f.relay.gens.newestServer().Connect(f.relay.authority.Authenticate(ctx), serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Close() })
	updated := make(chan *mcp.ResourceUpdatedNotificationParams, 16)
	acknowledged := make(chan struct{}, 4)
	sdkClient := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, &mcp.ClientOptions{
		ResourceUpdatedHandler: func(_ context.Context, req *mcp.ResourceUpdatedNotificationRequest) { updated <- req.Params },
	})
	// A client that subscribes on this protocol does not wait for the server: the server says that it holds the subscription, and
	// has told its own list of sessions, with this notification.
	sdkClient.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == subscriptionsAckMethod {
				acknowledged <- struct{}{}
			}
			return next(ctx, method, req)
		}
	})
	client, err := sdkClient.Connect(ctx, clientTransport, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	require.Equal(t, "2026-07-28", client.InitializeResult().ProtocolVersion, "this test runs the second protocol")

	require.NoError(t, client.Subscribe(ctx, &mcp.SubscribeParams{URI: fixtureContext}))
	select {
	case <-acknowledged:
	case <-time.After(eventTimeout):
		t.Fatal("the server never acknowledged the subscription")
	}
	watch := f.watched.next(t)
	require.Equal(t, fixtureContext, watch.uri)
	f.watched.touch(fixtureContext)
	select {
	case params := <-updated:
		require.Equal(t, fixtureContext, params.URI, "the client is told the URI that it subscribed to")
	case <-time.After(eventTimeout):
		t.Fatal("the client was not told that the resource changed")
	}
	f.watched.touch(fixtureContext)
	f.watched.touch(fixtureContext)
	f.relay.subs.sends.Wait()
	require.NoError(t, client.Ping(ctx, nil))
	require.Empty(t, updated, "the changes of the interval are held back")
	f.clock.Advance(resourceUpdateInterval)
	select {
	case params := <-updated:
		require.Equal(t, fixtureContext, params.URI)
	case <-time.After(eventTimeout):
		t.Fatal("the client was not told of the change that waited")
	}

	require.NoError(t, client.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: fixtureContext}))
	watch.wait(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
	waitUntil(t, "the listen that ended gave its key back", func() bool {
		f.relay.subs.mu.Lock()
		defer f.relay.subs.mu.Unlock()
		return len(f.relay.subs.free) == 1
	})
}

func TestSubscriptionsAWatchThatPanicsIsTheContentBeingUnavailable(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	f.watched.watchHook = func(string, func()) { panic("the watch panicked at token=hunter-two") }
	f.audited()
	err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureContext})
	require.ErrorContains(t, err, readUnavailableSentence)
	require.NotContains(t, err.Error(), "hunter-two")
	require.Equal(t, []string{auditAdmitted, auditFailed}, outcomesOf(f.audited()))
	failures := f.logged("mcp relay: a provider's read did not complete")
	require.Len(t, failures, 1)
	require.Equal(t, "string", failures[0]["panicType"])
	require.Equal(t, string(ResourcesSubscribe), failures[0]["operation"])
	for _, record := range f.logs.Records() {
		require.NotContains(t, fmt.Sprint(record.Message, record.Fields), "hunter-two", "the text of a panic is never logged")
	}
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})

	f.watched.watchHook = nil
	c.subscribe(t, fixtureContext)
	f.watched.next(t)
}

func TestSubscriptionsAWatchThatDoesNotReturnHasADeadlineAndNothingElseWaitsForIt(t *testing.T) {
	f := newSubscriptionsFixture(t)
	a, b := f.connectWatching(t, ""), f.connectWatching(t, "")
	gate := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(gate) }) })
	f.relay.readTimeout = time.Millisecond
	f.watched.watchHook = func(uri string, _ func()) {
		if uri == fixtureInstructions {
			<-gate
		}
	}
	f.audited()
	err := a.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureInstructions})
	require.ErrorContains(t, err, readUnavailableSentence, "a watch that takes too long is the content being unavailable")
	require.Equal(t, []string{auditAdmitted, auditFailed}, outcomesOf(f.audited()))
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})

	f.relay.readTimeout = defaultReadTimeout
	b.subscribe(t, fixtureContext) // The watch that is stuck holds up nothing else.
	require.Equal(t, fixtureContext, f.watched.next(t).uri)
	_, err = b.ReadResource(t.Context(), readParams(fixtureContext))
	require.NoError(t, err)

	once.Do(func() { close(gate) })
	late := f.watched.next(t)
	require.Equal(t, fixtureInstructions, late.uri)
	late.wait(t) // The watch that returned late is stopped as it comes.
	total, keys, sessions = f.held()
	require.Equal(t, [3]int{1, 1, 1}, [3]int{total, keys, sessions})
}

func TestSubscriptionsAWatchThatCannotBeStoppedIsReportedByClassOnly(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	f.watched.cancelHook = func(string) { panic("the watch could not be stopped at token=hunter-two") }
	c.subscribe(t, fixtureContext)
	watch := f.watched.next(t)
	require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: fixtureContext}))
	watch.wait(t)
	waitIdle(t, f.relay.subs)
	failures := f.logged("mcp relay: a provider's watch did not stop cleanly")
	require.Len(t, failures, 1)
	require.Equal(t, "string", failures[0]["panicType"])
	for _, record := range f.logs.Records() {
		require.NotContains(t, fmt.Sprint(record.Message, record.Fields), "hunter-two")
	}
	c.subscribe(t, fixtureContext)
	f.watched.next(t)
}

func TestSubscriptionsAuditEachOperationWithoutWhatWasAsked(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	const secret = "secret-uri-token"
	skill, never := "omniview://skills/fixture-plugin/"+secret, "omniview://skills/never-existed/"+secret
	var all []AuditEvent
	take := func(operation ReadOperation, subject, plugin string, outcomes ...string) {
		t.Helper()
		events := f.audited()
		require.Equal(t, outcomes, outcomesOf(events))
		for _, event := range events {
			require.Equal(t, string(operation), event.Operation)
			require.Equal(t, subject, event.Tool)
			require.Equal(t, plugin, event.PluginID)
			require.NotEmpty(t, event.InvocationID)
			require.NotEmpty(t, event.SessionID)
		}
		all = append(all, events...)
	}
	f.audited()

	c.subscribe(t, skill)
	take(ResourcesSubscribe, string(AreaSkills), fixturePlugin, auditAdmitted, auditSucceeded)
	require.NoError(t, c.Unsubscribe(t.Context(), &mcp.UnsubscribeParams{URI: skill}))
	take(ResourcesUnsubscribe, string(AreaSkills), fixturePlugin, auditAdmitted, auditSucceeded)
	require.Error(t, c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: never}))
	take(ResourcesSubscribe, unknownSubject, "", auditAdmitted, auditFailed)

	f.watched.watchHook = func(string, func()) { panic("failed") }
	require.Error(t, c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureContext}))
	take(ResourcesSubscribe, string(AreaContext), ident.HostPlugin, auditAdmitted, auditFailed)

	entered, gate := make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(gate) }) })
	f.watched.watchHook = func(string, func()) {
		close(entered)
		<-gate
	}
	done := make(chan error, 1)
	go func() { done <- c.Subscribe(context.Background(), &mcp.SubscribeParams{URI: skill}) }()
	<-entered
	require.NoError(t, f.service.SetPluginEnabled(f.settingsCtx, otherPlugin, false), "any change of the document cancels what it was bound under")
	require.ErrorContains(t, <-done, readExpiredSentence)
	take(ResourcesSubscribe, string(AreaSkills), fixturePlugin, auditAdmitted, auditCancelled)
	once.Do(func() { close(gate) })
	f.watched.next(t).wait(t)

	f.watched.watchHook = nil
	cfg := f.relay.authority.cfg.clone()
	cfg.PluginEnabled[fixturePlugin] = false
	f.relay.authority.UpdatePolicy(cfg)
	f.audited()
	require.Error(t, c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: skill}))
	take(ResourcesSubscribe, string(AreaSkills), fixturePlugin, auditRefused)

	for _, event := range all {
		encoded, err := json.Marshal(event)
		require.NoError(t, err)
		require.NotContains(t, string(encoded), secret)
	}
	var out bytes.Buffer
	for _, record := range f.logs.Records() {
		out.WriteString(record.Message)
		for _, field := range record.Fields {
			fmt.Fprint(&out, field.Key, field.Value)
		}
	}
	require.NotContains(t, out.String(), secret)
}

func TestSubscriptionsUnauthenticatedRequestNeverReachesTheHandlers(t *testing.T) {
	f := newSubscriptionsFixture(t)
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"resources/subscribe","params":{"uri":"` + fixtureContext + `"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/unsubscribe","params":{"uri":"` + fixtureContext + `"}}`,
	} {
		for _, authorization := range []string{"", "Bearer not-the-token"} {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.url, strings.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			if authorization != "" {
				req.Header.Set("Authorization", authorization)
			}
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
		}
	}
	f.watched.none(t)
	total, keys, sessions := f.held()
	require.Equal(t, [3]int{0, 0, 0}, [3]int{total, keys, sessions})
}

func TestSubscriptionsRetiredSessionCannotSubscribeAndLosesWhatItHeld(t *testing.T) {
	f := newSubscriptionsFixture(t)
	c := f.connectWatching(t, "")
	c.subscribe(t, fixtureContext)
	watch := f.watched.next(t)
	f.relay.authority.Retire()
	watch.wait(t)
	err := c.Subscribe(t.Context(), &mcp.SubscribeParams{URI: fixtureInstructions})
	require.ErrorContains(t, err, readExpiredSentence)
	f.watched.none(t)
}

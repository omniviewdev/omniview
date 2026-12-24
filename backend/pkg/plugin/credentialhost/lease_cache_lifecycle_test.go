package credentialhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

func TestLeaseCacheSubscribeTakesTheSnapshotAndTheLaterChangesInOrderAndEndsOnce(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	first, snapshot, cancelFirst := rig.subscribe()
	require.Equal(t, credential.StatusIssuing, snapshot.Status)
	require.NotZero(t, snapshot.Revision)
	rig.step(10 * time.Minute)
	require.Zero(t, rig.issuer.callCount(), "a subscription does not start an attempt")
	require.Empty(t, first.told())
	held := rig.lease()
	defer rig.cache.Release(held)
	rig.step(70 * time.Second)
	rig.cache.Release(rig.lease())

	second, secondSnapshot, cancelSecond := rig.subscribe()
	defer cancelSecond()

	identity, ok := rig.current()
	require.True(t, ok)
	require.Equal(t, credential.StatusActive, secondSnapshot.Status, "a subscriber starts from what the entry is now")
	require.Equal(t, identity.Revision, secondSnapshot.Revision)
	told := first.told()
	require.Equal(t, []credential.ReplacementStatus{credential.StatusActive, credential.StatusActive}, statuses(told))
	previous := snapshot.Revision
	for _, next := range told {
		require.Greater(t, next.Revision, previous, "every change is told with a revision above the one before it")
		previous = next.Revision
	}
	require.Equal(t, secondSnapshot.Revision, previous)
	require.Empty(t, second.told(), "and a subscriber is told of what follows its snapshot, not of what came before")

	cancelFirst()
	cancelFirst()
	rig.step(70 * time.Second)

	require.Empty(t, first.told(), "nothing is told to a subscription that ended, and ending it twice does no harm")
	renewed := second.told()
	require.Len(t, renewed, 1)
	require.Greater(t, renewed[0].Revision, secondSnapshot.Revision)
}

// Subscribe takes the snapshot and registers the function in one step, so that every change that follows the snapshot is told,
// once and in order, whatever else is happening to the entry: the revisions that a subscriber sees go on from its snapshot's
// one with none missing, up to the last change that was made while it was subscribed, and there is one in every subscription.
func TestLeaseCacheASnapshotAndASubscriptionAreOneStepWhateverIsPublishedMeanwhile(t *testing.T) {
	const publications, subscribers, rounds = 400, 6, 25
	rig := newCacheRig(t)
	_, _, cancel := rig.subscribe() // makes the entry
	defer cancel()
	var e *entry
	rig.withEntry(func(found *entry) { e = found })
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range publications {
			rig.cache.mu.Lock()
			rig.cache.publishLocked(e, credential.StatusActive)
			rig.cache.mu.Unlock()
			runtime.Gosched()
		}
	}()
	type seen struct {
		snapshot credential.Replacement
		told     []credential.Replacement
		last     uint64 // the revision of the change that the subscriber made itself, while it was subscribed
	}
	results := make(chan seen, subscribers*rounds)
	for range subscribers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range rounds {
				w := newWatcher()
				snapshot, end, err := rig.cache.Subscribe(t.Context(), rig.who, rig.id, w.notify)
				if err != nil {
					t.Error(err)
					return
				}
				rig.cache.mu.Lock()
				last := rig.cache.publishLocked(e, credential.StatusActive)
				rig.cache.mu.Unlock()
				runtime.Gosched()
				end()
				results <- seen{snapshot, w.told(), last}
			}
		}()
	}
	wg.Wait()
	close(results)

	for got := range results {
		next := got.snapshot.Revision
		for _, replacement := range got.told {
			next++
			require.Equal(t, next, replacement.Revision, "a change was missed or told twice, or told out of order")
		}
		require.GreaterOrEqual(t, next, got.last, "every change up to the subscriber's own was told")
	}
}

func TestLeaseCacheAfterCloseEveryCallIsAnsweredAtOnceAndACopyThatIsOutIsWipedByItsRelease(t *testing.T) {
	rig := newCacheRig(t)
	watch, _, cancel := rig.subscribe()
	defer cancel()
	held := rig.lease()
	require.Equal(t, credential.StatusActive, watch.next(t).Status)

	rig.cache.Close()

	closed := watch.told()
	require.Equal(t, []credential.ReplacementStatus{credential.StatusUnbound}, statuses(closed), "the subscribers are told that the credential is gone")
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrUnavailable)
	_, _, err = rig.cache.Subscribe(t.Context(), rig.who, rig.id, newWatcher().notify)
	require.ErrorIs(t, err, ErrUnavailable)
	_, ok := rig.current()
	require.False(t, ok)
	require.NoError(t, rig.cache.Reject(t.Context(), rig.who, rig.id, held.Handle, held.Revision))
	require.False(t, rig.cache.Reset(rig.who.Plugin, rig.id))
	require.Equal(t, "tok-1", token(held), "a copy that was handed out is its holder's, and is intact")
	rig.cache.Release(held)
	require.True(t, wiped(held.Material["token"]) && wiped(held.Handle), "until it is released")
	rig.cache.Close()
	rig.cache.Release(credential.Lease{})
	require.Len(t, rig.issuer.retiredLeases(), 1, "the lease is retired once, by the first Close")
}

func TestLeaseCacheCloseStopsTheTimersWipesAndRetiresEverythingAndLeavesNoGoroutine(t *testing.T) {
	before := runtime.NumGoroutine()
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	rig.recipes.add(testPlugin, "issue-2", testRecipe())
	watch, _, cancel := rig.subscribe()
	defer cancel()
	held := rig.lease() // a lease with a copy out, with its timers armed
	parked := newGate()
	rig.issuer.script(issuerStep{hold: parked})
	answer := make(chan error, 1)
	go func() {
		_, err := rig.cache.Lease(t.Context(), rig.who, "issue-2") // an issue that is at the backend, and a caller waiting for it
		answer <- err
	}()
	awaitSignal(t, parked.entered, "the issue of the second recipe is at the backend")
	require.Equal(t, 2, rig.cache.entryCount())
	require.Positive(t, rig.clock.pending())

	rig.cache.Close()

	require.ErrorIs(t, await(t, answer, "the caller that waited for the issue"), ErrUnavailable)
	require.Error(t, rig.issuer.call(1).ctx.Err(), "the attempt was ended, and Close waited for it")
	require.Zero(t, rig.clock.pending(), "every timer is stopped")
	require.Zero(t, rig.cache.entryCount())
	require.Equal(t, []credential.ReplacementStatus{credential.StatusActive, credential.StatusUnbound}, statuses(watch.told()))
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1, "the lease is retired though a copy of it is out")
	require.True(t, wiped(rig.issuer.lease(0).token) && wiped(rig.issuer.lease(0).state) && wiped(rig.issuer.lease(0).revocation), "and wiped")
	rig.cache.Release(held)
	goroutinesBackTo(t, before, "the cache leaves no goroutine")
}

func TestLeaseCacheACacheThatIsMadeUsedAndClosedAHundredTimesLeavesNoGoroutineAndNoTimer(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := range 100 {
		clock := newFakeClock()
		issuer := newScriptedIssuer(clock)
		issuer.renewable = i%2 == 0
		recipes := &fakeRecipes{recipes: map[entryKey]Recipe{{plugin: testPlugin, id: testRecipeID}: testRecipe()}}
		cache := newLeaseCache(issuer, recipes, clock)
		who := Requester{Plugin: testPlugin, Connection: "conn", Slot: "api"}
		lease, err := cache.Lease(t.Context(), who, testRecipeID)
		require.NoError(t, err)
		_, end, err := cache.Subscribe(t.Context(), who, testRecipeID, newWatcher().notify)
		require.NoError(t, err)
		switch i % 3 {
		case 0:
			clock.Advance(70 * time.Second) // an attempt is started, and may or may not have landed when the cache is closed
		case 1:
			require.NoError(t, cache.Reject(t.Context(), who, testRecipeID, lease.Handle, lease.Revision))
		}
		cache.Close()
		end()
		cache.Release(lease)
		require.Zero(t, clock.pending(), "cycle %d", i)
	}
	goroutinesBackTo(t, before, "no goroutine of a cache is left")
}

// A Generation over the cache is what the cache is for: it serves leases to the references of a bind, tells what a watcher is
// to know, reports the rejections of the target, and answers the plugin with the classes that the cache's answers stand for.
func TestLeaseCacheTheCacheIsTheLeaseSourceOfAGeneration(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.ttl = time.Hour
	gen := NewGeneration(testPlugin, rig.cache, nil)
	t.Cleanup(gen.Close)
	set := prepareAndCommit(t, gen, "conn", map[string]CredentialID{"api": rig.id, "gone": "no-such-recipe"})
	var api, gone []byte
	for _, source := range set.Sources() {
		switch source.Slot {
		case "api":
			api = source.Ref
		case "gone":
			gone = source.Ref
		}
	}
	snapshot, stream, err := gen.Watch(t.Context(), api, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, stream.Close()) }()
	require.Equal(t, credential.StatusIssuing, snapshot.Status)

	first, err := gen.Get(t.Context(), api, nil)
	require.NoError(t, err)
	require.Equal(t, "tok-1", token(first))
	require.NotEqual(t, refBytes, len(first.Handle), "a handle is never as long as a reference, so it is never equal to one")
	require.Equal(t, credential.TTLBound, first.Revocation)
	require.Equal(t, testType, first.Type)
	require.Equal(t, testRecipe().Issuer, first.Issuer)
	firstHandle, firstRevision, secret := bytes.Clone(first.Handle), first.Revision, first.Material["token"]
	gen.ReleaseLease(first) // as the SDK does when it has copied the lease it sends
	require.True(t, wiped(secret), "and the copy is wiped")
	active, err := recv(t, stream)
	require.NoError(t, err)
	require.Equal(t, credential.Replacement{Revision: firstRevision, Status: credential.StatusActive}, active)

	require.NoError(t, gen.Invalidate(t.Context(), api, firstHandle, firstRevision, credential.TargetRejected))
	issuing, err := recv(t, stream)
	require.NoError(t, err)
	require.Equal(t, credential.StatusIssuing, issuing.Status, "the lease the target rejected is withdrawn")
	replaced, err := recv(t, stream)
	require.NoError(t, err)
	require.Equal(t, credential.StatusActive, replaced.Status)
	second, err := gen.Get(t.Context(), api, nil)
	require.NoError(t, err)
	require.Equal(t, "tok-2", token(second))
	require.Equal(t, replaced.Revision, second.Revision)
	secondHandle, secondRevision := bytes.Clone(second.Handle), second.Revision
	gen.ReleaseLease(second)

	require.NoError(t, gen.Invalidate(t.Context(), api, secondHandle, secondRevision, credential.TargetRejected))
	parked, err := recv(t, stream)
	require.NoError(t, err)
	require.Equal(t, credential.StatusNeedsInteraction, parked.Status, "the replacement was rejected as well: a person has to act")
	_, err = gen.Get(t.Context(), api, nil)
	var failure *credential.FailureError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, credential.ErrInteractionRequired, failure.Kind, "and the plugin is told to sign in, naming its slot")
	require.Equal(t, "api", failure.Slot)
	require.Equal(t, 2, rig.issuer.calledIssue(), "and nothing was issued for it")

	require.True(t, rig.cache.Reset(testPlugin, rig.id))
	reissuing, err := recv(t, stream)
	require.NoError(t, err)
	require.Equal(t, credential.StatusIssuing, reissuing.Status)
	_, err = recv(t, stream)
	require.NoError(t, err)
	third, err := gen.Get(t.Context(), api, nil)
	require.NoError(t, err)
	require.Equal(t, "tok-3", token(third))
	gen.ReleaseLease(third)

	_, err = gen.Get(t.Context(), gone, nil)
	require.ErrorAs(t, err, &failure)
	require.Equal(t, credential.ErrCredentialRequired, failure.Kind, "a recipe that does not exist is a credential that is required")
	require.Equal(t, "gone", failure.Slot)
	rig.issuer.failWith(errors.New(canarySource))
	rig.clock.skip(2 * time.Hour) // the lease is over
	_, err = gen.Get(t.Context(), api, nil)
	require.Equal(t, codes.Unavailable, status.Code(err), "a credential that cannot be issued now is an unavailable one")
	requireNoText(t, err, "what the plugin is told")
	require.Equal(t, 3, rig.issuer.leasesMade())
}

// notify never blocks, and the cache calls it with its lock held: a watch whose reader never reads is ended by the Generation
// (ResourceExhausted) and does not hold up the cache, which goes on renewing and serving.
func TestLeaseCacheAWatchThatNobodyReadsDoesNotHoldUpTheCacheAndIsEndedWithResourceExhausted(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	gen := NewGeneration(testPlugin, rig.cache, nil)
	t.Cleanup(gen.Close)
	set := prepareAndCommit(t, gen, "conn", map[string]CredentialID{"api": rig.id})
	_, stream, err := gen.Watch(t.Context(), set.Sources()[0].Ref, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, stream.Close()) }()
	held := rig.lease()
	defer rig.cache.Release(held)

	for range 2 * watchQueue {
		rig.step(70 * time.Second)
	}

	require.Equal(t, 1+2*watchQueue, rig.issuer.callCount(), "the cache renewed as often as it was due, with a reader that did not read")
	require.Equal(t, "tok-17", token(rig.lease()))
	_, err = recv(t, stream)
	require.Equal(t, codes.ResourceExhausted, status.Code(err))
}

func TestLeaseCacheNothingTheCacheHoldsRendersAHandleMaterialOrState(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.prefix = canaryMaterial
	rig.issuer.renewable = true
	_, _, cancel := rig.subscribe()
	defer cancel()
	lease := rig.lease()
	defer rig.cache.Release(lease)
	secrets := [][]byte{
		[]byte(canaryMaterial + "-1"), []byte("state-1"), []byte("revocation-1"), bytes.Clone(lease.Handle), []byte(canarySource),
	}
	var e *entry
	var g *grant
	rig.withEntry(func(found *entry) { e, g = found, found.cur })
	issued := Issued{
		Type: testType, Material: credential.Material{"token": []byte(canaryMaterial + "-1")}, State: []byte("state-1"),
		RevocationHandle: []byte("revocation-1"),
	}
	hosted := []any{
		rig.cache, e, g, &flight{}, issued, &issued,
		RenewCall{Handle: lease.Handle, State: []byte("state-1")}, RetireCall{Handle: lease.Handle, RevocationHandle: []byte("revocation-1")},
		IssueCall{Recipe: testRecipe(), Operation: "an-operation"}, fmt.Errorf("%w: %s", ErrUnavailable, "fixed"),
	}

	for _, v := range hosted {
		name := fmt.Sprintf("%T", v)
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			requireNoSecret(t, secrets, fmt.Sprintf(verb, v), name+" "+verb)
		}
		if encoded, err := json.Marshal(v); err == nil {
			requireNoSecret(t, secrets, string(encoded), name+" JSON")
		}
		for _, handler := range []func(*bytes.Buffer) slog.Handler{
			func(out *bytes.Buffer) slog.Handler { return slog.NewTextHandler(out, nil) },
			func(out *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(out, nil) },
		} {
			var out bytes.Buffer
			slog.New(handler(&out)).Info("a host type", "value", v)
			requireNoSecret(t, secrets, out.String(), name+" log")
		}
	}
	for _, v := range []any{rig.cache, e, g, issued} {
		require.Equal(t, redacted, fmt.Sprintf("%v", v))
	}

	rig.reject(lease) // the lease ends with a copy out: what the cache keeps of it is its handle and state, never its material
	rig.settle()
	rig.cache.mu.Lock()
	held := reachableBytes([]any{rig.cache.entries, rig.cache.grants})
	rig.cache.mu.Unlock()
	require.NotEmpty(t, held, "the walk sees the cache's own state (the control of this check)")
	for _, bytesHeld := range held {
		require.NotContains(t, string(bytesHeld), canaryMaterial+"-1", "the cache holds the material of a lease that ended")
	}
}

// Many callers at once, leases renewed, replaced, rejected and expiring as the clock moves, subscribers coming and going: every
// copy that is served is whole, every revision a subscriber sees goes up, every lease that was made is wiped, and a lease is
// retired once (a renewal in place is the lease it extends, so that when leases are renewed what is retired is the leases
// that were issued, and the renewals that were not wanted), and nothing is left when the cache is closed. It is the test that
// the race detector is for.
func TestLeaseCacheTheCacheUnderConcurrentUseServesWholeCopiesAndRetiresEveryLeaseOnce(t *testing.T) {
	for name, renewable := range map[string]bool{"leases that are replaced": false, "leases that are renewed": true} {
		t.Run(name, func(t *testing.T) { underConcurrentUse(t, renewable) })
	}
}

func underConcurrentUse(t *testing.T, renewable bool) {
	t.Helper()
	const workers, rounds = 4, 40
	before := runtime.NumGoroutine()
	rig := newCacheRig(t)
	rig.issuer.renewable = renewable
	var broken atomic.Int64
	var working sync.WaitGroup
	for worker := range workers {
		working.Add(1)
		go func() {
			defer working.Done()
			for round := range rounds {
				if !useOnce(rig, worker, round) {
					broken.Add(1)
				}
			}
		}()
	}
	finished := make(chan struct{})
	go func() {
		working.Wait()
		close(finished)
	}()
	for moving := true; moving; {
		select {
		case <-finished:
			moving = false
		default:
			rig.clock.Advance(7 * time.Second)
			runtime.Gosched()
		}
	}
	rig.settle()

	rig.cache.Close()

	require.Zero(t, broken.Load(), "a copy was not whole, or a revision did not go up, or a call failed that should not have")
	requireEveryLeaseWipedAndRetiredOnce(t, rig, renewable)
	require.Zero(t, rig.clock.pending())
	goroutinesBackTo(t, before, "the cache leaves no goroutine")
}

// useOnce is one round of a caller of the cache: it takes the lease, checks that it is whole, and rejects it or watches the
// credential for a moment, according to the worker and the round, before it gives the lease back. It reports whether all was as
// it should be. A recipe that was rejected twice is parked, and the caller that finds it so is the person who acts.
func useOnce(rig *cacheRig, worker, round int) bool {
	lease, err := rig.cache.Lease(rig.t.Context(), rig.who, rig.id)
	if err != nil {
		rig.cache.Reset(rig.who.Plugin, rig.id)
		return errors.Is(err, ErrSignInRequired) || errors.Is(err, ErrUnavailable)
	}
	defer rig.cache.Release(lease)
	whole := bytes.HasPrefix(lease.Material["token"], []byte("tok-")) && len(lease.Handle) == leaseHandleBytes && lease.Revision != 0
	switch {
	case round%9 == worker:
		return whole && rig.cache.Reject(rig.t.Context(), rig.who, rig.id, lease.Handle, lease.Revision) == nil
	case round%5 == worker:
		return whole && watchForAMoment(rig)
	default:
		return whole
	}
}

// watchForAMoment subscribes, lets the cache run, and ends the subscription. It reports whether every revision that the
// subscriber was told of was above the one before it.
func watchForAMoment(rig *cacheRig) bool {
	watched := newWatcher()
	snapshot, end, err := rig.cache.Subscribe(rig.t.Context(), rig.who, rig.id, watched.notify)
	if err != nil {
		return false
	}
	runtime.Gosched()
	end()
	previous := snapshot.Revision
	for _, next := range watched.told() {
		if next.Revision <= previous {
			return false
		}
		previous = next.Revision
	}
	return true
}

// requireEveryLeaseWipedAndRetiredOnce requires what the backend was told once the cache was closed: every lease that it made
// is wiped, none was retired twice, and when none was renewed each was retired.
func requireEveryLeaseWipedAndRetiredOnce(t *testing.T, rig *cacheRig, renewable bool) {
	t.Helper()
	made := rig.issuer.leasesMade()
	require.Positive(t, made)
	retired := rig.issuer.retiredLeases()
	revocations := map[string]bool{}
	for _, lease := range retired {
		require.False(t, revocations[lease.revocation], "a lease is retired once")
		revocations[lease.revocation] = true
	}
	if !renewable {
		require.Len(t, retired, made, "every lease that was made is retired")
	}
	require.LessOrEqual(t, len(retired), made)
	for n := range made {
		kept := rig.issuer.lease(n)
		require.True(t, wiped(kept.token) && wiped(kept.state) && wiped(kept.revocation), "the lease made %dth is wiped", n)
	}
}

// The cache that the host makes (NewLeaseCache) runs on the wall clock, whose timers are the runtime's. What is decided here is
// not a time: the timers that the cache arms (an entry's idle check, a lease's renewal and expiry, an attempt's deadline) are
// all stopped by Close, which returns without waiting for any of them, and nothing of the cache is left.
func TestLeaseCacheOnTheWallClockServesAndClosesWithNoTimerLeftToWaitFor(t *testing.T) {
	before := runtime.NumGoroutine()
	issuer := newScriptedIssuer(wallClock{})
	recipes := &fakeRecipes{recipes: map[entryKey]Recipe{{plugin: testPlugin, id: testRecipeID}: testRecipe()}}
	cache := NewLeaseCache(issuer, recipes)
	who := Requester{Plugin: testPlugin, Connection: "conn", Slot: "api"}
	watch := newWatcher()
	_, end, err := cache.Subscribe(t.Context(), who, testRecipeID, watch.notify)
	require.NoError(t, err)

	lease, err := cache.Lease(t.Context(), who, testRecipeID)
	require.NoError(t, err)
	require.Equal(t, "tok-1", token(lease))
	_, finite := lease.Expiry.ExpiresAt()
	require.True(t, finite)
	require.Equal(t, credential.StatusActive, watch.next(t).Status)
	cache.Close()

	end()
	cache.Release(lease)
	require.Equal(t, []credential.ReplacementStatus{credential.StatusUnbound}, statuses(watch.told()))
	require.Len(t, issuer.retiredLeases(), 1)
	goroutinesBackTo(t, before, "no timer or attempt of the cache is left")
}

func TestLeaseCacheSubscribeWithAContextThatEndedRegistersNothing(t *testing.T) {
	rig := newCacheRig(t)
	rig.cache.Release(rig.lease()) // the entry exists: the recipe book is not asked, and has nothing to say about the context
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, end, err := rig.cache.Subscribe(ctx, rig.who, rig.id, newWatcher().notify)

	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, end)
	rig.withEntry(func(e *entry) { require.Empty(t, e.subs, "nothing was registered") })
}

// A Close that finds the cache closing returns when the one that began it has finished, so that whoever calls it can rely on
// every lease being wiped, whichever way the two are scheduled.
func TestLeaseCacheACloseThatFindsTheCacheClosingReturnsWhenTheFirstHasFinished(t *testing.T) {
	rig := newCacheRig(t)
	held := rig.lease()
	defer rig.cache.Release(held)
	retiring := newGate()
	defer retiring.open()
	rig.issuer.onRetire = retiring.pass
	go rig.cache.Close()
	awaitSignal(t, retiring.entered, "the first Close is retiring the lease")
	started := make(chan struct{})
	finished := make(chan bool, 1)
	go func() {
		close(started)
		rig.cache.Close()
		finished <- wiped(rig.issuer.retiredLeases()[0].handle)
	}()
	awaitSignal(t, started, "the second Close is called")
	for range 100 {
		runtime.Gosched() // a Close that does not wait for the first returns now
	}

	retiring.open()

	require.True(t, await(t, finished, "the second Close"), "it returned when the lease had been wiped")
}

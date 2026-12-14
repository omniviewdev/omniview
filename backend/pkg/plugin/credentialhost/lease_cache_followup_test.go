package credentialhost

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// keepingIssuer is a backend that keeps the very slices that a renewal was given, which the cache wipes when the call returns.
type keepingIssuer struct {
	*scriptedIssuer
	mu            sync.Mutex
	handle, state []byte
}

func (k *keepingIssuer) Renew(ctx context.Context, call RenewCall) (Issued, error) {
	k.mu.Lock()
	k.handle, k.state = call.Handle, call.State
	k.mu.Unlock()
	return k.scriptedIssuer.Renew(ctx, call)
}

func (k *keepingIssuer) kept() ([]byte, []byte) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.handle, k.state
}

// newCacheRigOver is the rig with a cache over the backend that wrap makes of the scripted one.
func newCacheRigOver(t *testing.T, wrap func(*scriptedIssuer) IssuerBackend) *cacheRig {
	t.Helper()
	rig := newCacheRig(t)
	cache := newLeaseCache(wrap(rig.issuer), rig.recipes, rig.clock)
	cache.jitter = func() float64 { return 0.5 }
	t.Cleanup(cache.Close)
	rig.cache = cache
	return rig
}

// The copies of its handle and its state that a renewal carries are the cache's, and the cache wipes them when the call returns:
// a backend that kept them, as a client that retained a request would, holds nothing.
func TestLeaseCacheTheCopiesOfAHandleAndAStateThatARenewalCarriesAreWipedWhenTheCallReturns(t *testing.T) {
	var keeper *keepingIssuer
	rig := newCacheRigOver(t, func(issuer *scriptedIssuer) IssuerBackend {
		keeper = &keepingIssuer{scriptedIssuer: issuer}
		return keeper
	})
	rig.issuer.renewable = true
	held := rig.lease()
	defer rig.cache.Release(held)

	rig.step(70 * time.Second) // the renewal

	handle, state := keeper.kept()
	require.Len(t, handle, leaseHandleBytes, "the renewal was given the lease's handle")
	require.NotEmpty(t, state, "and its private state")
	require.True(t, wiped(handle), "which the cache wiped when the call returned")
	require.True(t, wiped(state))
	require.Equal(t, "tok-2", token(rig.lease()), "the renewal itself landed")
}

// A backend that panics does not end the host: the attempt fails with a fixed reason and the recipe backs off as it does for any
// failure, and nothing of what was raised reaches the caller.
func TestLeaseCacheABackendThatPanicsFailsItsAttemptAndTheRecipeBacksOff(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.script(issuerStep{shape: func(*Issued) { panic(canarySource) }})

	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)

	require.ErrorIs(t, err, ErrUnavailable)
	requireNoText(t, err, "what the caller is told of a backend that panicked")
	calls := rig.issuer.callCount()
	_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrUnavailable, "the recipe backs off: a caller within the backoff is answered with the failure")
	require.Equal(t, calls, rig.issuer.callCount(), "and nothing is asked of the backend")
	rig.step(2 * time.Second)
	require.Equal(t, "tok-2", token(rig.lease()), "and the attempt that follows the backoff serves")
}

func TestLeaseCacheABackendThatPanicsWhenItIsToldOfARetirementDoesNotEndTheHostAndTheLeaseIsWipedAllTheSame(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.onRetire = func() { panic(canarySource) }
	held := rig.lease()
	rig.reject(held)
	rig.settle()

	rig.cache.Release(held) // retires the lease that was rejected, whose backend panics

	require.True(t, wiped(held.Material["token"]) && wiped(held.Handle), "the copy was wiped by its release")
	require.Len(t, rig.issuer.retiredLeases(), 1, "the backend was told")
	require.True(t, wiped(rig.issuer.retiredLeases()[0].handle), "and what the cache kept of the lease was wiped")
	rig.cache.Close() // retires the replacement, whose backend panics as well
	require.Len(t, rig.issuer.retiredLeases(), 2)
}

func TestLeaseCacheALeaseWhoseContextHasEndedStartsNoIssue(t *testing.T) {
	rig := newCacheRig(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := rig.cache.Lease(ctx, rig.who, rig.id)

	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, rig.issuer.callCount(), "no issue is made for a caller that has gone")
	require.False(t, rig.running())
	held := rig.lease()
	defer rig.cache.Release(held)
	_, err = rig.cache.Lease(ctx, rig.who, rig.id)
	require.ErrorIs(t, err, context.Canceled, "and a lease that is served is not served to one either")
}

// A caller that goes while the recipe is asked for, and whose recipe the book then says, has nothing issued for it: the cache looks at
// the context again after the book answered, before it starts an attempt.
func TestLeaseCacheACallerThatGoesWhileTheRecipeIsAskedForStartsNoIssue(t *testing.T) {
	rig := newCacheRig(t)
	read := newGate()
	rig.recipes.held = read
	defer read.open()
	ctx, cancel := context.WithCancel(t.Context())
	answer := make(chan error, 1)
	go func() {
		_, err := rig.cache.Lease(ctx, rig.who, rig.id)
		answer <- err
	}()
	awaitSignal(t, read.entered, "the book has read the recipe")

	cancel()
	read.open()

	require.ErrorIs(t, await(t, answer, "the caller that went"), context.Canceled)
	rig.settle()
	require.Zero(t, rig.issuer.callCount(), "no issue is made for a caller that has gone")
	require.False(t, rig.running())
	require.Equal(t, "tok-1", token(rig.lease()), "and the caller that follows is served by the issue that it starts")
	require.Equal(t, 1, rig.issuer.callCount())
}

// The book is read before a recipe is deleted, and Forget runs after the read and before the lookup makes an entry of what it read:
// Forget has no entry of the recipe to end, and the lookup must not make one of a recipe that is gone, from which a plugin that is
// still bound to it would be served a new lease. It asks the book again, and the entry that it makes is of what the book says then.
func TestLeaseCacheARecipeThatWasReadBeforeAForgetRanIsAskedForAgainAndNotMadeAnEntryOfWhenItIsGone(t *testing.T) {
	forget := func(rig *cacheRig) {
		rig.cache.Forget(func(plugin string, id CredentialID, _ credential.IssuerRef) (RetireCause, bool) {
			return CauseRecipeDeleted, plugin == rig.who.Plugin && id == rig.id
		})
	}
	run := func(t *testing.T, change func(rig *cacheRig)) (*cacheRig, error) {
		t.Helper()
		rig := newCacheRig(t)
		read := newGate()
		rig.recipes.held = read
		t.Cleanup(read.open)
		answer := make(chan error, 1)
		go func() {
			lease, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
			if err == nil {
				rig.cache.Release(lease)
			}
			answer <- err
		}()
		awaitSignal(t, read.entered, "the book has read the recipe")
		change(rig)
		forget(rig)
		read.open()
		err := await(t, answer, "the lookup that Forget overtook")
		rig.settle()
		return rig, err
	}

	t.Run("a recipe that was deleted", func(t *testing.T) {
		rig, err := run(t, func(rig *cacheRig) { rig.recipes.remove(rig.who.Plugin, rig.id) })

		require.ErrorIs(t, err, ErrNotConfigured, "the book is asked again, and the recipe is gone")
		require.Zero(t, rig.issuer.callCount(), "so that nothing is issued for it")
		require.Zero(t, rig.cache.entryCount(), "and no entry of it is kept for the callers that follow")
		_, ok := rig.current()
		require.False(t, ok)
		require.Equal(t, 2, rig.recipes.timesAsked())
		_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
		require.ErrorIs(t, err, ErrNotConfigured, "and a call that follows is told that it is gone, with no issue")
		require.Zero(t, rig.issuer.callCount())
	})

	t.Run("a recipe that is still there", func(t *testing.T) {
		rig, err := run(t, func(*cacheRig) {})

		require.NoError(t, err, "what the book says the second time is what the entry is made of")
		require.Equal(t, 1, rig.issuer.callCount())
		require.Equal(t, 2, rig.recipes.timesAsked())
		require.Equal(t, 1, rig.cache.entryCount())
	})
}

func TestLeaseCacheARecipeWhoseCapIsBelowTheLeastCapThatCanBeServedIsNotConfiguredAndNothingIsIssued(t *testing.T) {
	for name, ask := range map[string]time.Duration{
		"less than the least life of a lease":                       minLeaseLife - time.Millisecond,
		"exactly that, which no lease has left when it is received": minLeaseLife,
		"less than that and the room that an issuer is left":        MinLeaseTTL - time.Nanosecond,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			recipe := testRecipe()
			recipe.MaxTTL = ask
			rig.recipes.add(rig.who.Plugin, rig.id, recipe)

			_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
			require.ErrorIs(t, err, ErrNotConfigured)
			_, _, err = rig.cache.Subscribe(t.Context(), rig.who, rig.id, newWatcher().notify)
			require.ErrorIs(t, err, ErrNotConfigured)

			require.Zero(t, rig.issuer.callCount(), "no issuer is asked for a lease that could never be served")
			require.Zero(t, rig.cache.entryCount())
		})
	}

	rig := newCacheRig(t)
	recipe := testRecipe()
	recipe.MaxTTL = MinLeaseTTL
	rig.recipes.add(rig.who.Plugin, rig.id, recipe)
	rig.issuer.ttl = MinLeaseTTL - leaseRoom
	require.Equal(t, "tok-1", token(rig.lease()), "the least cap is served, to an issuer that used all the room that it was left")
}

// A recipe that is parked, with a lease that is still good, serves it until it ends, and the subscribers are then told what the
// recipe waits for, which is a person, and not that the lease expired.
func TestLeaseCacheTheLeaseOfAParkedEntryEndsAsNeedsInteractionAndNotAsExpired(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	watch, _, cancel := rig.subscribe()
	defer cancel()
	held := rig.lease()
	defer rig.cache.Release(held)
	require.Equal(t, credential.StatusActive, watch.next(t).Status)
	rig.issuer.script(issuerStep{err: ErrSignInRequired})

	rig.step(70 * time.Second) // the renewal needs a person, and the lease is still good
	require.Empty(t, watch.told(), "nothing is published while the lease is served")
	still := rig.lease()
	require.Equal(t, "tok-1", token(still))
	rig.cache.Release(still)
	rig.walk(31 * time.Second)

	ended := watch.told()
	require.Equal(t, []credential.ReplacementStatus{credential.StatusNeedsInteraction}, statuses(ended))
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.Equal(t, ErrSignInRequired, err)
}

func TestLeaseCacheAnIssuerThatNeedsAccessIsAnsweredAsSuchAndAskedAgainAfterABackoff(t *testing.T) {
	rig := newCacheRig(t)
	watch, _, cancel := rig.subscribe()
	defer cancel()
	rig.issuer.failWith(ErrAccessRequired)

	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)

	require.Equal(t, ErrAccessRequired, err)
	require.Empty(t, watch.told(), "a failure that a person ends elsewhere is not a status")
	rig.issuer.failWith(nil)
	rig.step(2 * time.Second)
	require.Equal(t, "tok-1", token(rig.lease()), "it is asked again, in case access was granted")
}

// The registry tells the plugin what the lease source could not serve as the class that the plugin can act on.
func TestAGenerationTellsAPluginThatAccessIsRequiredAndThatACredentialIsUnavailableWithoutAnyText(t *testing.T) {
	rig := newCacheRig(t)
	gen := NewGeneration(testPlugin, rig.cache, nil)
	t.Cleanup(gen.Close)
	set := prepareAndCommit(t, gen, "conn", map[string]CredentialID{"api": rig.id})
	ref := set.Sources()[0].Ref

	rig.issuer.failWith(ErrAccessRequired)
	_, err := gen.Get(t.Context(), ref, nil)
	var failure *credential.FailureError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, credential.ErrAccessRequired, failure.Kind)
	require.Equal(t, "api", failure.Slot)

	rig.step(2 * time.Second)
	rig.issuer.failWith(nil)
	rig.step(0)
	rig.clock.skip(time.Hour)
	rig.issuer.failWith(errBackendPanic)
	_, err = gen.Get(t.Context(), ref, nil)
	require.Equal(t, codes.Unavailable, status.Code(err), "a credential that cannot be issued now is told as unavailable")
	requireNoText(t, err, "what the plugin is told")
}

// Close waits for a retirement that the goroutine of a Release is making, as it waits for the attempts and the timers: a backend
// that is torn down when Close returns is not told of a lease afterwards. The bubble tells whether Close waits: Wait returns when
// every goroutine in it is blocked, which is when the retirement is held at the backend and Close is at its join, and a Close that
// does not wait for the retirement has returned by then.
func TestLeaseCacheCloseWaitsForARetirementThatAReleaseBegan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCacheRig(t)
		held := rig.lease()
		rig.reject(held)
		rig.settle()
		holding := newGate()
		defer holding.open()
		var first atomic.Bool
		rig.issuer.onRetire = func() {
			if first.CompareAndSwap(false, true) {
				holding.pass()
			}
		}
		go rig.cache.Release(held) // the retirement of the lease that was rejected, held at the backend
		awaitSignal(t, holding.entered, "the retirement is at the backend")
		closed := make(chan struct{})
		go func() {
			rig.cache.Close()
			close(closed)
		}()

		synctest.Wait()
		select {
		case <-closed:
			require.FailNow(t, "Close returned while a retirement was at the backend")
		default:
		}

		holding.open()

		awaitSignal(t, closed, "Close returns once the retirement has")
		require.Len(t, rig.issuer.retiredLeases(), 2, "the lease that was rejected, and the replacement that Close retired")
	})
}

// Forget ends the entries that it picks out, as Close ends all of them, and no others.
func TestLeaseCacheForgetEndsTheEntriesThatMatchWithTheirLeasesAndSubscribersAndLeavesTheRest(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	other := Requester{Plugin: "another-plugin", Connection: "conn", Slot: "api"}
	rig.recipes.add(other.Plugin, rig.id, longLivedRecipe())
	watch, _, cancel := rig.subscribe()
	defer cancel()
	kept := newWatcher()
	_, endKept, err := rig.cache.Subscribe(t.Context(), other, rig.id, kept.notify)
	require.NoError(t, err)
	defer endKept()
	held := rig.lease()
	elsewhere, err := rig.cache.Lease(t.Context(), other, rig.id)
	require.NoError(t, err)
	defer rig.cache.Release(elsewhere)
	require.Equal(t, credential.StatusActive, watch.next(t).Status)
	require.Equal(t, credential.StatusActive, kept.next(t).Status)

	rig.cache.Forget(func(plugin string, id CredentialID, issuer credential.IssuerRef) (RetireCause, bool) {
		return CauseRecipeDeleted, plugin == testPlugin && id == rig.id && issuer == testRecipe().Issuer
	})

	require.Equal(t, []credential.ReplacementStatus{credential.StatusUnbound}, statuses(watch.told()), "its subscribers are told that it is gone")
	require.Empty(t, kept.told(), "and the others are told nothing")
	_, ok := rig.current()
	require.False(t, ok, "its lease is not the current one any more")
	_, ok = rig.cache.Current(t.Context(), other, rig.id)
	require.True(t, ok, "and the other plugin's is")
	require.Equal(t, "tok-1", token(held), "a copy that was handed out is intact")
	require.Empty(t, rig.issuer.retiredLeases(), "the lease is retired when its last copy is given back")
	rig.cache.Release(held)
	require.Len(t, rig.issuer.retiredLeases(), 1)
	require.True(t, wiped(held.Material["token"]))

	asked := rig.recipes.timesAsked()
	rig.recipes.add(rig.who.Plugin, rig.id, longLivedRecipe())
	_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.NoError(t, err, "a call that follows asks the recipe book again, and a recipe that is there is served")
	require.Equal(t, asked+1, rig.recipes.timesAsked())
}

// An attempt that is under way when its entry is forgotten is ended, and what it returns is not served: it is retired as a lease
// that never was. A caller that waited for it asks the recipe book again, and is served by the attempt of the entry that follows.
func TestLeaseCacheForgetEndsTheAttemptThatIsUnderWayAndDropsWhatItReturns(t *testing.T) {
	rig := newCacheRig(t)
	ended, next := newGate(), newGate()
	defer ended.open()
	defer next.open()
	rig.issuer.script(issuerStep{hold: ended, deaf: true}, issuerStep{hold: next})
	retired := make(chan struct{}, 4)
	rig.issuer.onRetire = func() { retired <- struct{}{} }
	answer := make(chan error, 1)
	go func() {
		lease, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
		if err == nil {
			defer rig.cache.Release(lease)
			if token(lease) != "tok-2" {
				err = ErrUnavailable
			}
		}
		answer <- err
	}()
	awaitSignal(t, ended.entered, "the issue is at the backend")

	rig.cache.Forget(func(string, CredentialID, credential.IssuerRef) (RetireCause, bool) { return CauseRecipeDeleted, true })

	awaitSignal(t, next.entered, "the caller that waited asks again, and the attempt of the new entry is at the backend")
	require.Error(t, rig.issuer.call(0).ctx.Err(), "the attempt of the forgotten entry was ended")
	ended.open() // it returns what it made, which nobody is served
	awaitSignal(t, retired, "what the ended attempt returned is retired")
	next.open()
	require.NoError(t, await(t, answer, "the caller that waited"), "and the caller is served what the new entry's attempt made")
	rig.settle()
	require.True(t, wiped(rig.issuer.lease(0).token), "what the ended attempt returned was wiped")
	require.False(t, rig.issuer.retiredLeases()[0].served, "and retired as a lease that was never served")
}

// A failure that trying again cannot mend, such as a result that the SDK refused, parks the recipe at the first failure: the plugin is
// told that attention is needed, no attempt follows however long the clock goes on, and the recipe is attempted again only once a
// person has acted.
func TestLeaseCacheAFailureThatNoRetryMendsParksTheRecipeAtTheFirstFailureAndNoAttemptFollows(t *testing.T) {
	rig := newCacheRig(t)
	watch, _, cancel := rig.subscribe()
	defer cancel()
	rig.issuer.failWith(ErrPermanent)

	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)

	require.Equal(t, ErrSignInRequired, err, "what the plugin can act on is that attention is needed")
	require.Equal(t, []credential.ReplacementStatus{credential.StatusNeedsInteraction}, statuses(watch.told()))
	require.Equal(t, 1, rig.issuer.callCount())
	rig.issuer.failWith(nil)
	rig.step(24 * time.Hour) // a timer that fell due in a day would have started an attempt
	require.Equal(t, 1, rig.issuer.callCount(), "no attempt follows, however long it is")
	_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.Equal(t, ErrSignInRequired, err)
	require.Equal(t, 1, rig.issuer.callCount(), "and a caller does not make one")

	require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id), "a person acted")
	rig.settle()
	require.Equal(t, "tok-1", token(rig.lease()), "and the recipe is attempted again: the first lease that was made")
}

// A renewal that is refused for good parks the recipe as well, and the lease that is still good is served until it ends, as it is
// when a person is needed.
func TestLeaseCacheARenewalThatIsRefusedForGoodLeavesTheLeaseServedUntilItEndsAndThenNeedsAttention(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	watch, _, cancel := rig.subscribe()
	defer cancel()
	held := rig.lease()
	defer rig.cache.Release(held)
	require.Equal(t, credential.StatusActive, watch.next(t).Status)
	rig.issuer.script(issuerStep{err: ErrPermanent})

	rig.step(70 * time.Second) // the renewal is refused for good, and the lease is still good
	require.Empty(t, watch.told(), "nothing is published while the lease is served")
	still := rig.lease()
	require.Equal(t, "tok-1", token(still))
	rig.cache.Release(still)
	calls := rig.issuer.callCount()
	rig.walk(31 * time.Second)

	require.Equal(t, []credential.ReplacementStatus{credential.StatusNeedsInteraction}, statuses(watch.told()))
	require.Equal(t, calls, rig.issuer.callCount(), "and the issuer was not asked again")
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.Equal(t, ErrSignInRequired, err)
}

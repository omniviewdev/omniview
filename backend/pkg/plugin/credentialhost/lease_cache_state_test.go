package credentialhost

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// State says where the lease of a recipe stands without asking anybody, and Observe tells a function of each recipe whose state
// changed. Both are read on the clock of the rig, which moves when the test says so. What the observer is told is decided by the
// events of the cache: the tests that are about which changes are noted keep the goroutine that tells from running, so that the notes
// are read where they are made, and the ones that are about the telling wait for what it tells. The time that a wait gives is only the
// backstop that fails the test.

// awaitKey waits for the observer to have been told of a recipe.
func awaitKey(t *testing.T, told <-chan entryKey) entryKey {
	t.Helper()
	select {
	case key := <-told:
		return key
	case <-time.After(30 * time.Second):
		t.Fatal("nothing came of: the observer was told of a recipe")
		return entryKey{}
	}
}

func (r *cacheRig) state() LeaseState { return r.cache.State(r.who.Plugin, r.id) }

// key is the entry of the rig's recipe.
func (r *cacheRig) key() entryKey { return entryKey{plugin: r.who.Plugin, id: r.id} }

// noting makes the rig's cache note the changes of state for an observer without the goroutine that tells it: what is noted waits in
// the set of recipes that are to be told of, which the returned function reads and empties, so that the test sees exactly which
// operations note which recipes. The observer is the one that a later Observe of the test gives.
func (r *cacheRig) noting() func() []entryKey {
	r.t.Helper()
	r.cache.mu.Lock()
	r.cache.observer = func(string, CredentialID) {}
	r.cache.mu.Unlock()
	return func() []entryKey {
		r.cache.mu.Lock()
		defer r.cache.mu.Unlock()
		noted := make([]entryKey, 0, len(r.cache.pending))
		for key := range r.cache.pending {
			noted = append(noted, key)
		}
		clear(r.cache.pending)
		return noted
	}
}

func TestLeaseCacheStateHasNothingToSayOfARecipeThatNothingAskedALeaseOf(t *testing.T) {
	rig := newCacheRig(t)

	require.Equal(t, LeaseState{}, rig.state(), "no entry, and no field that says anything")
	require.Equal(t, LeaseState{}, rig.cache.State("another-plugin", rig.id), "another plugin's recipe is not this one")
	require.Equal(t, LeaseState{}, rig.cache.State(rig.who.Plugin, "issue-unknown"))
	require.Zero(t, rig.cache.entryCount(), "reading the state makes no entry")
	require.Zero(t, rig.issuer.callCount(), "and asks nobody")
	require.Zero(t, rig.recipes.timesAsked())
}

func TestLeaseCacheStateSaysIssuingUntilALeaseLandsAndThenActiveUntilItsExpiry(t *testing.T) {
	rig := newCacheRig(t)
	start := rig.clock.Now()
	_, _, cancel := rig.subscribe()
	defer cancel()

	state := rig.state()
	require.True(t, state.Entry, "a subscription makes the entry")
	require.Equal(t, credential.StatusIssuing, state.Status)
	require.False(t, state.Served)
	require.True(t, state.Expires.IsZero())
	require.False(t, state.Renewing)
	require.Equal(t, ParkNone, state.Parked)
	require.NoError(t, state.Failure)
	require.Zero(t, rig.issuer.callCount(), "and starts no attempt")

	held := rig.lease()
	defer rig.cache.Release(held)

	state = rig.state()
	require.True(t, state.Entry)
	require.Equal(t, credential.StatusActive, state.Status)
	require.True(t, state.Served)
	require.True(t, state.Expires.Equal(start.Add(100*time.Second)), "the expiry that the issuer gave: %s", state.Expires)
	require.False(t, state.Renewing)
	require.Equal(t, ParkNone, state.Parked)
	require.NoError(t, state.Failure)
}

func TestLeaseCacheStateSaysRenewingWhileTheLeaseThatIsServedIsBeingExtendedAndTheNewExpiryAfter(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	start := rig.clock.Now()
	held := rig.lease()
	defer rig.cache.Release(held)
	parked := newGate()
	defer parked.open()
	rig.issuer.script(issuerStep{hold: parked})

	rig.clock.Advance(70 * time.Second)
	awaitSignal(t, parked.entered, "the renewal is at the backend")

	state := rig.state()
	require.True(t, state.Served, "the lease that is served goes on being served")
	require.True(t, state.Renewing)
	require.True(t, state.Expires.Equal(start.Add(100*time.Second)), "until the expiry that it had")
	require.Equal(t, credential.StatusActive, state.Status)

	parked.open()
	rig.settle()

	state = rig.state()
	require.True(t, state.Served)
	require.False(t, state.Renewing, "the renewal is over")
	require.True(t, state.Expires.Equal(start.Add(170*time.Second)), "and the lease runs until the expiry of the renewal: %s", state.Expires)
	require.NoError(t, state.Failure)
}

func TestLeaseCacheStateSaysExpiredOnceTheLeaseEndedAndHowTheLastAttemptFailed(t *testing.T) {
	for name, failure := range map[string]error{
		"the issuer is not available":   ErrUnavailable,
		"access is required":            ErrAccessRequired,
		"the issuer has not the recipe": ErrNotConfigured,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			held := rig.lease()
			defer rig.cache.Release(held)
			rig.issuer.failWith(failure)

			rig.walk(100 * time.Second)

			state := rig.state()
			require.True(t, state.Entry)
			require.Equal(t, credential.StatusExpired, state.Status)
			require.False(t, state.Served, "a lease that ended is not served")
			require.True(t, state.Expires.IsZero())
			require.Equal(t, ParkNone, state.Parked, "the host keeps trying")
			require.ErrorIs(t, state.Failure, failure, "and says how the last attempt failed")
		})
	}
}

func TestLeaseCacheStateSaysHowTheFirstAttemptFailedWhileNoLeaseHasLandedAndForgetsItOnceOneHas(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.failWith(ErrAccessRequired)

	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrAccessRequired)

	state := rig.state()
	require.True(t, state.Entry)
	require.Equal(t, credential.StatusIssuing, state.Status, "there is no lease, and the host tries again after a wait")
	require.False(t, state.Served)
	require.Equal(t, ParkNone, state.Parked)
	require.ErrorIs(t, state.Failure, ErrAccessRequired)

	rig.issuer.failWith(nil)
	rig.walk(3 * time.Second)

	state = rig.state()
	require.True(t, state.Served, "the next attempt made a lease")
	require.NoError(t, state.Failure, "and the failure is forgotten")
}

func TestLeaseCacheStateSaysParkedUntilAResetAndAParkedEntryHasNoFailureToTell(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.failWith(ErrSignInRequired)
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrSignInRequired)

	state := rig.state()
	require.Equal(t, ParkSignIn, state.Parked)
	require.Equal(t, credential.StatusNeedsInteraction, state.Status)
	require.False(t, state.Served)
	require.NoError(t, state.Failure, "what it waits for is a person, and nothing is said of an attempt")

	rig.issuer.failWith(nil)
	require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id))
	rig.settle()

	state = rig.state()
	require.Equal(t, ParkNone, state.Parked, "a reset ends it")
	require.True(t, state.Served, "and the attempt that it made landed")
	require.Equal(t, credential.StatusActive, state.Status)
}

func TestLeaseCacheStateSaysParkedWhileTheLeaseThatIsServedIsStillServedAndExpiredOnceItEnds(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	start := rig.clock.Now()
	held := rig.lease()
	defer rig.cache.Release(held)
	rig.issuer.failWith(ErrSignInRequired) // the renewal needs a person

	rig.step(70 * time.Second)

	state := rig.state()
	require.Equal(t, ParkSignIn, state.Parked, "the host stopped asking the issuer")
	require.True(t, state.Served, "and what it holds is served until it ends")
	require.True(t, state.Expires.Equal(start.Add(100*time.Second)))
	require.Equal(t, credential.StatusActive, state.Status)

	rig.step(30 * time.Second)

	state = rig.state()
	require.Equal(t, ParkSignIn, state.Parked)
	require.False(t, state.Served)
	require.Equal(t, credential.StatusNeedsInteraction, state.Status, "what it waits for, once the lease ended, is a person")
}

// A parked entry answers the plugin that asks the same whatever parked it, and says to a person what did: the issuer needs a person, the
// issuer refused for good what it was asked or made, or the target rejected a lease and then its replacement. A reset ends it.
func TestLeaseCacheStateSaysWhatParkedTheEntry(t *testing.T) {
	for name, tc := range map[string]struct {
		park func(t *testing.T, rig *cacheRig)
		want ParkReason
	}{
		"the issuer needs a person": {func(t *testing.T, rig *cacheRig) {
			rig.issuer.failWith(ErrSignInRequired)
			_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
			require.ErrorIs(t, err, ErrSignInRequired)
		}, ParkSignIn},
		"the issuer refuses for good what it was asked": {func(t *testing.T, rig *cacheRig) {
			rig.issuer.failWith(ErrPermanent)
			_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
			require.ErrorIs(t, err, ErrSignInRequired, "a plugin is told that attention is needed, as when a person is")
		}, ParkRefused},
		"the target rejects a lease and then its replacement": {func(_ *testing.T, rig *cacheRig) {
			rig.issuer.ttl = time.Hour
			first := rig.lease()
			defer rig.cache.Release(first)
			rig.reject(first)
			rig.settle()
			second := rig.lease()
			defer rig.cache.Release(second)
			rig.reject(second)
		}, ParkRejected},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)

			tc.park(t, rig)

			require.Equal(t, tc.want, rig.state().Parked)
			_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
			require.Equal(t, ErrSignInRequired, err, "and a caller is answered the same")
			rig.issuer.failWith(nil)
			require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id))
			rig.settle()
			require.Equal(t, ParkNone, rig.state().Parked, "a reset ends it")
		})
	}
}

// The rejection of the lease that a parked entry still serves withdraws it and leaves the entry parked for what parked it, and not for
// the rejection.
func TestLeaseCacheTheRejectionOfTheLeaseThatAParkedEntryStillServesDoesNotChangeWhatParkedIt(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	held := rig.lease()
	defer rig.cache.Release(held)
	rig.issuer.script(issuerStep{err: ErrPermanent})
	rig.step(70 * time.Second) // the renewal is refused for good, and the lease is still good
	require.Equal(t, ParkRefused, rig.state().Parked)

	rig.reject(held)
	rig.settle()

	require.Equal(t, ParkRefused, rig.state().Parked)
	require.False(t, rig.state().Served, "the lease that was rejected is withdrawn")
}

func TestLeaseCacheStateSaysExpiredForALeaseThatReachedItsExpiryWhetherOrNotItsTimerRan(t *testing.T) {
	rig := newCacheRig(t)
	held := rig.lease()
	defer rig.cache.Release(held)

	rig.clock.skip(101 * time.Second) // the timers of a machine that was busy did not run

	state := rig.state()
	require.False(t, state.Served, "Lease does not serve it either")
	require.True(t, state.Expires.IsZero())
	require.Equal(t, credential.StatusExpired, state.Status)
	_, ok := rig.current()
	require.False(t, ok)
}

func TestLeaseCacheStateIsNothingAgainOnceTheEntryWasEvictedForBeingIdle(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	held := rig.lease()
	rig.cache.Release(held)
	require.True(t, rig.state().Served)

	rig.clock.Advance(idleTimeout)

	require.Zero(t, rig.cache.entryCount())
	require.Equal(t, LeaseState{}, rig.state(), "the lease was dropped with the entry")
}

func TestLeaseCacheEveryChangeOfStateIsNotedForTheObserverOnceAndABeginningOrEndOfARenewalIsNot(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	noted := rig.noting()
	want := []entryKey{rig.key()}

	require.Empty(t, noted())
	_, _, cancel := rig.subscribe()
	cancel()
	require.Equal(t, want, noted(), "the entry was made")

	held := rig.lease()
	defer rig.cache.Release(held)
	require.Equal(t, want, noted(), "and a lease landed: the recipe is noted once for the two")

	parked := newGate()
	defer parked.open()
	rig.issuer.script(issuerStep{hold: parked})
	rig.clock.Advance(70 * time.Second)
	awaitSignal(t, parked.entered, "the renewal is at the backend")
	require.Empty(t, noted(), "the beginning of a renewal is not a change of the lease")

	parked.open()
	rig.settle()
	require.Equal(t, want, noted(), "the renewal that landed published a new revision")

	rig.issuer.failWith(ErrUnavailable)
	rig.step(70 * time.Second) // the next renewal, which fails
	require.Equal(t, want, noted(), "an attempt that failed")

	rig.issuer.failWith(ErrSignInRequired)
	rig.walk(60 * time.Second)
	require.Equal(t, want, noted(), "an entry that was parked")

	rig.issuer.failWith(nil)
	require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id))
	rig.settle()
	require.Equal(t, want, noted(), "an entry that was reset")
	require.False(t, rig.cache.Reset(rig.who.Plugin, rig.id), "a reset of an entry that is not parked changes nothing")
	require.Empty(t, noted())

	rig.cache.Forget(func(string, CredentialID, credential.IssuerRef) (RetireCause, bool) { return CauseRecipeDeleted, true })
	require.Equal(t, want, noted(), "an entry that was forgotten")
}

// A lease that cannot be renewed is replaced by another that the issuer makes, and a lease that is not replaced ends: both are changes that a window
// that lists the recipe has to be told of, as it is told of a renewal (a window that is not told shows the lease it read, until a person asks again).
func TestLeaseCacheTheNewLeaseThatReplacesOneThatCannotBeRenewedAndTheEndOfALeaseAreNotedForTheObserver(t *testing.T) {
	rig := newCacheRig(t)
	start := rig.clock.Now()
	noted := rig.noting()
	want := []entryKey{rig.key()}

	held := rig.lease()
	rig.cache.Release(held)
	require.Equal(t, want, noted(), "the entry was made and a lease landed")
	require.True(t, rig.state().Expires.Equal(start.Add(100*time.Second)), "the lease lives 100 s")

	rig.step(70 * time.Second) // the middle of the 60 to 80 s in which the host asks for another: the lease cannot be renewed, so it is a new issue
	require.Equal(t, want, noted(), "the new lease that replaced it")
	require.True(t, rig.state().Expires.Equal(start.Add(170*time.Second)), "it ends later than the one it replaced: %s", rig.state().Expires)
	require.Equal(t, 2, rig.issuer.callCount(), "an issue, and not a renewal")

	rig.issuer.failWith(ErrSignInRequired)
	rig.step(70 * time.Second) // the next ask, which parks the entry: the lease that is served goes on being served
	require.Equal(t, want, noted(), "an entry that was parked with a lease that it still serves")
	require.True(t, rig.state().Served)

	rig.step(30 * time.Second) // the instant the lease that is served ends
	require.Equal(t, want, noted(), "the lease reached its expiry and no other was made")
	state := rig.state()
	require.False(t, state.Served)
	require.Equal(t, credential.StatusNeedsInteraction, state.Status, "an entry that waits for a person is told so when its lease ends")
}

func TestLeaseCacheTheEvictionOfAnIdleEntryIsNotedForTheObserver(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	held := rig.lease()
	rig.cache.Release(held)
	noted := rig.noting()
	require.Empty(t, noted())

	rig.clock.Advance(idleTimeout)

	require.Equal(t, []entryKey{rig.key()}, noted())
}

func TestLeaseCacheTheObserverIsToldOnceOfARecipeWhoseStateChangedSeveralTimesAndNothingMoreAfterClose(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	rig.noting() // the notes wait for the observer that is given below
	held := rig.lease()
	defer rig.cache.Release(held)
	rig.reject(held)
	rig.settle()
	rig.cache.mu.Lock()
	require.Len(t, rig.cache.pending, 1, "the entry was made, a lease landed, it was withdrawn and another landed: all one recipe")
	rig.cache.mu.Unlock()
	told := make(chan entryKey, 64)

	rig.cache.Observe(func(plugin string, id CredentialID) { told <- entryKey{plugin: plugin, id: id} })

	require.Equal(t, rig.key(), awaitKey(t, told), "the observer is told of the recipe that was noted")
	rig.cache.Close()
	require.Empty(t, told, "and of nothing more, whatever Close published when it ended every entry")
}

func TestLeaseCacheTheObserverIsCalledWithNoLockOfTheCacheHeldSoItMayReadTheState(t *testing.T) {
	rig := newCacheRig(t)
	states := make(chan LeaseState, 64)
	rig.cache.Observe(func(plugin string, id CredentialID) { states <- rig.cache.State(plugin, id) })

	held := rig.lease()
	defer rig.cache.Release(held)

	select {
	case state := <-states:
		require.True(t, state.Entry, "the observer read the state of the entry that was made")
	case <-time.After(30 * time.Second):
		t.Fatal("nothing came of: the observer was told of a recipe")
	}
}

func TestLeaseCacheAnObserverThatPanicsDoesNotEndTheTellingAndItsPanicIsNotKept(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	told := make(chan entryKey, 64)
	panicking := make(chan struct{}, 1)
	var calls atomic.Int32
	rig.cache.Observe(func(plugin string, id CredentialID) {
		if calls.Add(1) == 1 {
			panicking <- struct{}{}
			panic("the observer failed: " + canarySource)
		}
		told <- entryKey{plugin: plugin, id: id}
	})
	held := rig.lease()
	rig.cache.Release(held)
	awaitSignal(t, panicking, "the observer is told for the first time, and panics")

	rig.clock.Advance(idleTimeout) // an eviction, which is noted after the telling that panicked began

	require.Equal(t, rig.key(), awaitKey(t, told), "a telling that came after the panic was made")
	require.GreaterOrEqual(t, calls.Load(), int32(2))
}

func TestLeaseCacheObserveOfNilNotesNothingAndAnObserverThatIsGivenAfterCloseStartsNoGoroutine(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	told := make(chan entryKey, 64)
	rig.cache.Observe(func(plugin string, id CredentialID) { told <- entryKey{plugin: plugin, id: id} })
	held := rig.lease()
	rig.cache.Release(held)
	awaitKey(t, told)

	rig.cache.Observe(nil)
	rig.cache.mu.Lock()
	require.Empty(t, rig.cache.pending, "what was waiting for an observer that is gone is dropped")
	rig.cache.mu.Unlock()
	rig.clock.Advance(idleTimeout)
	rig.cache.mu.Lock()
	require.Empty(t, rig.cache.pending, "and a change that comes when there is none is noted for nobody")
	rig.cache.mu.Unlock()

	other := newCacheRig(t)
	other.cache.Close()
	other.cache.Observe(func(string, CredentialID) { t.Error("an observer was told after Close") })
	other.cache.mu.Lock()
	require.False(t, other.cache.watching)
	require.Nil(t, other.cache.observer)
	other.cache.mu.Unlock()
}

func TestLeaseCacheCloseWaitsForTheObserverThatIsBeingToldAndTheGoroutineEndsWithIt(t *testing.T) {
	rig := newCacheRig(t)
	entered := make(chan struct{}, 4)
	let := make(chan struct{})
	var returned atomic.Bool
	rig.cache.Observe(func(string, CredentialID) {
		entered <- struct{}{}
		<-let
		returned.Store(true)
	})
	held := rig.lease()
	defer rig.cache.Release(held)
	awaitSignal(t, entered, "the observer is being told")

	closed := make(chan struct{})
	go func() {
		rig.cache.Close()
		close(closed)
	}()
	waitUntil(t, func() bool {
		rig.cache.mu.Lock()
		defer rig.cache.mu.Unlock()
		return rig.cache.closed
	}, "the cache is closing")
	close(let)
	awaitSignal(t, closed, "Close returned")

	require.True(t, returned.Load(), "Close returned only once the observer had")
}

// waitUntil waits until the condition holds, which a goroutine of the cache makes true: it is polled, and the time that it gives is only
// the backstop that fails the test.
func waitUntil(t *testing.T, condition func() bool, what string) {
	t.Helper()
	backstop := time.Now().Add(30 * time.Second)
	for !condition() {
		if time.Now().After(backstop) {
			t.Fatalf("nothing came of: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

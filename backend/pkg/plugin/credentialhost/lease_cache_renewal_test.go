package credentialhost

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// walk moves the clock by total in steps of a second, and after each waits for the attempts that the timers that fell due
// started. An attempt arms the timers that follow it when it lands, so a step that is longer than the time to the next of
// them would pass it.
func (r *cacheRig) walk(total time.Duration) {
	r.t.Helper()
	for range int(total / time.Second) {
		r.step(time.Second)
	}
}

func TestLeaseCacheRenewalStartsBetweenTheStatedFractionsOfTheLifeAndAnEarlierHintOnlyBringsItForwardWithinThem(t *testing.T) {
	cache := newLeaseCache(nil, nil, newFakeClock())
	t.Cleanup(cache.Close)
	now := cache.clock.Now()
	life := 100 * time.Second
	for name, tc := range map[string]struct {
		jitter float64
		hint   time.Duration
		want   time.Duration
	}{
		"the earliest point":                 {0, 0, 60 * time.Second},
		"the middle":                         {0.5, 0, 70 * time.Second},
		"as late as the range goes":          {math.Nextafter(1, 0), 0, 80 * time.Second},
		"a hint that is earlier is taken":    {math.Nextafter(1, 0), 65 * time.Second, 65 * time.Second},
		"a hint before the earliest point":   {math.Nextafter(1, 0), 10 * time.Second, 60 * time.Second},
		"a hint that is later is not taken":  {0, 90 * time.Second, 60 * time.Second},
		"a hint in the past":                 {0.5, -time.Hour, 60 * time.Second},
		"a hint after the lease is over":     {0.5, 10 * time.Hour, 70 * time.Second},
		"a hint that is where the jitter is": {0.5, 70 * time.Second, 70 * time.Second},
		"a hint just after the earliest":     {0.5, 61 * time.Second, 61 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			cache.jitter = func() float64 { return tc.jitter }
			var hint time.Time
			if tc.hint != 0 {
				hint = now.Add(tc.hint)
			}

			got := cache.renewDelay(life, hint, now)

			require.InDelta(t, tc.want.Seconds(), got.Seconds(), 0.001)
		})
	}
}

func TestLeaseCacheTheBackoffGrowsFromTwoSecondsToAMinuteAndIsChangedByAtMostAFifthEitherWay(t *testing.T) {
	cache := newLeaseCache(nil, nil, newFakeClock())
	t.Cleanup(cache.Close)
	for name, tc := range map[string]struct {
		jitter  float64
		seconds []float64
	}{
		"the shortest": {0, []float64{1.6, 3.2, 6.4, 12.8, 25.6, 48, 48, 48}},
		"unchanged":    {0.5, []float64{2, 4, 8, 16, 32, 60, 60, 60}},
		"the longest":  {math.Nextafter(1, 0), []float64{2.4, 4.8, 9.6, 19.2, 38.4, 60, 60, 60}},
	} {
		t.Run(name, func(t *testing.T) {
			cache.jitter = func() float64 { return tc.jitter }
			for n, seconds := range tc.seconds {
				require.InDelta(t, seconds, cache.backoff(n+1).Seconds(), 0.001, "after %d failures", n+1)
			}
		})
	}
	require.Equal(t, backoffMax, newLeaseCacheWithJitter(t, 0.5).backoff(100000), "no number of failures goes beyond the bound")
}

// newLeaseCacheWithJitter is a cache with nothing behind it and a jitter that does not change.
func newLeaseCacheWithJitter(t *testing.T, jitter float64) *LeaseCache {
	t.Helper()
	cache := newLeaseCache(nil, nil, newFakeClock())
	cache.jitter = func() float64 { return jitter }
	t.Cleanup(cache.Close)
	return cache
}

func TestLeaseCacheARenewalStartsWhereTheJitterPutsItAndAnIssueTakesItsPlaceForALeaseThatCannotBeRenewed(t *testing.T) {
	for name, tc := range map[string]struct {
		jitter     float64
		quiet, due time.Duration
	}{
		"the earliest point": {0, 59 * time.Second, time.Second},
		"the middle":         {0.5, 69 * time.Second, 2 * time.Second},
		"the latest":         {math.Nextafter(1, 0), 79 * time.Second, time.Second},
	} {
		for _, renewable := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, renewable %t", name, renewable), func(t *testing.T) {
				rig := newCacheRig(t)
				rig.cache.jitter = func() float64 { return tc.jitter }
				rig.issuer.renewable = renewable
				held := rig.lease()
				defer rig.cache.Release(held)

				rig.clock.Advance(tc.quiet)

				require.False(t, rig.running(), "nothing is attempted before the point")
				require.Equal(t, 1, rig.issuer.callCount())
				rig.step(tc.due)
				require.Equal(t, 2, rig.issuer.callCount(), "and one is attempted at it, before the lease is over")
				require.Equal(t, renewable, rig.issuer.call(1).renew, "a renewal for a lease that can be renewed, an issue for one that cannot")
			})
		}
	}
}

func TestLeaseCacheAnIssuersHintBringsTheRenewalForwardButNotBeforeTheEarliestPoint(t *testing.T) {
	for name, tc := range map[string]struct {
		hint, quiet, due time.Duration
	}{
		"a hint within the range": {65 * time.Second, 64 * time.Second, 2 * time.Second},
		"a hint before the range": {time.Second, 59 * time.Second, 2 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.cache.jitter = func() float64 { return math.Nextafter(1, 0) } // the latest point of the range: 80 s
			rig.issuer.renewable = true
			rig.issuer.script(issuerStep{shape: func(i *Issued) { i.RenewAfter = rig.clock.Now().Add(tc.hint) }})
			held := rig.lease()
			defer rig.cache.Release(held)

			rig.clock.Advance(tc.quiet)
			require.False(t, rig.running())
			rig.step(tc.due)

			require.Equal(t, 2, rig.issuer.callCount())
			require.True(t, rig.issuer.call(1).renew)
		})
	}
}

func TestLeaseCacheARenewalPublishesANewerRevisionBeforeTheLeaseExpiresAndNothingThatWasHandedOutChanges(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	watch, snapshot, cancel := rig.subscribe()
	defer cancel()
	require.Equal(t, credential.StatusIssuing, snapshot.Status, "an entry that has no lease is being issued")
	old := rig.lease()
	active := watch.next(t)
	require.Equal(t, credential.StatusActive, active.Status)
	require.Equal(t, old.Revision, active.Revision, "the revision of a lease is the one it was published at")
	require.Greater(t, active.Revision, snapshot.Revision)
	expiry, _ := old.Expiry.ExpiresAt()

	rig.step(70 * time.Second)

	renewed := watch.next(t)
	require.Equal(t, credential.StatusActive, renewed.Status)
	require.Greater(t, renewed.Revision, active.Revision, "a renewal publishes a newer revision")
	require.True(t, rig.clock.Now().Before(expiry), "and it does before the lease it replaces is over")
	require.Empty(t, watch.told())
	served := rig.lease()
	require.Equal(t, renewed.Revision, served.Revision)
	require.Equal(t, old.Handle, served.Handle, "a renewal in place is the same lease at a new revision")
	require.Equal(t, "tok-2", token(served))
	require.Equal(t, "tok-1", token(old), "the copy that was handed out is not changed by it")
	require.True(t, wiped(rig.issuer.lease(0).token) && wiped(rig.issuer.lease(0).state) && wiped(rig.issuer.lease(0).revocation), "the lease that the cache kept is wiped at once")
	require.Empty(t, rig.issuer.retiredLeases(), "a renewal in place retires nothing")
	identity, ok := rig.current()
	require.True(t, ok)
	require.Equal(t, renewed.Revision, identity.Revision)
	call := rig.issuer.call(1)
	require.True(t, call.renew)
	require.Equal(t, old.Handle, call.handle, "the renewal names the lease by its handle, revision and the issuer's state")
	require.Equal(t, old.Revision, call.revision)
	require.Equal(t, "state-1", call.state)
}

func TestLeaseCacheAnIssueReplacesALeaseThatCannotBeRenewedAndTheOldOneIsRetiredWhenItsLastCopyIsGivenBack(t *testing.T) {
	rig := newCacheRig(t)
	watch, _, cancel := rig.subscribe()
	defer cancel()
	old := rig.lease()
	require.Equal(t, credential.StatusActive, watch.next(t).Status)

	rig.step(70 * time.Second)

	replaced := watch.next(t)
	require.Equal(t, credential.StatusActive, replaced.Status)
	served := rig.lease()
	require.Equal(t, replaced.Revision, served.Revision)
	require.NotEqual(t, old.Handle, served.Handle, "an issue is a new lease: it has a new handle")
	require.Equal(t, "tok-2", token(served))
	require.Equal(t, "tok-1", token(old))
	require.True(t, wiped(rig.issuer.lease(0).token), "the lease that was replaced is wiped, though a copy of it is out")
	require.Empty(t, rig.issuer.retiredLeases(), "and it is retired when the copy is given back")

	rig.cache.Release(old)

	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1)
	require.True(t, retired[0].served)
	require.Equal(t, old.Revision, retired[0].revision)
	require.Equal(t, "revocation-1", retired[0].revocation)
	rig.cache.Release(served)
}

func TestLeaseCacheARenewalThatFailsIsAttemptedAgainAsAnIssue(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	held := rig.lease()
	defer rig.cache.Release(held)
	rig.issuer.script(issuerStep{err: errors.New(canarySource)})

	rig.step(70 * time.Second)
	require.True(t, rig.issuer.call(1).renew)
	rig.step(2 * time.Second)

	require.Equal(t, 3, rig.issuer.callCount())
	require.False(t, rig.issuer.call(2).renew, "after a renewal that failed a new lease is asked for: the issuer may not renew it again")
	require.Equal(t, "tok-2", token(rig.lease()))
}

// An expired lease is not served, EXPIRED is published and what Lease answers is decided by what the last failure was.
func TestLeaseCacheWhenTheLeaseRunsOutWithNoReplacementEXPIREDIsPublishedAndLeaseAnswersByTheLastFailure(t *testing.T) {
	for name, tc := range map[string]struct {
		failure, answer error
		retries         bool
	}{
		"the issuer needs a person":            {ErrSignInRequired, ErrSignInRequired, false},
		"the issuer cannot issue the recipe":   {ErrNotConfigured, ErrNotConfigured, true},
		"the issuer failed":                    {errors.New(canarySource), ErrUnavailable, true},
		"the issuer failed in its own context": {fmt.Errorf("%w: %s", context.DeadlineExceeded, canarySource), ErrUnavailable, true},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.issuer.renewable = true
			watch, _, cancel := rig.subscribe()
			defer cancel()
			held := rig.lease()
			defer rig.cache.Release(held)
			active := watch.next(t)
			rig.issuer.failWith(tc.failure)

			rig.walk(99 * time.Second)

			require.Empty(t, watch.told(), "nothing is published while the lease is served, whatever the renewals came to")
			still := rig.lease()
			require.Equal(t, "tok-1", token(still), "a lease that is served is served until it expires")
			rig.cache.Release(still)
			rig.walk(2 * time.Second)

			expired := watch.told()
			ended := credential.StatusExpired
			if !tc.retries {
				ended = credential.StatusNeedsInteraction // what a recipe that is parked waits for is a person
			}
			require.Equal(t, []credential.ReplacementStatus{ended}, statuses(expired))
			require.Greater(t, expired[0].Revision, active.Revision)
			_, ok := rig.current()
			require.False(t, ok)
			calls := rig.issuer.callCount()
			_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
			require.Equal(t, tc.answer, err, "Lease answers the class of the failure and nothing of what the issuer said")
			require.Equal(t, calls, rig.issuer.callCount(), "and starts nothing while the failure is held against it")
			if tc.retries {
				rig.walk(40 * time.Second)
				require.Greater(t, rig.issuer.callCount(), calls, "the attempts go on after the expiry, after their backoff")
				require.Empty(t, watch.told(), "and nobody is told of a failure")
				return
			}
			rig.walk(time.Hour)
			require.Equal(t, calls, rig.issuer.callCount(), "no attempt is made for a recipe that needs a person, however long it waits")
			rig.issuer.failWith(nil)
			require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id))
			rig.settle()
			require.Equal(t, []credential.ReplacementStatus{credential.StatusIssuing, credential.StatusActive}, statuses(watch.told()))
			require.Equal(t, "tok-2", token(rig.lease()))
		})
	}
}

func TestLeaseCacheAFirstIssueThatFailsIsAnsweredByItsKindAndOnlyAPersonIsPublished(t *testing.T) {
	for name, tc := range map[string]struct {
		failure, answer error
		parked          bool
	}{
		"the issuer needs a person":          {ErrSignInRequired, ErrSignInRequired, true},
		"the issuer cannot issue the recipe": {ErrNotConfigured, ErrNotConfigured, false},
		"the issuer failed":                  {errors.New(canarySource), ErrUnavailable, false},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			watch, _, cancel := rig.subscribe()
			defer cancel()
			rig.issuer.failWith(tc.failure)

			_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)

			require.Equal(t, tc.answer, err)
			if tc.parked {
				require.Equal(t, []credential.ReplacementStatus{credential.StatusNeedsInteraction}, statuses(watch.told()))
				rig.walk(time.Hour)
				require.Equal(t, 1, rig.issuer.callCount(), "a recipe that needs a person is not attempted again")
				return
			}
			require.Empty(t, watch.told(), "an issue that failed is still being issued: nobody is told")
			rig.walk(3 * time.Second)
			require.Equal(t, 2, rig.issuer.callCount(), "and it is attempted again after the backoff")
		})
	}
}

func TestLeaseCacheAnAttemptThatFailedIsMadeAgainAfterItsBackoffAndNotBefore(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.failWith(errors.New(canarySource))
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrUnavailable)
	calls := 1

	for _, seconds := range []int{2, 4, 8, 16, 32, 60, 60} {
		wait := time.Duration(seconds) * time.Second
		require.Equal(t, calls, rig.issuer.callCount())
		_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
		require.ErrorIs(t, err, ErrUnavailable, "a caller within the backoff is answered with the failure")
		require.Equal(t, calls, rig.issuer.callCount(), "and starts nothing")
		rig.step(wait - time.Millisecond)
		require.False(t, rig.running())
		require.Equal(t, calls, rig.issuer.callCount(), "no attempt is made before the wait is over")
		rig.step(time.Millisecond)
		calls++
		require.Equal(t, calls, rig.issuer.callCount(), "and one is made when it is over")
	}
}

func TestLeaseCacheACallThatComesAfterTheBackoffMakesTheAttemptWhateverTheTimerDid(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.script(issuerStep{err: errors.New(canarySource)})
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrUnavailable)

	rig.clock.skip(2 * time.Second) // the backoff is over, and the timer has not run

	require.Equal(t, "tok-1", token(rig.lease()), "the caller makes the attempt")
	rig.step(10 * time.Second)
	require.Equal(t, 2, rig.issuer.callCount(), "and the attempt that the timer was for is not made as well")
}

func TestLeaseCacheATimerThatWasReplacedOrIsForALeaseThatIsGoneDoesNothing(t *testing.T) {
	rig := newCacheRig(t)
	held := rig.lease()
	defer rig.cache.Release(held)
	var e *entry
	var g *grant
	var epoch uint64
	var expiry time.Time
	rig.withEntry(func(found *entry) { e, g, epoch, expiry = found, found.cur, found.epoch, found.cur.expiry })

	rig.cache.attempt(e, epoch-1)
	rig.cache.expire(e, g, expiry.Add(-time.Second))

	require.False(t, rig.running(), "a timer that was replaced does not attempt")
	_, ok := rig.current()
	require.True(t, ok, "and one that is for another expiry does not expire the lease")
	require.Equal(t, 1, rig.issuer.callCount())
}

func TestLeaseCacheARejectionActsOnlyWhenTheLeaseItNamesIsTheCurrentOne(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	watch, _, cancel := rig.subscribe()
	defer cancel()
	old := rig.lease()
	rig.step(70 * time.Second)
	current := rig.lease()
	require.Equal(t, old.Handle, current.Handle)
	require.Greater(t, current.Revision, old.Revision)
	watch.told()
	calls := rig.issuer.callCount()
	ctx := t.Context()

	require.NoError(t, rig.cache.Reject(ctx, rig.who, rig.id, old.Handle, old.Revision), "the revision before it")
	require.NoError(t, rig.cache.Reject(ctx, rig.who, rig.id, []byte("another-handle"), current.Revision), "another handle")
	require.NoError(t, rig.cache.Reject(ctx, rig.who, rig.id, current.Handle, current.Revision+1), "a later revision")
	require.NoError(t, rig.cache.Reject(ctx, Requester{Plugin: "another-plugin"}, rig.id, current.Handle, current.Revision), "another plugin")
	require.NoError(t, rig.cache.Reject(ctx, rig.who, "no-such-recipe", current.Handle, current.Revision), "another recipe")

	rig.settle()
	require.Empty(t, watch.told(), "nothing was withdrawn")
	require.Equal(t, calls, rig.issuer.callCount(), "and nothing was issued")
	_, ok := rig.current()
	require.True(t, ok)
	rig.issuer.failWith(errors.New(canarySource))
	rig.walk(110 * time.Second) // the renewals fail, and the lease is over
	require.Equal(t, []credential.ReplacementStatus{credential.StatusExpired}, statuses(watch.told()))
	rig.reject(current)
	rig.settle()
	require.Empty(t, watch.told(), "a rejection of a lease that expired withdraws nothing")
}

func TestLeaseCacheTheFirstRejectionWithdrawsTheLeaseAndMakesOneNewIssueAndASecondOfTheReplacementParksTheRecipe(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.ttl = time.Hour // so that nothing but the test ends a lease
	watch, _, cancel := rig.subscribe()
	defer cancel()
	first := rig.lease()
	require.Equal(t, credential.StatusActive, watch.next(t).Status)

	rig.reject(first)
	rig.settle()

	told := watch.told()
	require.Equal(t, []credential.ReplacementStatus{credential.StatusIssuing, credential.StatusActive}, statuses(told))
	require.Greater(t, told[0].Revision, first.Revision)
	require.Greater(t, told[1].Revision, told[0].Revision)
	require.Equal(t, 2, rig.issuer.callCount(), "one new issue")
	second := rig.lease()
	require.Equal(t, "tok-2", token(second))
	require.NotEqual(t, first.Handle, second.Handle, "the replacement is another lease")
	require.Equal(t, told[1].Revision, second.Revision)
	require.Empty(t, rig.issuer.retiredLeases(), "the lease that was rejected is retired when its copy is given back")
	rig.cache.Release(first)
	require.Len(t, rig.issuer.retiredLeases(), 1)

	rig.step(time.Minute)
	rig.reject(second) // the replacement is rejected within the window: the recipe is parked

	require.Equal(t, []credential.ReplacementStatus{credential.StatusNeedsInteraction}, statuses(watch.told()), "published to the subscribers")
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.Equal(t, ErrSignInRequired, err, "and Lease answers that a person has to act")
	_, ok := rig.current()
	require.False(t, ok)
	rig.walk(30 * time.Minute)
	require.Equal(t, 2, rig.issuer.callCount(), "nothing is issued for a parked recipe, however long it waits, and it is not evicted")
	_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.Equal(t, ErrSignInRequired, err)
	require.Equal(t, 1, rig.recipes.timesAsked())
	rig.reject(second)
	require.Empty(t, watch.told(), "a rejection of a lease that is gone is nothing")

	require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id), "a person acted")
	rig.settle()
	require.Equal(t, []credential.ReplacementStatus{credential.StatusIssuing, credential.StatusActive}, statuses(watch.told()))
	third := rig.lease()
	require.Equal(t, "tok-3", token(third))
	require.False(t, rig.cache.Reset(rig.who.Plugin, rig.id), "a recipe that is not parked cannot be reset")
	require.False(t, rig.cache.Reset(rig.who.Plugin, "no-such-recipe"))
	rig.reject(third)
	rig.settle()
	require.Equal(t, []credential.ReplacementStatus{credential.StatusIssuing, credential.StatusActive}, statuses(watch.told()),
		"after a reset a rejection is a first one again")
}

func TestLeaseCacheASecondRejectionParksTheRecipeOnlyWithinTheWindowOfTheFirst(t *testing.T) {
	for name, tc := range map[string]struct {
		wait   time.Duration
		parked bool
	}{
		"just within the window": {rejectWindow - time.Second, true},
		"at the end of it":       {rejectWindow, false},
		"long after it":          {10 * time.Minute, false},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.issuer.ttl = time.Hour
			watch, _, cancel := rig.subscribe() // keeps the entry from being idle
			defer cancel()
			rig.reject(rig.lease())
			rig.settle()
			second := rig.lease()
			watch.told()

			rig.clock.Advance(tc.wait)
			rig.reject(second)
			rig.settle()

			if tc.parked {
				require.Equal(t, []credential.ReplacementStatus{credential.StatusNeedsInteraction}, statuses(watch.told()))
				return
			}
			require.Equal(t, []credential.ReplacementStatus{credential.StatusIssuing, credential.StatusActive}, statuses(watch.told()),
				"a rejection that is not within the window of the last is a first one")
			require.Equal(t, 3, rig.issuer.callCount())
		})
	}
}

// A rejection of the lease that a renewal is extending ends the renewal, whatever it comes to at the backend, and an issue
// follows: the lease that the target rejected is not to be extended, and what the renewal returns is not served.
func TestLeaseCacheARejectionWhileARenewalIsInProgressEndsItAndAnIssueFollows(t *testing.T) {
	for name, deaf := range map[string]bool{
		"a backend that stops when its context ends": false,
		"a backend that does not":                    true,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.issuer.renewable = true
			watch, _, cancel := rig.subscribe()
			defer cancel()
			first := rig.lease()
			parked := newGate()
			defer parked.open()
			rig.issuer.script(issuerStep{hold: parked, deaf: deaf})
			rig.clock.Advance(70 * time.Second)
			awaitSignal(t, parked.entered, "the renewal is at the backend")

			rig.reject(first)
			told := statuses(watch.told())
			if deaf {
				require.True(t, rig.running(), "the renewal is still at the backend: the new issue waits for it")
				require.Equal(t, []credential.ReplacementStatus{credential.StatusActive, credential.StatusIssuing}, told)
				parked.open()
			}
			rig.settle()

			told = append(told, statuses(watch.told())...)
			require.Equal(t, []credential.ReplacementStatus{credential.StatusActive, credential.StatusIssuing, credential.StatusActive}, told,
				"the lease is withdrawn when it is rejected, and the new one is published when it lands")
			require.Equal(t, 3, rig.issuer.callCount())
			require.False(t, rig.issuer.call(2).renew, "the new lease is an issue")
			served := rig.lease()
			require.NotEqual(t, first.Handle, served.Handle)
			if deaf {
				require.Equal(t, "tok-3", token(served), "what the renewal returned was not served")
				require.True(t, wiped(rig.issuer.lease(1).token), "it was wiped")
				require.True(t, wiped(rig.issuer.lease(1).state) && wiped(rig.issuer.lease(1).revocation), "with its state")
				require.Empty(t, rig.issuer.retiredLeases(), "and not retired: it is the lease that was rejected, which is retired when its copy is given back")
				rig.cache.Release(first)
				retired := rig.issuer.retiredLeases()
				require.Len(t, retired, 1)
				require.True(t, retired[0].served)
				require.Equal(t, "revocation-1", retired[0].revocation)
				require.Equal(t, CauseRejected, retired[0].cause)
			} else {
				require.Equal(t, "tok-2", token(served))
			}
		})
	}
}

func TestLeaseCacheAnEntryThatNothingUsesIsEvictedAfterTheIdleTimeAndNothingIsLeftOfIt(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	first := rig.lease()
	rig.cache.Release(first)

	rig.clock.Advance(idleTimeout - time.Second)
	require.Equal(t, 1, rig.cache.entryCount(), "an entry that was used lately is kept")
	rig.clock.Advance(time.Second)

	require.Zero(t, rig.cache.entryCount(), "an entry that nothing used for the idle time is evicted")
	require.Zero(t, rig.clock.pending(), "and every timer of it is stopped")
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1, "its lease is retired")
	require.True(t, wiped(rig.issuer.lease(0).token) && wiped(rig.issuer.lease(0).state) && wiped(rig.issuer.lease(0).revocation), "and wiped")
	again := rig.lease()
	require.Equal(t, "tok-2", token(again), "the next call makes the entry again, and a lease of its own")
	require.Equal(t, 2, rig.recipes.timesAsked())
	require.NotEqual(t, first.Handle, again.Handle)
}

func TestLeaseCacheAnEntryThatIsInUseIsNotEvictedAndTheIdleTimeCountsFromTheLastUse(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	_, _, cancel := rig.subscribe()
	held := rig.lease()

	rig.clock.Advance(20 * time.Minute)
	require.Equal(t, 1, rig.cache.entryCount(), "a subscriber and a copy that is out keep an entry")
	cancel()
	rig.clock.Advance(20 * time.Minute)
	require.Equal(t, 1, rig.cache.entryCount(), "a copy that is out keeps it by itself")
	rig.cache.Release(held)
	rig.clock.Advance(idleTimeout - time.Second)
	require.Equal(t, 1, rig.cache.entryCount(), "the idle time is counted from the last use")
	rig.clock.Advance(time.Second)

	require.Zero(t, rig.cache.entryCount())
}

func TestLeaseCacheALeaseThatIsRenewedInTheBackgroundIsNotUseAndItsEntryIsEvictedAllTheSame(t *testing.T) {
	rig := newCacheRig(t)
	rig.cache.Release(rig.lease())

	rig.walk(idleTimeout)

	require.Zero(t, rig.cache.entryCount(), "an entry that nothing uses is not kept alive by the renewals it makes of itself")
	require.Zero(t, rig.clock.pending())
	require.Greater(t, rig.issuer.callCount(), 1, "though it was renewed meanwhile")
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, rig.issuer.leasesMade(), "and every lease that was made is retired")
}

func TestLeaseCacheARevisionIsAlwaysAboveEveryOneThatWasPublishedEvenForAnEntryThatWasEvictedAndMadeAgain(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	rig.recipes.add(rig.who.Plugin, "issue-2", longLivedRecipe())
	_, before, cancel := rig.subscribe()
	cancel()
	first := rig.lease()
	second, err := rig.cache.Lease(t.Context(), rig.who, "issue-2")
	require.NoError(t, err)
	require.Greater(t, second.Revision, first.Revision, "one counter serves every entry")
	rig.cache.Release(first)
	rig.cache.Release(second)

	rig.clock.Advance(idleTimeout)
	require.Zero(t, rig.cache.entryCount())
	_, after, cancelAfter := rig.subscribe()
	defer cancelAfter()
	again := rig.lease()

	require.Greater(t, after.Revision, second.Revision, "an entry made again is above the revisions of the one it replaces and of every other")
	require.Greater(t, after.Revision, before.Revision)
	require.Greater(t, again.Revision, after.Revision)
}

// The backend is told of a retirement from whatever goroutine ended the lease, and never with a lock of the cache held: it may
// call the cache, which is what a backend that revokes upstream and has to look at the cache would do.
func TestLeaseCacheARetirementIsReportedWithNoLockOfTheCacheHeld(t *testing.T) {
	rig := newCacheRig(t)
	reentered := make(chan struct{}, 8)
	rig.issuer.onRetire = func() {
		done := make(chan struct{})
		go func() {
			rig.cache.Current(rig.t.Context(), rig.who, rig.id)
			close(done)
		}()
		select {
		case <-done:
			reentered <- struct{}{}
		case <-time.After(30 * time.Second):
			t.Error("the cache called the backend with its lock held")
		}
	}
	first := rig.lease()
	rig.reject(first) // retires nothing yet: a copy is out
	rig.settle()
	require.Empty(t, rig.issuer.retiredLeases())
	rig.cache.Release(first) // retires the lease it was a copy of, from the goroutine that gave the copy back
	awaitSignal(t, reentered, "the retirement of the lease that was rejected")
	rig.cache.Release(rig.lease())

	rig.step(70 * time.Second) // a new issue replaces the lease, and retires it from the attempt's goroutine

	awaitSignal(t, reentered, "the retirement of the lease that an issue replaced")
	require.Len(t, rig.issuer.retiredLeases(), 2)
}

// A recipe that is parked stays parked until a person acts: it is not forgotten when nothing uses it, which would let the
// rejections that parked it begin again.
func TestLeaseCacheAParkedEntryIsNotEvictedHoweverIdleItIs(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	first := rig.lease()
	rig.reject(first)
	rig.settle()
	second := rig.lease()
	rig.reject(second) // the replacement is rejected within the window: parked
	rig.cache.Release(first)
	rig.cache.Release(second)
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.Equal(t, ErrSignInRequired, err)

	rig.clock.Advance(10 * idleTimeout)

	require.Equal(t, 1, rig.cache.entryCount(), "nothing uses it, and it is kept")
	_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.Equal(t, ErrSignInRequired, err, "parked all the same")
	require.Equal(t, 1, rig.recipes.timesAsked())
	require.Equal(t, 2, rig.issuer.callCount())
}

// An issue that was under way when the lease was rejected is not tied to the lease that is rejected: it is a lease of its own,
// and it becomes the replacement, so that the rejection makes no second issue.
func TestLeaseCacheARejectionWhileAnIssueIsInProgressLetsThatIssueBecomeTheReplacement(t *testing.T) {
	rig := newCacheRig(t)
	watch, _, cancel := rig.subscribe()
	defer cancel()
	first := rig.lease()
	parked := newGate()
	defer parked.open()
	rig.issuer.script(issuerStep{hold: parked})
	rig.clock.Advance(70 * time.Second)
	awaitSignal(t, parked.entered, "the issue that is to replace the lease is at the backend")

	rig.reject(first)
	require.True(t, rig.running(), "the issue goes on, and no other is started")
	parked.open()
	rig.settle()

	require.Equal(t, 2, rig.issuer.callCount())
	require.Equal(t, []credential.ReplacementStatus{credential.StatusActive, credential.StatusIssuing, credential.StatusActive}, statuses(watch.told()))
	served := rig.lease()
	require.Equal(t, "tok-2", token(served))
	require.NotEqual(t, first.Handle, served.Handle)
}

// A recipe that is parked while an issue is under way is not served what the issue returns: it is wiped and retired as a lease
// that was never served, and the recipe waits for a person.
func TestLeaseCacheALeaseThatLandsForARecipeThatWasParkedMeanwhileIsNotServed(t *testing.T) {
	rig := newCacheRig(t)
	watch, _, cancel := rig.subscribe()
	defer cancel()
	rig.reject(rig.lease())
	rig.settle()
	second := rig.lease()
	parked := newGate()
	defer parked.open()
	rig.issuer.script(issuerStep{hold: parked})
	rig.clock.Advance(70 * time.Second)
	awaitSignal(t, parked.entered, "the issue that is to replace the lease is at the backend")

	rig.reject(second) // within two minutes of the first rejection: the recipe is parked
	parked.open()
	rig.settle()

	require.Equal(t, []credential.ReplacementStatus{
		credential.StatusActive, credential.StatusIssuing, credential.StatusActive, credential.StatusNeedsInteraction,
	}, statuses(watch.told()), "nothing was published of the lease that landed")
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.Equal(t, ErrSignInRequired, err)
	require.True(t, wiped(rig.issuer.lease(2).token), "what landed is wiped")
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1)
	require.False(t, retired[0].served, "and retired as a lease that was never served")
	require.Equal(t, "revocation-3", retired[0].revocation)
	require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id))
	rig.settle()
	require.Equal(t, "tok-4", token(rig.lease()))
}

// A report that the target rejected a lease that has run out, which comes before the function of its expiry has run, is about a
// lease that is not the current one any more: it withdraws nothing, makes no issue and is not counted as a rejection.
func TestLeaseCacheARejectionOfALeaseThatHasRunOutBeforeItsExpiryRanIsNothing(t *testing.T) {
	rig := newCacheRig(t)
	watch, _, cancel := rig.subscribe()
	defer cancel()
	held := rig.lease()
	defer rig.cache.Release(held)
	watch.told()
	rig.clock.skip(rig.issuer.ttl) // the lease is over, and the timers have not run

	rig.reject(held)
	rig.settle()

	require.Empty(t, watch.told(), "nothing was withdrawn")
	require.Equal(t, 1, rig.issuer.callCount(), "and no issue was made")
	rig.withEntry(func(e *entry) { require.True(t, e.rejectedAt.IsZero(), "and it was not counted as a rejection") })
}

// A lease that is still good when its renewal finds that a person is needed is served until it ends. When the target rejects
// it, it is withdrawn and the recipe stays parked: nothing is issued for a recipe that waits for a person, and its subscribers
// are told what it waits for.
func TestLeaseCacheTheRejectionOfTheLeaseThatAParkedRecipeStillServesLeavesItParked(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	watch, _, cancel := rig.subscribe()
	defer cancel()
	held := rig.lease()
	defer rig.cache.Release(held)
	rig.issuer.script(issuerStep{err: ErrSignInRequired})
	rig.step(70 * time.Second) // the renewal needs a person, and the lease is still good
	watch.told()
	calls := rig.issuer.callCount()

	rig.reject(held)
	rig.settle()

	require.Equal(t, []credential.ReplacementStatus{credential.StatusNeedsInteraction}, statuses(watch.told()))
	require.Equal(t, calls, rig.issuer.callCount(), "nothing was issued for a recipe that waits for a person")
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.Equal(t, ErrSignInRequired, err)
	require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id))
	rig.settle()
	require.Equal(t, []credential.ReplacementStatus{credential.StatusIssuing, credential.StatusActive}, statuses(watch.told()))
	require.Equal(t, "tok-2", token(rig.lease()))
}

// A renewal that comes after the lease ran out, and before the function of its expiry, asks for a new lease: a lease that is
// over is not extended.
func TestLeaseCacheARenewalThatComesAfterTheLeaseRanOutIsAnIssue(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	held := rig.lease()
	defer rig.cache.Release(held)
	rig.clock.skip(rig.issuer.ttl + time.Second) // both timers are overdue, and the renewal's was due first

	rig.step(0)

	require.Equal(t, 2, rig.issuer.callCount())
	require.False(t, rig.issuer.call(1).renew, "a lease that is over is not renewed")
	require.Equal(t, "tok-2", token(rig.lease()))
}

// A reset ends an attempt that began before the person acted and makes one of its own: what the first finds does not answer what
// the person did, so it cannot park the recipe again.
func TestLeaseCacheAResetMakesAnAttemptOfItsOwnAndOneThatBeganBeforeItCannotParkTheRecipeAgain(t *testing.T) {
	rig := newCacheRig(t)
	watch, _, cancel := rig.subscribe()
	defer cancel()
	rig.reject(rig.lease())
	rig.settle()
	second := rig.lease()
	parked := newGate()
	defer parked.open()
	rig.issuer.script(issuerStep{hold: parked, deaf: true, err: ErrSignInRequired})
	rig.clock.Advance(70 * time.Second)
	awaitSignal(t, parked.entered, "the issue that is to replace the lease is at the backend")
	rig.reject(second) // within two minutes of the first rejection: the recipe is parked, with that issue under way
	watch.told()

	require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id), "a person acted while the issue was under way")
	parked.open() // the issue that began before comes back: a person is needed
	rig.settle()

	require.Equal(t, []credential.ReplacementStatus{credential.StatusIssuing, credential.StatusActive}, statuses(watch.told()),
		"what an attempt found before the person acted does not park the recipe again")
	require.Equal(t, 4, rig.issuer.callCount(), "the reset made an attempt of its own")
	require.Equal(t, "tok-3", token(rig.lease()))
}

// A lease that was admitted with the least life it may have, and whose life ended before it landed, is not published as active:
// it is refused as one that has run out, which is a failure like any other of the backend.
func TestLeaseCacheALeaseWhoseLifeEndedBeforeItLandedIsRefusedAndNotPublishedAsActive(t *testing.T) {
	rig := newCacheRig(t)
	watch, _, cancel := rig.subscribe()
	defer cancel()
	rig.issuer.script(issuerStep{shape: func(issued *Issued) {
		issued.Expiry = credential.Until(rig.clock.Now().Add(minLeaseLife))
		// The attempt reads the clock once the backend has returned, and the wait for the lock that follows is longer than the
		// backoff of a failure: that is counted from the time it lands, not from the time it was received.
		rig.clock.afterNextRead(func() { rig.clock.skip(time.Minute) })
	}})

	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	rig.settle() // the attempt retires what it refused after it woke the caller

	require.ErrorIs(t, err, ErrUnavailable)
	require.Empty(t, watch.told(), "nothing is published of a lease that was not served")
	_, ok := rig.current()
	require.False(t, ok)
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1)
	require.False(t, retired[0].served, "it is retired at once, as a lease that was never served")
	require.True(t, wiped(rig.issuer.lease(0).token))
	rig.step(2 * time.Second) // the backoff is over
	require.Equal(t, "tok-2", token(rig.lease()))
}

// A renewal states the lease again, and what it states replaces what the issue stated: the lease is retired with the revocation handle of the
// last renewal that the cache took, and the handle that it replaced is wiped at once. The private state that came with each is for the next
// renewal alone: the renewal is given it, and Retire is told none of it.
func TestLeaseCacheARenewalReplacesTheRevocationHandleThatTheLeaseIsRetiredWith(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
	held := rig.lease()

	rig.step(70 * time.Second)

	renewed := rig.lease()
	require.Equal(t, "tok-2", token(renewed), "the lease was renewed in place")
	require.Equal(t, held.Handle, renewed.Handle)
	require.True(t, wiped(rig.issuer.lease(0).revocation), "the handle that the renewal replaced is wiped at once")
	call := rig.issuer.call(1)
	require.True(t, call.renew)
	require.Equal(t, "state-1", call.state, "the renewal is given the state of the lease")

	withdrawn(t, rig)
	rig.cache.Release(held)
	rig.cache.Release(renewed)
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1, "a lease that is renewed in place is one lease")
	require.Equal(t, "revocation-2", retired[0].revocation, "it is retired by what the last renewal stated")
	require.False(t, retired[0].unrevocable)
	require.True(t, wiped(rig.issuer.lease(1).revocation), "and what the cache holds of it is wiped after it was retired")
}

// An issuer that states a lease unrevocable says so in place of a handle, and the cache hands Retire the statement and no handle, so that
// the backend settles the lease without a call. A renewal that states it replaces the handle that the issue stated.
func TestLeaseCacheAStatementThatALeaseIsUnrevocableReachesRetireInPlaceOfAHandle(t *testing.T) {
	unrevocable := func(issued *Issued) { issued.RevocationHandle, issued.Unrevocable = nil, true }
	for name, steps := range map[string][]issuerStep{
		"with the issue":   {{shape: unrevocable}},
		"with the renewal": {{}, {shape: unrevocable}},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.issuer.renewable = true
			rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
			rig.issuer.script(steps...)
			held := rig.lease()
			leases := []credential.Lease{held}
			if len(steps) > 1 {
				rig.step(70 * time.Second)
				leases = append(leases, rig.lease())
			}

			withdrawn(t, rig)
			for _, lease := range leases {
				rig.cache.Release(lease)
			}

			retired := rig.issuer.retiredLeases()
			require.Len(t, retired, 1)
			require.True(t, retired[0].unrevocable, "the backend is told that nothing ends the lease early")
			require.Empty(t, retired[0].revocation, "and is given no handle: the one that a renewal replaced is not told")
		})
	}
}

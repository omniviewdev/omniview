package credentialhost

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// Withdraw ends the lease that one plugin has of a recipe, for the plugin that reads the recipe no more: no renewal follows on any clock,
// the backend is told that the lease is retired (which is where an issuer that can revoke does), the plugin is no longer one that reads the
// recipe, and a read of it afterwards makes a lease afresh.

func notWanted() bool { return false }

// A renewable lease that is withdrawn is not renewed, however long the clock goes on, is retired once its last copy is given back, and
// leaves the recipe with no entry: its subscribers were told that it is unbound, the states say nothing of it, and the observer was told.
func TestLeaseCacheWithdrawEndsTheRenewalsRetiresTheLeaseAndLeavesNoConsumer(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	watch, _, cancel := rig.subscribe()
	defer cancel()
	held := rig.lease()
	require.Equal(t, credential.StatusActive, watch.next(t).Status)
	rig.step(70 * time.Second) // the lease is renewed once
	require.Equal(t, 1, rig.issuer.called(true), "the lease is renewed while it is read")
	_ = watch.told() // the revision that the renewal published
	// The observer that the renewal told is replaced by one that says whether the plugin has an entry when it is told: a notice of the
	// renewal that is still on its way finds one, and only the withdrawal's finds none.
	withdrawn := make(chan bool, 16)
	rig.cache.Observe(func(plugin string, id CredentialID) { withdrawn <- rig.cache.State(plugin, id).Entry })

	require.True(t, rig.cache.Withdraw(rig.who.Plugin, rig.id, notWanted))

	require.Equal(t, []credential.ReplacementStatus{credential.StatusUnbound}, statuses(watch.told()), "its subscribers are told that it is gone")
	for entry := await(t, withdrawn, "the observer is told of the withdrawal, so that a page that shows it is made again"); entry; {
		entry = await(t, withdrawn, "the observer is told of the withdrawal, so that a page that shows it is made again")
	}
	require.False(t, rig.cache.State(rig.who.Plugin, rig.id).Entry, "the plugin has no entry of the recipe")
	require.Empty(t, rig.cache.StatesOf(rig.id), "and it is not one that reads the recipe")
	_, ok := rig.current()
	require.False(t, ok)
	require.Empty(t, rig.issuer.retiredLeases(), "the lease that a copy of is out is retired when the copy is given back")
	rig.cache.Release(held)
	require.Len(t, rig.issuer.retiredLeases(), 1, "and the issuer is told that it is retired")
	require.True(t, rig.issuer.retiredLeases()[0].served)

	calls := rig.issuer.callCount()
	require.Zero(t, rig.clock.pending(), "no timer of the entry is left to fall due")
	rig.walk(10 * time.Minute)
	rig.step(24 * time.Hour)
	require.Equal(t, calls, rig.issuer.callCount(), "and the issuer is asked for nothing, however long the clock goes on")
}

// A withdrawal does not touch the lease that another plugin has of the same recipe: it is served, renewed and watched as it was.
func TestLeaseCacheWithdrawLeavesTheLeaseOfAnotherConsumerOfTheRecipeRenewedAndServed(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	other := Requester{Plugin: "another-plugin", Connection: "conn", Slot: "api"}
	rig.recipes.add(other.Plugin, rig.id, testRecipe())
	watch, _, cancel := rig.subscribe()
	defer cancel()
	kept := newWatcher()
	_, endKept, err := rig.cache.Subscribe(t.Context(), other, rig.id, kept.notify)
	require.NoError(t, err)
	defer endKept()
	first := rig.lease()
	rig.cache.Release(first)
	elsewhere, err := rig.cache.Lease(t.Context(), other, rig.id)
	require.NoError(t, err)
	rig.cache.Release(elsewhere)
	require.Equal(t, credential.StatusActive, watch.next(t).Status)
	require.Equal(t, credential.StatusActive, kept.next(t).Status)

	require.True(t, rig.cache.Withdraw(rig.who.Plugin, rig.id, notWanted))

	require.Equal(t, []credential.ReplacementStatus{credential.StatusUnbound}, statuses(watch.told()))
	require.Empty(t, kept.told(), "the other consumer is told nothing")
	states := rig.cache.StatesOf(rig.id)
	require.Len(t, states, 1, "and is the one that still reads the recipe")
	require.Equal(t, other.Plugin, states[0].Plugin)
	require.True(t, states[0].State.Served)
	before := rig.issuer.called(true)
	rig.step(70 * time.Second)
	require.Equal(t, before+1, rig.issuer.called(true), "its lease is renewed in place, and the withdrawn one is not")
	require.Equal(t, 3, rig.issuer.leasesMade(), "one lease was made for each consumer, and the renewal made one more")
}

// A plugin that reads the recipe again, once its lease was withdrawn, is served a lease that the issuer makes afresh: a withdrawal does not
// park the recipe or leave a failure, and the new entry is another.
func TestLeaseCacheAReadAfterAWithdrawalMakesTheLeaseAfresh(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	first := rig.lease()
	require.Equal(t, "tok-1", token(first))
	rig.cache.Release(first)

	require.True(t, rig.cache.Withdraw(rig.who.Plugin, rig.id, notWanted))
	require.Equal(t, 1, rig.issuer.calledIssue())

	again := rig.lease()
	defer rig.cache.Release(again)
	require.Equal(t, "tok-2", token(again), "the issuer made another lease")
	require.Equal(t, 2, rig.issuer.calledIssue())
	state := rig.cache.State(rig.who.Plugin, rig.id)
	require.True(t, state.Entry)
	require.True(t, state.Served)
	require.Equal(t, ParkNone, state.Parked)
	require.NoError(t, state.Failure)
}

// An entry that the caller's own check finds wanted is left as it is: the check is made with the cache's lock held, after the entry is
// found, so that a binding that was made after the caller looked is not withdrawn. A recipe that has no entry is not asked about.
func TestLeaseCacheWithdrawLeavesAnEntryThatIsWantedAndAsksAboutNoOtherThan(t *testing.T) {
	rig := newCacheRig(t)
	rig.longLived()
	rig.cache.Release(rig.lease())

	asked := 0
	require.False(t, rig.cache.Withdraw("a-plugin-with-no-entry", rig.id, func() bool { asked++; return false }))
	require.Zero(t, asked, "an entry that is not there is not asked about")
	require.False(t, rig.cache.Withdraw(rig.who.Plugin, rig.id, func() bool { asked++; return true }))
	require.Equal(t, 1, asked)

	state := rig.cache.State(rig.who.Plugin, rig.id)
	require.True(t, state.Entry)
	require.True(t, state.Served, "the lease is still served")
	require.Empty(t, rig.issuer.retiredLeases())
}

// A lease that is being made when the plugin stops reading the recipe is not served and not kept: the attempt is ended, what it returns is
// retired as a lease that was never served, the caller that waited is told that the recipe is unavailable and does not make the entry
// anew (it asked through a reference that is gone), and nothing is renewed or issued afterwards.
func TestLeaseCacheWithdrawEndsTheAttemptThatIsUnderWayAndTheCallerThatWaitsDoesNotMakeAnotherEntry(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	parked := newGate()
	defer parked.open()
	rig.issuer.script(issuerStep{hold: parked, deaf: true})
	retired := make(chan struct{}, 4)
	rig.issuer.onRetire = func() { retired <- struct{}{} }
	answer := make(chan error, 1)
	go func() {
		lease, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
		if err == nil {
			rig.cache.Release(lease)
		}
		answer <- err
	}()
	awaitSignal(t, parked.entered, "the issue is at the backend")

	require.True(t, rig.cache.Withdraw(rig.who.Plugin, rig.id, notWanted))

	require.ErrorIs(t, await(t, answer, "the caller that waited"), ErrUnavailable, "the caller that waited is not served")
	require.Error(t, rig.issuer.call(0).ctx.Err(), "the attempt was ended")
	parked.open() // it returns what it made
	awaitSignal(t, retired, "what the ended attempt returned is retired")
	rig.settle()
	require.False(t, rig.issuer.retiredLeases()[0].served, "as a lease that was never served")
	require.True(t, wiped(rig.issuer.lease(0).token))
	require.False(t, rig.cache.State(rig.who.Plugin, rig.id).Entry, "no entry is left for the plugin")
	require.Zero(t, rig.cache.entryCount())
	rig.walk(10 * time.Minute)
	require.Equal(t, 1, rig.issuer.callCount(), "and the issuer is asked for nothing more")
	require.Zero(t, rig.clock.pending(), "with no timer left to ask it")
}

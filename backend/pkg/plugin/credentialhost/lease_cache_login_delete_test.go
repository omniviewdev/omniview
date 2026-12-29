package credentialhost

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The delete of a credential that recipes read as an input is told to the cache before it is made (InputGone), so that the leases that were made
// with it are retired while an issuer can still sign in with it to revoke them, and again when it is gone. A delete that did not happen is told
// by InputRestored. What a caller of the cache waits for in between is AwaitRetired, and Pending says what it left.

// reads picks out the recipes that read the credential.
func reads(id CredentialID) func(Recipe) bool {
	return func(recipe Recipe) bool { return recipe.Reads(id) }
}

func TestLeaseCacheInputGoneBeforeTheDeleteRetiresTheLeaseForItAndParksTheEntryAndTheDeleteThatFollowsEndsNothingMore(t *testing.T) {
	rig := newCacheRig(t)
	rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
	rig.cache.Release(rig.lease())
	require.Empty(t, rig.issuer.retiredLeases(), "precondition: the lease is served")

	rig.cache.InputGone("login-1") // The credential is about to be deleted.

	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1, "the lease is retired at once, while the credential is still there to sign in with")
	require.Equal(t, CauseLoginDeleted, retired[0].cause)
	require.Equal(t, ParkInputGone, rig.cache.State(rig.who.Plugin, rig.id).Parked)

	rig.cache.InputGone("login-1") // It is deleted.

	require.Len(t, rig.issuer.retiredLeases(), 1, "and the delete ends nothing more")
	require.Equal(t, ParkInputGone, rig.cache.State(rig.who.Plugin, rig.id).Parked)
}

func TestLeaseCacheInputRestoredMakesTheEntriesThatInputGoneParkedAskAgainAndLeavesTheOthersAsTheyAre(t *testing.T) {
	rig := newCacheRig(t)
	rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
	other := CredentialID("issue-2")
	otherRecipe := loginRecipe(credential.Explicit)
	otherRecipe.Inputs = map[string]CredentialID{"login": "login-2"}
	rig.recipes.add(rig.who.Plugin, other, otherRecipe)
	rig.cache.Release(rig.lease())
	both, err := rig.cache.Lease(t.Context(), rig.who, other)
	require.NoError(t, err)
	rig.cache.Release(both)
	rig.cache.InputGone("login-1")
	rig.cache.InputGone("login-2")
	_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrNotConfigured, "precondition: a recipe whose credential is gone is answered as one that is not configured")
	asked := rig.issuer.callCount()

	rig.cache.InputRestored("login-1") // The delete of the first did not happen.

	require.Equal(t, ParkNone, rig.cache.State(rig.who.Plugin, rig.id).Parked)
	require.Equal(t, ParkInputGone, rig.cache.State(rig.who.Plugin, other).Parked, "the credential that was deleted keeps its recipes parked")
	require.Equal(t, asked, rig.issuer.callCount(), "nothing is asked of the issuer until something asks for a lease")
	lease, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.NoError(t, err, "and then the issuer is asked, as for a recipe that nothing has asked for")
	rig.cache.Release(lease)
	require.Equal(t, asked+1, rig.issuer.callCount())
}

func TestLeaseCacheInputRestoredLeavesAnEntryThatWasParkedForAnotherReason(t *testing.T) {
	rig := newCacheRig(t)
	rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
	rig.issuer.script(issuerStep{err: ErrSignInRequired})
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrSignInRequired)
	require.Equal(t, ParkSignIn, rig.cache.State(rig.who.Plugin, rig.id).Parked, "precondition")

	rig.cache.InputRestored("login-1")

	require.Equal(t, ParkSignIn, rig.cache.State(rig.who.Plugin, rig.id).Parked, "what InputGone did not park is not taken back")
}

// The book is read before the credential is told to the cache, and InputGone runs after the read and before the lookup makes an entry of
// what it read: InputGone has no entry to end, and the lookup must not make one of a recipe whose credential is going, from which a lease
// would be made that nothing could revoke. It asks the book again, as it does when Forget overtakes it.
func TestLeaseCacheARecipeThatWasReadBeforeInputGoneRanIsAskedForAgain(t *testing.T) {
	rig := newCacheRig(t)
	rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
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

	rig.cache.InputGone("login-1")
	read.open()

	require.NoError(t, await(t, answer, "the lookup that InputGone overtook"))
	rig.settle()
	require.Equal(t, 2, rig.recipes.timesAsked(), "the book is asked again")
}

// AwaitRetired waits only for the recipes that it is given: the lease of a recipe that reads another credential, whose copy is still out, is not
// waited for.
func TestLeaseCacheAwaitRetiredWaitsOnlyForTheRecipesThatMatch(t *testing.T) {
	rig := newCacheRig(t)
	rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
	other := CredentialID("issue-2")
	otherRecipe := loginRecipe(credential.Explicit)
	otherRecipe.Inputs = map[string]CredentialID{"login": "login-2"}
	rig.recipes.add(rig.who.Plugin, other, otherRecipe)
	held := rig.lease()
	heldOther, err := rig.cache.Lease(t.Context(), rig.who, other)
	require.NoError(t, err)
	rig.cache.InputGone("login-1")
	rig.cache.InputGone("login-2")
	probe := newProbeContext(t.Context())
	done := make(chan struct{})
	go func() {
		rig.cache.AwaitRetired(probe, reads("login-1"))
		close(done)
	}()
	awaitReached(t, probe, "AwaitRetired did not wait for a lease whose copy is out")

	rig.cache.Release(held)

	awaitDone(t, done, "AwaitRetired went on waiting for the lease of a recipe that it was not given")
	require.Len(t, rig.issuer.retiredLeases(), 1, "the other lease is still out")
	rig.cache.Release(heldOther)
}

// Pending says what AwaitRetired would wait for, and until when it can be valid: the lease that ended with a copy out, by the expiry that the
// cache holds, and an issue that is under way, by the cap that the issuer was given counted from now. What has ended by itself, and what does
// not match, is not counted.
func TestLeaseCachePendingCountsWhatIsNotRetiredYetAndSaysUntilWhenItCanBeValid(t *testing.T) {
	rig := newCacheRig(t)
	rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
	held := rig.lease()
	expiry := rig.clock.Now().Add(rig.issuer.ttl)
	rig.cache.InputGone("login-1")

	count, until := rig.cache.Pending(reads("login-1"))
	require.Equal(t, 1, count, "the lease that a copy holds back")
	require.True(t, until.Equal(expiry), "until the expiry that the cache holds")
	none, noUntil := rig.cache.Pending(reads("login-2"))
	require.Zero(t, none, "a recipe that does not match is not counted")
	require.True(t, noUntil.IsZero())

	rig.clock.Advance(rig.issuer.ttl + time.Second)
	over, _ := rig.cache.Pending(reads("login-1"))
	require.Zero(t, over, "a lease that has ended by itself cannot be valid")

	rig.cache.Release(held)
	gone, _ := rig.cache.Pending(reads("login-1"))
	require.Zero(t, gone, "and one that was retired is not pending")
}

func TestLeaseCachePendingCountsAnIssueThatIsUnderWayUntilTheCapOfItsCallFromNow(t *testing.T) {
	rig := newCacheRig(t)
	rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
	parked := newGate()
	t.Cleanup(parked.open)
	rig.issuer.script(issuerStep{hold: parked})
	go func() { _, _ = rig.cache.Lease(t.Context(), rig.who, rig.id) }()
	awaitSignal(t, parked.entered, "the issue is at the backend")
	rig.cache.InputGone("login-1")

	count, until := rig.cache.Pending(reads("login-1"))

	require.Equal(t, 1, count, "what the issue makes is not known yet, and may be a lease")
	require.True(t, until.Equal(rig.clock.Now().Add(rig.issuer.call(0).maxTTL)), "valid for the cap that the issuer was given at the most")
	parked.open()
	// The attempt is over before the issue has landed: what waits for it is the wait that the host itself waits with.
	landed, done := context.WithTimeout(t.Context(), 10*time.Second)
	defer done()
	rig.cache.AwaitRetired(landed, reads("login-1"))
	gone, _ := rig.cache.Pending(reads("login-1"))
	require.Zero(t, gone, "and it is not pending once it landed and was retired")
}

package credentialhost

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The lease cache tells its backend why a lease ended (RetireCause), for whom it was made and by which issue, and leaves an issue of a
// recipe that revokes to land when something ends its entry, so that the backend learns of the lease and can revoke it. Every test here
// runs on the clock of the rig and waits for no time.

// loginRecipe is the recipe of the rig, which reads a credential of the host as its input, so that the deletion of that credential ends
// its lease.
func loginRecipe(class credential.RevocationClass) Recipe {
	recipe := testRecipe()
	recipe.Inputs = map[string]CredentialID{"login": "login-1"}
	recipe.Revocation = class
	recipe.Label = "the credential of the test"
	return recipe
}

// withdrawn ends the entry of the rig as the end of the last binding of its plugin does.
func withdrawn(t *testing.T, rig *cacheRig) {
	t.Helper()
	require.True(t, rig.cache.Withdraw(rig.who.Plugin, rig.id, func() bool { return false }))
}

// forgotten ends the entry of the rig as the removal of a recipe or a plugin does, for the cause.
func forgotten(rig *cacheRig, cause RetireCause) {
	rig.cache.Forget(func(plugin string, id CredentialID, _ credential.IssuerRef) (RetireCause, bool) {
		return cause, plugin == rig.who.Plugin && id == rig.id
	})
}

// Each way a lease ends tells the backend why, whoever it was made for and whichever issue made it, whether a copy of the lease is out
// when it ends or not.
func TestLeaseCacheEveryEndOfALeaseTellsTheBackendWhyItEnded(t *testing.T) {
	for name, tc := range map[string]struct {
		cause RetireCause
		// long makes the leases of the rig last a day, and released says that the case is of a lease that no copy is out of: a lease that
		// is idle has none, and the end of the cache retires at once what it ended.
		long, released bool
		end            func(t *testing.T, rig *cacheRig, lease credential.Lease)
	}{
		"its expiry, when nothing made another": {
			cause: CauseExpired,
			end: func(_ *testing.T, rig *cacheRig, _ credential.Lease) {
				rig.issuer.failWith(errors.New(canarySource))
				rig.step(rig.issuer.ttl)
			},
		},
		"an issue that replaced it": {
			cause: CauseReplaced,
			end:   func(_ *testing.T, rig *cacheRig, _ credential.Lease) { rig.step(70 * time.Second) },
		},
		"the rejection of the target": {
			cause: CauseRejected,
			end:   func(_ *testing.T, rig *cacheRig, lease credential.Lease) { rig.reject(lease) },
		},
		"the last binding of the plugin that read it": {
			cause: CauseWithdrawn,
			end:   func(t *testing.T, rig *cacheRig, _ credential.Lease) { withdrawn(t, rig) },
		},
		"the deletion of the recipe": {
			cause: CauseRecipeDeleted,
			end:   func(_ *testing.T, rig *cacheRig, _ credential.Lease) { forgotten(rig, CauseRecipeDeleted) },
		},
		"the removal of the plugin that read it": {
			cause: CauseConsumerRemoved,
			end:   func(_ *testing.T, rig *cacheRig, _ credential.Lease) { forgotten(rig, CauseConsumerRemoved) },
		},
		"the removal of the plugin that issued it": {
			cause: CauseIssuerRemoved,
			end:   func(_ *testing.T, rig *cacheRig, _ credential.Lease) { forgotten(rig, CauseIssuerRemoved) },
		},
		"the reset of the store": {
			cause: CauseStoreReset,
			end:   func(_ *testing.T, rig *cacheRig, _ credential.Lease) { forgotten(rig, CauseStoreReset) },
		},
		"the deletion of a credential that the recipe reads": {
			cause: CauseLoginDeleted,
			end:   func(_ *testing.T, rig *cacheRig, _ credential.Lease) { rig.cache.InputGone("login-1") },
		},
		"ten minutes of no use": {
			cause: CauseIdle, long: true, released: true,
			end: func(_ *testing.T, rig *cacheRig, _ credential.Lease) { rig.clock.Advance(idleTimeout) },
		},
		"the end of the host": {
			cause: CauseShutdown, released: true,
			end: func(_ *testing.T, rig *cacheRig, _ credential.Lease) { rig.cache.Close() },
		},
	} {
		variants := []bool{false, true}
		if tc.released {
			variants = []bool{true}
		}
		for _, release := range variants {
			t.Run(fmt.Sprintf("%s, copy out: %t", name, !release), func(t *testing.T) {
				rig := newCacheRig(t)
				recipe := loginRecipe(credential.Explicit)
				if tc.long {
					recipe.MaxTTL, rig.issuer.ttl = MaxLeaseTTL, MaxLeaseTTL
				}
				rig.recipes.add(rig.who.Plugin, rig.id, recipe)
				held := rig.lease()
				identity := credential.Lease{Handle: bytes.Clone(held.Handle), Revision: held.Revision}
				if release {
					rig.cache.Release(held)
				}

				tc.end(t, rig, identity)
				if !release {
					require.Empty(t, rig.issuer.retiredLeases(), "a lease that a copy of is out is retired when the copy is given back")
					rig.cache.Release(held)
				}
				rig.settle()

				retired := rig.issuer.retiredLeases()
				require.Len(t, retired, 1)
				require.Equal(t, tc.cause, retired[0].cause)
				require.Equal(t, rig.who.Plugin, retired[0].consumer, "for the plugin whose lease it was")
				require.Equal(t, rig.id, retired[0].credential, "of the recipe")
				require.Equal(t, rig.issuer.call(0).operation, retired[0].operation, "made by the issue that made it")
				require.Equal(t, identity.Handle, retired[0].seen, "under the handle that it was served under")
				require.True(t, retired[0].served)
				require.Equal(t, credential.Explicit, retired[0].recipe.Revocation, "with the class that the recipe has")
				require.Equal(t, "the credential of the test", retired[0].recipe.Label)
			})
		}
	}
}

// A lease that is replaced is retired after the lease that replaces it is served: a plugin that took the old one is swapped to the new
// one, and the old is not ended before that.
func TestLeaseCacheAReplacedLeaseIsRetiredOnlyAfterTheLeaseThatReplacesItIsServed(t *testing.T) {
	rig := newCacheRig(t)
	watch, _, cancel := rig.subscribe()
	defer cancel()
	rig.cache.Release(rig.lease())
	var identity LeaseIdentity
	var current bool
	rig.issuer.onRetire = func() { identity, current = rig.current() }

	rig.step(70 * time.Second)

	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1)
	require.Equal(t, CauseReplaced, retired[0].cause)
	require.True(t, current, "a lease was served when the old one was retired")
	require.NotEqual(t, retired[0].digest, identity.HandleDigest, "and it was the new one")
	require.Greater(t, identity.Revision, retired[0].revision)
	require.Equal(t, []credential.ReplacementStatus{credential.StatusActive, credential.StatusActive}, statuses(watch.told()),
		"the plugin was told of the new lease before the old one was retired")
}

// A lease that was ended while copies of it were out is retired when the last is given back, for the cause that ended it, and the end of
// the cache keeps that cause for it, as it gives its own to a lease that was still served.
func TestLeaseCacheACauseIsKeptForALeaseThatWaitsForItsCopiesAndTheEndOfTheCacheDoesNotChangeIt(t *testing.T) {
	rig := newCacheRig(t)
	first, second := rig.lease(), rig.lease()
	rig.reject(first)
	rig.settle()
	rig.cache.Release(first)
	require.Empty(t, rig.issuer.retiredLeases(), "one copy is still out")
	replacement := rig.lease()
	require.Equal(t, "tok-2", token(replacement), "the lease that replaced it is served")

	rig.cache.Close()

	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 2, "the lease that waited for its copy, and the lease that was served")
	causes := map[string]RetireCause{}
	for _, lease := range retired {
		causes[lease.revocation] = lease.cause
	}
	require.Equal(t, map[string]RetireCause{"revocation-1": CauseRejected, "revocation-2": CauseShutdown}, causes)
	rig.cache.Release(second)
	rig.cache.Release(replacement)
	require.Len(t, rig.issuer.retiredLeases(), 2, "a copy that is given back after the end of the cache retires nothing again")
}

// What a renewal returns is the lease that the entry serves: when the cache does not serve it, it is wiped and nothing is retired for it,
// because retiring it would end the lease that is served. The lease is retired where it ends, with what the issuer last gave for it.
func TestLeaseCacheTheResultOfARenewalThatIsNotServedIsWipedAndNeverRetired(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
	held := rig.lease()
	rig.issuer.script(issuerStep{shape: func(issued *Issued) { issued.Type = "another.type/v1" }})

	rig.step(70 * time.Second)

	require.Equal(t, 1, rig.issuer.called(true), "the renewal was made")
	made := rig.issuer.lease(1)
	require.True(t, wiped(made.token) && wiped(made.state) && wiped(made.revocation), "what it returned was wiped")
	require.Empty(t, rig.issuer.retiredLeases(), "and nothing was retired for it")
	again := rig.lease()
	require.Equal(t, "tok-1", token(again), "the lease that is served is the one that it extended")
	rig.cache.Release(again)

	withdrawn(t, rig)
	rig.cache.Release(held)
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1, "the lease is retired once, where it ends")
	require.Equal(t, "revocation-1", retired[0].revocation, "with what the issuer gave for it")
	require.Equal(t, rig.issuer.call(0).operation, retired[0].operation, "and the issue that made it, not the renewal")
}

// A lease that is made and not served is retired under the handle that its issue was given, which is how a backend that noted the lease
// when it issued it knows which it is: whether the cache refused it or it was not wanted when it landed.
func TestLeaseCacheALeaseThatWasMadeAndNotServedIsRetiredUnderTheHandleOfItsIssue(t *testing.T) {
	for name, shape := range map[string]func(*Issued){
		"a type that is not the recipe's": func(issued *Issued) { issued.Type = "another.type/v1" },
		"material that is empty":          func(issued *Issued) { issued.Material = credential.Material{} },
		"an expiry that is not known":     func(issued *Issued) { issued.Expiry = credential.UnknownUntilRejected() },
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
			rig.issuer.script(issuerStep{shape: func(issued *Issued) {
				shape(issued)
				issued.State = []byte("state-of-a-lease-that-was-made")
				issued.RevocationHandle = []byte("revocation-of-a-lease-that-was-made")
			}})

			_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)

			require.ErrorIs(t, err, ErrUnavailable)
			rig.settle() // The waiter is woken before the attempt retires what it refused.
			retired := rig.issuer.retiredLeases()
			require.Len(t, retired, 1)
			require.Equal(t, CauseDiscarded, retired[0].cause)
			require.False(t, retired[0].served)
			require.Equal(t, "revocation-of-a-lease-that-was-made", retired[0].revocation, "it says how to revoke what the issuer made")
			require.Len(t, retired[0].seen, leaseHandleBytes, "it has a handle")
			require.Equal(t, rig.issuer.call(0).handle, retired[0].seen, "the one that the issue was given")
			require.Equal(t, rig.issuer.call(0).operation, retired[0].operation)
			require.Equal(t, rig.id, retired[0].credential)
			require.Equal(t, rig.who.Plugin, retired[0].consumer)
			require.True(t, wiped(retired[0].handle), "and the cache wipes it when Retire returns")
		})
	}
}

// The handle of an issue is the one its lease is served under, and the one that the renewal and the retirement of the lease name. It is
// the cache's copy that the backend is given, wiped when the call returns, and no two attempts have the same. An issue says whom the lease
// is made for and of which recipe, which the issuer never is, and a renewal says which issue made the lease.
func TestLeaseCacheTheHandleThatAnIssueIsGivenIsTheHandleOfTheLeaseItMakes(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.renewable = true
	held := rig.lease()
	issueHandle := rig.issuer.call(0).handle

	require.Len(t, issueHandle, leaseHandleBytes)
	require.Equal(t, issueHandle, held.Handle, "the lease is served under the handle that the issue was given")
	require.True(t, wiped(rig.issuer.call(0).given), "which the cache wipes, as it does the copies that a renewal is given, when the call returns")
	require.Equal(t, rig.who.Plugin, rig.issuer.call(0).consumer)
	require.Equal(t, rig.id, rig.issuer.call(0).credential)

	rig.step(70 * time.Second)
	require.Equal(t, issueHandle, rig.issuer.call(1).handle, "and the renewal names it")
	require.Equal(t, rig.issuer.call(0).operation, rig.issuer.call(1).issueOperation, "and the issue that made it")
	require.Equal(t, rig.who.Plugin, rig.issuer.call(1).consumer, "and whom the lease is for")
	require.Equal(t, rig.id, rig.issuer.call(1).credential, "and of which recipe")
	renewed := rig.lease()
	rig.reject(renewed)
	rig.settle()
	require.NotEqual(t, issueHandle, rig.issuer.call(2).handle, "a later issue has a handle of its own")

	rig.cache.Release(renewed)
	rig.cache.Release(held)
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1)
	require.Equal(t, issueHandle, retired[0].seen, "and so does the retirement")
}

// The issue of a recipe that revokes is not ended by what ends its entry. It lands, and is retired at once as a lease that nobody serves,
// under the handle that it was given: the only way that the backend learns that it exists, and can revoke it. An entry that is ended
// whole takes the lease with it, and one that is parked stays parked, and nothing is served of what the issue made.
func TestLeaseCacheTheIssueOfARecipeThatRevokesLandsWhenItsEntryEndsAndIsRetiredAtOnce(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, rig *cacheRig){
		"the last binding is cleared": withdrawn,
		"the recipe is deleted": func(_ *testing.T, rig *cacheRig) {
			// The recipe book no longer has it: the caller that waited for the issue is not given another by the recipe that it left.
			rig.recipes.remove(rig.who.Plugin, rig.id)
			forgotten(rig, CauseRecipeDeleted)
		},
		"the credential that it reads is deleted": func(_ *testing.T, rig *cacheRig) {
			rig.cache.InputGone("login-1")
		},
		"a person resets the parked recipe": func(t *testing.T, rig *cacheRig) {
			rig.cache.InputGone("login-1")
			require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id))
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
			parked := newGate()
			defer parked.open()
			rig.issuer.script(issuerStep{hold: parked})
			retired := make(chan struct{}, 4)
			rig.issuer.onRetire = func() { retired <- struct{}{} }
			go func() { _, _ = rig.cache.Lease(t.Context(), rig.who, rig.id) }()
			awaitSignal(t, parked.entered, "the issue is at the backend")

			end(t, rig)

			require.NoError(t, rig.issuer.call(0).ctx.Err(), "the issue was not ended")
			parked.open()
			awaitSignal(t, retired, "what the issue made is retired")
			rig.settle()
			made := rig.issuer.retiredLeases()
			require.Len(t, made, 1, "once")
			require.Equal(t, CauseDiscarded, made[0].cause)
			require.False(t, made[0].served, "as a lease that was never served")
			require.Equal(t, rig.issuer.call(0).handle, made[0].seen, "under the handle that the issue was given")
			require.Equal(t, rig.issuer.call(0).operation, made[0].operation)
		})
	}
}

// A recipe whose leases end of themselves is not given the lease that it left behind: its issue is ended as it was, and nothing is made
// that nobody could end.
func TestLeaseCacheTheIssueOfARecipeThatDoesNotRevokeIsStillEndedWithItsEntry(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, rig *cacheRig){
		"the last binding is cleared": withdrawn,
		"the recipe is deleted":       func(_ *testing.T, rig *cacheRig) { forgotten(rig, CauseRecipeDeleted) },
		"the credential that it reads is deleted": func(_ *testing.T, rig *cacheRig) {
			rig.cache.InputGone("login-1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.TTLBound))
			parked := newGate()
			defer parked.open()
			rig.issuer.script(issuerStep{hold: parked})
			go func() { _, _ = rig.cache.Lease(t.Context(), rig.who, rig.id) }()
			awaitSignal(t, parked.entered, "the issue is at the backend")

			end(t, rig)

			require.Error(t, rig.issuer.call(0).ctx.Err(), "the issue was ended")
		})
	}
}

// The class that a lease is stamped with is the recipe's, and a recipe that names none is ttl-bound.
func TestLeaseCacheALeaseIsStampedWithTheClassOfItsRecipe(t *testing.T) {
	for name, tc := range map[string]struct{ class, stamped credential.RevocationClass }{
		"none":      {"", credential.TTLBound},
		"ttl-bound": {credential.TTLBound, credential.TTLBound},
		"explicit":  {credential.Explicit, credential.Explicit},
		"verified":  {credential.Verified, credential.Verified},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(tc.class))

			require.Equal(t, tc.stamped, rig.lease().Revocation)
		})
	}
}

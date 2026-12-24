package credentialhost

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

const signedInCandidate = "candidate-a"

// recipeOf is a recipe that asks the plugin's issuer for the candidate.
func recipeOf(plugin, issuer, candidate string) Recipe {
	recipe := testRecipe()
	recipe.Issuer, recipe.Candidate = credential.IssuerRef{Plugin: plugin, Issuer: issuer}, candidate
	return recipe
}

// parkedFor makes the entry of a recipe for a plugin, parked because its issuer answered err.
func (r *cacheRig) parkedFor(who Requester, id CredentialID, recipe Recipe, err error) {
	r.t.Helper()
	r.recipes.add(who.Plugin, id, recipe)
	r.issuer.failWith(err)
	_, leaseErr := r.cache.Lease(r.t.Context(), who, id)
	require.ErrorIs(r.t, leaseErr, ErrSignInRequired)
	r.settle()
	r.issuer.failWith(nil)
}

func TestASignInResetsTheRecipesThatWaitedForItAndNoOthers(t *testing.T) {
	rig := newCacheRig(t)
	other := Requester{Plugin: "another-plugin", Connection: "conn", Slot: "api"}
	waiting := recipeOf("issuer-plugin", "issuer", signedInCandidate)
	rig.parkedFor(rig.who, "waits", waiting, ErrSignInRequired)
	rig.parkedFor(other, "waits", waiting, ErrSignInRequired)
	rig.parkedFor(rig.who, "another-issuer", recipeOf("issuer-plugin", "second", signedInCandidate), ErrSignInRequired)
	rig.parkedFor(rig.who, "another-candidate", recipeOf("issuer-plugin", "issuer", "candidate-b"), ErrSignInRequired)
	rig.parkedFor(rig.who, "another-plugins", recipeOf("second-plugin", "issuer", signedInCandidate), ErrSignInRequired)
	rig.parkedFor(rig.who, "refused", waiting, ErrPermanent)

	rig.recipes.add(rig.who.Plugin, "rejected", waiting)
	for range 2 {
		lease, err := rig.cache.Lease(t.Context(), rig.who, "rejected")
		require.NoError(t, err)
		require.NoError(t, rig.cache.Reject(t.Context(), rig.who, "rejected", lease.Handle, lease.Revision))
		rig.cache.Release(lease)
		rig.settle()
	}

	reads := recipeOf("issuer-plugin", "issuer", signedInCandidate)
	reads.Inputs = map[string]CredentialID{"session": "an-input"}
	rig.parkedFor(rig.who, "input-gone", reads, ErrSignInRequired)
	rig.cache.InputGone("an-input")

	asked := rig.issuer.callCount()
	rig.cache.SignedIn("issuer-plugin", signedInCandidate)
	rig.settle()

	require.Equal(t, asked+3, rig.issuer.callCount(), "the issuer is asked again at once for what waited")
	for _, reset := range []entryKey{{rig.who.Plugin, "waits"}, {other.Plugin, "waits"}, {rig.who.Plugin, "another-issuer"}} {
		state := rig.cache.State(reset.plugin, reset.id)
		require.Equal(t, ParkNone, state.Parked, reset.id)
		require.True(t, state.Served, reset.id)
	}
	for _, left := range []struct {
		id     CredentialID
		parked ParkReason
	}{
		{"another-candidate", ParkSignIn}, {"another-plugins", ParkSignIn}, {"refused", ParkRefused}, {"rejected", ParkRejected}, {"input-gone", ParkInputGone},
	} {
		require.Equal(t, left.parked, rig.cache.State(rig.who.Plugin, left.id).Parked, left.id)
	}
}

// An attempt that began before the person signed in may find that nobody is signed in after they did: it is made again, and does not park the recipe.
func TestAnAttemptThatBeganBeforeTheSignInDoesNotParkTheRecipe(t *testing.T) {
	rig := newCacheRig(t)
	rig.recipes.add(rig.who.Plugin, rig.id, recipeOf("issuer-plugin", "issuer", signedInCandidate))
	held := newGate()
	rig.issuer.script(issuerStep{hold: held, err: ErrSignInRequired})
	defer held.open()
	answer := make(chan error, 1)
	go func() {
		lease, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
		if err == nil {
			rig.cache.Release(lease)
		}
		answer <- err
	}()
	<-held.entered

	rig.cache.SignedIn("issuer-plugin", signedInCandidate)
	held.open()

	require.NoError(t, <-answer, "the caller that waited is given the lease of the attempt that follows")
	rig.settle()

	require.Equal(t, ParkNone, rig.state().Parked)
	require.True(t, rig.state().Served)
	require.Equal(t, 2, rig.issuer.callCount())
}

package credentialhost

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// What the lease cache does with the inputs of a recipe (Recipe.Inputs): the backend tells it which input failed an attempt, and the host
// tells it when the credential that an input names was deleted or replaced.

const (
	inputsIssuerPlugin = "issuer-plugin"
	inputsCredential   = CredentialID("session-1")
)

// chainedRecipe is the recipe of the rig, with one input that names the issuer plugin's credential.
func chainedRecipe() Recipe {
	recipe := testRecipe()
	recipe.Inputs = map[string]CredentialID{"vault": inputsCredential}
	return recipe
}

func newChainedRig(t *testing.T) *cacheRig {
	t.Helper()
	rig := newCacheRig(t)
	rig.recipes.add(rig.who.Plugin, rig.id, chainedRecipe())
	return rig
}

func TestAnInputThatIsGoneParksTheEntryAndTheConsumerIsToldThatTheCredentialIsNotConfigured(t *testing.T) {
	rig := newChainedRig(t)
	rig.issuer.script(issuerStep{err: &InputError{Slot: "vault", Failure: InputGone}})

	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)

	require.ErrorIs(t, err, ErrNotConfigured, "the plugin is told that the credential is not configured, as for any that is not there")
	require.NotErrorIs(t, err, ErrSignInRequired)
	state := rig.state()
	require.Equal(t, ParkInputGone, state.Parked, "the entry is parked, for the credential that is gone")
	require.Equal(t, "vault", state.Input, "and says which input")
	require.NoError(t, state.Failure, "a parked entry has no failure to tell")
	rig.step(time.Hour)
	require.Equal(t, 1, rig.issuer.callCount(), "nothing is attempted for it: the credential does not come back")
	_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrNotConfigured, "and every caller is told the same")
	require.Equal(t, 1, rig.issuer.callCount())

	require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id), "a person can ask again")
	rig.settle()
	require.Equal(t, 2, rig.issuer.callCount(), "which is one attempt")
	require.Equal(t, ParkNone, rig.state().Parked)
}

func TestAnInputThatNeedsASignInIsNotParkedAndIsAttemptedAgainWhenTheCauseIsOver(t *testing.T) {
	rig := newChainedRig(t)
	rig.issuer.script(issuerStep{err: &InputError{Slot: "vault", Failure: InputSignIn}})

	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)

	require.ErrorIs(t, err, ErrSignInRequired, "the plugin is told that a sign-in is needed, as for an issuer that needs one")
	require.NotErrorIs(t, err, ErrNotConfigured)
	state := rig.state()
	require.Equal(t, ParkNone, state.Parked, "the entry is not parked: the person ends this by a replacement of the credential")
	require.Equal(t, "vault", state.Input)
	var input *InputError
	require.ErrorAs(t, state.Failure, &input, "and it says how the last attempt failed")
	require.Equal(t, InputSignIn, input.Failure)

	rig.step(2 * time.Second) // The first backoff, with the jitter at the middle of its range.

	require.Equal(t, 2, rig.issuer.callCount(), "the issuer is asked again after a backoff")
	healed := rig.lease()
	require.Equal(t, "tok-1", token(healed), "and the lease is served once the cause is over")
	rig.cache.Release(healed)
	state = rig.state()
	require.Empty(t, state.Input, "the input is not to blame any more")
	require.NoError(t, state.Failure)
	require.True(t, state.Served)
}

func TestTheBackoffOfAnInputThatNeedsASignInGrowsAsAnyFailureDoes(t *testing.T) {
	rig := newChainedRig(t)
	rig.issuer.failWith(&InputError{Slot: "vault", Failure: InputSignIn})

	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrSignInRequired)
	rig.step(2 * time.Second)
	rig.step(4 * time.Second)
	rig.step(8 * time.Second)

	require.Equal(t, 4, rig.issuer.callCount(), "after 2, 4 and 8 seconds")
	rig.step(time.Second)
	require.Equal(t, 4, rig.issuer.callCount(), "and not in between")
	require.Empty(t, rig.state().Parked)
}

func TestTheCredentialOfAnInputThatIsDeletedWithdrawsTheLeaseAtOnceAndParksTheRecipe(t *testing.T) {
	rig := newCacheRig(t)
	rig.issuer.ttl = MaxLeaseTTL
	chained := chainedRecipe()
	chained.MaxTTL = MaxLeaseTTL
	rig.recipes.add(rig.who.Plugin, rig.id, chained)
	// A recipe of the same plugin whose issuer is another plugin's, and which reads the same credential: a credential is the host's, and
	// its deletion reaches every recipe that reads it.
	otherID := CredentialID("issue-other")
	elsewhere := chained
	elsewhere.Issuer.Plugin = "another-issuer"
	rig.recipes.add(rig.who.Plugin, otherID, elsewhere)
	watching, _, _ := rig.subscribe()
	first := rig.lease()
	rig.cache.Release(first)
	second, err := rig.cache.Lease(t.Context(), rig.who, otherID)
	require.NoError(t, err)
	rig.cache.Release(second)
	require.Equal(t, []credential.ReplacementStatus{credential.StatusActive}, statuses(watching.told()))

	rig.cache.InputGone("another-credential")
	_, stillServed := rig.current()
	require.True(t, stillServed, "a credential that is not this recipe's input does not touch the lease")

	rig.cache.InputGone(inputsCredential)

	require.Equal(t, []credential.ReplacementStatus{credential.StatusUnbound}, statuses(watching.told()),
		"the plugin that watches the lease is told at once that it is unbound")
	_, served := rig.current()
	require.False(t, served, "the lease is not served any more")
	_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrNotConfigured)
	state := rig.state()
	require.Equal(t, ParkInputGone, state.Parked)
	require.Equal(t, "vault", state.Input)
	require.False(t, state.Served)
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 2, "the leases that were served are retired")
	require.True(t, retired[0].served)
	require.True(t, retired[1].served)
	_, err = rig.cache.Lease(t.Context(), rig.who, otherID)
	require.ErrorIs(t, err, ErrNotConfigured, "the other recipe reads the same credential, and is parked as well")
	require.Equal(t, ParkInputGone, rig.cache.State(rig.who.Plugin, otherID).Parked)
	require.Equal(t, 2, rig.issuer.callCount(), "and nothing was issued again")
}

func TestAnAttemptThatIsUnderWayWhenTheCredentialOfItsInputIsDeletedLandsOnAParkedEntryAndIsDropped(t *testing.T) {
	rig := newChainedRig(t)
	parked := newGate()
	rig.issuer.script(issuerStep{hold: parked, deaf: true})
	done := make(chan error, 1)
	go func() {
		_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
		done <- err
	}()
	awaitSignal(t, parked.entered, "the attempt reached the backend")

	rig.cache.InputGone(inputsCredential)
	parked.open()

	require.ErrorIs(t, awaitErr(t, done), ErrNotConfigured, "the caller that waited is told that the credential is not configured")
	rig.settle()
	require.False(t, rig.state().Served, "what the attempt made is not served")
	require.Equal(t, ParkInputGone, rig.state().Parked)
	require.Len(t, rig.issuer.retiredLeases(), 1, "and is retired")
}

// A credential that is deleted is what a recipe waits for, whatever parked its entry before: the issuer that needed a person, or refused
// what it was asked for good, is not helped by anyone once the credential that the recipe reads is gone, so that the plugin is told that
// the credential is not configured, and which input is gone, and not that a sign-in is wanted.
func TestTheCredentialOfAnInputThatIsDeletedTakesThePlaceOfWhateverParkedTheEntryBefore(t *testing.T) {
	for name, tc := range map[string]struct {
		failure error
		parked  ParkReason
	}{
		"the issuer needed a person":  {ErrSignInRequired, ParkSignIn},
		"the issuer refused for good": {ErrPermanent, ParkRefused},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newChainedRig(t)
			rig.issuer.script(issuerStep{err: tc.failure})
			_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
			require.ErrorIs(t, err, ErrSignInRequired)
			require.Equal(t, tc.parked, rig.state().Parked)

			rig.cache.InputGone(inputsCredential)

			state := rig.state()
			require.Equal(t, ParkInputGone, state.Parked, "the deleted credential is what the recipe waits for now")
			require.Equal(t, "vault", state.Input, "and the input that is gone is told")
			_, err = rig.cache.Lease(t.Context(), rig.who, rig.id)
			require.ErrorIs(t, err, ErrNotConfigured, "the plugin is told that the credential is not configured")
			require.NotErrorIs(t, err, ErrSignInRequired, "and no longer that a sign-in is wanted, which no one can give")
			require.Equal(t, 1, rig.issuer.callCount(), "and nothing is attempted")
		})
	}
}

func TestAReplacementOfTheCredentialOfAnInputResetsTheRecipesThatTheIssuerRefusedAndNoOthers(t *testing.T) {
	rig := newChainedRig(t)
	rig.issuer.script(issuerStep{err: ErrPermanent})
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrSignInRequired)
	require.Equal(t, ParkRefused, rig.state().Parked)

	rig.cache.InputReplaced("another-credential")
	rig.settle()
	require.Equal(t, 1, rig.issuer.callCount(), "a replacement of a credential that is not its input does nothing")

	rig.cache.InputReplaced(inputsCredential)
	rig.settle()

	require.Equal(t, 2, rig.issuer.callCount(), "the issuer is asked again, once")
	require.Equal(t, ParkNone, rig.state().Parked)
	served := rig.lease()
	require.Equal(t, "tok-1", token(served))
	rig.cache.Release(served)

	rig.cache.InputReplaced(inputsCredential)
	rig.settle()
	require.Equal(t, 2, rig.issuer.callCount(), "a lease that is served is not made again for a replacement")
}

func TestAReplacementOfTheCredentialOfAnInputLeavesTheEntriesThatNeedAPersonOrAreGoneForItAsTheyAre(t *testing.T) {
	for name, tc := range map[string]struct {
		fail error
		park ParkReason
	}{
		"an issuer that needs a person": {fail: ErrSignInRequired, park: ParkSignIn},
		"a credential that is gone":     {fail: &InputError{Slot: "vault", Failure: InputGone}, park: ParkInputGone},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newChainedRig(t)
			rig.issuer.script(issuerStep{err: tc.fail})
			_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
			require.Error(t, err)

			rig.cache.InputReplaced(inputsCredential)
			rig.settle()

			require.Equal(t, 1, rig.issuer.callCount())
			require.Equal(t, tc.park, rig.state().Parked)
		})
	}
	rig := newChainedRig(t)
	rig.issuer.script(issuerStep{err: &InputError{Slot: "other", Failure: InputSignIn}})
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrSignInRequired)
	rig.cache.InputReplaced(inputsCredential)
	rig.settle()
	require.Equal(t, 1, rig.issuer.callCount(), "one that backs off for another input finds the replacement of this one at its next attempt")
}

func TestWhatAnInputErrorSaysIsFixedWords(t *testing.T) {
	gone := &InputError{Slot: "vault", Failure: InputGone}
	signIn := &InputError{Slot: "vault", Failure: InputSignIn}

	require.ErrorIs(t, gone, ErrNotConfigured)
	require.NotErrorIs(t, gone, ErrSignInRequired)
	require.ErrorIs(t, signIn, ErrSignInRequired)
	require.NotErrorIs(t, signIn, ErrNotConfigured)
	require.NotErrorIs(t, signIn, ErrUnavailable)
	require.NotContains(t, gone.Error(), "vault", "the text of the error says nothing of the slot")
	kept := failureOf(errors.Join(errors.New(canarySource), signIn))
	var input *InputError
	require.ErrorAs(t, kept, &input)
	require.Equal(t, InputSignIn, input.Failure)
	require.Equal(t, "vault", input.Slot)
	require.NotContains(t, kept.Error(), canarySource, "and what else the error said is not kept")
}

func TestTheCapOfALeaseIsTheLeastOfTheRecipesAndWhatTheInputsHaveLeft(t *testing.T) {
	for name, tc := range map[string]struct {
		limit, remaining, capped time.Duration
		ok                       bool
	}{
		"inputs that last longer than the cap":                  {limit: time.Hour, remaining: 3 * time.Hour, capped: time.Hour, ok: true},
		"inputs that end within the cap":                        {limit: time.Hour, remaining: 10 * time.Minute, capped: 10*time.Minute - leaseRoom, ok: true},
		"inputs that end an hour and a second from now":         {limit: time.Hour, remaining: time.Hour + leaseRoom, capped: time.Hour, ok: true},
		"the least that a lease is served for":                  {limit: time.Hour, remaining: MinLeaseTTL + leaseRoom, capped: MinLeaseTTL, ok: true},
		"inputs that end before a lease could be served":        {limit: time.Hour, remaining: MinLeaseTTL + leaseRoom - time.Nanosecond, capped: MinLeaseTTL - time.Nanosecond, ok: false},
		"inputs that have ended":                                {limit: time.Hour, remaining: -time.Second, capped: -time.Second - leaseRoom, ok: false},
		"a cap of its own that is shorter than the inputs' own": {limit: 3 * time.Second, remaining: time.Hour, capped: 3 * time.Second, ok: true},
	} {
		t.Run(name, func(t *testing.T) {
			capped, ok := InputCap(tc.limit, tc.remaining)

			require.Equal(t, tc.ok, ok)
			require.Equal(t, tc.capped, capped)
		})
	}
}

// expiredOnSignIn is the rig of a recipe over inputsCredential whose lease was served, whose renewals failed because the input needs a sign-in,
// and whose lease has run out, with a watcher that was told of all that. The issuer is healed, and the backoff of the entry has not run out.
func expiredOnSignIn(t *testing.T) (*cacheRig, *watcher) {
	t.Helper()
	rig := newChainedRig(t)
	watching, _, _ := rig.subscribe()
	first := rig.lease()
	rig.cache.Release(first)
	rig.issuer.failWith(&InputError{Slot: "vault", Failure: InputSignIn})
	rig.walk(200 * time.Second)
	state := rig.state()
	require.Equal(t, credential.StatusExpired, state.Status)
	require.Equal(t, "vault", state.Input)
	require.Equal(t, []credential.ReplacementStatus{credential.StatusActive, credential.StatusExpired}, statuses(watching.told()))
	rig.withEntry(func(e *entry) {
		require.True(t, e.retryAt.After(rig.clock.Now()), "the next attempt is not due: the backoff of the entry has not run out")
	})
	rig.issuer.failWith(nil)
	return rig, watching
}

func TestTheReplacementOfTheInputThatNeedsASignInStartsTheExpiredEntryAtOnceAndTheWatcherIsToldOfTheNewLease(t *testing.T) {
	rig, watching := expiredOnSignIn(t)
	calls := rig.issuer.callCount()

	rig.cache.InputReplaced(inputsCredential)
	rig.settle() // No time passes: the attempt is the replacement's, and not the backoff's.

	require.Equal(t, calls+1, rig.issuer.callCount(), "the issuer is asked once")
	require.Equal(t, []credential.ReplacementStatus{credential.StatusIssuing, credential.StatusActive}, statuses(watching.told()))
	healed := rig.lease()
	require.Equal(t, "tok-2", token(healed))
	rig.cache.Release(healed)
	state := rig.state()
	require.True(t, state.Served)
	require.NoError(t, state.Failure)
	require.Empty(t, state.Input)
}

func TestTheReplacementOfTheInputThatNeedsASignInStartsTheEntryWhoseLeaseIsStillServedAndWhoseRenewalFailed(t *testing.T) {
	rig := newChainedRig(t)
	first := rig.lease()
	rig.cache.Release(first)
	rig.issuer.failWith(&InputError{Slot: "vault", Failure: InputSignIn})
	rig.walk(75 * time.Second) // The renewal is due between 60 and 80 seconds, and fails.
	require.True(t, rig.state().Served, "the lease is served still")
	require.Equal(t, "vault", rig.state().Input)
	rig.issuer.failWith(nil)
	calls := rig.issuer.callCount()

	rig.cache.InputReplaced(inputsCredential)
	rig.settle()

	require.Equal(t, calls+1, rig.issuer.callCount())
	replaced := rig.lease()
	require.Equal(t, "tok-2", token(replaced))
	rig.cache.Release(replaced)
	require.Empty(t, rig.state().Input)
}

func TestTheReplacementOfACredentialThatNothingWaitsForStartsNoAttempt(t *testing.T) {
	rig, _ := expiredOnSignIn(t)
	calls := rig.issuer.callCount()

	rig.cache.InputReplaced("another-credential")
	rig.settle()

	require.Equal(t, calls, rig.issuer.callCount(), "an entry waits for the credential that its input names, of its issuer's plugin")

	healthy := newChainedRig(t)
	held := healthy.lease()
	healthy.cache.Release(held)
	calls = healthy.issuer.callCount()

	healthy.cache.InputReplaced(inputsCredential)
	healthy.settle()

	require.Equal(t, calls, healthy.issuer.callCount(), "and an entry that waits for nothing is not asked again")
	require.True(t, healthy.state().Served)
}

func TestTheReplacementOfAnInputThatFailedAnAttemptForAnotherReasonLeavesTheBackoffAlone(t *testing.T) {
	rig := newChainedRig(t)
	rig.issuer.script(issuerStep{err: ErrUnavailable})
	_, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
	require.ErrorIs(t, err, ErrUnavailable)
	require.Equal(t, 1, rig.issuer.callCount())

	rig.cache.InputReplaced(inputsCredential)
	rig.settle()

	require.Equal(t, 1, rig.issuer.callCount(), "the failure was not the input's: the attempt is made when its backoff ends")
	rig.step(2 * time.Second)
	require.Equal(t, 2, rig.issuer.callCount())
}

// A person's reset of a recipe that needs one is the other way that a park ends: what a consumer that holds a watch is told is the same as
// for a replacement of an input.
func TestTheResetOfAParkedRecipeStartsItAtOnceAndTheWatcherIsToldOfTheNewLease(t *testing.T) {
	rig := newCacheRig(t)
	watching, _, _ := rig.subscribe()
	first := rig.lease()
	rig.cache.Release(first)
	rig.issuer.failWith(ErrSignInRequired)
	rig.walk(100 * time.Second) // The renewal parks the entry, and the lease that is served ends.
	require.Equal(t, ParkSignIn, rig.state().Parked)
	require.Equal(t, []credential.ReplacementStatus{credential.StatusActive, credential.StatusNeedsInteraction}, statuses(watching.told()))
	rig.issuer.failWith(nil)

	require.True(t, rig.cache.Reset(rig.who.Plugin, rig.id))
	rig.settle()

	require.Equal(t, []credential.ReplacementStatus{credential.StatusIssuing, credential.StatusActive}, statuses(watching.told()))
	healed := rig.lease()
	require.Equal(t, "tok-2", token(healed))
	rig.cache.Release(healed)
}

// A recipe is the host's, so any number of plugins read it: each has a lease of its own, made by a call of the issuer that names no plugin
// (IssueCall has no consumer, and the recipe is the same for all of them), and a person's reset of the recipe ends the parking of each.
func TestOneRecipeReadByTwoPluginsHasALeaseForEachAndTheIssuerIsToldOfNeitherAndAResetEndsTheParkingOfBoth(t *testing.T) {
	rig := newCacheRig(t)
	other := Requester{Plugin: "another-plugin", Connection: "conn", Slot: "api"}
	rig.recipes.add(other.Plugin, rig.id, testRecipe())

	first := rig.lease()
	second, err := rig.cache.Lease(t.Context(), other, rig.id)
	require.NoError(t, err)

	require.Equal(t, 2, rig.issuer.callCount(), "one lease for each plugin that reads the recipe")
	require.NotEqual(t, first.Handle, second.Handle, "which are the plugins' own")
	require.Equal(t, rig.issuer.calls[0].recipe, rig.issuer.calls[1].recipe, "and the issuer is asked the same of both, with no word of which plugin it is for")
	require.NotEqual(t, rig.issuer.calls[0].operation, rig.issuer.calls[1].operation)
	states := rig.cache.StatesOf(rig.id)
	require.Len(t, states, 2)
	require.Equal(t, []string{other.Plugin, rig.who.Plugin}, []string{states[0].Plugin, states[1].Plugin}, "in the order of the plugins' IDs")
	require.True(t, states[0].State.Served)
	require.True(t, states[1].State.Served)
	rig.cache.Release(first)
	rig.cache.Release(second)

	rig.issuer.failWith(ErrSignInRequired)
	rig.walk(100 * time.Second) // The renewals park both entries, and the leases that were served end.
	for _, state := range rig.cache.StatesOf(rig.id) {
		require.Equal(t, ParkSignIn, state.State.Parked, state.Plugin)
	}
	rig.issuer.failWith(nil)

	require.True(t, rig.cache.ResetAll(rig.id), "a person acted on the recipe")

	for _, state := range rig.cache.StatesOf(rig.id) {
		require.Equal(t, ParkNone, state.State.Parked, state.Plugin)
	}
	require.False(t, rig.cache.ResetAll(rig.id), "and a recipe that is not parked is not reset")
}

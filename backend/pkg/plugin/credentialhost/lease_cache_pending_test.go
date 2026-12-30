package credentialhost

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// A lease that ends while a copy of it is out is retired when the last copy is given back. A caller that needs the backend told before it goes
// on (the removal of an issuer's plugin, which must have its leases revoked before the plugin stops) waits for that with AwaitRetired, and gives
// it up with Abandon when the plugin is gone.

// probeContext is a context whose Done is first called when the caller begins to wait on it: a test that needs to know that AwaitRetired has
// found something to wait for waits for reached, with no time involved.
type probeContext struct {
	context.Context
	reached chan struct{}
	once    sync.Once
}

func newProbeContext(parent context.Context) *probeContext {
	return &probeContext{Context: parent, reached: make(chan struct{})}
}

func (p *probeContext) Done() <-chan struct{} {
	p.once.Do(func() { close(p.reached) })
	return p.Context.Done()
}

// issuedBy picks out the recipes that the issuer plugin issues.
func issuedBy(plugin string) func(Recipe) bool {
	return func(recipe Recipe) bool { return recipe.Issuer.Plugin == plugin }
}

// forgottenIssuer ends every entry of the issuer plugin as the removal of the plugin does.
func forgottenIssuer(rig *cacheRig, issuerPlugin string) {
	rig.cache.Forget(func(_ string, _ CredentialID, issuer credential.IssuerRef) (RetireCause, bool) {
		return CauseIssuerRemoved, issuer.Plugin == issuerPlugin
	})
}

// awaitReached waits until the probe's caller waits on it, and fails with what it was that did not wait.
func awaitReached(t *testing.T, probe *probeContext, what string) {
	t.Helper()
	select {
	case <-probe.reached:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, what)
	}
}

// awaitDone waits until the channel is closed, and fails with what it was that did not end.
func awaitDone(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, what)
	}
}

// AwaitRetired waits for the lease that ended while a copy of it is out, which is retired when the copy is given back, and returns once the
// backend has been told.
func TestLeaseCacheAwaitRetiredWaitsForTheLeaseThatEndedWithACopyOutUntilItIsRetired(t *testing.T) {
	rig := newCacheRig(t)
	held := rig.lease()
	forgottenIssuer(rig, testRecipe().Issuer.Plugin)
	require.Empty(t, rig.issuer.retiredLeases(), "a copy is out: the lease is retired when the last is given back")

	probe := newProbeContext(t.Context())
	done := make(chan struct{})
	go func() {
		rig.cache.AwaitRetired(probe, issuedBy(testRecipe().Issuer.Plugin))
		close(done)
	}()
	awaitReached(t, probe, "AwaitRetired did not wait for a lease whose copy is out")

	rig.cache.Release(held)

	awaitDone(t, done, "AwaitRetired did not return when the lease was retired")
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1)
	require.Equal(t, CauseIssuerRemoved, retired[0].cause)
}

// The retirement that began when the last copy was given back is not over until the backend has returned: AwaitRetired waits for the call that
// is under way, whose lease has left the cache's grants already.
func TestLeaseCacheAwaitRetiredWaitsForTheBackendCallThatIsUnderWay(t *testing.T) {
	rig := newCacheRig(t)
	held := rig.lease()
	forgottenIssuer(rig, testRecipe().Issuer.Plugin)
	entered, proceed := make(chan struct{}), make(chan struct{})
	rig.issuer.onRetire = func() {
		close(entered)
		<-proceed
	}
	t.Cleanup(func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	})
	given := make(chan struct{})
	go func() {
		rig.cache.Release(held)
		close(given)
	}()
	awaitDone(t, entered, "the lease was not retired when the copy was given back")

	probe := newProbeContext(t.Context())
	done := make(chan struct{})
	go func() {
		rig.cache.AwaitRetired(probe, issuedBy(testRecipe().Issuer.Plugin))
		close(done)
	}()
	awaitReached(t, probe, "AwaitRetired did not wait for the backend call that is under way")
	close(proceed)

	awaitDone(t, done, "AwaitRetired did not return when the backend had returned")
	awaitDone(t, given, "the copy was not given back")
}

// What has no copy out is retired at once, as it was, and nothing waits for it; a lease of another plugin's issuer, whose copy is out, is not
// waited for; and a wait that its context ends returns although a lease is pending.
func TestLeaseCacheAwaitRetiredReturnsAtOnceForWhatIsRetiredAtOnceAndForWhatIsAnotherPluginsAndWhenItsContextEnds(t *testing.T) {
	rig := newCacheRig(t)
	other := testRecipe()
	other.Issuer.Plugin = "another-issuer-plugin"
	rig.recipes.add(rig.who.Plugin, "issue-2", other)
	held, err := rig.cache.Lease(t.Context(), rig.who, "issue-2")
	require.NoError(t, err)
	rig.cache.Release(rig.lease()) // The lease of the plugin under test has no copy out.

	forgottenIssuer(rig, testRecipe().Issuer.Plugin)
	forgottenIssuer(rig, other.Issuer.Plugin)

	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1, "the lease that has no copy out is retired at once")
	require.Equal(t, CauseIssuerRemoved, retired[0].cause)
	done := make(chan struct{})
	go func() {
		rig.cache.AwaitRetired(t.Context(), issuedBy(testRecipe().Issuer.Plugin))
		close(done)
	}()
	awaitDone(t, done, "AwaitRetired waited for a lease that was retired at once, or for another plugin's")

	ended, cancel := context.WithCancel(t.Context())
	cancel()
	rig.cache.AwaitRetired(ended, issuedBy(other.Issuer.Plugin)) // Its lease is pending, and the context has ended.
	rig.cache.Release(held)
	require.Len(t, rig.issuer.retiredLeases(), 2, "and it is retired when its copy is given back")
}

// Abandon gives up the retirement that waits for a copy: what the cache holds of the lease is wiped, the copy that is given back afterwards
// tells the backend of nothing, and a lease of another plugin's issuer is left as it was.
func TestLeaseCacheAbandonGivesUpTheRetirementsThatWaitForCopiesOfOneIssuerPluginAndWipesWhatTheyHold(t *testing.T) {
	rig := newCacheRig(t)
	other := testRecipe()
	other.Issuer.Plugin = "another-issuer-plugin"
	rig.recipes.add(rig.who.Plugin, "issue-2", other)
	heldOther, err := rig.cache.Lease(t.Context(), rig.who, "issue-2")
	require.NoError(t, err)
	held := rig.lease()
	forgottenIssuer(rig, testRecipe().Issuer.Plugin)
	forgottenIssuer(rig, other.Issuer.Plugin)
	var kept *grant
	rig.cache.mu.Lock()
	for g := range rig.cache.unretired {
		if g.entry.recipe.Issuer.Plugin == testRecipe().Issuer.Plugin {
			kept = g
		}
	}
	rig.cache.mu.Unlock()
	require.NotNil(t, kept)
	require.False(t, wiped(kept.handle), "the cache holds the handle of the lease until it is retired")

	rig.cache.Abandon(testRecipe().Issuer.Plugin)

	require.True(t, wiped(kept.handle))
	require.True(t, wiped(kept.state))
	done := make(chan struct{})
	go func() {
		rig.cache.AwaitRetired(t.Context(), issuedBy(testRecipe().Issuer.Plugin))
		close(done)
	}()
	awaitDone(t, done, "AwaitRetired waited for a retirement that was given up")
	rig.cache.Release(held)
	require.Empty(t, rig.issuer.retiredLeases(), "a copy that is given back after the retirement was given up tells the backend of nothing")
	rig.cache.Release(heldOther)
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1, "the lease of the other plugin's issuer is retired as it was")
	require.Equal(t, other.Issuer.Plugin, retired[0].recipe.Issuer.Plugin)
}

// A retirement whose last copy was given back, and whose backend call is under way, cannot be taken back: Abandon names it (the operation of
// the issue that made the lease) and leaves it to finish, so that the caller can refuse the call when it comes.
func TestLeaseCacheAbandonNamesTheRetirementsThatAreUnderWayAndLeavesThemToFinish(t *testing.T) {
	rig := newCacheRig(t)
	held := rig.lease()
	operation := rig.issuer.call(0).operation
	forgottenIssuer(rig, testRecipe().Issuer.Plugin)
	entered, proceed := make(chan struct{}), make(chan struct{})
	rig.issuer.onRetire = func() {
		close(entered)
		<-proceed
	}
	t.Cleanup(func() {
		select {
		case <-proceed:
		default:
			close(proceed)
		}
	})
	given := make(chan struct{})
	go func() {
		rig.cache.Release(held)
		close(given)
	}()
	awaitDone(t, entered, "the lease was not retired when the copy was given back")

	underWay := rig.cache.Abandon(testRecipe().Issuer.Plugin)
	close(proceed)

	require.Equal(t, []string{operation}, underWay)
	awaitDone(t, given, "the copy was not given back")
	require.Len(t, rig.issuer.retiredLeases(), 1, "the call that was under way was left to finish")
	require.Empty(t, rig.cache.Abandon(testRecipe().Issuer.Plugin), "and nothing is under way once it has")
}

// The issue of a recipe that revokes is not ended when its entry is: it lands, and what it made is retired as a lease that nobody wanted
// (Recipes that revoke). AwaitRetired waits for that, so that a caller that has to have the lease revoked before the plugin goes can.
func TestLeaseCacheAwaitRetiredWaitsForTheIssueThatIsUnderWayWhenItsEntryIsForgottenUntilWhatItMadeIsRetired(t *testing.T) {
	rig := newCacheRig(t)
	rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
	parked := newGate()
	defer parked.open()
	rig.issuer.script(issuerStep{hold: parked})
	go func() { _, _ = rig.cache.Lease(t.Context(), rig.who, rig.id) }()
	awaitSignal(t, parked.entered, "the issue is at the backend")
	forgottenIssuer(rig, testRecipe().Issuer.Plugin)
	require.Empty(t, rig.issuer.retiredLeases(), "the issue has not landed")

	probe := newProbeContext(t.Context())
	done := make(chan struct{})
	go func() {
		rig.cache.AwaitRetired(probe, issuedBy(testRecipe().Issuer.Plugin))
		close(done)
	}()
	awaitReached(t, probe, "AwaitRetired did not wait for an issue that is under way")
	select {
	case <-done:
		require.FailNow(t, "AwaitRetired returned while the issue was under way")
	default:
	}

	parked.open()

	awaitDone(t, done, "AwaitRetired did not return when what the issue made was retired")
	retired := rig.issuer.retiredLeases()
	require.Len(t, retired, 1, "what the issue made was retired before AwaitRetired returned")
	require.Equal(t, CauseDiscarded, retired[0].cause)
}

// An issue that is ended with its entry (the recipe's leases end of themselves) leaves nothing to retire, and an issue of another plugin's issuer
// is not the plugin's: neither is waited for.
func TestLeaseCacheAwaitRetiredDoesNotWaitForAnIssueThatIsEndedOrThatAnotherPluginMade(t *testing.T) {
	for name, tc := range map[string]struct {
		class  credential.RevocationClass
		waitOn string
	}{
		"an issue that the removal ends":      {class: credential.TTLBound, waitOn: testRecipe().Issuer.Plugin},
		"an issue of another plugin's issuer": {class: credential.Explicit, waitOn: "another-issuer-plugin"},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(tc.class))
			parked := newGate()
			defer parked.open()
			rig.issuer.script(issuerStep{hold: parked, deaf: true})
			go func() { _, _ = rig.cache.Lease(t.Context(), rig.who, rig.id) }()
			awaitSignal(t, parked.entered, "the issue is at the backend")
			forgottenIssuer(rig, testRecipe().Issuer.Plugin)

			probe := newProbeContext(t.Context())
			done := make(chan struct{})
			go func() {
				rig.cache.AwaitRetired(probe, issuedBy(tc.waitOn))
				close(done)
			}()

			awaitDone(t, done, "AwaitRetired waited for an issue that it has nothing to wait for")
			select {
			case <-probe.reached:
				require.FailNow(t, "AwaitRetired began to wait")
			default:
			}
		})
	}
}

// An issue that lands and is served, and one that fails, are no longer waited for once they have: the count of the issues under way
// does not outlive them.
func TestLeaseCacheAwaitRetiredDoesNotWaitForAnIssueThatHasLanded(t *testing.T) {
	for name, fail := range map[string]bool{"it is served": false, "it fails": true} {
		t.Run(name, func(t *testing.T) {
			rig := newCacheRig(t)
			rig.recipes.add(rig.who.Plugin, rig.id, loginRecipe(credential.Explicit))
			if fail {
				rig.issuer.script(issuerStep{err: ErrUnavailable})
			}
			held, err := rig.cache.Lease(t.Context(), rig.who, rig.id)
			if fail {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				defer rig.cache.Release(held)
			}

			done := make(chan struct{})
			go func() {
				rig.cache.AwaitRetired(t.Context(), issuedBy(testRecipe().Issuer.Plugin))
				close(done)
			}()

			awaitDone(t, done, "AwaitRetired waited for an issue that had landed")
		})
	}
}

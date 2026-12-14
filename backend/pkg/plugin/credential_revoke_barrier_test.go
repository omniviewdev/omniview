package plugin

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// What a delete of a login and a reset of the store do about the leases that issuers that revoke made, which are live when they are asked for:
// they end the leases and have the issuers revoke them while the login that an issuer signs in with, and the journal that records the leases,
// still exist, and wait for that no longer than their budgets (settleLogin, settleAll). The engine's clock is a fake one, and so is the budget.

// servedLease is a lease that a consumer was served, which it gave back: what the test needs of it.
type servedLease struct {
	operation string
	expiry    time.Time
}

// loginRigServing is a host whose issuer signs in with a login that a person entered, and makes a lease of an hour with a revocation handle
// for each issue, and whose consumer was served one and gave its copy back. The cache reads the wall clock, and the clock of the engine is by it.
func loginRigServing(t *testing.T) (*revokeRig, *chainedFixture, credentialhost.CredentialID, servedLease) {
	t.Helper()
	rig, cf, login := newLoginRig(t)
	rig.clock = newFakeRevokeClockAt(time.Now())
	rig.attach()
	rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("token-" + request.OperationID)}, credential.Until(time.Now().Add(time.Hour)))
		lease.RevocationHandle = []byte("handle-of-" + request.OperationID)
		return lease, nil
	}
	lease, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
	require.NoError(t, err)
	expiry, finite := lease.Expiry.ExpiresAt()
	require.True(t, finite)
	rig.issued.Cache().Release(lease)
	asked := rig.client.asked()
	require.Len(t, asked, 1, "precondition: the issuer made the lease that was served")
	return rig, cf, login, servedLease{operation: asked[0].OperationID, expiry: expiry}
}

// entryOf is the journal's entry for the issue, whole.
func (rig *revokeRig) entryOf(operation string) *journalEntry {
	rig.t.Helper()
	entry, err := rig.issued.journal.read(rig.t.Context(), operation)
	require.NoError(rig.t, err)
	rig.t.Cleanup(entry.wipe)
	return entry
}

// holdsRevocation makes the issuer read the login as it revokes, say that it did, and wait for the test to let it answer: the answer that the
// test then gives is the one that comes back. It returns what the test waits for and lets go with.
func (rig *revokeRig) holdsRevocation(cf *chainedFixture, answer func() (credential.Observation, error)) (<-chan struct{}, func()) {
	enteredNow, gate := make(chan struct{}, 4), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	rig.t.Cleanup(release)
	rig.readsLogin(cf, func(string) (credential.Observation, error) {
		enteredNow <- struct{}{}
		<-gate
		return answer()
	})
	return enteredNow, release
}

// awaitEntered waits until the issuer is in the revocation that holdsRevocation holds.
func awaitEntered(t *testing.T, entered <-chan struct{}) {
	t.Helper()
	select {
	case <-entered:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the issuer was not asked to revoke the lease")
	}
}

// awaitReturn waits for the call that a test made on a goroutine of its own.
func awaitReturn(t *testing.T, returned <-chan error, what string) error {
	t.Helper()
	return awaitReturnIn(t, returned, 30*time.Second, what)
}

// awaitReturnIn is awaitReturn for a call that the test has ended by moving the clock of the engine: the wall clock gives it much less than the
// budget that is being tested, which a barrier that counted its budget on the wall clock would take whole.
func awaitReturnIn(t *testing.T, returned <-chan error, wait time.Duration, what string) error {
	t.Helper()
	select {
	case err := <-returned:
		return err
	case <-time.After(wait): // No verdict depends on it.
		require.FailNow(t, what)
		return nil
	}
}

// managerOver is a manager that holds the stored credentials and the recipes of the rig, which is all that a reset of the store takes of it.
func managerOver(rig *revokeRig) *pluginManager {
	pm := &pluginManager{}
	pm.credentialBinds.stored = rig.stored
	pm.credentialBinds.issued = rig.issued
	return pm
}

// A lease that is served is not left to stay valid when the login that the issuer signs in with is deleted: the delete ends it, the issuer is
// asked to revoke it while the login is there to sign in with, and only then is the login deleted.
func TestADeleteOfALoginRevokesTheLeaseThatIsServedWithItWhileTheLoginStillExists(t *testing.T) {
	rig, cf, login, served := loginRigServing(t)
	var read string
	rig.readsLogin(cf, func(text string) (credential.Observation, error) {
		read = text
		return revoked()
	})

	require.NoError(t, cf.stored.Delete(t.Context(), login))

	calls := rig.revokeCalls()
	require.Len(t, calls, 1, "the issuer was asked to revoke the lease that was served")
	require.Equal(t, "handle-of-"+served.operation, string(calls[0].op.RevocationHandle), "by the handle that it stated for it")
	require.Equal(t, "the-login", read, "and signed in with the login, which was there to read")
	entry := rig.entryOf(served.operation)
	require.Equal(t, leaseRevoked, entry.state, "and the entry says that it is revoked before the delete returned")
	require.Equal(t, credentialhost.CauseLoginDeleted, entry.cause)
	_, err := cf.stored.Info(t.Context(), login)
	require.ErrorIs(t, err, ErrCredentialNotFound, "and then the login is gone")
	require.Equal(t, credentialhost.ParkInputGone, rig.issued.Cache().State(issuedConsumer, rig.id).Parked, "and the recipe says that it waits for it")
}

// An issuer that cannot be reached is asked once, while the login is there, and the delete does not wait for it to come back: the lease ends as
// one that could not be revoked because the login was deleted, with the instant that it can be valid until, which the journal keeps as history.
func TestADeleteOfALoginThatTheIssuerCannotRevokeWithLeavesTheLeaseFailedBecauseTheLoginWasDeleted(t *testing.T) {
	rig, cf, login, served := loginRigServing(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))

	require.NoError(t, cf.stored.Delete(t.Context(), login), "the delete is not held for an issuer that cannot be reached")

	require.Len(t, rig.revokeCalls(), 1, "the issuer was asked once, while the login existed")
	owed := rig.entryOf(served.operation)
	require.Equal(t, leaseOwed, owed.state)
	require.Equal(t, reasonUnreachable, owed.reason)

	rig.clock.Advance(3 * time.Second) // The wait that the engine planned.
	rig.quiet()

	entry := rig.entryOf(served.operation)
	require.Equal(t, leaseFailed, entry.state)
	require.Equal(t, reasonLoginDeleted, entry.reason)
	require.Equal(t, credentialhost.CauseLoginDeleted, entry.cause)
	require.True(t, entry.notAfter.Equal(served.expiry.Add(revokeMargin)), "with the last instant that the lease can be valid")
	require.Len(t, rig.revokeCalls(), 1, "and the issuer was not asked again: the login is gone")
}

// The delete waits for the issuer for its budget at the most, on the engine's clock: an issuer that does not answer holds it for the ten seconds,
// and then the login is deleted all the same. The attempt that is under way goes on, and what the issuer says after that is recorded.
func TestADeleteOfALoginIsHeldForItsBudgetAtTheMostWhenTheIssuerDoesNotAnswer(t *testing.T) {
	rig, cf, login, served := loginRigServing(t)
	entered, release := rig.holdsRevocation(cf, func() (credential.Observation, error) {
		return credential.Observation{}, status.Error(codes.Unavailable, "")
	})
	deleted := make(chan error, 1)
	go func() { deleted <- cf.stored.Delete(t.Context(), login) }()
	awaitEntered(t, entered)
	select {
	case err := <-deleted:
		require.FailNow(t, "the delete did not wait for the revocation", "%v", err)
	default:
	}

	rig.clock.Advance(revokeDeleteBudget)

	require.NoError(t, awaitReturnIn(t, deleted, 5*time.Second, "the delete was not ended by its budget on the engine's clock"))
	_, err := cf.stored.Info(t.Context(), login)
	require.ErrorIs(t, err, ErrCredentialNotFound, "the login was deleted")
	release()
	rig.quiet()
	rig.clock.Advance(3 * time.Second)
	rig.quiet()
	entry := rig.entryOf(served.operation)
	require.Equal(t, leaseFailed, entry.state, "and what the issuer did not confirm ends as a lease that could not be revoked")
	require.Equal(t, reasonLoginDeleted, entry.reason)
}

// A lease that a consumer still holds a copy of is retired when the copy is given back, and the delete waits for that, and then for the revocation:
// the login is not deleted while the lease is owed to nobody.
func TestADeleteOfALoginWaitsForTheLeaseThatAConsumerHoldsACopyOfAndHasItRevoked(t *testing.T) {
	rig, cf, login, served := loginRigServing(t)
	held, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id) // A second copy of the lease that is served.
	require.NoError(t, err)
	var ended sync.Once
	unbound := make(chan struct{})
	_, unsubscribe, err := rig.issued.Cache().Subscribe(t.Context(), who(issuedConsumer), rig.id, func(next credential.Replacement) {
		if next.Status == credential.StatusUnbound {
			ended.Do(func() { close(unbound) })
		}
	})
	require.NoError(t, err)
	defer unsubscribe()
	var read string
	rig.readsLogin(cf, func(text string) (credential.Observation, error) {
		read = text
		return revoked()
	})
	deleted := make(chan error, 1)
	go func() { deleted <- cf.stored.Delete(t.Context(), login) }()
	select {
	case <-unbound: // The delete has ended the lease.
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the delete did not end the lease")
	}
	require.Empty(t, rig.revokeCalls(), "a copy is out: the lease is retired, and revoked, when it is given back")
	select {
	case err = <-deleted:
		require.FailNow(t, "the delete did not wait for the copy", "%v", err)
	default:
	}

	rig.issued.Cache().Release(held)

	require.NoError(t, awaitReturn(t, deleted, "the delete did not return"))
	require.Len(t, rig.revokeCalls(), 1)
	require.Equal(t, "the-login", read, "the issuer signed in with the login, which was there")
	require.Equal(t, leaseRevoked, rig.entryOf(served.operation).state)
}

// An issue that is under way when the delete begins is not ended: it lands as a lease that nobody wanted, the delete waits for that, and the
// lease is revoked with the login before the login is deleted. The consumer that waited for it is not served it.
func TestADeleteOfALoginWaitsForTheIssueThatIsUnderWayAndHasWhatItMadeRevoked(t *testing.T) {
	rig, cf, login, _ := loginRigServing(t)
	rig.issued.Cache().Forget(func(plugin string, _ credentialhost.CredentialID, _ credential.IssuerRef) (credentialhost.RetireCause, bool) {
		return credentialhost.CauseWithdrawn, plugin == issuedConsumer // The lease of the first issue is over: a consumer reads again.
	})
	rig.quiet()
	entered, proceed := make(chan struct{}, 1), make(chan struct{})
	release := sync.OnceFunc(func() { close(proceed) })
	t.Cleanup(release)
	issue := rig.onIssue
	rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		entered <- struct{}{}
		<-proceed
		return issue(request)
	}
	var ended sync.Once
	unbound := make(chan struct{})
	reading := make(chan error, 1)
	go func() {
		_, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
		reading <- err
	}()
	awaitEntered(t, entered)
	_, unsubscribe, err := rig.issued.Cache().Subscribe(t.Context(), who(issuedConsumer), rig.id, func(next credential.Replacement) {
		if next.Status == credential.StatusUnbound {
			ended.Do(func() { close(unbound) })
		}
	})
	require.NoError(t, err)
	defer unsubscribe()
	var read string
	rig.readsLogin(cf, func(text string) (credential.Observation, error) {
		read = text
		return revoked()
	})
	deleted := make(chan error, 1)
	go func() { deleted <- cf.stored.Delete(t.Context(), login) }()
	select {
	case <-unbound: // The delete has told the cache, with the issue still under way.
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the delete did not end the entry")
	}
	select {
	case err = <-deleted:
		require.FailNow(t, "the delete did not wait for the issue", "%v", err)
	default:
	}

	release()

	require.NoError(t, awaitReturn(t, deleted, "the delete did not return"))
	require.Error(t, awaitReturn(t, reading, "the consumer was not answered"), "the lease that landed was not served")
	asked := rig.client.asked()
	require.Len(t, asked, 2, "the issuer made a lease for the issue that was under way")
	require.Equal(t, "the-login", read, "and signed in with the login, which was there, to revoke it")
	made := rig.entryOf(asked[1].OperationID)
	require.Equal(t, leaseRevoked, made.state, "before the login was deleted")
	require.Equal(t, credentialhost.CauseDiscarded, made.cause, "as a lease that nobody wanted")
}

// A delete of a login that no lease was made with asks nothing of any issuer, and leaves the lease of a recipe that reads another login as
// it was: served.
func TestADeleteOfALoginThatNoLeaseWasMadeWithLeavesTheOtherLeasesServed(t *testing.T) {
	rig, cf, _, served := loginRigServing(t)
	another := cf.parent("another-login")

	require.NoError(t, cf.stored.Delete(t.Context(), another))

	require.Empty(t, rig.revokeCalls())
	state := rig.issued.Cache().State(issuedConsumer, rig.id)
	require.True(t, state.Served, "the lease is still served")
	require.Equal(t, credentialhost.ParkNone, state.Parked)
	require.Equal(t, leaseServing, rig.entryOf(served.operation).state)
}

// A consumer that reads again while the delete waits, which the end of its lease tells it to do, is not given a lease: it would be made with a
// login that is about to go, and nothing could revoke it afterwards. The issuer is not asked for another, whether the consumer had a lease or
// had none yet, and the recipe is answered as it is once the credential is gone.
func TestAConsumerThatReadsAgainWhileADeleteWaitsIsNotServedANewLease(t *testing.T) {
	rig, cf, login, served := loginRigServing(t)
	entered, release := rig.holdsRevocation(cf, revoked)
	deleted := make(chan error, 1)
	go func() { deleted <- cf.stored.Delete(t.Context(), login) }()
	awaitEntered(t, entered)

	_, err := rig.issued.Cache().Lease(t.Context(), who(issuedOther), rig.id) // A consumer that has no lease yet.
	require.ErrorIs(t, err, credentialhost.ErrUnavailable, "is told that it cannot be issued now")
	_, err = rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id) // The one whose lease was ended.
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "is told that the credential it reads is gone")
	_, _, err = rig.issued.Cache().Subscribe(t.Context(), who(issuedOther), rig.id, func(credential.Replacement) {})
	require.ErrorIs(t, err, credentialhost.ErrUnavailable, "and no entry is made for a consumer that subscribes")
	require.Len(t, rig.client.asked(), 1, "the issuer was not asked for another lease")

	release()
	require.NoError(t, awaitReturn(t, deleted, "the delete did not return"))

	require.Equal(t, leaseRevoked, rig.entryOf(served.operation).state)
	_, err = rig.issued.Cache().Lease(t.Context(), who(issuedOther), rig.id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "once the delete is over the recipe is open, and finds its credential gone")
	require.Len(t, rig.client.asked(), 1, "and the issuer was never asked for a lease with a login that was not there")
}

// A delete that does not happen after the leases were ended leaves the credential, and the recipe that read it asks again when a consumer
// reads: the leases that were made with the login were revoked, and the recipe is not left as one whose credential is gone.
func TestADeleteThatDidNotHappenAfterItsLeasesWereRevokedLeavesTheRecipeAskingAgain(t *testing.T) {
	rig, cf, login, served := loginRigServing(t)
	ctx, giveUp := context.WithCancel(t.Context())
	defer giveUp()
	rig.readsLogin(cf, func(string) (credential.Observation, error) {
		giveUp() // The caller goes while the issuer answers: the delete cannot take the gate of the writes.
		return revoked()
	})

	err := cf.stored.Delete(ctx, login)

	require.ErrorIs(t, err, context.Canceled)
	_, infoErr := cf.stored.Info(t.Context(), login)
	require.NoError(t, infoErr, "the credential is there")
	rig.quiet()
	require.Equal(t, leaseRevoked, rig.entryOf(served.operation).state, "and the lease that was made with it was revoked")
	require.Equal(t, credentialhost.ParkNone, rig.issued.Cache().State(issuedConsumer, rig.id).Parked, "the recipe is not left as one whose credential is gone")
	lease, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
	require.NoError(t, err, "and a consumer that reads again is served a new lease")
	rig.issued.Cache().Release(lease)
	require.Len(t, rig.client.asked(), 2)
}

// A credential that was never there, or was deleted already, is not made a credential again by a delete of it that finds nothing: the recipes
// that read it stay as they are, parked for it.
func TestADeleteOfACredentialThatIsNotThereLeavesTheRecipesThatReadItParked(t *testing.T) {
	rig, cf, login, _ := loginRigServing(t)
	require.NoError(t, cf.stored.Delete(t.Context(), login))
	require.Equal(t, credentialhost.ParkInputGone, rig.issued.Cache().State(issuedConsumer, rig.id).Parked)

	err := cf.stored.Delete(t.Context(), login)

	require.ErrorIs(t, err, ErrCredentialNotFound)
	require.Equal(t, credentialhost.ParkInputGone, rig.issued.Cache().State(issuedConsumer, rig.id).Parked, "the recipe still waits for a credential that is gone")
}

// A reset of the store does not erase the logins and the journal before the leases are revoked: the issuer is asked while they are there, and
// the reset says that nothing is left that it could not confirm.
func TestAResetOfTheStoreRevokesTheLeasesThatAreServedBeforeItErasesTheLoginsAndTheJournal(t *testing.T) {
	rig, cf, _, served := loginRigServing(t)
	var read string
	rig.readsLogin(cf, func(text string) (credential.Observation, error) {
		read = text
		return revoked()
	})

	reset, err := managerOver(rig).ResetCredentialStore(t.Context())

	require.NoError(t, err)
	require.True(t, reset.Began)
	require.Zero(t, reset.Unrevoked, "every lease was revoked")
	require.True(t, reset.UnrevokedUntil.IsZero())
	calls := rig.revokeCalls()
	require.Len(t, calls, 1, "the issuer was asked to revoke the lease that was served")
	require.Equal(t, "handle-of-"+served.operation, string(calls[0].op.RevocationHandle), "by the handle that it stated for it")
	require.Equal(t, "the-login", read, "and signed in with the login, which the reset erased after")
	listed, err := cf.stored.List(t.Context())
	require.NoError(t, err)
	require.Empty(t, listed, "nothing is stored")
	require.False(t, rig.issued.closed(rig.recipe), "and the recipes are open again")
}

// A reset says what it could not revoke, which the erase of the journal takes with it: the leases that the issuers did not confirm, and the last
// instant that one can be valid.
func TestAResetOfTheStoreSaysHowManyLeasesItCouldNotRevokeAndUntilWhenTheLastCanBeValid(t *testing.T) {
	rig, _, _, served := loginRigServing(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))

	reset, err := managerOver(rig).ResetCredentialStore(t.Context())

	require.NoError(t, err, "the reset is not held for an issuer that cannot be reached")
	require.True(t, reset.Began)
	require.Equal(t, 1, reset.Unrevoked)
	require.True(t, reset.UnrevokedUntil.Equal(served.expiry.Add(revokeMargin)), "the lease can be valid until its expiry and the margin that the engine goes on for")
	require.Len(t, rig.revokeCalls(), 1, "the issuer was asked once, while the store was there")
}

// The wait of a reset is its budget on the engine's clock at the most, and what is under way when it ends is lost with the store, and counted.
func TestAResetOfTheStoreIsHeldForItsBudgetAtTheMostWhenTheIssuerDoesNotAnswer(t *testing.T) {
	rig, cf, _, served := loginRigServing(t)
	entered, release := rig.holdsRevocation(cf, func() (credential.Observation, error) {
		return credential.Observation{}, status.Error(codes.Unavailable, "")
	})
	manager := managerOver(rig)
	reset := make(chan CredentialStoreReset, 1)
	failed := make(chan error, 1)
	go func() {
		result, err := manager.ResetCredentialStore(t.Context())
		reset <- result
		failed <- err
	}()
	awaitEntered(t, entered)
	select {
	case <-reset:
		require.FailNow(t, "the reset did not wait for the revocation")
	default:
	}

	rig.clock.Advance(revokeResetBudget)

	var result CredentialStoreReset
	select {
	case result = <-reset:
	case <-time.After(5 * time.Second): // No verdict depends on it; the budget is fifteen seconds of the wall clock for a reset that counts it there.
		require.FailNow(t, "the reset was not ended by its budget on the engine's clock")
	}
	require.NoError(t, awaitReturn(t, failed, "the reset did not return"))
	require.True(t, result.Began)
	require.Equal(t, 1, result.Unrevoked, "the lease whose revocation was under way is not one that was confirmed")
	require.True(t, result.UnrevokedUntil.Equal(served.expiry.Add(revokeMargin)))
	release()
	rig.quiet()
}

// A lease that a consumer holds a copy of when the reset's budget ends is not retired yet, and the erase takes with it the journal that recorded
// it: it is counted, with the last instant that it can be valid, as a lease that the engine owes is.
func TestAResetOfTheStoreCountsTheLeaseThatACopyHoldsBackWhenItsBudgetEnds(t *testing.T) {
	rig, _, _, served := loginRigServing(t)
	held, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id) // A second copy of the lease that is served.
	require.NoError(t, err)
	defer rig.issued.Cache().Release(held)
	var ended sync.Once
	unbound := make(chan struct{})
	_, unsubscribe, err := rig.issued.Cache().Subscribe(t.Context(), who(issuedConsumer), rig.id, func(next credential.Replacement) {
		if next.Status == credential.StatusUnbound {
			ended.Do(func() { close(unbound) })
		}
	})
	require.NoError(t, err)
	defer unsubscribe()
	manager := managerOver(rig)
	reset := make(chan CredentialStoreReset, 1)
	failed := make(chan error, 1)
	go func() {
		result, resetErr := manager.ResetCredentialStore(t.Context())
		reset <- result
		failed <- resetErr
	}()
	select {
	case <-unbound: // The reset has ended the lease, and waits for the copy.
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the reset did not end the lease")
	}

	rig.clock.Advance(revokeResetBudget)

	var result CredentialStoreReset
	select {
	case result = <-reset:
	case <-time.After(5 * time.Second): // No verdict depends on it; the budget is fifteen seconds of the wall clock for a reset that counts it there.
		require.FailNow(t, "the reset was not ended by its budget on the engine's clock")
	}
	require.NoError(t, awaitReturn(t, failed, "the reset did not return"))
	require.True(t, result.Began)
	require.Equal(t, 1, result.Unrevoked, "the lease that the copy holds back, which no issuer was asked to revoke")
	require.True(t, result.UnrevokedUntil.Equal(served.expiry.Add(revokeMargin)))
	require.Empty(t, rig.revokeCalls())
}

// A lease that a consumer holds a copy of is retired when the copy is given back, and the reset waits for that, within its budget, and then for
// the revocation: the store is not erased while the lease is owed to nobody.
func TestAResetOfTheStoreWaitsForTheLeaseThatACopyHoldsBackAndHasItRevoked(t *testing.T) {
	rig, cf, _, _ := loginRigServing(t)
	held, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id) // A second copy of the lease that is served.
	require.NoError(t, err)
	var ended sync.Once
	unbound := make(chan struct{})
	_, unsubscribe, err := rig.issued.Cache().Subscribe(t.Context(), who(issuedConsumer), rig.id, func(next credential.Replacement) {
		if next.Status == credential.StatusUnbound {
			ended.Do(func() { close(unbound) })
		}
	})
	require.NoError(t, err)
	defer unsubscribe()
	var read string
	rig.readsLogin(cf, func(text string) (credential.Observation, error) {
		read = text
		return revoked()
	})
	manager := managerOver(rig)
	reset := make(chan CredentialStoreReset, 1)
	failed := make(chan error, 1)
	go func() {
		result, resetErr := manager.ResetCredentialStore(t.Context())
		reset <- result
		failed <- resetErr
	}()
	select {
	case <-unbound: // The reset has ended the lease, and waits for the copy.
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the reset did not end the lease")
	}
	require.Empty(t, rig.revokeCalls(), "a copy is out: the lease is retired, and revoked, when it is given back")
	select {
	case <-reset:
		require.FailNow(t, "the reset did not wait for the copy")
	default:
	}

	rig.issued.Cache().Release(held)

	var result CredentialStoreReset
	select {
	case result = <-reset:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the reset did not return")
	}
	require.NoError(t, awaitReturn(t, failed, "the reset did not return"))
	require.True(t, result.Began)
	require.Zero(t, result.Unrevoked, "the lease was revoked before the store was erased")
	require.Len(t, rig.revokeCalls(), 1)
	require.Equal(t, "the-login", read, "with the login, which was there")
}

// A lease that the issuer revoked, and whose verdict the journal could not take, is revoked: the reset does not count it among the leases that it
// could not revoke.
func TestAResetOfTheStoreDoesNotCountALeaseThatWasRevokedAndWhoseRecordCouldNotBeWritten(t *testing.T) {
	rig, cf, _, _ := loginRigServing(t)
	rig.readsLogin(cf, func(string) (credential.Observation, error) {
		rig.store.down.Store(true) // The journal cannot be written when the issuer has answered: the verdict is kept in memory.
		return revoked()
	})

	reset, err := managerOver(rig).ResetCredentialStore(t.Context())

	require.NoError(t, err)
	require.True(t, reset.Began)
	require.Len(t, rig.revokeCalls(), 1, "the issuer was asked, and said that it was revoked")
	require.Zero(t, reset.Unrevoked, "which is not a lease that could not be revoked")
}

// The service tells what the reset could not revoke in its answer, and the status that is read afterwards says nothing of it.
func TestTheServiceTellsWhatAResetCouldNotRevokeInItsAnswerAndInNoStatusAfterIt(t *testing.T) {
	rig, _, _, served := loginRigServing(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	service := NewCredentialService(managerOver(rig), &testRecordingEmitter{}, nil, nil)

	answered, err := service.ResetCredentialStore(t.Context(), CredentialStoreEraseEverything)

	require.NoError(t, err)
	require.True(t, answered.Usable)
	require.Equal(t, 1, answered.Unrevoked)
	require.NotNil(t, answered.UnrevokedUntil)
	require.True(t, answered.UnrevokedUntil.Equal(served.expiry.Add(revokeMargin)))
	afterwards := service.GetCredentialStoreStatus(t.Context())
	require.Zero(t, afterwards.Unrevoked)
	require.Nil(t, afterwards.UnrevokedUntil)
}

// A reset that does not begin leaves the recipes as it found them, and says nothing was lost: its leases were ended, and a consumer that reads
// again is served a new one.
func TestAResetThatDoesNotBeginOpensTheRecipesAgainAndSaysNothingWasLost(t *testing.T) {
	rig, cf, _, served := loginRigServing(t)
	ctx, giveUp := context.WithCancel(t.Context())
	defer giveUp()
	rig.readsLogin(cf, func(string) (credential.Observation, error) {
		giveUp() // The caller goes while the issuer answers: the reset cannot take its turn.
		return revoked()
	})

	reset, err := managerOver(rig).ResetCredentialStore(ctx)

	require.ErrorIs(t, err, context.Canceled)
	require.False(t, reset.Began)
	require.Zero(t, reset.Unrevoked)
	rig.quiet()
	require.Equal(t, leaseRevoked, rig.entryOf(served.operation).state, "the lease that was served was revoked")
	require.False(t, rig.issued.closed(rig.recipe), "and the recipes are open")
	lease, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
	require.NoError(t, err, "a consumer that reads again is served a new lease, since the store is as it was")
	rig.issued.Cache().Release(lease)
	require.Len(t, rig.client.asked(), 2)
}

// No recipe is issued while the store is reset, whatever plugin asks: the issuer is not asked for a lease that the erase would take the record
// of, and a consumer is told that it cannot be issued now.
func TestNoRecipeIsIssuedWhileTheStoreIsReset(t *testing.T) {
	rig, cf, _, _ := loginRigServing(t)
	entered, release := rig.holdsRevocation(cf, revoked)
	manager := managerOver(rig)
	returned := make(chan error, 1)
	go func() {
		_, err := manager.ResetCredentialStore(t.Context())
		returned <- err
	}()
	awaitEntered(t, entered)

	_, err := rig.issued.Cache().Lease(t.Context(), who(issuedOther), rig.id)

	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	require.Len(t, rig.client.asked(), 1, "the issuer was not asked for another lease")
	release()
	require.NoError(t, awaitReturn(t, returned, "the reset did not return"))
}

package plugin

import (
	"context"
	"sync"
	"sync/atomic"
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
	select {
	case err := <-returned:
		return err
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, what)
		return nil
	}
}

// managerOver is a manager that holds the stored credentials and the recipes of the rig, which is all that a reset of the store takes of it.
func managerOver(rig *revokeRig) *pluginManager {
	pm := joined(&pluginManager{})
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
	start := rig.clock.Now()
	deleted := make(chan error, 1)
	go func() { deleted <- cf.stored.Delete(t.Context(), login) }()
	awaitEntered(t, entered)
	select {
	case err := <-deleted:
		require.FailNow(t, "the delete did not wait for the revocation", "%v", err)
	default:
	}
	// What ends the wait is a call that the engine put off by its own clock, and moving that clock runs it: a budget that was counted by the wall
	// clock is on no clock that the test moves, which is what this tells, whatever the wall clock does meanwhile.
	awaitDue(t, rig.clock, start.Add(revokeDeleteBudget), 1, "the delete did not put its budget off on the engine's clock")
	rig.clock.Advance(revokeDeleteBudget)

	require.NoError(t, awaitReturn(t, deleted, "the delete was not ended by its budget on the engine's clock"))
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
	start := rig.clock.Now()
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

	awaitDue(t, rig.clock, start.Add(revokeResetBudget), 1, "the reset did not put its budget off on the engine's clock")
	rig.clock.Advance(revokeResetBudget)

	var result CredentialStoreReset
	select {
	case result = <-reset:
	case <-time.After(30 * time.Second): // No verdict depends on it.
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
	start := rig.clock.Now()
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

	awaitDue(t, rig.clock, start.Add(revokeResetBudget), 1, "the reset did not put its budget off on the engine's clock")
	rig.clock.Advance(revokeResetBudget)

	var result CredentialStoreReset
	select {
	case result = <-reset:
	case <-time.After(30 * time.Second): // No verdict depends on it.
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

// A lease that a host that was restarted finds in the journal is not known by the logins that it signs in with until its first attempt reads
// them, and a delete of a login asks for it while the login is there, as it may sign in with it: its next attempt was put off, which a delete
// does not wait for, and the wake is what has the issuer asked now.
func TestADeleteOfALoginAsksForALeaseThatTheJournalHoldsAndWhoseLoginsAreNotKnownYet(t *testing.T) {
	rig, cf, login := newLoginRig(t)
	call, issued := rig.lease(1)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()
	owed := rig.entry(call)
	require.Equal(t, leaseOwed, owed.state)
	require.True(t, owed.next.After(rig.clock.Now()), "precondition: the issuer cannot be reached, and the next attempt is put off")
	// The host that made the lease is gone: the one that starts loads the journal, and does not know the logins of the lease before it asks.
	rig.issued.revoker.close()
	second := newRevoker(rig.issued.journal, rig.processOf, rig.backend.source, rig.records.logger, rig.clock)
	second.unit = func() float64 { return 0.5 }
	t.Cleanup(second.close)
	require.NoError(t, second.load(t.Context()))
	rig.issued.revoker = second
	var read string
	rig.readsLogin(cf, func(text string) (credential.Observation, error) {
		read = text
		return revoked()
	})

	require.NoError(t, cf.stored.Delete(t.Context(), login))

	require.Equal(t, "the-login", read, "the issuer was asked while the login was there")
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// A recipe that is closed because a login that it reads is being deleted is not issued and not renewed, whatever the cache did before: an issue
// or a renewal that passed the recipe book before the login was closed reaches the backend, which refuses it, so that no lease is made, and
// none is extended, that the delete would have to revoke at once.
func TestAnIssueOrARenewalThatReachesTheIssuerAfterItsLoginWasClosedIsRefusedAndTheIssuerIsNotAsked(t *testing.T) {
	rig, _, login := newLoginRig(t)
	call, issued := rig.lease(1)
	var asked, renewed atomic.Int32
	rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		asked.Add(1)
		return credential.Issued(credential.Material{"token": []byte("token-" + request.OperationID)}, credential.Until(time.Now().Add(time.Hour))), nil
	}
	rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
		renewed.Add(1)
		return credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(time.Now().Add(time.Hour))), nil
	}
	open := rig.issued.closeInput(login)

	_, err := rig.backend.Issue(t.Context(), rig.issueCall(2))
	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	_, err = rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
	require.ErrorIs(t, err, credentialhost.ErrUnavailable)

	require.Zero(t, asked.Load(), "the issuer was not asked to issue")
	require.Zero(t, renewed.Load(), "and not to renew")
	open()
	_, err = rig.backend.Issue(t.Context(), rig.issueCall(3))
	require.NoError(t, err, "a recipe that is open again is issued")
	require.Equal(t, int32(1), asked.Load())
}

// A renewal that the issuer is making when the login is deleted may answer with a handle that is not the one that the lease was retired with: the
// issuer rotated it, so that the attempt that asks with the old one is told that it does not know it, which settles nothing. The delete is not
// ended while the lease is owed and the login is there to sign in with: the attempt goes round again at once with the handle that the renewal gave,
// and the lease that the renewal made is revoked by it, before the login is gone.
func TestADeleteOfALoginWhileARenewalIsInFlightHasTheLeaseRevokedByTheHandleThatTheRenewalGave(t *testing.T) {
	rig, cf, login := newLoginRig(t)
	call, issued := rig.lease(1)
	started, answer := make(chan struct{}), make(chan struct{})
	rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
		close(started)
		<-answer
		lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(2*time.Hour)))
		lease.RevocationHandle = []byte("handle-after-the-renewal")
		return lease, nil
	}
	renewed := make(chan error, 1)
	go func() {
		_, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
		renewed <- err
	}()
	<-started
	asking, unknown := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	logins := map[string]string{} // What each handle that the issuer was asked with read of the login.
	rig.readsLoginFor(cf, func(asked revokeCall, text string) (credential.Observation, error) {
		mu.Lock()
		logins[string(asked.op.RevocationHandle)] = text
		mu.Unlock()
		if string(asked.op.RevocationHandle) == "handle-after-the-renewal" {
			return revoked()
		}
		close(asking)
		<-unknown
		return credential.Observation{}, status.Error(codes.NotFound, "") // The issuer rotated the handle: it does not know this one.
	})
	rig.retire(call, issued, credentialhost.CauseLoginDeleted) // What the delete's retirement of the lease does.
	<-asking
	start := rig.clock.Now()
	deleted := make(chan error, 1)
	go func() { deleted <- cf.stored.Delete(t.Context(), login) }()
	awaitDue(t, rig.clock, start.Add(revokeDeleteBudget), 1, "the delete is waiting for the lease")

	close(answer) // The renewal answers, with the handle that finds the lease now.
	require.NoError(t, awaitReturn(t, renewed, "the renewal did not return"))
	close(unknown) // And the issuer says that it does not know the handle that the lease was retired with.

	require.NoError(t, awaitReturn(t, deleted, "the delete did not return"))
	_, err := cf.stored.Info(t.Context(), login)
	require.ErrorIs(t, err, ErrCredentialNotFound, "the login was deleted")
	require.Equal(t, leaseRevoked, rig.entry(call).state, "after the lease was revoked, and not before: nothing is left owed to a login that is gone")
	asked := rig.revokeCalls()
	require.Len(t, asked, 2)
	require.Equal(t, []byte("handle-after-the-renewal"), asked[1].op.RevocationHandle)
	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, "the-login", logins["handle-after-the-renewal"], "and the issuer signed in with the login that was there")
}

// What the engine tells of what the erase of the store would take with it: the revocations that it owes, and apart from them the leases that it
// gave up on, and none of a lease that is past its last instant, that was dropped with its issuer, or that is settled: the revocation was
// answered and its record is owed, or the lease ended of itself.
func TestTheEngineTalliesWhatItOwesAndWhatItGaveUpOnAndNothingOfALeasePastItsLastInstantOrSettled(t *testing.T) {
	rig := newRevokeRig(t)
	r := newRevoker(rig.issued.journal, rig.processOf, rig.backend.source, rig.records.logger, rig.clock)
	t.Cleanup(r.close)
	now := rig.clock.Now()
	hour := now.Add(time.Hour)
	held := func(notAfter time.Time, verdict *revokeVerdict, done *revokeVerdict) *revokeItem {
		return &revokeItem{notAfter: notAfter, pending: verdict, done: done}
	}
	verdict := func(v revokeVerdict) *revokeVerdict { return &v }
	r.mu.Lock()
	r.items["owed"] = held(hour, nil, nil)
	r.items["owed and unbounded"] = held(time.Time{}, nil, nil)
	r.items["owed and asked"] = held(hour, verdict(retry(reasonUnreachable).asked()), nil)
	r.items["past its last instant"] = held(now.Add(-time.Second), nil, nil)
	r.items["at its last instant"] = held(now, nil, nil)
	r.items["dropped"] = &revokeItem{notAfter: hour, gone: true}
	r.items["revoked, and the record is owed"] = held(hour, verdict(ended(leaseRevoked, reasonNone)), nil)
	r.items["ended of itself"] = held(hour, nil, verdict(ended(leaseNotNeeded, reasonNone)))
	r.items["given up on, and the record is owed"] = held(hour.Add(30*time.Minute), verdict(ended(leaseFailed, reasonRefused)), nil)
	r.items["unrevocable"] = held(hour, nil, verdict(ended(leaseUnknown, reasonIssuerCannot)))
	r.items["given up on, and past its last instant"] = held(now.Add(-time.Minute), verdict(ended(leaseFailed, reasonRefused)), nil)
	r.mu.Unlock()

	owed, gaveUp := r.unconfirmed()

	require.Equal(t, 3, owed.count)
	require.True(t, owed.until.Equal(hour))
	require.Equal(t, 2, gaveUp.count)
	require.True(t, gaveUp.until.Equal(hour.Add(30*time.Minute)))
}

// The leases that the host's records hold in the journal as ones that could not be revoked and will not be are counted, and only those that
// can still be valid: not one that was revoked, and not one past its last instant. A store that could not be listed gave no records.
func TestTheLeasesThatCouldNeverBeRevokedAreTalliedFromTheRecordsOfTheJournalAndTheyCanStillBeValid(t *testing.T) {
	rig := newRevokeRig(t)
	var made atomic.Int32
	rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("t-" + request.OperationID)}, credential.Until(rig.clock.Now().Add(time.Hour)))
		lease.Unrevocable = made.Add(1) == 1 // The first lease is one that its issuer cannot revoke.
		if !lease.Unrevocable {
			lease.RevocationHandle = []byte("handle-of-" + request.OperationID)
		}
		return lease, nil
	}
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	other, otherIssued := rig.lease(2)
	rig.retire(other, otherIssued, credentialhost.CauseWithdrawn)
	rig.quiet()
	require.Equal(t, leaseUnknown, rig.entry(call).state)
	require.Equal(t, leaseRevoked, rig.entry(other).state)
	view, err := rig.issued.journal.records.HostView(t.Context())
	require.NoError(t, err)
	records, err := view.ListWithDamaged(t.Context())
	require.NoError(t, err)

	tally := rig.issued.givenUpIn(records)

	require.Equal(t, 1, tally.count, "the lease that the issuer cannot revoke, and not the one that was revoked")
	require.True(t, tally.until.Equal(rig.entry(call).notAfter))
	require.Zero(t, rig.issued.givenUpIn(nil).count, "a store that could not be listed gave none")
	rig.clock.Advance(2 * time.Hour)
	require.Zero(t, rig.issued.givenUpIn(records).count, "and a lease past its last instant is not one that can be valid")
}

// rigServingAnUnrevocableLease is a host whose issuer makes leases of an hour that it cannot revoke, and whose consumer was served one and gave
// its copy back. It says the last instant that the lease can be valid, which is what its entry in the journal holds.
func rigServingAnUnrevocableLease(t *testing.T) (*revokeRig, time.Time) {
	t.Helper()
	rig, _, _ := newLoginRig(t)
	rig.clock = newFakeRevokeClockAt(time.Now())
	rig.attach()
	rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("t-" + request.OperationID)}, credential.Until(time.Now().Add(time.Hour)))
		lease.Unrevocable = true
		return lease, nil
	}
	lease, err := rig.issued.Cache().Lease(t.Context(), who(issuedConsumer), rig.id)
	require.NoError(t, err)
	rig.issued.Cache().Release(lease)
	asked := rig.client.asked()
	require.Len(t, asked, 1)
	return rig, rig.entryOf(asked[0].OperationID).notAfter
}

// A reset says the leases that could never be revoked apart from the ones that it lost: a reset that lost no revocation is not read as one that
// left nothing that can be valid at a service.
func TestAResetOfTheStoreSaysTheLeasesThatCouldNeverBeRevokedAndThatItDidNotLoseThem(t *testing.T) {
	rig, notAfter := rigServingAnUnrevocableLease(t)

	reset, err := managerOver(rig).ResetCredentialStore(t.Context())

	require.NoError(t, err)
	require.True(t, reset.Began)
	require.Zero(t, reset.Unrevoked, "no revocation was lost: the issuer cannot revoke the lease")
	require.Equal(t, 1, reset.Unrevocable)
	require.True(t, reset.UnrevocableUntil.Equal(notAfter), "and the lease can be valid until it expires")
	require.Empty(t, rig.revokeCalls())
}

// The service tells them in the answer of the reset as well, and in no status after it.
func TestTheServiceTellsTheLeasesThatCouldNeverBeRevokedInTheAnswerOfAResetAlone(t *testing.T) {
	rig, notAfter := rigServingAnUnrevocableLease(t)
	service := NewCredentialService(managerOver(rig), &testRecordingEmitter{}, nil, nil)

	answered, err := service.ResetCredentialStore(t.Context(), CredentialStoreEraseEverything)

	require.NoError(t, err)
	require.Zero(t, answered.Unrevoked)
	require.Nil(t, answered.UnrevokedUntil)
	require.Equal(t, 1, answered.Unrevocable)
	require.NotNil(t, answered.UnrevocableUntil)
	require.True(t, answered.UnrevocableUntil.Equal(notAfter))
	afterwards := service.GetCredentialStoreStatus(t.Context())
	require.Zero(t, afterwards.Unrevocable)
	require.Nil(t, afterwards.UnrevocableUntil)
}

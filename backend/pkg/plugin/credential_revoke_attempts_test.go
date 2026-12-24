package plugin

import (
	"context"
	"fmt"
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

// A replaced lease is left alone for a grace, and the bind of its issuer's plugin does not end it: a plugin that binds again five seconds after
// the lease was replaced is not asked for it for another twenty-five.
func TestTheBindOfAnIssuerDoesNotEndTheGraceOfAReplacedLease(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseReplaced)
	rig.quiet()
	rig.clock.Advance(5 * time.Second)

	rig.issued.WakeIssuer(issuerOne)
	rig.quiet()
	require.Empty(t, rig.revokeCalls(), "the bind does not end the grace")

	rig.clock.Advance(revokeReplaceGrace)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1)
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// A bind that comes while an attempt for the lease is under way, and that finds the plugin not bound as the attempt looks, is not lost: the
// attempt that ends by waiting for a bind goes again, and the lease is revoked.
func TestABindThatComesWhileAnAttemptIsUnderWayIsNotLost(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	r := rig.issued.revoker
	bound := r.processOf
	var looks atomic.Int32
	reached, release := make(chan struct{}), make(chan struct{})
	// The attempt waits for the release: a test that fails before it lets it go does so in its cleanup, so that the fixture's does not wait.
	letGo := sync.OnceFunc(func() { close(release) })
	t.Cleanup(letGo)
	r.processOf = func(plugin string) (credentialProcess, bool) {
		if looks.Add(1) == 1 {
			close(reached)
			<-release
			return credentialProcess{}, false // The plugin is not bound as the attempt looks.
		}
		return bound(plugin)
	}
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	select {
	case <-reached:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the attempt did not look for the plugin")
	}

	rig.issued.WakeIssuer(issuerOne) // The plugin binds while the attempt is under way.
	letGo()
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 1, "the attempt went again")
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// A lease whose issuer does not run is waited for until its last instant, and no longer: it is then settled as one that ended before it could
// be revoked, with no call, which frees its place in the journal.
func TestAParkedLeaseIsGivenUpAtTheLastInstantItCanBeAlive(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	rig.unbind(issuerOne)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()
	require.Equal(t, leaseOwed, rig.entry(call).state)
	last := rig.entry(call).notAfter

	rig.clock.Advance(last.Sub(rig.clock.Now()) + time.Second)
	rig.quiet()

	entry := rig.entry(call)
	require.Equal(t, leaseFailed, entry.state)
	require.Equal(t, reasonExpiredFirst, entry.reason)
	require.Empty(t, rig.revokeCalls(), "nothing is asked of an issuer that does not run")
	rig.issued.revoker.mu.Lock()
	defer rig.issued.revoker.mu.Unlock()
	require.Empty(t, rig.issued.revoker.items)
}

// advancingLogin is a lease source whose login takes two hours to be read, on the engine's clock.
type advancingLogin struct {
	credentialhost.LeaseSource
	clock *fakeRevokeClock
}

func (s advancingLogin) Lease(ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID) (credential.Lease, error) {
	s.clock.Advance(2 * time.Hour)
	return s.LeaseSource.Lease(ctx, who, id)
}

// An attempt that passed the check of the last instant and then read the login until the lease could no longer be alive does not ask the
// issuer: it settles the lease as one that ended before it could be revoked.
func TestAnAttemptThatReadsTheLoginUntilTheLeaseCouldHaveEndedDoesNotAskTheIssuer(t *testing.T) {
	rig, cf, _ := newLoginRig(t)
	call, issued := rig.lease(1)
	cf.source = func() credentialhost.LeaseSource { return advancingLogin{LeaseSource: cf.spy, clock: rig.clock} }

	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	require.Empty(t, rig.revokeCalls(), "the lease could not be alive when the login was read")
	entry := rig.entry(call)
	require.Equal(t, leaseFailed, entry.state)
	require.Equal(t, reasonExpiredFirst, entry.reason)
}

// A renewal that may have been made and whose answer was lost may have made the lease live longer: the expiry that the cache holds is then
// not the end of the lease, and the issuer is asked to revoke it once the cache stops using it, though that expiry has passed.
func TestALeaseWhoseRenewalMayHaveWorkedIsRevokedAfterTheExpiryTheCacheHolds(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
		return nil, status.Error(codes.DeadlineExceeded, "")
	}
	_, err := rig.backend.Renew(t.Context(), credentialhost.RenewCall{
		Recipe: call.Recipe, Operation: "renew-1", IssueOperation: call.Operation, MaxTTL: time.Hour, Handle: call.Handle, Revision: 1, State: issued.State,
	})
	require.ErrorIs(t, err, credentialhost.ErrUnavailable)

	rig.clock.Advance(time.Hour) // The lease reaches the expiry that the cache holds, which the renewal may have moved.
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 1, "the issuer was asked: the lease may be alive")
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// A lease that was issued with no handle is recorded as one that the issuer cannot end. A renewal that stated a handle later makes it a lease
// that can be revoked, and the journal takes it back unless it cannot (it is full, or the store cannot be written): the lease is then revoked
// from what the cache retires it with, and one failed attempt does not end the duty: it is asked again.
func TestARenewedLeaseThatTheJournalCannotTakeBackIsRevokedFromWhatTheCacheHolds(t *testing.T) {
	rig := newRevokeRig(t)
	rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return credential.Issued(credential.Material{"token": []byte("t")}, credential.Until(rig.clock.Now().Add(time.Hour))), nil
	}
	call, issued := rig.lease(1)
	require.Equal(t, reasonNoState, rig.entry(call).reason)
	issued.RevocationHandle = []byte("handle-that-a-renewal-stated")
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1)

	rig.answering(func(revokeCall) (credential.Observation, error) { return revoked() })
	rig.clock.Advance(revokeBackoffTwo)
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 2, "the revocation that failed is asked again")
	rig.issued.revoker.mu.Lock()
	defer rig.issued.revoker.mu.Unlock()
	require.Empty(t, rig.issued.revoker.items, "and then nothing is owed")
}

// An issue that ended in a way that may have made a lease is recorded once in ten minutes, but a record that could not be written does not
// count: the one that ends the same way after the store is back is written.
func TestTheHistoryOfAnIssueThatMayHaveMadeALeaseIsNotHeldBackByAWriteThatFailed(t *testing.T) {
	rig := newRevokeRig(t)
	rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return nil, status.Error(codes.DeadlineExceeded, "")
	}
	rig.store.down.Store(true)
	_, err := rig.backend.Issue(t.Context(), rig.issueCall(1))
	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	rig.store.down.Store(false)
	rig.clock.Advance(time.Minute)

	_, err = rig.backend.Issue(t.Context(), rig.issueCall(2))
	require.ErrorIs(t, err, credentialhost.ErrUnavailable)

	entries, err := rig.issued.journal.list(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 1, "the issue that ended after the store came back is recorded")
	require.Equal(t, reasonAttemptUnknown, entries[0].reason)
}

// The entry of the cache pins the class of revocation that its recipe had when it was made, and an issuer that is bound again with another
// declaration makes its next lease by the new one: a lease that was written down as served is the engine's whatever the entry pinned.
func TestALeaseThatWasWrittenDownAsServedIsRetiredToTheEngineWhateverClassTheEntryPinned(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	pinned := call
	pinned.Recipe.Revocation = credential.TTLBound

	rig.retire(pinned, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 1)
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// An issue is refused before the issuer is asked when the engine cannot hold one more lease, because a lease that is made then could not be
// revoked if it could not be written down.
func TestAnIssueIsRefusedBeforeTheIssuerIsAskedWhenTheEngineCannotHoldTheLease(t *testing.T) {
	rig := newRevokeRig(t)
	r := rig.issued.revoker
	r.mu.Lock()
	for i := range revokeItemCap {
		r.addLocked(&revokeItem{operation: fmt.Sprintf("held-%d", i), issuerPlugin: issuerTwo, parked: true, notAfter: rig.clock.Now().Add(24 * time.Hour)})
	}
	r.mu.Unlock()

	_, err := rig.backend.Issue(t.Context(), rig.issueCall(1))

	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	require.Empty(t, rig.client.asked(), "the issuer was not asked to make a lease that nothing could revoke")
}

// A login that is replaced wakes the leases that waited for a person to sign in and that read it, or whose logins are not known: not one that
// is known to read none.
func TestALeaseThatIsKnownToReadNoLoginIsNotWokenByTheReplacementOfOne(t *testing.T) {
	rig := newRevokeRig(t)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), 1)
	r := rig.issued.revoker
	r.mu.Lock()
	for _, it := range r.items {
		it.reason, it.parked = reasonSignIn, true // It waits for a person to sign in.
	}
	r.mu.Unlock()

	r.wakeLogin("a-login-that-the-lease-does-not-read")
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 1, "a lease that reads no login is not asked again for the replacement of one")
}

// renewalOf is the renewal that the cache asks for the lease that the call made.
func (rig *revokeRig) renewalOf(call credentialhost.IssueCall, issued credentialhost.Issued) credentialhost.RenewCall {
	return credentialhost.RenewCall{
		Recipe: call.Recipe, Consumer: call.Consumer, Credential: call.Credential, Operation: "renew-" + call.Operation, IssueOperation: call.Operation,
		MaxTTL: time.Hour, Handle: call.Handle, Revision: 1, State: issued.State,
	}
}

// renewedHalfWay is a lease that the issuer renews half way through its hour, with an answer that lives an hour from then.
func (rig *revokeRig) renewedHalfWay(t *testing.T) (credentialhost.IssueCall, credentialhost.Issued, credentialhost.Issued) {
	t.Helper()
	call, issued := rig.lease(1)
	rig.clock.Advance(30 * time.Minute)
	rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(time.Hour)))
		lease.RevocationHandle = issued.RevocationHandle
		lease.IssuerPrivateState = issued.State
		return lease, nil
	}
	renewed, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
	require.NoError(t, err)
	extended, _ := renewed.Expiry.ExpiresAt()
	held, _ := issued.Expiry.ExpiresAt()
	require.True(t, extended.After(held), "the issuer made the lease live longer than the expiry that the cache holds says")
	return call, issued, renewed
}

// A lease whose renewal may have made it live longer, and whose answer was lost, is not one that ends within the grace of a replacement when the
// expiry that the cache holds is: the cache replaces it with an expiry that is not the end of it, so that it is left alone for the grace, as any
// lease that is replaced, and asked when the grace is over.
func TestAReplacedLeaseWhoseRenewalMayHaveWorkedIsAskedWhenTheGraceIsOverThoughItsExpiryFallsWithinIt(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
		return nil, status.Error(codes.DeadlineExceeded, "") // The renewal may have been made, and its answer is lost.
	}
	_, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	rig.clock.Advance(time.Hour - 10*time.Second) // The expiry that the cache holds is ten seconds away.

	rig.retire(call, issued, credentialhost.CauseReplaced)
	rig.quiet()
	require.Empty(t, rig.revokeCalls(), "it is left alone for the grace")

	rig.clock.Advance(revokeReplaceGrace)
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 1, "the issuer is asked when the grace is over: the lease may be alive")
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// A renewal that answered well is not one that the cache took: the lease that it extended ends while it is under way, and the cache retires the
// lease with the expiry that it held and drops the answer. The lease that the issuer extended may be alive, so the issuer is asked to revoke it
// though the expiry that the cache holds has passed, and nothing is kept of the renewals of a lease that was retired.
func TestARenewalThatAnsweredAndThatTheCacheDidNotTakeLeavesTheLeaseToBeRevoked(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued, renewed := rig.renewedHalfWay(t)
	extended, _ := renewed.Expiry.ExpiresAt()

	rig.clock.Advance(30 * time.Minute) // The expiry that the cache holds: it ends the lease before it has taken the answer.
	rig.retire(call, issued, credentialhost.CauseExpired)
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 1, "the lease that the renewal extended may be alive: the issuer is asked")
	require.Equal(t, leaseRevoked, rig.entry(call).state)
	r := rig.issued.revoker
	r.noteRenewed(call.Operation, extended, issued.RevocationHandle) // The note of a renewal that comes after the lease was retired keeps nothing.
	r.mu.Lock()
	kept := len(r.renewals)
	r.mu.Unlock()
	require.Zero(t, kept)
}

// A renewal that the cache took leaves nothing to revoke when the lease that it extended ends of itself: the cache retires the lease with the
// expiry that the answer gave.
func TestARenewalThatTheCacheTookLeavesNothingToRevokeWhenTheLeaseEndsOfItself(t *testing.T) {
	rig := newRevokeRig(t)
	call, _, renewed := rig.renewedHalfWay(t)

	rig.clock.Advance(time.Hour) // The expiry that the answer gave.
	rig.retire(call, renewed, credentialhost.CauseExpired)
	rig.quiet()

	require.Empty(t, rig.revokeCalls(), "the lease ended of itself at the expiry that the cache holds")
	require.Equal(t, leaseNotNeeded, rig.entry(call).state)
}

// A lease that was issued with no handle is recorded as one that the issuer cannot end. A renewal that states a handle makes it a lease that can
// be revoked, and the journal says so before the cache retires it: a host that is restarted in between owes it, and revokes it by the handle
// that the renewal stated.
func TestARenewalThatStatesAHandleForALeaseThatCameWithNoneMakesItOneThatARestartRevokes(t *testing.T) {
	rig := newRevokeRig(t)
	rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return credential.Issued(credential.Material{"token": []byte("t")}, credential.Until(rig.clock.Now().Add(time.Hour))), nil
	}
	call, issued := rig.lease(1)
	require.Equal(t, reasonNoState, rig.entry(call).reason)
	rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(time.Hour)))
		lease.RevocationHandle = []byte("handle-that-a-renewal-stated")
		return lease, nil
	}

	_, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
	require.NoError(t, err)

	entry := rig.entry(call)
	require.Equal(t, leaseServing, entry.state, "the lease can be revoked now, and the journal says that it is served")
	require.Equal(t, []byte("handle-that-a-renewal-stated"), entry.secret.revocation)
	// The host is restarted before the cache retires the lease: the one that starts owes what the journal holds as served.
	second := newRevoker(rig.issued.journal, rig.processOf, rig.backend.source, rig.records.logger, rig.clock)
	second.unit = func() float64 { return 0.5 }
	t.Cleanup(second.close)
	require.NoError(t, second.load(t.Context()))
	awaitQuiet(t, second, rig.clock)

	calls := rig.revokeCalls()
	require.Len(t, calls, 1)
	require.Equal(t, []byte("handle-that-a-renewal-stated"), calls[0].op.RevocationHandle)
	require.Empty(t, calls[0].op.IssuerPrivateState)
	require.Equal(t, call.Handle, calls[0].op.LeaseHandle)
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// issueBehindAHeldGate starts an issue that ends in a way that may have made a lease while another writer holds the gate of the writes, and
// returns what the issue answers when the engine waits to make the record of it. The gate is let go by release, and when the test ends.
func (rig *revokeRig) issueBehindAHeldGate(t *testing.T) (<-chan error, func()) {
	t.Helper()
	rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return nil, status.Error(codes.DeadlineExceeded, "")
	}
	require.NoError(t, rig.records.enterWrites(t.Context()))
	release := sync.OnceFunc(rig.records.leaveWrites)
	t.Cleanup(release)
	due := rig.clock.Now().Add(revokeRecordTimeout)
	answered := make(chan error, 1)
	go func() {
		_, err := rig.backend.Issue(t.Context(), rig.issueCall(1))
		answered <- err
	}()
	awaitDue(t, rig.clock, due, 1, "the engine did not put a bound on the record of the issue, which waits for the gate of the writes")
	return answered, release
}

// A writer that holds the gate of the writes holds the record of an issue that may have made a lease for no longer than the engine waits for
// it, and not the issue, nor the end of the cache that waits for the issue: the record is given up, and a record that was not made does not
// hold the next one back.
func TestTheRecordOfAnIssueThatMayHaveMadeALeaseIsNotWaitedForLongerThanItsBound(t *testing.T) {
	rig := newRevokeRig(t)
	answer, release := rig.issueBehindAHeldGate(t)

	rig.clock.Advance(revokeRecordTimeout)

	select {
	case err := <-answer:
		require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the issue waited for the gate of the writes beyond the bound of the record")
	}
	release()
	entries, err := rig.issued.journal.list(t.Context())
	require.NoError(t, err)
	require.Empty(t, entries, "the record was not made: the gate was held for as long as it was waited for")

	_, err = rig.backend.Issue(t.Context(), rig.issueCall(2))
	require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	entries, err = rig.issued.journal.list(t.Context())
	require.NoError(t, err)
	require.Len(t, entries, 1, "a record that was not made does not hold the next one back")
}

// The record of an issue that may have made a lease ends when the engine does.
func TestTheRecordOfAnIssueThatMayHaveMadeALeaseEndsWhenTheEngineDoes(t *testing.T) {
	rig := newRevokeRig(t)
	answer, _ := rig.issueBehindAHeldGate(t)

	rig.issued.revoker.close()

	select {
	case err := <-answer:
		require.ErrorIs(t, err, credentialhost.ErrUnavailable)
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the issue waited for the gate of the writes after the engine was closed")
	}
}

// stalledRejection is a lease source whose rejection waits for the context that it is given to end, as one that waits for the gate of the
// writes does, and says when it began and when it ended.
type stalledRejection struct {
	credentialhost.LeaseSource
	began, ended func()
}

func (s stalledRejection) Reject(ctx context.Context, _ credentialhost.Requester, _ credentialhost.CredentialID, _ []byte, _ uint64) error {
	s.began()
	<-ctx.Done()
	s.ended()
	return ctx.Err()
}

// The rejection of the login that the issuer named belongs to the attempt, and ends with its time: a source that does not answer holds the
// attempt for the thirty seconds that it has and no longer, and the lease stays owed for a person to sign in.
func TestTheRejectionOfALoginEndsWithTheTimeOfTheAttempt(t *testing.T) {
	rig, cf, _ := newLoginRig(t)
	call, issued := rig.lease(1)
	rig.readsLogin(cf, func(string) (credential.Observation, error) {
		return credential.Observation{}, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "session", SuggestedIssuer: nil}
	})
	began, ended := make(chan struct{}), make(chan struct{})
	beganOnce, endedOnce := sync.OnceFunc(func() { close(began) }), sync.OnceFunc(func() { close(ended) })
	inner := cf.spy.inner
	cf.spy.inner = func() credentialhost.LeaseSource {
		return stalledRejection{LeaseSource: inner(), began: beganOnce, ended: endedOnce}
	}

	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	select {
	case <-began:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the issuer did not name the login, or the rejection was not made")
	}
	rig.clock.Advance(revokeAttemptTimeout)

	select {
	case <-ended:
	case <-time.After(30 * time.Second): // No verdict depends on it.
		require.FailNow(t, "the rejection did not end with the time of the attempt")
	}
	rig.quiet()
	entry := rig.entry(call)
	require.Equal(t, leaseOwed, entry.state)
	require.Equal(t, reasonSignIn, entry.reason)
	require.Len(t, rig.revokeCalls(), 1)
}

// A person who replaces a login while an attempt that read it is under way has the lease read it again at once: the attempt says that the
// login that it read needs a person, which is the login that was replaced, and the lease does not wait for the wait of a refusal.
func TestALoginThatIsReplacedWhileAnAttemptReadsItIsReadAgainAtOnce(t *testing.T) {
	rig, cf, parent := newLoginRig(t)
	call, issued := rig.lease(1)
	var mu sync.Mutex
	var read []string
	rig.readsLogin(cf, func(login string) (credential.Observation, error) {
		mu.Lock()
		read = append(read, login)
		mu.Unlock()
		if login != "the-login" {
			return revoked()
		}
		// The person replaces the login after the issuer read it, and before the issuer says that the service rejected it.
		if _, err := cf.stored.Replace(context.Background(), parent, credential.Material{"token": []byte("the-new-login")}); err != nil {
			return credential.Observation{}, err
		}
		return credential.Observation{}, &credential.FailureError{Kind: credential.ErrInteractionRequired, Slot: "session", SuggestedIssuer: nil}
	})

	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	mu.Lock()
	logins := append([]string(nil), read...)
	mu.Unlock()
	require.Equal(t, []string{"the-login", "the-new-login"}, logins, "the lease read the login that took its place, and the clock did not move")
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// awaitCalls waits until the issuer has been asked n times to revoke.
func (rig *revokeRig) awaitCalls(t *testing.T, n int) {
	t.Helper()
	backstop := time.After(30 * time.Second) // No verdict depends on it.
	for len(rig.revokeCalls()) < n {
		select {
		case <-backstop:
			require.FailNow(t, "the issuer was not asked as many times as the leases that are owed", "want %d, asked %d", n, len(rig.revokeCalls()))
		case <-time.After(time.Millisecond):
		}
	}
}

// A lease whose renewal answered with another revocation handle, and whose answer the cache did not take, is revoked by that handle: the cache
// retires the lease with the handle that it held, which is not the one that finds the lease now, and the journal does not lose the newer one
// to it.
func TestARenewalThatAnsweredWithAnotherHandleAndThatTheCacheDidNotTakeIsRevokedByThatHandle(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	rig.clock.Advance(30 * time.Minute)
	rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(time.Hour)))
		lease.RevocationHandle = []byte("handle-after-the-renewal")
		lease.IssuerPrivateState = []byte("state-after-the-renewal")
		return lease, nil
	}
	_, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
	require.NoError(t, err)
	rig.answering(failing(status.Error(codes.Unavailable, "")))

	rig.clock.Advance(30 * time.Minute) // The expiry that the cache holds: it retires the lease with it, and with the handle that it held.
	rig.retire(call, issued, credentialhost.CauseExpired)
	rig.quiet()

	calls := rig.revokeCalls()
	require.Len(t, calls, 1)
	require.Equal(t, []byte("handle-after-the-renewal"), calls[0].op.RevocationHandle, "the handle that the renewal came back with")
	require.Empty(t, calls[0].op.IssuerPrivateState, "and never the state")
	require.Equal(t, []byte("handle-after-the-renewal"), rig.entry(call).secret.revocation, "which the journal keeps for the next attempt")
	rig.answering(func(revokeCall) (credential.Observation, error) { return revoked() })
	rig.clock.Advance(revokeBackoffOne)
	rig.quiet()
	calls = rig.revokeCalls()
	require.Len(t, calls, 2)
	require.Equal(t, []byte("handle-after-the-renewal"), calls[1].op.RevocationHandle, "and the next attempt")
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// A lease that came with no handle, whose renewal stated one and whose answer the cache did not take, is retired by the cache with no handle,
// and is revoked all the same: by the handle that the renewal stated.
func TestARenewalThatStatedAHandleForALeaseThatCameWithNoneAndThatTheCacheDidNotTakeIsRevokedByIt(t *testing.T) {
	rig := newRevokeRig(t)
	rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return credential.Issued(credential.Material{"token": []byte("t")}, credential.Until(rig.clock.Now().Add(time.Hour))), nil
	}
	call, issued := rig.lease(1)
	rig.clock.Advance(30 * time.Minute)
	rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(time.Hour)))
		lease.RevocationHandle = []byte("handle-that-a-renewal-stated")
		return lease, nil
	}
	_, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
	require.NoError(t, err)

	rig.clock.Advance(30 * time.Minute)
	rig.retire(call, issued, credentialhost.CauseExpired)
	rig.quiet()

	calls := rig.revokeCalls()
	require.Len(t, calls, 1, "the lease has something to be revoked by, though the cache retired it with nothing")
	require.Equal(t, []byte("handle-that-a-renewal-stated"), calls[0].op.RevocationHandle)
	require.Equal(t, leaseRevoked, rig.entry(call).state)
}

// A lease that the journal holds is never left out of the engine for want of a place, though the leases that the journal does not hold fill it:
// the cap is for them. A lease that is not written down is still left out when the engine is full.
func TestALeaseThatTheJournalHoldsIsNotLeftOutWhenTheEngineHoldsAsManyAsItCan(t *testing.T) {
	rig := newRevokeRig(t)
	call, issued := rig.lease(1)
	r := rig.issued.revoker
	r.mu.Lock()
	for i := range revokeItemCap {
		r.addLocked(&revokeItem{operation: fmt.Sprintf("held-%d", i), issuerPlugin: issuerTwo, parked: true, notAfter: rig.clock.Now().Add(24 * time.Hour)})
	}
	r.mu.Unlock()

	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	require.Len(t, rig.revokeCalls(), 1, "the lease that the journal holds is revoked")
	require.Equal(t, leaseRevoked, rig.entry(call).state)
	r.mu.Lock()
	before := len(r.items)
	r.mu.Unlock()
	rig.backend.Retire(credentialhost.RetireCall{
		Recipe: call.Recipe, Consumer: call.Consumer, Credential: call.Credential, Operation: "a-lease-that-is-not-written-down",
		Cause: credentialhost.CauseWithdrawn, Handle: call.Handle, Revision: 2, Expiry: time.Time{}, RevocationHandle: issued.RevocationHandle,
	})
	r.mu.Lock()
	after := len(r.items)
	r.mu.Unlock()
	require.Equal(t, before, after, "a lease that the journal does not hold is left out")
}

// A writer that holds the gate of the writes does not hold the workers of the engine: the verdict of an attempt is waited for no longer than its
// bound, the next lease is asked for meanwhile, and the verdicts are written when the gate is free, with no second call to the issuer.
func TestTheVerdictOfAnAttemptIsNotWaitedForLongerThanItsBoundAndIsWrittenWhenTheGateIsFree(t *testing.T) {
	rig := newRevokeRig(t)
	var calls []credentialhost.IssueCall
	var leases []credentialhost.Issued
	for n := 1; n <= revokePerIssuer+1; n++ {
		call, issued := rig.lease(n)
		calls, leases = append(calls, call), append(leases, issued)
	}
	require.NoError(t, rig.records.enterWrites(t.Context())) // Another writer holds the gate.
	release := sync.OnceFunc(rig.records.leaveWrites)
	t.Cleanup(release)
	due := rig.clock.Now().Add(revokeRecordTimeout)
	for i, call := range calls {
		rig.retire(call, leases[i], credentialhost.CauseWithdrawn)
	}
	awaitDue(t, rig.clock, due, revokePerIssuer, "the attempts did not put a bound on the write of their verdicts")
	require.Len(t, rig.revokeCalls(), revokePerIssuer, "the lease that is over the cap of its issuer waits for a worker")

	rig.clock.Advance(revokeRecordTimeout)

	rig.awaitCalls(t, len(calls))
	release()
	rig.quiet() // The attempt that waited at the gate when it was let go writes its verdict.
	rig.clock.Advance(revokeStoreRetry)
	rig.quiet()
	require.Len(t, rig.revokeCalls(), len(calls), "what was revoked is not asked again")
	for _, call := range calls {
		require.Equal(t, leaseRevoked, rig.entry(call).state)
	}
}

// A lease that came with no handle, and whose history is not in the journal (the store could not take the record when the lease was made, or the
// record was pruned since), is written down as served when a renewal states a handle: a host that is restarted before the cache retires it
// revokes it by that handle, as it does a lease that was written down when it was made.
func TestARenewalThatStatesAHandleForALeaseWithNoEntryWritesItDownAsServed(t *testing.T) {
	noState := func(rig *revokeRig) {
		rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
			return credential.Issued(credential.Material{"token": []byte("t")}, credential.Until(rig.clock.Now().Add(time.Hour))), nil
		}
	}
	renewedAndRestarted := func(t *testing.T, rig *revokeRig, call credentialhost.IssueCall, issued credentialhost.Issued) {
		t.Helper()
		rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
			lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(time.Hour)))
			lease.RevocationHandle = []byte("handle-that-a-renewal-stated")
			return lease, nil
		}
		_, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
		require.NoError(t, err)

		entry := rig.entry(call)
		require.Equal(t, leaseServing, entry.state, "the lease is written down as served")
		require.Equal(t, []byte("handle-that-a-renewal-stated"), entry.secret.revocation)
		second := newRevoker(rig.issued.journal, rig.processOf, rig.backend.source, rig.records.logger, rig.clock)
		second.unit = func() float64 { return 0.5 }
		t.Cleanup(second.close)
		require.NoError(t, second.load(t.Context()))
		awaitQuiet(t, second, rig.clock)
		calls := rig.revokeCalls()
		require.Len(t, calls, 1)
		require.Equal(t, []byte("handle-that-a-renewal-stated"), calls[0].op.RevocationHandle)
		require.Equal(t, leaseRevoked, rig.entry(call).state)
	}

	t.Run("the record of its history could not be written", func(t *testing.T) {
		rig := newRevokeRig(t)
		noState(rig)
		rig.store.down.Store(true)
		call, issued := rig.lease(1)
		rig.store.down.Store(false)
		_, err := rig.issued.journal.read(t.Context(), call.Operation)
		require.ErrorIs(t, err, errLeaseNotJournaled)

		renewedAndRestarted(t, rig, call, issued)
	})
	t.Run("its history was pruned", func(t *testing.T) {
		rig := newRevokeRig(t)
		noState(rig)
		call, issued := rig.lease(1)
		require.NoError(t, rig.store.Delete(t.Context(), journalID(call.Operation)))

		renewedAndRestarted(t, rig, call, issued)
	})
}

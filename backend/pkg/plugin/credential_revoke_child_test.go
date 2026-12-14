package plugin

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
)

// The issuers that revoke, end to end: the issuer is a real process that serves the credential capability through the SDK and revokes
// what it made (credential_issued_child_test.go), the host between it and the consumer is the manager with a real store, and the engine
// that revokes is the host's. What the issuer is asked is read from the file of its calls, and where each lease stands from the journal.
// The clock of the engine is the wall clock unless a test says otherwise, and what a test waits for is a state, with a long backstop that
// no verdict depends on.

// serveRevoking makes the host serve the issuers that revoke (the switch that stands in for the rule until the host serves them as of right).
func serveRevoking(pm *pluginManager) { pm.credentialBinds.serveExplicit = true }

// explicitRecipe makes a recipe of the consumer's that an issuer that revokes makes, and returns its ID.
func (ic *issuedChain) explicitRecipe(issuer, candidate string, inputs map[string]credentialhost.CredentialID) credentialhost.CredentialID {
	ic.t.Helper()
	id, err := ic.pm.IssuedCredentials().Create(ic.t.Context(), NewIssuedCredential{
		IssuerPlugin: credentialIssuerPluginID, Issuer: issuer, Candidate: candidate, Label: "the revoking " + candidate, Inputs: inputs,
	})
	require.NoError(ic.t, err)
	return id
}

// revokes is the revocations that the issuer was asked for, in order.
func (ic *issuedChain) revokes() []auditLine {
	ic.t.Helper()
	var revokes []auditLine
	for _, line := range ic.calls() {
		if line.call == "revoke" {
			revokes = append(revokes, line)
		}
	}
	return revokes
}

// awaitRevokes waits until the issuer was asked for that many revocations, and returns them.
func (ic *issuedChain) awaitRevokes(count int) []auditLine {
	ic.t.Helper()
	require.Eventually(ic.t, func() bool {
		lines, err := ic.readCalls()
		if err != nil {
			return false
		}
		seen := 0
		for _, line := range lines {
			if line.call == "revoke" {
				seen++
			}
		}
		return seen >= count
	}, issuedBackstop, 5*time.Millisecond, "the issuer is asked to revoke")
	return ic.revokes()
}

// awaitEntry waits until the journal holds an entry for the issue that the check says is so, and returns it.
func (ic *issuedChain) awaitEntry(operation string, ok func(*journalEntry) bool) *journalEntry {
	ic.t.Helper()
	deadline := time.Now().Add(issuedBackstop) // Only what fails the test.
	var last string
	for {
		entry, err := ic.pm.IssuedCredentials().journal.read(ic.t.Context(), operation)
		switch {
		case err != nil:
			last = err.Error()
		case ok(entry):
			ic.t.Cleanup(entry.wipe)
			return entry
		default:
			last = fmt.Sprint(entry.state, " ", entry.reason, " attempts=", entry.attempts, " next=", entry.next)
			entry.wipe()
		}
		if time.Now().After(deadline) {
			require.FailNow(ic.t, "the journal does not hold the entry as the test expects", last)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// leaseOperation is the operation of the only issue that the issuer was asked for.
func (ic *issuedChain) leaseOperation() string {
	ic.t.Helper()
	issues := ic.issues()
	require.Len(ic.t, issues, 1)
	return issues[0].fields["op"]
}

func inState(state leaseState) func(*journalEntry) bool {
	return func(entry *journalEntry) bool { return entry.state == state }
}

// A lease that a real issuer made is written down while it is served, and when the host stops using it the issuer is asked to revoke it,
// silently, with the revision that it was served at and an operation of its own, and the entry says that it is revoked.
func TestAnIssuerProcessThatRevokesIsAskedWhenTheLeaseItMadeEnds(t *testing.T) {
	ic := newIssuedChain(t, serveRevoking)
	id := ic.explicitRecipe(credentialIssuerExplicit, "revoke-ok", nil)
	ic.bindAndStart(id, "conn-1")
	revision, digest := ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	require.Equal(t, served("fake.revoke-ok."+operation), digest)
	entry := ic.awaitEntry(operation, inState(leaseServing))
	require.Equal(t, credentialIssuerPluginID, entry.issuerPlugin)
	require.Equal(t, credentialIssuerExplicit, entry.issuer)
	require.Equal(t, credentialPluginID, entry.consumer)
	require.Equal(t, id, entry.recipe)
	require.Equal(t, []byte("key=revoke-ok;op="+operation), entry.secret.state, "the state is what the issuer returned with the lease")
	require.Empty(t, ic.revokes(), "nothing is asked while the lease is served")

	require.NoError(t, ic.pm.IssuedCredentials().Delete(t.Context(), id))

	revokes := ic.awaitRevokes(1)
	require.Equal(t, operation, revokes[0].fields["issue"])
	require.Equal(t, "true", revokes[0].fields["silent"])
	require.Equal(t, credentialDigest(entry.secret.handle), revokes[0].fields["handle"], "the issuer was given the handle that the journal holds")
	require.Equal(t, strconv.FormatUint(revision, 10), revokes[0].fields["revision"], "the revision that the lease was served at")
	require.NotEqual(t, operation, revokes[0].fields["op"])
	require.Len(t, revokes[0].fields["op"], 32)
	settled := ic.awaitEntry(operation, inState(leaseRevoked))
	require.Nil(t, settled.secret)
	require.Equal(t, credentialhost.CauseRecipeDeleted, settled.cause)
	require.Len(t, ic.revokes(), 1)
	ic.requireNothingLeaked()
}

// An issuer that cannot say, or does not know the lease, is told so once, and the host says that the issuer cannot end it.
func TestAnIssuerProcessThatCannotEndALeaseIsAskedOnce(t *testing.T) {
	for _, key := range []string{"revoke-unknown", "revoke-notfound"} {
		t.Run(key, func(t *testing.T) {
			ic := newIssuedChain(t, serveRevoking)
			id := ic.explicitRecipe(credentialIssuerExplicit, key, nil)
			ic.bindAndStart(id, "conn-1")
			ic.awaitServed("conn-1")
			operation := ic.leaseOperation()

			require.NoError(t, ic.pm.IssuedCredentials().Delete(t.Context(), id))

			ic.awaitRevokes(1)
			entry := ic.awaitEntry(operation, inState(leaseUnknown))
			require.Equal(t, reasonIssuerCannot, entry.reason)
			require.Len(t, ic.revokes(), 1)
		})
	}
}

// A lease that came back with no state is served, the history says that the issuer cannot end it, and the issuer is never asked.
func TestAnIssuerProcessThatLeavesNoStateIsNeverAsked(t *testing.T) {
	ic := newIssuedChain(t, serveRevoking)
	id := ic.explicitRecipe(credentialIssuerExplicit, "nostate", nil)
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	entry := ic.awaitEntry(operation, inState(leaseUnknown))
	require.Equal(t, reasonNoState, entry.reason)

	require.NoError(t, ic.pm.IssuedCredentials().Delete(t.Context(), id))

	revoker := ic.pm.IssuedCredentials().revoker
	revoker.mu.Lock()
	held := len(revoker.items)
	revoker.mu.Unlock()
	require.Zero(t, held, "there is nothing to revoke it by, so nothing is owed")
	require.Empty(t, ic.revokes())
}

// An issuer that says that it cannot reach the service is asked again after a wait, on the engine's clock; one that does not answer is
// given up on after thirty seconds of it, and asked again.
func TestAnIssuerProcessThatCannotBeReachedOrDoesNotAnswerIsAskedAgain(t *testing.T) {
	for _, key := range []string{"revoke-unavailable", "revoke-hang"} {
		t.Run(key, func(t *testing.T) {
			ic := newIssuedChain(t, serveRevoking)
			clock := newFakeRevokeClockAt(time.Now())
			revoker := ic.pm.IssuedCredentials().revoker
			revoker.clock, revoker.unit = clock, func() float64 { return 0.5 }
			id := ic.explicitRecipe(credentialIssuerExplicit, key, nil)
			ic.bindAndStart(id, "conn-1")
			ic.awaitServed("conn-1")
			operation := ic.leaseOperation()

			require.NoError(t, ic.pm.IssuedCredentials().Delete(t.Context(), id))
			ic.awaitRevokes(1)
			if key == "revoke-hang" {
				clock.Advance(revokeAttemptTimeout) // The issuer has not answered in thirty seconds of the engine's clock.
			}
			owed := ic.awaitEntry(operation, func(entry *journalEntry) bool { return entry.state == leaseOwed && entry.attempts == 1 })
			require.Equal(t, reasonUnreachable, owed.reason)
			require.Equal(t, owed.last.Add(revokeBackoffOne), owed.next)
			// The entry is written before the engine arms the clock for the next attempt: the clock is moved when it has.
			awaitQuiet(t, revoker, clock)

			clock.Advance(revokeBackoffOne)
			ic.awaitRevokes(2)
			if key == "revoke-hang" {
				clock.Advance(revokeAttemptTimeout) // And it does not answer the second time either.
			}
			ic.awaitEntry(operation, func(entry *journalEntry) bool { return entry.attempts == 2 })
		})
	}
}

// What the issuer reads of the login while it revokes is the login that the recipe names, and a login that the service rejects leaves the
// lease owed until a person replaces it, which wakes the revocation: it is not asked again before.
func TestAnIssuerProcessThatRejectsTheLoginIsAskedAgainWhenThePersonReplacesIt(t *testing.T) {
	ic := newIssuedChain(t, serveRevoking)
	session := ic.session(credentialIssuerRejectedSession + "first")
	id := ic.explicitRecipe(credentialIssuerExplicitLog, "revoke-ok", map[string]credentialhost.CredentialID{credentialIssuerInput: session})
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	require.NoError(t, ic.pm.IssuedCredentials().Delete(t.Context(), id))

	first := ic.awaitRevokes(1)
	require.Equal(t, served(credentialIssuerRejectedSession+"first"), first[0].fields["session"], "the issuer was served the login of the recipe")
	owed := ic.awaitEntry(operation, func(entry *journalEntry) bool { return entry.state == leaseOwed && entry.reason == reasonSignIn })
	require.Equal(t, 1, owed.attempts)
	require.Equal(t, map[string]credentialhost.CredentialID{credentialIssuerInput: session}, owed.secret.inputs)

	ic.replaceSession(session, "fine-session")

	second := ic.awaitRevokes(2)
	require.Equal(t, served("fine-session"), second[1].fields["session"], "and the login that the person put in its place")
	ic.awaitEntry(operation, inState(leaseRevoked))
	ic.requireNoSessionLeaked(credentialIssuerRejectedSession+"first", "fine-session")
}

// A login that was deleted cannot be read: the issuer is not asked, and the lease is failed because the login is gone.
func TestAnIssuerProcessWhoseLoginWasDeletedIsNotAsked(t *testing.T) {
	ic := newIssuedChain(t, serveRevoking)
	session := ic.session("a-session")
	id := ic.explicitRecipe(credentialIssuerExplicitLog, "revoke-ok", map[string]credentialhost.CredentialID{credentialIssuerInput: session})
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()

	require.NoError(t, ic.pm.StoredCredentials().Delete(t.Context(), session))

	entry := ic.awaitEntry(operation, inState(leaseFailed))
	require.Equal(t, reasonLoginDeleted, entry.reason)
	require.Empty(t, ic.revokes())
	require.NotContains(t, fmt.Sprint(ic.calls()), "a-session")
	ic.requireNoSessionLeaked("a-session")
}

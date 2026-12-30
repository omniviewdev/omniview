package plugin

import (
	"context"
	"fmt"
	"os"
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
	return ic.awaitEntryIn(ic.pm.IssuedCredentials().journal, operation, ok)
}

// awaitEntryIn is awaitEntry for the journal of a host that was started later over the same records.
func (ic *issuedChain) awaitEntryIn(journal *leaseJournal, operation string, ok func(*journalEntry) bool) *journalEntry {
	ic.t.Helper()
	deadline := time.Now().Add(issuedBackstop) // Only what fails the test.
	var last string
	for {
		entry, err := journal.read(ic.t.Context(), operation)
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

// A lease that a real issuer made is written down while it is served, by the revocation handle that the issuer stated for it, and when the host
// stops using it the issuer is asked to revoke it, silently, with the revision that it was served at, an operation of its own and that handle
// and no state, and the entry says that it is revoked. The private state that the issuer gave with the lease is in no record and no file.
func TestAnIssuerProcessThatRevokesIsAskedWhenTheLeaseItMadeEnds(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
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
	require.Equal(t, []byte("key=revoke-ok;op="+operation+";gen=1"), entry.secret.revocation, "the handle is what the issuer stated with the lease")
	requireHeldNowhere(t, ic.cf.store, ic.cf.svc.Root(), credentialRenewalStateCanary, "the private state of the lease")
	held, _ := whereHeld(t, ic.cf.store, ic.cf.svc.Root(), "key=revoke-ok;op="+operation)
	require.Equal(t, []string{journalID(operation)}, held, "while the handle is in the record of the lease, which the same scan reads")
	require.Empty(t, ic.revokes(), "nothing is asked while the lease is served")

	require.NoError(t, ic.pm.IssuedCredentials().Delete(t.Context(), id))

	revokes := ic.awaitRevokes(1)
	require.Equal(t, operation, revokes[0].fields["issue"])
	require.Equal(t, "true", revokes[0].fields["silent"])
	require.Equal(t, credentialDigest(entry.secret.handle), revokes[0].fields["handle"], "the issuer was given the handle that the journal holds")
	require.Equal(t, "1", revokes[0].fields["gen"], "and the revocation handle that it stated, which only it can read")
	require.Equal(t, strconv.FormatUint(revision, 10), revokes[0].fields["revision"], "the revision that the lease was served at")
	require.NotEqual(t, operation, revokes[0].fields["op"])
	require.Len(t, revokes[0].fields["op"], 32)
	settled := ic.awaitEntry(operation, inState(leaseRevoked))
	require.Nil(t, settled.secret)
	require.Equal(t, credentialhost.CauseRecipeDeleted, settled.cause)
	require.Len(t, ic.revokes(), 1)
	requireHeldNowhere(t, ic.cf.store, ic.cf.svc.Root(), credentialRenewalStateCanary, "the private state of the lease, once it is revoked")
	ic.requireNothingLeaked()
}

// An issuer that cannot say, or does not know the lease, is told so once, and the host says that the issuer cannot end it.
func TestAnIssuerProcessThatCannotEndALeaseIsAskedOnce(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"revoke-unknown", "revoke-notfound"} {
		t.Run(key, func(t *testing.T) {
			ic := newIssuedChain(t)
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

// A lease whose issuer stated it unrevocable is served, the history says that the issuer cannot end it, and the issuer is never asked. It is
// the statement of the issuer, which the SDK holds apart from a handle that was forgotten.
func TestAnIssuerProcessThatStatesALeaseUnrevocableIsNeverAsked(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.explicitRecipe(credentialIssuerExplicit, "unrevocable", nil)
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	entry := ic.awaitEntry(operation, inState(leaseUnknown))
	require.Equal(t, reasonIssuerCannot, entry.reason)
	require.Nil(t, entry.secret, "there is nothing to revoke it by, and nothing is kept for it")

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
	t.Parallel()
	for _, key := range []string{"revoke-unavailable", "revoke-hang"} {
		t.Run(key, func(t *testing.T) {
			clock := newFakeRevokeClockAt(time.Now())
			// The engine starts when the issuer binds, so its clock is set before the chain loads the plugin.
			ic := newIssuedChain(t, func(pm *pluginManager) {
				engine := pm.IssuedCredentials().revoker
				engine.clock, engine.unit = clock, func() float64 { return 0.5 }
			})
			revoker := ic.pm.IssuedCredentials().revoker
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
	t.Parallel()
	ic := newIssuedChain(t)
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

// A login that is deleted while a lease that was made with it is served is not deleted before the lease is revoked: the delete ends the lease,
// the issuer is asked to revoke it and is served the login, which is there, and then the login is deleted.
func TestAnIssuerProcessWhoseLoginIsDeletedWhileItsLeaseIsServedIsAskedToRevokeItWhileTheLoginExists(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	session := ic.session("a-session")
	id := ic.explicitRecipe(credentialIssuerExplicitLog, "revoke-ok", map[string]credentialhost.CredentialID{credentialIssuerInput: session})
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	require.Empty(t, ic.revokes())

	require.NoError(t, ic.pm.StoredCredentials().Delete(t.Context(), session))

	revokes := ic.revokes()
	require.Len(t, revokes, 1, "the issuer was asked before the login was deleted")
	require.Equal(t, operation, revokes[0].fields["issue"])
	require.Equal(t, served("a-session"), revokes[0].fields["session"], "and was served the login")
	entry := ic.awaitEntry(operation, inState(leaseRevoked))
	require.Equal(t, credentialhost.CauseLoginDeleted, entry.cause)
	_, err := ic.pm.StoredCredentials().Info(t.Context(), session)
	require.ErrorIs(t, err, ErrCredentialNotFound, "and then the login is gone")
	ic.requireNoSessionLeaked("a-session")
}

// An issuer that cannot be reached when the login is deleted is asked once, while the login exists, and the delete does not wait for it to come
// back: the lease ends as one that could not be revoked because the login was deleted, and the issuer is not asked again.
func TestAnIssuerProcessThatCannotBeReachedWhenItsLoginIsDeletedLeavesTheLeaseFailedBecauseTheLoginWasDeleted(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	session := ic.session("a-session")
	id := ic.explicitRecipe(credentialIssuerExplicitLog, "revoke-unavailable", map[string]credentialhost.CredentialID{credentialIssuerInput: session})
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()

	require.NoError(t, ic.pm.StoredCredentials().Delete(t.Context(), session))

	require.Len(t, ic.revokes(), 1, "the issuer was asked once, while the login existed")
	entry := ic.awaitEntry(operation, inState(leaseFailed))
	require.Equal(t, reasonLoginDeleted, entry.reason)
	require.False(t, entry.notAfter.IsZero(), "with the instant that the lease can be valid until")
	require.Len(t, ic.revokes(), 1, "and it was not asked again")
	ic.requireNoSessionLeaked("a-session")
}

// openGate lets the issuers whose revocation waits for it (revoke-later) say that the lease is revoked.
func (ic *issuedChain) openGate() {
	ic.t.Helper()
	require.NoError(ic.t, os.WriteFile(ic.gate, []byte("open"), 0o600))
}

// Keep the scheduled retry from racing the operation that must wake the owed lease.
func freezeRevokeClock(pm *pluginManager) {
	pm.IssuedCredentials().revoker.clock = newFakeRevokeClockAt(time.Now())
}

// owedLease makes a lease of an issuer that revokes when the gate is open, serves it, and ends it by deleting its recipe: the first
// revocation is asked, and the issuer says that it cannot reach the service, so that the lease is owed. It returns the recipe's operation.
func (ic *issuedChain) owedLease(inputs map[string]credentialhost.CredentialID) string {
	ic.t.Helper()
	issuer := credentialIssuerExplicit
	if inputs != nil {
		issuer = credentialIssuerExplicitLog
	}
	id := ic.explicitRecipe(issuer, "revoke-later", inputs)
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	issued := ic.pm.IssuedCredentials()
	ctx := ic.t.Context()
	require.NoError(ic.t, issued.Delete(ctx, id))

	// The journal shows the verdict before the revoker finishes the attempt. A barrier
	// that finds it still in flight joins that attempt instead of starting another.
	issued.cache.AwaitRetired(ctx, func(credentialhost.Recipe) bool { return true })
	issued.revoker.drain(ctx)
	require.Len(ic.t, ic.revokes(), 1)
	entry, err := issued.journal.read(ctx, operation)
	require.NoError(ic.t, err)
	defer entry.wipe()
	require.Equal(ic.t, leaseOwed, entry.state)
	require.Equal(ic.t, reasonUnreachable, entry.reason)
	require.Equal(ic.t, 1, entry.attempts)
	return operation
}

// A quit makes the revocations that are due while the issuer still runs: the lease that the consumer was served is revoked, and then the
// plugins are stopped.
func TestAQuitMakesTheRevocationThatIsDueBeforeTheIssuerStops(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.explicitRecipe(credentialIssuerExplicit, "revoke-ok", nil)
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	require.Empty(t, ic.revokes())

	ic.pm.Shutdown()

	revokes := ic.revokes()
	require.Len(t, revokes, 1, "the issuer was asked before it was stopped")
	require.Equal(t, operation, revokes[0].fields["issue"])
	entry := ic.awaitEntry(operation, inState(leaseRevoked))
	require.Equal(t, credentialhost.CauseShutdown, entry.cause)
}

// A quit with the issuer down returns: what cannot be asked is not waited for, the journal keeps it owed, and the next start, when the
// issuer runs again, delivers it.
func TestAQuitWithTheIssuerDownReturnsAndTheNextStartDelivers(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.explicitRecipe(credentialIssuerExplicit, "revoke-ok", nil)
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	require.NoError(t, ic.pm.UnloadPlugin(credentialIssuerPluginID), "the issuer is not running")

	returned := make(chan struct{})
	go func() {
		ic.pm.credentialBinds.drainIssued(revokeShutdownBudget)
		ic.pm.credentialBinds.closeIssued()
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(issuedBackstop): // No verdict depends on it.
		require.FailNow(t, "the quit did not return")
	}

	owed := ic.awaitEntry(operation, inState(leaseOwed))
	require.Equal(t, reasonPluginNotRunning, owed.reason)
	require.Equal(t, credentialhost.CauseShutdown, owed.cause)
	require.Empty(t, ic.revokes(), "the issuer was not asked: it was not running")

	next := ic.restart()
	t.Cleanup(next.pm.credentialBinds.closeIssued)
	_, err := next.pm.LoadPlugin(credentialIssuerPluginID, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = next.pm.UnloadPlugin(credentialIssuerPluginID) })

	revokes := ic.awaitRevokes(1)
	require.Equal(t, operation, revokes[0].fields["issue"], "the next start delivers it")
	ic.awaitEntryIn(next.pm.IssuedCredentials().journal, operation, inState(leaseRevoked))
}

// An uninstall, a reload or a disable asks the issuer for what it is owed before it stops the plugin.
func TestAnUninstallAsksTheIssuerForWhatItIsOwedBeforeItStops(t *testing.T) {
	ic := newIssuedChain(t, freezeRevokeClock)
	operation := ic.owedLease(nil)
	ic.openGate()

	require.NoError(t, ic.pm.unloadForReinstall(credentialIssuerPluginID, UnloadUninstalled, false))

	require.Len(t, ic.revokes(), 2, "it was asked again, at once, before the plugin was stopped")
	ic.awaitEntry(operation, inState(leaseRevoked))
}

// A reset of the credential store ends the lease that is served and has it revoked, with the login that the issuer signs in with, before it
// erases the store that holds the login and the journal: the issuer is asked while they are there, and the reset says that it lost nothing.
func TestAResetRevokesTheLeaseThatIsServedBeforeItErasesTheLoginAndTheJournal(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	session := ic.session("a-session")
	id := ic.explicitRecipe(credentialIssuerExplicitLog, "revoke-ok", map[string]credentialhost.CredentialID{credentialIssuerInput: session})
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	require.Empty(t, ic.revokes())

	reset, err := ic.pm.ResetCredentialStore(context.Background())

	require.NoError(t, err)
	require.True(t, reset.Began)
	require.Zero(t, reset.Unrevoked, "every lease was revoked")
	revokes := ic.revokes()
	require.Len(t, revokes, 1, "the issuer was asked before the store was erased")
	require.Equal(t, operation, revokes[0].fields["issue"])
	require.Equal(t, served("a-session"), revokes[0].fields["session"], "and was served the login, which the reset erased after")
	ic.requireNoSessionLeaked("a-session")
}

// A reset of the credential store asks for what is owed before it erases the store.
func TestAResetAsksForWhatIsOwedBeforeItErases(t *testing.T) {
	ic := newIssuedChain(t, freezeRevokeClock)
	ic.owedLease(nil)
	ic.openGate()

	reset, err := ic.pm.ResetCredentialStore(context.Background())

	require.NoError(t, err)
	require.True(t, reset.Began)
	require.Len(t, ic.revokes(), 2, "it was asked again, at once, before the store was erased")
}

// A login that a revocation signs in with is not deleted before the revocation: the delete asks for it, the issuer is served the login,
// and then the login is deleted.
func TestADeleteOfALoginAsksForTheRevocationThatSignsInWithIt(t *testing.T) {
	ic := newIssuedChain(t, freezeRevokeClock)
	session := ic.session("a-session")
	operation := ic.owedLease(map[string]credentialhost.CredentialID{credentialIssuerInput: session})
	ic.openGate()

	require.NoError(t, ic.pm.StoredCredentials().Delete(t.Context(), session))

	revokes := ic.revokes()
	require.Len(t, revokes, 2)
	require.Equal(t, served("a-session"), revokes[1].fields["session"], "the issuer was served the login before it was deleted")
	ic.awaitEntry(operation, inState(leaseRevoked))
	ic.requireNoSessionLeaked("a-session")
}

// An uninstall of the issuer asks it to revoke what it made and still serves, while its process runs: the lease that the consumer was
// served is revoked before the plugin stops, within the budget, and the entry says that it is revoked.
func TestAnUninstallAsksTheIssuerToRevokeTheLeasesItStillServesBeforeItStops(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.explicitRecipe(credentialIssuerExplicit, "revoke-ok", nil)
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	require.Empty(t, ic.revokes())

	require.NoError(t, ic.pm.unloadForReinstall(credentialIssuerPluginID, UnloadUninstalled, false))

	revokes := ic.revokes()
	require.Len(t, revokes, 1, "the issuer was asked before it was stopped")
	require.Equal(t, operation, revokes[0].fields["issue"])
	entry := ic.awaitEntry(operation, inState(leaseRevoked))
	require.Equal(t, credentialhost.CauseIssuerRemoved, entry.cause)
}

// A reload keeps what the issuer serves: only what it is owed is asked for, and the lease that is served is left to the plugin that comes
// back.
func TestAReloadAsksTheIssuerForWhatItIsOwedAndLeavesWhatItServes(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	id := ic.explicitRecipe(credentialIssuerExplicit, "revoke-ok", nil)
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()

	require.NoError(t, ic.pm.unloadForReinstall(credentialIssuerPluginID, UnloadReloaded, false))

	require.Empty(t, ic.revokes(), "the lease that is served is not revoked for a reload")
	require.Equal(t, leaseServing, ic.awaitEntry(operation, inState(leaseServing)).state)
}

// A plugin installed under the ID of one that was uninstalled is never asked to revoke what the first one made: the lease that its issuer
// still served when it was removed could not be revoked (the login was rejected), and ends as failed, because its issuer was removed, with
// nothing that the issuer gave left; the namesake's bind wakes nothing of it.
func TestAPluginInstalledUnderTheIDOfAnUninstalledIssuerIsNeverAskedToRevokeWhatTheFirstMade(t *testing.T) {
	t.Parallel()
	ic := newIssuedChain(t)
	session := ic.session(credentialIssuerRejectedSession + "first")
	id := ic.explicitRecipe(credentialIssuerExplicitLog, "revoke-ok", map[string]credentialhost.CredentialID{credentialIssuerInput: session})
	ic.bindAndStart(id, "conn-1")
	ic.awaitServed("conn-1")
	operation := ic.leaseOperation()
	require.Empty(t, ic.revokes())

	// The plugin is uninstalled: asked to revoke what it still serves, which its service refuses, stopped, and its records erased.
	require.NoError(t, ic.pm.unloadForReinstall(credentialIssuerPluginID, UnloadUninstalled, false))
	ic.awaitEntry(operation, func(entry *journalEntry) bool { return entry.state == leaseOwed && entry.reason == reasonSignIn })
	require.NoError(t, ic.pm.notifyUninstalled(t.Context(), credentialIssuerPluginID))
	asked := len(ic.revokes())
	require.Equal(t, 1, asked, "the issuer was asked once, while it ran")

	// A plugin of the same ID is installed after it and bound.
	ic.loadIssuer(t)
	ic.pm.IssuedCredentials().settleIssuer(t.Context(), credentialIssuerPluginID)

	require.Len(t, ic.revokes(), asked, "the namesake was not asked to revoke the lease of the plugin that was removed")
	entry := ic.awaitEntry(operation, inState(leaseFailed))
	require.Equal(t, reasonIssuerRemoved, entry.reason)
	require.Nil(t, entry.secret, "nothing that the issuer gave is left")
	ic.pm.IssuedCredentials().revoker.mu.Lock()
	defer ic.pm.IssuedCredentials().revoker.mu.Unlock()
	require.Empty(t, ic.pm.IssuedCredentials().revoker.items, "and the engine holds nothing of it")
}

// A disable asks the issuer for what it is owed before it stops the plugin, as an uninstall does, and keeps what is served.
func TestADisableAsksTheIssuerForWhatItIsOwedBeforeItStops(t *testing.T) {
	ic := newIssuedChain(t, freezeRevokeClock)
	operation := ic.owedLease(nil)
	ic.openGate()

	_, err := ic.pm.SetPluginEnabled(credentialIssuerPluginID, false)

	require.NoError(t, err)
	require.Len(t, ic.revokes(), 2, "it was asked again, at once, before the plugin was stopped")
	ic.awaitEntry(operation, inState(leaseRevoked))
}

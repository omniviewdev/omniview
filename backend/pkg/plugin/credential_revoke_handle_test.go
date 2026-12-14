package plugin

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
)

// What the host writes down of a lease of an issuer that revokes is the revocation handle that the issuer states with it, and never the private
// state that renews the lease, which may hold the credential itself (credential.revocation-handle.v1). These tests run the engine over a real
// store, with an issuer whose every lease comes with a recognisable state (revokeStatePrefix), and read the store the way its key reads it: a scan
// of the files alone says nothing of a record, which the store seals.

// An issuer that revokes is not served on a bind that did not agree to name a lease by a revocation handle, with the reason and the words of an
// issuer that this host does not serve: a recipe of it is refused, a recipe that was made is not served, and the issuer is not asked.
func TestAnIssuerThatRevokesIsNotServedOnABindThatDidNotAgreeTheRevocationHandle(t *testing.T) {
	rig := newRevokeRig(t)
	in := NewIssuedCredential{IssuerPlugin: issuerOne, Issuer: rig.issuer, Candidate: "ttl60s", Label: "another vault"}
	_, err := rig.issued.Create(t.Context(), in)
	require.NoError(t, err, "on a bind that agreed it, the recipe is made")
	rig.downgrade(issuerOne)
	asked := len(rig.client.asked())

	_, err = rig.issued.Create(t.Context(), in)

	var refused *IssuedCredentialError
	require.ErrorAs(t, err, &refused)
	require.Equal(t, IssuedReasonIssuer, refused.Reason, "the issuer is one that this host does not serve")
	_, err = rig.backend.Issue(t.Context(), rig.issueCall(1))
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "a lease is not asked for")
	_, err = issuedBook{issued: rig.issued}.Recipe(t.Context(), who(issuedConsumer), rig.id)
	require.ErrorIs(t, err, credentialhost.ErrNotConfigured, "and a recipe that was made is not served")
	require.Len(t, rig.client.asked(), asked, "the issuer was asked for nothing")
}

// downgrade binds the plugin again as a build that does not agree to name a lease by a revocation handle: the plugin was replaced by an older one.
func (rig *revokeRig) downgrade(plugin string) {
	rig.t.Helper()
	process, bound := rig.processOf(plugin)
	require.True(rig.t, bound)
	process.agreed = []protocol.Feature{protocol.FeatureLeaseInputs}
	rig.bindProcess(plugin, process)
}

// No file of the state root and no record of the store holds the private state of a lease at any stage of its life, in any shape, while what the
// host does write down, the revocation handle, is in the journal, which the same scan reads. A renewal replaces the handle, and is given the state.
func TestNoPrivateStateOfALeaseIsWrittenDownAtAnyStageOfItsLife(t *testing.T) {
	rig := newRevokeRig(t)
	store, root := rig.storedFixture.store, rig.svc.Root()
	nowhere := func(stage string) { requireHeldNowhere(t, store, root, revokeStatePrefix, stage) }
	rig.onRenew = func(operation credential.LeaseOperation) (credential.IssueResult, error) {
		require.True(t, bytes.HasPrefix(operation.IssuerPrivateState, []byte(revokeStatePrefix)), "the renewal is given the state: the host holds it for that")
		lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(2*time.Hour)))
		lease.RevocationHandle = []byte("handle-after-the-renewal")
		lease.IssuerPrivateState = []byte(revokeStatePrefix + "after-the-renewal")
		return lease, nil
	}

	call, issued := rig.lease(1)
	nowhere("a lease that is served")
	records, _ := whereHeld(t, store, root, "handle-of-"+call.Operation)
	require.Equal(t, []string{journalID(call.Operation)}, records, "the scan reads the journal: the handle that the host does write down is in it")
	stray := filepath.Join(root, "a-file-that-holds-the-state")
	require.NoError(t, os.WriteFile(stray, []byte(revokeStatePrefix), 0o600))
	_, files := whereHeld(t, store, root, revokeStatePrefix)
	require.Equal(t, []string{"a-file-that-holds-the-state"}, files, "and the scan of the files sees a file that holds the state")
	require.NoError(t, os.Remove(stray))

	renewed, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
	require.NoError(t, err)
	require.Contains(t, string(renewed.State), "after-the-renewal", "the cache has the state that came back, for the next renewal")
	nowhere("a lease that was renewed")
	records, _ = whereHeld(t, store, root, "handle-after-the-renewal")
	require.Equal(t, []string{journalID(call.Operation)}, records, "the handle that the renewal stated replaced the one before")
	records, _ = whereHeld(t, store, root, "handle-of-"+call.Operation)
	require.Empty(t, records)

	rig.answering(failing(status.Error(codes.Unavailable, "")))
	rig.retire(call, renewed, credentialhost.CauseWithdrawn)
	rig.quiet()
	nowhere("a lease that is owed")
	asked := rig.revokeCalls()
	require.Len(t, asked, 1)
	require.Equal(t, []byte("handle-after-the-renewal"), asked[0].op.RevocationHandle)
	require.Empty(t, asked[0].op.IssuerPrivateState, "the host asks by the handle and has no state to send")

	rig.answering(func(revokeCall) (credential.Observation, error) { return revoked() })
	rig.clock.Advance(revokeBackoffTwo)
	rig.quiet()
	require.Equal(t, leaseRevoked, rig.entry(call).state)
	nowhere("a lease that is revoked")
}

// A host that is restarted finds a lease that was served in the journal alone, and revokes it by the handle of its last renewal: it has no state
// to send, because it never kept one.
func TestAHostThatRestartsRevokesByTheHandleOfTheLastRenewalAndHasNoStateToSend(t *testing.T) {
	rig := newRevokeRig(t)
	rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(2*time.Hour)))
		lease.RevocationHandle = []byte("handle-after-the-renewal")
		lease.IssuerPrivateState = []byte(revokeStatePrefix + "after-the-renewal")
		return lease, nil
	}
	call, issued := rig.lease(1)
	_, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
	require.NoError(t, err)

	second := newRevoker(rig.issued.journal, rig.processOf, rig.backend.source, rig.records.logger, rig.clock)
	second.unit = func() float64 { return 0.5 }
	t.Cleanup(second.close)
	require.NoError(t, second.load(t.Context()))
	awaitQuiet(t, second, rig.clock)

	asked := rig.revokeCalls()
	require.Len(t, asked, 1)
	require.Equal(t, call.Handle, asked[0].op.LeaseHandle)
	require.Equal(t, []byte("handle-after-the-renewal"), asked[0].op.RevocationHandle)
	require.Empty(t, asked[0].op.IssuerPrivateState)
	require.Equal(t, leaseRevoked, rig.entry(call).state)
	requireHeldNowhere(t, rig.storedFixture.store, rig.svc.Root(), revokeStatePrefix, "a lease that a restarted host revoked")
}

// A lease that its issuer states unrevocable is settled as one that the issuer cannot end, without a call to the issuer, with no handle written
// down for it: when it is issued, and when a renewal says so of a lease that had a handle. A renewal that states a handle for it later takes it
// back, and it is revoked by that handle.
func TestALeaseThatItsIssuerStatesUnrevocableIsSettledWithoutACallAndTakenBackByALaterHandle(t *testing.T) {
	unrevocable := func(now time.Time, operation string) credential.IssuedLease {
		lease := credential.Issued(credential.Material{"token": []byte("t-" + operation)}, credential.Until(now.Add(time.Hour)))
		lease.Unrevocable = true
		lease.IssuerPrivateState = []byte(revokeStatePrefix + operation)
		return lease
	}
	t.Run("at issue", func(t *testing.T) {
		rig := newRevokeRig(t)
		rig.onIssue = func(request credential.IssueRequest) (credential.IssueResult, error) {
			return unrevocable(rig.clock.Now(), request.OperationID), nil
		}

		call, issued := rig.lease(1)

		require.NotEmpty(t, issued.Material, "it is served")
		entry := rig.entry(call)
		require.Equal(t, leaseUnknown, entry.state)
		require.Equal(t, reasonIssuerCannot, entry.reason)
		require.Nil(t, entry.secret, "no handle is written down for it")
		rig.retire(call, issued, credentialhost.CauseWithdrawn)
		rig.quiet()
		require.Empty(t, rig.revokeCalls(), "the issuer is never asked")
		rig.issued.revoker.mu.Lock()
		held := len(rig.issued.revoker.items)
		rig.issued.revoker.mu.Unlock()
		require.Zero(t, held, "and nothing is owed")
		requireHeldNowhere(t, rig.storedFixture.store, rig.svc.Root(), revokeStatePrefix, "a lease that is unrevocable")
	})
	t.Run("at a renewal, and a handle that a later renewal states", func(t *testing.T) {
		rig := newRevokeRig(t)
		call, issued := rig.lease(1)
		require.Equal(t, leaseServing, rig.entry(call).state)
		rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
			return unrevocable(rig.clock.Now(), "a-renewal"), nil
		}

		renewed, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
		require.NoError(t, err)

		entry := rig.entry(call)
		require.Equal(t, leaseUnknown, entry.state, "the renewal ended the duty to revoke the lease")
		require.Equal(t, reasonIssuerCannot, entry.reason)
		require.Nil(t, entry.secret, "and the handle that it replaced is erased")
		records, _ := whereHeld(t, rig.storedFixture.store, rig.svc.Root(), "handle-of-"+call.Operation)
		require.Empty(t, records)

		rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
			lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(time.Hour)))
			lease.RevocationHandle = []byte("handle-that-a-later-renewal-stated")
			return lease, nil
		}
		again, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, renewed))
		require.NoError(t, err)
		require.Equal(t, leaseServing, rig.entry(call).state, "the statement of a renewal replaces the earlier one")
		rig.retire(call, again, credentialhost.CauseWithdrawn)
		rig.quiet()
		asked := rig.revokeCalls()
		require.Len(t, asked, 1)
		require.Equal(t, []byte("handle-that-a-later-renewal-stated"), asked[0].op.RevocationHandle)
		require.Equal(t, leaseRevoked, rig.entry(call).state)
	})
}

// An entry of the journal that the current bind cannot address is settled as one that the issuer cannot end, and the issuer is not called for it:
// the plugin was replaced by one that does not agree to the handle, which is all that the host kept, and a bind that agreed it refuses a call that
// names a lease by its state, which the host never kept. It holds for a lease that the host stops using and for one that a restart finds.
func TestAJournalEntryThatTheCurrentBindCannotAddressIsSettledAsUnknownAndNeverCalledFor(t *testing.T) {
	rig := newRevokeRig(t)
	retired, retiredIssued := rig.lease(1)
	left, _ := rig.lease(2)
	rig.downgrade(issuerOne)

	rig.retire(retired, retiredIssued, credentialhost.CauseWithdrawn)
	rig.quiet()
	second := newRevoker(rig.issued.journal, rig.processOf, rig.backend.source, rig.records.logger, rig.clock)
	second.unit = func() float64 { return 0.5 }
	t.Cleanup(second.close)
	require.NoError(t, second.load(t.Context()))
	awaitQuiet(t, second, rig.clock)

	require.Empty(t, rig.revokeCalls(), "the issuer is called for neither")
	for _, call := range []credentialhost.IssueCall{retired, left} {
		entry := rig.entry(call)
		require.Equal(t, leaseUnknown, entry.state)
		require.Equal(t, reasonIssuerCannot, entry.reason)
		require.Nil(t, entry.secret, "and the handle that it could not use is erased")
	}
}

// A lease that was written down in layout 1, which held the issuer's private state, is not read by this host, and its secret is erased: it is
// settled as one that nothing can be tried for, whether the instant after which the lease cannot be alive has passed or not.
func TestAnEntryInTheLayoutThatHeldThePrivateStateIsAbandonedAndItsSecretIsErased(t *testing.T) {
	for name, passed := range map[string]bool{"a lease that can be alive": false, "a lease that cannot be alive": true} {
		t.Run(name, func(t *testing.T) {
			rig := newRevokeRig(t)
			store, root := rig.storedFixture.store, rig.svc.Root()
			entry := testJournalEntry(rig.clock.Now(), 1, "a lease of the old layout")
			record := entry.record()
			record = record.WithSecret(legacyJournalSecret(journalCanaryState))
			record.Owner = credentialstore.HostOwner
			require.NoError(t, store.Put(t.Context(), record))
			record.Wipe()
			records, _ := whereHeld(t, store, root, journalCanaryState)
			require.Equal(t, []string{journalID(entry.operation)}, records, "the state is in the record that an older host wrote")
			if passed {
				rig.clock.Advance(3 * time.Hour)
			}

			second := newRevoker(rig.issued.journal, rig.processOf, rig.backend.source, rig.records.logger, rig.clock)
			second.unit = func() float64 { return 0.5 }
			t.Cleanup(second.close)
			require.NoError(t, second.load(t.Context()))
			awaitQuiet(t, second, rig.clock)

			settled, err := rig.issued.journal.read(t.Context(), entry.operation)
			require.NoError(t, err)
			require.Equal(t, leaseFailed, settled.state)
			require.Equal(t, reasonUnreadable, settled.reason)
			require.Nil(t, settled.secret)
			require.Empty(t, rig.revokeCalls())
			requireHeldNowhere(t, store, root, journalCanaryState, "the private state that an older host wrote")
		})
	}
}

// A lease that a real issuer renews is revoked by the handle of its last renewal: the renewal is given the private state, which holds a canary,
// and never a handle (the SDK refuses one), the handle that comes back replaces the one that the journal holds, and the revocation is given that
// handle and no state. The state is in no record and no file.
func TestAnIssuerProcessThatRenewsALeaseItRevokesIsRevokedByTheHandleOfItsLastRenewal(t *testing.T) {
	ic := newIssuedChain(t)
	id := ic.explicitRecipe(credentialIssuerExplicit, "renew-revoke", nil)
	book := issuedBook{issued: ic.pm.IssuedCredentials()}
	recipe, err := book.Recipe(t.Context(), credentialhost.Requester{}, id)
	require.NoError(t, err)
	backend := ic.pm.IssuedCredentials().backendOver(func() credentialhost.LeaseSource { return nil })
	handle := bytes.Repeat([]byte{9}, storedHandleBytes)
	call := credentialhost.IssueCall{
		Recipe: recipe, Consumer: credentialPluginID, Credential: id, Operation: "an-issue-of-the-test", MaxTTL: time.Hour, Handle: bytes.Clone(handle),
	}

	made, err := backend.Issue(t.Context(), call)

	require.NoError(t, err)
	require.True(t, made.Renewable)
	require.Equal(t, "key=renew-revoke;op=an-issue-of-the-test;gen=1", string(made.RevocationHandle))
	require.Contains(t, string(made.State), credentialRenewalStateCanary)
	ic.awaitEntry(call.Operation, inState(leaseServing))

	renewed, err := backend.Renew(t.Context(), credentialhost.RenewCall{
		Recipe: recipe, Consumer: credentialPluginID, Credential: id, Operation: "a-renewal-of-the-test", IssueOperation: call.Operation,
		MaxTTL: time.Hour, Handle: bytes.Clone(handle), Revision: 2, State: bytes.Clone(made.State),
	})

	require.NoError(t, err)
	require.Equal(t, "key=renew-revoke;op=an-issue-of-the-test;gen=2", string(renewed.RevocationHandle))
	ic.awaitEntry(call.Operation, func(e *journalEntry) bool {
		return e.secret != nil && string(e.secret.revocation) == string(renewed.RevocationHandle)
	})
	requireHeldNowhere(t, ic.cf.store, ic.cf.svc.Root(), credentialRenewalStateCanary, "the private state of a renewed lease")
	var renewals []auditLine
	for _, line := range ic.calls() {
		if line.call == "renew" {
			renewals = append(renewals, line)
		}
	}
	require.Len(t, renewals, 1)
	require.Equal(t, "1", renewals[0].fields["generation"], "the renewal was given the state of the lease")

	expiry, _ := renewed.Expiry.ExpiresAt()
	backend.Retire(credentialhost.RetireCall{
		Recipe: recipe, Consumer: credentialPluginID, Credential: id, Operation: call.Operation, Cause: credentialhost.CauseWithdrawn,
		Handle: bytes.Clone(handle), Revision: 3, Expiry: expiry, RevocationHandle: bytes.Clone(renewed.RevocationHandle),
	})

	revokes := ic.awaitRevokes(1)
	require.Equal(t, "2", revokes[0].fields["gen"], "the issuer was asked by the handle of the last renewal")
	ic.awaitEntry(call.Operation, inState(leaseRevoked))
	requireHeldNowhere(t, ic.cf.store, ic.cf.svc.Root(), credentialRenewalStateCanary, "the private state of a lease that is revoked")
	ic.requireNothingLeaked()
}

// signsIn declares the explicit issuer of the rig as one that signs its connections in with a device code, as the issuer of an AWS SSO profile
// does, after change has altered its declaration.
func (rig *revokeRig) signsIn(change func(*credential.IssuerDeclaration)) {
	rig.t.Helper()
	process, bound := rig.processOf(issuerOne)
	require.True(rig.t, bound)
	process.declarations.Issuers = slices.Clone(process.declarations.Issuers)
	i := slices.IndexFunc(process.declarations.Issuers, func(declared credential.IssuerDeclaration) bool { return declared.ID == rig.issuer })
	require.GreaterOrEqual(rig.t, i, 0)
	declared := &process.declarations.Issuers[i]
	declared.SignsIn, declared.Interaction = true, []credential.PromptKind{credential.KindDeviceCode}
	if change != nil {
		change(declared)
	}
	rig.bindProcess(issuerOne, process)
}

// The lease that a sign-in makes through an issuer that revokes what it makes is not dropped unrevoked: the sign-in serves it to no one, and the
// engine revokes it by the handle that the issuer stated for it, with no state. A lease that the issuer states unrevocable is owed nothing.
func TestTheLeaseOfASignInThroughAnIssuerThatRevokesIsRevokedByItsHandleUnlessItIsUnrevocable(t *testing.T) {
	t.Run("a lease with a handle", func(t *testing.T) {
		rig := newRevokeRig(t)
		rig.signsIn(nil)
		surface := newSurface()

		_, err := rig.issued.StartSignIn(t.Context(), issuerOne, "ttl60s", surface)
		require.NoError(t, err)
		require.NoError(t, (<-surface.over).err)
		rig.quiet()

		requests := rig.client.asked()
		require.Len(t, requests, 1)
		asked := rig.revokeCalls()
		require.Len(t, asked, 1, "the issuer was asked to revoke the lease that the sign-in made")
		require.Equal(t, []byte("handle-of-"+requests[0].OperationID), asked[0].op.RevocationHandle)
		require.Empty(t, asked[0].op.IssuerPrivateState, "and the host has no state to give")
	})
	t.Run("a lease that is unrevocable", func(t *testing.T) {
		rig := newRevokeRig(t)
		rig.signsIn(nil)
		rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
			lease := credential.Issued(credential.Material{"token": []byte("t")}, credential.Until(rig.clock.Now().Add(time.Hour)))
			lease.Unrevocable = true
			return lease, nil
		}
		surface := newSurface()

		_, err := rig.issued.StartSignIn(t.Context(), issuerOne, "ttl60s", surface)
		require.NoError(t, err)
		require.NoError(t, (<-surface.over).err)
		rig.quiet()

		require.Len(t, rig.client.asked(), 1)
		require.Empty(t, rig.revokeCalls(), "nothing ends such a lease: the issuer is not asked")
	})
}

// An issuer whose leases this host could not end does not sign a connection in: the lease that the sign-in makes would stay alive at the service of
// the issuer, with nothing to end it, and the issuer is not asked for it.
func TestASignInThroughAnIssuerWhoseLeasesTheHostCouldNotEndIsRefused(t *testing.T) {
	for name, prepare := range map[string]func(*revokeRig){
		"a bind that did not agree the revocation handle": func(rig *revokeRig) {
			rig.signsIn(nil)
			rig.downgrade(issuerOne)
		},
		"an issuer that is verified": func(rig *revokeRig) {
			rig.signsIn(func(declared *credential.IssuerDeclaration) { declared.Revocation = credential.Verified })
		},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newRevokeRig(t)
			prepare(rig)
			surface := newSurface()

			id, err := rig.issued.StartSignIn(t.Context(), issuerOne, "ttl60s", surface)

			require.ErrorIs(t, err, ErrSignInUnavailable)
			require.Empty(t, id)
			require.Empty(t, rig.client.asked(), "the issuer was asked for nothing")
			require.Empty(t, surface.over, "no sign-in began")
		})
	}
}

// The lease that a sign-in made is written down before it is revoked: an issuer that cannot be reached, or a host that stops, leaves the duty in
// the journal, under the credential of sign-ins, with the handle and nothing of the private state, and it is settled once the issuer revokes it.
func TestTheLeaseOfASignInIsInTheJournalWhileItIsOwedAndSettledWhenItIsRevoked(t *testing.T) {
	rig := newRevokeRig(t)
	rig.signsIn(nil)
	rig.answering(failing(status.Error(codes.Unavailable, "")))
	surface := newSurface()

	_, err := rig.issued.StartSignIn(t.Context(), issuerOne, "ttl60s", surface)
	require.NoError(t, err)
	require.NoError(t, (<-surface.over).err)
	rig.quiet()

	requests := rig.client.asked()
	require.Len(t, requests, 1)
	operation := requests[0].OperationID
	entry, err := rig.issued.journal.read(t.Context(), operation)
	require.NoError(t, err)
	require.Equal(t, leaseOwed, entry.state, "the issuer could not be reached: the duty is in the journal")
	require.Equal(t, signInCredential, entry.recipe)
	require.Equal(t, []byte("handle-of-"+operation), entry.secret.revocation)
	requireHeldNowhere(t, rig.storedFixture.store, rig.svc.Root(), revokeStatePrefix, "the lease of a sign-in")

	rig.answering(func(revokeCall) (credential.Observation, error) { return revoked() })
	rig.clock.Advance(revokeBackoffTwo)
	rig.quiet()

	settled, err := rig.issued.journal.read(t.Context(), operation)
	require.NoError(t, err)
	require.Equal(t, leaseRevoked, settled.state)
	require.Nil(t, settled.secret)
}

// A renewal that answers after its lease was retired gives the handle that finds the lease now: the issuer rotated the handle, so that the
// revocation that asked with the handle that the retirement had is told that the issuer does not know it, which settles nothing. The lease is
// revoked by the new handle, whether the attempt with the old one is still under way when the answer comes or ended before it.
func TestARenewalThatAnswersAfterTheLeaseWasRetiredIsRevokedByItsNewHandle(t *testing.T) {
	renewing := func(rig *revokeRig, call credentialhost.IssueCall, issued credentialhost.Issued) func() error {
		started, answer := make(chan struct{}), make(chan struct{})
		rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
			close(started)
			<-answer
			lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(2*time.Hour)))
			lease.RevocationHandle = []byte("handle-after-the-renewal")
			return lease, nil
		}
		done := make(chan error, 1)
		go func() {
			_, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
			done <- err
		}()
		<-started
		return func() error {
			close(answer)
			return <-done
		}
	}
	t.Run("an attempt with the old handle is under way", func(t *testing.T) {
		rig := newRevokeRig(t)
		call, issued := rig.lease(1)
		answerRenewal := renewing(rig, call, issued)
		asking, unknown := make(chan struct{}), make(chan struct{})
		rig.answering(func(asked revokeCall) (credential.Observation, error) {
			if string(asked.op.RevocationHandle) == "handle-after-the-renewal" {
				return revoked()
			}
			close(asking)
			<-unknown
			return credential.Observation{}, status.Error(codes.NotFound, "")
		})
		rig.retire(call, issued, credentialhost.CauseWithdrawn)
		<-asking

		require.NoError(t, answerRenewal())
		close(unknown)
		rig.quiet()
		rig.clock.Advance(revokeBackoffTwo)
		rig.quiet()

		asked := rig.revokeCalls()
		require.Len(t, asked, 2)
		require.Equal(t, []byte("handle-of-"+call.Operation), asked[0].op.RevocationHandle)
		require.Equal(t, []byte("handle-after-the-renewal"), asked[1].op.RevocationHandle)
		require.Equal(t, leaseRevoked, rig.entry(call).state, "what the issuer said of the old handle did not settle the lease")
	})
	t.Run("the old handle revoked the lease before", func(t *testing.T) {
		rig := newRevokeRig(t)
		call, issued := rig.lease(1)
		answerRenewal := renewing(rig, call, issued)
		rig.retire(call, issued, credentialhost.CauseWithdrawn)
		rig.quiet()
		require.Equal(t, leaseRevoked, rig.entry(call).state)

		require.NoError(t, answerRenewal())
		rig.quiet()

		asked := rig.revokeCalls()
		require.Len(t, asked, 2)
		require.Equal(t, []byte("handle-after-the-renewal"), asked[1].op.RevocationHandle, "the lease that the renewal made is revoked too")
	})
}

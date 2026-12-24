package plugin

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The leases of the issuers that revoke are listed by the service as the journal holds them, newest first, with fixed words and times and
// nothing that the issuer gave, and the windows are told of a change by the ID of the entry alone.
func TestTheRevocationsOfTheHostAreListedWithWordsAndNoSecretAndTheWindowIsToldOfAChange(t *testing.T) {
	f := newIssuedHost(t)
	emitter := &testRecordingEmitter{}
	svc := NewCredentialService(f.pm, emitter, nil, nil)
	listed, err := svc.ListCredentialRevocations(t.Context())
	require.NoError(t, err)
	require.NotNil(t, listed)
	require.Empty(t, listed)

	journal := f.pm.IssuedCredentials().journal
	base := time.Now().UTC().Round(0)
	older := testJournalEntry(base, 1, "the older")
	newer := testJournalEntry(base.Add(time.Minute), 2, "the newer")
	require.NoError(t, journal.create(t.Context(), older))
	require.NoError(t, journal.create(t.Context(), newer))
	require.NoError(t, journal.update(t.Context(), older.operation, func(e *journalEntry) error {
		e.settle(leaseRevoked, reasonNone, base.Add(2*time.Minute))
		return nil
	}))

	listed, err = svc.ListCredentialRevocations(t.Context())

	require.NoError(t, err)
	require.Len(t, listed, 2)
	require.Equal(t, newer.operation, listed[0].ID, "newest first")
	require.Equal(t, CredentialRevocationServing, listed[0].State)
	require.Equal(t, "the newer", listed[0].Label)
	require.Equal(t, journalIssuer, listed[0].IssuerPlugin)
	require.Equal(t, journalConsumer, listed[0].Consumer)
	require.Equal(t, older.operation, listed[1].ID)
	require.Equal(t, CredentialRevocationRevoked, listed[1].State)
	require.Equal(t, base.Add(2*time.Minute), listed[1].Settled)
	rendered, err := json.Marshal(listed)
	require.NoError(t, err)
	for _, secret := range []string{journalCanaryHandle, journalCanaryState, journalLogin} {
		require.NotContains(t, string(rendered), secret, "nothing that the issuer gave is in the answer")
	}

	f.pm.IssuedCredentials().revoker.tell(newer.operation)
	var told []any
	for _, event := range emitter.getEvents() {
		if event.event == EventCredentialRevocationChanged {
			told = append(told, event.data...)
		}
	}
	require.Equal(t, []any{CredentialRevocationChangedPayload{ID: newer.operation}}, told, "the ID of the entry, and nothing else")
}

// The observer of the engine is told of a lease when it is written down, when it is retired and when it is settled.
func TestTheObserverOfTheEngineIsToldOfALeaseWhoseEntryMayHaveChanged(t *testing.T) {
	rig := newRevokeRig(t)
	var (
		mu   sync.Mutex
		told []string
	)
	rig.issued.observeRevocations(func(operation string) {
		mu.Lock()
		defer mu.Unlock()
		told = append(told, operation)
	})

	call, issued := rig.lease(1)
	rig.retire(call, issued, credentialhost.CauseWithdrawn)
	rig.quiet()

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(told) >= 3
	}, 30*time.Second, time.Millisecond, "written down, retired and settled") // No verdict depends on the backstop.
	mu.Lock()
	defer mu.Unlock()
	for _, operation := range told {
		require.Equal(t, call.Operation, operation)
	}
}

// The observer of the engine is told when a renewal that states a revocation handle for a lease that came with none makes it a lease that is
// written down as served again: the entry that a window reads was history, and is a lease now.
func TestTheObserverOfTheEngineIsToldWhenARenewalMakesALeaseThatCameWithNoHandleOneThatIsServedAgain(t *testing.T) {
	rig := newRevokeRig(t)
	rig.onIssue = func(credential.IssueRequest) (credential.IssueResult, error) {
		return credential.Issued(credential.Material{"token": []byte("t")}, credential.Until(rig.clock.Now().Add(time.Hour))), nil
	}
	call, issued := rig.lease(1)
	var (
		mu   sync.Mutex
		told []string
	)
	rig.issued.observeRevocations(func(operation string) {
		mu.Lock()
		defer mu.Unlock()
		told = append(told, operation)
	})
	rig.onRenew = func(credential.LeaseOperation) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("again")}, credential.Until(rig.clock.Now().Add(time.Hour)))
		lease.RevocationHandle = []byte("handle-that-a-renewal-stated")
		return lease, nil
	}

	_, err := rig.backend.Renew(t.Context(), rig.renewalOf(call, issued))
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, []string{call.Operation}, told)
}

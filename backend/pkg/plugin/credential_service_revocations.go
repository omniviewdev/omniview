package plugin

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
)

// The leases of the credentials that plugins issue and that only a revocation ends, as a window reads them: where each stands in the host's
// journal (credential_lease_journal.go), by the word of its state and of why it stands there, and never what the issuer gave. A lease is
// written down when an issuer that declares explicit revocation makes it and is revoked when the host stops using it; this is the
// record of that, which a person can read after the recipe is gone. It carries IDs, the person's own label for the recipe, fixed words and
// times: no handle, no private state of the issuer, no login, no text of the issuer's.

// CredentialRevocationState says where a lease stands, as a fixed word.
type CredentialRevocationState string

const (
	// CredentialRevocationServing: the lease is in use. The host owes the issuer a revocation once it stops using it.
	CredentialRevocationServing CredentialRevocationState = "serving"
	// CredentialRevocationOwed: the host stopped using the lease and has not yet had the issuer confirm that it is ended.
	CredentialRevocationOwed CredentialRevocationState = "owed"
	// CredentialRevocationRevoked: the issuer confirmed that the lease is ended.
	CredentialRevocationRevoked CredentialRevocationState = "revoked"
	// CredentialRevocationUnknown: the host cannot say whether the lease is ended (see the reason).
	CredentialRevocationUnknown CredentialRevocationState = "unknown"
	// CredentialRevocationFailed: the host stopped trying to revoke the lease (see the reason).
	CredentialRevocationFailed CredentialRevocationState = "failed"
	// CredentialRevocationNotNeeded: the lease reached its expiry.
	CredentialRevocationNotNeeded CredentialRevocationState = "not-needed"
)

// CredentialRevocationReason says why a lease stands where it does, as a fixed word, and is empty when there is nothing to say.
type CredentialRevocationReason string

const (
	// Why a revocation is still owed.
	CredentialRevocationUnreachable      CredentialRevocationReason = "unreachable"
	CredentialRevocationPluginNotRunning CredentialRevocationReason = "plugin-not-running"
	CredentialRevocationSignIn           CredentialRevocationReason = "sign-in"
	CredentialRevocationAccess           CredentialRevocationReason = "access"
	CredentialRevocationNotNow           CredentialRevocationReason = "not-now"
	CredentialRevocationStoreLocked      CredentialRevocationReason = "store-locked"
	// Why the host cannot say whether the lease is ended.
	CredentialRevocationIssuerCannot   CredentialRevocationReason = "issuer-cannot"
	CredentialRevocationNoState        CredentialRevocationReason = "no-state"
	CredentialRevocationAttemptUnknown CredentialRevocationReason = "attempt-unknown"
	// Why the host stopped trying.
	CredentialRevocationIssuerRemoved CredentialRevocationReason = "issuer-removed"
	CredentialRevocationLoginDeleted  CredentialRevocationReason = "login-deleted"
	CredentialRevocationRefused       CredentialRevocationReason = "refused"
	CredentialRevocationExpiredFirst  CredentialRevocationReason = "expired-first"
	// CredentialRevocationUnreadable: what the host kept to revoke the lease by cannot be read by this host (it was written by a build
	// that this one cannot read, or it is damaged), so that nothing can be tried.
	CredentialRevocationUnreadable CredentialRevocationReason = "unreadable"
)

// CredentialRevocation is one lease of an issuer that revokes. ID is the operation ID of the issue that made it, which names the entry
// and is no secret. Cause says why the host stopped using the lease, in the cache's fixed words (or "restart"). A time that is not set is
// the zero time.
type CredentialRevocation struct {
	ID           string                      `json:"id"`
	IssuerPlugin string                      `json:"issuerPlugin"`
	Issuer       string                      `json:"issuer"`
	Consumer     string                      `json:"consumer"`
	CredentialID credentialhost.CredentialID `json:"credentialID"`
	Label        string                      `json:"label"`
	Type         string                      `json:"type"`
	State        CredentialRevocationState   `json:"state"`
	Cause        string                      `json:"cause"`
	Reason       CredentialRevocationReason  `json:"reason"`
	Attempts     int                         `json:"attempts"`
	Created      time.Time                   `json:"created"`
	Ended        time.Time                   `json:"ended"`
	Last         time.Time                   `json:"last"`
	Next         time.Time                   `json:"next"`
	Settled      time.Time                   `json:"settled"`
	NotAfter     time.Time                   `json:"notAfter"`
}

// CredentialRevocationChangedPayload is sent with EventCredentialRevocationChanged: the ID of the entry that may have changed.
type CredentialRevocationChangedPayload struct {
	ID string `json:"id"`
}

// revocationOf is the view of an entry of the journal.
func revocationOf(e *journalEntry) CredentialRevocation {
	return CredentialRevocation{
		ID: e.operation, IssuerPlugin: e.issuerPlugin, Issuer: e.issuer, Consumer: e.consumer, CredentialID: e.recipe, Label: e.label, Type: e.typeID,
		State: CredentialRevocationState(e.state), Cause: string(e.cause), Reason: CredentialRevocationReason(e.reason), Attempts: e.attempts,
		Created: e.created, Ended: e.ended, Last: e.last, Next: e.next, Settled: e.settled, NotAfter: e.notAfter,
	}
}

// Revocations lists the leases that the journal holds, newest first. It reads no secret.
func (s *IssuedCredentials) Revocations(ctx context.Context) ([]CredentialRevocation, error) {
	entries, err := s.journal.list(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]CredentialRevocation, 0, len(entries))
	for _, entry := range entries {
		views = append(views, revocationOf(entry))
	}
	slices.Reverse(views)
	return views, nil
}

// observeRevocations has the function told of each lease whose entry may have changed.
func (s *IssuedCredentials) observeRevocations(observer func(operation string)) {
	s.revoker.observe(observer)
}

// ListCredentialRevocations lists the leases of the issuers that revoke, newest first: where each stands (serving, owed, revoked, unknown,
// failed or not needed), why, how many times the issuer was asked, and when. A lease that is owed is revoked by the host when it can be:
// the issuer may be unreachable, its plugin may not run, a login that it signs in with may need a person, or the store may be locked. What
// the issuer gave to find the lease by is never in the answer.
func (s *CredentialService) ListCredentialRevocations(ctx context.Context) ([]CredentialRevocation, error) {
	issued, err := s.issued()
	if err != nil {
		return nil, err
	}
	views, err := issued.Revocations(ctx)
	if err != nil {
		return nil, s.failure(storedFailure(err))
	}
	s.refreshStatus(ctx)
	return views, nil
}

// revocationChanged tells the windows that an entry of the journal may have changed: its ID only.
func (s *CredentialService) revocationChanged(operation string) {
	if operation == "" || strings.TrimSpace(operation) == "" {
		return
	}
	s.emitter.Emit(EventCredentialRevocationChanged, CredentialRevocationChangedPayload{ID: operation})
}

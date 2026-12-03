package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The lease source of the credential registry (credentialhost.LeaseSource) over the stored credentials: what a plugin that
// presents the reference of a binding is served.
//
// Whose credential. Every call is made for the plugin whose bind it is (credentialhost.Requester.Plugin), and reaches the
// store only through that plugin's view of its records: an id of another plugin's credential is not found there, and is
// answered as an id that was never configured, which is also what an unknown id is, so that nothing tells the two apart.
//
// What a lease is. Lease reads the record and builds the lease from it: its type, the handle and the revision that it was
// written with, static expiry and the revocation class of a secret that was pasted (ttl-bound), and a copy of each field of the
// material. The SDK requires every lease to name an issuer, and a stored credential has none: it is the plugin's own, so the
// lease names the plugin and the issuer storedLeaseIssuer. A credential is only ever served to the plugin that owns it, and the
// bind refuses a plugin that declares an issuer of that name (bindIssuerReserved), so that no lease which a plugin's own issuer
// makes can name it: what carries the name is a stored credential of the plugin that is served it. Every lease is a separate
// copy that the caller gives back with Release, which wipes it; Lease wipes everything else that it read, whatever it answers.
//
// What the lease source answers, by the state of the credential and of the store:
//
//	a ready credential        Lease: its lease. Current: its revision and the digest of its handle. Subscribe: its revision, ACTIVE
//	needs attention           Lease: ErrSignInRequired. Current: no lease. Subscribe: its revision, NEEDS_INTERACTION
//	no such credential, the id of another plugin's, an id that cannot be one, or a store with no records
//	                          Lease, Subscribe: ErrNotConfigured. Current: no lease. Reject: nothing to do
//	a record that is damaged or of another layout
//	                          Lease, Subscribe: an internal failure. Current: no lease
//	the store is locked because the key custody is locked or denies access
//	                          Lease, Subscribe: ErrSignInRequired, because the user can end that. Current: no lease
//	the store is locked in any other way (no custody, the key is missing, another kind of custody, a damaged file or one of
//	another version), the list of erasures owed cannot be relied on, or the file system failed
//	                          Lease, Subscribe: an internal failure, because nothing a plugin or a sign-in can do ends it
//	an erasure that an uninstall of the plugin left owed, which could not be settled
//	                          Lease, Subscribe: ErrNotConfigured, because what is in the store is what the uninstalled plugin
//	                          left, which this installation never owns. Current: no lease. Reject: nothing to do
//	the context of the call ended
//	                          its own class
//
// Reject. The plugin reports that the target rejected the lease with this handle and revision. It acts only if that lease is
// still the current one, which it decides under the writers' gate: a report of an older revision, of another handle, of a
// credential that was deleted and of one that needs attention already is dropped. A report that is acted on marks the credential
// as needing attention, at the next revision, and tells its watchers. The credential is not deleted and not served again, and
// the host does not refresh it, until the user replaces its material: a rejection cannot loop.
//
// Subscribe. A watcher is given the credential's revision and status and then, in the order of the revisions, each change: the
// material replaced (ACTIVE), the credential marked as needing attention (NEEDS_INTERACTION) and the credential deleted
// (UNBOUND, after which nothing more is sent). A notification carries a revision greater than every one before it, and is made
// only once the store has the write that it reports.
//
// No dialog. A plugin's call is not something that a person asked of the credentials, so every read that is made for a plugin
// (Lease, Current, the snapshot of Subscribe, and what Reject reads and writes) runs under keycustody.WithoutPrompts: a keychain that
// would have to ask the user for the key, because it is locked or does not admit this program, is a custody that is locked here,
// which a plugin is told as ErrSignInRequired. The user ends it from the credentials page, where a dialog may be raised
// (CredentialRecords).

// storedLeaseIssuer is the name of the issuer that a lease of a stored credential gives, under the plugin's own ID. It is the one
// place that the name is defined: the bind refuses a plugin that declares an issuer under it (declaresReservedIssuer).
const storedLeaseIssuer = "stored"

// errStoredInternal is what the lease source answers when it can say nothing that a plugin could act on. It is a fixed
// sentence, which the registry reduces to an internal failure.
var errStoredInternal = errors.New("plugin: a stored credential cannot be served")

// absent says whether a failure of the store is that it holds no such credential for the plugin, or that the id cannot be one.
func absent(err error) bool {
	return errors.Is(err, credentialstore.ErrNotFound) || errors.Is(err, credentialstore.ErrInvalid)
}

// leaseFailure is what the lease source answers for a failure of the door, of the store or of the context. The text of what
// failed is not in it.
func leaseFailure(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case absent(err):
		return credentialhost.ErrNotConfigured
	}
	reason := unavailableReason(err)
	if reason == StoredReasonErasureOwed {
		return credentialhost.ErrNotConfigured
	}
	if reason == StoredReasonCustodyLocked {
		return credentialhost.ErrSignInRequired
	}
	return errStoredInternal
}

// rejectFailure is what Reject answers for a failure of the door, of the store or of the context: what Lease answers, except that
// a credential that is not there has no lease to act on, so that a report of its rejection is dropped and is not a failure.
func rejectFailure(err error) error {
	if failure := leaseFailure(err); !errors.Is(failure, credentialhost.ErrNotConfigured) {
		return failure
	}
	return nil
}

// read returns the plugin's stored credential that the id names, which the caller wipes. Whatever the door or the store
// answers with is returned as it is, for leaseFailure to classify.
func (s *StoredCredentials) read(ctx context.Context, pluginID string, id credentialhost.CredentialID) (*storedCredential, error) {
	// A plugin's call is not a person's request: it never prompts, and a keychain that would have is a custody that is locked (see CredentialRecords).
	ctx = keycustody.WithoutPrompts(ctx)
	view, err := s.records.OwnerView(ctx, pluginID)
	if err != nil {
		return nil, err
	}
	return s.load(ctx, view, id)
}

// lease builds the lease of the credential for its owner. Nothing of it is shared with the record: the handle and every field of
// the material are copies, which Release wipes.
func (c *storedCredential) lease(pluginID string) credential.Lease {
	material := make(credential.Material, len(c.material))
	for name, value := range c.material {
		material[name] = bytes.Clone(value)
	}
	return credential.Lease{
		Type: c.meta.typeID, Issuer: credential.IssuerRef{Plugin: pluginID, Issuer: storedLeaseIssuer},
		Handle: bytes.Clone(c.handle), Revision: c.meta.revision, Expiry: credential.Static(), RenewAfter: time.Time{},
		Renewable: false, MaxTTL: 0, Revocation: credential.TTLBound, ParentLeases: nil, Material: material,
	}
}

// replacementStatus is the status that a watcher is told of a credential.
func replacementStatus(status CredentialStatus) credential.ReplacementStatus {
	if status == CredentialReady {
		return credential.StatusActive
	}
	return credential.StatusNeedsInteraction
}

// Lease returns the credential's current lease, which is a copy that Release wipes.
func (s *StoredCredentials) Lease(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID,
) (credential.Lease, error) {
	cur, err := s.read(ctx, who.Plugin, id)
	if err != nil {
		return credential.Lease{}, leaseFailure(err)
	}
	defer cur.wipe()
	if cur.meta.status != CredentialReady {
		return credential.Lease{}, credentialhost.ErrSignInRequired
	}
	return cur.lease(who.Plugin), nil
}

// Release wipes a lease that Lease returned: the lease is a copy, so that nothing else holds its bytes.
func (*StoredCredentials) Release(lease credential.Lease) { lease.Wipe() }

// Current says which lease is the current one, without making any: a credential that needs attention, one that is not there and
// a store that cannot be read have none.
func (s *StoredCredentials) Current(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID,
) (credentialhost.LeaseIdentity, bool) {
	identity := credentialhost.LeaseIdentity{Revision: 0, HandleDigest: [sha256.Size]byte{}}
	cur, err := s.read(ctx, who.Plugin, id)
	if err != nil {
		return identity, false
	}
	defer cur.wipe()
	if cur.meta.status != CredentialReady {
		return identity, false
	}
	identity.Revision, identity.HandleDigest = cur.meta.revision, sha256.Sum256(cur.handle)
	return identity, true
}

// Reject marks the credential as needing attention if the lease with this handle and revision is still the current one, and
// does nothing otherwise. It keeps nothing of the handle. When the store made the change and owes its last steps the answer is
// ErrCredentialCommitIncomplete, and the credential is marked and its watchers are told all the same: the registry reports that to
// the plugin as a failure, and the plugin's report again finds the credential marked already, and is dropped.
func (s *StoredCredentials) Reject(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID, handle []byte, revision uint64,
) error {
	// A plugin's call is not a person's request: it never prompts (see CredentialRecords).
	ctx = keycustody.WithoutPrompts(ctx)
	var told CredentialChangedPayload
	defer s.tell(&told)
	view, err := s.records.OwnerView(ctx, who.Plugin)
	if err != nil {
		return rejectFailure(err)
	}
	if err = s.enter(ctx); err != nil {
		return rejectFailure(err)
	}
	defer s.leave()
	cur, err := s.load(ctx, view, id)
	if err != nil {
		return rejectFailure(err)
	}
	defer cur.wipe()
	if cur.meta.status != CredentialReady || cur.meta.revision != revision || !bytes.Equal(cur.handle, handle) {
		return nil
	}
	next := cur.meta
	next.revision++
	next.status = CredentialNeedsAttention
	err = s.write(ctx, view, id, next, cur.handle, fieldsOf(cur.material))
	if !made(err) {
		return leaseFailure(err)
	}
	s.publish(id, credential.Replacement{Revision: next.revision, Status: credential.StatusNeedsInteraction}, false)
	told = CredentialChangedPayload{PluginID: who.Plugin, CredentialID: id, Change: CredentialChangeNeedsAttention}
	return err
}

// Subscribe takes the credential's revision and status, and registers notify for each change after it, in one step. The store
// is read with no lock; the subscription is registered only if nothing was published since the read began, and the read is
// made again if something was, so that no change falls between the snapshot and the first notification. A change that was
// written before the read and published after the registration is not told: its revision is not greater than the snapshot's.
func (s *StoredCredentials) Subscribe(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID, notify func(credential.Replacement),
) (credential.Replacement, func(), error) {
	for {
		s.mu.Lock()
		published := s.seq
		s.mu.Unlock()
		cur, err := s.read(ctx, who.Plugin, id)
		if err != nil {
			return credential.Replacement{}, nil, leaseFailure(err)
		}
		snapshot := credential.Replacement{Revision: cur.meta.revision, Status: replacementStatus(cur.meta.status)}
		cur.wipe()
		w := &storedWatch{notify: notify, last: snapshot.Revision}
		s.mu.Lock()
		if s.seq == published {
			if s.watching[id] == nil {
				s.watching[id] = make(map[*storedWatch]struct{})
			}
			s.watching[id][w] = struct{}{}
			s.mu.Unlock()
			return snapshot, func() { s.unwatch(id, w) }, nil
		}
		s.mu.Unlock()
		if err = ctx.Err(); err != nil {
			return credential.Replacement{}, nil, err
		}
	}
}

// unwatch ends a subscription. It is idempotent, takes only mu and waits for nothing, so that it may be called by whoever
// ends the binding, with a notification of the subscription running or not: none is made after it returns.
func (s *StoredCredentials) unwatch(id credentialhost.CredentialID, w *storedWatch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.watching[id], w)
	if len(s.watching[id]) == 0 {
		delete(s.watching, id)
	}
}

// publish tells the watchers of a credential of a change that the store has, each of them only if its revision is greater than
// any it was told of, and counts it for the subscriptions that are being made. A final change ends the credential's watchers: the
// credential is gone, and an id is never made again. It is called by the writer that holds the gate, so that the changes of one
// credential are told in the order that they were made in, and with mu, which notify, which never blocks, may be called under.
func (s *StoredCredentials) publish(id credentialhost.CredentialID, next credential.Replacement, final bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	for w := range s.watching[id] {
		if next.Revision > w.last {
			w.last = next.Revision
			w.notify(next)
		}
	}
	if final {
		delete(s.watching, id)
	}
}

// publishGone tells the watchers of a credential whose record could not be decoded when it was deleted, so that the revision that it
// had is not known, that it is unbound, at the revision after the last that any of them was told of, and ends them. It is called by
// the writer that holds the gate, as publish is.
func (s *StoredCredentials) publishGone(id credentialhost.CredentialID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	s.goneLocked(id)
}

// publishAllGone tells the watchers of every credential that it is unbound, as publishGone does for one, once a reset of the store has
// erased every record: whatever a plugin watches was erased with the rest, and the revisions of what it watched are not known. It
// counts as one change for the subscriptions that are being made, so that one that read the store before the reset reads it again.
// It is called by the reset, which holds the gate.
func (s *StoredCredentials) publishAllGone() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	for id := range s.watching {
		s.goneLocked(id)
	}
}

// credentialWatcherFailed is the log line of a watcher whose notification panicked while it was told that its credential is gone; its
// field is a fixed reason. A bug in one watcher must not keep the others from being told, or the writer or the reset that told them
// from finishing, and the watcher is ended all the same: it is not told again.
const credentialWatcherFailed = "credential watcher failed while it was told that its credential is gone" //nolint:gosec // G101: the text of a log line, not a credential.

// goneLocked tells the watchers of the credential that it is unbound, at the revision after the last that any of them was told of, and
// ends them. The caller holds mu. A watcher is ended before it is told, and a notification that panics is logged and goes no further
// (tellGone): the others are told.
func (s *StoredCredentials) goneLocked(id credentialhost.CredentialID) {
	var last uint64
	for w := range s.watching[id] {
		last = max(last, w.last)
	}
	next := credential.Replacement{Revision: last + 1, Status: credential.StatusUnbound}
	watchers := s.watching[id]
	delete(s.watching, id)
	for w := range watchers {
		w.last = next.Revision
		s.tellGone(w, next)
	}
}

// tellGone calls the watcher's notify, and stops a panic of it: the watcher's own code is not this one's to trust, and what it does is
// to be told once.
func (s *StoredCredentials) tellGone(w *storedWatch, next credential.Replacement) {
	defer func() {
		if recover() != nil {
			s.records.logger.Warnw(context.Background(), credentialWatcherFailed, "reason", "panic")
		}
	}()
	w.notify(next)
}

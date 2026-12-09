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
// Whose credential. A stored credential is the host's, and every call is made for the plugin whose bind it is (credentialhost.Requester.Plugin)
// through a reference that the host minted for a binding of that plugin: the plugin never names a credential, and the id that the source
// is asked for is the one that the binding names. What makes the plugin allowed to read it is the grant, which a person gave when the binding
// was made (credential_grant.go), and the layers that keep a wrong credential from a plugin are the binding's admission when it is made,
// its admission again at every start (bindingsAdmitted), the references that the host mints for the admitted set only, and the check
// that the lease the source made is of a type that the slot takes (credentialRouter). An id that names no credential, or one that is
// not a stored credential's, is answered as an id that was never configured, which is also what an unknown id is.
//
// What a lease is. Lease reads the record and builds the lease from it: its type, the handle and the revision that it was
// written with, static expiry and the revocation class of a secret that was pasted (ttl-bound), and a copy of each field of the
// material. The SDK requires every lease to name an issuer, and a stored credential has none: it is the user's own, so the
// lease names the plugin that reads it and the issuer storedLeaseIssuer. The bind refuses a plugin that declares an issuer of that
// name (bindIssuerReserved), so that no lease which a plugin's own issuer makes can name it: what carries the name is a stored
// credential that the plugin is served. Every lease is a separate copy that the caller gives back with Release, which wipes it; Lease
// wipes everything else that it read, whatever it answers.
//
// What the lease source answers, by the state of the credential and of the store:
//
//	a ready credential        Lease: its lease. Current: its revision and the digest of its handle. Subscribe: its revision, ACTIVE
//	a credential that the grant's target rejected, until the material is replaced, the credential is deleted, the binding changes,
//	the plugin's bind ends or the host restarts
//	                          Lease: ErrSignInRequired for that grant alone. Current: no lease. Subscribe: its revision, NEEDS_INTERACTION
//	no such credential, an id that cannot be one, or a store with no records
//	                          Lease, Subscribe: ErrNotConfigured. Current: no lease. Reject: nothing to do
//	a record that is damaged or of another layout
//	                          Lease, Subscribe: an internal failure. Current: no lease
//	the store is locked because the key custody is locked or denies access
//	                          Lease, Subscribe: ErrSignInRequired, because the user can end that. Current: no lease
//	the store is locked in any other way (no custody, the key is missing, another kind of custody, a damaged file or one of
//	another version), the list of erasures owed cannot be relied on, or the file system failed
//	                          Lease, Subscribe: an internal failure, because nothing a plugin or a sign-in can do ends it
//	an erasure that an uninstall left owed, which could not be settled
//	                          Lease, Subscribe: ErrNotConfigured, because what is in the store is what the uninstalled plugin
//	                          left, which this installation never owns. Current: no lease. Reject: nothing to do
//	the context of the call ended
//	                          its own class
//
// Reject. The plugin reports that the target rejected the lease with this handle and revision. It acts only if that lease is
// still the one that the grant is served, which it decides under the writers' gate: a report of an older revision, of another handle,
// of a credential that was deleted and of a grant that is rejected already is dropped. A report that is acted on stops that grant: the
// credential is not marked, not deleted and not served to that grant again, and the host does not refresh it, until the user replaces its
// material or binds the slot again: a rejection cannot loop. It is the grant that stops (the plugin, the connection and the slot) and not the
// credential: what another plugin's server, or this plugin's other connections, make of the same credential is theirs, so that no plugin can
// park a credential for the others. What is remembered of a rejection is in memory, and the revision that a grant is served and told is the
// credential's plus the number of times that this run has rejected the grant (grantState), so that the notification of the rejection is
// greater than the lease that was served, as the SDK requires, and a replacement afterwards is greater than that.
//
// Subscribe. A watcher is given the revision and the status that its grant is served, and then, in the order of the revisions, each change:
// the material replaced (ACTIVE), its own grant rejected (NEEDS_INTERACTION) and the credential deleted (UNBOUND, after which nothing more is
// sent). A notification carries a revision greater than every one before it, and is made only once the store has the write that it reports.
//
// No dialog. A plugin's call is not something that a person asked of the credentials, so every read that is made for a plugin
// (Lease, Current, the snapshot of Subscribe, and what Reject reads) runs under keycustody.WithoutPrompts: a keychain that
// would have to ask the user for the key, because it is locked or does not admit this program, is a custody that is locked here,
// which a plugin is told as ErrSignInRequired. The user ends it from the credentials page, where a dialog may be raised
// (CredentialRecords).

// storedLeaseIssuer is the name of the issuer that a lease of a stored credential gives, under the plugin's own ID. It is the one
// place that the name is defined: the bind refuses a plugin that declares an issuer under it (declaresReservedIssuer).
const storedLeaseIssuer = "stored"

// errStoredInternal is what the lease source answers when it can say nothing that a plugin could act on. It is a fixed
// sentence, which the registry reduces to an internal failure.
var errStoredInternal = errors.New("plugin: a stored credential cannot be served")

// grantWho names a grant for what a rejection is remembered by: the plugin that reads the credential and the connection and the slot that
// it reads it through. The read that an issuer plugin makes of an input of its operation (Requester.Input) has no connection, and is the
// plugin and the name of the input.
type grantWho struct {
	plugin     string
	connection string
	slot       string
}

// whoOf is the grant that a call is made for.
func whoOf(requester credentialhost.Requester) grantWho {
	return grantWho{plugin: requester.Plugin, connection: requester.Connection, slot: requester.Slot}
}

// grantState is what this run remembers of a grant of a credential that a target rejected. It is memory only, and none of it is secret.
type grantState struct {
	// skew is how many times this run has rejected the grant: the revision that it is served and told is the credential's plus this. It only
	// grows (until the credential is deleted, or the plugin's bind ends), so that what a rejection tells is greater than what it was served
	// and what a replacement tells afterwards is greater than that.
	skew uint64
	// rejectedAt is the revision of the credential that the grant was last rejected at, and 0 when it is not rejected: a replacement ends the
	// rejection by making a revision above it, and by clearing it.
	rejectedAt uint64
}

// stateLocked is the grant's state, made when there is none. The caller holds mu.
func (s *StoredCredentials) stateLocked(id credentialhost.CredentialID, who grantWho) *grantState {
	if s.grants[id] == nil {
		s.grants[id] = make(map[grantWho]*grantState)
	}
	if s.grants[id][who] == nil {
		s.grants[id][who] = &grantState{skew: 0, rejectedAt: 0}
	}
	return s.grants[id][who]
}

// grantLocked says whether the grant is rejected at the revision of the credential, and the revision that the grant is served for it. The
// caller holds mu.
func (s *StoredCredentials) grantLocked(id credentialhost.CredentialID, who grantWho, revision uint64) (bool, uint64) {
	state := s.grants[id][who]
	if state == nil {
		return false, revision
	}
	return state.rejectedAt == revision, revision + state.skew
}

// skewLocked is how many times this run has rejected the grant. The caller holds mu.
func (s *StoredCredentials) skewLocked(id credentialhost.CredentialID, who grantWho) uint64 {
	if state := s.grants[id][who]; state != nil {
		return state.skew
	}
	return 0
}

// unreject ends the rejection of what the plugin's slot of the connection was served, whatever credential that was: the binding of the slot
// changed, which is a person's choice of what the slot is served from now on. The revisions that were told stay counted.
func (s *StoredCredentials) unreject(pluginID, connectionID, slot string) {
	who := grantWho{plugin: pluginID, connection: connectionID, slot: slot}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, grants := range s.grants {
		if state := grants[who]; state != nil {
			state.rejectedAt = 0
		}
	}
}

// Rejected says whether a grant of the plugin to the credential is one that a target rejected and that nothing has ended since: a replacement
// of the material, a new binding of the slot, or the end of the plugin's bind. The credential is the host's, and no plugin's rejection writes
// it, so this is what the page of the plugin lists it as needing attention by.
func (s *StoredCredentials) Rejected(pluginID string, id credentialhost.CredentialID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for who, state := range s.grants[id] {
		if who.plugin == pluginID && state.rejectedAt != 0 {
			return true
		}
	}
	return false
}

// RejectedByAny says whether a grant of any plugin to the credential is one that a target rejected and that nothing has ended since (Rejected),
// which is when the host-wide list tells the credential as needing attention.
func (s *StoredCredentials) RejectedByAny(id credentialhost.CredentialID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, state := range s.grants[id] {
		if state.rejectedAt != 0 {
			return true
		}
	}
	return false
}

// forgetGrants forgets what this run remembers of the plugin's grants: its bind ended (a stop, a reload, a crash, an uninstall), and what
// it reads next it reads through references of a bind that is new, whose revisions are counted from the start again.
func (s *StoredCredentials) forgetGrants(pluginID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, grants := range s.grants {
		for who := range grants {
			if who.plugin == pluginID {
				delete(grants, who)
			}
		}
		if len(grants) == 0 {
			delete(s.grants, id)
		}
	}
}

// absent says whether a failure of the store is that it holds no such credential, or that the id cannot be one.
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

// read returns the stored credential that the id names, which the caller wipes. Whatever the door or the store answers with is returned as
// it is, for leaseFailure to classify.
func (s *StoredCredentials) read(ctx context.Context, id credentialhost.CredentialID) (*storedCredential, error) {
	// A plugin's call is not a person's request: it never prompts, and a keychain that would have is a custody that is locked (see CredentialRecords).
	ctx = keycustody.WithoutPrompts(ctx)
	view, err := s.records.HostView(ctx)
	if err != nil {
		return nil, err
	}
	return s.load(ctx, view, id)
}

// lease builds the lease of the credential for the plugin that reads it, at the revision that the grant is served. Nothing of it is shared
// with the record: the handle and every field of the material are copies, which Release wipes.
func (c *storedCredential) lease(pluginID string, revision uint64) credential.Lease {
	material := make(credential.Material, len(c.material))
	for name, value := range c.material {
		material[name] = bytes.Clone(value)
	}
	return credential.Lease{
		Type: c.meta.typeID, Issuer: credential.IssuerRef{Plugin: pluginID, Issuer: storedLeaseIssuer},
		Handle: bytes.Clone(c.handle), Revision: revision, Expiry: credential.Static(), RenewAfter: time.Time{},
		Renewable: false, MaxTTL: 0, Revocation: credential.TTLBound, ParentLeases: nil, Material: material,
	}
}

// Lease returns the credential's current lease, which is a copy that Release wipes. A grant that a target rejected is not served.
func (s *StoredCredentials) Lease(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID,
) (credential.Lease, error) {
	cur, err := s.read(ctx, id)
	if err != nil {
		return credential.Lease{}, leaseFailure(err)
	}
	defer cur.wipe()
	s.mu.Lock()
	rejected, revision := s.grantLocked(id, whoOf(who), cur.meta.revision)
	s.mu.Unlock()
	if rejected {
		return credential.Lease{}, credentialhost.ErrSignInRequired
	}
	return cur.lease(who.Plugin, revision), nil
}

// Release wipes a lease that Lease returned: the lease is a copy, so that nothing else holds its bytes.
func (*StoredCredentials) Release(lease credential.Lease) { lease.Wipe() }

// Current says which lease is the current one, without making any: a credential that the grant's target rejected, one that is not there
// and a store that cannot be read have none.
func (s *StoredCredentials) Current(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID,
) (credentialhost.LeaseIdentity, bool) {
	identity := credentialhost.LeaseIdentity{Revision: 0, HandleDigest: [sha256.Size]byte{}}
	cur, err := s.read(ctx, id)
	if err != nil {
		return identity, false
	}
	defer cur.wipe()
	s.mu.Lock()
	rejected, revision := s.grantLocked(id, whoOf(who), cur.meta.revision)
	s.mu.Unlock()
	if rejected {
		return identity, false
	}
	identity.Revision, identity.HandleDigest = revision, sha256.Sum256(cur.handle)
	return identity, true
}

// Reject stops the grant if the lease with this handle and revision is still the one that it is served, and does nothing otherwise. It
// keeps nothing of the handle. Only the grant that reported it is affected, and nothing is written: the credential stays as it is for every other
// plugin and every other connection, and the grant's watchers are told that it needs a sign-in, at the revision of its own that the
// rejection makes. The windows are told that where the lease of the plugin's credential stands has changed (observeRejections).
func (s *StoredCredentials) Reject(
	ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID, handle []byte, revision uint64,
) error {
	// A plugin's call is not a person's request: it never prompts (see CredentialRecords).
	ctx = keycustody.WithoutPrompts(ctx)
	view, err := s.records.HostView(ctx)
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
	grant := whoOf(who)
	s.mu.Lock()
	rejected, served := s.grantLocked(id, grant, cur.meta.revision)
	if rejected || served != revision || !bytes.Equal(cur.handle, handle) {
		s.mu.Unlock()
		return nil
	}
	state := s.stateLocked(id, grant)
	state.rejectedAt = cur.meta.revision
	state.skew++
	s.seq++
	s.publishRejectedLocked(id, grant, cur.meta.revision+state.skew)
	told := s.rejected
	s.mu.Unlock()
	if told != nil {
		told(who.Plugin, id)
	}
	return nil
}

// Subscribe takes the revision and status that the grant is served, and registers notify for each change after it, in one step. The store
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
		cur, err := s.read(ctx, id)
		if err != nil {
			return credential.Replacement{}, nil, leaseFailure(err)
		}
		revision := cur.meta.revision
		cur.wipe()
		w := &storedWatch{who: whoOf(who), notify: notify, last: 0}
		s.mu.Lock()
		if s.seq == published {
			rejected, served := s.grantLocked(id, w.who, revision)
			snapshot := credential.Replacement{Revision: served, Status: credential.StatusActive}
			if rejected {
				snapshot.Status = credential.StatusNeedsInteraction
			}
			w.last = served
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

// tellLocked tells a watcher of a change at the revision, if it is greater than any it was told of. The caller holds mu, which notify, which
// never blocks, may be called under.
func tellLocked(w *storedWatch, revision uint64, status credential.ReplacementStatus) {
	if revision > w.last {
		w.last = revision
		w.notify(credential.Replacement{Revision: revision, Status: status})
	}
}

// publishReplaced tells the watchers of a credential that its material was replaced, each at the revision that its grant is served
// (revision, plus the rejections of the grant), and ends every rejection of the credential: a person replaced what the target
// rejected, and every grant of it is served again. It counts as a change for the subscriptions that are being made. It is called by the
// writer that holds the gate, so that the changes of one credential are told in the order that they were made in.
func (s *StoredCredentials) publishReplaced(id credentialhost.CredentialID, revision uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	for _, state := range s.grants[id] {
		state.rejectedAt = 0
	}
	for w := range s.watching[id] {
		tellLocked(w, revision+s.skewLocked(id, w.who), credential.StatusActive)
	}
}

// publishRejectedLocked tells the watchers of the grant, and of no other, that it needs a sign-in, at the revision that the rejection made.
// The caller holds mu.
func (s *StoredCredentials) publishRejectedLocked(id credentialhost.CredentialID, who grantWho, revision uint64) {
	for w := range s.watching[id] {
		if w.who == who {
			tellLocked(w, revision, credential.StatusNeedsInteraction)
		}
	}
}

// publishDeleted tells the watchers of a credential that was deleted at revision that it is unbound, each at a revision above any that
// it was told, and ends them and what is remembered of the credential's grants: the credential is gone, and an id is never made again. It
// is called by the writer that holds the gate, as publishReplaced is.
func (s *StoredCredentials) publishDeleted(id credentialhost.CredentialID, revision uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	watchers := s.watching[id]
	delete(s.watching, id)
	delete(s.grants, id)
	for w := range watchers {
		tellLocked(w, max(revision+1, w.last+1), credential.StatusUnbound)
	}
}

// publishGone tells the watchers of a credential whose record could not be decoded when it was deleted, so that the revision that it
// had is not known, that it is unbound, at the revision after the last that any of them was told of, and ends them. It is called by
// the writer that holds the gate, as publishDeleted is.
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
	clear(s.grants)
}

// credentialWatcherFailed is the log line of a watcher whose notification panicked while it was told that its credential is gone; its
// field is a fixed reason. A bug in one watcher must not keep the others from being told, or the writer or the reset that told them
// from finishing, and the watcher is ended all the same: it is not told again.
const credentialWatcherFailed = "credential watcher failed while it was told that its credential is gone" //nolint:gosec // G101: the text of a log line, not a credential.

// goneLocked tells the watchers of the credential that it is unbound, at the revision after the last that any of them was told of, and
// ends them, with what is remembered of the credential's grants. The caller holds mu. A watcher is ended before it is told, and a
// notification that panics is logged and goes no further (tellGone): the others are told.
func (s *StoredCredentials) goneLocked(id credentialhost.CredentialID) {
	var last uint64
	for w := range s.watching[id] {
		last = max(last, w.last)
	}
	next := credential.Replacement{Revision: last + 1, Status: credential.StatusUnbound}
	watchers := s.watching[id]
	delete(s.watching, id)
	delete(s.grants, id)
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

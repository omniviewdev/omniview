package plugin

import (
	"context"

	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The state of the credential store as a user needs to be told it: whether a credential can be kept now and, when it cannot, a
// fixed reason and whether it ends by itself. It is read from what the records already hold, the store that this attempt has and the
// list of erasures owed, and from the kind of key custody that the host wired, which is what tells a build that has no keychain
// from one whose keychain did not answer (the store names both ErrNoCustody).
//
//	the store is Empty or Ready, and the host has a custody                       usable
//	the store is Empty, and the host has no custody (a build with no keychain)    no-custody, for a person: only another build ends it
//	the store is locked by a keychain that is locked or denies access             custody-locked, retry: the user unlocks it
//	the store is locked because no custody answered                               no-custody, retry when the host has one that did not answer
//	the key of the file is missing                                                key-missing, for a person
//	the file was keyed by another kind of custody                                 kind-mismatch, for a person
//	the file is damaged                                                           damaged, for a person
//	the file is of a format that this build does not know                         unsupported-version, for a person
//	the list of erasures owed cannot be relied on                                 owed-list-unreadable, for a person
//	the store holds a credential that a plugin owns (an earlier form)             legacy-records, for a person: the reset ends it
//	no store could be had for this attempt                                        io or unavailable, retry
//
// Reading it creates nothing: a store that is Empty has no file, and one that is locked is opened again, as every attempt that needs
// a store opens it, and that creates no store file and no key (credentialstore.Open).

// status says whether credentials can be kept now, and the number of the read: the reads that could tell are numbered in the order in
// which the store was looked at, so that a caller that tells what it read can tell which of two reads is the later. It answers false
// when the caller's context ended before it could tell, which is no answer and not a state of the store: that includes the wait for
// the records' lock, which a reset holds for the whole of its length.
func (c *CredentialRecords) status(ctx context.Context) (CredentialStoreStatus, uint64, bool) {
	// Not a person's request: it never prompts (see CredentialRecords).
	ctx = keycustody.WithoutPrompts(ctx)
	if err := c.mu.enter(ctx); err != nil {
		return CredentialStoreStatus{Usable: false, Reason: "", Recovery: "", Advice: "", Unrevoked: 0, UnrevokedUntil: nil, Unrevocable: 0, UnrevocableUntil: nil}, 0, false
	}
	defer c.mu.leave()
	status, ok := c.statusLocked(ctx)
	if !ok {
		return status, 0, false
	}
	c.observed++
	return status, c.observed, true
}

// statusLocked is the state of the store as a status, with c.mu held.
func (c *CredentialRecords) statusLocked(ctx context.Context) (CredentialStoreStatus, bool) {
	if _, err := c.owed.read(); err != nil {
		return c.unusable(StoredReasonOwedListUnreadable), true
	}
	store, err := c.storeFor(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return CredentialStoreStatus{Usable: false, Reason: "", Recovery: "", Advice: "", Unrevoked: 0, UnrevokedUntil: nil, Unrevocable: 0, UnrevocableUntil: nil}, false
		}
		return c.unusableFor(err), true
	}
	switch store.State() {
	case credentialstore.Empty, credentialstore.Ready:
		if c.custody == keycustody.KindUnavailable {
			return c.unusable(StoredReasonNoCustody), true
		}
		if err = c.legacyLocked(ctx, store); err != nil {
			if ctx.Err() != nil {
				return CredentialStoreStatus{Usable: false, Reason: "", Recovery: "", Advice: "", Unrevoked: 0, UnrevokedUntil: nil, Unrevocable: 0, UnrevocableUntil: nil}, false
			}
			return c.unusableFor(err), true
		}
		return CredentialStoreStatus{Usable: true, Reason: "", Recovery: StoreRecoveryNone, Advice: "", Unrevoked: 0, UnrevokedUntil: nil, Unrevocable: 0, UnrevocableUntil: nil}, true
	case credentialstore.LockedNoCustody:
		return c.advised(StoredReasonNoCustody, store.Advice()), true
	case credentialstore.LockedCustodyLocked:
		return c.advised(StoredReasonCustodyLocked, store.Advice()), true
	case credentialstore.LockedKeyMissing:
		return c.advised(StoredReasonKeyMissing, store.Advice()), true
	case credentialstore.LockedKindMismatch:
		return c.advised(StoredReasonKindMismatch, store.Advice()), true
	case credentialstore.LockedDamaged:
		return c.advised(StoredReasonDamaged, store.Advice()), true
	case credentialstore.LockedUnsupportedVersion:
		return c.advised(StoredReasonUnsupportedVersion, store.Advice()), true
	}
	return c.unusable(StoredReasonUnavailable), true
}

// advised is unusable with what the keystore says is missing.
func (c *CredentialRecords) advised(reason StoredReason, advice string) CredentialStoreStatus {
	status := c.unusable(reason)
	status.Advice = advice
	return status
}

// unusableFor is the status of a store that could not be had or used for this attempt.
func (c *CredentialRecords) unusableFor(err error) CredentialStoreStatus {
	return c.advised(unavailableReason(err), keycustody.Advice(err))
}

// unusable is the status of a store that cannot be used for the reason, and whether that ends by itself: a keychain that is locked or
// that did not answer, and a file system that failed, may be tried again; the rest wait for a person, a build with no keychain
// included.
func (c *CredentialRecords) unusable(reason StoredReason) CredentialStoreStatus {
	recovery := StoreRecoveryUser
	switch {
	case reason == StoredReasonCustodyLocked, reason == StoredReasonIO, reason == StoredReasonUnavailable:
		recovery = StoreRecoveryRetry
	case reason == StoredReasonNoCustody && c.custody != keycustody.KindUnavailable:
		recovery = StoreRecoveryRetry
	}
	return CredentialStoreStatus{Usable: false, Reason: reason, Recovery: recovery, Advice: "", Unrevoked: 0, UnrevokedUntil: nil, Unrevocable: 0, UnrevocableUntil: nil}
}

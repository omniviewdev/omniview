package plugin

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The reset of the credential store (CredentialService.ResetCredentialStore): what a person does when the store cannot be used and
// nothing else ends it (the key is gone, the file was made under another kind of keychain, is damaged or is of a format that this
// build does not know, the list of erasures owed cannot be read), or when they want every credential gone. It erases every stored
// credential and every binding of every plugin, with the store's files and the files that the host keeps beside them, and leaves the
// host as a first run finds it: nothing stored, nothing bound, nothing owed. What the store does is credentialstore.Store.Reset's.
//
// What the host does, in this order:
//
//  0. It revokes the leases that issuers that revoke made, before anything is taken: every lease that a recipe made is ended and the issuer
//     is asked to revoke it, while the logins that it signs in with and the journal that records the leases still exist (settleAll), for
//     at most revokeResetBudget, and no recipe is issued meanwhile. What the issuers did not confirm by then is lost with the store: the
//     journal that records it is erased in step 2, and the reset says how many leases that is, and until when the last can be valid at its
//     service (CredentialStoreReset).
//  1. It takes the turn of the starts to read the records (credentialBinds.reading), then the gate of the writes, then
//     CredentialRecords.mu, then the store's own lock, as everything that reaches the records takes them. Nothing reads or writes a
//     record of any plugin while it runs: every write of a credential or a binding, the erase of an uninstall and the settlement of
//     an erasure that is owed wait for the gate or for mu; a read through the door (a lease, a list, the read of a connection's
//     bindings) waits for mu or for the store; and a write that was under way when it began is finished first, and erased with the
//     rest. Every one of those waits ends with the context of the waiter, which then holds nothing: the status, a lease, a list and a
//     change of a binding that wait behind a reset give up when their own deadline passes, whatever the reset is doing. A change of a
//     binding that wrote its record before the reset and has not reached the table yet (it waits for the registration of its
//     connection, or a goroutine of its own finishes it for a caller that gave up) is overtaken: the table was dropped, so that it
//     answers errBindingsMoved, and is made again from its start over the empty store (a set finds no credential, a clear changes
//     nothing). An erasure that an uninstall or the rollback of an installation decided to owe, over a store that only a person can
//     open, is overtaken in the same way: the reset counts itself once the store has erased everything (CredentialRecords.resets),
//     the list included, and what was decided before is put on the list only if no reset has been counted since (recordSince), so
//     that nothing of the world that was erased is written to a list after it.
//  2. The store erases its files, oldest first, and then the files that the host keeps beside them (hostStoreFiles), each with the
//     store's rule: overwritten with zeros, flushed and unlinked, the directory flushed. The list of erasures owed goes last, so
//     that a reset that fails never loses an obligation that a record is still held for: an owner stays on the list until the file
//     that holds its records is gone. Then the key, where the custody keeps it under the state root and for nothing else
//     (credentialstore.ResetKey says what became of it).
//  3. Once the store has begun, whatever it answered, the host forgets what it holds: the table of the bindings of every plugin
//     (credentialBinds.dropAll), and the watchers of every stored credential are told that it is unbound, at a greater revision, and
//     ended (StoredCredentials.publishAllGone). A watcher whose notification panics is logged with a fixed reason and ended all the
//     same, and the others are told. Part of the records may be gone when the store failed, so what the host holds is a cache that
//     the next start reads again. The service then tells the windows (EventCredentialStoreReset) and reads the status.
//
// What it does not do: it stops nothing. A connection that runs on a stored credential keeps the material that its plugin holds, and
// the set that was attached to it; once the reset has finished, its plugin's next lease of the credential answers that it is not
// configured, and the next start of the connection finds nothing bound to it. And it gives a build no keychain: where the host has none (keycustody.KindUnavailable)
// it erases what a store file or a list made elsewhere left, and the status afterwards is still that there is no keychain, so that
// the sentences that offer the reset there say that the build cannot store credentials, and not that they can be entered again
// (storedReasonWordsFor).
//
// Prompts. The reset is a person's request, but it needs no key to erase: it opens the store without prompts (keycustody.WithoutPrompts),
// so that a keychain that is locked or fails is no obstacle to the way out. A prompt can come only from the delete of a key that the
// custody keeps under the state root, which no keychain does (credentialstore.Store.Reset deletes no key of a shared custody).
//
// How long it holds things. The turn, the gate and mu are held for the length of the store's reset, bounded by the caller's context:
// the erase of the files, and the delete of a key where the custody keeps one. A caller that gives up while it waits for any of them
// holds nothing and changed nothing (the answer says it did not begin).
//
// What a failure leaves, by where it fails. The answer is the context's error, or the fixed code of the store (StoredReasonIO) for a
// failure of the file system, and began says whether the store began:
//
//	the turn, the gate or mu is not had before the caller's context ends     nothing changed, not begun; the same call can be made again
//	no store can be had for the attempt                                      nothing changed, not begun
//	the store fails or its context ends before it began                      nothing changed, not begun
//	the store fails after it began (a file that could not be erased)         the files that it erased are gone, oldest first, and the
//	                                                                          rest, the list of erasures owed among them, stay; the
//	                                                                          table and the watchers are forgotten; the store reads as it
//	                                                                          would if a person had removed those files by hand; the same
//	                                                                          call made again finishes
//	the key could not be deleted                                             the reset is done and nil: the key is an orphan that opens
//	                                                                          nothing that the host still holds, and a copy of the store
//	                                                                          file made elsewhere before the reset could still be opened
//	                                                                          with it (credentialstore.ResetKeyKept)
//
// A store whose key custody is a keychain that serves every state root of the user deletes no key at all
// (credentialstore.ResetKeyShared): what is left in the keychain is no record, and opens nothing that the host still holds; a copy of the
// store file made elsewhere before the reset could still be opened with it.
//
// A reset that began and did not finish keeps its store for the repeat (CredentialRecords.unfinished), which deletes through it the keys
// that the files it erased named. The handle is dropped when a reset finishes. A restart of the host in between loses it, and the key is
// then left in the custody: it opens nothing that the host still holds, and a copy of the store file made elsewhere before the reset
// could still be opened with it.

// ErrCredentialResetNotConfirmed refuses a reset that was not asked for by its name: nothing was erased. The service tells it with the
// code CREDENTIAL_RESET_NOT_CONFIRMED.
var ErrCredentialResetNotConfirmed = errors.New("plugin: the erasure of the credential store was not confirmed")

// The log lines of a reset; their fields are fixed codes, and never an id, a key or a path.
const (
	// credentialStoreReset is the line of a reset that finished. Its field "reason" is what became of the key: "none", "deleted",
	// "shared" or "kept" (credentialstore.ResetKey), the last two at the level of a warning because a key stays in a custody.
	credentialStoreReset = "credential store reset" //nolint:gosec // G101: the text of a log line, not a credential.
	// credentialStoreResetFailed is the line of a reset that did not finish. Its fields are whether the store began and a fixed reason:
	// the store's own (StoredReason), or "canceled" or "timeout" for a context that ended.
	credentialStoreResetFailed = "credential store reset did not finish" //nolint:gosec // G101: the text of a log line, not a credential.
)

// hostStoreFiles is the one list of the files that the host keeps in the state root for the credential store, beside the store's own,
// and that a reset of the store erases with it. Today it is the list of erasures owed, the list of the removals of bindings that are
// owed, and the files that their next versions are written to. A file that the host adds beside the store for what a store record is owed
// or tells (another list, a marker) is added here and nowhere else, or a reset leaves it behind. The names must be plain names in the
// state root, and none of the store's own.
func hostStoreFiles() []string {
	return []string{owedFile, owedTemp, unbindFile, unbindTemp}
}

// reset has the store erase everything, with nothing of the records read or written meanwhile (the doc above), and, once the store has
// begun, whatever it answered, calls forget with the gate and mu held, so that to a writer the erase of the records and the end of what
// the manager holds of them are one step. The answer is the store's: begun says whether anything may have changed. A reset that
// finished clears what the list of erasures owed knows of its file, which the store removed with the rest, and is counted
// (CredentialRecords.resets) before anything else can take mu: an erasure that was decided over the store as it was is owed no more. It
// also ends the removals of bindings that were owed (EndOwedBindingRemovals: the store removed their list with the rest, and none has a
// record left to remove) and makes the owners that hold a record of bindings none; one that began and did not finish makes them not
// known. A reset that began and did not finish keeps its store (CredentialRecords.unfinished) for the repeat, which deletes through it the
// keys that the files it erased named; a restart of the host in between loses that store, and the key stays in the custody (the doc above).
func (c *CredentialRecords) reset(ctx context.Context, forget func()) (credentialstore.ResetResult, error) {
	return c.resetReading(ctx, nil, forget)
}

// resetReading is reset for a caller that needs what the host's own records say before they are erased: once the reset has the gate and mu,
// and before it erases the first record, read is called with the host's records as the store lists them, which are none for a store that
// cannot be listed. Nothing else of the records is read or written between that and the erase.
func (c *CredentialRecords) resetReading(ctx context.Context, read func([]credentialstore.Summary), forget func()) (credentialstore.ResetResult, error) {
	refused := credentialstore.ResetResult{Begun: false, Key: ""}
	if err := c.enterWrites(ctx); err != nil {
		return refused, err
	}
	defer c.leaveWrites()
	if err := c.mu.enter(ctx); err != nil {
		return refused, err
	}
	defer c.mu.leave()
	store := c.unfinished
	if store == nil {
		opened, err := c.storeFor(keycustody.WithoutPrompts(ctx))
		if err != nil {
			return refused, err
		}
		store = opened
	}
	if read != nil {
		summaries, listed := store.ListWithDamaged(keycustody.WithoutPrompts(ctx), credentialstore.HostOwner, credentialstore.KindCredential)
		if listed != nil {
			summaries = nil
		}
		read(summaries)
	}
	result, err := store.Reset(ctx, hostStoreFiles()...)
	if err == nil || result.Begun {
		defer c.noteChange()
	}
	switch {
	case err == nil:
		c.unfinished = nil
		c.resets.Add(1)
	case result.Begun:
		c.unfinished = store
	}
	if result.Begun {
		// What the store held is gone, or going: it is looked at again at its next use (legacyLocked).
		c.legacyClean = false
		forget()
		c.forgetBindingOwners(err == nil)
	}
	if err == nil {
		// The store removed the list of the removals owed with its files: this forgets what was kept in memory, and none has a record left.
		_ = c.EndOwedBindingRemovals()
	}
	switch {
	case err != nil:
		c.logger.Warnw(ctx, credentialStoreResetFailed, "begun", result.Begun, "reason", resetFailureReason(err))
	case result.Key == credentialstore.ResetKeyShared || result.Key == credentialstore.ResetKeyKept:
		c.owed.unsynced = false
		c.logger.Warnw(ctx, credentialStoreReset, "reason", string(result.Key))
	default:
		c.owed.unsynced = false
		c.logger.Infow(ctx, credentialStoreReset, "reason", string(result.Key))
	}
	return result, err
}

// resetFailureReason is the fixed code that the line of a reset that did not finish gives for its failure.
func resetFailureReason(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	return string(unavailableReason(err))
}

// CredentialStoreReset is what the reset of the credential store did, besides the answer of the store. Began says whether the store began,
// which is whether anything may have changed. Unrevoked is how many leases of issuers that revoke the host could not confirm revoked before
// the journal that records them was erased with the store, and UnrevokedUntil the latest instant that one of them can be valid at its
// service, and the zero time when none is known: they are not recorded any more, and nothing asks the issuer to revoke them. Unrevocable and
// UnrevocableUntil say the same of the leases that could never be revoked, which Unrevoked does not count since nobody was to revoke them: the
// issuer states that it cannot revoke them, or the host gave up on them. They can be valid until they expire all the same, and the reset says
// them so that a count of none is not read as none that stays valid. They are counted from the journal, which a store that cannot be read does
// not give. All are zero when the store did not begin.
type CredentialStoreReset struct {
	Began            bool
	Unrevoked        int
	UnrevokedUntil   time.Time
	Unrevocable      int
	UnrevocableUntil time.Time
}

// ResetCredentialStore erases every stored credential and every binding of every plugin, and says whether the store began, which is
// whether anything may have changed: the service tells the windows then, whatever the answer is (the doc above says what a failure
// leaves). The first turn is the starts', which wait for their own contexts, so that no start reads a plugin's bindings meanwhile.
// It answers what the records answer: the context's error, and the store's fixed codes as CredentialsUnavailableError.
func (pm *pluginManager) ResetCredentialStore(ctx context.Context) (CredentialStoreReset, error) {
	b := &pm.credentialBinds
	stored := b.stored
	if stored == nil {
		return CredentialStoreReset{}, &CredentialsUnavailableError{Reason: StoredReasonUnavailable, Advice: ""}
	}
	if b.issued != nil {
		// What is live or owed to be revoked signs in with credentials that the reset erases: it is ended and asked before the reset takes
		// the turn, and no recipe is issued until the reset is over.
		open := b.issued.settleAll(ctx)
		defer open()
	}
	if err := b.reading.enter(ctx); err != nil {
		return CredentialStoreReset{}, storedFailure(err)
	}
	defer b.reading.leave()
	var left CredentialStoreReset
	var journaled leaseTally
	result, err := stored.records.resetReading(ctx, func(host []credentialstore.Summary) {
		if b.issued != nil {
			// The leases that the journal records as ones that could never be revoked go with it: they are counted while it is there.
			journaled = b.issued.givenUpIn(host)
		}
	}, func() {
		b.dropAll()
		stored.publishAllGone()
		if b.issued != nil {
			// What the engine still owes is lost with the journal that the store has just erased: it is counted before the cache lets go of
			// what it holds.
			owed, gaveUp := b.issued.unconfirmed()
			gaveUp.merge(journaled)
			left.Unrevoked, left.UnrevokedUntil = owed.count, owed.until
			left.Unrevocable, left.UnrevocableUntil = gaveUp.count, gaveUp.until
			b.issued.forgetAll()
		}
	})
	left.Began = result.Begun
	if err != nil {
		return left, storedFailure(err)
	}
	return left, nil
}

package plugin

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// The removals of bindings that a removed connection leaves owed.
//
// The bindings of a connection follow its ID (credential_binding_records.go), and an ID is used again: a plugin may name a connection
// after the context of a file that it reads. The bindings of a connection that is removed are removed with it, and a connection that
// is created under the same ID starts with none. The removal of the record is the store's, and the store cannot always be read when a
// connection is removed: a keychain that is locked is a store that cannot be read, nothing that no person asked for lets the keychain
// prompt, and a keychain dialog that a person's request raised for any plugin holds the credential records for as long as it is open.
// So the removal of the record is owed, as the erasure of a removed plugin's records is, until it is made:
//
//   - It is written down first, durably and with no use of the store: a list in the state root, beside the list of erasures that are
//     owed, with one line for each record, in the form of that list (credential_owed.go; the first line says what this list is and
//     which version of it). A line holds the plugin and the id of the record, which is a digest of the plugin and the connection
//     (bindingRecordID), so that no connection ID is in the clear. Nothing is written for a plugin that does not declare the
//     credential capability (it has no binding), for a store that has no file (it has no record), nor for a connection that the host
//     knows to be bound to nothing and that no change is binding, so that the file is there while a removal is owed and not otherwise,
//     and a host that never bound anything never has one.
//   - It is made later and never by the removal of the connection, which waits for no store: when the host starts (settleOwed), before
//     any read or write of the plugin's records of bindings (settled), which is every read of the table that a start reads, every
//     change of a binding and every listing of them, and before a start of a connection that was removed in this run. A start of such
//     a connection is refused, as one is for a store that cannot be read, while the removal cannot be made: a connection that is created
//     under the ID is never started on what the removed one was bound to, and a binding that a person sets for it never merges with it.
//   - It ends when the store has removed the record, when the plugin's records are erased (an uninstall, the rollback of an
//     installation, the settlement of an erasure that was owed), and when the store is reset (EndOwedBindingRemovals). An entry that
//     is left on the list after the record is gone (the host died between the two, or the list could not be rewritten) is a
//     duplicate: the next settlement finds no record and takes it off, and nothing reads or writes the plugin's bindings before that,
//     so that it can never remove a binding that a later connection of the same ID made.
//
// Locks. The list has a lock of its own, unbindMu, which is a leaf: whoever holds it waits for a disk and for nothing else, and takes no
// other lock, makes no call of the store or of the key custody, and logs nothing, while it does. The removal of a connection
// (pluginManager.forgetBinding) tries the writers' lock of the connection (bindingLocks) without waiting. With it, it reads the table and
// the owners that hold a record (knowsNoBindings) once, no change of the connection being able to alter either meanwhile, and when there
// is something to remove it writes the removal down (unbindMu) and takes the table's entry out under the connection's registration
// (credentialBinds.mu, a leaf, and the registration, under which nothing calls the store). When a person's change of the connection
// holds the writers' lock, which it may across a keychain dialog, the removal is written down before it waits for the lock, so that it is
// on the disk whatever the person does, and again once it has the lock if there is something to remove. It takes neither
// CredentialRecords.mu nor the gate of the writes nor the turn that the starts take to read the records (credentialBinds.reading), and
// calls neither the store, nor the custody, nor the plugin: no dialog of a person holds anything that it waits for, but the connection's
// own change. A settlement, which a start (the turn), a person's write (the gate) or the host's start makes, takes CredentialRecords.mu
// and then the store, and unbindMu only briefly in between: to read what is owed, and to take what was removed off the list, never
// across a call of the store. So no cycle closes: the order is turn or gate, then mu, then the store, then unbindMu, then nothing; and the
// writers' lock, then unbindMu, then nothing.
//
// What is not closed. (1) The controller commits the removal of a connection before it lets go of the profile lock and calls the host
// (resource: changeConnectionProfile), so a host that dies between the commit and the write of the list never owes the removal, and a
// connection created under the ID later starts with what the removed one was bound to. The window is the controller's own tail after the
// commit (publishing the connections, removing what the profile held on the disk, letting go of its locks) and one write of the list: it
// holds no wait for the store, a keychain or a person. Closing it takes the removal recorded before the controller commits it, which is a
// change of the controller. (2) A change of the same connection that is under way when the removal comes holds the connection's writers'
// lock until its binding is in the table, which includes its wait for the connection's registration. Its own settlement may take the
// removal's entry off the list before it commits its record, and the removal writes itself down again only once it has the lock: a host
// that dies after that commit and before that second write leaves a record of the removed connection with nothing owed for it. The window
// runs from that commit through the change's wait for the registration and the update of the table to the removal's write; it holds no
// wait for the store, a keychain or a person, and it is not as short as one write of a file. Closing it takes the removal's entry kept on
// the list against that settlement. A removal that could not be written down (the list cannot be written, is full, or cannot be relied
// on) is kept in memory for this run and logged by a fixed reason: it is made, and refuses a start of its ID, as one that is on the list
// is, and it is lost if the host dies before the list can be written and before the store can be read.
//
// A list that cannot be relied on (damaged, cut short, of another version, not a plain private file, not known to be on the disk, or a
// change of it that could not be made) is ErrRemovalListUnusable, and is never repaired, replaced or removed by the host: what it owed is
// not known, and a binding that a removed connection left would be inherited by the next connection of its ID. It refuses the reads and
// writes of the records of bindings of every plugin, which are a start's read of a plugin's bindings, a change of a binding and the
// listing of them, and no other: credentials and their leases, the uninstall, and a start whose plugin's bindings were read are not held
// up by it. What ends it is the reset of the credential store, which erases every record and so has nothing left to remove
// (EndOwedBindingRemovals).
const (
	// unbindFile is the name of the list, in the state root. It does not begin with the name of the list of erasures that are owed,
	// whose temporary file a test looks for by that prefix.
	unbindFile = "credentials.unbind"
	// unbindTemp is where the next list is written before it is renamed over the list.
	unbindTemp = unbindFile + ".new"
	// unbindHeader is the first line of the list: what the file is, and the version of its form. A host that does not know the version
	// cannot tell what is owed, and takes the list for unreadable.
	unbindHeader = "omniview-credentials-unbind 1\n"
	// maxUnbind is the most records a list names. The store holds at most credentialstore.MaxRecords.
	maxUnbind = credentialstore.MaxRecords
	// unbindIDLength is the length of the id of a record of bindings: bindingIDPrefix, and bindingIDBytes of the digest in hex.
	unbindIDLength = len(bindingIDPrefix) + 2*bindingIDBytes
	// maxUnbindBytes is the size of the longest list there is: maxUnbind lines, each of the longest owner, a space and an id.
	maxUnbindBytes = len(unbindHeader) + maxUnbind*(credentialstore.MaxOwnerBytes+1+unbindIDLength+1) + len(owedDigestLabel) + owedDigestHex + 1

	// storeFileName is the name of the credential store's file in the state root (internal/credentialstore): where every record is
	// kept, so that a state root without it holds none. A test pins it to the store's own.
	storeFileName = "credentials.store"

	// bindingRemovalNotRecorded is the log line of a removal of the bindings of a removed connection that could not be put on the list;
	// its fields are the plugin's ID and a fixed reason code: owedReasonRemovalListUnusable or owedReasonNotRecorded.
	bindingRemovalNotRecorded = "removal of the bindings of a removed connection could not be recorded; it is kept for this run"
	// removalsNotSettledAtStart is the log line of a start of the host that could not settle the removals that were owed; its fields are
	// a fixed reason code (owedReasonRemovalListUnusable or owedReasonSettleFailed) and the class of the error.
	removalsNotSettledAtStart = "owed removals of credential bindings could not be settled at startup"
	// owedReasonRemovalListUnusable is the fixed reason of a list of removals that cannot be relied on.
	owedReasonRemovalListUnusable = "removal-list-unusable"
)

// ErrRemovalListUnusable refuses the reads and writes of the records of bindings of every plugin: the list of the removals of bindings
// that are owed cannot be relied on (it cannot be read, is not the form that the host writes, or what it says is not known to be on the
// disk), or a change of it could not be made, so that what is owed is not known. It refuses no other record: the credentials can be read
// and saved.
var ErrRemovalListUnusable = errors.New("plugin: the list of removals owed for credential bindings cannot be used")

// unbindForm is the form of the list of the records of bindings that are owed a removal.
func unbindForm() listForm {
	return listForm{
		file: unbindFile, temp: unbindTemp, header: unbindHeader, valid: validUnbindEntry, max: maxUnbind, maxBytes: maxUnbindBytes,
		unreadable: ErrRemovalListUnusable,
	}
}

// unbindEntry is the line of the list for the record of the owner's bindings that the id names.
func unbindEntry(owner, id string) string { return owner + " " + id }

// unbindIDOf is the id on an entry of the owner's, and says whether the entry is the owner's.
func unbindIDOf(entry, owner string) (string, bool) { return strings.CutPrefix(entry, owner+" ") }

// validUnbindEntry says whether the line can be on the list: an owner, a space and the id of a record of bindings. A line of another
// kind is not one that the host writes.
func validUnbindEntry(entry string) bool {
	owner, id, found := strings.Cut(entry, " ")
	return found && validOwedOwner(owner) && validBindingRecordID(id)
}

// validBindingRecordID says whether id is one that bindingRecordID makes: its prefix and the digest, in lower case.
func validBindingRecordID(id string) bool {
	digest, found := strings.CutPrefix(id, bindingIDPrefix)
	if !found || len(digest) != 2*bindingIDBytes {
		return false
	}
	for i := range len(digest) {
		c := digest[i]
		if isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'); !isHex {
			return false
		}
	}
	return true
}

// isBindingID says whether id names a record of bindings: the id of a credential never begins so.
func isBindingID(id string) bool { return strings.HasPrefix(id, bindingIDPrefix) }

// listsBindings says whether a list of the records of a kind has records of bindings in it: an empty kind matches every kind.
func listsBindings(kind credentialstore.Kind) bool {
	return kind == "" || kind == credentialstore.KindBinding
}

// recordRemoved says whether a removal of a record that failed with err left the record gone: it is not there, or the store has the
// removal and owes its last steps.
func recordRemoved(err error) bool {
	return err == nil || errors.Is(err, credentialstore.ErrNotFound) || errors.Is(err, credentialstore.ErrCommitIncomplete)
}

// unusable is err, as the failure of a list of removals that cannot be used: a change of the list that could not be made says that the
// list is not known to be what it was.
func unusable(err error) error {
	if err == nil || errors.Is(err, ErrRemovalListUnusable) {
		return err
	}
	return errors.Join(ErrRemovalListUnusable, err)
}

// refusalReason is the fixed code that the log gives for a failure that refused or held up a use of the bindings: the reason that the
// store could not be used for, or the one of a list of removals that cannot be used, which is not a reason of the store.
func refusalReason(err error) string {
	if errors.Is(err, ErrRemovalListUnusable) {
		return owedReasonRemovalListUnusable
	}
	return string(unavailableReason(err))
}

// unbindList is the list of the removals that are owed, over the state root of the list of erasures that are owed, which it makes when it
// is first asked for. Caller holds unbindMu.
func (c *CredentialRecords) unbindList() *owedList {
	if !c.unbind.bindings {
		c.unbind = owedList{root: c.owed.root, fault: nil, unsynced: false, bindings: true}
	}
	return &c.unbind
}

// The names that the store keeps its records under in the state root (internal/credentialstore, files.go): its file, and the two that its
// rewrite puts beside it. A rewrite replaces the file by renames, so that for a moment the store's own name is absent and one of the
// others holds the records.
const (
	storeNewFileName = storeFileName + ".new"
	storeOldFileName = storeFileName + ".old"
)

// storeMayHoldRecords says whether the credential store may hold a record: any of its names exists in the state root. It holds none only
// when none of them does; any of them present, or an answer other than that one does not exist, is not known, and says yes. It looks at
// the state root and opens none of them, and asks nothing of the store, the key custody or a person, so that it never waits for one.
func (c *CredentialRecords) storeMayHoldRecords() bool {
	for _, name := range []string{storeFileName, storeNewFileName, storeOldFileName} {
		if _, err := c.owed.root.Stat(name); !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

// knowsNoBindings says whether the host knows that the owner holds no record of bindings, which it needs to tell that the removal of one of
// the owner's connections has nothing to remove, and which it tells with no read of the store, so that it waits for nothing that a person
// holds. When it does not know it says no, and the removal is written down. Whether the plugin declares the credential capability now is
// no part of it: a version of a plugin that dropped the capability keeps the records of the one before, and a connection that is created
// under a removed one's ID when a later version declares it again would find them.
//
//	the store has no file                                           known: nothing is stored
//	the owners that hold a record were learned, not this one         known: it holds none
//	the owners were learned, and this one is among them              not known: it may hold a record of any of its connections
//	the listing at the start of the host could not be made           not known, for any owner (a store that cannot be read says nothing)
//
// The owners are learned from one listing of the records of bindings when the host starts (learnBindingOwners), and the set is kept
// current by every write of a binding (noteBindingOwner, before the write), by the end of an owner's records (endUnbinds: an uninstall,
// the rollback of an installation, a settled erasure) and by the reset of the store (forgetBindingOwners).
func (c *CredentialRecords) knowsNoBindings(owner string) bool {
	if !c.storeMayHoldRecords() {
		return true
	}
	c.unbindMu.Lock()
	defer c.unbindMu.Unlock()
	if !c.holdsKnown {
		return false
	}
	_, holds := c.holds[owner]
	return !holds
}

// noteBindingOwner says that the owner is about to hold a record of bindings. It is called before the write, so that the set of owners
// is never short of one whose record is in the store.
func (c *CredentialRecords) noteBindingOwner(owner string) {
	c.unbindMu.Lock()
	defer c.unbindMu.Unlock()
	if c.holds == nil {
		c.holds = make(map[string]struct{})
	}
	c.holds[owner] = struct{}{}
}

// forgetBindingOwners is what a reset of the credential store makes of the owners that hold a record of bindings: when it finished every
// record is gone, and that none is held is known; when it began and did not finish, what is left is not known.
func (c *CredentialRecords) forgetBindingOwners(finished bool) {
	c.unbindMu.Lock()
	defer c.unbindMu.Unlock()
	c.holds = nil
	c.holdsKnown = finished
}

// oweRemoval writes down that the record of the owner's bindings that the id names is to be removed, so that neither a crash nor a store
// that cannot be read loses the removal, and says whether a removal is owed: a store with no file has no record to remove, and nothing is
// written for it. It uses only the list and the state root, so that it waits for nothing that a person holds. A removal that cannot be
// written down is kept in memory for this run, and the host logs a fixed reason, once; it is owed all the same.
func (c *CredentialRecords) oweRemoval(ctx context.Context, owner, id string) bool {
	if !c.storeMayHoldRecords() {
		return false
	}
	if reason, loggable := c.writeDownRemoval(owner, id); loggable {
		c.logger.Warnw(ctx, bindingRemovalNotRecorded, "pluginID", owner, "reason", reason)
	}
	return true
}

// writeDownRemoval puts the removal on the list, or keeps it in memory when the list cannot take it. It answers the reason why it could
// not be written down and whether it is for the host to say so: it is not when the removal was kept already.
func (c *CredentialRecords) writeDownRemoval(owner, id string) (string, bool) {
	c.unbindMu.Lock()
	defer c.unbindMu.Unlock()
	entry := unbindEntry(owner, id)
	err := c.unbindList().add(entry)
	if err == nil {
		return "", false
	}
	_, kept := c.loose[entry]
	if c.loose == nil {
		c.loose = make(map[string]struct{})
	}
	c.loose[entry] = struct{}{}
	if errors.Is(err, ErrRemovalListUnusable) {
		return owedReasonRemovalListUnusable, !kept
	}
	return owedReasonNotRecorded, !kept
}

// removalsOf is the ids of the records of the owner's bindings that are owed a removal: the ones on the list, and the ones that could not
// be put on it, which it tries to put on it first. A list that cannot be relied on is ErrRemovalListUnusable.
func (c *CredentialRecords) removalsOf(owner string) ([]string, error) {
	c.unbindMu.Lock()
	defer c.unbindMu.Unlock()
	list := c.unbindList()
	for entry := range c.loose {
		if list.add(entry) == nil {
			delete(c.loose, entry)
		}
	}
	listed, err := list.read()
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, entry := range listed {
		if id, owed := unbindIDOf(entry, owner); owed {
			ids = append(ids, id)
		}
	}
	for entry := range c.loose {
		if id, owed := unbindIDOf(entry, owner); owed && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// removalOwedFor says whether the removal of the record of the owner's bindings that the id names is owed, which it can tell from the list
// and from what was kept in memory, and so without the store: a start that remembers a removal of its own connection asks it before it
// asks the store for anything. A list that cannot be relied on is ErrRemovalListUnusable.
func (c *CredentialRecords) removalOwedFor(owner, id string) (bool, error) {
	ids, err := c.removalsOf(owner)
	return slices.Contains(ids, id), err
}

// removalOwners is the owners that are owed the removal of a record of bindings, in order: the ones on the list, and the ones whose
// removal could not be put on it. A list that cannot be relied on is ErrRemovalListUnusable, with the owners that are known all the same.
func (c *CredentialRecords) removalOwners() ([]string, error) {
	c.unbindMu.Lock()
	defer c.unbindMu.Unlock()
	listed, err := c.unbindList().read()
	var owners []string
	for _, entry := range slices.Concat(listed, slices.Collect(maps.Keys(c.loose))) {
		owner, _, _ := strings.Cut(entry, " ")
		owners = append(owners, owner)
	}
	slices.Sort(owners)
	return slices.Compact(owners), err
}

// settleBindings makes the removals that the owner is owed, or answers why they cannot be made now: it is what the start of a connection
// of the owner's does before it goes on, when a connection was removed in this run.
func (c *CredentialRecords) settleBindings(ctx context.Context, owner string) error {
	_, err := c.settled(ctx, owner, true)
	return err
}

// settleUnbindsLocked removes the records of the owner's bindings that are owed a removal, and takes the ones that the store has removed
// off the list in one change, after all of them: a host that dies in between leaves duplicates, which are harmless. It answers what kept
// the store from the others, which stay owed. Caller holds mu, and not unbindMu: the list is taken only for what it is asked, and never
// across a call of the store.
func (c *CredentialRecords) settleUnbindsLocked(ctx context.Context, store recordStore, owner string) error {
	ids, err := c.removalsOf(owner)
	if err != nil || len(ids) == 0 {
		return unusable(err)
	}
	view := &OwnerRecords{records: c, owner: owner, kind: credentialstore.KindBinding}
	var errs []error
	var removed []string
	for _, id := range ids {
		err = view.deleteIn(ctx, store, id)
		// Only a removal that the store says it made: a read settles these, and one that is told of a failure would read again
		// at once, without end.
		if made(err) {
			c.noteChange()
		}
		if recordRemoved(err) {
			removed = append(removed, unbindEntry(owner, id))
			continue
		}
		errs = append(errs, err)
		if errors.Is(err, credentialstore.ErrLocked) {
			break
		}
	}
	if len(removed) != 0 {
		if err = c.dropUnbinds(removed); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// settleRemovalsLocked is settleUnbindsLocked for each of the owners, when the host starts: a store that cannot be read leaves the
// removals owed, and is not an error here. Caller holds mu.
func (c *CredentialRecords) settleRemovalsLocked(ctx context.Context, store recordStore, owners []string) error {
	var errs []error
	for _, owner := range owners {
		if err := c.settleUnbindsLocked(ctx, store, owner); err != nil && !errors.Is(err, credentialstore.ErrLocked) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// logRemovalsNotSettled says, by a fixed reason, that the host's start could not settle the removals that were owed.
func (c *CredentialRecords) logRemovalsNotSettled(ctx context.Context, err error) {
	reason := owedReasonSettleFailed
	if errors.Is(err, ErrRemovalListUnusable) {
		reason = owedReasonRemovalListUnusable
	}
	c.logger.Warnw(ctx, removalsNotSettledAtStart, "reason", reason, "errorClass", telemetryutil.ErrorClass(err))
}

// dropUnbinds takes the entries off the list and out of memory. A list that cannot be changed is ErrRemovalListUnusable.
func (c *CredentialRecords) dropUnbinds(entries []string) error {
	c.unbindMu.Lock()
	defer c.unbindMu.Unlock()
	for _, entry := range entries {
		delete(c.loose, entry)
	}
	return unusable(c.unbindList().removeIf(func(entry string) bool { return slices.Contains(entries, entry) }))
}

// endUnbinds takes every removal that the owner is owed off the list and out of memory, and the owner out of those that hold a record of
// bindings: its records were erased, and none is left to remove or to hold. An entry that cannot be taken off the list is a duplicate,
// which the next settlement finds no record for.
func (c *CredentialRecords) endUnbinds(owner string) {
	prefix := owner + " "
	c.unbindMu.Lock()
	defer c.unbindMu.Unlock()
	delete(c.holds, owner)
	for entry := range c.loose {
		if strings.HasPrefix(entry, prefix) {
			delete(c.loose, entry)
		}
	}
	_ = c.unbindList().removeIf(func(entry string) bool { return strings.HasPrefix(entry, prefix) })
}

// EndOwedBindingRemovals ends every removal of a record of bindings that is owed: the reset of the credential store (CredentialRecords.reset)
// calls it once credentialstore.Store.Reset has erased the store's files and the list with them (hostStoreFiles), so that no record is
// left to remove. It deletes the list if it is still there (a damaged one as well) and forgets what was kept in memory. It answers an
// error when the list could not be deleted, which leaves it as it was.
func (c *CredentialRecords) EndOwedBindingRemovals() error {
	c.unbindMu.Lock()
	defer c.unbindMu.Unlock()
	if err := c.unbindList().write(nil); err != nil {
		return err
	}
	c.unbind.unsynced = false
	clear(c.loose)
	return nil
}

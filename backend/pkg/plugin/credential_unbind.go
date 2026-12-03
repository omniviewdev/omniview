package plugin

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// The removals of bindings that a removed connection leaves owed.
//
// The bindings of a connection follow its ID (credential_binding_records.go), and an ID is used again: a plugin may name a connection
// after the context of a file that it reads. The bindings of a connection that is removed are removed with it, and a connection
// that is created under the same ID starts with none. The removal of the record is the store's, and the store cannot always be read at
// that moment (a keychain that is locked is a store that cannot be read, and nothing that no person asked for lets the keychain
// prompt), so what a removal could not do is owed, as the erasure of a removed plugin's records is, until it is done, and an
// obligation that is recorded is never lost:
//
//   - It is written down before the record is touched, durably and with no use of the store: a list in the state root, beside the
//     list of erasures that are owed, with one line for each record, in the form of that list (credential_owed.go; the first line says
//     what this list is and which version of it). A line holds the plugin and the id of the record, which is a digest of the plugin
//     and the connection (bindingRecordID), so that no connection ID is in the clear. Nothing is written for a store that has no
//     file, which has no record to remove, nor for a connection that the host knows to be bound to nothing, so that the file is there
//     while a removal is owed and not otherwise, and a host that never bound anything never has one.
//   - It is made as soon as the store can be read: when the host starts (settleOwed), and before any read or write of the plugin's
//     records of bindings (settled), which is every read of the table that a start reads, every change of a binding and every listing
//     of them. A start of a connection whose removal was owed in this run has it made first, and is refused, as one is for a store that
//     cannot be read, while it cannot be: a connection that is created under the ID is never started on what the removed one was
//     bound to, and a binding that a person sets for it never merges with it.
//   - It ends when the store has removed the record, when the plugin's records are erased (an uninstall, the rollback of an
//     installation, the settlement of an erasure that was owed), and when the store is reset (EndOwedBindingRemovals). An entry
//     that is left on the list after the record is gone (the host died between the two, or the list could not be rewritten) is a
//     duplicate: the next settlement finds no record and takes it off, and none is made before that, so that it can never remove a
//     binding that a later connection of the same ID made.
//
// What cannot be recorded (the list cannot be written, is full, or cannot be relied on) is kept in memory for this run, and the
// host logs a fixed reason. It is made, and refuses a start of the ID, as one that is on the list is, so that the binding is lost to
// the removed connection and not inherited by the next one. What is lost is an obligation that was never on the disk, if the host dies
// before the list can be written and before the store can be read. The same is lost by a host that dies after the controller has
// committed the removal of the connection and before oweRemoval has written it down: no wait for the keychain or for a person is in
// that window, and closing it takes the controller to record the removal before it commits it.
//
// A list that cannot be relied on (damaged, cut short, of another version, not a plain private file, or not known to be on the disk) is
// ErrOwedListUnreadable, and is never repaired, replaced or removed by the host. It refuses the reads and writes of the records of
// bindings of every plugin, which are a start's read of the plugin's bindings, a change of a binding and the listing of them, and no
// other: credentials and their leases, the uninstall, and a start whose plugin's bindings were read are not held up by it. The way out
// is the one that the list of erasures owed has: a person removes the file, which gives up the removals that it held, or resets the
// store, which has nothing left to remove (EndOwedBindingRemovals). The host has no reset yet, so until it has one the file is removed
// by hand.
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

	// bindingRemovalNotRecorded is the log line of a removal of the bindings of a removed connection that could not be put on the list;
	// its fields are the plugin's ID and a fixed reason code: owedReasonListUnreadable or owedReasonNotRecorded.
	bindingRemovalNotRecorded = "removal of the bindings of a removed connection could not be recorded; it is kept for this run"
)

// unbindForm is the form of the list of the records of bindings that are owed a removal.
func unbindForm() listForm {
	return listForm{
		file: unbindFile, temp: unbindTemp, header: unbindHeader, valid: validUnbindEntry, max: maxUnbind, maxBytes: maxUnbindBytes,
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

// unbindList is the list of the removals that are owed, over the state root of the list of erasures that are owed, which it makes when
// it is first asked for. Caller holds mu.
func (c *CredentialRecords) unbindList() *owedList {
	if !c.unbind.bindings {
		c.unbind = owedList{root: c.owed.root, fault: nil, unsynced: false, bindings: true}
	}
	return &c.unbind
}

// unbindsOfLocked is the ids of the records of the owner's bindings that are owed a removal: the ones on the list, and the ones that
// could not be put on it, which it tries to put on it first. A list that cannot be relied on is ErrOwedListUnreadable. Caller holds mu.
func (c *CredentialRecords) unbindsOfLocked(owner string) ([]string, error) {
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

// unbindOwnersLocked is the owners that are owed the removal of a record of bindings, in order: the ones on the list, and the ones whose
// removal could not be put on it. A list that cannot be relied on is ErrOwedListUnreadable, with the owners that are known all the
// same. Caller holds mu.
func (c *CredentialRecords) unbindOwnersLocked() ([]string, error) {
	listed, err := c.unbindList().read()
	var owners []string
	for _, entry := range slices.Concat(listed, slices.Collect(maps.Keys(c.loose))) {
		owner, _, _ := strings.Cut(entry, " ")
		owners = append(owners, owner)
	}
	slices.Sort(owners)
	return slices.Compact(owners), err
}

// oweRemoval writes down that the record of the owner's bindings that the id names is to be removed, so that neither a crash nor a
// store that cannot be read loses the removal, and says whether a removal is owed: a store with no file has no record to remove, and
// nothing is written for it. A removal that cannot be written down is kept in memory for this run, and the host logs a fixed reason; it
// is owed all the same.
func (c *CredentialRecords) oweRemoval(ctx context.Context, owner, id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if store, err := c.storeFor(ctx); err == nil && store.State() == credentialstore.Empty {
		return false
	}
	entry := unbindEntry(owner, id)
	err := c.unbindList().add(entry)
	if err == nil {
		return true
	}
	if c.loose == nil {
		c.loose = make(map[string]struct{})
	}
	c.loose[entry] = struct{}{}
	reason := owedReasonNotRecorded
	if errors.Is(err, ErrOwedListUnreadable) {
		reason = owedReasonListUnreadable
	}
	c.logger.Warnw(ctx, bindingRemovalNotRecorded, "pluginID", owner, "reason", reason)
	return true
}

// removeBinding removes the record of the owner's bindings that the id names, which oweRemoval wrote down, and takes the removal off the
// lists when the store has removed it. It answers what kept the store from it, and the removal stays owed.
func (c *CredentialRecords) removeBinding(ctx context.Context, owner, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	store, err := c.storeFor(ctx)
	if err != nil {
		return err
	}
	if err = (&OwnerRecords{records: c, owner: owner}).deleteIn(ctx, store, id); !recordRemoved(err) {
		return err
	}
	// An entry that cannot be taken off the list is a duplicate: the next settlement finds no record for it.
	_ = c.dropUnbindsLocked([]string{unbindEntry(owner, id)})
	return nil
}

// settleBindings makes the removals that the owner is owed, or answers why they cannot be made now: it is what the start of a connection
// of the owner's does before it goes on, when the connection was removed in this run.
func (c *CredentialRecords) settleBindings(ctx context.Context, owner string) error {
	_, err := c.settled(ctx, owner, true)
	return err
}

// settleUnbindsLocked removes the records of the owner's bindings that are owed a removal, and takes the ones that the store has removed
// off the list in one change, after all of them: a host that dies in between leaves duplicates, which are harmless. It answers what kept
// the store from the others, which stay owed. Caller holds mu.
func (c *CredentialRecords) settleUnbindsLocked(ctx context.Context, store recordStore, owner string) error {
	ids, err := c.unbindsOfLocked(owner)
	if err != nil || len(ids) == 0 {
		return err
	}
	view := &OwnerRecords{records: c, owner: owner}
	var errs []error
	var removed []string
	for _, id := range ids {
		err = view.deleteIn(ctx, store, id)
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
		if err = c.dropUnbindsLocked(removed); err != nil {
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

// dropUnbindsLocked takes the entries off the list and out of memory. Caller holds mu.
func (c *CredentialRecords) dropUnbindsLocked(entries []string) error {
	for _, entry := range entries {
		delete(c.loose, entry)
	}
	return c.unbindList().removeIf(func(entry string) bool { return slices.Contains(entries, entry) })
}

// endUnbindsLocked takes every removal that the owner is owed off the list and out of memory: its records were erased, and none is
// left to remove. Caller holds mu.
func (c *CredentialRecords) endUnbindsLocked(owner string) error {
	prefix := owner + " "
	for entry := range c.loose {
		if strings.HasPrefix(entry, prefix) {
			delete(c.loose, entry)
		}
	}
	return c.unbindList().removeIf(func(entry string) bool { return strings.HasPrefix(entry, prefix) })
}

// endUnbinds ends what the owner is owed for its bindings, once the store has erased its records. Records that no manager holds bind
// nothing, and owe nothing of the kind. An entry that cannot be taken off the list is a duplicate, as in endUnbindsLocked's other caller.
func (c *CredentialRecords) endUnbinds(owner string) {
	if c.erased == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.endUnbindsLocked(owner)
}

// EndOwedBindingRemovals ends every removal of a record of bindings that is owed, which the host's reset of the credential store calls
// once credentialstore.Store.Reset has erased the store's files: no record is left to remove. The list may be named to that reset
// beside the store's files, which erases it in their order and after the store file, so that a crash never loses a removal while a
// record is still held for it; this deletes the list if it is still there (a damaged one as well) and forgets what was kept in
// memory. It answers an error when the list could not be deleted, which leaves it as it was. Nothing calls it yet.
func (c *CredentialRecords) EndOwedBindingRemovals() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.unbindList().write(nil); err != nil {
		return err
	}
	clear(c.loose)
	return nil
}

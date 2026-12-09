// Package credentialstore is an encrypted, versioned, single-file store of small
// records (credentials and the bindings that point at them) under a state root.
//
// The key is not here: it lives in a [keycustody.Custody], and the store asks for
// it for the length of one operation. The file holds, for each record, a random
// data key wrapped under the custody key and the record sealed under that data
// key, both with AES-256-GCM; an HMAC over the whole file, keyed by a key derived
// from the custody key, makes adding, dropping or reordering records detectable.
// format.go has the exact bytes and says what is authenticated.
//
// # Failing closed
//
// A store whose file cannot be opened with its key is locked, and stays locked: it
// never creates a key for a file that exists, never recreates or truncates a file
// it cannot read, never falls back to another custody, and answers every read and
// write with an error that says why (State and the errors below). To try again
// after the cause is gone, Open again: it is cheap, and it creates no store file and
// no key. It does create the lock file, which is empty unless a first write left a
// record in it (see below).
//
// One read needs no key: UnauthenticatedIndex (index.go) lists the id, the owner and the kind of each record of a store that is
// locked for want of its key, as the file says them in the clear. Nothing authenticates the list, so a caller decides from it only what
// it can decide again once the key is back; it never opens the custody, and never changes a file or the state of the Store.
//
// A mutation rewrites the whole file: a temporary file in the same directory is
// written and flushed, the old file is set aside, the new one is renamed into its
// place, and the directory is flushed. The generation that the new file supersedes
// is then overwritten with zeros, flushed and removed, whatever the change is. Where
// the directory flush is confirmed, or the platform's rename returns only when it is on
// the disk (Windows), that waits for it: nothing is overwritten before the new file's
// name is known to be on the disk. Where it cannot be confirmed (a file system whose
// directory cannot be flushed, which says EINVAL or ENOTSUP), the new store file is
// opened again and read back, compared with what was written, and the overwrite follows
// at once. A file that has another name (a hard link, which only someone who can make a
// link in the state root can make) is only unlinked, because the overwrite would reach
// the other names too, the store file among them: the erase does not hold against
// whoever made the link.
//
// # Failing towards loss
//
// On a file system that cannot confirm a directory flush, a power loss can cost the whole
// store: it then reads Empty or LockedDamaged, and the credentials have to be entered
// again. No generation older than the current one is kept there, so a loss does not bring
// back a removed record through this package. The content of a file that was overwritten
// and flushed does not come back with the power, though a directory entry may: a power
// loss that undoes the renames and keeps the overwrite leaves zeros under the store's
// name, which are this package's own wipe and are taken for no file. When a change that
// removes or replaces a record returns, the removed record's bytes have been overwritten
// and flushed in the file that held them, and this package never restores them. This
// holds for the directory states that the operations of mutations that returned can
// leave; it is not a statement about what a file system may do with data that it never
// flushed, and it makes no promise about copies that the file system, a snapshot, a
// backup or the storage medium keep.
//
// A change that fails after it set the store file aside puts it back, and overwrites and
// removes its temporary file in the same way: that file is a whole generation that was
// never installed, and a name that a power loss can bring back must not make it the
// store's over what a later change erased. Where the directory flush cannot confirm the
// rename back, a power loss that undoes it and keeps the overwrite leaves the store's name
// absent, the temporary file zeros and the old file the whole store as it was: the store
// reads LockedDamaged, with nothing touched, and a person renames the old file back.
// Nothing whole is destroyed: what was overwritten holds the change that answered ErrIO.
//
// # Recovery
//
// Open and every mutation first settle what an interrupted write left: they read the
// store file, the temporary file and the old file, check each against the key, and
// settle by these rules (settle in settle.go has them in full). Where a rule says
// locked, nothing is touched.
//
//   - A store file that is there and is neither a whole generation of the store nor all
//     zeros (empty, torn, garbage, too large), or whose tag fails: locked as damaged.
//     It is never replaced by the old file, by the temporary file or by anything else.
//     No write of this package leaves one: the store's name receives only a complete,
//     flushed file, by rename, and the only file overwritten in place is one that is
//     about to be removed. It is for a person to look at.
//   - A store file that is all zeros is this package's own wipe: a whole temporary file is
//     made the store's over it (rolled forward, never back), and with nothing else the
//     store is empty. A whole old file beside it, and no whole temporary file, is not
//     made the store's: locked as damaged, with nothing touched.
//   - A whole temporary file that is newer than a store file that is whole: made the
//     store (the write stopped before its renames). The store file is set aside first.
//     A temporary file that is made the store's is synced first and read back against the
//     bytes that were authenticated, before anything is renamed or removed on its strength:
//     a file whose content is not yet known to be durable destroys nothing.
//   - No store file and a whole temporary file: made the store (a rewrite that stopped
//     between its renames, a first write that stopped before its rename, or a change
//     whose renames were undone by a power loss).
//   - No store file, no temporary file at all, and a whole old file: made the store. A
//     crash of the process between a change's two renames leaves the temporary file too,
//     which rolls forward; this shape is what a power loss leaves that keeps the first
//     rename and loses the temporary file's name, or that undoes the rename back of a
//     failed change and keeps the removal of its temporary file.
//   - No store file, and what is there is none of the shapes above: an old file beside a
//     temporary file that is not a whole generation, or a file with the structure of a
//     generation whose tag fails. Locked as damaged, with nothing touched.
//   - No generation at all: the store is empty, and what is there (a temporary file
//     that was never finished, zeros) is removed. An old file that is junk and not
//     zeros locks the store as damaged instead.
//   - A temporary or old file that is not a generation, beside a store file: removed.
//   - A generation that is not the store's: overwritten with zeros and removed, in either
//     mode.
//
// These rules go by the generation number and the tag, and never by the format version (format.go): a generation of version 1 beside one
// of version 2, which is what Reown (reown.go) leaves between the rename of its file and the overwrite of the one it replaced, is a
// generation that the store's supersedes, as any other is. A build that knows version 1 alone does not settle such a directory: it
// takes the file of version 2 for one of a newer version, locks the store as LockedUnsupportedVersion and touches nothing.
//
// To reset a store, a person asks for Reset (reset.go), which erases every name the store uses, overwriting with zeros each regular
// file that has one name (a file with another name is only unlinked), in an order that no crash can make an older generation readable
// by, and then attempts to delete the key that sealed it if the custody keeps its keys under the state root: the result says what
// became of the key, and a caller checks it before it concludes that the key is gone. It needs no call to the custody to erase the
// files. By hand, remove every name it uses.
//
// Nothing that is a whole generation of the store is overwritten in place before its
// successor is known to be on the disk or has been read back; a temporary file that a
// failed change abandons was never the store. So a crash of the process at any step
// leaves a whole generation, and so does a power loss where the directory can be flushed.
// A mutation also checks, with the key it signs the next generation with, that the file
// on disk is the generation the Store holds, and writes nothing over one that is not.
//
// A leftover that cannot be removed fails a change and not a read or an Open: once the
// newest generation is in place and authenticated, a read has what it needs, Open returns
// the store in the state its content dictates, and the settlement is tried again by the
// next operation.
//
// # The first write
//
// The first write makes the key and then the file, and it must not leave a key that
// nothing can find, nor a file whose key is gone. So the id of the key is written to
// the lock file before the key is made, and removed once the file is in place. If the
// write fails, a key that this call made is deleted again, unless a temporary file that
// names it could still be there: the next Open or change makes that file the store's,
// and it needs the key. A key that this call did not make is never deleted by a write: a recorded
// id with no store file is a first write in progress, never a lost store, and the next
// first write uses that key. If the process dies, or the key cannot be deleted, the id
// stays in the lock file for that. The lock file can be written by anyone who can write
// the state root, so a record can name a key that another store needs; the worst that
// can follow is that this store is made under that key, which is accepted because it
// needs the user's own rights, and the key is used and never deleted. A key that
// nothing recorded (a record that was lost with the power, a lock file that has another
// name and so is not written to, or one that was removed) is an orphan: it protects
// nothing, nothing refers to it, and it blocks nothing.
//
// A key is deleted by the call that made it, or by a Reset of a state root whose custody keeps its keys under that root
// (keycustody.PrivateToStateRoot). A custody that keeps its keys elsewhere serves every state root, and every copy of one, and the id
// that a file names is not authenticated, so Reset deletes no key of such a custody: the key is left. It opens nothing of the files
// that Reset erased, and it still opens whatever else was sealed under it, a copy of those files in another root or a backup among them.
//
// # Secrets
//
// Secrets, record plaintext and keys appear in no error, no log and no formatted
// value: errors are fixed values, and Record, Summary and Store render as
// placeholders. Buffers that held a key or a plaintext are wiped when the
// operation ends. Go's AES and GCM objects keep their expanded key until they are
// collected, and nothing can wipe that.
package credentialstore

import "errors"

// State says what a Store can do with its file.
type State string

const (
	// Empty means there is no store file. Reads find nothing, and the first Put
	// creates the key and the file.
	Empty State = "empty"
	// Ready means the file was opened with its key and authenticated.
	Ready State = "ready"
	// LockedNoCustody means a file exists and the custody is unavailable.
	LockedNoCustody State = "locked-no-custody"
	// LockedCustodyLocked means a file exists and the custody is locked or
	// denies access.
	LockedCustodyLocked State = "locked-custody-locked"
	// LockedKeyMissing means a file exists and the custody has no key for it.
	LockedKeyMissing State = "locked-key-missing"
	// LockedKindMismatch means the file was written under a custody of another
	// kind: a development store is never opened by a production custody, nor the
	// reverse.
	LockedKindMismatch State = "locked-kind-mismatch"
	// LockedDamaged means the file is malformed, failed authentication, or a name
	// the store uses (the store file, its temporary or old file, its lock file) holds
	// something that is not a private regular file, or the files beside the store
	// file are not generations of one store in the order a write makes them, or the
	// store file could not be put back after a failed replacement. Nothing is
	// touched, and the store is never repaired or replaced from what cannot be proved
	// to be one of its generations.
	LockedDamaged State = "locked-damaged"
	// LockedUnsupportedVersion means the file has a format version this build does
	// not know.
	LockedUnsupportedVersion State = "locked-unsupported-version"
)

// Errors. All are fixed values: none carries a secret, a record, a key, a path or the
// text of an operating-system error.
var (
	// ErrLocked is what every error of a locked store matches, besides the one that
	// names the cause.
	ErrLocked = errors.New("credentialstore: the store is locked")
	// ErrNoCustody names the cause LockedNoCustody.
	ErrNoCustody = errors.New("credentialstore: no key custody is available")
	// ErrCustodyLocked names the cause LockedCustodyLocked.
	ErrCustodyLocked = errors.New("credentialstore: the key custody is locked or denies access")
	// ErrKeyMissing names the cause LockedKeyMissing.
	ErrKeyMissing = errors.New("credentialstore: the key of the store file is missing")
	// ErrKindMismatch names the cause LockedKindMismatch.
	ErrKindMismatch = errors.New("credentialstore: the store file was keyed by another kind of custody")
	// ErrDamaged names the cause LockedDamaged.
	ErrDamaged = errors.New("credentialstore: the store file is damaged or failed authentication")
	// ErrUnsupportedVersion names the cause LockedUnsupportedVersion.
	ErrUnsupportedVersion = errors.New("credentialstore: the store file has an unsupported format version")

	// ErrRecordDamaged reports a record that failed authentication. The store is
	// otherwise intact, and no plaintext is returned. Get and List answer it;
	// ListWithDamaged lists such a record as damaged instead, and Delete removes it
	// without opening it.
	ErrRecordDamaged = errors.New("credentialstore: a record failed authentication")
	// ErrNotFound reports a record that is not in the store.
	ErrNotFound = errors.New("credentialstore: no such record")
	// ErrInvalid reports an argument or a record field that is not valid. The text
	// names the field, never its value.
	ErrInvalid = errors.New("credentialstore: invalid argument")
	// ErrTooLarge reports a record beyond the limits above.
	ErrTooLarge = errors.New("credentialstore: the record is too large")
	// ErrStoreFull reports that the store already holds MaxRecords records, or that the change would make its file larger than
	// the store holds (16 MiB). Nothing is written.
	ErrStoreFull = errors.New("credentialstore: the store holds as many records as it can")
	// ErrConflict reports a Put whose id is in the store under another owner or kind.
	ErrConflict = errors.New("credentialstore: the record id belongs to another owner or kind")
	// ErrStoreExhausted reports a store that has been rewritten as often as its
	// wrapping key may be used.
	ErrStoreExhausted = errors.New("credentialstore: the store has reached its write limit")
	// ErrIO reports a file system failure. The change was not committed by this call:
	// the file on disk is the one there was, and the same call can be made again once
	// the cause is gone (a full or read-only disk does not go by itself). The
	// exceptions are a failure after which the store cannot say which file is its
	// own, which is then LockedDamaged and which Open again recovers, and a failed
	// change whose temporary file could not be removed either: that file is a whole
	// newer generation, and the next Open or change makes it the store's. A caller
	// should therefore treat ErrIO as "not known to be done", which is not the same as
	// "not done".
	ErrIO = errors.New("credentialstore: the store file could not be read or written")
	// ErrCommitIncomplete reports a change that is committed and visible, but whose
	// last steps did not finish: the directory flush, the overwrite or the removal of
	// the file it replaced, or the removal of the record of a first write. The next
	// operation, or Open, finishes them. Do not call the same Put again to finish
	// them: it seals the record anew and takes another generation, and at the limit of
	// generations it answers ErrStoreExhausted for a write that was committed. Open
	// again, or read. EraseOwner for an owner that has no records left is a retry of
	// those steps and nothing else. No change keeps the old file: it is overwritten and
	// removed by the step that finished late, and until then the change is not complete.
	ErrCommitIncomplete = errors.New("credentialstore: the change is committed, but its last steps did not finish")
	// ErrNotVerified reports a Reown whose new generation did not read back as the store that it was made from: the file did not parse
	// or authenticate, or a record of it differs from the record it replaces. Nothing was written: the store is as it was.
	ErrNotVerified = errors.New("credentialstore: the rewritten store did not read back as the store it replaces: nothing was written")
)

// lockedError is the error of a store that cannot be used: it matches ErrLocked
// and the error of the cause, and says what the cause says.
type lockedError struct {
	cause error
}

func (e *lockedError) Error() string { return e.cause.Error() }

func (e *lockedError) Unwrap() []error { return []error{ErrLocked, e.cause} }

// lockError returns the error of a locked state, or nil for a state that is not.
func (s State) lockError() error {
	var cause error
	switch s {
	case Empty, Ready:
		return nil
	case LockedNoCustody:
		cause = ErrNoCustody
	case LockedCustodyLocked:
		cause = ErrCustodyLocked
	case LockedKeyMissing:
		cause = ErrKeyMissing
	case LockedKindMismatch:
		cause = ErrKindMismatch
	case LockedDamaged:
		cause = ErrDamaged
	case LockedUnsupportedVersion:
		cause = ErrUnsupportedVersion
	default:
		cause = ErrDamaged
	}
	return &lockedError{cause: cause}
}

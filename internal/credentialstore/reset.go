package credentialstore

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The steps that Reset takes besides the steps of the removals that it makes (files.go), as the fault hook of a Store sees them: each
// is named before it is taken.
const (
	// stepResetKey is the deletion of one custody key that a generation of the store names: the last step of a reset.
	stepResetKey = "reset-key"
	// The overwrite and removal of the old file, of the store file (which is set aside as the old file first, as every change sets
	// it aside) and of the temporary file, and of a file that the caller keeps beside the store.
	stepResetOld    = "reset-old"
	stepResetStore  = "reset-store"
	stepResetTemp   = "reset-temp"
	stepResetBeside = "reset-beside"
	// stepResetUnlink is the removal of a name that is only unlinked, and never overwritten: one that is not a regular file, and
	// one that has another name.
	stepResetUnlink = "reset-unlink"
)

// ResetKey says what Reset did about the custody key that sealed the files it erased, as a fixed code that a caller may log.
type ResetKey string

const (
	// ResetKeyNone: no file named a key that the custody of this store could hold, and every file could be read. Nothing was asked of
	// the custody.
	ResetKeyNone ResetKey = "none"
	// ResetKeyDeleted: the custody deleted every key that the files named.
	ResetKeyDeleted ResetKey = "deleted"
	// ResetKeyShared: the custody keeps its keys outside the state root (keycustody.PrivateToStateRoot), so a key that a file names, or
	// may name (one that its owner could not read), may be another store's. Reset deleted none, and the key it could name is left in
	// the custody.
	ResetKeyShared ResetKey = "shared"
	// ResetKeyKept: the custody did not delete a key that the files named (it is locked, denies access, holds a key that it will not
	// touch, did not answer, or the context ended), or a file could not be read by its owner and no other file named a key, so that
	// the key it names, if any, was not looked for. The key is left in the custody.
	ResetKeyKept ResetKey = "kept"
)

// ResetResult is what Reset answers besides its error.
type ResetResult struct {
	// Begun says that Reset may have changed the directory or the keys. It is false only for a refusal that changed nothing: a context
	// that ended, a name in beside that is not a plain file name, a lock that could not be taken (unless the repair of a blocked lock
	// name had changed the directory already), a directory that could not be looked at. It is true for every other answer, a reset
	// that found nothing to erase included: the directory is a first run's either way.
	Begun bool
	// Key is what became of the key, once the files are gone. It is empty when Reset answered an error.
	Key ResetKey
}

// Reset erases the store: every record of every owner and the generations that held them, and, where the custody can say that the key
// is this store's alone, the key that sealed them. It leaves the store as a first run finds it: Empty, with no file but the lock file,
// which holds nothing. It is the way out of every state that nothing else ends: a key that is gone, a file that was made under another
// kind of custody, a file that is damaged or of a format this build does not know, a keychain that stays locked or fails. It is for a
// person to ask for, and it does not depend on what is broken: the files are erased in every state with no call to the custody, and
// the key is the last step, which fails without failing the reset.
//
// What it does, in this order, with the directory's lock held from the first look until the last unlink:
//
//  1. It reads the id of the key from each file at the three names that has the structure of a generation of this custody's kind. The
//     tag is not asked, because the file that fails it is the case that needs a reset; the file is read whatever its mode, and at
//     most as far as the format allows. A file that is not whole (junk, zeros, cut short, over the size bound, a format that is not
//     known) names none. A file that its mode keeps its owner from reading names none too, and is remembered as one that may have
//     named a key.
//  2. It takes away the record of a first write in the lock file when it names one of those keys, when the header of any file at the
//     three names holds it (a file that is cut short after its header, over the size bound or damaged was sealed by that key all the
//     same), and when a file could not be read: that first write finished, or its file is about to be erased, and a key that sealed
//     erased files must never seal the next store. A header that is cut short holds the key when the cut is after the id, and none
//     when it is before it.
//  3. It erases the old file, the store file and the temporary file, in that order, which is oldest first, and then the files that the
//     caller names in beside (the host's list of erasures owed is one, which has nothing to owe once no record is left, and which
//     stays until then so that a crash never loses an obligation that a record is still held for). A name that is not a plain file
//     name in the state root, or that the store uses whatever its case, is ErrInvalid, and nothing is changed.
//  4. It looks at the names again, answers an error if any of them is still there, and flushes the directory once more, so that a
//     removal whose flush failed in an earlier call is on the disk before the answer is nil.
//  5. It deletes the keys, one at a time, if the custody keeps its keys under the state root.
//
// What it does with each name. A regular file that has one name is overwritten with zeros for its whole length, whatever its mode,
// size or content, in chunks of at most 64 KiB so that nothing is allocated in proportion to the file; flushed; unlinked; and the
// directory is flushed. The size bound of the format limits what Reset reads, and not what it overwrites, and a file that its mode
// keeps its owner from writing is made writable first (one that cannot be made writable, because it is another user's, is not
// unlinked either: the answer is ErrIO, and the file is as it was). The store file is never overwritten under its own name: it is set
// aside as the old file, as a change sets it aside, and that is overwritten. Reset never answers nil while a regular file at one of the names
// still holds a byte that is not zero. Two kinds of file are not written through, and each is only unlinked, never overwritten:
//
//   - A name that holds anything but a regular file (a link, a FIFO, a device, a directory) is never opened or followed, so that no
//     FIFO can hold the reset and no link's target is touched. It is removed; a directory that is not empty stays, and the answer is
//     ErrIO until a person has emptied it. A name like that holds no generation. What is left is whatever the link pointed at.
//   - A regular file that has another name (a hard link, which only someone who can write the state root can make) is a file that
//     zeros would reach through the other names, and whose mode is theirs as well: it is not written and not changed. The name is
//     unlinked; the other names keep the bytes, which the key that sealed them opens for as long as that key is in the custody.
//
// The key. A key is deleted by the call that made it, and by Reset of a state root whose custody keeps its keys under that root
// (keycustody.PrivateToStateRoot: today the development file custody alone). The id that Reset could delete comes out of a file that
// nothing authenticates, and a custody that keeps its keys elsewhere, the user's keychain among them, serves every state root of the
// user and every copy of one: a copy of another store's file, or a header written by hand, would name that store's key. So for such a
// custody Reset deletes no key at all, and the answer is ResetKeyShared. For a custody that keeps its keys under the root the only
// keys that exist are this root's, and each id that a whole generation names is deleted once; a custody that fails, is locked,
// denies access, holds a key that it will not touch (ErrDamaged) or did not answer leaves the key, and the answer is ResetKeyKept. A
// file that its owner could not read may have named a key that was not looked for: when no file that could be read named one, the
// answer is ResetKeyKept for such a custody (a key may be left) and ResetKeyShared for the other, and never ResetKeyNone. In
// either case the files are gone and the answer is nil. A key that is left is an orphan as far as the files of this store go: random
// bytes that open nothing of what this reset erased, and no first write reuses it, because the record that names it is gone. It still
// opens whatever else was sealed under it, a copy of the erased files that another root, a snapshot or a backup keeps among them, so a
// key that is left keeps such a copy readable by whoever can reach the key. What an erase cannot reach is as readable as its key is
// available.
//
// Per state of the store when Reset is called. The files are erased in all of them; this is only what is done about the key, for a
// custody that keeps its keys under the root:
//
//	empty                  none: no file names one. A record of a first write that no file names stays, with the key it names.
//	ready                  deleted.
//	locked, key missing    deleted: the custody has none, and a scope with no key is not an error.
//	locked, another kind   none: the file names the key of another kind of custody, which is not this one's to delete.
//	locked, no custody     a build that has none: none, and the custody is not asked. A custody that exists and did not answer is
//	                       asked to delete like any other.
//	locked, custody locked kept: the custody refuses, and the files are erased all the same.
//	locked, damaged        deleted if a whole generation names it; none if none does (a file that is junk names none).
//	locked, unreadable     kept (shared, for a custody that keeps its keys elsewhere) when no file that could be read names a key: a
//	                       file that its owner cannot read may have named one. Deleted when one that could be read does.
//	locked, unsupported    none: a file of a format that this build cannot read names no key that this build can find.
//
// A crash, and a failure. Every change that Reset makes is a step that the fault hook of a Store sees, and none can leave a store that
// reads as an older generation: the files go oldest first, so that what a directory reads as is the newest generation that was
// there, a store that is locked, or nothing; and the key goes last, so that it is never deleted while a generation that it opens is
// on the disk. The directory then reads as it did before the crash, as locked, or as empty, and the same call finishes the erase. One
// shape reads where it did not before: a store file that fails its tag, beside a whole temporary file that is newer. It reads as
// locked until the damaged file is gone, and then as the temporary file's generation, as it would if a person had removed the damaged
// file by hand; it is the newest generation, and the same call erases it. A crash after the files are gone and before the key is
// deleted leaves an orphan key. A Reset that fails answers ErrIO for a file system failure, ErrInvalid or the context's error, and
// can be made again, from whatever it left; a failure of the custody is never one of its errors. The handle that it was made on looks
// at the directory at its next operation, as every operation does, and reads what a store that is opened on the directory reads.
// Reset holds the directory's lock for its whole length, so that no other Store of the root reads or writes while it runs.
//
// Where the file system cannot confirm a directory flush (it answers EINVAL or ENOTSUP, and Windows has none), a power loss can bring
// back a name that was removed, and Reset cannot know that it did not: a regular file that had one name comes back as zeros, because
// it was overwritten and flushed before it was unlinked; a name that was only unlinked comes back holding what it held, which its
// other name holds anyway, or which was never a generation. The key is what keeps such a copy from being read, and it is deleted
// only where the custody keeps its keys under the state root.
//
// What it does not do: it erases the blocks that the file system gave the files, in place, and no copy that a file system, a
// snapshot, a backup or the storage medium keeps, as EraseOwner does not; and it deletes no key that it cannot name or that it is not
// entitled to delete.
func (s *Store) Reset(ctx context.Context, beside ...string) (ResetResult, error) {
	refused := ResetResult{Begun: false, Key: ""}
	if err := ctx.Err(); err != nil {
		return refused, err
	}
	if err := s.checkBeside(beside); err != nil {
		return refused, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, repaired, err := s.lockForReset(ctx)
	if err != nil {
		return ResetResult{Begun: repaired, Key: ""}, err
	}
	defer unlock()

	named, unreadable, err := s.namedKeys()
	if err != nil {
		return ResetResult{Begun: repaired, Key: ""}, err
	}
	// The keys that an earlier reset on this handle read, and could not finish, are deleted by the one that finishes: the files that
	// named them are gone by now.
	for _, id := range s.unfinished {
		if !slices.Contains(named, id) {
			named = append(named, id)
		}
	}
	begun := ResetResult{Begun: true, Key: ""}
	if err = s.forgetKeys(named, unreadable); err != nil {
		s.unfinished = named
		return begun, err
	}
	if err = s.eraseNames(ctx, beside); err != nil {
		s.unfinished = named
		return begun, err
	}
	s.state, s.image, s.unflushed, s.owed, s.unfinished = Empty, nil, false, false, nil
	begun.Key = s.deleteKeys(ctx, named, unreadable)
	return begun, nil
}

// checkBeside refuses a name that Reset may not erase beside the store: it must be a plain name in the state root that the store
// does not use, whatever its case, which a file system that ignores the case (APFS and NTFS by default) takes for the same name.
func (s *Store) checkBeside(beside []string) error {
	for _, name := range beside {
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || !filepath.IsLocal(name) ||
			slices.ContainsFunc([]string{storeName, tempName, oldName, lockName}, func(used string) bool { return strings.EqualFold(name, used) }) {
			return fieldError(ErrInvalid, "beside")
		}
	}
	return nil
}

// repairing is the turn to repair the lock name of a directory, which one reset in the process has at a time: a reset that finds the
// name blocked takes it before it looks at the name again, and gives it back once it holds the lock of the file that it made there, or
// knows that another Store holds that lock. A second reset that saw the name blocked waits for the turn, and then finds a regular file
// where it saw the blocked name, or nothing, if the first removed it and could not flush the directory, and takes the lock as every
// operation does. Without it the second would remove the file that the first holds, or one that another Store has made and holds
// since, and lock another: two resets would hold the directory's lock at once.
//
// It is a channel, so that a reset that waits for its turn gives up when its context ends, and it is never held while a reset waits
// for a lock: another Store may hold the lock of a directory for as long as an operation of its own takes (a keychain that prompts, a
// rewrite of a large file), and a reset of another directory must not wait for that.
var repairing = make(chan struct{}, 1) //nolint:gochecknoglobals // one turn for the rare repair of a blocked lock name, in every directory.

// takeRepairTurn waits for the turn to repair a lock name, and gives up when the context ends. A caller whose context has ended has
// changed nothing: it is the answer whether the caller waited or the turn was free.
func takeRepairTurn(ctx context.Context) error {
	select {
	case repairing <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		giveRepairTurn()
		return err
	}
	return nil
}

// giveRepairTurn gives the turn to repair a lock name back.
func giveRepairTurn() { <-repairing }

// lockForReset takes the directory's lock, as every operation does, and says whether it changed the directory to do so. A lock name
// that holds something that is not a regular file is the one case in which the lock file is removed: nothing holds it, because every
// Store refuses such a name, so no Store can be locking a file that another cannot see. It is unlinked, never opened or followed, and
// the lock is then taken in a file of its own. The turn to repair is held from the look at the name until the new lock file is made
// and its lock has been asked for once, which is taken at once unless another Store holds it, and is given back before any wait, and on
// every other way out of this function, a panic included: a turn that stayed taken would keep every later repair of the process waiting.
func (s *Store) lockForReset(ctx context.Context) (func(), bool, error) {
	unlock, err := s.lockDirectory(ctx)
	if !errors.Is(err, errLockBlocked) {
		return unlock, false, err
	}
	if err = takeRepairTurn(ctx); err != nil {
		return nil, false, err
	}
	turn := true
	giveBack := func() {
		if turn {
			turn = false
			giveRepairTurn()
		}
	}
	defer giveBack()
	found, statErr := s.lstat(lockName)
	if statErr != nil {
		return nil, false, ErrIO
	}
	if !found[0].present || found[0].regular {
		giveBack()
		unlock, err = s.lockDirectory(ctx)
		return unlock, false, err
	}
	removed, err := s.unlink(lockName)
	if err != nil {
		return nil, removed, err
	}
	file, err := s.openLockFile()
	if err != nil {
		if errors.Is(err, errLockBlocked) {
			return nil, true, LockedDamaged.lockError()
		}
		return nil, true, err
	}
	held, tryErr := tryLockFile(file)
	giveBack()
	if tryErr != nil {
		_ = file.Close()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, true, ctxErr
		}
		return nil, true, ErrIO
	}
	unlock, err = s.lockOpened(ctx, file, held)
	return unlock, true, err
}

// namedKeys is the ids of the keys that the files at the three names name: those of the files that have the structure of a generation
// and record the kind of the custody that this store has. A custody that is not there has none. It says too whether a file may have
// been sealed by a key that was not looked for: one that could not be read by its owner, which names nothing, and one that is not
// whole (cut short, over the size bound) whose header names a key of this custody's kind. Nothing is changed.
func (s *Store) namedKeys() ([]keycustody.KeyID, bool, error) {
	kind := s.custody.Kind()
	if kind == keycustody.KindUnavailable {
		return nil, false, nil
	}
	found, err := s.look()
	if err != nil {
		return nil, false, ErrIO
	}
	var keys []keycustody.KeyID
	unreadable := false
	for slot, name := range slotNames() {
		if !found[slot].present || !found[slot].regular {
			continue
		}
		image, whole, readErr := s.peek(name)
		if errors.Is(readErr, fs.ErrPermission) || errors.Is(readErr, errNamesAKey) {
			unreadable = true
			continue
		}
		if readErr != nil {
			return nil, false, ErrIO
		}
		if !whole || image.header.custody != kind || slices.Contains(keys, image.header.keyID) {
			continue
		}
		keys = append(keys, image.header.keyID)
	}
	return keys, unreadable, nil
}

// peek reads the file at name, whatever its mode, and says whether it has the structure of a generation. It reads at most as far as
// the format allows. A name that is not a regular file is never opened; one that cannot be read by its owner answers fs.ErrPermission,
// and one that is not whole and whose header names a key of this custody's kind answers errNamesAKey.
func (s *Store) peek(name string) (*fileImage, bool, error) {
	file, err := s.openRegular(name, os.O_RDONLY)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotRegular):
		return nil, false, nil
	case err != nil:
		return nil, false, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(s.maxFile)+1))
	if err != nil {
		return nil, false, err
	}
	image, err := parseFile(data, s.maxFile)
	if err != nil && headerNamesAKey(data, s.custody.Kind()) {
		return nil, false, errNamesAKey
	}
	return image, err == nil, nil
}

// errNamesAKey is the internal answer of peek for a file that is not whole and whose header, as far as it goes, names the key of a
// generation of this custody's kind: the file was sealed by it, and nothing authenticates it, so it is not deleted, and the answer of a
// reset says that a key may have been left, as it does for a file that its owner cannot read.
var errNamesAKey = errors.New("credentialstore: the file is not whole and its header names a key")

// headerNamesAKey says whether data starts with the header of a generation of a version that this build reads (knownVersion), as far as the id
// of its key and no further, and the id is a valid one of the custody kind: a cut after the id is enough, and a cut before it holds none.
func headerNamesAKey(data []byte, kind keycustody.Kind) bool {
	if len(data) <= identityBytes || string(data[:len(fileMagic)]) != fileMagic ||
		!knownVersion(binary.BigEndian.Uint16(data[len(fileMagic):])) {
		return false
	}
	end := identityBytes + 1 + int(data[identityBytes])
	if len(data) < end+keycustody.KeyIDLength || keycustody.Kind(data[identityBytes+1:end]) != kind {
		return false
	}
	return keycustody.KeyID(data[end : end+keycustody.KeyIDLength]).Valid()
}

// errNotRegular is the internal answer for a name that held a regular file when it was looked at and holds something else when it is
// opened.
var errNotRegular = errors.New("credentialstore: not a regular file")

// openRegular opens the file at name through the root, without waiting and without following a link, so that a FIFO or a link put
// there after the look at the name cannot hold or lead the caller, and answers errNotRegular for whatever the open found that is not a
// regular file. It does not ask for the file to be private: the mode of a file says nothing of what it holds.
func (s *Store) openRegular(name string, flag int) (*os.File, error) {
	file, err := s.root.OpenFile(name, flag|openNonblock|openNofollow, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, errNotRegular
	}
	return file, nil
}

// errSharedName is the internal answer for a file that has another name: it is only unlinked, and nothing of it is written or changed.
var errSharedName = errors.New("credentialstore: the file has another name")

// openForOverwrite opens the regular file at name to be written. A file whose mode keeps its owner from writing it is made writable
// first, and opened again: the owner's own file is the owner's to change. A file that has another name is not changed at all, its mode
// included, because the mode is the other name's as well; its names are counted through the file when it can be opened to be read, and
// through the directory entry when no mode lets it be opened.
func (s *Store) openForOverwrite(name string) (*os.File, error) {
	file, err := s.openRegular(name, os.O_RDWR)
	if !errors.Is(err, fs.ErrPermission) {
		return file, err
	}
	directory, err := s.root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	reader, readErr := s.openRegular(name, os.O_RDONLY)
	switch {
	case readErr == nil:
		shared := !hasOneName(reader)
		_ = reader.Close()
		if shared {
			return nil, errSharedName
		}
	case !hasOneNameAt(directory, name):
		return nil, errSharedName
	}
	if err = directory.Chmod(name, privateFileMode); err != nil {
		return nil, err
	}
	return s.openRegular(name, os.O_RDWR)
}

// forgetKeys takes the record of a first write away when a file at one of the names was sealed by the key that it names: one that a
// whole generation names, one whose header holds it whatever else is wrong with the file (cut short after the header, over the size
// bound, damaged), or, when a file could not be read, any: that file may be the one that the key sealed. The first write it belongs
// to is done, or its file is about to be erased, and the key that sealed those files must not seal the next store. A record that no
// file names stays: it is a first write in progress, and its key is the next first write's.
func (s *Store) forgetKeys(named []keycustody.KeyID, unreadable bool) error {
	id, recorded := s.pendingKey()
	if !recorded || (!unreadable && !slices.Contains(named, id) && !s.heldByAFile(id)) {
		return nil
	}
	if s.clearPendingKey() != nil {
		return ErrIO
	}
	return nil
}

// heldByAFile says whether the header of a file at one of the three names holds the id of a key: the header of a file that is not
// whole names the key that sealed it all the same, and it is all that is read of the file (the id is within the first
// maxHeaderBytes). A header that is cut short holds the id when the cut is after it, and the file was sealed by that key all the same,
// so the record is cleared: the cost is a key that nothing uses, and never one that seals a second store. A name that is not a regular
// file, and a file that cannot be read by its owner (which the caller knows of), is not looked at; a read that fails says yes, since
// the file may be the one that the key sealed.
func (s *Store) heldByAFile(id keycustody.KeyID) bool {
	for _, name := range slotNames() {
		file, err := s.openRegular(name, os.O_RDONLY)
		if err != nil {
			continue
		}
		header, readErr := io.ReadAll(io.LimitReader(file, int64(maxHeaderBytes)))
		_ = file.Close()
		if readErr != nil || bytes.Contains(header, []byte(id)) {
			return true
		}
	}
	return false
}

// eraseNames erases the three names of the store, oldest first, and then the names beside it, and says nil only when the look at the
// directory that follows finds none of them.
func (s *Store) eraseNames(ctx context.Context, beside []string) error {
	for _, target := range []struct{ name, step string }{
		{oldName, stepResetOld}, {storeName, stepResetStore}, {tempName, stepResetTemp},
	} {
		if err := s.erase(ctx, target.name, target.step); err != nil {
			return err
		}
	}
	for _, name := range beside {
		if err := s.erase(ctx, name, stepResetBeside); err != nil {
			return err
		}
	}
	own := slotNames()
	found, err := s.lstat(append(own[:], beside...)...)
	if err != nil {
		return ErrIO
	}
	for _, seen := range found {
		if seen.present {
			return ErrIO
		}
	}
	// A removal whose flush failed is gone from the directory and not known to be on the disk, and a repeat of the reset finds the name
	// absent and has nothing to flush for it: the directory is flushed once more before the answer is nil.
	if _, err = s.flushDir(); err != nil {
		return ErrIO
	}
	return nil
}

// erase makes the name hold nothing. What is there is looked at first, without opening it: anything but a regular file is only
// unlinked, and a regular file is overwritten with zeros, flushed and unlinked (the store file goes through the old file's name, so
// that it is never overwritten under its own).
func (s *Store) erase(ctx context.Context, name, step string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	found, err := s.lstat(name)
	if err != nil {
		return ErrIO
	}
	if !found[0].present {
		return nil
	}
	if err = s.step(step); err != nil {
		return ErrIO
	}
	if !found[0].regular {
		_, err = s.unlink(name)
		return err
	}
	if name == storeName {
		if _, err = s.parkOld(); err != nil {
			return ErrIO
		}
		name = oldName
	}
	return s.overwriteAndRemove(ctx, name)
}

// overwriteAndRemove overwrites the regular file at name with zeros for its whole length, flushes it, unlinks it and flushes the
// directory. A file that has another name is only unlinked: the zeros would reach the other names.
func (s *Store) overwriteAndRemove(ctx context.Context, name string) error {
	file, err := s.openForOverwrite(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case errors.Is(err, errNotRegular), errors.Is(err, errSharedName):
		_, err = s.unlink(name)
		return err
	case err != nil:
		return ErrIO
	}
	if !hasOneName(file) {
		_ = file.Close()
		_, err = s.unlink(name)
		return err
	}
	err = zeroAll(ctx, file)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = s.step(removeStep(name))
	}
	if err != nil {
		return failure(ctx, err)
	}
	if err = s.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return ErrIO
	}
	if _, err = s.flushDir(); err != nil {
		return ErrIO
	}
	return nil
}

// failure is the error of a step that failed: the context's own when it ended, and ErrIO otherwise.
func failure(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
		return ctxErr
	}
	return ErrIO
}

// zeroAll overwrites the whole of a file with zeros, whatever its size, and flushes it. It writes in chunks, so that what it allocates
// does not grow with the file, and it stops between chunks when the context ends.
func zeroAll(ctx context.Context, file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	zeros := make([]byte, min(size, zeroChunkBytes))
	for written := int64(0); written < size; {
		if err = ctx.Err(); err != nil {
			return err
		}
		chunk := min(int64(len(zeros)), size-written)
		if _, err = file.WriteAt(zeros[:chunk], written); err != nil {
			return err
		}
		written += chunk
	}
	return file.Sync()
}

// unlink removes the name, whatever it holds, without opening or following it, and flushes the directory. It says whether the name was
// removed, which a flush that fails after it does not undo.
func (s *Store) unlink(name string) (bool, error) {
	if err := s.step(stepResetUnlink); err != nil {
		return false, ErrIO
	}
	if err := s.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, ErrIO
	}
	if _, err := s.flushDir(); err != nil {
		return true, ErrIO
	}
	return true, nil
}

// deleteKeys deletes the keys that the erased files named, one at a time, if the custody keeps its keys under the state root, and says
// what became of them. A key that the custody does not delete is left, and that is not a failure of the reset: the files are gone, and
// the key opens nothing. A file that its owner could not read may have named a key that was not looked for: when no file that could
// be read named one, that is a key that may be left, and the answer is not that there was none.
func (s *Store) deleteKeys(ctx context.Context, named []keycustody.KeyID, unreadable bool) ResetKey {
	if len(named) == 0 && !unreadable {
		return ResetKeyNone
	}
	if !keycustody.PrivateToStateRoot(s.custody.Kind()) {
		return ResetKeyShared
	}
	result := ResetKeyDeleted
	if len(named) == 0 {
		result = ResetKeyKept
	}
	for _, id := range named {
		if ctx.Err() != nil || s.step(stepResetKey) != nil || s.custody.Delete(ctx, id) != nil {
			result = ResetKeyKept
		}
	}
	return result
}

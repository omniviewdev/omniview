package credentialstore

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"

	"github.com/omniviewdev/omniview/internal/appstate"
)

// The names the store uses in its directory. The temporary file is where the next
// generation is written; the old file is where the generation that the next one
// replaces is set aside for the length of a change: it is overwritten with zeros and
// removed before the change returns, in either mode.
const (
	storeName = "credentials.store"
	tempName  = storeName + ".new"
	oldName   = storeName + ".old"

	privateFileMode fs.FileMode = 0o600
	// zeroChunkBytes is how much of a file one write of zeros covers.
	zeroChunkBytes = 64 << 10
)

// The places a generation can be in, in the order a write makes them newer: the
// temporary file, the store file, the old file.
const (
	slotNew = iota
	slotStore
	slotOld
	slots
)

// slotNames returns the names of the places, by slot.
func slotNames() [slots]string { return [slots]string{tempName, storeName, oldName} }

// The steps that change files, as the fault hook of a Store sees them. A step is
// named before it is taken, so a failure injected at a name leaves the directory as
// it is when that step is about to run.
const (
	stepTempCreate     = "temp-create"
	stepTempWrite      = "temp-write"
	stepTempSync       = "temp-sync"
	stepTempDirSync    = "temp-dirsync"
	stepParkRename     = "park-rename"
	stepParkDirSync    = "park-dirsync"
	stepInstallRename  = "install-rename"
	stepInstallDirSync = "install-dirsync"
	stepWipeOld        = "wipe-old"
	stepRestoreRename  = "restore-rename"
	stepRecoverPark    = "recover-park"
	stepRecoverRestore = "recover-restore"
	stepRecoverSync    = "recover-dirsync"
	stepRecoverTemp    = "recover-wipe-temp"
	stepRecoverOld     = "recover-wipe-old"
	stepRecoverStore   = "recover-wipe-store"
	// The flush of a temporary file that recovery is about to make the store's, before anything is
	// renamed or removed on the strength of it.
	stepRecoverFsync = "recover-fsync-new"
	// The look at the directory that follows a flush that was pending: the settlement it makes safe
	// is owed from the moment the flush is done.
	stepLook = "look-after-flush"
	// The writes to the lock file that record the key of a first write and take the
	// record away again.
	stepIntentWrite = "intent-write"
	stepIntentClear = "intent-clear"
	// The overwrite and removal of the temporary file after a failed write.
	stepDiscardTemp = "discard-temp"
	// The removal of a file that has been overwritten with zeros: the last step of a
	// wipe, after which the name is gone.
	stepRemoveTemp  = "remove-temp"
	stepRemoveOld   = "remove-old"
	stepRemoveStore = "remove-store"
	// The step before the old file that a change finds is overwritten and removed, before the
	// store file is set aside over its name.
	stepRetireOld = "retire-old"
	// The step that opens the store file again and reads it back, where a change cannot prove
	// that the new file's name is on the disk: the old file is overwritten and removed after it.
	stepVerifyNew = "verify-new"
)

// outcome says where the file is after a replacement that was begun.
type outcome int

const (
	// kept: the file that was there is in place.
	kept outcome = iota
	// replaced: the new file is in place, though the steps after it may not have finished.
	replaced
	// lost: neither file could be put in the store's name: both are on disk under other names.
	lost
)

func (s *Store) step(name string) error {
	if s.fault == nil {
		return nil
	}
	return s.fault(name)
}

// errReadBack is the answer of reclaimOld when the store file, read back, is not the file
// that was written.
var errReadBack = errors.New("credentialstore: the store file read back is not the file that was written")

// replace puts data, the bytes of the next generation, in the place of the store
// file: the new file is written and flushed beside the old one, the old one is
// renamed aside, the new one is renamed to the store's name, and the directory is
// flushed after each rename. had says whether there is a store file.
//
//	store  temp  old
//	  +      .    .    steady
//	  +      +    .    the temporary file is being written, or is complete
//	  .      +    +    the old file is set aside; the new one is not in place
//	  +      .    +    the new file is in place; the old one is not wiped yet
//
// The generation that the new file supersedes is overwritten with zeros, flushed and
// removed, whatever the change is. Where the new file's name is known to be on the disk
// (the directory was really flushed after the rename, or the platform's rename returned
// only when it was on the disk) that is done at once. Where it is not known (a file system
// that cannot flush a directory) the store file is opened again and read back, compared
// with what was written, and the overwrite follows (reclaimOld): the content of a file that
// was overwritten and flushed does not come back with the power, though a directory entry
// may, so no generation older than the current one is kept in either mode. The old file that
// is there before the store file is set aside over its name is overwritten and removed
// first (retirePrevious): the rename would unname it with its content intact, and a power
// loss that undid the rename would bring the name back. When the call answers, the bytes of
// what it superseded are zeros in the files that held them. The price is stated in the
// package documentation: a power loss that undoes the renames and keeps the overwrite leaves
// zeros under the store's name, which a settlement takes for no file, and the store is then
// the new file if its name was kept, and empty if not. A file that has another name, or
// that is the store file, is only unlinked (see wipe), and nothing is then overwritten: the
// erase does not hold against whoever made the link.
//
// A failure up to the second rename puts the old file back and overwrites and removes
// the temporary one, which is a generation that was not installed (see restore): the
// result is kept. A failure after it leaves the new file in place, and the result is
// replaced: the error then is ErrCommitIncomplete, and the file that is left is dealt
// with by the next mutation or Open. The error is ErrIO when nothing changed.
func (s *Store) replace(data []byte, had bool) (outcome, error) {
	if created, err := s.writeTemp(data); err != nil {
		if created {
			s.discardTemp()
		}
		return kept, ErrIO
	}
	if had {
		if result, err := s.setAside(); err != nil {
			return result, err
		}
	}
	installed, err := s.installNew()
	if err != nil {
		if installed.renamed {
			// The new file is in place, and whether its name is on the disk is not known.
			// The old file is not wiped until that is.
			s.unflushed = true
			return replaced, ErrCommitIncomplete
		}
		if had {
			return s.restore()
		}
		s.discardTemp()
		return kept, ErrIO
	}
	if had {
		return s.retire(data, installed.durable)
	}
	return replaced, nil
}

// setAside makes room for the new file: the old file that is there is overwritten and
// removed first, and the store file is renamed to the old file's name. It answers an error
// when it could not, with the outcome that says where the store file is: kept, with the
// temporary file removed, or whatever restore answers.
func (s *Store) setAside() (outcome, error) {
	if err := s.retirePrevious(); err != nil {
		s.discardTemp()
		return kept, ErrIO
	}
	parked, err := s.parkOld()
	if err == nil {
		return kept, nil
	}
	if parked.renamed {
		return s.restore()
	}
	s.discardTemp()
	return kept, ErrIO
}

// retirePrevious overwrites and removes the old file that is there, before the store file
// is set aside over its name. That file holds the generation before the store file's, and
// a rename over its name would unname it with its content intact: a power loss that undid
// the rename would bring the name, and what it holds, back. The store file is the store,
// whole and read in this operation, so the old file is only a fallback that no mutation
// that returned leaves.
func (s *Store) retirePrevious() error {
	found, err := s.lstat(oldName)
	if err != nil || !found[0].present {
		return err
	}
	if err = s.step(stepRetireOld); err != nil {
		return err
	}
	return s.wipe(oldName)
}

// retire overwrites and removes the old file that the new file replaced: at once where the
// new file's name is known to be on the disk, and after a read back where it is not. A step
// that fails leaves the change committed and incomplete.
func (s *Store) retire(data []byte, durable bool) (outcome, error) {
	var err error
	if durable {
		err = s.wipeOld()
	} else {
		err = s.reclaimOld(data)
	}
	if err != nil {
		s.unflushed = true
		return replaced, ErrCommitIncomplete
	}
	return replaced, nil
}

// wipeOld overwrites the old file with zeros, flushes it, and removes it.
func (s *Store) wipeOld() error {
	if err := s.step(stepWipeOld); err != nil {
		return err
	}
	return s.wipe(oldName)
}

// reclaimOld overwrites and removes the old file after a change, where nothing proves that
// the new file's name is on the disk. It opens the store file again and reads it back, and
// checks that it is the file that was written, which is what makes the new generation the
// one to keep, and then overwrites and removes the old file, whatever it holds: no
// generation older than the current one is kept. This is the trade the package documents:
// on a file system that cannot confirm a directory flush, a power loss that undoes the
// renames and keeps the overwrite can cost the whole store (it then reads as empty or
// damaged, and the credentials are entered again) rather than bring back a record that
// was erased.
func (s *Store) reclaimOld(written []byte) error {
	if err := s.step(stepVerifyNew); err != nil {
		return err
	}
	if !s.storeIs(written) {
		return errReadBack
	}
	return s.wipeOld()
}

// storeIs says that the store file, read from the disk, is the bytes that were written.
func (s *Store) storeIs(written []byte) bool {
	file, _, err := s.root.OpenPrivateFile(storeName, os.O_RDONLY)
	if err != nil {
		return false
	}
	defer file.Close()
	back, err := io.ReadAll(io.LimitReader(file, int64(len(written))+1))
	return err == nil && bytes.Equal(back, written)
}

// restore puts the old file back in the store's name after a failure that came when
// it was set aside, and overwrites and removes the temporary file, in either mode. The
// temporary file is a whole generation that the change abandons: it was never the
// store, and its name must not outlive the change as something that a power loss can
// bring back and a later settlement make the store's, over what a later change erased.
// Where the directory flush confirms the rename back, the overwrite comes after the
// confirmation, as it does for the generation that a change supersedes. Where it does
// not (a file system that cannot flush a directory, or a flush that failed) it comes
// anyway, and the price is the one the package documentation states for every change: a
// power loss that undoes the rename back and keeps the overwrite leaves the store's name
// absent, the temporary file zeros and the old file the whole store as it was before
// the change, which reads as damaged with nothing touched. Nothing whole is destroyed:
// the file that is overwritten holds the change that answered ErrIO, which was not
// committed, and the store is intact in the old file.
func (s *Store) restore() (outcome, error) {
	if s.step(stepRestoreRename) != nil {
		return lost, ErrIO
	}
	if restored, _ := s.rename(oldName, storeName, ""); !restored.renamed {
		return lost, ErrIO
	}
	s.discardTemp()
	return kept, ErrIO
}

// writeTemp writes data to a new temporary file, flushes it and its directory entry. It says
// whether this call made the file: a file that was there, which the exclusive create refuses,
// is not this call's to remove.
func (s *Store) writeTemp(data []byte) (bool, error) {
	if err := s.step(stepTempCreate); err != nil {
		return false, err
	}
	file, err := s.root.OpenFile(tempName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateFileMode)
	if err != nil {
		return false, err
	}
	err = s.step(stepTempWrite)
	if err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = s.step(stepTempSync)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = s.step(stepTempDirSync)
	}
	if err == nil {
		_, err = s.flushDir()
	}
	return true, err
}

// moved says what a rename did.
type moved struct {
	// renamed says that the move happened, which it may have when the flush that
	// followed it failed.
	renamed bool
	// durable says that the move is known to be on the disk: the directory was really
	// flushed after it, or the platform's rename returns only when it is.
	durable bool
}

// parkOld renames the store file to the old file's name, replacing an old file that
// is there, and flushes the directory.
func (s *Store) parkOld() (moved, error) {
	if err := s.step(stepParkRename); err != nil {
		return moved{renamed: false, durable: false}, err
	}
	return s.rename(storeName, oldName, stepParkDirSync)
}

// installNew renames the temporary file to the store's name and flushes the directory.
func (s *Store) installNew() (moved, error) {
	if err := s.step(stepInstallRename); err != nil {
		return moved{renamed: false, durable: false}, err
	}
	return s.rename(tempName, storeName, stepInstallDirSync)
}

// rename moves a file to another name, replacing a file that is there, and flushes
// the directory; a rename never writes to a file, so what the replaced name held is
// only unnamed. flushStep is the step the fault hook sees between the rename and the
// flush, if it is not empty.
func (s *Store) rename(from, to, flushStep string) (moved, error) {
	if err := s.moveFile(from, to); err != nil {
		return moved{renamed: false, durable: false}, err
	}
	if flushStep != "" {
		if err := s.step(flushStep); err != nil {
			return moved{renamed: true, durable: false}, err
		}
	}
	flushed, err := s.flushDir()
	if err != nil {
		return moved{renamed: true, durable: false}, err
	}
	return moved{renamed: true, durable: flushed || s.writeThrough}, nil
}

// flushDir flushes the directory entries of the root to the disk, so that a rename or
// a removal made in it survives a crash. It says whether the file system really did:
// a file system that cannot flush a directory says so with EINVAL or ENOTSUP, and
// Windows has no directory flush, and there nothing proves that a rename is on the
// disk, which is not an error but is not flushed either.
func (s *Store) flushDir() (bool, error) {
	if s.flushFn != nil {
		return s.flushFn()
	}
	return flushDirectory(s.root)
}

// discardTemp overwrites the temporary file with zeros, flushes it, and removes it, after
// a failure: the file is a generation that was not installed, and nothing may leave it
// whole under a name that a power loss can bring back. If it cannot, the file stays for
// the next mutation or Open, which look at it first.
func (s *Store) discardTemp() {
	if s.step(stepDiscardTemp) == nil {
		_ = s.wipe(tempName)
	}
}

// discard overwrites and removes a candidate that is not a generation.
func (s *Store) discard(c *candidate) error {
	step := stepRecoverOld
	switch c.name {
	case tempName:
		step = stepRecoverTemp
	case storeName:
		step = stepRecoverStore
	}
	if err := s.step(step); err != nil {
		return err
	}
	return s.wipe(c.name)
}

// wipe overwrites the file at name with zeros, flushes it, removes it and flushes the
// directory, as the settings store does with the files it erases: removing alone
// leaves the bytes in the blocks the file frees. A file that is not there is not an
// error, and one that is not a private regular file is left as it is, because the
// overwrite does not write through a link. A file larger than any the format allows
// is removed without being overwritten: it is not a generation, and the work of
// overwriting it is not bounded by anything the store wrote. So is a file that has
// another name, or that is the store file: see mayOverwrite.
//
// This wipes the blocks the file system gave the file, in place. A file system that
// never writes in place (APFS, ZFS, btrfs, ReFS), an SSD that remaps its blocks, a
// snapshot and a backup keep older blocks that no program can reach. A program that
// has the file open while it is wiped reads zeros: the store itself never has the
// old file open, and one process uses a state root.
//
// Nothing here may be asked to wipe a generation whose successor is not known to be
// on the disk, except for a change that removes or replaces a record and has read the
// new store file back (see replace): the caller decides that.
func (s *Store) wipe(name string) error {
	file, identity, err := s.root.OpenPrivateFile(name, os.O_RDWR)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.mayOverwrite(file, identity) {
		err = zeroFile(file, s.maxFile)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = s.step(removeStep(name))
	}
	if err != nil {
		return err
	}
	if err = s.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_, err = s.flushDir()
	return err
}

// removeStep is the step that removes the file at name after it was overwritten.
func removeStep(name string) string {
	switch name {
	case tempName:
		return stepRemoveTemp
	case storeName:
		return stepRemoveStore
	default:
		return stepRemoveOld
	}
}

// mayOverwrite says whether the file that was opened to be wiped can be overwritten in
// place: it has no other name, and it is not the store file. A file with another name
// is shared, and the zeros would reach every name it has, the store file's among them:
// a leftover would become the loss of the store, or of a copy that something else keeps.
// Such a name can be made only by someone who can write the state root, who is the same
// user, and who is outside the threat model for confidentiality; it must still not turn
// into data loss. The number of names is the test. The identity of the file, which the
// root reports, is the second, for a file system whose number of names is wrong. When
// either says no, or cannot say, the name is only removed.
func (s *Store) mayOverwrite(file *os.File, identity appstate.FilesystemIdentity) bool {
	if !hasOneName(file) {
		return false
	}
	store, storeIdentity, err := s.root.OpenPrivateFile(storeName, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	_ = store.Close()
	return storeIdentity != identity
}

// zeroFile overwrites the whole of a file with zeros and flushes it. It does nothing
// to a file larger than the format allows.
func zeroFile(file *os.File, limit int) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	if size > int64(limit) {
		return nil
	}
	zeros := make([]byte, min(size, zeroChunkBytes))
	for written := int64(0); written < size; {
		chunk := min(int64(len(zeros)), size-written)
		if _, err = file.WriteAt(zeros[:chunk], written); err != nil {
			return err
		}
		written += chunk
	}
	return file.Sync()
}

package credentialstore

import (
	"github.com/omniviewdev/omniview/internal/keycustody"
)

// The key of a first write. The first write of a store makes a key in the custody and
// then the file that is sealed under it, and a failure or a crash between the two must
// leave neither a key that nothing can find nor a file whose key is gone. The custody
// can be asked for a key by its id and cannot be asked which keys it has, so the id is
// written to the lock file, and flushed, before the key is made; it is removed after the
// file is in place. The record is read and written only while the directory's lock is
// held, so two Stores never touch it at once.
//
// The record is exactly the id: KeyIDLength characters of the id's alphabet and nothing
// else. Anything that is not that (a torn write, a longer file, an id that is not valid,
// a read that fails) is no record, and the next first write makes a key of its own and
// overwrites it. The lock file is written in place, so the record is written and trusted
// only if the lock file has no other name (lockSingle): the write would reach every name
// the file has, as an overwrite does, and a lock file that is shared is one whose content
// the store did not make. Without a record the first write goes on, and a key that a crash
// leaves is then an orphan, which blocks nothing.

// recordable says that the record may be read from the lock file and written to it.
func (s *Store) recordable() bool { return s.lockFile != nil && s.lockSingle }

// pendingKey returns the id recorded in the lock file by a first write that did not
// finish. The caller holds the directory's lock.
func (s *Store) pendingKey() (keycustody.KeyID, bool) {
	if !s.recordable() {
		return "", false
	}
	var recorded [keycustody.KeyIDLength + 1]byte
	// The error is io.EOF for the usual file, which is shorter than the buffer; what was
	// read is what decides.
	read, _ := s.lockFile.ReadAt(recorded[:], 0)
	if read != keycustody.KeyIDLength {
		return "", false
	}
	id, err := keycustody.ParseKeyID(string(recorded[:read]))
	return id, err == nil
}

// recordPendingKey writes the id of the key a first write is about to make, and flushes
// it, so that a key that is made and not used can be found again. The caller holds the
// directory's lock. A lock file that is shared is not written to: the write would reach
// the other names, and the first write goes on without a record.
func (s *Store) recordPendingKey(id keycustody.KeyID) error {
	if !s.recordable() {
		return nil
	}
	if err := s.step(stepIntentWrite); err != nil {
		return err
	}
	if err := s.lockFile.Truncate(0); err != nil {
		return err
	}
	if _, err := s.lockFile.WriteAt([]byte(id), 0); err != nil {
		return err
	}
	if err := s.lockFile.Sync(); err != nil {
		return err
	}
	// The lock file may have been made by this Open: its name is on the disk before the key is.
	_, err := s.flushDir()
	return err
}

// clearPendingKey takes the record away: the first write it belongs to is done, or its
// key is deleted. The caller holds the directory's lock.
func (s *Store) clearPendingKey() error {
	if !s.recordable() {
		return nil
	}
	if err := s.step(stepIntentClear); err != nil {
		return err
	}
	if err := s.lockFile.Truncate(0); err != nil {
		return err
	}
	return s.lockFile.Sync()
}

// forgetFinishedFirstWrite takes the record away when the store file is under the key
// that it names: that first write finished, whether or not the process that made it saw
// its end. A record that names another key is not this store's to remove. If the record
// cannot be removed the settlement is owed again, so that the next operation tries.
func (s *Store) forgetFinishedFirstWrite() {
	id, recorded := s.pendingKey()
	if !recorded || s.image == nil || id != s.image.header.keyID {
		return
	}
	if s.clearPendingKey() != nil {
		s.owed = true
	}
}

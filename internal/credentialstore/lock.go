package credentialstore

import (
	"context"
	"errors"
	"os"
	"time"
)

// lockName is the file that the stores of one directory lock to take turns. It is empty,
// but for the id of the key of a first write that has not finished (see pending.go), and
// it is never removed: a lock file that is removed while a store has it open lets another
// store lock a file that no one else sees.
const lockName = storeName + ".lock"

// lockRetry is how long a Store that finds the directory's lock taken waits before
// it asks again.
const lockRetry = 2 * time.Millisecond

// errLockBlocked is the internal answer for a lock name that holds something that is
// not a regular file: a FIFO, a link, a directory. The store is then locked as damaged.
var errLockBlocked = errors.New("credentialstore: the lock file is not a regular file")

// lockDirectory takes the advisory lock of the directory, waiting while another Store
// holds it, and returns the function that releases it. An operation holds the lock from
// the moment it looks at the files until it is done with them, so that no two Stores are
// inside a replacement at once, none reads while another wipes the old file, and none
// builds a generation on an image that another has made stale.
//
// The lock file is opened through the root, so a link cannot lead it out of the
// directory, and is opened without following a link and without waiting, so that a
// FIFO planted in its place cannot hold the caller past its context: a name that is
// not a regular file, before or after the open, is errLockBlocked, and nothing is
// locked. It is opened for reading and writing: on some file systems an exclusive
// lock needs a descriptor that can write (Linux NFS emulates flock with byte-range
// locks, and a write lock on a descriptor that was opened read-only fails), and the
// record of a first write is written through it. The lock is flock(2) on Unix and
// LockFileEx on Windows, taken on that descriptor.
//
// A lock file that has another name (a hard link, which only someone who can write
// the state root can make) is still locked, but it is shared with a file that is not
// the store's: nothing is written to it, and nothing in it is trusted as a record of a
// first write (see recordable in pending.go).
//
// The lock is advisory: a program that does not ask for it is not kept out. It does
// not cover another process on the state root either; the root lock of the state
// service excludes that. A done context ends the wait and is the error.
func (s *Store) lockDirectory(ctx context.Context) (func(), error) {
	file, err := s.openLockFile()
	if err != nil {
		return nil, err
	}
	return s.lockOpened(ctx, file, false)
}

// openLockFile opens the lock file, as lockDirectory does before it asks for the lock, and makes it when it is not there. A name that
// is not a regular file, before or after the open, is errLockBlocked, and nothing is opened.
func (s *Store) openLockFile() (*os.File, error) {
	found, err := s.lstat(lockName)
	if err != nil {
		return nil, ErrIO
	}
	if found[0].present && !found[0].regular {
		return nil, errLockBlocked
	}
	file, err := s.root.OpenFile(lockName, os.O_RDWR|os.O_CREATE|openNonblock|openNofollow, privateFileMode)
	if err != nil {
		return nil, ErrIO
	}
	if info, statErr := file.Stat(); statErr != nil || !info.Mode().IsRegular() {
		_ = file.Close()
		if statErr != nil {
			return nil, ErrIO
		}
		return nil, errLockBlocked
	}
	return file, nil
}

// lockOpened takes the lock of the lock file that openLockFile opened, and returns the function that releases it. Held says that the
// caller has taken the lock already (tryLockFile); otherwise it is waited for, as waitForLock does. The file is closed when the lock
// is not taken.
func (s *Store) lockOpened(ctx context.Context, file *os.File, held bool) (func(), error) {
	if !held {
		if err := waitForLock(ctx, file); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
	s.lockFile, s.lockSingle = file, hasOneName(file)
	return func() {
		s.lockFile, s.lockSingle = nil, false
		unlockFile(file)
		_ = file.Close()
	}, nil
}

// waitForLock takes the lock of the file, polling while another descriptor holds it. A
// done context ends the wait and is the error.
func waitForLock(ctx context.Context, file *os.File) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		locked, err := tryLockFile(file)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return ErrIO
		}
		if locked {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(lockRetry):
		}
	}
}

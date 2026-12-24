//go:build windows

package credentialstore

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// tryLockFile takes an exclusive lock on the first byte of an open file, without
// waiting, as gofrs/flock does for the same purpose. It says false, with no error, if
// another handle holds it.
func tryLockFile(file *os.File) (bool, error) {
	var lockErr error
	control := func(fd uintptr) {
		lockErr = windows.LockFileEx(windows.Handle(fd), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
			0, 1, 0, new(windows.Overlapped))
	}
	conn, err := file.SyscallConn()
	if err != nil {
		return false, err
	}
	if err = conn.Control(control); err != nil {
		return false, err
	}
	if errors.Is(lockErr, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return lockErr == nil, lockErr
}

// unlockFile releases the lock of an open file. Closing the file would too.
func unlockFile(file *os.File) {
	conn, err := file.SyscallConn()
	if err != nil {
		return
	}
	_ = conn.Control(func(fd uintptr) {
		_ = windows.UnlockFileEx(windows.Handle(fd), 0, 1, 0, new(windows.Overlapped))
	})
}

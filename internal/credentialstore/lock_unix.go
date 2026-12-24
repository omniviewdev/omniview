//go:build unix

package credentialstore

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// tryLockFile takes the exclusive flock of an open file without waiting. It says
// false, with no error, if another descriptor holds it.
func tryLockFile(file *os.File) (bool, error) {
	var lockErr error
	control := func(fd uintptr) {
		for {
			lockErr = unix.Flock(int(fd), unix.LOCK_EX|unix.LOCK_NB)
			if !errors.Is(lockErr, unix.EINTR) {
				return
			}
		}
	}
	conn, err := file.SyscallConn()
	if err != nil {
		return false, err
	}
	if err = conn.Control(control); err != nil {
		return false, err
	}
	if errors.Is(lockErr, unix.EWOULDBLOCK) {
		return false, nil
	}
	return lockErr == nil, lockErr
}

// unlockFile releases the flock of an open file. Closing the file would too.
func unlockFile(file *os.File) {
	conn, err := file.SyscallConn()
	if err != nil {
		return
	}
	_ = conn.Control(func(fd uintptr) {
		for errors.Is(unix.Flock(int(fd), unix.LOCK_UN), unix.EINTR) {
		}
	})
}

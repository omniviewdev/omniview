//go:build unix

package credentialstore

import (
	"errors"
	"os"
	"syscall"

	"github.com/omniviewdev/omniview/internal/appstate"
)

// renameWritesThrough says that a rename returns only when it is on the disk. On Unix
// it does not: the rename is made durable by flushing the directory.
const renameWritesThrough = false

// openNonblock is the flag that keeps the open of a FIFO from waiting for a writer.
// It has no effect on a regular file.
const openNonblock = syscall.O_NONBLOCK

// openNofollow is the flag that makes an open fail on a link at the last name, so that a
// link swapped in after a look at the name is not followed. It has no effect on a regular
// file.
const openNofollow = syscall.O_NOFOLLOW

// flushDirectory flushes the directory of the root to the disk. A file system that
// cannot flush a directory says so with EINVAL or ENOTSUP; that is not an error, but
// nothing was flushed.
func flushDirectory(root *appstate.ScopedRoot) (bool, error) {
	directory, err := root.OpenFile(".", os.O_RDONLY, 0)
	if err != nil {
		return false, err
	}
	syncErr := directory.Sync()
	closeErr := directory.Close()
	switch {
	case syncErr == nil:
		return closeErr == nil, closeErr
	case errors.Is(syncErr, syscall.EINVAL), errors.Is(syncErr, syscall.ENOTSUP):
		return false, closeErr
	default:
		return false, syncErr
	}
}

// moveFile renames a file in the directory of the root, replacing a file that is at
// the new name.
func (s *Store) moveFile(from, to string) error {
	return s.root.Rename(from, to)
}

// hasOneName says that the file has no other name than the one it was opened by: that
// no hard link to it exists. It says no when it cannot tell.
func hasOneName(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}

// hasOneNameAt is hasOneName for a name that no mode lets the caller open: it asks the directory entry, without following a link. It
// says no when it cannot tell.
func hasOneNameAt(directory *os.Root, name string) bool {
	info, err := directory.Lstat(name)
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}

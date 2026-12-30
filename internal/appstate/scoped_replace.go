package appstate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/google/uuid"
)

// replacedFileMode keeps a replaced file to its owner.
const replacedFileMode = 0o600

// ErrDirectoryNotSynced says that ReplaceFile put the new content in place, and only a crash of the machine can still bring the earlier one back.
var ErrDirectoryNotSynced = errors.New("appstate: the file is replaced, but its directory could not be synced")

// ReplaceFile gives name the content data: it writes and syncs a temporary file of mode 0600 beside it, closes it and renames it over name,
// so that name is never part written. Then it syncs the directory, so that a crash of the machine does not bring the earlier content back.
// An error that is ErrDirectoryNotSynced says that the new content is in place all the same.
func (s *ScopedRoot) ReplaceFile(name string, data []byte) error {
	temporary := name + "." + uuid.NewString() + ".tmp"
	file, err := s.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, replacedFileMode)
	if err != nil {
		return err
	}
	defer func() { _ = s.Remove(temporary) }() // There is none left after the rename.
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err = s.Rename(temporary, name); err != nil {
		return err
	}
	if err = s.SyncDirectory(filepath.Dir(name)); err != nil {
		return fmt.Errorf("%w: %w", ErrDirectoryNotSynced, err)
	}
	return nil
}

// SyncDirectory flushes the entries of a directory to the disk, so that a rename or a removal made in it survives a crash of the machine.
// A file system that cannot flush a directory says so with EINVAL or ENOTSUP: there is nothing more to do there. Windows has no directory flush.
func (s *ScopedRoot) SyncDirectory(name string) error {
	const flushless = "windows"
	if runtime.GOOS == flushless {
		return nil
	}
	directory, err := s.OpenFile(name, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	syncErr := s.flush(directory)
	closeErr := directory.Close()
	if syncErr != nil && !errors.Is(syncErr, syscall.EINVAL) && !errors.Is(syncErr, syscall.ENOTSUP) {
		return syncErr
	}
	return closeErr
}

package appstate

import (
	"errors"
	"os"

	"github.com/google/uuid"
)

// replacedFileMode keeps a replaced file to its owner.
const replacedFileMode = 0o600

// ReplaceFile gives name the content data: it writes and syncs a temporary file of mode 0600 beside it, closes it and renames it over name,
// so that name is never part written. The directory is not synced, so a crash of the machine may bring the earlier content back.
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
	return s.Rename(temporary, name)
}

package appstate

import (
	"errors"
	"io/fs"
	"os"
	"sync"

	"github.com/omniviewdev/omniview/internal/devsession"
)

const (
	estateInventoryDir    = "resource-inventory.session"
	estateInventoryMarker = ".omniview-estate-index-v1"
	estateInventoryDB     = "index.db"
)

// CleanupEstateInventory removes residue before the host starts a new session.
// The instance root lock excludes another host using the same files.
func (s *Service) CleanupEstateInventory() error {
	if s.lock == nil || !s.lock.Locked() {
		return errors.New("inventory cleanup requires the instance state lock")
	}
	return removeEstateInventory(s.osRoot, nil)
}

// OpenEstateInventoryFile creates a fresh database file. Close the database
// before invoking the returned cleanup, while the instance root is still held.
func (s *Service) OpenEstateInventoryFile() (*os.File, func() error, error) {
	if s.lock == nil || !s.lock.Locked() {
		return nil, nil, errors.New("inventory creation requires the instance state lock")
	}
	root := s.osRoot
	parent, err := root.Open(".")
	if err != nil {
		return nil, nil, err
	}
	defer parent.Close()
	created, err := devsession.CreatePrivateDirectoryAt(parent, estateInventoryDir)
	if err != nil {
		return nil, nil, err
	}
	info, statErr := created.Stat()
	if err = errors.Join(statErr, created.Close()); err != nil {
		return nil, nil, err
	}
	cleanup := sync.OnceValue(func() error { return removeEstateInventory(root, info) })
	file, err := openEstateInventoryDB(root, info)
	if err != nil {
		return nil, nil, errors.Join(err, cleanup())
	}
	return file, cleanup, nil
}

func openEstateInventoryDB(parent *os.Root, expected os.FileInfo) (*os.File, error) {
	dir, _, err := openEstateInventoryDirectory(parent, expected)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	directory, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	marker, err := devsession.CreatePrivateFileAt(directory, estateInventoryMarker)
	if err != nil {
		return nil, err
	}
	if err = marker.Close(); err != nil {
		return nil, err
	}
	file, err := devsession.CreatePrivateFileAt(directory, estateInventoryDB)
	if err != nil {
		return nil, err
	}
	if _, err = devsession.StatPrivateHandle(file); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func openEstateInventoryDirectory(parent *os.Root, expected os.FileInfo) (*os.Root, os.FileInfo, error) {
	before, err := parent.Lstat(estateInventoryDir)
	if err != nil {
		return nil, nil, err
	}
	if before.Mode().Type() != os.ModeDir || (expected != nil && !os.SameFile(expected, before)) {
		return nil, nil, errors.New("inventory session directory changed or is not a real directory")
	}
	dir, err := parent.OpenRoot(estateInventoryDir)
	if err != nil {
		return nil, nil, err
	}
	file, err := dir.Open(".")
	if err != nil {
		return nil, nil, errors.Join(err, dir.Close())
	}
	info, statErr := devsession.StatPrivateHandle(file)
	if err = errors.Join(statErr, file.Close()); err != nil {
		return nil, nil, errors.Join(err, dir.Close())
	}
	if !os.SameFile(before, info) {
		return nil, nil, errors.Join(errors.New("inventory session directory changed while opening"), dir.Close())
	}
	return dir, info, nil
}

func removeEstateInventory(parent *os.Root, expected os.FileInfo) error {
	dir, info, err := openEstateInventoryDirectory(parent, expected)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = errors.Join(removeEstateInventoryFiles(dir), dir.Close()); err != nil {
		return err
	}
	current, err := parent.Lstat(estateInventoryDir)
	if err != nil {
		return err
	}
	if current.Mode().Type() != os.ModeDir || !os.SameFile(current, info) {
		return errors.New("inventory session directory changed during cleanup")
	}
	return parent.Remove(estateInventoryDir)
}

func removeEstateInventoryFiles(dir *os.Root) error {
	marker, markerErr := dir.Lstat(estateInventoryMarker)
	db, dbErr := dir.Lstat(estateInventoryDB)
	if errors.Is(markerErr, fs.ErrNotExist) && errors.Is(dbErr, fs.ErrNotExist) {
		// A crash can leave just the empty directory. Its parent removes it
		// only if no other entries are present.
		return nil
	}
	if markerErr != nil {
		return markerErr
	}
	if !marker.Mode().IsRegular() || marker.Size() != 0 {
		return errors.New("inventory session marker is not recognized")
	}
	if !errors.Is(dbErr, fs.ErrNotExist) {
		if dbErr != nil {
			return dbErr
		}
		if !db.Mode().IsRegular() {
			return errors.New("inventory database residue is not a regular file")
		}
		if err := dir.Remove(estateInventoryDB); err != nil {
			return err
		}
	}
	return dir.Remove(estateInventoryMarker)
}

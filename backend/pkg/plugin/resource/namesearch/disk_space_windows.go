package namesearch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"

	bolt "go.etcd.io/bbolt"
	"golang.org/x/sys/windows"
)

func diskFilesystemFull(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL) ||
		errors.Is(err, windows.ERROR_DISK_QUOTA_EXCEEDED)
}

const (
	diskWindowsInitialMap = 64 << 10
	diskWindowsMapStep    = 1 << 30
)

type diskMap struct {
	file   *os.File
	size   int
	resize func(*os.File, int64) error
}

func (m *diskMap) open(file *os.File, limit int) (*bolt.DB, error) {
	*m = diskMap{file: file, size: diskWindowsInitialMap, resize: (*os.File).Truncate}
	db, err := m.openWindowsMap(limit, m.size)
	if err != nil {
		return nil, errors.Join(err, m.close())
	}
	return db, nil
}

func (m *diskMap) close() error {
	if m.file == nil {
		return nil
	}
	err := m.file.Close()
	m.file = nil
	return err
}

func (m *diskMap) openWindowsMap(limit, size int) (*bolt.DB, error) {
	// Preserve the original private file handle. bbolt owns the duplicate
	// and closes it on reopening; never reopen the database by path.
	file := m.file
	process := windows.CurrentProcess()
	var handle windows.Handle
	err := windows.DuplicateHandle(process, windows.Handle(file.Fd()), process, &handle, 0, false, windows.DUPLICATE_SAME_ACCESS)
	runtime.KeepAlive(file)
	if err != nil {
		return nil, err
	}
	return openDiskBolt(os.NewFile(uintptr(handle), file.Name()), limit, size)
}

func (s *DiskStore) updateDiskMap(ctx context.Context, limit int, apply func(*bolt.Tx) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Refuse allocations beyond the current mapping before bbolt can
		// invalidate it. Only a commit's size refusal can trigger growth.
		s.db.MaxSize = min(limit, s.mapping.size)
		applied := false
		err := s.db.Update(func(tx *bolt.Tx) error {
			err := apply(tx)
			applied = err == nil
			return err
		})
		if !applied || !errors.Is(err, ErrDiskQuota) {
			return diskWriteError(err)
		}
		// Match bbolt's Windows map geometry. Use the wider type so the
		// candidate past the architecture limit cannot wrap.
		next := int64(s.mapping.size) + min(int64(s.mapping.size), diskWindowsMapStep)
		if next > int64(limit) {
			return err
		}
		s.compact.values = s.compact.values[:0]
		if growErr := s.growWindowsMap(int(next)); growErr != nil {
			return growErr
		}
	}
}

func (s *DiskStore) growWindowsMap(size int) error {
	// The access gate excludes readers until either the larger map or the
	// old map is ready. Windows requires unmapping before changing EOF.
	if err := s.db.Close(); err != nil {
		return err
	}
	db, growErr := s.mapping.resizeWindowsMap(s.hardLimit, size)
	if growErr == nil {
		s.db, s.mapping.size = db, size
		return nil
	}
	db, restoreErr := s.mapping.resizeWindowsMap(s.hardLimit, s.mapping.size)
	if restoreErr != nil {
		return fmt.Errorf("restore session index: %w (growth failed: %w)", restoreErr, growErr)
	}
	s.db = db
	return diskWriteError(growErr)
}

func (m *diskMap) resizeWindowsMap(limit, size int) (*bolt.DB, error) {
	// Resize ourselves before opening the map. bbolt's internal truncate
	// error loses the typed Windows error needed to classify capacity.
	if err := m.resize(m.file, int64(size)); err != nil {
		return nil, err
	}
	return m.openWindowsMap(limit, size)
}

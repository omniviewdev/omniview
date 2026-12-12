//go:build !windows

package namesearch

import (
	"context"
	"errors"
	"os"
	"strconv"
	"syscall"

	bolt "go.etcd.io/bbolt"
)

func diskFilesystemFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

type diskMap struct{}

func (diskMap) open(file *os.File, limit int) (*bolt.DB, error) {
	// On 64-bit Unix, reserve address space without extending the file.
	initialMap := 0
	if strconv.IntSize != disk32BitInt {
		initialMap = limit + diskPageSize
	}
	return openDiskBolt(file, limit, initialMap)
}

func (s *DiskStore) updateDiskMap(_ context.Context, limit int, apply func(*bolt.Tx) error) error {
	s.db.MaxSize = limit
	return diskWriteError(s.db.Update(apply))
}

func (diskMap) close() error {
	return nil
}

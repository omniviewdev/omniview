//go:build darwin || linux

package devdisk

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// ReadVolume reads the size and free space of the disk that holds home.
func ReadVolume(home string) (Volume, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(home, &stat); err != nil {
		return Volume{}, fmt.Errorf("read the free space of the disk: %w", err)
	}
	size := toInt64(stat.Bsize)
	return Volume{Total: int64(stat.Blocks) * size, Free: int64(stat.Bavail) * size}, nil //nolint:gosec // Block counts fit.
}

// toInt64 converts a field whose type differs between platforms.
func toInt64[T ~int32 | ~int64 | ~uint32](value T) int64 { return int64(value) }

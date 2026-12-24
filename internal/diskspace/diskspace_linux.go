package diskspace

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// Available returns the bytes that a process without privilege can still write on the disk that holds path.
func Available(path string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, fmt.Errorf("read the free space of a disk: %w", err)
	}
	// The kernel reports a size of block that is not negative, in a type that is signed on some architectures.
	return stat.Bavail * uint64(stat.Bsize), nil //nolint:gosec // see above.
}

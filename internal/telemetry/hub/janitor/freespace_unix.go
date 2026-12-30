//go:build linux || darwin || freebsd

package janitor

import "golang.org/x/sys/unix"

// FreeSpace reports the bytes available to unprivileged users on the volume
// holding path.
func FreeSpace(path string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, err
	}
	return availBytes(st.Bavail, st.Bsize), nil
}

// availBytes multiplies the statfs fields, whose integer types differ by OS.
func availBytes[A, B ~int64 | ~uint64 | ~uint32](blocks A, size B) uint64 {
	if blocks <= 0 || size <= 0 {
		return 0
	}
	return uint64(blocks) * uint64(size)
}

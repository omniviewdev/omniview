//go:build !darwin && !linux && !windows

package diskspace

import "errors"

// Available says that this platform has no way to read the free space of a disk.
func Available(string) (uint64, error) {
	return 0, errors.ErrUnsupported
}

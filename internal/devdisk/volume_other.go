//go:build !darwin && !linux

package devdisk

import (
	"errors"
	"fmt"
)

// ReadVolume says that this platform has no way to read the disk.
func ReadVolume(string) (Volume, error) {
	return Volume{}, fmt.Errorf("read the free space of the disk: %w", errors.ErrUnsupported)
}

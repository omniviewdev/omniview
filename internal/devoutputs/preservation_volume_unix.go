//go:build darwin || linux

package devoutputs

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// Mount IDs are operation-local only. Reject a cross-device destination before
// recording an exact retry path that an atomic rename could never reach.
func checkPreservationVolume(source, destination string) error {
	var from, to unix.Stat_t
	if err := unix.Lstat(source, &from); err != nil {
		return err
	}
	if err := unix.Lstat(destination, &to); err != nil {
		return err
	}
	if from.Dev != to.Dev {
		return fmt.Errorf("preservation parent %q must be on the same filesystem as %q", destination, source)
	}
	return nil
}

//go:build !darwin && !linux

package devoutputs

import (
	"fmt"
	"strings"
)

func checkPreservationVolume(source, destination string) error {
	// Windows directory identities start with the volume serial number.
	// Unsupported platforms refuse directory identity evidence altogether.
	from, err := directoryIdentity(source)
	if err != nil {
		return err
	}
	to, err := directoryIdentity(destination)
	if err != nil {
		return err
	}
	a, _, ok := strings.Cut(from, ":")
	b, _, valid := strings.Cut(to, ":")
	if !ok || !valid || a != b {
		return fmt.Errorf("preservation parent %q must be on the same filesystem as %q", destination, source)
	}
	return nil
}

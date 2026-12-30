//go:build windows

package perf

import (
	"fmt"
	"time"

	"golang.org/x/sys/windows"
)

// processStart reads the creation time of the current process.
func processStart(func() time.Time) (time.Time, error) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(windows.CurrentProcess(), &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, fmt.Errorf("perf: GetProcessTimes: %w", err)
	}
	return time.Unix(0, creation.Nanoseconds()), nil
}

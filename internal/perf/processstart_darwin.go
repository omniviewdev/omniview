//go:build darwin

package perf

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// processStart asks the kernel for this process's p_starttime.
func processStart(func() time.Time) (time.Time, error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", os.Getpid())
	if err != nil {
		return time.Time{}, fmt.Errorf("perf: sysctl kern.proc.pid: %w", err)
	}
	return time.Unix(info.Proc.P_starttime.Unix()), nil
}

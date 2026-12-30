//go:build windows

package stall

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// interruptTimeUnit is the unit of the Windows interrupt time.
const interruptTimeUnit = 100 * time.Nanosecond

// queryUnbiasedInterruptTime reads the interrupt time without the time the system spent
// asleep or hibernating.
//
//nolint:gochecknoglobals // one lazily loaded kernel32 entry point
var queryUnbiasedInterruptTime = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryUnbiasedInterruptTime")

// awakeTime is how long the system has run without counting sleep. Go's monotonic clock on
// Windows is the interrupt time, which keeps counting while the system sleeps, so a resume
// looks like one long stall on it; this clock does not move during the sleep.
func awakeTime() (time.Duration, bool) {
	var ticks uint64
	if ok, _, _ := queryUnbiasedInterruptTime.Call(uintptr(unsafe.Pointer(&ticks))); ok == 0 {
		return 0, false
	}
	return time.Duration(ticks) * interruptTimeUnit, true //nolint:gosec // 100 ns ticks fit an int64 for 29,000 years
}

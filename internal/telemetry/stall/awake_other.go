//go:build !windows

package stall

import "time"

// awakeTime has nothing to add here: Go's monotonic clock does not count the time the system
// sleeps on Linux and macOS, so a sleep is seen as the wall clock running ahead of it.
func awakeTime() (time.Duration, bool) { return 0, false }

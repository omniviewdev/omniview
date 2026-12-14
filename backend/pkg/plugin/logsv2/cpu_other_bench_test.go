//go:build !unix

package logsv2

import "time"

// processCPU is not read on this system: a benchmark then reports no CPU.
func processCPU() time.Duration { return 0 }

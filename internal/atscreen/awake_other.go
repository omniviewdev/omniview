//go:build !windows

package atscreen

import "time"

// Go's own clock stands still in sleep here.
func awake() time.Duration { return time.Since(start) }

//go:build !windows

package atscreen

import "time"

//nolint:gochecknoglobals // Never written: a point to count from.
var start = time.Now()

// Go's own clock stands still in sleep here.
func awake() time.Duration { return time.Since(start) }

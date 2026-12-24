package perf

import (
	"sync"
	"time"
)

// ProcessStart is the time the OS created this process, the origin of every startup phase.
// It is read once; later calls return the same answer. The answer carries a monotonic clock
// reading, so the time from it to a mark taken with time.Now is measured on the monotonic
// clock, and a wall-clock step during the launch does not change it.
//
//nolint:gochecknoglobals // one read per process
var ProcessStart = sync.OnceValues(func() (time.Time, error) {
	start, err := processStart(time.Now)
	if err != nil {
		return start, err
	}
	return withMonotonic(start, time.Now()), nil
})

// withMonotonic returns wall, a time without a monotonic reading, as the same instant with
// one: now less the wall-clock time from wall to now. now must carry a monotonic reading.
func withMonotonic(wall, now time.Time) time.Time {
	return now.Add(-now.Round(0).Sub(wall))
}

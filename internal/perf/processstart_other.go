//go:build !linux && !darwin && !windows

package perf

import (
	"errors"
	"time"
)

// errUnsupported is returned where the platform has no process-creation time.
var errUnsupported = errors.New("perf: process start time is not available on this platform")

func processStart(func() time.Time) (time.Time, error) { return time.Time{}, errUnsupported }

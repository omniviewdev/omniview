package checks

import "time"

// Clock is the time the engine reads and waits on. Nothing else in this package calls the wall clock: a test steps a
// fake (memports.Clock), and the findings store, the scheduler and every deadline read the one clock they were given, so
// that the same inputs give the same findings.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// After returns a channel that receives the time once delay has passed. A delay of zero or less fires at once.
	After(delay time.Duration) <-chan time.Time
}

// SystemClock returns the clock of the machine. It is the only place that holds the real clock.
func SystemClock() Clock { return systemClock{} }

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) After(delay time.Duration) <-chan time.Time { return time.After(delay) }

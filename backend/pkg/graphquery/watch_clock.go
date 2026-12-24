package graphquery

import "time"

// Clock is the time the registry of watches reads and waits on, so that a test can step it. A timer is one that can be stopped: the registry keeps at most one armed for all its
// watches, and moves it to the nearest time something is due, which a timer that can only be waited for could not do.
type Clock interface {
	// Now is the time now.
	Now() time.Time
	// AfterFunc calls f once, on a goroutine of its own, when d has passed, unless the timer it returns is stopped first. f never waits.
	AfterFunc(d time.Duration, f func()) Timer
}

// Timer is a call that waits for its time.
type Timer interface {
	// Stop keeps the call from being made. It says whether it did: false means the call was made, or is being made.
	Stop() bool
}

// systemClock is the clock of the host.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

package mcprelay

import "time"

// Clock is the time the relay reads and the timer it arms for a subscription (subscriptions.go): a resource that changes
// twice within an interval is told once, when the interval ends. The relay reads the wall clock; a test steps a fake, so
// that no outcome of a test depends on how long anything took.
type Clock interface {
	// Now is the current time.
	Now() time.Time
	// AfterFunc calls f in a goroutine of its own once d has passed, as time.AfterFunc does, and answers the function that
	// stops it: stop says whether it stopped f from being called.
	AfterFunc(d time.Duration, f func()) (stop func() bool)
}

// wallClock is the time of the host.
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

func (wallClock) AfterFunc(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }

package logsv2

import "time"

// clock is the time of the controller: what a session waits on before it sends the lines it holds. A test gives the controller a clock it moves itself.
type clock interface {
	// AfterFunc runs f in a goroutine of its own once d has passed, as time.AfterFunc does.
	AfterFunc(d time.Duration, f func()) timer
}

// timer is what a clock's AfterFunc returns: the part of *time.Timer that the controller uses.
type timer interface {
	Stop() bool
}

// wallClock is the time of the host.
type wallClock struct{}

func (wallClock) AfterFunc(d time.Duration, f func()) timer { return time.AfterFunc(d, f) }

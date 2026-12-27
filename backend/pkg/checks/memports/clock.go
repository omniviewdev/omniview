// Package memports holds in-memory implementations of the ports of the checks engine, for tests and for the harnesses
// that run the engine without a host.
package memports

import (
	"cmp"
	"slices"
	"sync"
	"time"
)

// Clock is a checks.Clock that moves only when it is advanced. A timer that After arms fires when an Advance reaches
// it, in the order of the times they were armed for, and a test can count the timers that are armed.
type Clock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*timer
	armed  uint64
}

type timer struct {
	at   time.Time
	seq  uint64
	fire chan time.Time
}

func compareTimers(a, b *timer) int {
	return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.seq, b.seq))
}

// NewClock returns a clock that reads start until it is advanced.
func NewClock(start time.Time) *Clock {
	c := new(Clock)
	c.now = start
	return c
}

// Now returns the time of the clock.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// After returns a channel that receives the time of the clock once it has been advanced by delay. A delay of zero or less
// fires at once, and arms nothing.
func (c *Clock) After(delay time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	fire := make(chan time.Time, 1)
	if delay <= 0 {
		fire <- c.now
		return fire
	}
	c.armed++
	t := &timer{at: c.now.Add(delay), seq: c.armed, fire: fire}
	at, _ := slices.BinarySearchFunc(c.timers, t, compareTimers)
	c.timers = slices.Insert(c.timers, at, t)
	return fire
}

// Advance moves the clock forward by delay. Each timer that falls due fires with the time it was armed for, in order, and
// the clock reads that time while it fires; after the last one it reads the new time.
func (c *Clock) Advance(delay time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	target := c.now.Add(delay)
	for len(c.timers) > 0 && !c.timers[0].at.After(target) {
		due := c.timers[0]
		c.timers = slices.Delete(c.timers, 0, 1)
		// Never back: a timer that a sleep made late fires at the time it is.
		if due.at.After(c.now) {
			c.now = due.at
		}
		// The timer's own time, and not the time now: after a sleep Go says just that on Windows, where the clock of its timers counts the sleep.
		due.fire <- due.at
	}
	if target.After(c.now) {
		c.now = target
	}
}

// Sleep moves the time of day forward as a machine that slept finds it at waking: nothing has fired yet. A timer whose time has passed fires late, at the next Advance.
func (c *Clock) Sleep(delay time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(delay)
}

// Timers returns how many timers are armed: those After made that have not fired.
func (c *Clock) Timers() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

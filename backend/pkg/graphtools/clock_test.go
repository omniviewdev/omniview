package graphtools

import (
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// stepClock is the clock of the hub's registry of watches in a test: it stands where it is until the test moves it, and calls the timers that fall due then, in the order of their times. A call that
// waits for a change arms a timer for the end of its wait, so that a test knows it is waiting when a timer is armed.
type stepClock struct {
	mu     sync.Mutex
	armedC *sync.Cond
	now    time.Time
	timers []*stepTimer
}

type stepTimer struct {
	clock *stepClock
	at    time.Time
	call  func()
	armed bool
}

func newStepClock() *stepClock {
	clock := &stepClock{now: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)}
	clock.armedC = sync.NewCond(&clock.mu)
	return clock
}

func (c *stepClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *stepClock) AfterFunc(d time.Duration, f func()) graphquery.Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &stepTimer{clock: c, at: c.now.Add(d), call: f, armed: true}
	c.timers = append(c.timers, timer)
	c.armedC.Broadcast()
	return timer
}

func (t *stepTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := t.armed
	t.armed = false
	t.clock.timers = slices.DeleteFunc(t.clock.timers, func(other *stepTimer) bool { return other == t })
	return was
}

// Advance moves the clock on, and calls the timers that fall due, in the order of their times.
func (c *stepClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*stepTimer
	kept := c.timers[:0]
	for _, timer := range c.timers {
		if timer.armed && !timer.at.After(c.now) {
			timer.armed = false
			due = append(due, timer)
		} else {
			kept = append(kept, timer)
		}
	}
	c.timers = kept
	c.mu.Unlock()
	sort.SliceStable(due, func(i, j int) bool { return due[i].at.Before(due[j].at) })
	for _, timer := range due {
		timer.call()
	}
}

// waitArmed blocks until at least n timers are armed: the call that arms one runs on a goroutine of its own.
func (c *stepClock) waitArmed(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.timers) < n {
		c.armedC.Wait()
	}
}

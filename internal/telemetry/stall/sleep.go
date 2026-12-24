package stall

import (
	"sync"
	"time"
)

// Sleep detection settings.
const (
	// sleepSlack is how far one clock may run ahead of another across one stall before the
	// stall is taken to span a system sleep.
	sleepSlack = time.Second
	// resumeGrace is how long after the system wakes a stall is still taken to be part of the
	// wake: the host catching up on timers, the disk and the network.
	resumeGrace = 5 * time.Second
	// beatLogSize is how many recent beats a detector keeps. A detector reads the last beat
	// before a stall began, which is at most a few beats back.
	beatLogSize = 16
)

// reading is one look at the clocks.
type reading struct {
	// at carries the monotonic reading, which is what the detectors measure on.
	at time.Time
	// wall is the same instant on the wall clock alone.
	wall time.Time
	// awake is how long the system has run without counting sleep, where Go's monotonic clock
	// counts it (Windows); hasAwake is false elsewhere.
	awake    time.Duration
	hasAwake bool
}

func readClocks() reading {
	now := time.Now()
	awake, ok := awakeTime()
	return reading{at: now, wall: now.Round(0), awake: awake, hasAwake: ok}
}

// sleptBetween reports whether the system slept between two readings. On Linux and macOS the
// monotonic clock stops while the system sleeps and the wall clock does not; on Windows the
// monotonic clock keeps counting and the awake clock stops.
func sleptBetween(from, to reading) bool {
	mono := to.at.Sub(from.at)
	if to.wall.Sub(from.wall)-mono > sleepSlack {
		return true
	}
	return from.hasAwake && to.hasAwake && mono-(to.awake-from.awake) > sleepSlack
}

// beatLog keeps a detector's recent beats, so that a stall can be checked from the beat
// before it began. The beat source writes it; the detector reads it.
type beatLog struct {
	mu    sync.Mutex
	ring  [beatLogSize]reading
	next  int
	count int
}

func (l *beatLog) add(r reading) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ring[l.next] = r
	l.next = (l.next + 1) % beatLogSize
	l.count = min(l.count+1, beatLogSize)
}

// before returns the latest beat at or before t.
func (l *beatLog) before(t time.Time) (reading, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := 1; i <= l.count; i++ {
		r := l.ring[(l.next-i+beatLogSize)%beatLogSize]
		if !r.at.After(t) {
			return r, true
		}
	}
	return reading{at: time.Time{}, wall: time.Time{}, awake: 0, hasAwake: false}, false
}

// suspension is what the system's sleep and wake notices said last. Monitor.mu guards it.
type suspension struct {
	asleep bool
	// slept and woke are when the last notices came; zero when none has.
	slept, woke time.Time
}

// overlaps reports whether the time from start to end touches the last suspension: from the
// sleep notice (or the wake notice, if no sleep notice came before it) until resumeGrace after
// the wake notice, or on without end while the system is going to sleep.
func (s suspension) overlaps(start, end time.Time) bool {
	switch {
	case s.asleep:
		return !end.Before(s.slept)
	case s.woke.IsZero():
		return false
	}
	from := s.woke
	if !s.slept.IsZero() && s.slept.Before(s.woke) {
		from = s.slept
	}
	return !end.Before(from) && !start.After(s.woke.Add(resumeGrace))
}

// SystemSleep tells the monitor that the system is about to sleep: a stall that overlaps the
// sleep, or comes within a few seconds of the wake, is dropped. Nil-safe.
func (m *Monitor) SystemSleep() {
	if m == nil {
		return
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.power.asleep, m.power.slept = true, now
}

// SystemWake tells the monitor that the system has woken. Nil-safe.
func (m *Monitor) SystemWake() {
	if m == nil {
		return
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.power.asleep, m.power.woke = false, now
}

// suspended reports whether the time from start to end overlaps a system sleep or the wake
// after it, by the system's notices.
func (m *Monitor) suspended(start, end time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.power.overlaps(start, end)
}

// Slept reports whether the system slept, or was waking, between from and to, two readings of
// time.Now: by the clocks, as a stall is checked, and by the system's sleep and wake notices.
// It is for a delay measured outside the detectors, such as the IPC heartbeat's round trip, so
// that a webview stall is dropped where a detector's stall would be. Without the awake clock
// it cannot see a sleep on Windows from the clocks alone; the notices still tell. Nil-safe: a
// nil monitor checks the clocks alone.
func (m *Monitor) Slept(from, to time.Time) bool {
	wall := func(t time.Time) reading {
		return reading{at: t, wall: t.Round(0), awake: 0, hasAwake: false}
	}
	if sleptBetween(wall(from), wall(to)) {
		return true
	}
	return m != nil && m.suspended(from, to)
}

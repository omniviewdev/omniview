//go:build !windows

package terminal

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// A terminal outlives the stream that held it. When the stream ends the terminal is DETACHED: nobody holds it, its shell runs on
// into the ring, and a lease runs. A stream that shows the capability takes it over (channel_serve.go), and the lease ends. A
// lease that runs out ends the terminal as a close does.

// errEndingByItself says an attach found a terminal whose shell ended by itself: it is ending, and will leave
// its end for the page that is attaching.
var errEndingByItself = errors.New("the terminal is ending by itself")

// resolveLease reads how long a terminal is kept once no stream holds it: the default when the opener gave none. One below zero
// and one over the most are refused, naming the field.
func resolveLease(ms int) (time.Duration, error) {
	switch {
	case ms < 0 || ms > int(LeaseMax/time.Millisecond):
		return 0, invalidError(fmt.Sprintf("lease_ms must be from 0 to %d; got %d.", int(LeaseMax/time.Millisecond), ms))
	case ms == 0:
		return LeaseDefault, nil
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// ---- the output ----

// next is the offset of the next byte the shell will write: the length of its output so far.
func (s *session) next() uint64 {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	return s.ring.end
}

// noteSize is told, by the pty device, of a size it applied, and logs it at the offset of the output written so
// far.
func (s *session) noteSize(rows, cols uint16) {
	s.outMu.Lock()
	defer s.outMu.Unlock()
	s.ring.noteSize(Size{Cols: int(cols), Rows: int(rows)})
}

// ---- the lease ----

// armLeaseLocked starts the lease of a terminal that nobody holds: it is detached, and it ends at the end of the lease unless
// something takes it first. A lease that is running is replaced. The caller holds s.mu.
func (s *session) armLeaseLocked(lease time.Duration) {
	if s.leaseTimer != nil {
		s.leaseTimer.Stop()
	}
	s.detached = true
	s.leaseGen++
	gen := s.leaseGen
	s.leaseEnd = s.clock.Now().Add(lease)
	s.leaseTimer = s.clock.AfterFunc(lease, func() { s.expire(gen) })
}

// expire is what a lease that ran out does: end the terminal the way a close does, unless the lease is no longer
// the one that applies (a page attached, or the terminal is already ending). Whether it still applies and
// whether the terminal is ended are decided in one step under s.mu, so that an attach and an expiry that come
// together have exactly one winner.
func (s *session) expire(gen uint64) {
	s.mu.Lock()
	if gen != s.leaseGen || !s.detached || s.fate.set || s.ending.Load() {
		s.mu.Unlock()
		return
	}
	s.fate = fate{set: true, closedBy: ClosedByDetachTimeout, failure: nil}
	s.mu.Unlock()
	s.startClose()
}

// stopLease ends whatever lease is running, for good: the terminal is gone.
func (s *session) stopLease() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leaseGen++
	if s.leaseTimer != nil {
		s.leaseTimer.Stop()
		s.leaseTimer = nil
	}
}

// awaitDone waits, for at most wait, for the session to be gone.
func (s *session) awaitDone(wait time.Duration) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-s.done:
	case <-timer.C:
	}
}

// ---- what is left of a terminal that ended ----

// tombstone is the end of a terminal that ended by itself, and what it wrote: the page that comes back reads how it ended, for what is
// left of the lease it was kept under. It is reached by the terminal's capability and by nothing else.
type tombstone struct {
	id         string
	capability capability
	info       Session
	ring       *replayRing
	end        End
	until      time.Time
	labels     map[string]string
	params     map[string]string
}

// endCopy is how the tombstone ended, as a copy that shares nothing with it: what a caller does to what it was given is its own.
func (t *tombstone) endCopy() *End {
	end := t.end.clone()
	return &end
}

// keepTombstone remembers how a terminal ended when its shell ended by itself (a close of the host's has nothing to tell). At most
// ChannelTombstoneLimit ends are kept, the oldest goes first, and each is freed by a timer when its lease is over.
func (m *Manager) keepTombstone(s *session, end End) {
	if end.Reason == EndClosed {
		return
	}
	s.outMu.Lock()
	frozen := s.ring.freeze()
	s.outMu.Unlock()
	now := m.clock.Now()
	t := &tombstone{
		id: s.id, capability: s.channel.capability, info: s.info, ring: frozen, end: end, until: s.tombstoneUntil(now),
		labels: s.labels, params: s.params,
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneTombstonesLocked(now)
	m.tombs = append(m.tombs, t)
	if excess := len(m.tombs) - ChannelTombstoneLimit; excess > 0 {
		m.tombs = slices.Delete(m.tombs, 0, excess)
	}
	m.armTombstoneTimerLocked(now)
}

// tombstoneUntil is when the tombstone of the terminal is forgotten: at the end of the lease that runs, or its own lease from now
// when a stream held it.
func (s *session) tombstoneUntil(now time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached {
		return s.leaseEnd
	}
	return now.Add(s.lease)
}

// pruneTombstonesLocked forgets the tombstones whose lease has passed. The caller holds m.mu.
func (m *Manager) pruneTombstonesLocked(now time.Time) {
	m.tombs = slices.DeleteFunc(m.tombs, func(t *tombstone) bool { return !now.Before(t.until) })
}

// armTombstoneTimerLocked leaves one timer, waiting for the tombstone that expires first, or none when there is
// no tombstone to wait for or the host is shutting down. The caller holds m.mu.
func (m *Manager) armTombstoneTimerLocked(now time.Time) {
	if m.tombTimer != nil {
		m.tombTimer.Stop()
		m.tombTimer = nil
	}
	if m.closing.Load() || len(m.tombs) == 0 {
		return
	}
	first := m.tombs[0].until
	for _, t := range m.tombs[1:] {
		if t.until.Before(first) {
			first = t.until
		}
	}
	m.tombTimer = m.clock.AfterFunc(max(first.Sub(now), 0), m.expireTombstones)
}

// expireTombstones is what the timer does: free the tombstones whose lease is over, and wait for the next.
func (m *Manager) expireTombstones() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock.Now()
	m.pruneTombstonesLocked(now)
	m.armTombstoneTimerLocked(now)
}

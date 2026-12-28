//go:build !windows

package terminal

import (
	"bytes"
	"math/rand/v2"
	"runtime"
	"sync"
	"time"
)

// The tests drive a shell by its id through the helpers below, where a page would use its stream: what they test is the shell and not
// the stream.

// watcher is told every byte the host reads of each terminal, in order, and then how the terminal ended.
type watcher interface {
	Output(id string, data []byte)
	Closed(id string, end End)
}

// watchWith gives to everything the host reads of the terminals of m and how each ended.
func watchWith(m *Manager, to watcher) *Manager {
	m.tee, m.onEnded = func(id string, data []byte) { to.Output(id, bytes.Clone(data)) }, to.Closed
	return m
}

// liveByID is a terminal that is running.
func (m *Manager) liveByID(id string) (*session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if s := m.sessions[id]; s != nil && !s.ending.Load() {
		return s, nil
	}
	return nil, ChannelNotFound()
}

// do applies an operation to a terminal's input queue and returns when it has been applied or refused.
func (m *Manager) do(id string, o *op) error {
	s, err := m.liveByID(id)
	if err != nil {
		return err
	}
	for {
		room, admitErr := s.queue.admitOrWait(o)
		if admitErr == nil {
			return <-o.done
		}
		if room == nil {
			return admitErr
		}
		<-room
	}
}

func (m *Manager) writeTo(id string, data []byte) error { return m.do(id, writeOp(data)) }

func (m *Manager) resizeTo(id string, rows, cols int) error {
	r, c, err := checkSize(rows, cols)
	if err != nil {
		return err
	}
	return m.do(id, resizeOp(r, c))
}

// capOf is the capability of a terminal the manager knows, running or ended, or an empty one, which opens nothing.
func (m *Manager) capOf(id string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if s := m.sessions[id]; s != nil {
		return s.channel.capability.reveal()
	}
	for _, t := range m.tombs {
		if t.id == id {
			return t.capability.reveal()
		}
	}
	return ""
}

func (m *Manager) closeByID(id string) error              { return m.CloseChannel(m.capOf(id)) }
func (m *Manager) busyByID(id string) (Foreground, error) { return m.ChannelBusy(m.capOf(id)) }
func (m *Manager) cwdByID(id string) (Directory, error)   { return m.ChannelCwd(m.capOf(id)) }

// tombstoneCount is how many ended terminals the manager remembers.
func (m *Manager) tombstoneCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.tombs)
}

// tombstoneTimerArmed says whether the manager waits to free the tombstone that expires first.
func (m *Manager) tombstoneTimerArmed() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.tombTimer != nil
}

// heapInUse is the live heap after two collections, when nothing allocates while it is read. A goroutine that allocates meanwhile (a
// pump that reads a flood) is counted for what it allocated during the collections and since: the reading then grows with the time the
// machine takes to run them, and not with what anything keeps.
// waitForNoScan waits until no close ladder is reading the process table: a scan holds the table in the heap and a few descriptors of
// /proc for a moment, and a reading of either taken then would measure the scan and not what the host keeps.
func waitForNoScan() {
	for deadline := time.Now().Add(settle); scansRunning.Load() > 0 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
}

func heapInUse() uint64 {
	waitForNoScan()
	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc
}

// jitter waits a number of scheduler turns, so that two goroutines that start together meet in different places.
func jitter(rng *rand.Rand) {
	for range rng.IntN(60) {
		runtime.Gosched()
	}
}

func allStacks() string {
	buf := make([]byte, 1<<20)
	return string(buf[:runtime.Stack(buf, true)])
}

// state is what a test reads of the session's lease at one moment: whether nobody holds the terminal, and whether the lease runs.
func (s *session) state() (bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detached, s.leaseTimer != nil
}

// holds is everything the ring holds.
func (r *replayRing) holds() []byte {
	parts, _ := r.slices(r.start(), r.kept)
	return bytes.Join(parts, nil)
}

// pauser stops the reader of a terminal right after a read that holds a mark, until it is let go.
type pauser struct {
	to      watcher
	mark    []byte
	reached chan struct{}
	letGo   chan struct{}
	once    sync.Once
}

func newPauser(to watcher, mark string) *pauser {
	return &pauser{to: to, mark: []byte(mark), reached: make(chan struct{}), letGo: make(chan struct{}), once: sync.Once{}}
}

func (p *pauser) Output(id string, data []byte) {
	p.to.Output(id, data)
	if bytes.Contains(data, p.mark) {
		p.once.Do(func() { close(p.reached) })
		<-p.letGo
	}
}

func (p *pauser) Closed(id string, end End) { p.to.Closed(id, end) }

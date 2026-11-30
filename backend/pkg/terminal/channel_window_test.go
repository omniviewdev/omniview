//go:build !windows

package terminal

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A channel terminal lives as long as the window that holds it (#693, decided by the owner): the host keeps it, with no lease, while that
// window exists, a hidden one included, and the lease starts when the window is retired. These tests move the manager's clock and
// the realm's retirement by hand; no outcome is decided by a duration of the wall clock.

// fakeWindows is the realm as the manager asks of it: the windows that are alive, and the retirement signal that the host hands to
// Manager.WindowRetired.
type fakeWindows struct {
	mu    sync.Mutex
	alive map[Owner]bool
	m     *Manager
}

func newFakeWindows(m *Manager, alive ...Owner) *fakeWindows {
	w := &fakeWindows{mu: sync.Mutex{}, alive: map[Owner]bool{}, m: m}
	for _, one := range alive {
		w.alive[one] = true
	}
	m.SetWindowLife(w)
	return w
}

func (w *fakeWindows) Live(window Owner) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.alive[window]
}

// retire is what the realm does: the window is refused first, then its retirement is announced.
func (w *fakeWindows) retire(window Owner) {
	w.mu.Lock()
	delete(w.alive, window)
	w.mu.Unlock()
	w.m.WindowRetired(window)
}

// windowedFake is a stream that came from a window.
type windowedFake struct {
	*fakeChannel
	window Owner
}

func (f windowedFake) Window() Owner { return f.window }

// attachFrom opens a stream from window and serves it.
func (m *Manager) attachFrom(t *testing.T, window Owner, capability string, from *uint64) *chanPage {
	t.Helper()
	f := newFakeChannel(t)
	p := newChanPage(t, f, 0)
	served := make(chan struct{})
	p.served = served
	go p.run()
	go func() {
		defer close(served)
		m.ServeChannel(windowedFake{fakeChannel: f, window: window})
	}()
	f.pageSend(attachFrame(capability, from))
	return p
}

// letGo ends the stream of a page (one that is hidden for good, or whose socket dropped): the terminal is detached.
func (m *Manager) letGo(t *testing.T, page *chanPage) {
	t.Helper()
	page.waitReady()
	page.close()
	page.waitServed()
}

const (
	windowA = "window-a"
	windowB = "window-b"
)

// A dropped stream of a window that is alive leaves the terminal with no lease: 60 minutes of the manager's clock pass, nothing
// ends it, and the capability attaches it again, byte for byte.
func TestADroppedStreamOfALivingWindowLeavesNoLease(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	clock := withFakeClock(m)
	newFakeWindows(m, windowA)
	info := m.startChannel(t, `printf 'before\n'; sleep 600`, Options{})
	s := m.chanOf(t, info)
	page := m.attachFrom(t, windowA, info.Cap, nil)
	page.waitBytes(len("before\r\n"))
	m.letGo(t, page)

	guarded(t, "living-window-no-lease", func() {
		_, _, leaseRunning, _ := s.state()
		assert.False(t, leaseRunning, "no lease runs while the window that held the terminal exists")
		listed, err := m.ListChannels([]string{info.Cap})
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.False(t, listed[0].Attached)
		assert.Zero(t, listed[0].LeaseExpiresUnixMs, "and the list says there is none")
	})
	clock.Advance(60 * time.Minute)
	assert.False(t, s.settled().set, "an hour later it is still there")
	assert.False(t, gone(info.PID))

	back := m.attachFrom(t, windowA, info.Cap, nil)
	back.waitReady()
	assert.Equal(t, "before\r\n", string(back.waitBytes(len("before\r\n")).bytes()), "and a stream that shows the capability is handed what it lacks")
}

// The window is retired: the lease starts then, from the retirement, and ends the terminal at its length.
func TestTheRetirementOfTheWindowStartsTheLeaseAndItEndsTheTerminal(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	clock := withFakeClock(m)
	windows := newFakeWindows(m, windowA)
	info := m.startChannel(t, `sleep 600`, Options{})
	s := m.chanOf(t, info)
	m.letGo(t, m.attachFrom(t, windowA, info.Cap, nil))
	clock.Advance(60 * time.Minute)

	windows.retire(windowA)
	guarded(t, "retirement-starts-lease", func() {
		_, _, leaseRunning, _ := s.state()
		assert.True(t, leaseRunning, "the lease runs from the retirement")
		listed, err := m.ListChannels([]string{info.Cap})
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.Equal(t, clock.Now().Add(LeaseDefault).UnixMilli(), listed[0].LeaseExpiresUnixMs)
	})
	clock.Advance(LeaseDefault - time.Millisecond)
	assert.False(t, s.settled().set, "kept until the lease is over")
	clock.Advance(2 * time.Millisecond)
	guarded(t, "retirement-starts-lease", func() {
		require.Eventually(t, func() bool { return s.settled().closedBy == ClosedByDetachTimeout }, settle, time.Millisecond, "five minutes after the retirement it ended")
		requireGone(t, info.PID, "a terminal whose window was retired")
	})
}

// A stream that attaches before the lease is over takes the terminal and ends the lease, as it always did.
func TestAStreamThatComesBackBeforeTheLeaseOfARetiredWindowIsOverKeepsTheTerminal(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	clock := withFakeClock(m)
	windows := newFakeWindows(m, windowA, windowB)
	info := m.startChannel(t, `sleep 600`, Options{})
	s := m.chanOf(t, info)
	m.letGo(t, m.attachFrom(t, windowA, info.Cap, nil))
	windows.retire(windowA)
	clock.Advance(LeaseDefault - time.Second)

	page := m.attachFrom(t, windowB, info.Cap, nil)
	page.waitReady()
	clock.Advance(time.Hour)
	assert.False(t, s.settled().set)
	assert.False(t, gone(info.PID))
}

// A take-over by another window moves the terminal to it: the first window's retirement does not touch it, and the new window's does.
func TestATakeOverMovesTheHoldToTheWindowOfTheNewStream(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	clock := withFakeClock(m)
	windows := newFakeWindows(m, windowA, windowB)
	info := m.startChannel(t, `sleep 600`, Options{})
	s := m.chanOf(t, info)
	first := m.attachFrom(t, windowA, info.Cap, nil)
	first.waitReady()
	second := m.attachFrom(t, windowB, info.Cap, nil)
	second.waitReady()
	first.waitFor("taken over", func(st pageState) bool { return st.takenOver > 0 })

	windows.retire(windowA)
	_, _, leaseRunning, _ := s.state()
	assert.False(t, leaseRunning, "the window that lost the terminal is not the one that holds it")
	second.close()
	second.waitServed()
	guarded(t, "takeover-moves-window", func() {
		_, _, leaseRunning, _ = s.state()
		assert.False(t, leaseRunning, "the new window holds it: its dropped stream starts no lease")
	})
	clock.Advance(time.Hour)
	assert.False(t, s.settled().set)

	windows.retire(windowB)
	clock.Advance(LeaseDefault + time.Millisecond)
	require.Eventually(t, func() bool { return s.settled().closedBy == ClosedByDetachTimeout }, settle, time.Millisecond)
}

// The window is retired while its stream is still up: the stream's end then starts the lease, because the window is gone.
func TestAStreamThatEndsAfterItsWindowWasRetiredStartsTheLease(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	clock := withFakeClock(m)
	windows := newFakeWindows(m, windowA)
	info := m.startChannel(t, `sleep 600`, Options{})
	s := m.chanOf(t, info)
	page := m.attachFrom(t, windowA, info.Cap, nil)
	page.waitReady()

	windows.retire(windowA)
	_, _, leaseRunning, _ := s.state()
	assert.False(t, leaseRunning, "a terminal that a stream holds runs no lease")
	page.close()
	page.waitServed()
	guarded(t, "dead-window-lease", func() {
		_, _, leaseRunning, _ = s.state()
		assert.True(t, leaseRunning, "the stream let go of a terminal whose window is gone")
	})
	clock.Advance(LeaseDefault + time.Millisecond)
	require.Eventually(t, func() bool { return s.settled().closedBy == ClosedByDetachTimeout }, settle, time.Millisecond)
}

// Two terminals of one window, one of them attached again by a stream of the same window: the retirement starts the lease of the one
// that no stream holds and leaves the held one alone until its stream ends.
func TestTwoTerminalsOfOneWindowAreEachDecidedByTheirOwnStream(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	clock := withFakeClock(m)
	windows := newFakeWindows(m, windowA)
	one := m.startChannel(t, `sleep 600`, Options{})
	two := m.startChannel(t, `sleep 600`, Options{})
	s1, s2 := m.chanOf(t, one), m.chanOf(t, two)
	m.letGo(t, m.attachFrom(t, windowA, one.Cap, nil))
	m.letGo(t, m.attachFrom(t, windowA, two.Cap, nil))
	clock.Advance(time.Hour)
	again := m.attachFrom(t, windowA, one.Cap, nil)
	again.waitReady()

	windows.retire(windowA)
	_, _, lease1, _ := s1.state()
	_, _, lease2, _ := s2.state()
	assert.False(t, lease1, "the terminal a stream holds has no lease yet")
	assert.True(t, lease2, "the one that nobody holds starts it at the retirement")
	clock.Advance(LeaseDefault + time.Millisecond)
	require.Eventually(t, func() bool { return s2.settled().closedBy == ClosedByDetachTimeout }, settle, time.Millisecond)
	requireGone(t, two.PID, "the terminal that was let go")
	assert.False(t, s1.settled().set, "the one that is held is not ended by the lease of the other")
	assert.False(t, gone(one.PID))
}

// A stream with no window (server mode with no page, a window the realm refuses) keeps the lease of old, whatever the realm says of
// other windows.
func TestAStreamWithNoWindowKeepsTheLeaseOfOld(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	clock := withFakeClock(m)
	newFakeWindows(m, windowA)
	info := m.startChannel(t, `sleep 600`, Options{})
	s := m.chanOf(t, info)
	m.letGo(t, m.attach(t, info.Cap, nil))
	guarded(t, "no-window-lease", func() {
		_, _, leaseRunning, _ := s.state()
		assert.True(t, leaseRunning, "a terminal that never had a window is kept for its lease")
	})
	clock.Advance(LeaseDefault + time.Millisecond)
	require.Eventually(t, func() bool { return s.settled().closedBy == ClosedByDetachTimeout }, settle, time.Millisecond)
}

// A manager that was never told of windows (a build with no realm) keeps the lease of old for a stream that names a window.
func TestAManagerWithNoRealmKeepsTheLeaseOfOld(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	clock := withFakeClock(m)
	info := m.startChannel(t, `sleep 600`, Options{})
	s := m.chanOf(t, info)
	m.letGo(t, m.attachFrom(t, windowA, info.Cap, nil))
	_, _, leaseRunning, _ := s.state()
	assert.True(t, leaseRunning)
	clock.Advance(LeaseDefault + time.Millisecond)
	require.Eventually(t, func() bool { return s.settled().closedBy == ClosedByDetachTimeout }, settle, time.Millisecond)
}

// A window the realm does not hold (one it never admitted) is no window for the terminal.
func TestAWindowTheRealmDoesNotHoldKeepsNoTerminal(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	clock := withFakeClock(m)
	newFakeWindows(m)
	info := m.startChannel(t, `sleep 600`, Options{})
	s := m.chanOf(t, info)
	m.letGo(t, m.attachFrom(t, windowA, info.Cap, nil))
	_, _, leaseRunning, _ := s.state()
	assert.True(t, leaseRunning)
	clock.Advance(LeaseDefault + time.Millisecond)
	require.Eventually(t, func() bool { return s.settled().closedBy == ClosedByDetachTimeout }, settle, time.Millisecond)
}

// Host shutdown ends a terminal that a living window holds with no lease, as it ends every terminal.
func TestShutdownEndsATerminalThatALivingWindowKeeps(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	withFakeClock(m)
	newFakeWindows(m, windowA)
	info := m.startChannel(t, `sleep 600`, Options{})
	s := m.chanOf(t, info)
	m.letGo(t, m.attachFrom(t, windowA, info.Cap, nil))
	_, _, leaseRunning, _ := s.state()
	require.False(t, leaseRunning)

	m.Shutdown()
	assert.Equal(t, ClosedByShutdown, s.settled().closedBy)
	requireGone(t, info.PID, "a terminal kept by a window when the host quits")
}

//go:build !windows

package terminal

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A stream that let the terminal go is told no applied either. Nothing displaced it, so its sender, when it looks before the
// stream is stopped, finds the count with the input of the next holder in it, which has the same writer.
func TestAStreamThatLetTheTerminalGoIsToldNothingOfTheNextHoldersInput(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	info := m.startChannel(t, `stty -echo -opost; exec sleep 600`, Options{})
	s := m.chanOf(t, info)
	s.useDevice(&countingDevice{})
	f := newFakeChannel(t)
	gone := newChannelConn(f, m.clock)
	gone.writerID = writerID(0)
	_, err := s.claim(gone, nil)
	require.NoError(t, err)
	m.release(s, gone)

	next := m.attach(t, info.Cap, nil)
	next.waitReady()
	next.input("y")
	next.waitFor("the input applied", func(st pageState) bool { return len(st.applied) == 1 })

	goesOn := (&sender{m: m, s: s, c: gone, reported: gone.reported}).step()

	guarded(t, "storm-applied", func() {
		assert.Zero(t, f.sends, "it does not hold the terminal, so it is sent no applied")
		assert.False(t, goesOn, "and its sender has nothing left to do")
	})
}

// A displaced stream is told no applied, also when the takeover and a write of the new holder, which has the same writer, land
// between the two looks of its sender: whether it still holds the terminal, and what the writer has had applied.
func TestASenderThatIsDisplacedAsItLooksIsToldNothingOfTheNewHoldersInput(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	var armed atomic.Bool
	held, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	let := func() { once.Do(func() { close(release) }) }
	m.onAppliedLook = func() {
		if armed.CompareAndSwap(true, false) {
			close(held)
			<-release
		}
	}
	info := m.startChannel(t, `stty -echo -opost; exec sleep 600`, Options{})
	m.chanOf(t, info).useDevice(&countingDevice{})
	t.Cleanup(let)
	old := m.attach(t, info.Cap, nil)
	old.waitReady()

	armed.Store(true)
	old.ack(0) // wakes the sender of the stream that holds the terminal
	<-held
	next := m.attach(t, info.Cap, nil)
	next.waitReady()
	next.input("y")
	next.waitFor("the input applied", func(st pageState) bool { return len(st.applied) == 1 })
	let()

	st := old.waitFor("taken-over", func(st pageState) bool { return st.takenOver == 1 })
	assert.Empty(t, st.applied, "it sent nothing, and it lost the terminal before the input was applied")
}

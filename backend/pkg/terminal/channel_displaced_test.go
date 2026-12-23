//go:build !windows

package terminal

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
)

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

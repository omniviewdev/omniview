package plugin

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// What readRecords does for the starts that read the credential records (credential_binding_records.go), with a read that waits for
// what a test lets go: the turn that the starts take to read, and the start that has it leaving while its read goes on.

// parkedRead is a read of the records that waits until the test lets it go, and counts the reads that began and the most that were
// inside at once.
type parkedRead struct {
	began, inside, most atomic.Int32
	entered             chan struct{}
	freed               chan struct{}
	freedBy             sync.Once
}

func newParkedRead() *parkedRead {
	return &parkedRead{entered: make(chan struct{}, 8), freed: make(chan struct{})}
}

func (p *parkedRead) free() { p.freedBy.Do(func() { close(p.freed) }) }

func (p *parkedRead) read() error {
	p.began.Add(1)
	inside := p.inside.Add(1)
	for {
		most := p.most.Load()
		if inside <= most || p.most.CompareAndSwap(most, inside) {
			break
		}
	}
	p.entered <- struct{}{}
	<-p.freed
	p.inside.Add(-1)
	return nil
}

// A start that waits for the turn of the reads leaves when its own context ends, whoever is ahead of it, and so does the start that
// has the turn: its read goes on, and keeps the turn until it is done, so that no other read is inside while it is. The starts that
// were behind it read then, one at a time, and each is told what its read answered.
func TestTheStartsThatWaitToReadTheRecordsLeaveWhenTheirContextsEndAndNoMoreThanOneReadIsEverInside(t *testing.T) {
	var b credentialBinds
	read := newParkedRead()
	t.Cleanup(read.free)
	newStart := func() (context.CancelFunc, <-chan error) {
		ctx, end := context.WithCancel(t.Context())
		answer := make(chan error, 1)
		go func() { answer <- b.readRecords(ctx, read.read) }()
		return end, answer
	}
	endFirst, first := newStart()
	receive(t, read.entered, "the first start's read to be inside")
	endSecond, second := newStart()
	endThird, third := newStart()
	endFourth, fourth := newStart()
	defer endFourth()
	require.EqualValues(t, 1, read.began.Load(), "the starts that wait for the turn have not read")

	endThird()
	require.ErrorIs(t, receive(t, third, "the start whose context ended while it waited for the turn"), context.Canceled)
	endSecond()
	require.ErrorIs(t, receive(t, second, "the second start"), context.Canceled)
	require.EqualValues(t, 1, read.began.Load(), "and none of them read")
	select {
	case err := <-first:
		require.FailNow(t, "the first start returned while its read waits and its context goes on", "%v", err)
	case err := <-fourth:
		require.FailNow(t, "the fourth start returned while its context goes on", "%v", err)
	default:
	}

	endFirst()
	require.ErrorIs(t, receive(t, first, "the start that has the turn, whose context ended"), context.Canceled)
	require.EqualValues(t, 1, read.inside.Load(), "its read goes on")
	require.EqualValues(t, 1, read.began.Load(), "and the turn is still its: no other read began")

	read.free()

	require.NoError(t, receive(t, fourth, "the start that was behind it, once its read was done"))
	require.EqualValues(t, 1, read.most.Load(), "no more than one read was ever inside")
	require.EqualValues(t, 2, read.began.Load(), "and the starts that left did not read")
}

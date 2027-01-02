package logengine_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/logengine"
)

// blocks sends n blocks of lines, each a second after the one before.
func (s *session) blocks(n int) {
	s.t.Helper()
	lines := make([]ln, logengine.MaxBlockLines)
	for i := range lines {
		lines[i] = ln{source: "a", ms: int64(i), text: fmt.Sprintf("%0100d", i)}
	}
	for range n {
		s.clock.advance(time.Second)
		s.send(lines...)
	}
}

// gone is how many blocks the log let go of.
func (s *session) gone() int {
	s.t.Helper()
	page, err := s.log.Read(0, 1, 1)
	require.NoError(s.t, err)
	return int(page.First-1) / logengine.MaxBlockLines
}

// crowd is logs of an engine that has room for three blocks and a half.
func crowd(t *testing.T, logs int) (*logengine.Engine, []*session) {
	t.Helper()
	c := newClock()
	engine := logengine.New(logengine.MaxBlockLines*120*7/2, c.clock())
	sessions := make([]*session, logs)
	for i := range sessions {
		sessions[i] = newSession(t, engine.Open(), c)
	}
	return engine, sessions
}

func TestOverBudgetTheOldestBlockOfAllLogsGoes(t *testing.T) {
	_, s := crowd(t, 3)
	s[1].blocks(1)
	s[0].blocks(1)
	s[2].blocks(1)
	assert.Equal(t, []int{0, 0, 0}, []int{s[0].gone(), s[1].gone(), s[2].gone()})
	s[2].blocks(1)
	assert.Equal(t, []int{0, 1, 0}, []int{s[0].gone(), s[1].gone(), s[2].gone()})
	s[2].blocks(2)
	assert.Equal(t, []int{1, 1, 1}, []int{s[0].gone(), s[1].gone(), s[2].gone()})
}

func TestALogThatIsShownLosesItsBlocksLast(t *testing.T) {
	_, s := crowd(t, 2)
	s[0].blocks(2)
	s[0].log.SetShown(true)
	s[1].blocks(2)
	assert.Equal(t, []int{0, 1}, []int{s[0].gone(), s[1].gone()})
	s[1].blocks(1)
	assert.Equal(t, []int{0, 2}, []int{s[0].gone(), s[1].gone()})
	s[0].blocks(2)
	gone := s[0].gone()
	assert.Positive(t, gone, "when no other log has any, its own go")
	assert.Equal(t, 3, s[1].gone())
	s[0].log.SetShown(false)
	s[1].blocks(1)
	assert.Greater(t, s[0].gone(), gone)
	assert.Equal(t, 3, s[1].gone())
}

func TestTheOpenBlockOfALogIsNeverLetGoOf(t *testing.T) {
	c := newClock()
	engine := logengine.New(1, c.clock())
	s := newSession(t, engine.Open(), c)
	s.fill(1, logengine.MaxBlockLines-1)
	assert.Len(t, s.lines(), logengine.MaxBlockLines-1)
	s.fill(logengine.MaxBlockLines, 2)
	assert.Equal(t, []string{fmt.Sprintf("%010d", logengine.MaxBlockLines+1)}, s.shown())
}

func TestAReaderThatFellBehindKnowsHowManyLinesAreGone(t *testing.T) {
	_, s := crowd(t, 1)
	changed, stop := s[0].log.Watch()
	defer stop()
	s[0].blocks(5)
	<-changed
	page, err := s[0].log.Read(10, 1, 1000)
	require.NoError(t, err)
	assert.Equal(t, uint64(2*logengine.MaxBlockLines+1), page.First)
	assert.Equal(t, page.First, page.Lines[0].Number)
	_, err = s[0].log.Detail(10)
	require.ErrorIs(t, err, logengine.ErrNotHeld)
}

func TestASourceThatLeftGoesWithItsLastLine(t *testing.T) {
	_, s := crowd(t, 1)
	s[0].send(at("gone", 1))
	s[0].blocks(1)
	s[0].retire("gone")
	assert.Contains(t, s[0].sources(), "gone")
	s[0].blocks(3)
	require.NotZero(t, s[0].gone())
	assert.NotContains(t, s[0].sources(), "gone")
}

func TestWhatIsCountedIsWhatTheHeapHolds(t *testing.T) {
	c := newClock()
	before := heap()
	engine := logengine.New(logengine.DefaultBudget, c.clock())
	random := rand.New(rand.NewPCG(1, 2))
	logs := make([]*session, 6)
	for i := range logs {
		logs[i] = newSession(t, engine.Open(), c)
		logs[i].know("a", "b")
		logs[i].log.SetShown(i%2 == 0)
		for range 50 + 40*i {
			lines := make([]ln, benchRows)
			for at := range lines {
				lines[at] = ln{source: []string{"a", "b"}[at%2], ms: int64(at), text: strings.Repeat("x", 20+random.IntN(400))}
			}
			logs[i].send(lines...)
			c.advance(10 * time.Millisecond)
		}
	}
	got := heap() - before
	assert.InEpsilon(t, got, engine.Used(), 0.15)
	runtime.KeepAlive(logs)
	for _, s := range logs {
		s.log.Close()
	}
	assert.Zero(t, engine.Used())
}

// follow reads the log to its end each time that it changed, as each kind of reader does.
func follow(t *testing.T, log *logengine.Log, done <-chan struct{}) {
	changed, stop := log.Watch()
	defer stop()
	next := uint64(1)
	for {
		select {
		case <-done:
			return
		case <-changed:
		}
		page, err := log.Read(next, 1<<20, 1<<30)
		_, back := log.ReadBack(next, 700, 1<<20)
		_, counted := log.Histogram(base, base+10_000_000, 1_000_000)
		_, listed := log.Sources()
		if err = errors.Join(err, back, counted, listed); err != nil {
			t.Error(err)
			return
		}
		for i, line := range page.Lines {
			assert.Equal(t, max(next, page.First)+uint64(i), line.Number)
			assert.Len(t, line.Text, 100)
		}
		next = page.Next
	}
}

func TestReadersMayReadWhileTheLinesCome(t *testing.T) {
	_, s := crowd(t, 2)
	done := make(chan struct{})
	var readers, writers sync.WaitGroup
	for range 3 {
		readers.Go(func() { follow(t, s[0].log, done) })
	}
	// The other log takes the blocks of the one that is read.
	for _, each := range s {
		writers.Go(func() {
			lines := make([]ln, benchRows)
			for i := range lines {
				lines[i] = ln{source: "a", ms: int64(i), text: fmt.Sprintf("%0100d", i)}
			}
			for range 200 {
				each.send(lines...)
			}
		})
	}
	writers.Wait()
	close(done)
	readers.Wait()
	assert.NotZero(t, s[0].gone()+s[1].gone())
}

func TestTheMemoryStaysInTheBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: two million lines")
	}
	const budget = 32 << 20
	c := newClock()
	before := heap()
	engine := logengine.New(budget, c.clock())
	logs := make([]*session, 4)
	for i := range logs {
		logs[i] = newSession(t, engine.Open(), c)
	}
	sources := []int{1, 1, 5, 20}
	for round := range 2_000_000 / (64 * benchRows * len(logs)) {
		for i, s := range logs {
			for _, frame := range frames(s, sources[i], 64) {
				s.log.Frame(frame)
				c.advance(time.Millisecond)
				if engine.Used() > budget {
					t.Fatalf("%d bytes are held in round %d", engine.Used(), round)
				}
			}
		}
	}
	assert.Greater(t, engine.Used(), int64(budget*9/10), "the budget is used")
	assert.Less(t, heap()-before, int64(budget*115/100))
	runtime.KeepAlive(logs)
}

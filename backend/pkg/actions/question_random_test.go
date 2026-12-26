package actions

import (
	"context"
	"math/rand/v2"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// roughApprover answers when it is told to, and does not always let go of a question that was taken down.
type roughApprover struct {
	answer  chan bool
	letGo   chan struct{}
	stay    atomic.Bool
	exit    atomic.Bool
	asked   chan string
	settled atomic.Bool
	// last is the question that was put to it last: the one on the screen.
	last atomic.Value
}

func (a *roughApprover) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	a.last.Store(req.ID)
	if a.settled.Load() {
		a.asked <- req.Title
		return true, nil
	}
	select {
	case yes := <-a.answer:
		if a.exit.Load() {
			runtime.Goexit()
		}
		return yes, nil
	case <-ctx.Done():
		if a.stay.Load() {
			<-a.letGo
			return true, nil
		}
		return false, ctx.Err()
	case <-a.letGo:
		return true, nil
	}
}

const lineSequences = 3000

// Whatever happens to the questions of a line, and in whatever order, it is empty when they are gone, and the next question is shown.
func TestTheLineAlwaysShowsTheNextQuestion(t *testing.T) {
	for seed := range uint64(lineSequences) {
		synctest.Test(t, func(t *testing.T) { playLine(t, seed) })
		if t.Failed() {
			t.Fatalf("seed %d", seed)
		}
	}
}

// requireOneFront holds the runs to the screen: at most one says that its question is there, and it is the one there; and nobody waits who goes before it.
func requireOneFront(t *testing.T, line *lane, approver *roughApprover, runs []*askingRecording) {
	t.Helper()
	front := 0
	for _, run := range runs {
		if question := run.shows(); question != "" {
			front++
			require.Equal(t, approver.last.Load(), question, "a run says that another question is on the screen")
		}
	}
	require.LessOrEqual(t, front, 1)
	line.mu.Lock()
	defer line.mu.Unlock()
	if line.open == nil || line.open.shown.Err() != nil {
		return
	}
	for _, waits := range line.waiting {
		require.LessOrEqual(t, line.open.rank, waits.rank)
	}
}

func playLine(t *testing.T, seed uint64) {
	t.Helper()
	random := rand.New(rand.NewPCG(seed, 1))
	approver := &roughApprover{answer: make(chan bool), letGo: make(chan struct{}), asked: make(chan string, 1)}
	var locked atomic.Bool
	var look, slept atomic.Int64
	// To look at the screen takes a while, in which everything else goes on.
	broker := NewBroker(approver, WithPresence(func() bool {
		time.Sleep(time.Duration(look.Load()))
		return !locked.Load()
	}, nil))
	broker.now = func() time.Time { return time.Now().Add(time.Duration(slept.Load())) }

	type window struct {
		scope *invocation.Scope
		ctx   context.Context
		close context.CancelFunc
	}
	windows := make([]window, 3)
	for i := range windows {
		windows[i].scope = invocation.NewScope(invocation.KindWindow)
		windows[i].ctx, windows[i].close = context.WithCancel(admittedAs(t, windows[i].scope))
	}
	var callers []context.CancelFunc
	var runs []*askingRecording
	ask := func(ctx context.Context, kind invocation.Kind) {
		ctx, leave := context.WithCancel(ctx)
		callers = append(callers, leave)
		run := new(askingRecording)
		runs = append(runs, run)
		go broker.Ask(askingAbout(ctx, run), access.Confirmation{Title: "played", Kind: string(kind)})
	}
	events := []func(){
		func() { ask(windows[random.IntN(len(windows))].ctx, invocation.KindWindow) },
		func() {
			from := windows[random.IntN(len(windows))]
			ask(withPageLane(from.ctx, laneRun, from.scope.Principal()), invocation.KindWindow)
		},
		func() {
			ask(admittedAs(t, invocation.ForAgent([]string{"a", "b"}[random.IntN(2)])), invocation.KindAgent)
		},
		func() {
			if len(callers) > 0 {
				callers[random.IntN(len(callers))]()
			}
		},
		func() { windows[random.IntN(len(windows))].close() },
		func() { locked.Store(true) },
		func() { locked.Store(false) },
		func() {
			select {
			case approver.answer <- random.IntN(2) == 0:
			default:
			}
		},
		func() { approver.stay.Store(random.IntN(2) == 0) },
		func() { approver.exit.Store(random.IntN(4) == 0) },
		func() { look.Store(random.Int64N(int64(300 * time.Millisecond))) },
		func() { slept.Add(random.Int64N(int64(5 * time.Second))) },
		func() { time.Sleep(time.Duration(random.Int64N(int64(1500 * time.Millisecond)))) },
		func() { time.Sleep(time.Duration(random.Int64N(int64(confirmationTimeout)))) },
		synctest.Wait,
	}
	for range 5 + random.IntN(40) {
		events[random.IntN(len(events))]()
		synctest.Wait()
		requireOneFront(t, broker.person, approver, runs)
	}

	for _, leave := range callers {
		leave()
	}
	close(approver.letGo)
	locked.Store(false)
	look.Store(0)
	time.Sleep(2 * lineTick)
	synctest.Wait()
	line := broker.person
	require.Nil(t, line.open)
	require.Empty(t, line.waiting)
	require.Empty(t, line.admitted)
	require.Empty(t, line.others)
	require.Empty(t, broker.pageShare)
	require.Empty(t, broker.pageWindows.held)
	require.Empty(t, broker.agents.held)
	require.Zero(t, broker.agents.all)
	require.Empty(t, broker.own.held)

	approver.settled.Store(true)
	approved, reason := broker.Ask(admittedAs(t, invocation.NewScope(invocation.KindWindow)), access.Confirmation{Title: "next", Kind: string(invocation.KindWindow)})
	require.True(t, approved, reason)
	require.Equal(t, "next", <-approver.asked)
}

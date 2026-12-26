package main

import (
	"context"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

func TestQuitPreservesOriginalSystemRequest(t *testing.T) {
	q := new(quitGate)
	require.True(t, q.shouldQuit(true), "do not cancel logout and start an app-only quit")
	q = &quitGate{approve: func() bool { return false }}
	require.False(t, q.shouldQuit(true), "respect the existing quit policy")
}

func TestQuitKeepsDispatchingUntilPluginsRetire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Model a plugin call waiting for a response on the same main loop
		// that must return from shouldQuit before it can deliver the response.
		response := make(chan struct{})
		resumed := make(chan bool, 1)
		approvals, drains := 0, 0
		q := &quitGate{
			approve: func() bool {
				approvals++
				return approvals > 1
			},
			drain: func() {
				drains++
				<-response
			},
		}
		q.resume = func() { resumed <- q.shouldQuit(false) }
		require.False(t, q.shouldQuit(false), "a veto must leave the app running")
		synctest.Wait()
		require.Zero(t, drains)
		require.False(t, q.shouldQuit(false))
		require.False(t, q.shouldQuit(false), "a repeated quit must not wait for or bypass the drain")
		synctest.Wait()
		require.Equal(t, 1, drains)
		require.Empty(t, resumed)
		close(response)
		require.True(t, <-resumed)
		require.Equal(t, 2, approvals, "the resumed quit must not ask for approval twice")
	})
}

// endingGate is a gate whose question and wait are open until the test answers or ctx ends them.
func endingGate() (*quitGate, chan bool, *int, *atomic.Int32, chan bool) {
	answers, resumed := make(chan bool), make(chan bool, 1)
	raised, stops := new(int), new(atomic.Int32)
	q := &quitGate{again: make(chan struct{}), signals: make(chan os.Signal, 1), stopNow: func() { stops.Add(1) }}
	q.prepare = func(ctx context.Context, again <-chan struct{}) bool {
		for {
			select {
			case <-again:
				*raised++
			case answer := <-answers:
				return answer
			case <-ctx.Done():
				return false
			}
		}
	}
	q.resume = func() { resumed <- q.shouldQuit(false) }
	return q, answers, raised, stops, resumed
}

func TestAQuitThatThePersonTakesBackCanBeAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q, answers, raised, stops, resumed := endingGate()
		require.False(t, q.shouldQuit(false))
		synctest.Wait()
		require.False(t, q.shouldQuit(false), "a second request does not get past the question")
		synctest.Wait()
		require.Equal(t, 1, *raised)
		answers <- false
		synctest.Wait()
		require.Empty(t, resumed)

		require.False(t, q.shouldQuit(false))
		answers <- true
		require.True(t, <-resumed)
		require.Zero(t, stops.Load())
	})
}

func TestASystemQuitAsksNothingAndStopsTheOperations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, open := range []bool{false, true} {
			q, _, _, stops, resumed := endingGate()
			if open {
				require.False(t, q.shouldQuit(false))
				synctest.Wait()
			}
			require.True(t, q.shouldQuit(true))
			synctest.Wait() // The question of the person has ended with nothing left to do.
			require.EqualValues(t, 1, stops.Load())
			require.Empty(t, resumed)
		}
	})
}

func TestASignalWinsOverTheQuestionWheneverItComes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, open := range []bool{false, true} {
			q, _, _, stops, resumed := endingGate()
			go q.hear()
			if open {
				require.False(t, q.shouldQuit(false))
				synctest.Wait()
			}
			q.signals <- syscall.SIGTERM
			require.True(t, <-resumed)
			require.EqualValues(t, 1, stops.Load())
			close(q.signals)
		}
	})
}

func TestAQuitWithNothingToStopNeedsNoSecondRequest(t *testing.T) {
	q := &quitGate{idle: func() bool { return true }}
	require.True(t, q.shouldQuit(false))
}

type countedSessions int

func (c countedSessions) CountSessions(string, string) int { return int(c) }

func TestWhatElseADisconnectEnds(t *testing.T) {
	require.Empty(t, endsWithConnection(countedSessions(0), countedSessions(0))("p", "c").String())
	require.Equal(t, "2 terminals, 1 port forward", endsWithConnection(countedSessions(2), countedSessions(1))("p", "c").String())
}

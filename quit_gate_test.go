package main

import (
	"syscall"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"
)

func TestQuitPreservesOriginalSystemRequest(t *testing.T) {
	q := new(quitGate)
	require.True(t, q.shouldQuit(true), "do not cancel logout and start an app-only quit")
	q.approve = func() bool { return false }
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

func TestAQuitThatThePersonTakesBackCanBeAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		answers, resumed := make(chan bool), make(chan bool, 1)
		var redrawn int
		q := &quitGate{again: make(chan struct{})}
		q.prepare = func(ask bool, again <-chan struct{}) bool {
			require.True(t, ask)
			for {
				select {
				case <-again:
					redrawn++
				case answer := <-answers:
					return answer
				}
			}
		}
		q.drain = func() {}
		q.resume = func() { resumed <- q.shouldQuit(false) }

		require.False(t, q.shouldQuit(false))
		synctest.Wait()
		require.False(t, q.shouldQuit(false), "a second request does not get past the question")
		synctest.Wait()
		require.Equal(t, 1, redrawn)
		answers <- false
		synctest.Wait()
		require.Empty(t, resumed)

		require.False(t, q.shouldQuit(false))
		answers <- true
		require.True(t, <-resumed)
	})
}

func TestASystemQuitAsksNothingAndStopsTheOperations(t *testing.T) {
	stopped := 0
	q := &quitGate{
		prepare: func(bool, <-chan struct{}) bool { t.Error("the system was made to wait for a person"); return false },
		stopNow: func() { stopped++ },
	}
	require.True(t, q.shouldQuit(true))
	require.Equal(t, 1, stopped)
}

func TestASignalAsksNobody(t *testing.T) {
	q := newQuitGate(nil)
	defer q.signaled() // Leaves the channel empty.
	asked := make(chan bool, 1)
	q.prepare = func(ask bool, _ <-chan struct{}) bool { asked <- ask; return false }
	q.signals <- syscall.SIGTERM
	require.False(t, q.shouldQuit(false))
	require.False(t, <-asked)
}

func TestAQuitWithNothingToStopNeedsNoSecondRequest(t *testing.T) {
	q := &quitGate{idle: func() bool { return true }}
	require.True(t, q.shouldQuit(false))
}

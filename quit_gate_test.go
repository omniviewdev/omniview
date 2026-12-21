package main

import (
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

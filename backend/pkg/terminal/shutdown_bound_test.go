package terminal

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/stretchr/testify/require"
)

// A quit waits one closeWait for the terminals in all, not one for each thing that does not end.
func TestShutdownWaitsOnceForAllThatDoesNotEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &Manager{ctx: context.Background(), log: logging.NewNop(), closeWait: time.Second, clock: wallClock{}, ladders: newLadderBook()}
		m.launching.Add(1) // a shell that never finishes starting
		defer m.launching.Done()
		m.ladders.add(make(chan struct{})) // and a close that never ends
		began := time.Now()

		m.Shutdown()

		require.Equal(t, m.closeWait, time.Since(began))
	})
}

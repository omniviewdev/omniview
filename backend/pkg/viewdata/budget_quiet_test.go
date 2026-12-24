package viewdata

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// What a window's budget holds back is the window's own, and holds an event back whenever it cannot yet hold it, however long the window has been quiet. The tests of budget_test.go run a
// window that is told a great deal; this is the edge they leave to the timers: the event that arrives after a quiet interval.

// The interval of a window says when a batch may be taken, and the budget says what it may hold. A window that has used its burst and has then been quiet for longer than its interval is
// told the next event as soon as its budget holds it, and not as soon as its interval is over.
func TestAnEventThatArrivesAfterAQuietIntervalWaitsForTheBudgetToHoldIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		window := newTimedWindow(d.clock)
		d.windows.reach("window", window)
		start := d.clock.Now()
		q := d.queueOf("window", false)
		q.mu.Lock()
		q.budget.take(q.budget.burst)
		q.mu.Unlock()

		// Half a second of the sustained rate has come back: 2 MiB.
		d.run(t, 500*time.Millisecond)
		d.add("window", viewEventOf("list", "snapshot", "1"), 3*mib, noCharge)
		synctest.Wait()
		require.Empty(t, window.told(), "the window has been quiet for longer than its interval, and its budget holds 2 MiB of the 3 MiB the event needs")

		d.run(t, 249*time.Millisecond)
		require.Empty(t, window.told(), "the last MiB takes 250 ms to come back")
		d.run(t, time.Millisecond)
		require.Equal(t, [][]string{{"list/snapshot/1"}}, window.told())
		require.Equal(t, []time.Time{start.Add(750 * time.Millisecond)}, window.times, "the event was told when the budget held it")
		require.False(t, d.degraded("window"), "a snapshot that waits for the budget is paced, and is no degradation")
		require.Zero(t, d.timers())
		require.Zero(t, d.dropped.Load())
	})
}

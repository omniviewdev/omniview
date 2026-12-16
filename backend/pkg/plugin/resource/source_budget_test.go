package resource

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// The budget of a window for the bytes it is told (source_budget.go), kept by the delivery of the window (source_delivery.go): what a window is told at once and in a second, how it is
// held back when it is sent more, and that nothing is dropped for it. The tests run the delivery on a clock that they move and give each event the size of what it stands for: nothing
// here allocates the bytes.

const mib = 1 << 20

// timedWindow is a native window that notes when it was told each batch, on the clock that a test moves.
type timedWindow struct {
	*deliveredWindow
	clock *deliveryClock
	times []time.Time
}

func newTimedWindow(clock *deliveryClock) *timedWindow {
	return &timedWindow{deliveredWindow: newDeliveredWindow(), clock: clock, times: nil}
}

func (w *timedWindow) DispatchWailsEvent(event *application.CustomEvent) {
	at := w.clock.Now()
	w.mu.Lock()
	w.times = append(w.times, at)
	w.mu.Unlock()
	w.deliveredWindow.DispatchWailsEvent(event)
}

// account is every event the window was told, in the order it was told, and the bytes that each batch held at the sizes that sizeOf gives its events.
func (w *timedWindow) account(sizeOf func(HostSourceViewEvent) int) ([]string, []int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var names []string
	bytes := make([]int, len(w.batches))
	for i, batch := range w.batches {
		for _, event := range batch {
			names = append(names, event.ViewID+"/"+event.Kind+"/"+event.Sequence)
			bytes[i] += sizeOf(event)
		}
	}
	return names, bytes
}

// run moves the clock on by the time, one timer at a time, and lets every goroutine that a timer woke finish before the next one falls due: what a test sees does not depend on how the
// scheduler orders the worker of a view and a timer.
func (d *deliveryUnderTest) run(t *testing.T, by time.Duration) {
	t.Helper()
	end := d.clock.Now().Add(by)
	for ticks := 0; d.clock.fireNext(end); ticks++ {
		if ticks >= 1000 {
			t.Fatalf("delivery timers did not settle by %s (clock stuck at %s)", end, d.clock.Now())
		}
		synctest.Wait()
	}
	synctest.Wait()
}

// requireWithinTheBudget says that what a window was told holds to its budget: by the time of each batch, the bytes it had been told were no more than its burst and what it fills in
// the time since the first batch. told is the bytes of each batch.
func requireWithinTheBudget(t *testing.T, start time.Time, times []time.Time, told []int) {
	t.Helper()
	require.Len(t, told, len(times))
	total := 0
	for i, at := range times {
		total += told[i]
		allowed := sourceBurstBytes + int(int64(sourceSustainedBytes)*int64(at.Sub(start))/int64(time.Second))
		require.LessOrEqual(t, total, allowed, "by batch %d, %s in, the window was told no more than its burst and what the time filled", i, at.Sub(start))
	}
}

func TestTheBudgetFillsAtTheSustainedRateAndNeverHoldsMoreThanItsBurst(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b := newSourceBudget(sourceSustainedBytes, sourceBurstBytes, now)
	require.EqualValues(t, sourceBurstBytes, b.bytes(), "a window may be told a burst at once")
	b.take(sourceBurstBytes)
	require.Zero(t, b.bytes())
	require.Equal(t, time.Second, b.until(4*mib), "4 MiB take a second to come back")
	require.Equal(t, 250*time.Millisecond, b.until(mib))
	b.fill(now.Add(time.Second))
	require.EqualValues(t, 4*mib, b.bytes())
	b.fill(now.Add(1500 * time.Millisecond))
	require.EqualValues(t, 6*mib, b.bytes())
	require.Zero(t, b.until(6*mib), "a bucket that holds what an event needs has nothing to wait for")

	// A window that was quiet for as long as a process lives holds its burst, and not more, whatever the product of the time and the rate.
	b.fill(now.Add(100000 * time.Hour))
	require.EqualValues(t, sourceBurstBytes, b.bytes())

	// An event that is larger than the burst is taken from a full bucket, and leaves the window owing what it took beyond it.
	require.Zero(t, b.until(3*sourceBurstBytes))
	b.take(3 * sourceBurstBytes)
	require.Zero(t, b.bytes())
	require.Equal(t, 12*time.Second, b.until(3*sourceBurstBytes), "and the next such event waits until the bucket is full again: 32 MiB owed and 16 MiB to fill, at 4 MiB in a second")
}

func TestAWindowThatStaysWithinItsBudgetIsToldAtItsIntervalAndIsNeverMarked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		window := newTimedWindow(d.clock)
		d.windows.reach("window", window)
		// 256 KiB every 100 ms is 2.5 MiB in a second: under the sustained rate, whatever the time.
		for i := range 100 {
			d.add("window", viewEventOf("view", "changes", strconv.Itoa(i+1)), mib/4, noCharge)
			d.run(t, d.interval)
		}
		require.Len(t, window.told(), 100, "each change is told at once, the window having been quiet for its interval")
		require.False(t, d.degraded("window"))
		require.Empty(t, d.announced, "no view was told that its window was over its budget")
		require.Zero(t, d.timers())
		require.Zero(t, d.dropped.Load())
	})
}

func TestAWindowOverItsBudgetIsHeldToItAndItsIntervalWidensInStepsAndNarrowsWhenTheBudgetIsBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		window := newTimedWindow(d.clock)
		d.windows.reach("window", window)
		start := d.clock.Now()
		// 120 MiB of changes, offered as fast as the delivery takes them: far over 4 MiB in a second.
		const size, events = 3 * mib, 40
		go func() {
			for i := range events {
				d.add("window", viewEventOf("view", "changes", strconv.Itoa(i+1)), size, noCharge)
			}
		}()
		synctest.Wait()

		var levels []int32
		for range 700 {
			d.run(t, 100*time.Millisecond)
			if q := d.lookup("window"); q != nil {
				if last := len(levels) - 1; last < 0 || levels[last] != q.level.Load() {
					levels = append(levels, q.level.Load())
				}
			}
		}
		require.Equal(t, []int32{sourceWithinBudget, sourceOverBudget, sourceFarOverBudget, sourceWithinBudget}, levels,
			"the interval went from 100 ms to 250 ms to 1 s while the changes were held back, and back when the window had nothing to be told and its budget was back")
		require.Equal(t, []string{"window", "window"}, d.announced, "the views of the window were told it was over its budget, and again that it was not")

		got, told := window.account(func(HostSourceViewEvent) int { return size })
		var want []string
		for i := range events {
			want = append(want, "view/changes/"+strconv.Itoa(i+1))
		}
		require.Equal(t, want, got, "every change was told, once and in order: the budget held them back and dropped none")
		requireWithinTheBudget(t, start, window.times, told)
		require.Zero(t, d.dropped.Load())
		require.Zero(t, d.timers(), "a window with nothing to be told and its budget back holds no timer")
	})
}

func TestDeliveryBudgetWidensForBackloggedSmallChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		window := newTimedWindow(d.clock)
		d.windows.reach("window", window)
		start := d.clock.Now()
		const size, count = 64 << 10, 640
		go func() {
			for i := range count {
				d.add("window", viewEventOf("list", sourceChangesKind, strconv.Itoa(i)), size, noCharge)
			}
		}()
		synctest.Wait()
		d.run(t, 4*time.Second)
		require.True(t, d.degraded("window"))
		last := len(window.times) - 1
		require.Positive(t, last)
		require.Equal(t, sourceIntervalSlow, window.times[last].Sub(window.times[last-1]),
			"the window reached the slow interval even though a single record needs only 16 ms of tokens")
		d.run(t, 10*time.Second)
		names, sizes := window.account(func(HostSourceViewEvent) int { return size })
		require.Len(t, names, count)
		requireWithinTheBudget(t, start, window.times, sizes)
		require.Equal(t, []string{"window", "window"}, d.announced)
		require.False(t, d.degraded("window"))
		require.Zero(t, d.timers())
	})
}

func TestDeliveryBudgetChargesPageRepliesAndRetriesNotIdleOutbox(t *testing.T) {
	for _, replay := range []bool{false, true} {
		t.Run(map[bool]string{false: "fresh", true: "replay"}[replay], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkPageReplyBudget(t, replay) })
		})
	}
}

func checkPageReplyBudget(t *testing.T, replay bool) {
	t.Helper()
	d := newDeliveryUnderTest()
	page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
	d.windows.reach("page", page)
	defer d.retire("page")
	add := func(n int) {
		d.add("page", viewEventOf("list", "snapshot", strconv.Itoa(n)), sourceBatchBytes, noCharge)
	}
	add(1)
	add(2)
	d.run(t, 5*time.Second)
	require.Zero(t, d.stats().used)
	start := d.clock.Now()
	cursor := "initial"
	var first HostSourceViewBatch
	for n := 1; n <= 4; n++ {
		reply := d.pageBatch("page", "list", cursor)
		require.Len(t, reply.Events, 1)
		if n == 1 {
			first = reply
		}
		if replay {
			require.Equal(t, first, reply)
		} else {
			require.Equal(t, strconv.Itoa(n), reply.Events[0].Sequence)
			cursor = reply.Cursors["list"]
			if n > 1 {
				add(n + 1)
			}
		}
		if n > 1 {
			d.run(t, sourceBatchInterval)
		}
	}
	require.Empty(t, d.pageBatch("page", "list", cursor), "the page cannot spend another 4 MiB in 300 ms")
	notices := len(page.told())
	d.run(t, start.Add(time.Second-time.Nanosecond).Sub(d.clock.Now()))
	require.Empty(t, d.pageBatch("page", "list", cursor))
	d.run(t, time.Nanosecond)
	require.Greater(t, len(page.told()), notices, "a blocked pull must get a new wakeup without producer traffic")
	next := d.pageBatch("page", "list", cursor)
	if replay {
		require.Equal(t, first, next)
	} else {
		require.Equal(t, []string{"list/snapshot/5"}, eventsOf(next.Events))
	}
}

func TestAWindowThatGoesQuietWhileOverItsBudgetIsMarkedUntilItsBudgetIsHalfBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		window := newTimedWindow(d.clock)
		d.windows.reach("window", window)
		go func() {
			for i := range 8 {
				d.add("window", viewEventOf("view", "changes", strconv.Itoa(i+1)), 4*mib, noCharge)
			}
		}()
		synctest.Wait()
		// 32 MiB: 16 MiB in the burst, told in four batches at the interval, and the rest at 4 MiB in a second. The last is told at 4 s, and the burst is then used up.
		d.run(t, 4*time.Second)
		require.Equal(t, [][]string{
			{"view/changes/1"}, {"view/changes/2"}, {"view/changes/3"}, {"view/changes/4"}, {"view/changes/5"}, {"view/changes/6"}, {"view/changes/7"}, {"view/changes/8"},
		}, window.told())
		require.Equal(t, []string{"window"}, d.announced, "the views were told that their window is over its budget")
		require.True(t, d.degraded("window"), "the window has nothing left to be told, and its budget is not back")
		require.Equal(t, 1, d.timers(), "the one timer waits for the budget of a quiet window: half the burst is 2 s after the last batch")

		d.run(t, 1900*time.Millisecond)
		require.True(t, d.degraded("window"), "the budget is not yet half back")
		d.run(t, 100*time.Millisecond)
		require.False(t, d.degraded("window"))
		require.Equal(t, []string{"window", "window"}, d.announced, "and the views were told that it is not")
		require.Zero(t, d.timers())
	})
}

func TestASnapshotThatIsLargerThanTheBurstIsPacedAndDoesNotMarkTheWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		window := newTimedWindow(d.clock)
		d.windows.reach("window", window)
		start := d.clock.Now()
		// A snapshot of 20,000 Pods is about 43 MiB.
		const chunk, chunks = 4 * mib, 11
		go func() {
			for i := range chunks {
				d.add("window", viewEventOf("list", "snapshot", strconv.Itoa(i+1)), chunk, noCharge)
				if i == 4 {
					// The control of another view of the window, which waits where it was given, between two chunks.
					d.add("window", viewEventOf("other", "reset", "1"), sourceControlBytes, noCharge)
				}
			}
			d.add("window", viewEventOf("list", "snapshotEnd", strconv.Itoa(chunks+1)), sourceControlBytes, noCharge)
		}()
		synctest.Wait()
		d.run(t, 30*time.Second)

		got, told := window.account(func(event HostSourceViewEvent) int {
			if event.Kind == "snapshot" {
				return chunk
			}
			return sourceControlBytes
		})
		var want []string
		for i := range chunks {
			want = append(want, "list/snapshot/"+strconv.Itoa(i+1))
			if i == 4 {
				want = append(want, "other/reset/1")
			}
		}
		want = append(want, "list/snapshotEnd/"+strconv.Itoa(chunks+1))
		require.Equal(t, want, got, "the snapshot, and the control of another view in its place, were told once and in order")
		requireWithinTheBudget(t, start, window.times, told)
		last := window.times[len(window.times)-1].Sub(start)
		require.Greater(t, last, 6*time.Second, "after the burst the rest is told at the sustained rate: 44 MiB less 16 MiB, at 4 MiB in a second")
		require.Less(t, last, 8*time.Second)
		require.False(t, d.degraded("window"), "a snapshot is paced, and is never a degradation")
		require.Empty(t, d.announced)
		require.Zero(t, d.dropped.Load())
		require.Zero(t, d.timers())
	})
}

func TestASnapshotOfFiveThousandPodsFitsTheBurstAndIsToldAtTheInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDeliveryUnderTest()
		window := newTimedWindow(d.clock)
		d.windows.reach("window", window)
		start := d.clock.Now()
		// 5,000 Pods are 10.7 MiB: three chunks of at most 4 MiB, and the end.
		for i, size := range []int{4 * mib, 4 * mib, 2*mib + 700<<10} {
			d.add("window", viewEventOf("list", "snapshot", strconv.Itoa(i+1)), size, noCharge)
		}
		d.add("window", viewEventOf("list", "snapshotEnd", "4"), sourceControlBytes, noCharge)
		d.run(t, time.Second)
		require.Equal(t, [][]string{{"list/snapshot/1"}, {"list/snapshot/2"}, {"list/snapshot/3", "list/snapshotEnd/4"}}, window.told())
		require.Equal(t, []time.Time{start, start.Add(d.interval), start.Add(2 * d.interval)}, window.times, "no batch waited for the budget: the burst held the snapshot, and it was told at the interval")
		require.False(t, d.degraded("window"))
		require.Empty(t, d.announced)
		require.Zero(t, d.timers())
	})
}

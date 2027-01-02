package desktop_test

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func TestDroppedEventsAreCountedPerSubjectAndTheTableIsKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 2, 2)
		f := &feed{}
		sendRows(t, queue, f, 1, 2)
		// Four sources are described by rows that are dropped as more come, and the rows that are kept name one of the first of them.
		for n := uint32(1); n <= 3; n++ {
			require.True(t, queue.Frame(f.rows(t, 1, rw{n, "lost"})))
			recounted(t, queue)
		}
		require.True(t, queue.Frame(f.rows(t, 1, rw{4, "lost"}, rw{4, "lost"})))
		recounted(t, queue)
		require.True(t, queue.Frame(f.rows(t, 0, rw{1, "kept"})))
		recounted(t, queue)
		synctest.Wait()
		require.Len(t, window.payloads(), 2)
		assert.Equal(t, 2, queue.HeldItems(), "payloads that lost their lines and follow one another are one")

		queue.Ack(2)
		synctest.Wait()

		assert.Equal(t, []string{"l01", "l02", "kept"}, window.column("message"), "the newest lines are kept")
		assert.Equal(t, map[string]int{"1": 1, "2": 1, "3": 1, "4": 2}, window.payloads()[2].Dropped)
		assert.Empty(t, window.payloads()[3].Dropped, "a drop is told once")
		described := map[uint32]bool{}
		for _, frame := range window.read() {
			for _, source := range frame.Meta.Subjects {
				assert.False(t, described[source.N], "source %d is described once", source.N)
				described[source.N] = true
			}
		}
		assert.Len(t, described, 5, "no entry of the table is lost")
	})
}

// The emptied payloads of a window that takes nothing are one, whatever the session sends, and hold the entries of more sources than one frame may.
func TestEmptiedPayloadsOfManySourcesStayValidFrames(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 1, 2)
		queue.Limits().TableBytes = 4 << 20 // So that how many they are is what bounds a frame.
		f := &feed{}
		require.True(t, queue.Frame(f.rows(t, 1, rw{0, "sent"})))
		synctest.Wait()
		const each = 850
		for i := range 6 {
			require.True(t, queue.Frame(f.rows(t, each, rw{uint32(i*each + 1), "row" + strconv.Itoa(i)})))
			recounted(t, queue)
		}
		assert.Equal(t, 2, queue.HeldItems())

		queue.Ack(1)
		synctest.Wait()
		queue.Ack(2)
		synctest.Wait()

		sources := 0
		for _, frame := range window.read() {
			require.LessOrEqual(t, len(frame.Meta.Subjects), signals.MaxTableEntries)
			sources += len(frame.Meta.Subjects)
		}
		assert.Equal(t, 6*each+1, sources)
		assert.Equal(t, []string{"sent", "row5"}, window.column("message"))
	})
}

// A frame of no line may still say that lines were cut before it came, which the window is told whether the payload is kept or emptied.
func TestWhatWasCutBeforeAFrameIsToldEvenWhenItHasNoLine(t *testing.T) {
	for name, stalled := range map[string]bool{"sent as it came": false, "emptied into its neighbor": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window := bounded(t, 1, 2)
				f := &feed{}
				if stalled {
					sendRows(t, queue, f, 1, 1)
				}
				cut := f.rows(t, 0)
				cut.Meta.Truncated = signals.Cut(signals.CauseBytes)

				require.True(t, queue.Frame(cut))
				time.Sleep(50 * time.Millisecond) // The time of the bubble.
				if stalled {
					// The older of two lines that wait is dropped, and its payload is one with that of the frame before it.
					sendRows(t, queue, f, 2, 3)
				}
				for seq := range uint64(3) {
					synctest.Wait()
					queue.Ack(seq + 1)
				}
				synctest.Wait()

				var causes []signals.Cause
				for _, frame := range window.read() {
					causes = append(causes, frame.Meta.Truncated.Causes...)
				}
				assert.Contains(t, causes, signals.CauseBytes)
				queue.Close()
			})
		})
	}
}

func TestTheCountOfDroppedLinesIsToldBeforeAReportEvenWhenNoTableEntryTravelsWithIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 1, 3)
		f := &feed{}
		sendRows(t, queue, f, 1, 2)
		require.Len(t, window.payloads(), 1)

		require.True(t, queue.Report(ready))
		synctest.Wait()

		assert.Equal(t, []string{"rows", "rows", "ready"}, window.labels())
		assert.Equal(t, map[string]int{"0": 1}, window.payloads()[1].Dropped)
		assert.Empty(t, window.payloads()[1].Frames)
		assert.Contains(t, window.raw[1], `"frames":[]`)
		assert.Equal(t, uint64(2), window.payloads()[1].Seq)
		assert.Equal(t, 3, queue.Unacknowledged())
	})
}

// What waits behind a report that fits is not dropped when the window has room for it.
func TestLinesInFrontOfAReportAreKeptWhileTheWindowHasRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := newQueue(t, func(l *desktop.QueueLimits) { l.MergedBytes = 1 })
		window.gate = make(chan struct{})
		f := &feed{}
		sendRows(t, queue, f, 1, 3)
		require.True(t, queue.Report(ready))

		close(window.gate)
		synctest.Wait()

		assert.Equal(t, []string{"rows", "rows", "rows", "ready"}, window.labels())
		assert.Empty(t, window.dropped())
	})
}

package desktop_test

import (
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// lines is n lines of source 0.
func lines(n int, body string) []ln {
	out := make([]ln, n)
	for i := range out {
		out[i] = ln{0, body}
	}
	return out
}

func rowsOf(t *testing.T, p shown) int {
	t.Helper()
	rows := 0
	for _, raw := range p.Frames {
		frame, err := signals.FromJSON(raw)
		require.NoError(t, err)
		rows += frame.Rows
	}
	return rows
}

func TestLinesAreSentInPayloadsOfAtMostAHundredAndNeverHeldBeyondTheFlushInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, _ := newQueue(t, nil)
		f := &feed{}

		require.True(t, queue.Frame(f.logs(t, 1, lines(60, "a")...)))
		require.True(t, queue.Frame(f.logs(t, 0, lines(40, "b")...)))
		synctest.Wait()
		require.Len(t, window.payloads(), 1, "a hundred lines do not wait")
		assert.Equal(t, 100, rowsOf(t, window.payloads()[0]))

		require.True(t, queue.Frame(f.logs(t, 0, lines(70, "c")...)))
		require.True(t, queue.Frame(f.logs(t, 0, lines(70, "d")...)))
		synctest.Wait()
		require.Len(t, window.payloads(), 2, "a frame that would take a payload past a hundred lines starts the next")
		assert.Equal(t, 70, rowsOf(t, window.payloads()[1]))

		time.Sleep(49 * time.Millisecond)
		synctest.Wait()
		require.Len(t, window.payloads(), 2)
		time.Sleep(time.Millisecond)
		synctest.Wait()
		require.Len(t, window.payloads(), 3)
		assert.Equal(t, 70, rowsOf(t, window.payloads()[2]))
	})
}

func TestAPayloadOfLinesReachesAMebibyteAndGoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, clock := newQueue(t, nil)
		f := &feed{}
		body := strings.Repeat("x", signals.MaxBatchBytes/2)

		require.True(t, queue.Frame(f.logs(t, 1, ln{0, body})))
		synctest.Wait()
		require.Empty(t, window.payloads())
		require.True(t, queue.Frame(f.logs(t, 0, ln{0, body})))
		synctest.Wait()

		require.Len(t, window.payloads(), 1, "a frame that would take a payload past a mebibyte starts the next")
		require.True(t, queue.Frame(f.logs(t, 0, ln{0, body + body})))
		synctest.Wait()
		require.Len(t, window.payloads(), 3, "a line that alone reaches it goes at once")
		assert.Zero(t, clock.armed.Load())
		got := window.column("body")
		require.Len(t, got, 3)
		assert.Equal(t, []int{len(body), len(body), 2 * len(body)}, []int{len(got[0]), len(got[1]), len(got[2])})
	})
}

func TestDroppedLinesAreCountedPerSourceAndTheTableIsKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 2, 2)
		f := &feed{}
		sendLines(t, queue, f, 1, 2)
		// Four sources are described by rows that are dropped as more come, and the rows that are kept name one of the first of them.
		for n := uint32(1); n <= 3; n++ {
			require.True(t, queue.Frame(f.logs(t, 1, ln{n, "lost"})))
			recounted(t, queue)
		}
		require.True(t, queue.Frame(f.logs(t, 1, ln{4, "lost"}, ln{4, "lost"})))
		recounted(t, queue)
		require.True(t, queue.Frame(f.logs(t, 0, ln{1, "kept"})))
		recounted(t, queue)
		synctest.Wait()
		require.Len(t, window.payloads(), 2)
		assert.Equal(t, 2, queue.HeldItems(), "payloads that lost their lines and follow one another are one")

		queue.Ack(2)
		synctest.Wait()

		assert.Equal(t, []string{"l01", "l02", "kept"}, window.column("body"), "the newest lines are kept")
		assert.Equal(t, map[string]int{"1": 1, "2": 1, "3": 1, "4": 2}, window.payloads()[2].Dropped)
		assert.Empty(t, window.payloads()[3].Dropped, "a drop is told once")
		described := map[uint32]bool{}
		for _, frame := range window.read() {
			for _, source := range frame.Meta.Sources {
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
		f := &feed{}
		require.True(t, queue.Frame(f.logs(t, 1, ln{0, "sent"})))
		synctest.Wait()
		const each = 1000
		for i := range 6 {
			require.True(t, queue.Frame(f.logs(t, each, ln{uint32(i*each + 1), "row" + strconv.Itoa(i)})))
			recounted(t, queue)
		}
		assert.Equal(t, 2, queue.HeldItems())

		queue.Ack(1)
		synctest.Wait()
		queue.Ack(2)
		synctest.Wait()

		sources := 0
		for _, frame := range window.read() {
			require.LessOrEqual(t, len(frame.Meta.Sources), signals.MaxTableEntries)
			sources += len(frame.Meta.Sources)
		}
		assert.Equal(t, 6*each+1, sources)
		assert.Equal(t, []string{"sent", "row5"}, window.column("body"))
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
					sendLines(t, queue, f, 1, 1)
				}
				cut := f.logs(t, 0)
				cut.Meta.Truncated = signals.Cut(signals.CauseBytes)

				require.True(t, queue.Frame(cut))
				time.Sleep(50 * time.Millisecond) // The time of the bubble.
				if stalled {
					// The older of two lines that wait is dropped, and its payload is one with that of the frame before it.
					sendLines(t, queue, f, 2, 3)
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
		sendLines(t, queue, f, 1, 2)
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

// A report ends the payload being built, which is then held to the bound as any other: the oldest lines go when no place is left.
func TestLinesThatAReportSealedAreHeldToTheBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, _, _ := newQueue(t, func(l *desktop.QueueLimits) { l.Payloads, l.ReportPlaces = 2, 1 })
		require.True(t, queue.Report(ready))
		synctest.Wait()
		f := &feed{}
		for i := range 3 {
			require.True(t, queue.Frame(f.line(t, "line")))
			require.True(t, queue.Report(summary(i)))
		}

		assert.Equal(t, 1, queue.HeldRows(), "one payload of lines waits, the newest")
		queue.Close()
	})
}

// What waits behind a report that fits is not dropped when the window has room for it.
func TestLinesInFrontOfAReportAreKeptWhileTheWindowHasRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, _ := newQueue(t, func(l *desktop.QueueLimits) { l.BatchRows = 1 })
		window.gate = make(chan struct{})
		f := &feed{}
		sendLines(t, queue, f, 1, 3)
		require.True(t, queue.Report(ready))

		close(window.gate)
		synctest.Wait()

		assert.Equal(t, []string{"rows", "rows", "rows", "ready"}, window.labels())
		assert.Empty(t, window.dropped())
	})
}

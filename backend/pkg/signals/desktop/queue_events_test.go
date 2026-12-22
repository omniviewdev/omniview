package desktop_test

import (
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

type ev struct {
	id      string
	at      int64
	message string
}

// events is the next events frame: its first also describes the subject that its events are about.
func (f *feed) events(t *testing.T, events ...ev) signals.Frame {
	t.Helper()
	f.seq++
	builder := signals.NewEvents(signals.EventsSpec{
		Source: hubtest.Source(hubtest.Alpha),
		Stream: &signals.Stream{Seq: f.seq, FirstSubject: f.subjects},
	})
	if f.subjects == 0 {
		_, err := builder.AddSubject(fixtureOrigin.PluginID, fixtureOrigin.Subject)
		require.NoError(t, err)
		f.subjects++
	}
	for _, e := range events {
		builder.Event(signals.Event{ID: e.id, Time: e.at, Severity: "warning", Reason: "Restarted", Message: e.message, Subject: 0, Origin: "node"})
	}
	frame, err := builder.Frame()
	require.NoError(t, err)
	return frame
}

// held is a queue whose window holds the first payload, so that what follows waits.
func held(t *testing.T, small func(*desktop.QueueLimits)) (*desktop.Queue, *screen) {
	t.Helper()
	queue, window, _ := newQueue(t, small)
	window.gate = make(chan struct{})
	require.True(t, queue.Report(ready))
	synctest.Wait()
	return queue, window
}

func TestAGrownEventReplacesItsUnsentVersion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, nil)
		f := &feed{}
		first := f.events(t, ev{"b", 2, "once"}, ev{"a", 1, "once"})

		require.True(t, queue.Frame(first))
		require.True(t, queue.Frame(f.events(t, ev{"c", 3, "once"})))
		require.True(t, queue.Frame(f.events(t, ev{"a", 9, "twice"})))
		require.Equal(t, 1, queue.HeldItems())
		close(window.gate)
		synctest.Wait()

		require.Equal(t, []string{"ready", "rows"}, window.labels())
		assert.Equal(t, []string{"a", "c", "b"}, window.column("id"), "one version of each event, newest first")
		assert.Equal(t, []string{"twice", "once", "once"}, window.column("message"))
		assert.Empty(t, window.dropped(), "a version that a newer one replaced is not a lost event")
		assert.Equal(t, []string{"once", "once"}, []string{string(first.Fields[4].Bytes(0)), string(first.Fields[4].Bytes(1))}, "the caller's frame is not changed")
	})
}

func TestAnEventThatIsSentAsItCameIsNotRebuilt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, nil)
		frame := (&feed{}).events(t, ev{"a", 1, "once"})

		require.True(t, queue.Frame(frame))

		got := queue.HeldFrames()
		require.Len(t, got, 1)
		assert.Same(t, &frame.Fields[0].Times[0], &got[0].Fields[0].Times[0])
		queue.Close()
		close(window.gate)
	})
}

// The events that a window is behind with are bounded as a frame is: the oldest are dropped and counted by subject.
func TestEventsBehindPastAFrameAreDroppedOldestFirstAndCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, func(l *desktop.QueueLimits) { l.MergedRows = 8 })
		f := &feed{}
		for i := range 20 {
			require.True(t, queue.Frame(f.events(t, ev{"e" + strconv.Itoa(i), int64(i + 1), "once"})))
		}
		close(window.gate)
		synctest.Wait()

		ids := window.column("id")
		assert.LessOrEqual(t, len(ids), 8)
		assert.Equal(t, "e19", ids[0])
		assert.Equal(t, 20, len(ids)+window.dropped()["0"], "every event that is not sent is counted")
	})
}

func TestEventsBehindPastTheirBytesAreDroppedAndCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, func(l *desktop.QueueLimits) { l.MergedBytes = 600 })
		f := &feed{}
		for i := range 20 {
			require.True(t, queue.Frame(f.events(t, ev{"e" + strconv.Itoa(i), int64(i + 1), "a message of some length"})))
		}
		close(window.gate)
		synctest.Wait()

		ids := window.column("id")
		assert.Less(t, len(ids), 8)
		assert.Equal(t, "e19", ids[0])
		assert.Equal(t, 20, len(ids)+window.dropped()["0"])
	})
}

// A report stands between the events before it and the ones after it, which are not merged across it.
func TestEventsAreNotMergedAcrossAReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, nil)
		f := &feed{}
		require.True(t, queue.Frame(f.events(t, ev{"a", 1, "once"})))
		require.True(t, queue.Report(caughtUp("s")))
		require.True(t, queue.Frame(f.events(t, ev{"a", 2, "twice"})))
		close(window.gate)
		synctest.Wait()

		assert.Equal(t, []string{"ready", "rows", "caughtUp", "rows"}, window.labels())
		assert.Equal(t, []string{"once", "twice"}, window.column("message"))
	})
}

// A stalled window is told of its dropped events, and keeps the subjects that the later ones name.
func TestStalledEventsKeepTheirSubjects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 1, 3)
		f := &feed{}
		require.True(t, queue.Frame(f.events(t, ev{"a", 1, "sent"})))
		synctest.Wait()
		require.True(t, queue.Frame(f.events(t, ev{"b", 2, "lost"})))
		require.True(t, queue.Report(ready))
		synctest.Wait()
		require.True(t, queue.Frame(f.events(t, ev{"c", 3, "kept"})))
		queue.Ack(3)
		synctest.Wait()

		assert.Equal(t, []string{"sent", "kept"}, window.column("message"))
		assert.Equal(t, map[string]int{"0": 1}, window.dropped())
	})
}

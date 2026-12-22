package desktop_test

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// described is the next logs frame: it describes count new sources, each with a label of width bytes, and holds no line.
func (f *feed) described(t *testing.T, count, width int) signals.Frame {
	t.Helper()
	f.seq++
	builder := signals.NewLogs(signals.LogsSpec{
		Source: hubtest.Source(hubtest.Alpha),
		Stream: &signals.Stream{Seq: f.seq, FirstSubject: f.subjects, FirstSource: f.sources},
	})
	if f.subjects == 0 {
		_, err := builder.AddSubject(fixtureOrigin.PluginID, fixtureOrigin.Subject)
		require.NoError(t, err)
		f.subjects++
	}
	for range count {
		_, err := builder.AddSource("s"+strconv.FormatUint(uint64(f.sources), 10), 0, true, signals.Label{Key: "k", Value: strings.Repeat("v", width)})
		require.NoError(t, err)
		f.sources++
	}
	frame, err := builder.Frame()
	require.NoError(t, err)
	return frame
}

// about is the next events frame that describes its subject and holds no event.
func (f *feed) about(t *testing.T, name string) signals.Frame {
	t.Helper()
	f.seq++
	builder := signals.NewEvents(signals.EventsSpec{
		Source: hubtest.Source(hubtest.Alpha),
		Stream: &signals.Stream{Seq: f.seq, FirstSubject: f.subjects},
	})
	subject := hubtest.Subject(hubtest.Alpha, "a", "things", name)
	_, err := builder.AddSubject(subject.PluginID, subject.Subject)
	require.NoError(t, err)
	f.subjects++
	frame, err := builder.Frame()
	require.NoError(t, err)
	return frame
}

func encoded(t *testing.T, frame signals.Frame) int {
	t.Helper()
	out, err := frame.AppendJSON(nil)
	require.NoError(t, err)
	return len(out)
}

// entriesOf is what the table entries of a frame cost on the wire.
func entriesOf(t *testing.T, frame signals.Frame) int {
	t.Helper()
	total := encoded(t, frame)
	frame.Meta.Subjects, frame.Meta.Sources = nil, nil
	return total - encoded(t, frame)
}

func (s *screen) longest() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	longest := 0
	for _, payload := range s.raw {
		longest = max(longest, len(payload))
	}
	return longest
}

// drain acknowledges what the window was sent until it is sent nothing more.
func drain(queue *desktop.Queue, window *screen) {
	for {
		synctest.Wait()
		sent := len(window.payloads())
		if sent == 0 {
			return
		}
		queue.Ack(window.last().Seq)
		time.Sleep(time.Second) // The time of the bubble, in which a payload of lines that waits for company goes.
		synctest.Wait()
		if len(window.payloads()) == sent {
			return
		}
	}
}

// recounted fails when a counter of the queue is not what a count of what it holds gives.
func recounted(t *testing.T, queue *desktop.Queue) {
	t.Helper()
	assert.Empty(t, queue.Recount())
}

// longFrame is an events frame of count events whose messages take it to the cap of a frame. The SDK's builder would cut it: it takes each event at two bytes more than a
// frame holds it.
func (f *feed) longFrame(t *testing.T, count int) signals.Frame {
	t.Helper()
	events := make([]ev, count)
	for i := range events {
		events[i] = ev{id: strconv.Itoa(10_000 + i), at: int64(count - i)}
	}
	frame := f.events(t, events...)
	message := (signals.MaxResponseBytes - frame.Size()) / count
	long := []byte(strings.Repeat("m", message*count))
	offsets := make([]uint32, count+1)
	for i := range offsets {
		offsets[i] = uint32(i * message)
	}
	frame.Fields[4].Blob, frame.Fields[4].Offsets = long, offsets
	var tables signals.SessionTables
	require.NoError(t, frame.Validate(&tables))
	return frame
}

// Events that newer versions replace leave no room behind them.
func TestTheEventsThatStayTakeOnlyTheirOwnRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const count = 1000
		queue, window := held(t, nil)
		f := &feed{}
		events := make([]ev, count)
		for i := range events {
			events[i] = ev{id: strconv.Itoa(i), at: int64(count - i), message: "once"}
		}
		require.True(t, queue.Frame(f.events(t, events...)))
		for round := range 5 {
			events[count-1-round].id = "new" + strconv.Itoa(round)
			require.True(t, queue.Frame(f.events(t, events...)))
			recounted(t, queue)
		}

		held, room := queue.HeldEventRoom()
		assert.LessOrEqual(t, room, 2*held, "%d events wait in room for %d", held, room)
		queue.Close()
		close(window.gate)
	})
}

func TestEveryEventThatIsNotReplacedIsSentOrCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const count = 10_000
		queue, window := held(t, nil)
		f := &feed{}
		require.True(t, queue.Frame(f.longFrame(t, count)))
		require.True(t, queue.Frame(f.events(t, ev{"10000", count + 1, "twice"})))
		recounted(t, queue)

		close(window.gate)
		drain(queue, window)

		sent := map[string]bool{}
		for _, id := range window.column("id") {
			sent[id] = true
		}
		dropped := 0
		for _, n := range window.dropped() {
			dropped += n
		}
		assert.Equal(t, count, len(sent)+dropped)
		queue.Close()
	})
}

// A frame that says something was cut leaves what was cut to be told once, so that a source that marks every frame does not fill a window that takes nothing.
func TestFramesMarkedAsCutDoNotPileUp(t *testing.T) {
	for name, frame := range map[string]func(*testing.T, *feed) signals.Frame{
		"lines": func(t *testing.T, f *feed) signals.Frame { return f.line(t, "line") },
		"events": func(t *testing.T, f *feed) signals.Frame {
			return f.events(t, ev{"e" + strconv.FormatUint(f.seq, 10), 1, "once"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window := held(t, func(l *desktop.QueueLimits) { l.BatchRows, l.Payloads, l.ReportPlaces, l.MergedBytes = 1, 4, 2, 4<<10 })
				f := &feed{}
				give := func(count int) {
					for range count {
						next := frame(t, f)
						next.Meta.Truncated = signals.Cut(signals.CauseUTF8)
						require.True(t, queue.Frame(next))
					}
				}

				give(100)
				before := queue.HeldKept()
				give(3000)

				assert.LessOrEqual(t, queue.HeldKept(), before+1<<10)
				recounted(t, queue)
				queue.Close()
				close(window.gate)
			})
		})
	}
}

// Two events further apart than a window holds as one step are not made to stand beside each other.
func TestEventsFurtherApartThanAStepAreAllSent(t *testing.T) {
	for name, frames := range map[string]func(*testing.T, *feed) []signals.Frame{
		"in two frames": func(t *testing.T, f *feed) []signals.Frame {
			return []signals.Frame{f.events(t, ev{"a", 1, "once"}), f.events(t, ev{"c", -signals.MaxSafeInt, "once"})}
		},
		"with the one between them replaced": func(t *testing.T, f *feed) []signals.Frame {
			return []signals.Frame{
				f.events(t, ev{"a", 1, "once"}, ev{"b", 0, "once"}, ev{"c", -signals.MaxSafeInt, "once"}), f.events(t, ev{"b", 2, "twice"}),
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window := held(t, nil)
				f := &feed{}
				for _, frame := range frames(t, f) {
					require.True(t, queue.Frame(frame))
				}

				close(window.gate)
				drain(queue, window)

				assert.Empty(t, window.dropped())
				ids := window.column("id")
				assert.Subset(t, ids, []string{"a", "c"})
				assert.NotContains(t, window.labels(), "ended")
				queue.Close()
			})
		})
	}
}

// What a frame says of its source is on the wire with it, and counts against the bound of a payload.
func TestAPayloadOfEventsIsHeldToItsBoundWithWhatItsFramesSayOfThemselves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const bound = 16 << 10
		queue, window := held(t, func(l *desktop.QueueLimits) { l.MergedBytes = bound })
		f := &feed{}
		long := strings.Repeat(`\`, 1024)
		for round := range 4 {
			events := make([]ev, 20)
			for i := range events {
				events[i] = ev{id: strconv.Itoa(round*100 + i), at: int64(20 - i), message: "once"}
			}
			frame := f.events(t, events...)
			source := &frame.Meta.Source
			source.PluginID, source.ConnectionID, source.ProviderID = long, long, long
			require.True(t, queue.Frame(frame))
		}

		close(window.gate)
		drain(queue, window)

		assert.NotContains(t, window.labels(), "ended")
		assert.LessOrEqual(t, window.longest(), bound)
		assert.Len(t, window.column("id"), 80)
		queue.Close()
	})
}

// Newer versions of the events that wait take the place of the older ones, so they cost nothing more.
func TestUpdatesOfTheSameEventsCostNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const each = 200
		queue, window := held(t, func(l *desktop.QueueLimits) { l.KeptBytes = 64 << 10 })
		f := &feed{}
		describe := func() signals.Frame {
			f.seq++
			builder := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: &signals.Stream{Seq: f.seq}})
			for i := range each {
				subject := hubtest.Subject(hubtest.Alpha, "a", "things", strconv.Itoa(i))
				n, err := builder.AddSubject(subject.PluginID, subject.Subject)
				require.NoError(t, err)
				builder.Event(signals.Event{ID: strconv.Itoa(i), Time: 1, Severity: "warning", Subject: n})
			}
			frame, err := builder.Frame()
			require.NoError(t, err)
			f.subjects = each
			return frame
		}
		update := func(round int) signals.Frame {
			f.seq++
			builder := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: &signals.Stream{Seq: f.seq, FirstSubject: each}})
			for i := range each {
				builder.Event(signals.Event{ID: strconv.Itoa(i), Time: int64(round), Severity: "warning", Subject: uint32(i)})
			}
			frame, err := builder.Frame()
			require.NoError(t, err)
			return frame
		}
		require.True(t, queue.Frame(describe()))

		for round := range 100 {
			require.True(t, queue.Frame(update(round+2)), "update %d", round)
			recounted(t, queue)
		}

		queue.Close()
		close(window.gate)
	})
}

// The end has its bytes kept for it, so that it goes without passing the bound.
func TestTheEndGoesWithinTheBytesThatMayBeUnacknowledged(t *testing.T) {
	for name, test := range map[string]struct {
		more  int
		cause string
	}{
		"with the bound filled":            {more: 10, cause: "completed"},
		"with a cause that takes escaping": {more: 700, cause: strings.Repeat("<", 200)},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window := bounded(t, 100, 8)
				queue.Limits().ReportBytesKept = 0
				sendLines(t, queue, &feed{}, 1, 1)
				bound := len(window.raw[0]) + test.more
				queue.Limits().Bytes = bound

				queue.End(test.cause)
				synctest.Wait()

				assert.LessOrEqual(t, queue.InflightBytes(), bound)
				queue.Ack(1)
				synctest.Wait()
				assert.Equal(t, "ended", window.last().label())
				queue.Close()
			})
		})
	}
}

func TestACountOfDroppedRowsIsTakenAtItsWidest(t *testing.T) {
	widest, err := json.Marshal(map[uint32]int{math.MaxUint32: math.MaxInt})
	require.NoError(t, err)

	assert.GreaterOrEqual(t, desktop.CountBytes, len(widest)-1, "an entry and its comma")
}

// A frame is charged for what it keeps reachable: the texts of replaced events too, until they are copied out of it.
func TestAWaitingEventsFrameIsChargedForWhatItKeepsReachable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, nil)
		f := &feed{}
		large := strings.Repeat("m", 64<<10)
		for i := range 20 {
			require.True(t, queue.Frame(f.events(t, ev{"same", int64(2*i + 2), large}, ev{"new" + strconv.Itoa(i), int64(2*i + 1), "tiny"})))
			recounted(t, queue)

			reachable, charged := queue.HeldEventStorage()
			require.LessOrEqual(t, reachable, 2*charged, "after frame %d: %d bytes are reachable and %d charged", i, reachable, charged)
		}

		close(window.gate)
		drain(queue, window)

		assert.Len(t, window.column("id"), 21)
		queue.Close()
	})
}

func longLine(t *testing.T, f *feed, text int) signals.Frame {
	t.Helper()
	return f.logs(t, 0, ln{0, strings.Repeat("x", text)})
}

// longEvents is a frame of so many events that no message of theirs is past what one may be.
func longEvents(t *testing.T, f *feed, text int) signals.Frame {
	t.Helper()
	events := make([]ev, 32)
	for i := range events {
		events[i] = ev{id: "e" + strconv.FormatUint(f.seq, 10) + "-" + strconv.Itoa(i), at: int64(len(events) - i), message: strings.Repeat("x", text/len(events))}
	}
	return f.events(t, events...)
}

// The note of what was cut goes on its own when the payload that it was said of has no room for it.
func TestTheNoteOfWhatWasCutDoesNotTakeAPayloadPastItsBound(t *testing.T) {
	const bound = 1 << 20
	for name, test := range map[string]struct {
		small func(*desktop.QueueLimits)
		frame func(*testing.T, *feed, int) signals.Frame
	}{
		"lines":  {small: func(*desktop.QueueLimits) {}, frame: longLine},
		"events": {small: func(l *desktop.QueueLimits) { l.MergedBytes = bound }, frame: longEvents},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window, _ := newQueue(t, test.small)
				f := &feed{}
				var first signals.Frame
				if name == "lines" {
					first = f.line(t, "first")
				} else {
					first = f.events(t, ev{"first", 1, "once"})
				}
				require.True(t, queue.Frame(first))
				time.Sleep(time.Second)
				drain(queue, window)

				// The frame is made to be a hundred bytes short of the bound with the envelope of a payload.
				seq := f.seq
				probe := encoded(t, test.frame(t, f, 0))
				f.seq = seq
				frame := test.frame(t, f, bound-100-probe-len(`{"seq":2,"type":"rows","frames":[]}`))
				require.Less(t, encoded(t, frame), bound-100)
				require.Greater(t, encoded(t, frame), bound-300)
				frame.Meta.Truncated = signals.Cut(signals.CauseUTF8)
				require.True(t, queue.Frame(frame))
				time.Sleep(time.Second)
				drain(queue, window)

				assert.LessOrEqual(t, window.longest(), bound)
				var causes []signals.Cause
				for _, got := range window.read() {
					causes = append(causes, got.Meta.Truncated.Causes...)
				}
				assert.Contains(t, causes, signals.CauseUTF8)
				queue.Close()
			})
		})
	}
}

// A payload is held to its bound as it is on the wire, its envelope and what its frame says of itself included.
func TestTwoLinesThatOnlyFitWithoutTheirFrameGoApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, _ := newQueue(t, nil)
		f := &feed{}
		body := strings.Repeat("x", 524_200)

		require.True(t, queue.Frame(f.line(t, "first")))
		time.Sleep(time.Second)
		require.True(t, queue.Frame(f.logs(t, 0, ln{0, body}, ln{0, body})))
		time.Sleep(time.Second)
		drain(queue, window)

		assert.Equal(t, []string{"first", body, body}, window.column("body"))
		assert.LessOrEqual(t, window.longest(), 1<<20)
		queue.Close()
	})
}

// What is in flight is what was emitted, to the byte.
func TestWhatIsInFlightIsTheLengthOfWhatWasEmitted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 100, 8)
		f := &feed{}
		steps := []func(){
			func() { require.True(t, queue.Frame(f.line(t, "one"))) },
			func() { require.True(t, queue.Frame(f.line(t, `two \ "`))) },
			func() { require.True(t, queue.Report(ready)) },
			func() { require.True(t, queue.Answer([]signals.Frame{f.events(t, ev{"a", 1, "once"})}, nil)) },
			func() { queue.End("completed") },
		}

		emitted := 0
		for i, step := range steps {
			step()
			synctest.Wait()
			recounted(t, queue)
			require.Len(t, window.payloads(), i+1)
			emitted += len(window.raw[i])
			assert.Equal(t, emitted, queue.InflightBytes(), "after payload %d", i+1)
		}
	})
}

// What is never dropped is within its bound also after rows are dropped and their counts are kept.
func TestWhatIsKeptNeverPassesItsBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const bound = 1 << 10
		queue, window := held(t, func(l *desktop.QueueLimits) { l.BatchRows, l.Payloads, l.ReportPlaces, l.KeptBytes = 1, 2, 1, bound })
		f := &feed{}

		taken := true
		for i := 0; taken && i < 100; i++ {
			taken = queue.Frame(f.line(t, "line"))
			assert.LessOrEqual(t, queue.HeldKept(), bound, "after frame %d", i)
			recounted(t, queue)
		}

		queue.Close()
		close(window.gate)
	})
}

// No frame is encoded while the queue is held: an ack would wait for it.
func TestNoFrameIsEncodedUnderTheLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, _ := newQueue(t, func(l *desktop.QueueLimits) { l.BatchRows, l.BatchBytes = 2, 4<<10 })
		encoded := 0
		queue.OnFrameEncoding(func() {
			encoded++
			assert.True(t, queue.Unlocked(), "a frame is encoded under the lock")
		})
		f := &feed{}
		for _, frame := range []signals.Frame{f.logs(t, 2, ln{0, "a"}, ln{1, "b"}, ln{0, "c"}), f.described(t, 40, 300)} {
			require.True(t, queue.Frame(frame))
			synctest.Wait()
		}

		assert.Positive(t, encoded)
		queue.Close()
		_ = window
	})
}

// The entries of two payloads of events that are made one may be more than one frame brings.
func TestTheEntriesOfEventsMadeOneStayWithinTheCapOfAFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const each = 2100
		queue, window := held(t, nil)
		f := &feed{}
		described := func(id string) signals.Frame {
			f.seq++
			builder := signals.NewEvents(signals.EventsSpec{Source: hubtest.Source(hubtest.Alpha), Stream: &signals.Stream{Seq: f.seq, FirstSubject: f.subjects}})
			var last uint32
			for range each {
				subject := hubtest.Subject(hubtest.Alpha, "a", "things", strconv.FormatUint(uint64(f.subjects), 10))
				n, err := builder.AddSubject(subject.PluginID, subject.Subject)
				require.NoError(t, err)
				f.subjects, last = f.subjects+1, n
			}
			builder.Event(signals.Event{ID: id, Time: 1, Severity: "warning", Subject: last})
			frame, err := builder.Frame()
			require.NoError(t, err)
			return frame
		}
		require.True(t, queue.Frame(described("a")))
		require.True(t, queue.Frame(described("b")))
		recounted(t, queue)

		close(window.gate)
		drain(queue, window)

		entries := 0
		for _, frame := range window.read() {
			assert.LessOrEqual(t, len(frame.Meta.Subjects), signals.MaxTableEntries)
			entries += len(frame.Meta.Subjects)
		}
		assert.Equal(t, 2*each, entries)
		assert.ElementsMatch(t, []string{"a", "b"}, window.column("id"))
		queue.Close()
	})
}

// What is left of a payload of merged events that lost its rows holds the table entries and not the events.
func TestAnEmptiedPayloadDoesNotReachTheEventsItDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, func(l *desktop.QueueLimits) { l.Payloads, l.ReportPlaces = 4, 2 })
		f := &feed{}
		require.True(t, queue.Frame(f.events(t, ev{"a", 1, "once"})))
		require.True(t, queue.Frame(f.events(t, ev{"b", 2, "once"})))
		held, _ := queue.HeldEventRoom()
		require.Equal(t, 2, held)

		require.True(t, queue.Report(caughtUp("s")))
		require.True(t, queue.Frame(f.events(t, ev{"c", 3, "once"})))

		bare, holding := queue.Emptied()
		assert.Equal(t, 1, bare, "the older payload lost its events")
		assert.Zero(t, holding, "what is left of it keeps none of them")
		queue.Close()
		close(window.gate)
	})
}

// A frame of no line is kept as its tables and what was cut, and what stays is charged.
func TestPayloadsWithNoRowAreCompactedAndCharged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, func(l *desktop.QueueLimits) { l.KeptBytes = 4 << 10 })
		f := &feed{}
		taken := true
		for i := 0; taken && i < 100; i++ {
			cut := f.logs(t, 0)
			cut.Meta.Truncated = signals.Cut(signals.CauseBytes)
			taken = queue.Frame(cut) && queue.Report(caughtUp("s"+strconv.Itoa(i)))
			recounted(t, queue)
		}

		assert.False(t, taken, "payloads that say only what was cut are charged too")
		queue.Close()
		close(window.gate)
	})
}

func TestTheCountsOfDroppedLinesAreCharged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, func(l *desktop.QueueLimits) {
			l.BatchRows, l.Payloads, l.ReportPlaces, l.KeptBytes = 200, 2, 1, 80<<10
		})
		f := &feed{}
		lines := make([]ln, 200)
		for i := range lines {
			lines[i] = ln{source: uint32(i), body: "x"}
		}
		require.True(t, queue.Frame(f.logs(t, len(lines), lines...)))
		taken := true
		for i := 0; taken && i < 40; i++ {
			taken = queue.Frame(f.logs(t, 0, lines...)) && queue.Report(caughtUp("s"+strconv.Itoa(i)))
		}

		assert.False(t, taken, "each payload that lost its lines holds a count for each source")
		queue.Close()
		close(window.gate)
	})
}

func TestTablesPastAPayloadAreSentInSeveral(t *testing.T) {
	for name, stalled := range map[string]bool{"a window that keeps up": false, "frames that wait": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window := bounded(t, 100, 8)
				queue.Limits().BatchBytes = 8 << 10
				if stalled {
					window.gate = make(chan struct{})
					require.True(t, queue.Report(ready))
					synctest.Wait()
				}
				f := &feed{}
				for range 3 {
					require.True(t, queue.Frame(f.described(t, 40, 300)))
					recounted(t, queue)
				}
				require.True(t, queue.Frame(f.logs(t, 1, ln{120, "after"})))
				if stalled {
					close(window.gate)
				}
				drain(queue, window)

				assert.LessOrEqual(t, window.longest(), 10<<10, "no payload is past what a payload may hold")
				sources := 0
				for _, frame := range window.read() {
					sources += len(frame.Meta.Sources)
				}
				assert.Equal(t, 121, sources)
				assert.Equal(t, []string{"after"}, window.column("body"))
				queue.Close()
			})
		})
	}
}

// Tables that go ahead in payloads of their own go behind the lines that were taken before them, which name earlier entries.
func TestTablesThatGoAheadStayBehindTheLinesBeforeThem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, _ := newQueue(t, func(l *desktop.QueueLimits) { l.BatchBytes = 8 << 10 })
		f := &feed{}

		require.True(t, queue.Frame(f.line(t, "before")))
		require.True(t, queue.Frame(f.described(t, 40, 300)))
		time.Sleep(time.Second)
		drain(queue, window)

		assert.Equal(t, []string{"before"}, window.column("body"))
		queue.Close()
	})
}

// A frame whose tables leave no room for its lines is still split, a line at the least to each part.
func TestAFrameWithLargeTablesAndManyLinesIsSplit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, _ := newQueue(t, func(l *desktop.QueueLimits) { l.BatchBytes = 4 << 10 })
		f := &feed{}
		frame := f.logs(t, 52, ln{0, strings.Repeat("a", 800)}, ln{1, "b"}, ln{2, "c"})
		require.Greater(t, encoded(t, frame), 4<<10, "the frame is past what a payload holds")
		require.Less(t, entriesOf(t, frame), 4<<10, "its tables alone are not")

		require.True(t, queue.Frame(frame))
		time.Sleep(time.Second)
		drain(queue, window)

		assert.Equal(t, []string{strings.Repeat("a", 800), "b", "c"}, window.column("body"))
		queue.Close()
	})
}

// Escaping makes text longer on the wire, and it is what is on the wire that the bounds count.
func TestTheBytesOfAPayloadAreThoseOfItsJSON(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		body := strings.Repeat(`\`, 2000)
		f := &feed{}
		first, second, third := f.logs(t, 1, ln{0, body}), f.logs(t, 0, ln{0, body}), f.logs(t, 0, ln{0, body})
		queue, window := bounded(t, 100, 8)
		queue.Limits().Bytes, queue.Limits().ReportBytesKept = 2*encoded(t, first)+encoded(t, first)/2, 0

		for _, frame := range []signals.Frame{first, second, third} {
			require.True(t, queue.Frame(frame))
			synctest.Wait()
		}

		assert.Len(t, window.payloads(), 2, "the third would take what is not acknowledged past the bound")
		queue.Close()
	})
}

// A payload that cannot be split may cost more than the bound: a window with nothing to acknowledge is sent it, or the session would never move again.
func TestAWindowWithNothingToAcknowledgeIsSentAPayloadPastTheBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 100, 8)
		queue.Limits().Bytes, queue.Limits().ReportBytesKept = 100, 0
		f := &feed{}

		require.True(t, queue.Frame(f.line(t, strings.Repeat("x", 500))))
		synctest.Wait()

		assert.Len(t, window.payloads(), 1)
		queue.Close()
	})
}

func TestAFrameOfMoreLinesThanAPayloadIsSplit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, _ := newQueue(t, nil)
		f := &feed{}
		lines := make([]ln, 250)
		for i := range lines {
			lines[i] = ln{source: uint32(i % 3), body: numberedLine(i)}
		}

		require.True(t, queue.Frame(f.logs(t, 3, lines...)))
		drain(queue, window)
		time.Sleep(time.Second)
		drain(queue, window)

		require.Len(t, window.payloads(), 3)
		var rows []int
		for _, frame := range window.read() {
			rows = append(rows, frame.Rows)
		}
		assert.Equal(t, []int{0, 100, 100, 50}, rows, "the entries of the sources, and then the lines")
		bodies := window.column("body")
		require.Len(t, bodies, 250)
		assert.Equal(t, numberedLine(0), bodies[0])
		assert.Equal(t, numberedLine(249), bodies[249])
		queue.Close()
	})
}

// A frame is split by its bytes as by its lines, and a line that alone is past them goes as one.
func TestAFrameOfMoreBytesThanAPayloadIsSplit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, _ := newQueue(t, nil)
		queue.Limits().BatchBytes = 4 << 10
		f := &feed{}
		long, short := strings.Repeat("x", 10<<10), strings.Repeat("y", 1500)

		require.True(t, queue.Frame(f.logs(t, 1, ln{0, short}, ln{0, short}, ln{0, short}, ln{0, long}, ln{0, short})))
		time.Sleep(time.Second)
		drain(queue, window)

		var rows []int
		for _, frame := range window.read() {
			rows = append(rows, frame.Rows)
		}
		assert.Equal(t, []int{0, 2, 1, 1, 1}, rows)
		assert.Equal(t, []string{short, short, short, long, short}, window.column("body"))
		queue.Close()
	})
}

func TestWhatWasAcceptedIsDeliveredBeforeTheSessionFails(t *testing.T) {
	for name, test := range map[string]struct {
		places  int
		bodies  []string
		dropped map[string]int
	}{
		"with room for it":    {places: 100, bodies: []string{"sent", "first", "second"}, dropped: map[string]int{}},
		"with no room for it": {places: 1, bodies: []string{"sent"}, dropped: map[string]int{"1": 1, "4": 1}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window := bounded(t, test.places, 3)
				queue.Limits().TableEntries = 6
				window.gate = make(chan struct{})
				f := &feed{}
				require.True(t, queue.Frame(f.logs(t, 1, ln{0, "sent"})))
				synctest.Wait()
				require.True(t, queue.Frame(f.logs(t, 3, ln{1, "first"})))
				recounted(t, queue)
				require.True(t, queue.Frame(f.logs(t, 3, ln{4, "second"})))
				recounted(t, queue)

				assert.False(t, queue.Frame(f.logs(t, 1, ln{7, "refused"})))
				recounted(t, queue)
				close(window.gate)
				drain(queue, window)

				assert.Equal(t, "failed", window.last().Event.Cause)
				assert.Equal(t, test.bodies, window.column("body"))
				assert.Equal(t, test.dropped, window.dropped(), "what was dropped before the end is told")
				queue.Close()
			})
		})
	}
}

func TestAnAckThatComesWhileAPayloadIsWrittenFreesNothingThatWasNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 2, 1)
		writing := 0
		queue.BeforeEncoding(func() {
			writing++
			if writing == 2 {
				queue.Ack(100)
			}
		})
		f := &feed{}

		sendLines(t, queue, f, 1, 2)

		require.Len(t, window.payloads(), 2)
		assert.Equal(t, 1, queue.Unacknowledged(), "the second payload was not sent when the ack came")
		queue.Close()
	})
}

func TestAPayloadThatCannotBeWrittenTakesNoNumber(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, nil)
		frame := (&feed{}).events(t, ev{"a", 1, "broken"})
		require.True(t, queue.Frame(frame))
		// No caller may do this: it is how the test makes a frame that was taken fail to be written.
		frame.Fields[0].Times[0] = math.MaxInt64

		close(window.gate)
		synctest.Wait()

		assert.Equal(t, []uint64{1, 2, 3}, seqs(window.payloads()))
		assert.Equal(t, map[string]int{"0": 1}, window.dropped(), "the rows that could not be written are counted")
		assert.Equal(t, "failed", window.last().Event.Cause)
		queue.Close()
	})
}

func TestOneVersionOfAnEventWaitsAcrossAFrameOfSubjects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, nil)
		f := &feed{}
		require.True(t, queue.Frame(f.events(t, ev{"a", 1, "once"})))
		require.True(t, queue.Frame(f.about(t, "two")))
		require.True(t, queue.Frame(f.events(t, ev{"a", 2, "twice"})))

		close(window.gate)
		synctest.Wait()

		assert.Equal(t, []string{"a"}, window.column("id"))
		assert.Equal(t, []string{"twice"}, window.column("message"))
		assert.Empty(t, window.dropped())
		queue.Close()
	})
}

// The id of an event is its identity. Two that are not UTF-8 would be one in the window, which replaces their bytes, so a frame that brings one is refused.
func TestAFrameWithAnEventIDThatIsNotUTF8IsRefused(t *testing.T) {
	frame := (&feed{}).events(t, ev{"\xff", 2, "once"}, ev{"\xfe", 1, "once"})
	var tables signals.SessionTables
	require.NoError(t, frame.Validate(&tables), "the SDK, which the hub asks, takes such ids")

	for name, give := range map[string]func(*desktop.Queue) bool{
		"of a live session": func(q *desktop.Queue) bool { return q.Frame(frame) },
		"of an answer":      func(q *desktop.Queue) bool { return q.Answer([]signals.Frame{frame}, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window := bounded(t, 100, 8)

				assert.False(t, give(queue))
				drain(queue, window)

				assert.Equal(t, []string{"ended"}, window.labels())
				queue.Close()
			})
		})
	}
}

func TestEventsPastOnePayloadFollowInFurtherOnes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const bound = 3 << 10
		queue, window := held(t, func(l *desktop.QueueLimits) { l.MergedBytes = bound })
		f := &feed{}
		long := strings.Repeat("m", 1000)

		for _, frame := range []signals.Frame{
			f.events(t, ev{"a", 1, long}), f.about(t, "two"), f.events(t, ev{"b", 2, long}), f.events(t, ev{"c", 3, long}), f.events(t, ev{"a", 4, long}),
		} {
			require.True(t, queue.Frame(frame))
			recounted(t, queue)
		}
		close(window.gate)
		drain(queue, window)

		assert.GreaterOrEqual(t, len(window.payloads()), 3)
		assert.LessOrEqual(t, window.longest(), bound)
		ids := window.column("id")
		slices.Sort(ids)
		assert.Equal(t, []string{"a", "b", "c"}, ids, "one version of each, whichever payload holds it")
		assert.Empty(t, window.dropped())
		queue.Close()
	})
}

// What a caller of Frame, Report and Answer gave is written when it is given, save the rows of events.
func TestWhatAReportOrAnAnswerHoldsIsNotReadLater(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, nil)
		source := sourceState("s0", signals.StateStreaming)
		source.Source.Labels = []signals.Label{{Key: "k", Value: "before"}}
		total := 1
		counted := signals.SessionEvent{Kind: signals.SessionSummary, Summary: signals.Summary{Total: &total}}
		frame := (&feed{}).line(t, "before")

		require.True(t, queue.Report(source))
		require.True(t, queue.Report(counted))
		require.True(t, queue.Answer([]signals.Frame{frame}, nil))
		source.Source.Labels[0].Value, total = "after", 2
		copy(frame.Fields[1].Blob, "AFTER!")
		close(window.gate)
		drain(queue, window)

		all := strings.Join(window.raw, "")
		assert.Contains(t, all, `["k","before"]`)
		assert.Contains(t, all, `"total":1`)
		assert.Contains(t, all, `"before"]`)
		queue.Close()
	})
}

// A retirement that waits keeps its own numbers.
func TestARetirementThatWaitsIsNotChangedByItsCaller(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, nil)
		subjects, sources := []uint32{1, 2}, []uint32{3}
		require.True(t, queue.Report(signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Subjects: subjects, Sources: sources}}))

		subjects[0], sources[0] = 9, 9
		close(window.gate)
		synctest.Wait()

		got := window.last().Event.Retired
		require.NotNil(t, got)
		assert.Equal(t, []uint32{1, 2}, got.Subjects)
		assert.Equal(t, []uint32{3}, got.Sources)
		queue.Close()
	})
}

// Retirements that wait are one, up to what a table holds.
func TestRetirementsAreJoinedUpToWhatATableHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, nil)
		full := make([]uint32, signals.MaxTableEntries)
		require.True(t, queue.Report(signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Subjects: full}}))
		require.True(t, queue.Report(signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Subjects: []uint32{1}}}))

		assert.Equal(t, 2, queue.HeldItems())
		queue.Close()
		close(window.gate)
	})
}

// firing is a timer port whose callbacks the test makes, also after their timer was stopped, as one that had already fired.
type firing struct{ due []func() }

type fired struct{}

func (fired) Stop() bool { return false }

func (c *firing) AfterFunc(_ time.Duration, f func()) desktop.Timer {
	c.due = append(c.due, f)
	return fired{}
}

// A timer that fired for a payload that something else has sent is not the wait of the next one.
func TestATimerThatFiredTooLateDoesNotEndTheNextPayload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		window, clock := &screen{t: t}, &firing{}
		queue, err := desktop.NewQueue(desktop.QueueConfig{Emit: window.emit, AfterFunc: clock.AfterFunc})
		require.NoError(t, err)
		f := &feed{}
		require.True(t, queue.Frame(f.line(t, "one")))
		require.True(t, queue.Report(ready))
		require.True(t, queue.Frame(f.line(t, "two")))
		synctest.Wait()
		require.Len(t, window.payloads(), 2)
		require.Len(t, clock.due, 2)

		clock.due[0]()
		synctest.Wait()

		assert.Len(t, window.payloads(), 2, "the second payload still waits for company")
		clock.due[1]()
		synctest.Wait()
		assert.Len(t, window.payloads(), 3)
		queue.Close()
	})
}

// Rows leave a part of the bytes to reports, which use it.
func TestTheBytesKeptForReportsAreNotForRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &feed{}
		first, second := f.logs(t, 1, ln{0, strings.Repeat("a", 500)}), f.logs(t, 0, ln{0, strings.Repeat("b", 500)})
		queue, window := bounded(t, 100, 8)
		queue.Limits().Bytes, queue.Limits().ReportBytesKept = encoded(t, first)+encoded(t, second)+200, 400

		require.True(t, queue.Frame(first))
		synctest.Wait()
		require.True(t, queue.Frame(second))
		synctest.Wait()
		require.Len(t, window.payloads(), 1, "the second line would take the bytes kept for reports")
		queue.Ack(1)
		synctest.Wait()
		assert.Len(t, window.payloads(), 2)
		require.True(t, queue.Report(ready))
		synctest.Wait()
		assert.Len(t, window.payloads(), 3, "a report uses them")
		queue.Close()
	})
}

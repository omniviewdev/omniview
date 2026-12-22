package desktop_test

import (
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

// What is left of a payload of merged events that lost its rows holds the table entries and not the events.
func TestAnEmptiedPayloadDoesNotReachTheEventsItDropped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := held(t, func(l *desktop.QueueLimits) { l.Payloads, l.ReportPlaces = 4, 2 })
		f := &feed{}
		require.True(t, queue.Frame(f.events(t, ev{"a", 1, "once"})))
		require.True(t, queue.Frame(f.events(t, ev{"b", 2, "once"})))
		merged := queue.HeldMerged()
		require.Len(t, merged, 1)

		require.True(t, queue.Report(caughtUp("s")))
		require.True(t, queue.Frame(f.events(t, ev{"c", 3, "once"})))

		emptied := queue.HeldEmptied()
		require.NotEmpty(t, emptied, "the older payload lost its events")
		assert.NotSame(t, merged[0], emptied[0], "a pointer into the merged payload keeps all of its events")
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
			assert.Empty(t, queue.HeldFrames(), "a frame with no line is not kept as it came")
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
		assert.Equal(t, []int{100, 100, 50}, rows)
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
		assert.Equal(t, []int{2, 1, 1, 1}, rows)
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
				require.True(t, queue.Frame(f.logs(t, 3, ln{4, "second"})))

				assert.False(t, queue.Frame(f.logs(t, 1, ln{7, "refused"})))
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
		f := &feed{}
		frame := f.line(t, "broken")
		require.True(t, queue.Frame(frame))
		time.Sleep(time.Second)
		// No caller may do this: it is how the test makes a frame that was taken fail to be written.
		frame.Fields[0].Times[0] = math.MaxInt64

		close(window.gate)
		synctest.Wait()

		assert.Equal(t, []uint64{1, 2}, seqs(window.payloads()))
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
	for name, small := range map[string]func(*desktop.QueueLimits){
		"its rows":  func(l *desktop.QueueLimits) { l.MergedRows = 2 },
		"its bytes": func(l *desktop.QueueLimits) { l.MergedBytes = 3 << 10 },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window := held(t, small)
				f := &feed{}
				long := strings.Repeat("m", 1000)

				require.True(t, queue.Frame(f.events(t, ev{"a", 1, long})))
				require.True(t, queue.Frame(f.about(t, "two")))
				require.True(t, queue.Frame(f.events(t, ev{"b", 2, long})))
				require.True(t, queue.Frame(f.events(t, ev{"c", 3, long})))
				require.True(t, queue.Frame(f.events(t, ev{"a", 4, long})))
				close(window.gate)
				drain(queue, window)

				assert.GreaterOrEqual(t, len(window.payloads()), 3)
				ids := window.column("id")
				slices.Sort(ids)
				assert.Equal(t, []string{"a", "b", "c"}, ids, "one version of each, whichever payload holds it")
				assert.Empty(t, window.dropped())
				if name == "its rows" {
					for _, frame := range window.read() {
						assert.LessOrEqual(t, frame.Rows, 2)
					}
				}
				queue.Close()
			})
		})
	}
}

// Events that bring table entries are made one only while the entries of both leave the frame room for its events.
func TestEventsWithMoreTableEntriesThanAFrameTakesStayApart(t *testing.T) {
	for name, test := range map[string]struct{ tableBytes, payloads int }{
		"within the cap": {tableBytes: 1 << 20, payloads: 1},
		"past it":        {tableBytes: 1, payloads: 2},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window := held(t, func(l *desktop.QueueLimits) { l.MergedTableBytes = test.tableBytes })
				f := &feed{}
				first := f.events(t, ev{"a", 1, "once"})
				f.subjects = 0 // The next frame describes a subject again, as a new one.
				second := f.events(t, ev{"b", 2, "once"})
				second.Meta.Subjects[0].N = 1

				require.True(t, queue.Frame(first))
				require.True(t, queue.Frame(second))

				assert.Equal(t, test.payloads, queue.HeldItems())
				queue.Close()
				close(window.gate)
			})
		})
	}
}

// A caller of Report and Answer keeps what it gave: nothing of it is read later.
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

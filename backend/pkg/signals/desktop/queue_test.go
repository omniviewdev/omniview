package desktop_test

import (
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"math"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The window takes what the host sends it at its own pace, and an emit tells the host nothing of it. So the window acknowledges the highest payload it has taken in, and the queue
// bounds what it has sent and the window has not acknowledged, with what it holds back. These tests make the bounds small, and the window never blocks an emit unless a test says so.

// shown is a payload as the window reads it.
type shown struct {
	Seq     uint64            `json:"seq"`
	Type    string            `json:"type"`
	Frames  []json.RawMessage `json:"frames"`
	Dropped map[string]int    `json:"dropped"`
	NoData  []desktop.NoData  `json:"noData"`
	Event   *struct {
		Kind     string         `json:"kind"`
		Cause    string         `json:"cause"`
		SourceID string         `json:"sourceId"`
		Source   map[string]any `json:"source"`
		Summary  map[string]any `json:"summary"`
		Retired  *struct {
			Subjects []uint32 `json:"subjects"`
			Sources  []uint32 `json:"sources"`
		} `json:"retired"`
	} `json:"event"`
}

// label says what a payload is in one word: rows, answer, or the kind of its event.
func (s shown) label() string {
	if s.Event != nil {
		return s.Event.Kind
	}
	return s.Type
}

// screen is the window: it keeps what it was sent, and counts what the queue holds again as each payload comes.
type screen struct {
	t     *testing.T
	queue *desktop.Queue
	mu    sync.Mutex
	raw   []string
	got   []shown
	gate  chan struct{} // When not nil, an emit waits for it.
}

func (s *screen) emit(payload string) {
	if s.queue != nil {
		assert.Empty(s.t, s.queue.Recount())
	}
	s.mu.Lock()
	gate := s.gate
	s.mu.Unlock()
	if gate != nil {
		<-gate
	}
	var read shown
	if err := json.Unmarshal([]byte(payload), &read); err != nil {
		s.t.Errorf("a payload that is no JSON: %v: %s", err, payload)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw = append(s.raw, payload)
	s.got = append(s.got, read)
}

func (s *screen) payloads() []shown {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]shown(nil), s.got...)
}

func (s *screen) labels() []string {
	var out []string
	for _, p := range s.payloads() {
		out = append(out, p.label())
	}
	return out
}

func (s *screen) last() shown {
	got := s.payloads()
	require.NotEmpty(s.t, got)
	return got[len(got)-1]
}

// dropped adds up what every payload says it dropped, by the number of the source or subject.
func (s *screen) dropped() map[string]int {
	out := map[string]int{}
	for _, p := range s.payloads() {
		for n, count := range p.Dropped {
			out[n] += count
		}
	}
	return out
}

// read is the window's codec: it takes in every payload in order, holds the tables, and refuses a frame that names an entry that was not sent before it.
func (s *screen) read() []signals.Frame {
	s.t.Helper()
	var tables signals.SessionTables
	var frames []signals.Frame
	for _, p := range s.payloads() {
		if p.Type == "answer" {
			continue
		}
		for _, raw := range p.Frames {
			frame, err := signals.FromJSON(raw)
			require.NoError(s.t, err, "%s", raw)
			require.NoError(s.t, frame.Validate(&tables), "payload %d: %s", p.Seq, raw)
			require.NoError(s.t, tables.Add(&frame))
			frames = append(frames, frame)
		}
		if p.Event != nil && p.Event.Retired != nil {
			require.NoError(s.t, tables.Retire(signals.Retirement{Subjects: p.Event.Retired.Subjects, Sources: p.Event.Retired.Sources}))
		}
	}
	return frames
}

// column is the text of a string column of every frame, in the order sent.
func (s *screen) column(name string) []string {
	s.t.Helper()
	var out []string
	for _, frame := range s.read() {
		for i := range frame.Fields {
			if field := &frame.Fields[i]; field.Name == name {
				for row := range frame.Rows {
					out = append(out, string(field.Bytes(row)))
				}
			}
		}
	}
	return out
}

// timers counts the timers of a queue that are armed.
type timers struct{ armed atomic.Int32 }

type armed struct {
	timers *timers
	timer  *time.Timer
}

func (a armed) Stop() bool {
	stopped := a.timer.Stop()
	if stopped {
		a.timers.armed.Add(-1)
	}
	return stopped
}

func (c *timers) AfterFunc(d time.Duration, f func()) desktop.Timer {
	c.armed.Add(1)
	return armed{timers: c, timer: time.AfterFunc(d, func() {
		c.armed.Add(-1)
		f()
	})}
}

func newQueue(t *testing.T, small func(*desktop.QueueLimits)) (*desktop.Queue, *screen, *timers) {
	t.Helper()
	window, clock := &screen{t: t}, &timers{}
	queue, err := desktop.NewQueue(desktop.QueueConfig{Emit: window.emit, AfterFunc: clock.AfterFunc})
	require.NoError(t, err)
	window.queue = queue
	if small != nil {
		small(queue.Limits())
	}
	return queue, window, clock
}

// bounded is a queue that holds at most places payloads of rows for a window that does not acknowledge, with reports further places kept for reports, one line to a payload.
func bounded(t *testing.T, places, reports int) (*desktop.Queue, *screen) {
	t.Helper()
	queue, window, _ := newQueue(t, func(l *desktop.QueueLimits) {
		l.BatchRows, l.Payloads, l.ReportPlaces = 1, places+reports, reports
	})
	return queue, window
}

// feed makes the frames of one session: it numbers them and their new table entries as a provider does.
type feed struct {
	seq               uint64
	subjects, sources uint32
}

type ln struct {
	source uint32
	body   string
}

var fixtureOrigin = hubtest.Subject(hubtest.Alpha, "a", "things", "one") //nolint:gochecknoglobals // the one subject of the sessions of these tests

// logs is the next logs frame: it describes describe new sources, and holds the lines.
func (f *feed) logs(t testing.TB, describe int, lines ...ln) signals.Frame {
	t.Helper()
	f.seq++
	builder := signals.NewLogs(signals.LogsSpec{
		Source: hubtest.Source(hubtest.Alpha),
		Stream: &signals.Stream{Seq: f.seq, FirstSubject: f.subjects, FirstSource: f.sources},
	})
	if describe > 0 && f.subjects == 0 {
		_, err := builder.AddSubject(fixtureOrigin.PluginID, fixtureOrigin.Subject)
		require.NoError(t, err)
		f.subjects++
	}
	for range describe {
		_, err := builder.AddSource("s"+strconv.FormatUint(uint64(f.sources), 10), 0, true)
		require.NoError(t, err)
		f.sources++
	}
	for _, l := range lines {
		builder.Line(signals.Line{Source: l.source, Body: []byte(l.body)})
	}
	frame, err := builder.Frame()
	require.NoError(t, err)
	return frame
}

// line is the next frame with one line of source 0, which the first frame of the feed describes.
func (f *feed) line(t *testing.T, body string) signals.Frame {
	t.Helper()
	describe := 0
	if f.sources == 0 {
		describe = 1
	}
	return f.logs(t, describe, ln{0, body})
}

func summary(streaming int) signals.SessionEvent {
	return signals.SessionEvent{Kind: signals.SessionSummary, Summary: signals.Summary{Streaming: streaming}}
}

func sourceState(id string, state signals.SourceState) signals.SessionEvent {
	return signals.SessionEvent{Kind: signals.SessionSource, Source: signals.SourceInfo{ID: id, State: state}}
}

func caughtUp(id string) signals.SessionEvent {
	return signals.SessionEvent{Kind: signals.SessionCaughtUp, SourceID: id}
}

var ready = signals.SessionEvent{Kind: signals.SessionReady} //nolint:gochecknoglobals // a report with nothing in it

// sendLines gives the queue a payload of its own for each of the lines from first to last.
func sendLines(t *testing.T, queue *desktop.Queue, f *feed, first, last int) {
	t.Helper()
	for i := first; i <= last; i++ {
		require.True(t, queue.Frame(f.line(t, numberedLine(i))))
		synctest.Wait()
	}
}

func numberedLine(i int) string {
	if i < 10 {
		return "l0" + strconv.Itoa(i)
	}
	return "l" + strconv.Itoa(i)
}

func seqs(payloads []shown) []uint64 {
	var out []uint64
	for _, p := range payloads {
		out = append(out, p.Seq)
	}
	return out
}

func TestEveryPayloadCarriesItsSequenceNumberCountedFromOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 100, 8)
		f := &feed{}

		sendLines(t, queue, f, 1, 2)
		require.True(t, queue.Report(ready))
		synctest.Wait()
		sendLines(t, queue, f, 3, 3)
		queue.End("completed")
		synctest.Wait()

		assert.Equal(t, []string{"rows", "rows", "ready", "rows", "ended"}, window.labels())
		assert.Equal(t, []uint64{1, 2, 3, 4, 5}, seqs(window.payloads()), "every payload is numbered when it is sent, so that the order is one order")
		assert.Equal(t, "completed", window.last().Event.Cause)
		queue.Wait()
	})
}

func TestAnOlderAcknowledgementChangesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 3, 2)
		f := &feed{}
		sendLines(t, queue, f, 1, 3)
		queue.Ack(3)
		require.Zero(t, queue.Unacknowledged())

		queue.Ack(1)
		sendLines(t, queue, f, 4, 6)

		assert.Len(t, window.payloads(), 6)
		assert.Equal(t, 3, queue.Unacknowledged())
	})
}

func TestAnAcknowledgementOfWhatWasNotSentOnlyAcknowledgesWhatWas(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 2, 2)
		f := &feed{}
		sendLines(t, queue, f, 1, 2)

		queue.Ack(1 << 40)
		require.Zero(t, queue.Unacknowledged())
		sendLines(t, queue, f, 3, 5)

		assert.Len(t, window.payloads(), 4, "the payloads that were not sent yet are not acknowledged in advance")
		assert.Equal(t, 2, queue.Unacknowledged())
		queue.Ack(4)
		synctest.Wait()
		assert.Len(t, window.payloads(), 5, "an acknowledgement that came too early does not stand in the way of the real ones")
	})
}

func TestAWindowThatAcknowledgesIsNeverDroppedFrom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 2, 2)
		f := &feed{}
		for i := 1; i <= 8; i++ {
			sendLines(t, queue, f, i, i)
			queue.Ack(uint64(i))
		}

		assert.Equal(t, []string{"l01", "l02", "l03", "l04", "l05", "l06", "l07", "l08"}, window.column("body"))
		assert.Empty(t, window.dropped())
	})
}

// The default bounds: whatever the session sends, a window that never acknowledges is sent no more than 256 payloads, and what waits for it does not grow.
func TestAStalledWindowIsSentAtMost256Payloads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, _ := newQueue(t, nil)
		f := &feed{}
		lines := make([]ln, signals.MaxBatchRows)
		for i := range lines {
			lines[i] = ln{0, "line"}
		}
		require.True(t, queue.Frame(f.logs(t, 1)))
		for i := range 600 {
			require.True(t, queue.Frame(f.logs(t, 0, lines...)))
			if i%3 == 0 {
				require.True(t, queue.Report(summary(i%7)))
			}
			synctest.Wait()
		}

		sent := len(window.payloads())
		assert.LessOrEqual(t, sent, 256)
		assert.Greater(t, sent, 224, "the reports have places of their own past the ones that lines fill")
		assert.LessOrEqual(t, queue.HeldItems(), 4, "what waits for a window that takes nothing stays flat")

		queue.End("closed")
		synctest.Wait()
		assert.LessOrEqual(t, len(window.payloads()), 256, "the end does not take the window past the bound")
	})
}

// Whatever it is that waits, the bytes that are not acknowledged are bounded too.
func TestTheBytesThatAreNotAcknowledgedAreBoundedToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &feed{}
		first := f.logs(t, 1, ln{0, "0123456789"}, ln{0, "0123456789"})
		cost := encoded(t, first)
		queue, window, _ := newQueue(t, func(l *desktop.QueueLimits) {
			l.BatchRows, l.Bytes, l.ReportBytesKept = 2, cost*3/2, 0
		})
		require.True(t, queue.Frame(first))
		synctest.Wait()
		require.True(t, queue.Frame(f.logs(t, 0, ln{0, "first_____"}, ln{0, "second____"})))
		require.True(t, queue.Frame(f.logs(t, 0, ln{0, "third_____"}, ln{0, "fourth____"})))
		synctest.Wait()
		assert.Equal(t, []string{"0123456789", "0123456789"}, window.column("body"),
			"a second payload with lines would take the unacknowledged bytes over the bound")

		drain(queue, window)

		assert.Equal(t, []string{"0123456789", "0123456789", "third_____", "fourth____"}, window.column("body"))
		assert.Equal(t, map[string]int{"0": 2}, window.dropped())
	})
}

func TestAReportNeverOvertakesItsRowsAndIsNeverHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 2, 3)
		f := &feed{}
		sendLines(t, queue, f, 1, 2)

		// The window is at the bound. A new source is described by rows that are dropped, and then the replay of it is over: the window must hear it, and must know the source by then.
		require.True(t, queue.Frame(f.logs(t, 1, ln{1, "x1"})))
		require.True(t, queue.Frame(f.logs(t, 0, ln{1, "x2"})))
		require.True(t, queue.Report(caughtUp("s1")))
		synctest.Wait()

		assert.Equal(t, []string{"rows", "rows", "rows", "caughtUp"}, window.labels(), "the report was sent although the window has acknowledged nothing")
		assert.Equal(t, map[string]int{"1": 2}, window.payloads()[2].Dropped, "the lines in front of the report are dropped and counted")
		assert.Equal(t, []string{"l01", "l02"}, window.column("body"))
		frames := window.read()
		assert.Equal(t, "s1", frames[len(frames)-1].Meta.Sources[0].ID, "the entry of the source was sent before the report about it")

		// What follows the report waits as before: what was sent ahead of it holds its places until it is acknowledged, as the lines do.
		sendLines(t, queue, f, 3, 3)
		assert.Len(t, window.payloads(), 4)
		queue.Ack(4)
		synctest.Wait()
		assert.Equal(t, []string{"l01", "l02", "l03"}, window.column("body"))
	})
}

// A report waits only when its places are taken too, and then it waits with a bound of its own.
func TestReportsPastTheirPlacesWaitForAnAcknowledgement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 1, 2)
		for i := range 20 {
			require.True(t, queue.Report(summary(i)))
			synctest.Wait()
		}

		assert.Len(t, window.payloads(), 2, "one place of the three is kept for the end")
		assert.Equal(t, 1, queue.HeldItems(), "the summaries that wait are the latest one")
		queue.Ack(2)
		synctest.Wait()
		assert.EqualValues(t, 19, window.last().Event.Summary["streaming"])
	})
}

func TestTheReportsThatPileUpAreKeptAsTheLatestOfEachSourceAndOneSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 100, 2)
		window.gate = make(chan struct{})
		require.True(t, queue.Report(ready)) // The sender takes it and waits in the window.
		synctest.Wait()

		for _, event := range []signals.SessionEvent{
			sourceState("a", signals.StateConnecting), sourceState("b", signals.StateConnecting), summary(1),
			sourceState("a", signals.StateStreaming), caughtUp("a"), summary(2), caughtUp("a"), ready,
		} {
			require.True(t, queue.Report(event))
		}
		queue.Ack(1)
		close(window.gate)
		synctest.Wait()
		queue.Ack(8)
		synctest.Wait()

		var got []string
		for _, p := range window.payloads()[1:] {
			word := p.label()
			if p.Event.Source != nil {
				word += fmt.Sprint(" ", p.Event.Source["id"], " ", p.Event.Source["state"])
			}
			got = append(got, word)
		}
		assert.Equal(t, []string{"source b connecting", "source a streaming", "summary", "caughtUp", "ready"}, got)
		assert.EqualValues(t, 2, window.payloads()[3].Event.Summary["streaming"])
	})
}

func TestARetiredEntryIsForwardedAfterItsRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 100, 8)
		window.gate = make(chan struct{})
		f := &feed{}
		require.True(t, queue.Frame(f.logs(t, 2, ln{0, "zero"}, ln{1, "one"})))
		synctest.Wait()
		retired := []uint32{0}
		require.True(t, queue.Report(signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Sources: retired}}))
		require.True(t, queue.Report(signals.SessionEvent{Kind: signals.SessionRetired, Retired: signals.Retirement{Sources: []uint32{1}}}))
		require.True(t, queue.Frame(f.logs(t, 1, ln{2, "two"})))
		retired[0] = 99 // The caller's slice is its own again.

		close(window.gate)
		synctest.Wait()

		require.Equal(t, []string{"rows", "rows", "retired", "rows"}, window.labels())
		assert.Equal(t, []uint32{0, 1}, window.payloads()[2].Event.Retired.Sources, "retirements that follow each other are one")
		assert.Equal(t, []string{"zero", "one", "two"}, window.column("body"), "the window reads every line with the source it names")
	})
}

func TestANewerAnswerReplacesTheUnsentOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 100, 8)
		answer := func(value float64) []signals.Frame {
			return []signals.Frame{hubtest.NumericFrame(hubtest.Source(hubtest.Alpha), "cpu", []signals.QuerySubject{fixtureOrigin}, []float64{value}, 1)}
		}

		for i := 1; i <= 5; i++ {
			require.True(t, queue.Answer(answer(float64(i)), nil))
			synctest.Wait()
		}

		require.Len(t, window.payloads(), 1, "at most one answer is unacknowledged")
		assert.Equal(t, 1, queue.HeldItems())
		queue.Ack(1)
		synctest.Wait()
		require.Len(t, window.payloads(), 2)
		frame, err := signals.FromJSON(window.last().Frames[0])
		require.NoError(t, err)
		assert.Equal(t, []float64{5}, frame.Fields[1].Numbers, "the newest answer covers the ones that it replaced")
		assert.Equal(t, "answer", window.last().Type)
		assert.Contains(t, window.raw[1], `"noData":[]`)
	})
}

// The frames of an answer are the queue's once given: a caller that fills its slice again changes nothing.
func TestAnAnswerIsKeptAsItWasGiven(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 100, 8)
		window.gate = make(chan struct{})
		require.True(t, queue.Report(ready))
		synctest.Wait()
		frames := []signals.Frame{signals.NoData(signals.KindNumeric, signals.StatusFailed, "first")}
		noData := []desktop.NoData{{Frame: 0, Subject: 1, Signal: 2}}
		require.True(t, queue.Answer(frames, noData))

		frames[0], noData[0] = signals.NoData(signals.KindNumeric, signals.StatusFailed, "second"), desktop.NoData{}
		close(window.gate)
		synctest.Wait()

		assert.Contains(t, window.raw[1], `"message":"first"`)
		assert.Equal(t, []desktop.NoData{{Frame: 0, Subject: 1, Signal: 2}}, window.last().NoData)
	})
}

func TestAnAnswerThatCannotBeWrittenEndsTheSessionAsFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 100, 8)
		frame := hubtest.NumericFrame(hubtest.Source(hubtest.Alpha), "cpu", []signals.QuerySubject{fixtureOrigin}, []float64{1}, 1)
		frame.Fields[1].Numbers = []float64{math.NaN()}

		queue.Answer([]signals.Frame{frame}, nil)
		synctest.Wait()

		assert.Equal(t, []string{"ended"}, window.labels())
		assert.Equal(t, "failed", window.last().Event.Cause)
		assert.False(t, queue.Answer(nil, nil))
	})
}

func TestTheEndComesAfterTheLinesAndNothingFollowsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, clock := newQueue(t, nil)
		f := &feed{}
		require.True(t, queue.Frame(f.line(t, "held")))

		queue.End("restarted")
		queue.End("completed")
		assert.False(t, queue.Frame(f.line(t, "late")))
		assert.False(t, queue.Report(ready))
		synctest.Wait()

		assert.Equal(t, []string{"rows", "ended"}, window.labels())
		assert.Equal(t, "restarted", window.last().Event.Cause)
		assert.Equal(t, []string{"held"}, window.column("body"))
		assert.Zero(t, clock.armed.Load())
	})
}

func TestAClosedQueueDropsWhatItHeldAndTakesNoMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, clock := newQueue(t, nil)
		f := &feed{}
		require.True(t, queue.Frame(f.line(t, "held")))

		queue.Close()
		queue.Close()
		assert.False(t, queue.Frame(f.line(t, "late")))
		assert.False(t, queue.Report(ready))
		assert.False(t, queue.Answer(nil, nil))
		queue.End("closed")
		queue.Ack(9)
		time.Sleep(time.Hour)
		synctest.Wait()

		assert.Empty(t, window.payloads())
		assert.Zero(t, clock.armed.Load())
		assert.Zero(t, queue.HeldItems()+queue.HeldEntries())
		queue.Wait()
	})
}

// Close ends everything the queue holds also while a send is blocked in the window, and does not wait for it.
func TestACloseWhileASendIsBlockedSendsNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 100, 8)
		window.gate = make(chan struct{})
		f := &feed{}
		sendLines(t, queue, f, 1, 3)

		queue.Close()

		assert.Zero(t, queue.HeldItems())
		joined := make(chan struct{})
		go func() {
			queue.Wait()
			close(joined)
		}()
		synctest.Wait()
		select {
		case <-joined:
			t.Fatal("the sender is still in the window")
		default:
		}
		close(window.gate)
		<-joined
		assert.Len(t, window.payloads(), 1, "the send that was being made is the only one")
	})
}

// A queue with nothing to say holds no timer and no goroutine: a goroutine that it left would fail the bubble, as this queue is not closed.
func TestAnIdleQueueHoldsNoTimerAndNoGoroutine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, clock := newQueue(t, nil)
		assert.Zero(t, clock.armed.Load())
		f := &feed{}
		require.True(t, queue.Frame(f.line(t, "one")))
		assert.EqualValues(t, 1, clock.armed.Load(), "the one timer is the wait of a payload of lines for company")
		assert.Empty(t, window.payloads())

		time.Sleep(50 * time.Millisecond)
		synctest.Wait()

		assert.Len(t, window.payloads(), 1)
		assert.Zero(t, clock.armed.Load())
		queue.Wait()
	})
}

// Lines are written when they are given, so nothing of their frame is read afterwards.
func TestALineIsNotReadAfterItWasGiven(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window, _ := newQueue(t, nil)
		frame := (&feed{}).line(t, "before")

		require.True(t, queue.Frame(frame))
		copy(frame.Fields[1].Blob, "AFTER!")
		time.Sleep(time.Second)
		drain(queue, window)

		assert.Equal(t, []string{"before"}, window.column("body"))
		queue.Close()
	})
}

// Table entries and reports are never dropped, so they are what a stalled window could make grow: each has a bound, checked before the frame or the report is kept, and past it the
// session ends.
func TestPastTheBoundOnTableEntriesTheSessionEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 1, 2)
		queue.Limits().TableEntries = 6
		f := &feed{}
		require.True(t, queue.Frame(f.logs(t, 1, ln{0, "a"}))) // Sent: it is not held.
		synctest.Wait()
		recounted(t, queue)
		require.True(t, queue.Frame(f.logs(t, 3, ln{1, "b"})))
		recounted(t, queue)
		require.True(t, queue.Frame(f.logs(t, 3, ln{4, "c"})))
		recounted(t, queue)
		require.Equal(t, 6, queue.HeldEntries())

		assert.False(t, queue.Frame(f.logs(t, 1, ln{7, "d"})), "the caller is told to end the session at the provider")
		synctest.Wait()
		recounted(t, queue)

		assert.False(t, queue.Frame(f.line(t, "e")))
		drain(queue, window)
		recounted(t, queue)
		assert.Equal(t, []string{"rows", "rows", "ended"}, window.labels(), "what was taken is delivered before the end")
		assert.Equal(t, "failed", window.last().Event.Cause)
		assert.Equal(t, map[string]int{"1": 1, "4": 1}, window.dropped())
		assert.Zero(t, queue.HeldEntries())
		window.read()
	})
}

func TestPastTheBoundOnTheBytesOfTableEntriesTheSessionEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 100, 8)
		f := &feed{}
		frame := f.logs(t, 1, ln{0, "a"})
		queue.Limits().KeptBytes = frame.Meta.Subjects[0].Size()

		assert.False(t, queue.Frame(frame))
		recounted(t, queue)
		synctest.Wait()

		assert.Equal(t, []string{"ended"}, window.labels())
	})
}

func TestPastTheBoundOnReportsTheSessionEnds(t *testing.T) {
	for name, limit := range map[string]func(*desktop.QueueLimits){
		"their count": func(l *desktop.QueueLimits) { l.Reports = 3 },
		"their bytes": func(l *desktop.QueueLimits) { l.ReportBytes = 200 },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				queue, window := bounded(t, 1, 2)
				limit(queue.Limits())
				require.True(t, queue.Report(ready))
				require.True(t, queue.Report(caughtUp("first")))
				synctest.Wait() // Both places are taken: what follows waits.

				accepted := []string{"ready", "caughtUp"}
				taken := true
				for i := 0; i < 4 && taken; i++ {
					taken = queue.Report(sourceState(strings.Repeat("s", 60)+strconv.Itoa(i), signals.StateStreaming))
					recounted(t, queue)
					if taken {
						accepted = append(accepted, "source")
					}
				}
				assert.False(t, taken)
				drain(queue, window)

				assert.Equal(t, append(accepted, "ended"), window.labels())
				assert.Equal(t, "failed", window.last().Event.Cause)
			})
		})
	}
}

// A frame of no data says why in its status. It is no line that can be dropped, and only the latest waits.
func TestAFrameOfNoDataIsKeptAsAReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 1, 3)
		f := &feed{}
		sendLines(t, queue, f, 1, 1)
		for _, message := range []string{"first", "second"} {
			frame := signals.NoData(signals.KindLogs, signals.StatusFailed, message)
			seq := f.seq + 1
			frame.Meta.Seq = &seq
			window.gate = nil
			require.True(t, queue.Frame(frame))
			synctest.Wait()
		}

		assert.Equal(t, []string{"rows", "rows", "rows"}, window.labels())
		assert.Contains(t, window.raw[2], `"message":"second"`)
	})
}

// The queue knows frames and nothing of the window's transport: its files import the standard library and the SDK.
func TestTheQueueImportsOnlyTheStandardLibraryAndTheSDK(t *testing.T) {
	for _, file := range []string{"queue.go", "queue_logs.go", "queue_events.go", "payload.go"} {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		require.NoError(t, err)
		for _, spec := range parsed.Imports {
			path, unquoteErr := strconv.Unquote(spec.Path.Value)
			require.NoError(t, unquoteErr)
			if strings.Contains(strings.SplitN(path, "/", 2)[0], ".") {
				assert.Contains(t, []string{
					"github.com/omniviewdev/plugin-sdk/pkg/signals", "github.com/omniviewdev/plugin-sdk/pkg/severity",
				}, path, "%s", file)
			}
		}
	}
}

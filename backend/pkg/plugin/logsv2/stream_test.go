package logsv2

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	logging "github.com/omniviewdev/plugin-sdk/log"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// What the window is sent for the output of a session: the lines in payloads that carry the table of the sources they use, the events after the lines that came before them, and a bound on what is held for a window
// that does not take it.

func startedSession(t *testing.T) (*host, string) {
	t.Helper()
	h := newHost(t)
	h.startPlugin()
	return h, h.create()
}

func TestOutputThatArrivesBeforeTheReplyToTheCreationIsNotLost(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := uuid.NewString()
	release := make(chan struct{})
	h.provider.create = func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		// The first lines of a source are read before the reply is sent: the stream and the call are two channels, and the table of a source is sent once.
		h.provider.send(batchOf(opts.SessionID, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "early")))
		h.provider.settle()
		<-release
		return &sdklogs.Session{ID: opts.SessionID}, nil
	}
	created := make(chan error, 1)
	go func() {
		_, err := h.ctrl.CreateSession(t.Context(), testPlugin, testConnection, sdklogs.CreateSessionOptions{SessionID: id})
		created <- err
	}()

	h.clock.awaitTimers(t, 1)
	h.clock.Advance(flushAfter)
	events := h.window.await(t, "the line that came before the reply", func(e []emitted) bool { return len(textsOf(linesOf(t, e, id))) == 1 })

	select {
	case err := <-created:
		t.Fatalf("the creation returned (%v) before the plugin replied", err)
	default:
	}
	payloads := linesOf(t, events, id)
	assert.Equal(t, []string{"early"}, textsOf(payloads))
	require.Len(t, payloads[0].Sources, 1, "the table of the source came with its first line")
	assert.Equal(t, "a", payloads[0].Sources[0].ID)
	close(release)
	require.NoError(t, <-created)
}

func TestAFrameOfASessionTheControllerDoesNotHoldIsDropped(t *testing.T) {
	h, _ := startedSession(t)
	h.startOther("other-plugin")
	theirs := h.createIn("other-plugin", testConnection)

	h.provider.send(batchOf(uuid.NewString(), []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "nobody's")))
	// A plugin has no business sending output for the session of another plugin.
	h.provider.send(batchOf(theirs, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "not this plugin's")))
	h.provider.send(eventOf(theirs, sdklogs.Event{Type: sdklogs.EventSessionReady}))
	h.provider.settle()

	assert.Zero(t, h.clock.pending(), "no line is held for a session that is not the plugin's")
	assert.Empty(t, h.window.all())
}

func TestLinesAreSentInPayloadsOfAtMostAHundredLinesAndNeverHeldBeyondTheFlushInterval(t *testing.T) {
	h, id := startedSession(t)
	lines := make([]sdklogs.LogLine, 150)
	var want []string
	for i := range lines {
		text := fmt.Sprintf("line %03d", i)
		lines[i], want = line(1, text), append(want, text)
	}

	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, lines...))
	h.provider.settle()

	events := h.window.await(t, "the first hundred lines", func(e []emitted) bool { return len(linesOf(t, e, id)) == 1 })
	first := linesOf(t, events, id)[0]
	assert.Len(t, first.Lines, 100, "a payload is full at a hundred lines and goes at once")
	assert.Len(t, first.Sources, 1)

	// The fifty that are left wait for company, and no longer than the flush interval.
	h.clock.awaitTimers(t, 1)
	h.clock.Advance(flushAfter - time.Millisecond)
	assert.Len(t, h.window.all(), 1, "nothing goes before the interval is over")
	h.clock.Advance(time.Millisecond)
	events = h.window.await(t, "the rest", func(e []emitted) bool { return len(linesOf(t, e, id)) == 2 })
	payloads := linesOf(t, events, id)
	assert.Len(t, payloads[1].Lines, 50)
	assert.Empty(t, payloads[1].Sources, "a source is described once")
	assert.Equal(t, want, textsOf(payloads), "the lines keep their order")
	assert.Zero(t, h.clock.pending())
}

func TestATableEntryIsSentAheadOfTheLinesThatUseItInEveryPayload(t *testing.T) {
	h := newHost(t)
	h.ctrl.limits.batchLines = 2
	h.startPlugin()
	id := h.create()

	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", true), entry(2, "b", false)}, line(1, "a1"), line(2, "b1"), line(1, "a2")))
	h.provider.send(batchOf(id, nil, line(2, "b2")))
	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(3, "c", false)}, line(3, "c1"), line(1, "a3"), line(3, "c2")))
	h.provider.settle()
	h.clock.awaitTimers(t, 1)
	h.clock.Advance(flushAfter)

	events := h.window.await(t, "all the lines", func(e []emitted) bool { return len(textsOf(linesOf(t, e, id))) == 7 })
	known := map[uint32]wireEntry{}
	for i, payload := range linesOf(t, events, id) {
		for _, source := range payload.Sources {
			_, again := known[source.N]
			assert.False(t, again, "source %d is described once", source.N)
			known[source.N] = source
		}
		for _, l := range payload.Lines {
			assert.Contains(t, known, l.N, "payload %d: the line %q uses source %d before a payload described it", i, l.Text, l.N)
		}
	}
	assert.Equal(t, wireEntry{N: 1, ID: "a", Label: "a (label)", Labels: map[string]string{"pod": "a", "container": "main"}, Replay: true}, known[1])
	assert.Equal(t, wireEntry{N: 2, ID: "b", Label: "b (label)", Labels: map[string]string{"pod": "b", "container": "main"}}, known[2])
	assert.Len(t, known, 3)
	assert.Equal(t, []string{"a1", "b1", "a2", "b2", "c1", "a3", "c2"}, textsOf(linesOf(t, events, id)), "the lines keep the order the plugin sent them in")
}

func TestALineIsSentAsItsTimeLevelOriginAndReplayFlagAndNothingElse(t *testing.T) {
	h, id := startedSession(t)
	replayed := line(1, "hello")
	replayed.TimestampMicros, replayed.Level, replayed.Origin, replayed.Replay = 1_764_000_000_123_456, sdklogs.LogLevelInfo, sdklogs.LogLineOriginCurrent, true
	live := line(1, "wörld ✓")
	live.TimestampMicros, live.Level, live.Origin = 0, sdklogs.LogLevelWarn, sdklogs.LogLineOriginSystem

	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", true)}, replayed, live))
	h.provider.settle()
	h.clock.awaitTimers(t, 1)
	h.clock.Advance(flushAfter)

	events := h.window.await(t, "the payload", func(e []emitted) bool { return len(linesOf(t, e, id)) == 1 })
	require.Equal(t, linesTopic(id), events[0].topic)
	assert.JSONEq(t, `{
		"sources": [{"n": 1, "origin": 0, "id": "a", "label": "a (label)", "labels": {"container": "main", "pod": "a"}, "replay": true}],
		"lines": [
			{"n": 1, "ts": 1764000000123456, "text": "hello", "level": 3, "origin": 1, "replay": true},
			{"n": 1, "ts": 0, "text": "wörld ✓", "level": 4, "origin": 3}
		]
	}`, events[0].payload, "a time is epoch microseconds, zero for none; a level and an origin are the numbers of the contract; a flag that is false is absent")
}

func TestAnEventNeverOvertakesTheLinesThatCameBeforeIt(t *testing.T) {
	h, id := startedSession(t)

	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", true)}, line(1, "a1"), line(1, "a2"), line(1, "a3")))
	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSourceCaughtUp, Ref: sdklogs.SourceRef{ID: "a"}}))
	h.provider.send(batchOf(id, nil, line(1, "a4"), line(1, "a5")))
	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSessionReady}))
	h.provider.settle()

	// The clock never moved: the lines were not held for their interval past an event that came after them.
	events := h.window.await(t, "the events", func(e []emitted) bool { return len(kindsOf(t, e, id)) == 4 })
	assert.Equal(t, []string{"lines", "caught_up", "lines", "ready"}, kindsOf(t, events, id))
	payloads := linesOf(t, events, id)
	assert.Equal(t, []string{"a1", "a2", "a3", "a4", "a5"}, textsOf(payloads))
	assert.Len(t, payloads[0].Lines, 3)
	assert.Zero(t, h.clock.pending(), "the lines that an event flushed are not flushed again")
}

func TestEveryEventIsSentAsItsDocumentedShape(t *testing.T) {
	h, id := startedSession(t)
	total, selected, waiting, failed := 340, 20, 2, 1
	source := func(name string, mod func(*sdklogs.SourceInfo)) sdklogs.Event {
		info := sdklogs.SourceInfo{
			Ref: sdklogs.SourceRef{Origin: 0, ID: name}, Kind: "container", Label: name, Labels: map[string]string{"pod": "api-1"},
			Default: true, State: sdklogs.StateStreaming, Selected: true, Pinned: true,
		}
		mod(&info)
		return sdklogs.Event{Type: sdklogs.EventSourceState, Source: info}
	}
	row := func(name, rest string) string {
		return `{"type":"source_state","source":{"origin":0,"id":"` + name + `","kind":"container","label":"` + name + `","labels":{"pod":"api-1"},"default":true,` + rest + `"selected":true,"pinned":true}}`
	}

	for i, c := range []struct {
		event sdklogs.Event
		want  string
	}{
		{source("waiting", func(s *sdklogs.SourceInfo) { s.State, s.WaitingReason = sdklogs.StateWaiting, sdklogs.WaitingLimit }),
			row("waiting", `"state":"waiting","waiting_reason":"limit",`)},
		{source("failed", func(s *sdklogs.SourceInfo) {
			s.State, s.FailureCode, s.FailureMessage = sdklogs.StateFailed, "FORBIDDEN", "No access."
		}), row("failed", `"state":"failed","failure_code":"FORBIDDEN","failure_message":"No access.",`)},
		{source("ended", func(s *sdklogs.SourceInfo) { s.State, s.EndedMessage = sdklogs.StateEnded, "No previous instance" }),
			row("ended", `"state":"ended","ended_message":"No previous instance",`)},
		{source("odd", func(s *sdklogs.SourceInfo) {
			s.State, s.WaitingReason = sdklogs.SourceState(42), sdklogs.WaitingReason(9)
		}),
			row("odd", `"state":"unknown","waiting_reason":"unknown",`)},
		{sdklogs.Event{Type: sdklogs.EventSourceCaughtUp, Ref: sdklogs.SourceRef{Origin: 1, ID: "x"}}, `{"type":"caught_up","ref":{"origin":1,"id":"x"}}`},
		{sdklogs.Event{Type: sdklogs.EventSummary, Summary: sdklogs.Summary{
			Total: &total, Selected: &selected, Streaming: 18, Waiting: &waiting, Failed: &failed, FailureClass: "FORBIDDEN",
			Limit: 20, Ceiling: 100, Revision: 4, CatalogStopped: true,
		}}, `{"type":"summary","summary":{"total":340,"selected":20,"streaming":18,"waiting":2,"failed":1,"failure_class":"FORBIDDEN","limit":20,"ceiling":100,"revision":4,"catalog_stopped":true}}`},
		{sdklogs.Event{Type: sdklogs.EventSummary, Summary: sdklogs.Summary{Limit: 20, Ceiling: 100, Revision: 5}},
			`{"type":"summary","summary":{"streaming":0,"limit":20,"ceiling":100,"revision":5}}`},
		{sdklogs.Event{Type: sdklogs.EventSessionReady}, `{"type":"ready"}`},
		{sdklogs.Event{Type: sdklogs.EventSessionEnded, Cause: sdklogs.EndCompleted, Message: "done"}, `{"type":"ended","cause":"completed","message":"done"}`},
	} {
		// The window takes each event as it comes: an event told twice before the window takes the first is told once (see the test of the pile-up).
		h.provider.send(eventOf(id, c.event))
		events := h.window.await(t, fmt.Sprintf("event %d", i), func(e []emitted) bool { return len(eventPayloads(e, id)) == i+1 })
		assert.JSONEq(t, c.want, eventPayloads(events, id)[i], "event %d", i)
	}
}

// eventPayloads is the events of one session as they were sent, in order.
func eventPayloads(events []emitted, session string) []string {
	var payloads []string
	for _, e := range events {
		if e.topic == eventTopic(session) {
			payloads = append(payloads, e.payload)
		}
	}
	return payloads
}

func TestWhenTheWindowDoesNotKeepUpTheOldestLinesAreDroppedAndNeverTheTableOrTheEvents(t *testing.T) {
	h := newHost(t)
	h.ctrl.limits.batchLines = 2
	h.ctrl.limits.pendingCount = 2
	h.startPlugin()
	id := h.create()
	release := h.window.holdBack()
	send := func(entries []sdklogs.SourceEntry, lines ...sdklogs.LogLine) {
		h.provider.send(batchOf(id, entries, lines...))
	}

	// The first payload is taken by the goroutine that sends to the window, which then waits for the window.
	send([]sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "a1"), line(1, "a2"))
	h.window.awaitHeld(t, 1)
	send([]sdklogs.SourceEntry{entry(2, "b", false)}, line(2, "b1"), line(2, "b2")) // the only payload that tells of source 2
	send(nil, line(1, "a3"), line(1, "a4"))
	send([]sdklogs.SourceEntry{entry(3, "c", false)}, line(3, "c1"), line(3, "c2")) // over the bound: the payload of b1 and b2 goes
	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSessionReady}))
	send(nil, line(2, "b3"), line(2, "b4")) // over the bound again: the payload of a3 and a4 goes
	h.provider.settle()
	release()

	events := h.window.await(t, "what was kept", func(e []emitted) bool { return len(kindsOf(t, e, id)) == 4 })
	assert.Equal(t, []string{"lines", "lines", "ready", "lines"}, kindsOf(t, events, id), "an event is never dropped, and keeps its place among the lines that were kept")
	payloads := linesOf(t, events, id)
	require.Len(t, payloads, 3)
	assert.Equal(t, []string{"a1", "a2", "c1", "c2", "b3", "b4"}, textsOf(payloads))
	assert.Empty(t, payloads[0].Dropped)
	assert.Equal(t, map[string]int{"1": 2, "2": 2}, payloads[1].Dropped, "the next payload says how many lines of each source were dropped")
	assert.Empty(t, payloads[2].Dropped, "a drop is told once")

	var described []uint32
	for _, payload := range payloads {
		for _, source := range payload.Sources {
			described = append(described, source.N)
		}
	}
	assert.Equal(t, []uint32{1, 2, 3}, described, "a source that the dropped payload described is described by the next one: the table is not dropped")
	known := map[uint32]bool{}
	for _, payload := range payloads {
		for _, source := range payload.Sources {
			known[source.N] = true
		}
		for _, l := range payload.Lines {
			assert.True(t, known[l.N], "the line %q uses source %d before it was described", l.Text, l.N)
		}
	}
}

func TestWhenTheBytesTheWindowHasNotTakenAreOverTheBoundTheOldestLinesAreDropped(t *testing.T) {
	h := newHost(t)
	h.ctrl.limits.batchLines = 2
	h.ctrl.limits.pendingBytes = 3 * (len("0123456789")*2 + 2*lineOverhead) / 2 // a payload and a half of two lines of ten bytes
	h.startPlugin()
	id := h.create()
	release := h.window.holdBack()
	send := func(entries []sdklogs.SourceEntry, lines ...sdklogs.LogLine) {
		h.provider.send(batchOf(id, entries, lines...))
	}

	send([]sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "0123456789"), line(1, "0123456789"))
	h.window.awaitHeld(t, 1)
	send(nil, line(1, "first_____"), line(1, "second____"))
	send(nil, line(1, "third_____"), line(1, "fourth____"))
	h.provider.settle()
	release()

	events := h.window.await(t, "what was kept", func(e []emitted) bool { return len(linesOf(t, e, id)) == 2 })
	payloads := linesOf(t, events, id)
	assert.Equal(t, []string{"0123456789", "0123456789", "third_____", "fourth____"}, textsOf(payloads))
	assert.Equal(t, map[string]int{"1": 2}, payloads[1].Dropped)
}

func TestEventsThatPileUpForAWindowThatDoesNotKeepUpAreKeptAsTheLatestOfEachSourceAndOneSummary(t *testing.T) {
	h := newHost(t)
	h.ctrl.limits.batchLines = 1
	h.startPlugin()
	id := h.create()
	release := h.window.holdBack()
	state := func(source string, s sdklogs.SourceState) sdklogs.Event {
		return sdklogs.Event{Type: sdklogs.EventSourceState, Source: sdklogs.SourceInfo{Ref: sdklogs.SourceRef{ID: source}, State: s}}
	}
	summary := func(revision uint64) sdklogs.Event {
		return sdklogs.Event{Type: sdklogs.EventSummary, Summary: sdklogs.Summary{Limit: 20, Ceiling: 100, Revision: revision}}
	}

	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "a1")))
	h.window.awaitHeld(t, 1)
	for _, event := range []sdklogs.Event{
		state("a", sdklogs.StateConnecting), summary(1), state("a", sdklogs.StateStreaming), state("b", sdklogs.StateConnecting),
		summary(2), {Type: sdklogs.EventSessionReady},
	} {
		h.provider.send(eventOf(id, event))
	}
	h.provider.settle()
	release()

	events := h.window.await(t, "the events that were kept", func(e []emitted) bool { return len(kindsOf(t, e, id)) == 5 })
	states := eventPayloads(events, id)
	require.Len(t, states, 4)
	assert.Contains(t, states[0], `"id":"a"`)
	assert.Contains(t, states[0], `"state":"streaming"`, "the state of a source that was told twice is the later one")
	assert.Contains(t, states[1], `"id":"b"`)
	assert.Contains(t, states[2], `"revision":2`, "the summary that was told twice is the later one")
	assert.JSONEq(t, `{"type":"ready"}`, states[3])
}

func TestALineOfASourceNoBatchDescribedIsDroppedAndTheTableOfTheOthersIsKept(t *testing.T) {
	h, id := startedSession(t)

	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "ok"), line(9, "mystery"), line(0, "zero"), line(9, "again")))
	h.provider.settle()
	h.clock.awaitTimers(t, 1)
	h.clock.Advance(flushAfter)

	events := h.window.await(t, "the payload", func(e []emitted) bool { return len(linesOf(t, e, id)) == 1 })
	assert.Equal(t, []string{"ok"}, textsOf(linesOf(t, events, id)), "a line the window could not name is not sent")
	warnings := 0
	for _, record := range h.logged.Records() {
		if record.Level == logging.LevelWarn && strings.Contains(record.Message, "undescribed") {
			warnings++
			for _, field := range record.Fields {
				assert.NotContains(t, fmt.Sprint(field.Value), "mystery", "the log says which source, never what the line said")
			}
		}
	}
	assert.Equal(t, 1, warnings, "the plugin's mistake is told once for a session, not once for each line")
}

func TestASessionThatIsClosedDropsWhatItHeldAndTakesNoMoreOutput(t *testing.T) {
	h, id := startedSession(t)
	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "held")))
	h.provider.settle()
	h.clock.awaitTimers(t, 1)

	require.NoError(t, h.ctrl.CloseSession(t.Context(), testPlugin, testConnection, id))

	assert.Zero(t, h.clock.pending(), "the interval of the lines it held is stopped")
	h.provider.send(batchOf(id, nil, line(1, "late")))
	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSessionEnded, Cause: sdklogs.EndClosed}))
	h.provider.settle()
	h.clock.Advance(time.Hour)
	assert.Empty(t, h.window.all(), "nobody listens to a session that was closed")
}

func TestASessionThatEndedTakesNoMoreOutputAndStaysUntilItIsClosed(t *testing.T) {
	h, id := startedSession(t)

	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "last")))
	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSessionEnded, Cause: sdklogs.EndCompleted, Message: "done"}))
	h.provider.send(batchOf(id, nil, line(1, "after the end")))
	h.provider.settle()

	events := h.window.await(t, "the end", func(e []emitted) bool { return len(kindsOf(t, e, id)) == 2 })
	assert.Equal(t, []string{"lines", "ended"}, kindsOf(t, events, id), "the lines it had come before the end")
	assert.Equal(t, []string{"last"}, textsOf(linesOf(t, events, id)))
	assert.True(t, h.indexed(id), "the plugin keeps a session that ended, and so does the host: its sources can still be listed")
	require.NoError(t, h.ctrl.CloseSession(t.Context(), testPlugin, testConnection, id))
}

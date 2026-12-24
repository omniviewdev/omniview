package logsv2

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// The window takes what the host sends in at its own pace, and the framework that carries the events gives the host no sign of it: an emit returns once the event is queued, and the queue is the application's, and has
// no bound. So the window says how far it has got (AckLines, with the seq that every payload of lines carries), and the host bounds what it has sent and the window has not acknowledged, together with what it holds
// back, at 256 payloads and 8 MiB. At the bound it sends no more lines: it keeps the newest it holds, drops the oldest and counts what it dropped. An event, which is small and tells the window what is going on, is
// not held back for it. These tests make the bound small, and the window never blocks an emit: it only acknowledges, or does not.

// sendLine gives the session a payload of its own: a line, which the sink seals at once (batchLines is 1). The first one describes the source.
func sendLine(h *host, id string, i int) {
	h.t.Helper()
	var entries []sdklogs.SourceEntry
	if i == 1 {
		entries = []sdklogs.SourceEntry{entry(1, "a", false)}
	}
	h.provider.send(batchOf(id, entries, line(1, fmt.Sprintf("l%02d", i))))
}

// numbered is the lines "l04" to "l10" of source 1, for numbered(4, 10): the host seals a payload at each of them.
func numbered(first, last int) []sdklogs.LogLine {
	lines := make([]sdklogs.LogLine, 0, last-first+1)
	for i := first; i <= last; i++ {
		lines = append(lines, line(1, fmt.Sprintf("l%02d", i)))
	}
	return lines
}

// ack is the window acknowledging the payloads of a session up to seq.
func (h *host) ack(session string, seq uint64) {
	h.t.Helper()
	h.ctrl.AckLines(h.ctx(), testPlugin, testConnection, session, seq)
}

// pending is what the sink of a session holds for the window: the payloads with lines that it sent and the window has not acknowledged, and those with lines that it has not sent.
func (h *host) pending(session string) (int, int) {
	h.t.Helper()
	sink := h.sinkOf(session)
	sink.mu.Lock()
	defer sink.mu.Unlock()
	var unacknowledged, unsent int
	for _, q := range sink.queue {
		if q.carriesLines() {
			unsent++
		}
	}
	for _, sent := range sink.inflight {
		if sent.size > 0 {
			unacknowledged++
		}
	}
	return unacknowledged, unsent
}

// awaitPending returns once the sink holds that much for the window. The host settles on it without a test's help, and the bound is the failure of a test and never an outcome.
func (h *host) awaitPending(session string, unacknowledged, unsent int) {
	h.t.Helper()
	deadline := time.Now().Add(awaitLimit)
	for {
		u, s := h.pending(session)
		if u == unacknowledged && s == unsent {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("the sink holds %d payloads that were not acknowledged and %d that were not sent, not %d and %d", u, s, unacknowledged, unsent)
		}
		time.Sleep(time.Millisecond)
	}
}

// awaitPayloads returns the payloads of lines of the session once n of them reached the window.
func (h *host) awaitPayloads(session string, n int) []wireLines {
	h.t.Helper()
	events := h.window.await(h.t, fmt.Sprintf("%d payloads of lines", n), func(e []emitted) bool { return len(linesOf(h.t, e, session)) >= n })
	return linesOf(h.t, events, session)
}

// bounded is a host whose sessions hold at most n payloads for a window that does not acknowledge them, one line to a payload.
func bounded(t *testing.T, n int) (*host, string) {
	t.Helper()
	h := newHost(t)
	h.ctrl.limits.batchLines = 1
	h.ctrl.limits.pendingCount = n
	h.startPlugin()
	return h, h.create()
}

func TestEveryPayloadOfLinesCarriesItsSequenceNumberCountedFromOne(t *testing.T) {
	h, id := bounded(t, 100)

	sendLine(h, id, 1)
	sendLine(h, id, 2)
	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSessionReady}))
	sendLine(h, id, 3)
	h.provider.settle()

	events := h.window.await(t, "the payloads", func(e []emitted) bool { return len(kindsOf(t, e, id)) == 4 })
	var seqs []uint64
	for _, payload := range linesOf(t, events, id) {
		seqs = append(seqs, payload.Seq)
	}
	assert.Equal(t, []uint64{1, 2, 3}, seqs, "a payload of lines is numbered when it is sent, one after the other, and an event takes no number")
}

func TestWhenWhatTheWindowHasNotAcknowledgedIsAtTheBoundTheHostSendsNoMoreLinesAndKeepsTheNewestItHolds(t *testing.T) {
	h, id := bounded(t, 3)
	for i := 1; i <= 3; i++ {
		sendLine(h, id, i)
		h.awaitPayloads(id, i)
	}

	// The window acknowledges nothing, and the plugin goes on: of the seven payloads that are over the bound the host keeps the newest, and drops the six before it.
	h.provider.send(batchOf(id, nil, numbered(4, 10)...))
	h.provider.settle()
	h.awaitPending(id, 3, 1)
	assert.Len(t, linesOf(t, h.window.all(), id), 3, "the host sent what the bound lets it send, and no more")

	h.ack(id, 3)

	payloads := h.awaitPayloads(id, 5)
	assert.Equal(t, []string{"l01", "l02", "l03", "l10"}, textsOf(payloads), "the lines that were dropped are the oldest of those that were held back")
	var seqs []uint64
	for _, payload := range payloads {
		seqs = append(seqs, payload.Seq)
	}
	assert.Equal(t, []uint64{1, 2, 3, 4, 5}, seqs)
	assert.Empty(t, payloads[3].Lines, "the place of the lines that were dropped is kept")
	assert.Equal(t, map[string]int{"1": 6}, payloads[3].Dropped, "and says how many lines of each source it held")
	assert.Empty(t, payloads[4].Dropped, "a drop is told once")
	h.awaitPending(id, 1, 0)
}

func TestAnAcknowledgementThatIsOlderThanOneAlreadyMadeChangesNothing(t *testing.T) {
	h, id := bounded(t, 3)
	for i := 1; i <= 3; i++ {
		sendLine(h, id, i)
		h.awaitPayloads(id, i)
	}
	h.ack(id, 3)
	h.awaitPending(id, 0, 0)

	// A window that acknowledges the highest it has seen, as the contract says, does not send an older one: a runtime that does is not told off for it, and what the host holds for it does not grow back.
	h.ack(id, 1)
	for i := 4; i <= 6; i++ {
		sendLine(h, id, i)
	}

	h.awaitPayloads(id, 6)
	h.awaitPending(id, 3, 0)
}

func TestAnAcknowledgementOfPayloadsThatWereNotSentOnlyAcknowledgesThoseThatWere(t *testing.T) {
	h, id := bounded(t, 2)
	for i := 1; i <= 2; i++ {
		sendLine(h, id, i)
		h.awaitPayloads(id, i)
	}

	h.ack(id, 1<<40)
	h.awaitPending(id, 0, 0)
	sendLine(h, id, 3)
	sendLine(h, id, 4)
	h.awaitPayloads(id, 4)
	sendLine(h, id, 5)
	h.provider.settle()

	h.awaitPending(id, 2, 1)
	assert.Len(t, linesOf(t, h.window.all(), id), 4, "the payloads that were not sent yet are not acknowledged in advance")

	// An acknowledgement that came too early does not stand in the way of the real ones.
	h.ack(id, 4)
	h.awaitPayloads(id, 5)
}

func TestAWindowThatAcknowledgesWhatItHasTakenInIsNeverHeldBackOrDroppedFrom(t *testing.T) {
	h, id := bounded(t, 2)

	for i := 1; i <= 8; i++ {
		sendLine(h, id, i)
		h.awaitPayloads(id, i)
		h.ack(id, uint64(i))
	}

	payloads := linesOf(t, h.window.all(), id)
	assert.Equal(t, []string{"l01", "l02", "l03", "l04", "l05", "l06", "l07", "l08"}, textsOf(payloads))
	for _, payload := range payloads {
		assert.Empty(t, payload.Dropped)
	}
	h.awaitPending(id, 0, 0)
}

func TestAWindowThatNeverAcknowledgesIsSentNoMoreThanTheBoundOfPayloadsWhateverItDoesWithThem(t *testing.T) {
	// An emitter that returns at once, as the application's does, and no acknowledgement: the payloads that reach the application's queue stop at the bound, the default one.
	h := newHost(t)
	h.ctrl.limits.batchLines = 1
	h.startPlugin()
	id := h.create()

	for i := 1; i <= pendingBatches+50; i++ {
		sendLine(h, id, i)
		if i <= pendingBatches {
			h.window.await(t, "the payload", func(e []emitted) bool { return len(e) >= i })
		}
	}
	h.provider.settle()

	h.awaitPending(id, pendingBatches, 1)
	assert.Len(t, h.window.all(), pendingBatches)
}

func TestTheBytesThatTheWindowHasNotAcknowledgedAreBoundedToo(t *testing.T) {
	h := newHost(t)
	h.ctrl.limits.batchLines = 2
	h.ctrl.limits.pendingBytes = 3 * (len("0123456789")*2 + 2*lineOverhead) / 2 // a payload and a half of two lines of ten bytes
	h.startPlugin()
	id := h.create()
	send := func(entries []sdklogs.SourceEntry, lines ...sdklogs.LogLine) {
		h.provider.send(batchOf(id, entries, lines...))
	}

	send([]sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "0123456789"), line(1, "0123456789"))
	h.awaitPayloads(id, 1)
	send(nil, line(1, "first_____"), line(1, "second____"))
	send(nil, line(1, "third_____"), line(1, "fourth____"))
	h.provider.settle()
	h.awaitPending(id, 1, 1)
	assert.Equal(t, []string{"0123456789", "0123456789"}, textsOf(linesOf(t, h.window.all(), id)), "a second payload with lines would take the unacknowledged bytes over the bound")

	h.ack(id, 1)

	payloads := h.awaitPayloads(id, 3)
	assert.Equal(t, []string{"0123456789", "0123456789", "third_____", "fourth____"}, textsOf(payloads))
	assert.Equal(t, map[string]int{"1": 2}, payloads[1].Dropped)
}

func TestAnEventIsNotHeldBackByTheBoundAndTheTableAndTheCountsThatBelongBeforeItComeFirst(t *testing.T) {
	h, id := bounded(t, 2)
	for i := 1; i <= 2; i++ {
		sendLine(h, id, i)
		h.awaitPayloads(id, i)
	}

	// The window is at the bound. Source x is described by a payload that the host drops, and then the plugin says that the replay of x is over: the window must hear it, and must know x by then.
	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(2, "x", true)}, line(2, "x1"), line(2, "x2")))
	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSourceCaughtUp, Ref: sdklogs.SourceRef{ID: "x"}}))
	h.provider.settle()

	events := h.window.await(t, "the end of the replay", func(e []emitted) bool { return slices.Contains(kindsOf(t, e, id), "caught_up") })
	kinds := kindsOf(t, events, id)
	assert.Equal(t, "caught_up", kinds[len(kinds)-1], "the event was sent although the window had acknowledged nothing")
	described, dropped := false, 0
	for _, payload := range linesOf(t, events, id) {
		for _, source := range payload.Sources {
			if source.N == 2 {
				described = true
				assert.True(t, source.Replay)
			}
		}
		dropped += payload.Dropped["2"]
	}
	assert.True(t, described, "the entry of x was sent before the event about x: the payload that told of x kept its place when its lines were dropped")
	assert.Equal(t, 2, dropped, "and the lines of x that were dropped are counted")
	assert.Equal(t, []string{"l01", "l02"}, textsOf(linesOf(t, events, id)))

	// What follows the event is held back as before, until the window acknowledges.
	sendLine(h, id, 3)
	h.provider.settle()
	h.awaitPending(id, 2, 1)
	h.ack(id, 2)
	h.window.await(t, "the line that was held back", func(e []emitted) bool { return len(textsOf(linesOf(t, e, id))) == 3 })
}

func TestTheCountOfTheLinesDroppedBeforeAnEventIsToldBeforeItEvenWhenNoTableEntryTravelsWithIt(t *testing.T) {
	h, id := bounded(t, 1)
	sendLine(h, id, 1)
	h.awaitPayloads(id, 1)
	sendLine(h, id, 2)
	h.provider.settle()
	h.awaitPending(id, 1, 1)

	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSessionReady}))
	h.provider.settle()

	events := h.window.await(t, "the event", func(e []emitted) bool { return len(kindsOf(t, e, id)) == 3 })
	assert.Equal(t, []string{"lines", "lines", "ready"}, kindsOf(t, events, id))
	payloads := linesOf(t, events, id)
	assert.Empty(t, payloads[1].Lines)
	assert.Equal(t, map[string]int{"1": 1}, payloads[1].Dropped)
	assert.Equal(t, uint64(2), payloads[1].Seq)
	h.awaitPending(id, 1, 0)
}

func TestTheTableOfSourcesIsNeverDroppedWhateverTheWindowAcknowledges(t *testing.T) {
	h, id := bounded(t, 2)
	for i := 1; i <= 2; i++ {
		sendLine(h, id, i)
		h.awaitPayloads(id, i)
	}
	// Four sources are described by payloads that the host drops as the plugin sends more, and the one that is kept uses source 2, which the first of them described.
	for n := uint32(2); n <= 4; n++ {
		h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(n, fmt.Sprintf("s%d", n), false)}, line(n, fmt.Sprintf("s%d-lost", n))))
	}
	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(5, "s5", false)}, line(5, "s5-lost"), line(2, "s2-kept")))
	h.provider.settle()

	h.ack(id, 2)

	events := h.window.await(t, "the line that was kept", func(e []emitted) bool { return len(textsOf(linesOf(t, e, id))) == 3 })
	known := map[uint32]bool{}
	for _, payload := range linesOf(t, events, id) {
		for _, source := range payload.Sources {
			assert.False(t, known[source.N], "source %d is described once", source.N)
			known[source.N] = true
		}
		for _, l := range payload.Lines {
			assert.True(t, known[l.N], "the line %q uses source %d before it was described", l.Text, l.N)
		}
	}
	assert.Equal(t, map[uint32]bool{1: true, 2: true, 3: true, 4: true, 5: true}, known)
}

func TestOnlyTheWindowThatMadeASessionCanAcknowledgeItsLines(t *testing.T) {
	h, id := bounded(t, 2)
	elsewhere := newFrontWindow(2)
	for i := 1; i <= 2; i++ {
		sendLine(h, id, i)
		h.awaitPayloads(id, i)
	}

	h.ctrl.AckLines(elsewhere.calling(t.Context()), testPlugin, testConnection, id, 2)
	h.ctrl.AckLines(t.Context(), testPlugin, testConnection, id, 2)
	h.ctrl.AckLines(h.ctx(), testPlugin, "another-connection", id, 2)
	h.ctrl.AckLines(h.ctx(), "another-plugin", testConnection, id, 2)
	h.ctrl.AckLines(h.ctx(), testPlugin, testConnection, uuid.NewString(), 2)
	unacknowledged, _ := h.pending(id)
	assert.Equal(t, 2, unacknowledged, "an acknowledgement of a session is the window's own: it counts for no other caller, and a session nobody holds is no error")

	wrapperOf(h).AckLines(h.ctx(), testPlugin, testConnection, id, 2)
	h.awaitPending(id, 0, 0)
}

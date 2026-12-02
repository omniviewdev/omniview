package logsv2

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"sync"

	"github.com/omniviewdev/omniview/internal/telemetry"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// queued is output that is sealed and waits for the goroutine that sends to the window: a payload of lines, or an event.
type queued struct {
	lines *linesPayload
	// size is what a payload of lines costs against the bound on bytes. A payload with no lines costs nothing.
	size  int
	event *eventPayload
	// key makes a later event of the same key replace this one while it waits: the state of a source (of its origin and ID), the summary. Empty: never replaced.
	key string
}

// carriesLines says whether the item is a payload with lines in it.
func (q *queued) carriesLines() bool { return q.lines != nil && len(q.lines.Lines) > 0 }

// taken is a payload of lines that was sent to the window, which has not acknowledged it.
type taken struct {
	seq  uint64
	size int
}

// windowSink is the sink of a session a window shows. It batches the lines for the window, keeps the table of sources of the session, orders events after the lines that came before them, and holds a bounded amount
// of output for a window that does not take it in.
//
// The plugin's stream is read by one goroutine for every session of the plugin, so the sink never waits for the window: what it seals goes into a queue, and a goroutine of its own sends from the queue to the window.
// Sending tells the sink nothing of whether the window took the payload in (the application's queue of events returns at once, and has no bound), so the window says it: every payload of lines is sent with a number,
// and the window acknowledges the highest it has taken in. What was sent and not acknowledged, with what the queue holds, is bounded in payloads and in bytes. At the bound the sink sends no more lines. It keeps the
// newest payload it holds and drops the lines of the older ones, counted per source (n). A payload whose lines were dropped keeps its place in the queue with its table entries, and carries the count: the table of
// sources is never dropped, so a line that is sent always finds its source described before it, and an event about a source never overtakes the entry of that source. Payloads that lost their lines and follow one
// another are one, so that what a window that takes nothing costs does not grow with what it is sent. An event is never held back for the bound: the lines that stand before it and cannot be sent are dropped, and it
// goes. Events that wait for the goroutine that sends are kept as the latest of each source and one summary.
type windowSink struct {
	ctrl     *controller
	pluginID string
	id       string
	// wake tells the goroutine that sends that the queue has something, that the window has room, or that the sink stopped.
	wake chan struct{}

	mu sync.Mutex
	// table is every row the plugin described, by n, for the life of the session: it is outside what is dropped.
	table map[uint32]entryJSON
	// unsent are the rows described since the last payload was sealed.
	unsent []entryJSON
	// lines is the payload being built; textSize is the text it holds, and flush the timer that seals it.
	lines    []lineJSON
	textSize int
	flush    timer
	flushGen uint64
	// queue is what is sealed and not sent, in the order it is sent in. queuedLines counts its payloads that carry lines, and queuedSize is what they cost against the bound on bytes.
	queue       []queued
	queuedLines int
	queuedSize  int
	// inflight are the payloads of lines that were sent and the window has not acknowledged, oldest first, and inflightSize is what they cost. A payload that carries no lines costs no bytes, and takes a place all the
	// same: the window has to take it in.
	inflight     []taken
	inflightSize int
	// sent is the number of the last payload of lines that was sent, and acked the highest number the window acknowledged.
	sent  uint64
	acked uint64
	// stopped means nothing more is taken: the sink was discarded, or its session ended.
	stopped bool
	// warned says that the plugin's use of a source it did not describe was told in the log.
	warned bool
}

var _ sink = (*windowSink)(nil)

func newWindowSink(c *controller, pluginID, sessionID string) *windowSink {
	w := &windowSink{
		ctrl: c, pluginID: pluginID, id: sessionID, wake: make(chan struct{}, 1),
		mu: sync.Mutex{}, table: make(map[uint32]entryJSON), unsent: nil, lines: nil, textSize: 0, flush: nil, flushGen: 0,
		queue: nil, queuedLines: 0, queuedSize: 0, inflight: nil, inflightSize: 0, sent: 0, acked: 0, stopped: false, warned: false,
	}
	go w.run()
	return w
}

// batch takes a batch of the plugin: its new table rows first, then its lines.
func (w *windowSink) batch(b *sdklogs.LogLineBatch) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	for i := range b.Sources {
		w.describeLocked(&b.Sources[i])
	}
	for i := range b.Lines {
		w.addLineLocked(&b.Lines[i])
	}
}

// describeLocked records a row of the table. An n is described once; a row that repeats one is the plugin's mistake, and the first stands.
func (w *windowSink) describeLocked(e *sdklogs.SourceEntry) {
	if _, described := w.table[e.N]; described || e.N == 0 {
		return
	}
	row := entryJSONOf(e)
	w.table[e.N] = row
	w.unsent = append(w.unsent, row)
}

func (w *windowSink) addLineLocked(l *sdklogs.LogLine) {
	if _, described := w.table[l.N]; !described {
		// The window could not name the source of this line, and the plugin was to describe it before: the line is dropped.
		if !w.warned {
			w.warned = true
			w.ctrl.logger.Warnw(context.Background(), "dropped log lines of an undescribed source",
				"pluginID", w.pluginID, "sessionID", w.id, "n", l.N)
		}
		return
	}
	w.lines = append(w.lines, lineJSONOf(l))
	w.textSize += len(l.Content)
	switch {
	case len(w.lines) >= w.ctrl.limits.batchLines || w.textSize >= w.ctrl.limits.batchBytes:
		w.sealLocked()
	case w.flush == nil:
		w.armLocked()
	}
}

// armLocked starts the interval a payload waits for company.
func (w *windowSink) armLocked() {
	w.flushGen++
	gen := w.flushGen
	w.flush = w.ctrl.clock.AfterFunc(w.ctrl.limits.flushAfter, func() { w.flushDue(gen) })
}

func (w *windowSink) flushDue(gen uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// A timer that fired while its payload was sealed by something else is not the interval of the payload being built.
	if w.stopped || w.flush == nil || w.flushGen != gen {
		return
	}
	w.sealLocked()
}

// sealLocked ends the payload being built: it joins the queue, behind everything sealed before it.
func (w *windowSink) sealLocked() {
	if w.flush != nil {
		w.flush.Stop()
		w.flush = nil
	}
	if len(w.lines) == 0 && len(w.unsent) == 0 {
		return
	}
	payload := &linesPayload{Seq: 0, Sources: w.unsent, Lines: w.lines, Dropped: nil}
	if payload.Sources == nil {
		payload.Sources = []entryJSON{}
	}
	size := 0
	if len(w.lines) > 0 {
		size = w.textSize + len(w.lines)*lineOverhead
	}
	if payload.Lines == nil {
		payload.Lines = []lineJSON{}
	}
	w.unsent, w.lines, w.textSize = nil, nil, 0
	w.queue = append(w.queue, queued{lines: payload, size: size, event: nil, key: ""})
	if size > 0 {
		w.queuedLines++
		w.queuedSize += size
	}
	w.evictLocked()
	w.signalLocked()
}

// evictLocked drops the lines of the oldest payloads the queue holds while what the window has not taken in is over the bound, and always keeps the newest.
func (w *windowSink) evictLocked() {
	dropped := false
	for w.queuedLines > 1 && w.overBoundLocked() {
		i := slices.IndexFunc(w.queue, func(q queued) bool { return q.carriesLines() })
		w.dropLinesLocked(i)
		dropped = true
	}
	if dropped {
		telemetry.RecordPluginStreamEvent(context.Background(), w.pluginID, "logs", "dropped")
	}
}

// overBoundLocked says whether what the window has not acknowledged, with what the queue holds, is over the bound.
func (w *windowSink) overBoundLocked() bool {
	return len(w.inflight)+w.queuedLines > w.ctrl.limits.pendingCount || w.inflightSize+w.queuedSize > w.ctrl.limits.pendingBytes
}

// dropLinesLocked drops the lines of the payload at i of the queue. The payload keeps its place with its table entries, and carries the count of what was dropped, by n. One that follows a payload with no lines is
// joined to it.
func (w *windowSink) dropLinesLocked(i int) {
	q := &w.queue[i]
	payload := q.lines
	if payload.Dropped == nil {
		payload.Dropped = make(map[uint32]int)
	}
	for j := range payload.Lines {
		payload.Dropped[payload.Lines[j].N]++
	}
	payload.Lines = []lineJSON{}
	w.queuedLines--
	w.queuedSize -= q.size
	q.size = 0
	if i == 0 || w.queue[i-1].lines == nil || len(w.queue[i-1].lines.Lines) > 0 {
		return
	}
	before := w.queue[i-1].lines
	before.Sources = append(before.Sources, payload.Sources...)
	if before.Dropped == nil {
		before.Dropped = make(map[uint32]int, len(payload.Dropped))
	}
	for n, count := range payload.Dropped {
		before.Dropped[n] += count
	}
	w.queue = slices.Delete(w.queue, i, i+1)
}

// event takes an event of the session. The lines that came before it are sealed first, so that it never overtakes them.
func (w *windowSink) event(ev *sdklogs.Event) {
	payload, ok := eventPayloadOf(ev)
	if !ok {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	w.sealLocked()
	w.enqueueEventLocked(payload)
	// Nothing follows the end of a session.
	if payload.Type == eventEnded {
		w.stopped = true
	}
	w.signalLocked()
}

// enqueueEventLocked queues an event after the lines before it. An event that tells the state of a source, or the summary, replaces the one of the same kind that still waits: only the latest matters, and the
// events that are not replaced are never dropped.
func (w *windowSink) enqueueEventLocked(payload eventPayload) {
	key := ""
	switch {
	case payload.Type == eventSummary:
		key = eventSummary
	case payload.Type == eventSourceState && payload.Source != nil:
		key = eventSourceState + "/" + strconv.FormatUint(uint64(payload.Source.Origin), 10) + "/" + payload.Source.ID
	}
	if key != "" {
		w.queue = slices.DeleteFunc(w.queue, func(q queued) bool { return q.event != nil && q.key == key })
	}
	w.queue = append(w.queue, queued{lines: nil, size: 0, event: &payload, key: key})
}

// end tells the window the session ended, after the lines that were held for it. The end is the last thing the sink sends.
func (w *windowSink) end(cause sdklogs.EndCause, message string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	// A sink that stopped was discarded, or the plugin's own end came first: the window is told once.
	if w.stopped {
		return
	}
	w.sealLocked()
	w.enqueueEventLocked(endedPayload(cause, message))
	w.stopped = true
	w.signalLocked()
}

// discard stops the sink and drops what it holds.
func (w *windowSink) discard() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = true
	if w.flush != nil {
		w.flush.Stop()
		w.flush = nil
	}
	w.queue, w.lines, w.unsent, w.inflight = nil, nil, nil, nil
	w.queuedLines, w.queuedSize, w.inflightSize, w.textSize = 0, 0, 0, 0
	w.signalLocked()
}

// ack is the window telling that it has taken in the payloads of lines up to seq: what it has not acknowledged goes down, and the sink may send. An acknowledgement that is not above the last one changes nothing,
// and one above the last payload that was sent acknowledges what was sent and no more.
func (w *windowSink) ack(seq uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	seq = min(seq, w.sent)
	if seq <= w.acked {
		return
	}
	w.acked = seq
	acknowledged := 0
	for acknowledged < len(w.inflight) && w.inflight[acknowledged].seq <= seq {
		w.inflightSize -= w.inflight[acknowledged].size
		acknowledged++
	}
	w.inflight = slices.Delete(w.inflight, 0, acknowledged)
	w.signalLocked()
}

func (w *windowSink) signalLocked() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// run sends from the queue to the window, in order, until the sink is stopped and the queue is empty.
func (w *windowSink) run() {
	for {
		item, ok := w.next()
		if !ok {
			return
		}
		topic, payload := topicEvent(w.id), any(item.event)
		if item.lines != nil {
			topic, payload = topicLines(w.id), any(item.lines)
			if len(item.lines.Dropped) > 0 {
				w.ctrl.logger.Warnw(context.Background(), "dropped log lines for a window that did not keep up",
					"pluginID", w.pluginID, "sessionID", w.id, "sources", len(item.lines.Dropped))
			}
		}
		data, err := json.Marshal(payload)
		if err != nil {
			w.ctrl.logger.Errorw(context.Background(), "failed to marshal log payload", "sessionID", w.id, "errorClass", "INTERNAL")
			continue
		}
		w.ctrl.emit(topic, string(data))
	}
}

// next is the next thing to send, or false once the sink is stopped and nothing is left.
func (w *windowSink) next() (queued, bool) {
	for {
		w.mu.Lock()
		item, ok := w.takeLocked()
		over := !ok && w.stopped && len(w.queue) == 0
		w.mu.Unlock()
		switch {
		case ok:
			return item, true
		case over:
			return queued{lines: nil, size: 0, event: nil, key: ""}, false
		}
		<-w.wake
	}
}

// takeLocked takes the next thing to send out of the queue, or false when there is nothing that the window has room for. A payload goes only when what the window has not acknowledged leaves room for it: a payload
// with no lines needs a place and no bytes. An event never waits for the window: the lines that stand before it and cannot be sent are dropped, and what stands before it that carries no lines goes first.
func (w *windowSink) takeLocked() (queued, bool) {
	if len(w.queue) == 0 {
		return queued{lines: nil, size: 0, event: nil, key: ""}, false
	}
	if head := &w.queue[0]; head.event == nil && !w.roomLocked(head.size) {
		event := slices.IndexFunc(w.queue, func(q queued) bool { return q.event != nil })
		if event < 0 {
			return queued{lines: nil, size: 0, event: nil, key: ""}, false
		}
		w.dropLinesBeforeLocked(event)
	}
	item := w.queue[0]
	w.queue[0] = queued{lines: nil, size: 0, event: nil, key: ""}
	w.queue = w.queue[1:]
	if item.lines != nil {
		w.sent++
		item.lines.Seq = w.sent
		w.inflight = append(w.inflight, taken{seq: w.sent, size: item.size})
		w.inflightSize += item.size
		if item.size > 0 {
			w.queuedLines--
			w.queuedSize -= item.size
		}
	}
	return item, true
}

// roomLocked says whether the window has room for a payload that costs size: nothing is sent while what it has not acknowledged is at the bound. A window with nothing to acknowledge always has room, since a payload
// may cost more than the bound.
func (w *windowSink) roomLocked(size int) bool {
	if len(w.inflight) == 0 {
		return true
	}
	return len(w.inflight) < w.ctrl.limits.pendingCount && w.inflightSize+size <= w.ctrl.limits.pendingBytes
}

// dropLinesBeforeLocked drops the lines of every payload before the item at event, which is the first event of the queue.
func (w *windowSink) dropLinesBeforeLocked(event int) {
	dropped := false
	for i := 0; i < event; {
		if !w.queue[i].carriesLines() {
			i++
			continue
		}
		before := len(w.queue)
		w.dropLinesLocked(i)
		dropped = true
		// A payload that was joined to the one before it is gone, and the next one has taken its place.
		if len(w.queue) < before {
			event--
			continue
		}
		i++
	}
	if dropped {
		telemetry.RecordPluginStreamEvent(context.Background(), w.pluginID, "logs", "dropped")
	}
}

package logsv2

import (
	"context"
	"encoding/json"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/internal/telemetry"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// queued is output that is sealed and waits for the goroutine that sends to the window: a payload of lines, or an event.
type queued struct {
	lines *linesPayload
	// size is what a payload of lines costs against the bound on bytes.
	size  int
	event *eventPayload
	// key makes a later event of the same key replace this one while it waits: the state of a source, the summary. Empty: never replaced.
	key string
}

// windowSink is the sink of a session a window shows. It batches the lines for the window, keeps the table of sources of the session, orders events after the lines that came before them, and holds a bounded amount
// of output for a window that does not take it.
//
// The plugin's stream is read by one goroutine for every session of the plugin, so the sink never waits for the window: what it seals goes into a queue, and a goroutine of its own sends from the queue to the window.
// The queue is bounded in payloads and in bytes. When a bound is hit the oldest lines are dropped and counted per source (n), and the count is told in the next payload of lines. The table of sources is never
// dropped: the entries a dropped payload carried go ahead of the next payload's own, so a line that is sent always finds its source described before it. Events are never dropped either; those that pile up for
// a window that does not take them are kept as the latest of each source and one summary.
type windowSink struct {
	ctrl     *controller
	pluginID string
	id       string
	// wake tells the goroutine that sends that the queue has something, or that the sink stopped.
	wake chan struct{}

	mu sync.Mutex
	// table is every row the plugin described, by n, for the life of the session: it is outside what is dropped.
	table map[uint32]entryJSON
	// unsent are the rows described since the last payload was sealed.
	unsent []entryJSON
	// lines is the payload being built; textSize is the text it holds, and flush the timer that seals it.
	lines     []lineJSON
	textSize  int
	flush     timer
	flushGen  uint64
	queue     []queued
	pendingN  int
	pendingSz int
	// dropped counts the lines dropped since a payload told of it, by n.
	dropped map[uint32]int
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
		queue: nil, pendingN: 0, pendingSz: 0, dropped: nil, stopped: false, warned: false,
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
	payload := &linesPayload{Sources: w.unsent, Lines: w.lines, Dropped: nil}
	if payload.Sources == nil {
		payload.Sources = []entryJSON{}
	}
	if payload.Lines == nil {
		payload.Lines = []lineJSON{}
	}
	size := w.textSize + len(w.lines)*lineOverhead
	w.unsent, w.lines, w.textSize = nil, nil, 0
	w.queue = append(w.queue, queued{lines: payload, size: size, event: nil, key: ""})
	w.pendingN++
	w.pendingSz += size
	w.evictLocked()
	w.signalLocked()
}

// evictLocked drops the oldest payloads of lines while the bound on what the window has not taken is passed, and always keeps the newest. The rows of the table that a dropped payload carried go into the next
// payload of lines.
func (w *windowSink) evictLocked() {
	lost := 0
	for (w.pendingN > w.ctrl.limits.pendingCount || w.pendingSz > w.ctrl.limits.pendingBytes) && w.pendingN > 1 {
		oldest := w.nextLinesLocked(0)
		next := w.nextLinesLocked(oldest + 1)
		victim := w.queue[oldest]
		w.queue[next].lines.Sources = append(victim.lines.Sources, w.queue[next].lines.Sources...)
		if w.dropped == nil {
			w.dropped = make(map[uint32]int)
		}
		for i := range victim.lines.Lines {
			w.dropped[victim.lines.Lines[i].N]++
		}
		lost += len(victim.lines.Lines)
		w.queue = slices.Delete(w.queue, oldest, oldest+1)
		w.pendingN--
		w.pendingSz -= victim.size
	}
	if lost > 0 {
		telemetry.RecordPluginStreamEvent(context.Background(), w.pluginID, "logs", "dropped")
	}
}

// nextLinesLocked is the place of the first payload of lines at or after from.
func (w *windowSink) nextLinesLocked(from int) int {
	for i := from; i < len(w.queue); i++ {
		if w.queue[i].lines != nil {
			return i
		}
	}
	return len(w.queue)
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
		key = eventSourceState + "/" + payload.Source.ID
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
	w.queue, w.lines, w.unsent, w.dropped = nil, nil, nil, nil
	w.pendingN, w.pendingSz, w.textSize = 0, 0, 0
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
		}
		data, err := json.Marshal(payload)
		if err != nil {
			w.ctrl.logger.Errorw(context.Background(), "failed to marshal log payload", "sessionID", w.id, "errorClass", "INTERNAL")
			continue
		}
		w.ctrl.emit(topic, string(data))
	}
}

// next is the next thing to send, or false once the sink is stopped and nothing is left. The count of the lines that were dropped goes with the next payload of lines.
func (w *windowSink) next() (queued, bool) {
	for {
		w.mu.Lock()
		if len(w.queue) > 0 {
			item := w.queue[0]
			w.queue[0] = queued{lines: nil, size: 0, event: nil, key: ""}
			w.queue = w.queue[1:]
			if item.lines != nil {
				w.pendingN--
				w.pendingSz -= item.size
				if len(w.dropped) > 0 {
					item.lines.Dropped = w.dropped
					w.dropped = nil
					w.ctrl.logger.Warnw(context.Background(), "dropped log lines for a window that did not keep up",
						"pluginID", w.pluginID, "sessionID", w.id, "sources", len(item.lines.Dropped))
				}
			}
			w.mu.Unlock()
			return item, true
		}
		stopped := w.stopped
		w.mu.Unlock()
		if stopped {
			return queued{lines: nil, size: 0, event: nil, key: ""}, false
		}
		<-w.wake
	}
}

package desktop

import (
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The bounds of what a queue holds for a window that does not keep up. They are those of logs v2 where it has one.
const (
	// batchRows and batchBytes are what a payload of lines may reach before it goes without waiting, and flushAfter is the longest that a line waits for company.
	batchRows  = 100
	batchBytes = 1 << 20
	flushAfter = 50 * time.Millisecond
	// maxPayloads and maxPayloadBytes bound what was sent and is not acknowledged. Rows and answers leave the last reportPlaces places and reportBytesKept bytes to reports.
	maxPayloads     = 256
	maxPayloadBytes = 8 << 20
	reportPlaces    = 32
	reportBytesKept = 1 << 20
	// maxWaitingEntries and maxWaitingTableBytes bound the table entries that wait, which are never dropped: room for both tables of a session once, full.
	maxWaitingEntries    = 2 * signals.MaxSessionTableEntries
	maxWaitingTableBytes = signals.MaxSessionTableBytes
	// maxWaitingReports and maxWaitingReportBytes bound the reports that wait, which are never dropped.
	maxWaitingReports     = 4096
	maxWaitingReportBytes = 4 << 20
	// rowOverhead is what a row costs against the bounds on bytes beyond what its frame holds.
	rowOverhead = 64
	// maxMergedBytes bounds the events made one, and maxMergedTableBytes their table entries: together they stay within the bytes of one frame.
	maxMergedBytes      = signals.MaxResponseBytes / 2
	maxMergedTableBytes = signals.MaxResponseBytes / 4
)

// causeFailed is the end of a session that the queue itself ends: a bound that may not be passed was, or a payload could not be written.
const causeFailed = "failed"

// Timer is what [QueueConfig.AfterFunc] returns, as *time.Timer is.
type Timer interface{ Stop() bool }

// QueueConfig is what a queue stands on. Both members are required.
type QueueConfig struct {
	// Emit sends one payload to the window. The queue calls it from one goroutine at a time and under no lock, and the string is the callee's.
	Emit func(payload string)
	// AfterFunc runs f in a goroutine of its own once d has passed, as [time.AfterFunc] does.
	AfterFunc func(d time.Duration, f func()) Timer
}

type queueLimits struct {
	BatchRows, BatchBytes         int
	FlushAfter                    time.Duration
	Payloads, Bytes               int
	ReportPlaces, ReportBytesKept int
	TableEntries, TableBytes      int
	Reports, ReportBytes          int
	MergedRows, MergedBytes       int
}

type itemKind uint8

const (
	itemRows itemKind = iota
	itemAnswer
	// itemStatus is a frame of no data, which says why in its status and is kept as a report is.
	itemStatus
	itemReport
	itemEnd
)

// item is one payload that waits.
type item struct {
	kind itemKind
	// rows is the rows of the frames of an item of rows. An item of rows that has none holds table entries or a count of what was dropped.
	rows int
	// bytes is what the item costs against a bound on bytes.
	bytes int
	// entries and tableBytes are the table entries that its frames describe, which no bound drops.
	entries, tableBytes int
	// An item of rows holds its data in one of three forms: the frames as they came, the events of several frames made one, or the tables of rows that were dropped.
	frames  []signals.Frame
	merged  *mergedEvents
	emptied *emptiedRows
	dropped map[uint32]int
	noData  []NoData
	// key makes a later report of the same key replace this one while it waits. Empty: never replaced.
	key   string
	event signals.SessionEvent
	cause string
}

// data says whether the item holds rows or an answer: what a window that is behind can be spared.
func (it *item) data() bool { return it.kind == itemAnswer || it.kind == itemRows && it.rows > 0 }

// report says whether the item is one that no bound on rows holds back.
func (it *item) report() bool {
	return it.kind == itemStatus || it.kind == itemReport || it.kind == itemEnd
}

// bare says whether the item is one of rows that has none.
func (it *item) bare() bool { return it.kind == itemRows && it.rows == 0 }

// newItem is an item of the kind that holds nothing yet.
func newItem(kind itemKind) *item {
	var none signals.SessionEvent
	return &item{
		kind: kind, rows: 0, bytes: 0, entries: 0, tableBytes: 0, frames: nil, merged: nil, emptied: nil, dropped: nil, noData: nil, key: "",
		event: none, cause: "",
	}
}

// sent is a payload that the window has not acknowledged.
type sent struct {
	seq    uint64
	bytes  int
	answer bool
}

// Queue holds what one session owes its window, numbers it as it is sent and bounds it for a window that does not take it in. A session of a watch gives it answers, and a live
// session frames and reports; both end with [Queue.End]. None of its methods blocks on the window, so it can stand behind a sink of the hub, which may not block.
//
// # Bounds
//
// At most 256 payloads and 8 MiB are sent and not acknowledged, of which rows and answers leave 32 places and 1 MiB to reports. At the bound the oldest lines that wait are
// dropped and counted by source (events by subject), and the newest are kept. Of answers one waits, the newest, and one at most is unacknowledged. Events that wait are one version
// of each id. A report is not held back by the rows in front of it: they are dropped and counted, as is an answer that the window has no room for. Table entries and reports are
// never dropped, so each has a bound of its own on what waits, and past it the session ends as failed. An end waits, as anything does, for a window that has no place left.
//
// # Who owns what
//
// What a caller gives the queue is the queue's from then on: it changes neither a frame nor anything a frame, an answer or a report holds. The hub's sinks promise exactly
// that. The queue keeps frames by reference and never writes into one: what it sends otherwise than it came, it makes anew. The slices of an answer and of a retirement are
// copied, so a caller may use its own again. The payload that Emit is given is the callee's.
//
// A queue with nothing to send holds no goroutine and no timer. It is safe for use by many goroutines.
type Queue struct {
	config  QueueConfig
	senders sync.WaitGroup

	mu     sync.Mutex
	limits queueLimits
	// batch is the payload of lines being built, and flush the timer that seals it.
	batch    *item
	flush    Timer
	flushGen uint64
	items    []*item
	// data and dataBytes count the items that hold rows or an answer, reports and reportBytes the reports, and entries and tableBytes the table entries of all that waits.
	data, dataBytes      int
	reports, reportBytes int
	entries, tableBytes  int
	inflight             []sent
	inflightBytes        int
	seq, acked           uint64
	// answering is true while an answer is unacknowledged.
	answering bool
	// sending is true while the goroutine that sends runs.
	sending, ended, closed bool
}

// NewQueue returns a queue over the ports of config.
func NewQueue(config QueueConfig) (*Queue, error) {
	if config.Emit == nil || config.AfterFunc == nil {
		return nil, errors.New("signals: a queue needs what it sends to and its time")
	}
	return &Queue{
		config: config,
		limits: queueLimits{
			BatchRows: batchRows, BatchBytes: batchBytes, FlushAfter: flushAfter,
			Payloads: maxPayloads, Bytes: maxPayloadBytes,
			ReportPlaces: reportPlaces, ReportBytesKept: reportBytesKept,
			TableEntries: maxWaitingEntries, TableBytes: maxWaitingTableBytes,
			Reports: maxWaitingReports, ReportBytes: maxWaitingReportBytes,
			MergedRows: signals.MaxRows, MergedBytes: maxMergedBytes,
		},
		senders: sync.WaitGroup{}, mu: sync.Mutex{}, batch: nil, flush: nil, flushGen: 0, items: nil, data: 0, dataBytes: 0, reports: 0, reportBytes: 0,
		entries: 0, tableBytes: 0, inflight: nil, inflightBytes: 0, seq: 0, acked: 0, answering: false, sending: false, ended: false, closed: false,
	}, nil
}

// Frame takes a frame of a live session. False says that the queue took nothing: it has ended, was closed or has just ended the session, and the caller closes the session
// at the hub.
func (q *Queue) Frame(frame signals.Frame) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ended || q.closed {
		return false
	}
	meta := &frame.Meta
	next := newItem(itemRows)
	next.frames, next.rows, next.entries = []signals.Frame{frame}, frame.Rows, len(meta.Subjects)+len(meta.Sources)
	for i := range meta.Subjects {
		next.tableBytes += meta.Subjects[i].Size()
	}
	for i := range meta.Sources {
		next.tableBytes += meta.Sources[i].Size()
	}
	if meta.Status == signals.StatusOK && next.rows == 0 && next.entries == 0 && !meta.Truncated.Truncated {
		return true // It holds nothing and says nothing.
	}
	// Before anything of the frame is kept.
	if q.entries+next.entries > q.limits.TableEntries || q.tableBytes+next.tableBytes > q.limits.TableBytes {
		q.failLocked()
		return false
	}
	switch {
	case meta.Status != signals.StatusOK:
		q.sealLocked()
		next.kind, next.rows, next.bytes = itemStatus, 0, frame.Size()
		if next.entries == 0 {
			next.key = "status"
		}
		if !q.reportLocked(next) {
			return false
		}
		q.entries, q.tableBytes = q.entries+next.entries, q.tableBytes+next.tableBytes
	case meta.Kind == signals.KindEvents:
		q.entries, q.tableBytes = q.entries+next.entries, q.tableBytes+next.tableBytes
		q.eventsLocked(next)
	default:
		q.entries, q.tableBytes = q.entries+next.entries, q.tableBytes+next.tableBytes
		q.linesLocked(next)
	}
	q.evictLocked()
	q.kickLocked()
	return true
}

// Report takes a report of a live session, after every row that came before it. The end of a session is not a report: it is [Queue.End]. False is as for [Queue.Frame].
func (q *Queue) Report(event signals.SessionEvent) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ended || q.closed {
		return false
	}
	if event.Kind == signals.SessionEnded {
		return true
	}
	q.sealLocked()
	next := newItem(itemReport)
	next.event = event
	switch event.Kind {
	case signals.SessionSource:
		next.key = "source/" + event.Source.ID
	case signals.SessionCaughtUp:
		next.key = "caughtUp/" + event.SourceID
	case signals.SessionSummary, signals.SessionReady:
		next.key = string(event.Kind)
	case signals.SessionRetired:
		next.event.Retired = signals.Retirement{Subjects: slices.Clone(event.Retired.Subjects), Sources: slices.Clone(event.Retired.Sources)}
		q.joinRetiredLocked(next)
	case signals.SessionEnded:
	}
	next.bytes = reportSize(&next.event)
	if !q.reportLocked(next) {
		return false
	}
	q.kickLocked()
	return true
}

// joinRetiredLocked makes a retirement one with the retirement that waits just before it.
func (q *Queue) joinRetiredLocked(next *item) {
	if len(q.items) == 0 {
		return
	}
	i := len(q.items) - 1
	before := q.items[i]
	if before.kind != itemReport || before.event.Kind != signals.SessionRetired {
		return
	}
	held, more := before.event.Retired, next.event.Retired
	if len(held.Subjects)+len(more.Subjects) > signals.MaxTableEntries || len(held.Sources)+len(more.Sources) > signals.MaxTableEntries {
		return
	}
	next.event.Retired = signals.Retirement{Subjects: append(held.Subjects, more.Subjects...), Sources: append(held.Sources, more.Sources...)}
	q.removeLocked(i)
}

// Answer takes the answer of a poll, which covers the whole of the window that it was asked for: it replaces the one that still waits. False is as for [Queue.Frame].
func (q *Queue) Answer(frames []signals.Frame, noData []NoData) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ended || q.closed {
		return false
	}
	next := newItem(itemAnswer)
	next.frames, next.noData = slices.Clone(frames), slices.Clone(noData)
	for i := range frames {
		next.bytes += frames[i].Size() + rowOverhead*frames[i].Rows
	}
	if i := slices.IndexFunc(q.items, func(it *item) bool { return it.kind == itemAnswer }); i >= 0 {
		q.removeLocked(i)
	}
	q.pushLocked(next)
	q.kickLocked()
	return true
}

// End ends the session for its window with the cause, after everything that was given before it. Nothing is taken afterwards.
func (q *Queue) End(cause string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ended || q.closed {
		return
	}
	q.sealLocked()
	q.pushEndLocked(cause)
	q.ended = true
	q.kickLocked()
}

// Ack is the window saying that it has taken in the payloads up to seq. One that is not above the last changes nothing, and one above what was sent acknowledges what was sent.
func (q *Queue) Ack(seq uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	seq = min(seq, q.seq)
	if seq <= q.acked {
		return
	}
	q.acked = seq
	done := 0
	for done < len(q.inflight) && q.inflight[done].seq <= seq {
		q.inflightBytes -= q.inflight[done].bytes
		if q.inflight[done].answer {
			q.answering = false
		}
		done++
	}
	q.inflight = slices.Delete(q.inflight, 0, done)
	q.kickLocked()
}

// Close drops everything that the queue holds and takes nothing more. It does not wait: a call to Emit that is being made finishes, and one that was on its way may follow.
func (q *Queue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.dropLocked()
	q.inflight, q.inflightBytes = nil, 0
}

// Wait returns when the goroutine that sends has ended, which after [Queue.Close] it does as soon as Emit returns. It must not be called from Emit.
func (q *Queue) Wait() { q.senders.Wait() }

// failLocked ends the session as failed: what waits is dropped, and the window is told.
func (q *Queue) failLocked() {
	if q.closed {
		return
	}
	q.dropLocked()
	q.ended = true
	q.pushEndLocked(causeFailed)
	q.kickLocked()
}

func (q *Queue) pushEndLocked(cause string) {
	end := newItem(itemEnd)
	end.cause = cause
	q.pushLocked(end)
}

// dropLocked lets go of everything that waits.
func (q *Queue) dropLocked() {
	if q.flush != nil {
		q.flush.Stop()
		q.flush = nil
	}
	q.batch, q.items = nil, nil
	q.data, q.dataBytes, q.reports, q.reportBytes, q.entries, q.tableBytes = 0, 0, 0, 0, 0, 0
}

// countLocked adds an item to the counts of what waits, or with -1 takes it out of them.
func (q *Queue) countLocked(it *item, sign int) {
	if it.data() {
		q.data, q.dataBytes = q.data+sign, q.dataBytes+sign*it.bytes
	}
	if it.kind == itemStatus || it.kind == itemReport {
		q.reports, q.reportBytes = q.reports+sign, q.reportBytes+sign*it.bytes
	}
}

func (q *Queue) pushLocked(it *item) {
	q.items = append(q.items, it)
	q.countLocked(it, 1)
	q.joinLocked(len(q.items) - 1)
}

// reportLocked queues a report, in the place of the one of its key that still waits, unless the reports that wait are at their bound: then the session ends.
func (q *Queue) reportLocked(next *item) bool {
	if next.key != "" {
		if i := slices.IndexFunc(q.items, func(it *item) bool { return it.key == next.key }); i >= 0 {
			q.removeLocked(i)
		}
	}
	if q.reports >= q.limits.Reports || q.reportBytes+next.bytes > q.limits.ReportBytes {
		q.failLocked()
		return false
	}
	q.pushLocked(next)
	return true
}

func (q *Queue) removeLocked(i int) {
	q.countLocked(q.items[i], -1)
	q.items = slices.Delete(q.items, i, i+1)
	q.joinLocked(i)
}

// joinLocked makes the item at i one with the one before it when neither has a row, so that what a window that takes nothing costs does not grow with what it is sent.
func (q *Queue) joinLocked(i int) {
	if i <= 0 || i >= len(q.items) || !q.items[i-1].bare() || !q.items[i].bare() {
		return
	}
	before, after := q.items[i-1], q.items[i]
	before.join(after)
	q.items = slices.Delete(q.items, i, i+1)
}

// evictLocked drops the rows of the oldest payloads that wait while what the window has not taken in is over the bound, and always keeps the newest.
func (q *Queue) evictLocked() {
	places, bytes := q.limits.Payloads-q.limits.ReportPlaces, q.limits.Bytes-q.limits.ReportBytesKept
	for q.data > 1 && (len(q.inflight)+q.data > places || q.inflightBytes+q.dataBytes > bytes) {
		i := slices.IndexFunc(q.items, func(it *item) bool { return it.kind == itemRows && it.rows > 0 })
		if i < 0 {
			return
		}
		q.emptyLocked(i)
	}
}

// emptyLocked drops the rows of the item at i, which keeps its place with its table entries and the count of what was dropped.
func (q *Queue) emptyLocked(i int) {
	it := q.items[i]
	q.countLocked(it, -1)
	it.empty()
	q.countLocked(it, 1)
	q.joinLocked(i + 1)
	q.joinLocked(i)
}

// reportAtLocked is where the first report that waits stands, and -1 when none does.
func (q *Queue) reportAtLocked() int { return slices.IndexFunc(q.items, (*item).report) }

// clearTheWayLocked drops what stands in front of a report and that the window has no room for, when it has a place for a report: a report is not held back by rows.
func (q *Queue) clearTheWayLocked() {
	for len(q.inflight) < q.limits.Payloads-1 {
		i := q.blockedLocked(q.reportAtLocked())
		if i < 0 {
			return
		}
		if q.items[i].kind == itemAnswer {
			q.removeLocked(i)
		} else {
			q.emptyLocked(i)
		}
	}
}

// blockedLocked is the first of the items before end that holds data and that the window would have no room for once what stands before it was sent, and -1 when none is.
func (q *Queue) blockedLocked(end int) int {
	places, bytes, answering := len(q.inflight), q.inflightBytes, q.answering
	for i := range max(end, 0) {
		it := q.items[i]
		if it.data() {
			full := places >= q.limits.Payloads-q.limits.ReportPlaces || bytes+it.bytes > q.limits.Bytes-q.limits.ReportBytesKept
			if places > 0 && full || answering && it.kind == itemAnswer {
				return i
			}
		}
		places, bytes, answering = places+1, bytes+it.bytes, answering || it.kind == itemAnswer
	}
	return -1
}

// fitsLocked says whether the window has room for the item at the head. A window that has nothing to acknowledge always has, since one payload may cost more than the bound.
func (q *Queue) fitsLocked(it *item) bool {
	if len(q.inflight) == 0 {
		return true
	}
	places, bytes := q.limits.Payloads-q.limits.ReportPlaces, q.limits.Bytes-q.limits.ReportBytesKept
	switch {
	case it.kind == itemEnd:
		return len(q.inflight) < q.limits.Payloads
	case it.data():
		if it.kind == itemAnswer && q.answering {
			return false
		}
	case it.report() || q.reportAtLocked() > 0:
		// A report, and what must be told before one, may use what is kept for reports.
		places, bytes = q.limits.Payloads-1, q.limits.Bytes
	}
	return len(q.inflight) < places && q.inflightBytes+it.bytes <= bytes
}

// readyLocked says whether there is something to send now.
func (q *Queue) readyLocked() bool {
	q.clearTheWayLocked()
	return len(q.items) > 0 && q.fitsLocked(q.items[0])
}

// kickLocked starts the goroutine that sends when there is something to send and none runs.
func (q *Queue) kickLocked() {
	if q.closed || q.sending || !q.readyLocked() {
		return
	}
	q.sending = true
	q.senders.Add(1)
	go q.send()
}

// next takes the next payload out of the queue and numbers it, or says that there is none that the window has room for, which ends the goroutine that sends.
func (q *Queue) next() (*item, uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || !q.readyLocked() {
		q.sending = false
		return nil, 0
	}
	it := q.items[0]
	q.countLocked(it, -1)
	q.items[0] = nil
	q.items = q.items[1:]
	q.entries, q.tableBytes = q.entries-it.entries, q.tableBytes-it.tableBytes
	q.seq++
	answer := it.kind == itemAnswer
	q.answering = q.answering || answer
	q.inflight = append(q.inflight, sent{seq: q.seq, bytes: it.bytes, answer: answer})
	q.inflightBytes += it.bytes
	return it, q.seq
}

// send writes and emits payloads in order until there is none that may go. A payload is written here, so that what is dropped is never encoded.
func (q *Queue) send() {
	defer q.senders.Done()
	for {
		it, seq := q.next()
		if it == nil {
			return
		}
		payload, err := encodePayload(seq, it)
		if err != nil {
			q.mu.Lock()
			q.failLocked()
			q.mu.Unlock()
			continue
		}
		q.config.Emit(payload)
	}
}

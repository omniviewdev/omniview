package desktop

import (
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The bounds of what a queue holds for a window that does not keep up. They are those of logs v2 where it has one. Every bound on bytes counts the bytes of the JSON that is
// sent, or more than them.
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
	// maxWaitingEntries bounds the table entries that wait, which are never dropped: room for both tables of a session once, full. maxWaitingKeptBytes bounds what
	// their JSON, the counts of what was dropped and the payloads that have no row cost.
	maxWaitingEntries   = 2 * signals.MaxSessionTableEntries
	maxWaitingKeptBytes = 2 * signals.MaxSessionTableBytes
	// maxWaitingReports and maxWaitingReportBytes bound the reports that wait, which are never dropped.
	maxWaitingReports     = 4096
	maxWaitingReportBytes = 4 << 20
	// maxMergedBytes bounds the events made one, and maxMergedTableBytes their table entries: together they stay within the bytes of one frame.
	maxMergedBytes      = signals.MaxResponseBytes / 2
	maxMergedTableBytes = signals.MaxResponseBytes / 4
	// bareBytes is what a payload with no row costs besides its tables and counts, and countBytes what one count of dropped rows costs.
	bareBytes  = 1 << 10
	countBytes = 24
)

// causeFailed is the end of a session that the queue itself ends: a bound that may not be passed would have been, or something could not be written.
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
	TableEntries, KeptBytes       int
	Reports, ReportBytes          int
	MergedRows, MergedBytes       int
	MergedTableBytes              int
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
	// rows is the rows of the frames of an item of rows. An item of rows that has none holds table entries, what was cut or counts of what was dropped.
	rows int
	// size is the bytes of the rows, of the answer or of the report, without the table entries of an item of rows.
	size int
	// entries and tableBytes are the table entries that the item brings, which no bound drops.
	entries, tableBytes int
	// An item of rows holds its data in one of three forms: the frames as they came, the events of several frames made one, or the tables of what has no row.
	frames  []signals.Frame
	merged  *mergedEvents
	emptied *emptiedRows
	dropped map[uint32]int
	// body is a report, a frame of no data or the members of an answer, written when it was given. A retirement has its numbers instead, to be joined with the next.
	body    []byte
	retired signals.Retirement
	// key makes a later report of the same key replace this one while it waits. Empty: never replaced.
	key   string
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

// kept is what the item costs of what is never dropped.
func (it *item) kept() int {
	switch {
	case it.kind == itemStatus:
		return it.tableBytes
	case it.kind != itemRows:
		return 0
	}
	kept := it.tableBytes + countBytes*len(it.dropped)
	if it.rows == 0 {
		kept += bareBytes
	}
	return kept
}

// charge is what the item costs against a bound on the bytes of payloads.
func (it *item) charge() int {
	if it.kind == itemRows {
		return it.size + it.kept()
	}
	return it.size
}

// newItem is an item of the kind that holds nothing yet.
func newItem(kind itemKind) *item {
	var none signals.Retirement
	return &item{
		kind: kind, rows: 0, size: 0, entries: 0, tableBytes: 0, frames: nil, merged: nil, emptied: nil, dropped: nil, body: nil, retired: none, key: "",
		cause: "",
	}
}

// sent is a payload that was taken out of the queue and that the window has not acknowledged.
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
// Every bound on bytes counts the JSON that is sent. At most 256 payloads and 8 MiB are sent and not acknowledged, of which rows and answers leave 32 places and 1 MiB to
// reports; a window with nothing to acknowledge is sent the next payload whatever it costs. A frame of more lines or bytes than a payload of lines holds is sent in several, and
// so are table entries past that; one line, one answer and one events frame are not split.
//
// At the bound the oldest rows that wait are dropped and counted by source (events by subject), and the newest are kept. Of answers one waits, the newest, and one at most is
// unacknowledged. Events that wait are one version of each id. A report is not held back by the rows in front of it: they are dropped and counted, as is an answer that the
// window has no room for. Table entries, counts and reports are never dropped, so each has a bound of its own on what waits. What would pass it is refused, and the session
// ends as failed after what was taken before. An end waits, as anything does, for a window that has no place left.
//
// # Who owns what
//
// A frame given to [Queue.Frame] is the queue's from then on: its caller changes neither it nor anything it holds, which the hub's LiveSink promises. The queue keeps such
// frames by reference and never writes into one: what it sends otherwise than it came, it makes anew. A report and an answer are written out, or copied, before the call
// returns, and nothing of them is read afterwards. The payload that Emit is given is the callee's.
//
// A queue with nothing to send holds no goroutine and no timer. It is safe for use by many goroutines.
type Queue struct {
	config  QueueConfig
	senders sync.WaitGroup

	mu     sync.Mutex
	limits queueLimits
	// batch is the payload of lines being built, and flush the timer that seals it. The counts below leave the batch out.
	batch    *item
	flush    Timer
	flushGen uint64
	items    []*item
	// data and dataBytes count the items that hold rows or an answer, reports and reportBytes the reports, and entries and kept what is never dropped.
	data, dataBytes      int
	reports, reportBytes int
	entries, kept        int
	inflight             []sent
	inflightBytes        int
	// writing is the payload that is being written, which takes a place but no number until it is: its seq is zero when there is none.
	writing    sent
	seq, acked uint64
	// answering is true while an answer is being written or is unacknowledged.
	answering bool
	// sending is true while the goroutine that sends runs.
	sending, ended, closed bool
	// encoding, which a test sets, is called under no lock before a payload is written.
	encoding func()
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
			TableEntries: maxWaitingEntries, KeptBytes: maxWaitingKeptBytes,
			Reports: maxWaitingReports, ReportBytes: maxWaitingReportBytes,
			MergedRows: signals.MaxRows, MergedBytes: maxMergedBytes, MergedTableBytes: maxMergedTableBytes,
		},
		senders: sync.WaitGroup{}, mu: sync.Mutex{}, batch: nil, flush: nil, flushGen: 0, items: nil, data: 0, dataBytes: 0, reports: 0, reportBytes: 0,
		entries: 0, kept: 0, inflight: nil, inflightBytes: 0, writing: sent{seq: 0, bytes: 0, answer: false}, seq: 0, acked: 0, answering: false,
		sending: false, ended: false, closed: false, encoding: nil,
	}, nil
}

// Frame takes a frame of a live session. False says that the queue did not take it: it has ended or was closed, or it has just ended the session because of the frame. The
// caller then closes the session at the hub, and not the queue, which may still owe the window what it had taken and the end.
func (q *Queue) Frame(frame signals.Frame) bool {
	// Before the lock: it reads the frame alone.
	size, tables, err := measure(&frame)
	known := identified(&frame)

	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ended || q.closed {
		return false
	}
	if err != nil || !known {
		q.endLocked(causeFailed)
		return false
	}
	meta := &frame.Meta
	entries := len(meta.Subjects) + len(meta.Sources)
	if meta.Status == signals.StatusOK && frame.Rows == 0 && entries == 0 && !meta.Truncated.Truncated {
		return true // It holds nothing and says nothing.
	}
	if !q.roomLocked(&frame, entries, tables) {
		q.endLocked(causeFailed)
		return false
	}
	// Tables past what one payload holds go ahead of the rows, in payloads of their own.
	var peel signals.Meta
	if tables > q.limits.BatchBytes {
		peel = frame.Meta
		meta.Subjects, meta.Sources = nil, nil
		size, entries, tables = size-tables, 0, 0
	}
	next := newItem(itemRows)
	next.frames, next.rows, next.entries, next.tableBytes, next.size = []signals.Frame{frame}, frame.Rows, entries, tables, size-tables
	if meta.Status != signals.StatusOK {
		return q.statusLocked(next, &peel)
	}
	q.peelLocked(&peel)
	switch {
	case frame.Rows == 0 && entries == 0 && !meta.Truncated.Truncated:
	case meta.Kind == signals.KindEvents:
		q.sealLocked()
		q.eventsLocked(next)
	default:
		q.linesLocked(next)
	}
	q.evictLocked()
	q.kickLocked()
	return true
}

// roomLocked says whether the table entries of a frame stay within what may wait.
func (q *Queue) roomLocked(frame *signals.Frame, entries, tables int) bool {
	kept := q.kept + tables
	if frame.Rows == 0 {
		kept += bareBytes
	}
	if q.batch != nil {
		entries, kept = entries+q.batch.entries, kept+q.batch.kept()
	}
	return q.entries+entries <= q.limits.TableEntries && kept <= q.limits.KeptBytes
}

// statusLocked takes a frame of no data, which is kept as a report is.
func (q *Queue) statusLocked(next *item, peel *signals.Meta) bool {
	body, err := next.frames[0].AppendJSON(nil)
	next.kind, next.rows, next.frames, next.body, next.size = itemStatus, 0, nil, body, len(body)
	if next.entries == 0 {
		next.key = "status"
	}
	if err != nil || !q.reportFitsLocked(next.key, next.size, -1) {
		q.endLocked(causeFailed)
		return false
	}
	q.sealLocked()
	q.peelLocked(peel)
	q.reportLocked(next)
	q.kickLocked()
	return true
}

// Report takes a report of a live session, after every row that came before it. The end of a session is not a report: it is [Queue.End]. False is as for [Queue.Frame].
func (q *Queue) Report(event signals.SessionEvent) bool {
	next, err := reportItem(&event)

	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ended || q.closed {
		return false
	}
	if event.Kind == signals.SessionEnded {
		return true
	}
	if err != nil {
		q.endLocked(causeFailed)
		return false
	}
	q.sealLocked()
	joined := -1
	if event.Kind == signals.SessionRetired {
		joined = q.joinRetiredLocked(next)
	}
	if !q.reportFitsLocked(next.key, next.size, joined) {
		q.endLocked(causeFailed)
		return false
	}
	if joined >= 0 {
		q.removeLocked(joined)
	}
	q.reportLocked(next)
	q.kickLocked()
	return true
}

// reportItem writes a report out, so that nothing of the caller's is kept.
func reportItem(event *signals.SessionEvent) (*item, error) {
	next := newItem(itemReport)
	switch event.Kind {
	case signals.SessionSource:
		next.key = "source/" + event.Source.ID
	case signals.SessionCaughtUp:
		next.key = "caughtUp/" + event.SourceID
	case signals.SessionSummary, signals.SessionReady:
		next.key = string(event.Kind)
	case signals.SessionRetired:
		next.retired = signals.Retirement{Subjects: slices.Clone(event.Retired.Subjects), Sources: slices.Clone(event.Retired.Sources)}
		next.size = retiredSize(&next.retired)
		return next, nil
	case signals.SessionEnded:
	}
	body, err := json.Marshal(reportOf(event))
	next.body, next.size = body, len(body)
	return next, err
}

// joinRetiredLocked makes next one with the retirement that waits last, and returns where that one stands, or -1 when they stay two.
func (q *Queue) joinRetiredLocked(next *item) int {
	i := len(q.items) - 1
	if i < 0 || q.items[i].kind != itemReport || q.items[i].body != nil {
		return -1
	}
	held, more := q.items[i].retired, next.retired
	if len(held.Subjects)+len(more.Subjects) > signals.MaxTableEntries || len(held.Sources)+len(more.Sources) > signals.MaxTableEntries {
		return -1
	}
	next.retired = signals.Retirement{Subjects: append(held.Subjects, more.Subjects...), Sources: append(held.Sources, more.Sources...)}
	next.size = retiredSize(&next.retired)
	return i
}

// reportFitsLocked says whether a report of the key and size may wait, once the one of its key and the one at replaced, unless -1, are gone.
func (q *Queue) reportFitsLocked(key string, size, replaced int) bool {
	count, bytes := q.reports, q.reportBytes
	if key != "" {
		if i := q.keyedLocked(key); i >= 0 {
			replaced = i
		}
	}
	if replaced >= 0 {
		count, bytes = count-1, bytes-q.items[replaced].size
	}
	return count < q.limits.Reports && bytes+size <= q.limits.ReportBytes
}

func (q *Queue) keyedLocked(key string) int {
	return slices.IndexFunc(q.items, func(it *item) bool { return it.key == key })
}

// reportLocked queues a report, in the place of the one of its key that still waits.
func (q *Queue) reportLocked(next *item) {
	if next.key != "" {
		if i := q.keyedLocked(next.key); i >= 0 {
			q.removeLocked(i)
		}
	}
	q.pushLocked(next)
}

// Answer takes the answer of a poll, which covers the whole of the window that it was asked for: it replaces the one that still waits. False is as for [Queue.Frame].
func (q *Queue) Answer(frames []signals.Frame, noData []NoData) bool {
	body, err := answerBody(frames, noData)
	known := !slices.ContainsFunc(frames, func(frame signals.Frame) bool { return !identified(&frame) })

	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ended || q.closed {
		return false
	}
	if err != nil || !known {
		q.endLocked(causeFailed)
		return false
	}
	next := newItem(itemAnswer)
	next.body, next.size = body, len(body)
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
	q.endLocked(cause)
}

func (q *Queue) endLocked(cause string) {
	if q.ended || q.closed {
		return
	}
	q.sealLocked()
	q.pushEndLocked(cause)
	q.ended = true
	q.kickLocked()
}

func (q *Queue) pushEndLocked(cause string) {
	end := newItem(itemEnd)
	end.cause = cause
	q.pushLocked(end)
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

// Wait returns when the goroutine that sends has ended, which it does as soon as Emit returns. Call it only after [Queue.Close]: until then any call may start the goroutine
// again, and after [Queue.End] alone it may return while the end is still held. It must not be called from Emit.
func (q *Queue) Wait() { q.senders.Wait() }

// dropLocked lets go of everything that waits.
func (q *Queue) dropLocked() {
	if q.flush != nil {
		q.flush.Stop()
		q.flush = nil
	}
	q.batch, q.items = nil, nil
	q.data, q.dataBytes, q.reports, q.reportBytes, q.entries, q.kept = 0, 0, 0, 0, 0, 0
}

// countLocked adds an item to the counts of what waits, or with -1 takes it out of them. An item is changed only while it is out of them.
func (q *Queue) countLocked(it *item, sign int) {
	if it.data() {
		q.data, q.dataBytes = q.data+sign, q.dataBytes+sign*it.charge()
	}
	if it.kind == itemStatus || it.kind == itemReport {
		q.reports, q.reportBytes = q.reports+sign, q.reportBytes+sign*it.size
	}
	q.entries, q.kept = q.entries+sign*it.entries, q.kept+sign*it.kept()
}

func (q *Queue) pushLocked(it *item) {
	it.compact()
	q.items = append(q.items, it)
	q.countLocked(it, 1)
	q.joinLocked(len(q.items) - 1)
}

func (q *Queue) removeLocked(i int) {
	q.countLocked(q.items[i], -1)
	q.items = slices.Delete(q.items, i, i+1)
	q.joinLocked(i)
}

// joinLocked makes the item at i one with the one before it when neither has a row and they are one payload's worth, so that what a window that takes nothing is owed does
// not grow with the number of frames that it is sent.
func (q *Queue) joinLocked(i int) {
	if i <= 0 || i >= len(q.items) {
		return
	}
	before, after := q.items[i-1], q.items[i]
	if !before.bare() || !after.bare() || before.charge()+after.charge() > q.limits.BatchBytes {
		return
	}
	q.countLocked(before, -1)
	q.countLocked(after, -1)
	before.join(after)
	q.countLocked(before, 1)
	q.items = slices.Delete(q.items, i, i+1)
}

// placesLocked and outLocked are the payloads and the bytes that were taken out of the queue and are not acknowledged.
func (q *Queue) placesLocked() int {
	if q.writing.seq != 0 {
		return len(q.inflight) + 1
	}
	return len(q.inflight)
}

func (q *Queue) outLocked() int { return q.inflightBytes + q.writing.bytes }

// evictLocked drops the rows of the oldest payloads that wait while what the window has not taken in is over the bound, and always keeps the newest.
func (q *Queue) evictLocked() {
	places, bytes := q.limits.Payloads-q.limits.ReportPlaces, q.limits.Bytes-q.limits.ReportBytesKept
	for q.data > 1 && (q.placesLocked()+q.data > places || q.outLocked()+q.dataBytes > bytes) {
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
	for q.placesLocked() < q.limits.Payloads-1 {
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
	places, bytes, answering := q.placesLocked(), q.outLocked(), q.answering
	for i := range max(end, 0) {
		it := q.items[i]
		if it.data() {
			full := places >= q.limits.Payloads-q.limits.ReportPlaces || bytes+it.charge() > q.limits.Bytes-q.limits.ReportBytesKept
			if places > 0 && full || answering && it.kind == itemAnswer {
				return i
			}
		}
		places, bytes, answering = places+1, bytes+it.charge(), answering || it.kind == itemAnswer
	}
	return -1
}

// fitsLocked says whether the window has room for the item at the head. A window that has nothing to acknowledge always has, since one payload may cost more than the bound.
func (q *Queue) fitsLocked(it *item) bool {
	out := q.placesLocked()
	if out == 0 {
		return true
	}
	places, bytes := q.limits.Payloads-q.limits.ReportPlaces, q.limits.Bytes-q.limits.ReportBytesKept
	switch {
	case it.kind == itemEnd:
		return out < q.limits.Payloads
	case it.data():
		if it.kind == itemAnswer && q.answering {
			return false
		}
	case it.report() || q.reportAtLocked() > 0:
		// A report, and what must be told before one, may use what is kept for reports.
		places, bytes = q.limits.Payloads-1, q.limits.Bytes
	}
	return out < places && q.outLocked()+it.charge() <= bytes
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

// next takes the next payload out of the queue to be written, or says that there is none that the window has room for, which ends the goroutine that sends.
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
	answer := it.kind == itemAnswer
	q.answering = q.answering || answer
	q.writing = sent{seq: q.seq + 1, bytes: it.charge(), answer: answer}
	return it, q.writing.seq
}

// commit gives the payload that was written its number, which it keeps until the window acknowledges it, and says whether it is to be emitted. One that could not be written
// takes what waits with it, since its table entries are lost, and ends the session.
func (q *Queue) commit(err error) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	written := q.writing
	q.writing = sent{seq: 0, bytes: 0, answer: false}
	if q.closed {
		return false
	}
	if err != nil {
		q.answering = q.answering && !written.answer
		q.dropLocked()
		q.ended = true
		q.pushEndLocked(causeFailed)
		return false
	}
	q.seq = written.seq
	q.inflight = append(q.inflight, written)
	q.inflightBytes += written.bytes
	return true
}

// send writes and emits payloads in order until there is none that may go. A frame that waits is written here, so that what is dropped is never written.
func (q *Queue) send() {
	defer q.senders.Done()
	for {
		it, seq := q.next()
		if it == nil {
			return
		}
		if q.encoding != nil {
			q.encoding()
		}
		payload, err := encodePayload(seq, it)
		if q.commit(err) {
			q.config.Emit(payload)
		}
	}
}

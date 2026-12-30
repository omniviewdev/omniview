package desktop

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The bounds of what a queue holds for a window that does not keep up. They are those of logs v2 where it has one. Every bound on bytes counts the JSON that is sent, or more.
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
	// stays of the payloads of rows that wait when their rows are dropped: the frames of their table entries, their counts and their envelopes.
	maxWaitingEntries   = 2 * signals.MaxSessionTableEntries
	maxWaitingKeptBytes = 2 * signals.MaxSessionTableBytes
	// maxWaitingReports and maxWaitingReportBytes bound the reports that wait, which are never dropped.
	maxWaitingReports     = 4096
	maxWaitingReportBytes = 4 << 20
	// maxMergedBytes bounds the events frames that go in one payload, their table entries included.
	maxMergedBytes = signals.MaxResponseBytes / 2
	// envelopeBytes is what a payload costs around its frames, its answer or its report, or more, and countBytes what one count of dropped rows costs: a number of ten
	// digits, one of nineteen and what stands around them.
	envelopeBytes = 80
	countBytes    = 33
	// endBytesKept is what reports leave of maxPayloadBytes to the end, which is more than the payload of any end that the host has a word for.
	endBytesKept = 256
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
	// Fetch holds each payload of more than 8 KiB until it is acknowledged, for [Queue.Held], and emits in its place {"seq":n,"type":"fetch","bytes":k}. A held payload is
	// bounded as one that was emitted is: by what is sent and not acknowledged.
	Fetch bool
}

// fetchOver is the length past which a payload of a queue that holds them is not emitted.
const fetchOver = 8 << 10

// Held is the payload of the number, which the queue holds from when it emitted its notice until it is acknowledged or the queue is closed. Its bytes are not to be changed.
func (q *Queue) Held(seq uint64) ([]byte, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	payload, held := q.held[seq]
	return payload, held
}

type queueLimits struct {
	BatchRows, BatchBytes         int
	FlushAfter                    time.Duration
	Payloads, Bytes               int
	ReportPlaces, ReportBytesKept int
	TableEntries, KeptBytes       int
	Reports, ReportBytes          int
	MergedBytes                   int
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
	// rows is the rows of lines or events of an item of rows. One that has none holds table entries, what was cut or counts of what was dropped.
	rows int
	// size is the bytes of the rows of an item of rows, and of the whole of any other without its envelope.
	size int
	// entries and tableBytes are the table entries that the item brings, which no bound drops, and the bytes of their frames.
	entries, tableBytes int
	// parts are the frames of an item of rows: those of table entries, of lines and of events.
	parts   []part
	cut     *cutNote
	dropped map[uint32]int
	// keys is how many counts dropping the rows may add.
	keys int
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

// kept is what the item may come to cost of what is never dropped. It is all counted from the start, so that dropping rows never adds to it.
func (it *item) kept() int {
	if it.kind != itemRows {
		return 0
	}
	return envelopeBytes + countBytes*(it.keys+len(it.dropped)) + it.said()
}

// said is the bytes of the frames that have no row, and the commas of all frames.
func (it *item) said() int {
	bytes := it.tableBytes + len(it.parts)
	if it.cut != nil {
		bytes += it.cut.size + 1
	}
	return bytes
}

// charge is what the payload of the item costs, or more.
func (it *item) charge() int {
	if it.kind != itemRows {
		return envelopeBytes + it.size
	}
	return envelopeBytes + it.size + it.said() + countBytes*len(it.dropped)
}

// newItem is an item of the kind that holds nothing yet.
func newItem(kind itemKind) *item {
	var none signals.Retirement
	return &item{
		kind: kind, rows: 0, size: 0, entries: 0, tableBytes: 0, parts: nil, cut: nil, dropped: nil, keys: 0, body: nil, retired: none, key: "", cause: "",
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
// reports, and reports leave the end its bytes; a window with nothing to acknowledge is sent the next payload whatever it costs. A frame of more lines or bytes than a payload
// of lines holds is sent in several, and so are table entries past that; one line, one table entry, one answer, one frame of no data and one events frame are not split.
//
// At the bound the oldest rows that wait are dropped and counted by source (events by subject), and the newest are kept. Of answers one waits, the newest, and one at most is
// unacknowledged. Events that wait are one version of each id (two times of a frame further apart than a window holds keep all of its rows, and the newer one follows). A
// report is not held back by the rows in front of it: they are dropped and counted, as is an answer that the window has no room for. Table entries, counts and reports are
// never dropped, so each has a bound of its own on what waits. What would pass it is refused, and the session ends as failed after what was taken before. An end waits, as
// anything does, for a window that has no place left.
//
// # Who owns what
//
// A frame given to [Queue.Frame] is the queue's from then on: its caller changes neither it nor anything it holds, which the hub's LiveSink promises. Lines, table entries,
// reports, frames of no data and answers are written out before the call returns, and nothing of them is read afterwards. The rows of an events frame are kept by reference
// until they are sent, or copied once most of them have been replaced, and are never written into. The payload that Emit is given is the callee's.
//
// A queue with nothing to send holds no goroutine and no timer. It is safe for use by many goroutines.
type Queue struct {
	config  QueueConfig
	senders sync.WaitGroup
	// limits are set by NewQueue and only read afterwards.
	limits queueLimits

	mu sync.Mutex
	// batch is the payload of lines being built, and flush the timer that seals it. The counts below leave the batch out.
	batch    *item
	flush    Timer
	flushGen uint64
	items    []*item
	// latest is where the version of each event that waits since the last report stands.
	latest map[string]eventAt
	// data and dataBytes count the items that hold rows or an answer, reports and reportBytes the reports, and entries and kept what is never dropped.
	data, dataBytes      int
	reports, reportBytes int
	entries, kept        int
	inflight             []sent
	inflightBytes        int
	// held are the payloads of inflight that were not emitted, by number.
	held map[uint64][]byte
	// writing is the payload that is being written, which takes a place but no number until it is: its seq is zero when there is none.
	writing    sent
	seq, acked uint64
	// answering is true while an answer is being written or is unacknowledged.
	answering bool
	// sending is true while the goroutine that sends runs.
	sending, ended, closed bool
	// encoding, which a test sets, is called under no lock before a payload is written.
	encoding func()
	// encodingFrame, which a test sets, is called before a frame is encoded.
	encodingFrame func()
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
			MergedBytes: maxMergedBytes,
		},
		senders: sync.WaitGroup{}, mu: sync.Mutex{}, batch: nil, flush: nil, flushGen: 0, items: nil, latest: nil, data: 0, dataBytes: 0, reports: 0, reportBytes: 0,
		entries: 0, kept: 0, inflight: nil, inflightBytes: 0, held: nil, writing: sent{seq: 0, bytes: 0, answer: false}, seq: 0, acked: 0, answering: false,
		sending: false, ended: false, closed: false, encoding: nil, encodingFrame: nil,
	}, nil
}

// Frame takes a frame of a live session. False says that the queue did not take it: it has ended or was closed, or it has just ended the session because of the frame. The
// caller then closes the session at the hub, and not the queue, which may still owe the window what it had taken and the end.
func (q *Queue) Frame(frame signals.Frame) bool {
	// Before the queue is held: it reads the frame alone.
	items, err := q.prepare(&frame)

	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ended || q.closed {
		return false
	}
	if err != nil || !q.roomLocked(items) {
		q.endLocked(causeFailed)
		return false
	}
	switch {
	case len(items) == 0:
		return true // It holds nothing and says nothing.
	case items[0].kind == itemStatus:
		return q.statusLocked(items[0])
	case frame.Meta.Kind == signals.KindEvents:
		q.sealLocked()
		for _, next := range items {
			if next.rows > 0 {
				q.eventsLocked(next)
			} else {
				q.pushLocked(next)
			}
		}
	default:
		for _, next := range items {
			q.batchLocked(next)
		}
	}
	q.evictLocked()
	q.kickLocked()
	return true
}

// prepare writes what a frame brings into the payloads that it asks for, in their order.
func (q *Queue) prepare(frame *signals.Frame) ([]*item, error) {
	if !identified(frame) {
		return nil, errors.New("signals: an event id that is not UTF-8")
	}
	meta := &frame.Meta
	entries := len(meta.Subjects) + len(meta.Sources)
	switch {
	case meta.Status != signals.StatusOK:
		body, err := q.frameJSON(frame)
		next := newItem(itemStatus)
		next.body, next.size, next.entries = body, len(body), entries
		if entries == 0 {
			next.key = "status"
		}
		return []*item{next}, err
	case frame.Rows == 0 && entries == 0 && !meta.Truncated.Truncated:
		return nil, nil
	}
	var cut *cutNote
	if meta.Truncated.Truncated {
		var err error
		if cut, err = q.noteCut(frame); err != nil {
			return nil, err
		}
	}
	items, err := q.rowItems(frame)
	if err != nil || cut == nil {
		return items, err
	}
	bound := q.limits.BatchBytes
	if meta.Kind == signals.KindEvents {
		bound = q.limits.MergedBytes
	}
	// It is told with the rows that it was said of, and in a payload of its own when theirs has no room for it.
	if n := len(items); n > 0 && items[n-1].charge()+cut.size+1 <= bound {
		items[n-1].cut = cut
		return items, nil
	}
	alone := newItem(itemRows)
	alone.cut = cut
	return append(items, alone), nil
}

// rowItems writes the table entries and the rows of a frame of data.
func (q *Queue) rowItems(frame *signals.Frame) ([]*item, error) {
	tables, err := q.tableParts(frame)
	if err != nil {
		return nil, err
	}
	events := frame.Meta.Kind == signals.KindEvents
	if !events {
		if tables, err = q.lineParts(tables, frame); err != nil {
			return nil, err
		}
	}
	items := make([]*item, 0, len(tables)+1)
	for _, p := range tables {
		items = append(items, p.item())
	}
	if !events || frame.Rows == 0 {
		return items, nil
	}
	rows, err := q.eventsItem(frame)
	if err != nil {
		return nil, err
	}
	if len(items) == 1 {
		// The entries of the events go in their payload.
		items[0].join(rows)
		return items, nil
	}
	return append(items, rows), nil
}

// roomLocked says whether what the items bring of what is never dropped stays within what may wait.
func (q *Queue) roomLocked(items []*item) bool {
	entries, kept := q.entries, q.kept
	if q.batch != nil {
		entries, kept = entries+q.batch.entries, kept+q.batch.kept()
	}
	for _, next := range items {
		entries, kept = entries+next.entries, kept+next.kept()
	}
	return entries <= q.limits.TableEntries && kept <= q.limits.KeptBytes
}

// statusLocked takes a frame of no data, which is kept as a report is.
func (q *Queue) statusLocked(next *item) bool {
	if !q.reportFitsLocked(next.key, next.size, -1) {
		q.endLocked(causeFailed)
		return false
	}
	q.sealLocked()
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
	body, err := q.answerBody(frames, noData)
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

// pushEndLocked queues the end. A cause that takes more than the bytes that are kept for an end is none of the host's words, and is told as failed.
func (q *Queue) pushEndLocked(cause string) {
	end := newItem(itemEnd)
	report := bareReport(signals.SessionEnded)
	report.Cause = cause
	body, err := json.Marshal(report)
	if err != nil || envelopeBytes+len(body) > endBytesKept {
		report.Cause = causeFailed
		body, _ = json.Marshal(report) // Two strings, one of them a word of this package.
	}
	end.body, end.size = body, len(body)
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
		delete(q.held, q.inflight[done].seq)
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
	q.inflight, q.inflightBytes, q.held = nil, 0, nil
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
	q.batch, q.items, q.latest = nil, nil, nil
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
	if it.report() {
		q.latest = nil // No version after it takes the place of one before.
	}
	for i := range it.parts {
		if held := it.parts[i].events; held != nil {
			held.owner = it
		}
	}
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
	if !before.bare() || !after.bare() || before.charge()+after.charge()-envelopeBytes > q.limits.BatchBytes {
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

// rowBoundsLocked is the payloads and the bytes that rows and answers may have the window not yet acknowledge: what is left of them by reports and the end.
func (q *Queue) rowBoundsLocked() (int, int) {
	return q.limits.Payloads - q.limits.ReportPlaces, q.limits.Bytes - q.limits.ReportBytesKept - endBytesKept
}

// evictLocked drops the rows of the oldest payloads that wait while what the window has not taken in is over the bound, and always keeps the newest.
func (q *Queue) evictLocked() {
	places, bytes := q.rowBoundsLocked()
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
	q.forgetLocked(it)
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
	placeBound, byteBound := q.rowBoundsLocked()
	for i := range max(end, 0) {
		it := q.items[i]
		if it.data() {
			full := places >= placeBound || bytes+it.charge() > byteBound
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
	places, bytes := q.rowBoundsLocked()
	switch {
	case it.kind == itemEnd:
		places, bytes = q.limits.Payloads, q.limits.Bytes
	case it.data():
		if it.kind == itemAnswer && q.answering {
			return false
		}
	case it.report() || q.reportAtLocked() > 0:
		// A report, and what must be told before one, may use what is kept for reports.
		places, bytes = q.limits.Payloads-1, q.limits.Bytes-endBytesKept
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
	q.forgetLocked(it)
	q.countLocked(it, -1)
	q.items[0] = nil
	q.items = q.items[1:]
	answer := it.kind == itemAnswer
	q.answering = q.answering || answer
	q.writing = sent{seq: q.seq + 1, bytes: it.charge(), answer: answer}
	return it, q.writing.seq
}

// commit gives the payload that was written its number, which it keeps until the window acknowledges it, and returns what is to be emitted of it, if anything is. A broken one
// is one that left out rows that could not be written, and counted them: the session ends as failed, after what was taken.
func (q *Queue) commit(payload string, kept []byte, broken bool) (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	written := q.writing
	q.writing = sent{seq: 0, bytes: 0, answer: false}
	if q.closed {
		return "", false
	}
	length := len(payload)
	written.bytes = length
	if kept != nil {
		if q.held == nil {
			q.held = make(map[uint64][]byte)
		}
		q.held[written.seq] = kept
		payload = `{"seq":` + strconv.FormatUint(written.seq, decimal) + `,"type":"fetch","bytes":` + strconv.Itoa(length) + `}`
	}
	q.seq = written.seq
	q.inflight = append(q.inflight, written)
	q.inflightBytes += length
	if broken {
		q.endLocked(causeFailed)
	}
	return payload, true
}

// send writes and emits payloads in order until there is none that may go.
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
		payload, broken := q.encodePayload(seq, it)
		// What is to be held is made bytes once, here where the queue is not held.
		var kept []byte
		if q.config.Fetch && len(payload) > fetchOver {
			kept = []byte(payload)
		}
		if event, send := q.commit(payload, kept, broken); send {
			q.config.Emit(event)
		}
	}
}

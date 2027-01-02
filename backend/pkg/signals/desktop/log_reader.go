package desktop

import (
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/logengine"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

const (
	// pageLines and pageBytes bound the lines of one payload, whose JSON is larger than their text.
	pageLines = 500
	pageBytes = 512 << 10
	// enoughLines or enoughBytes go at once. Fewer wait until pace has passed since the last payload, for company: the first after a quiet time waits for nothing.
	enoughLines = 100
	enoughBytes = 64 << 10
	pace        = 50 * time.Millisecond
	// maxBehind is how many lines a window is sent of a log that went on without it: what a view keeps. A reader that is further behind passes over the older ones.
	maxBehind = 100_000
)

// A payload of a log says how the log stands, its next lines, or both:
//
//	{"seq":1,"type":"log","late":true,"lines":{…},"state":{…}}
//
// late is there when the lines are of before the window began to look, and so are none that come now. state says each of these, and is left out while none of them changed:
//
//	fresh    true when the log is another one from here on, whose numbers begin anew: its session chose other sources than those that share its log
//	status   starting, streaming or ended, which is said once the window was sent the last line, or looks at none
//	cause    why the log ended, and empty until it did
//	opening  {ready, of}: of the sources that the first lines wait for, how many are ready. null when they wait for none
//
// and, when there is something to say of them, sources: those that changed, each as a report says it, with its number n in the lines, its replay (unknown, replaying or live)
// and whether it left the session (retired); gone: the numbers of those that the log holds nothing of any more; and summary: the last one of the session.
//
// A number that is missing between two lines is one that the log no longer holds, or that the reader passed over.
type logState struct {
	Fresh   bool             `json:"fresh,omitempty"`
	Status  logengine.Status `json:"status"`
	Cause   hub.EndCause     `json:"cause"`
	Opening *logOpening      `json:"opening"`
	Sources []logSource      `json:"sources,omitempty"`
	Gone    []uint32         `json:"gone,omitempty"`
	Summary *summaryJSON     `json:"summary,omitempty"`
}

type logOpening struct {
	Ready int `json:"ready"`
	Of    int `json:"of"`
}

type logSource struct {
	SessionSource

	N       uint32           `json:"n"`
	Replay  logengine.Replay `json:"replay"`
	Retired bool             `json:"retired"`
}

// logReader sends one window the lines of a log and how it stands, at the pace that the window takes them in: it reads the store when the log changed and the window has room,
// so nothing waits for the window but in the store. What it sends and the window did not acknowledge is bounded as that of a [Queue] is. Lines leave some places and bytes to
// what else there is to say, and a log that may no longer be read is said whatever the window owes.
//
// It holds one goroutine and, while lines wait for company, one timer.
type logReader struct {
	engine *logengine.Engine
	behind uint64 // See maxBehind.
	emit   func(string)
	// wake has a value when the window or the service changed something, stop is closed by [logReader.Close], and done once nothing more is sent.
	wake chan struct{}
	stop chan struct{}
	done chan struct{}
	once sync.Once

	mu    sync.Mutex
	out   outstanding
	shown bool
	// turn is the log to go over to, and nil for none.
	turn *heldLog

	// The rest is the goroutine's. next is the number of the next line to send, and sent when the last payload went. looked says that a view looked when the log was last
	// seen to, and lines before late were there when it began to.
	log    *heldLog
	next   uint64
	sent   time.Time
	looked bool
	late   uint64
	told   told
}

// told is what the window knows of how a log stands. It takes one that it was told nothing of to be starting. fresh says that it is still to be told that the log is another.
type told struct {
	fresh     bool
	state     logengine.State
	summaries int
	// sources are the numbers of those that it was told of.
	sources map[uint32]struct{}
}

func (s *Service) newLogReader(log *heldLog, from uint64, fetch bool, emit func(string)) *logReader {
	r := &logReader{
		engine: s.engine, behind: s.behind, emit: emit, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}), once: sync.Once{},
		mu: sync.Mutex{}, out: newOutstanding(fetch), shown: true, turn: nil,
		log: log, next: from, sent: time.Time{}, looked: false, late: 0, told: newTold(false),
	}
	go r.run()
	return r
}

func newTold(fresh bool) told {
	return told{
		fresh: fresh, state: logengine.State{Status: logengine.StatusStarting, Cause: "", Opening: logengine.Opening{Ready: 0, Of: 0}, Sources: 0},
		summaries: 0, sources: make(map[uint32]struct{}),
	}
}

func (r *logReader) poke() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Ack is the window saying that it has taken in the payloads up to seq.
func (r *logReader) Ack(seq uint64) {
	r.mu.Lock()
	r.out.ack(seq)
	r.mu.Unlock()
	r.poke()
}

// Held is as [Queue.Held].
func (r *logReader) Held(seq uint64) ([]byte, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.out.payload(seq)
}

// Close has the reader send nothing more. A payload that is being sent goes out: [logReader.Wait] returns after it.
func (r *logReader) Close() {
	r.once.Do(func() { close(r.stop) })
	r.mu.Lock()
	defer r.mu.Unlock()
	r.out.drop()
}

// Wait returns when nothing more is sent, after [logReader.Close]. It must not be called from what emits.
func (r *logReader) Wait() { <-r.done }

func (r *logReader) isShown() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.shown
}

func (r *logReader) setShown(shown bool) {
	r.mu.Lock()
	r.shown = shown
	r.mu.Unlock()
	r.poke()
}

// turnTo has the reader go over to another log, which it reads from its start.
func (r *logReader) turnTo(log *heldLog) {
	r.mu.Lock()
	r.turn = log
	r.mu.Unlock()
	r.poke()
}

func (r *logReader) run() {
	defer close(r.done)
	changed, leave := r.log.lines.Watch()
	defer func() { leave() }()
	for {
		if turn := r.turned(); turn != nil {
			leave()
			r.log, r.next, r.looked, r.told = turn, 0, false, newTold(true)
			changed, leave = turn.lines.Watch()
		}
		var company <-chan time.Time
		if wait := r.send(); wait > 0 {
			company = time.After(wait)
		}
		select {
		case <-changed:
		case <-r.wake:
		case <-company:
		case <-r.stop:
			return
		}
	}
}

func (r *logReader) turned() *heldLog {
	r.mu.Lock()
	defer r.mu.Unlock()
	turn := r.turn
	r.turn = nil
	return turn
}

// send sends what there is and the window has room for, and returns how long the rest waits for company, or zero when it does not.
func (r *logReader) send() time.Duration {
	for {
		page, err := r.log.lines.Read(0, 0, 0)
		if err != nil {
			r.sendRefusal(err)
			return 0
		}
		shown, room, roomForLines := r.room()
		owed := r.owed(shown, page)
		if !room {
			return 0
		}
		if owed > 0 && roomForLines {
			// Before the state is read, which then knows each source that a line names.
			if page, err = r.log.lines.Read(r.next, pageLines, pageBytes); err != nil {
				continue // The next round says why.
			}
		}
		if len(page.Lines) == 0 && !r.news(owed > 0) {
			return 0
		}
		if wait := pace - time.Since(r.sent); wait > 0 && !isEnough(page.Lines) {
			return wait
		}
		if !r.sendNext(page) {
			return 0
		}
	}
}

func isEnough(lines []logengine.Line) bool {
	bytes := 0
	for i := range lines {
		bytes += len(lines[i].Text)
	}
	return len(lines) >= enoughLines || bytes >= enoughBytes
}

// room says whether a view looks, whether the window has room for another payload, and whether it has room for one with lines.
func (r *logReader) room() (bool, bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	places, bytes := len(r.out.sent), r.out.bytes
	return r.shown, places < maxPayloads-1 && bytes < maxPayloadBytes || places == 0,
		places < maxPayloads-reportPlaces && bytes < maxPayloadBytes-reportBytesKept || places == 0
}

// owed is how many lines the window is to be sent, of a log that goes up to the end of the page. It is none while no view looks.
func (r *logReader) owed(shown bool, page logengine.Page) uint64 {
	if shown && !r.looked {
		r.late = page.Next
	}
	r.looked = shown
	if !shown {
		return 0
	}
	r.next = min(max(r.next, page.First, page.Next-min(page.Next, r.behind)), page.Next)
	return page.Next - r.next
}

// state is how the log stands for the window, which hears of the end after the lines that it is owed.
func (r *logReader) state(owed bool) logengine.State {
	state := r.log.lines.State()
	if owed && state.Status == logengine.StatusEnded {
		state.Status, state.Cause = logengine.StatusStreaming, ""
	}
	return state
}

func (r *logReader) news(owed bool) bool {
	_, summaries := r.log.lastSummary()
	return r.told.fresh || r.state(owed) != r.told.state || summaries != r.told.summaries
}

// sendNext sends one payload: the lines of the page, and what is new of how the log stands. It returns false when it could not.
func (r *logReader) sendNext(page logengine.Page) bool {
	payload := append(r.payload(), `"log"`...)
	if lines := page.Lines; len(lines) > 0 {
		if lines[0].Number < r.late {
			payload = append(payload, `,"late":true`...)
		}
		payload = appendLines(append(payload, `,"lines":`...), r.engine, lines)
		r.next = lines[len(lines)-1].Number + 1
	}
	owed := r.looked && r.next < page.Next
	if r.news(owed) {
		state, err := json.Marshal(r.tell(owed))
		if err != nil {
			return false
		}
		payload = append(append(payload, `,"state":`...), state...)
	}
	r.sendPayload(append(payload, '}'))
	return true
}

// tell is what the window does not know yet of how the log stands, which it knows from now on.
func (r *logReader) tell(owed bool) logState {
	state := r.state(owed)
	out := logState{Fresh: r.told.fresh, Status: state.Status, Cause: state.Cause, Opening: nil, Sources: nil, Gone: nil, Summary: nil}
	if state.Opening.Of > 0 {
		out.Opening = &logOpening{Ready: state.Opening.Ready, Of: state.Opening.Of}
	}
	if summary, n := r.log.lastSummary(); n != r.told.summaries {
		out.Summary, r.told.summaries = summary, n
	}
	if state.Sources != r.told.state.Sources {
		out.Sources, out.Gone = r.sourcesSince(r.told.state.Sources)
	}
	r.told.fresh, r.told.state = false, state
	return out
}

// sourcesSince are the sources that changed since the state of the number, and the numbers of those that the window knows and the log does not.
func (r *logReader) sourcesSince(read uint64) ([]logSource, []uint32) {
	sources, err := r.log.lines.Sources()
	if err != nil {
		return nil, nil
	}
	var changed []logSource
	known := r.told.sources
	r.told.sources = make(map[uint32]struct{}, len(sources))
	for i := range sources {
		source := &sources[i]
		r.told.sources[source.Number] = struct{}{}
		delete(known, source.Number)
		if source.Changed > read {
			changed = append(changed, logSource{SessionSource: sessionSource(&source.SourceInfo), N: source.Number, Replay: source.Replay, Retired: source.Retired})
		}
	}
	gone := make([]uint32, 0, len(known))
	for n := range known {
		gone = append(gone, n)
	}
	return changed, gone
}

// sendRefusal says once that the log may no longer be read, whatever the window owes. Of one that was closed there is nothing to say.
func (r *logReader) sendRefusal(err error) {
	if !errors.Is(err, logengine.ErrRevoked) || r.told.state.Cause == hub.EndDenied {
		return
	}
	r.told.state.Cause = hub.EndDenied
	r.sendPayload(append(r.payload(), `"event","event":{"kind":"ended","cause":"`+string(hub.EndDenied)+`"}}`...))
}

// payload is the start of the next payload, up to its type. Only the goroutine of the reader numbers payloads.
func (r *logReader) payload() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append(strconv.AppendUint([]byte(`{"seq":`), r.out.seq+1, decimal), `,"type":`...)
}

// sendPayload emits a payload, unless the reader was closed.
func (r *logReader) sendPayload(written []byte) {
	payload := string(written)
	r.mu.Lock()
	event := r.out.add(payload, r.out.toHold(payload), false)
	r.mu.Unlock()
	select {
	case <-r.stop:
	default:
		r.emit(event)
	}
	r.sent = time.Now()
}

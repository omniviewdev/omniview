package logengine

import (
	"errors"
	"slices"
	"sync"
	"time"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

var (
	// ErrClosed is the answer of a log that was closed.
	ErrClosed = errors.New("the log is closed")
	// ErrRevoked is the answer of a log that may no longer be read.
	ErrRevoked = errors.New("the log may no longer be read")
)

// Status is how far the session of a log is.
type Status string

const (
	// StatusStarting is a session that has sent no line and has not said that it is ready.
	StatusStarting Status = "starting"
	// StatusStreaming is a session that runs.
	StatusStreaming Status = "streaming"
	// StatusEnded is a session that sends nothing more. What it sent stays.
	StatusEnded Status = "ended"
)

// State is how a log is.
type State struct {
	Status Status
	// Cause is why the session ended, and empty until it did.
	Cause hub.EndCause
	// Opening is how far the first lines are, and zero when they wait for no source.
	Opening Opening
	// Sources rises with every change to the sources: it is the largest [Source.Changed] that there ever was.
	Sources uint64
}

// Opening says of the sources that the first lines of a log wait for how many there are, and how many of them have sent what they already held.
type Opening struct{ Ready, Of int }

// The places of the columns of a logs frame.
const (
	columnTime = iota
	columnBody
	columnSeverity
	columnSource
	columnOrigin
	columnReplay
)

// Log holds the lines of one session, which gives them by the calls of [hub.LiveSink], one at a time. Everything else may be called by many goroutines at once.
type Log struct {
	engine *Engine

	mu sync.Mutex
	// refused is why the log answers no more, and nil while it does. Such a log holds nothing.
	refused error
	state   State
	shown   bool
	// blocks are in the order of their numbers. The last is open, and the others are sealed. sealed is the bytes of those, and size what the engine was told of all.
	blocks       []*block
	sealed, size int64

	sources  []*source
	byID     map[string]*source
	byEntry  map[uint32]*source // By the number in the session's source table.
	numbered uint32             // The number of the newest source.

	// followed counts the sources that are more than known. Before there are two the lines wait for nothing.
	followed int
	order    order
	// waits is true while the first lines wait for the sources that replay, and waitFrom is when the first of those was heard of.
	waits    bool
	waitFrom time.Time
	// timer fires at wakes for a line that waits, and is nil when none does. armed is its number, which tells it from one that was stopped too late.
	timer Timer
	wakes time.Time
	armed uint64

	watchers []chan struct{}
}

var _ hub.LiveSink = (*Log)(nil)

func newLog(e *Engine) *Log {
	l := &Log{
		engine: e, mu: sync.Mutex{}, refused: nil, state: State{Status: StatusStarting, Cause: "", Opening: Opening{Ready: 0, Of: 0}, Sources: 0}, shown: false, blocks: []*block{newBlock(1)}, sealed: 0, size: 0,
		sources: nil, byID: make(map[string]*source), byEntry: make(map[uint32]*source), numbered: 0,
		followed: 0, order: newOrder(nil), waits: false, waitFrom: time.Time{}, timer: nil, wakes: time.Time{}, armed: 0, watchers: nil,
	}
	l.order = newOrder(l.numberLocked)
	return l
}

// Frame takes the lines of a logs frame, each of which has a source in the session's table, as the hub has checked. They are read before the log is locked.
func (l *Log) Frame(frame signals.Frame) {
	lines := l.engine.scanFrame(&frame, l.isShown())
	l.change(func(now time.Time) {
		for i := range frame.Meta.Sources {
			given := &frame.Meta.Sources[i]
			s := l.sourceLocked(given.ID, given.Labels)
			l.followLocked(s)
			s.entries++
			if s.Retired {
				s.Retired = false
				l.changedLocked(s)
			}
			l.byEntry[given.N] = s
		}
		for i := range lines {
			l.takeLocked(&lines[i], l.byEntry[frame.Fields[columnSource].Refs[i]], now)
		}
	})
}

// takeLocked puts a line where it belongs: in the store, or among the lines that wait.
func (l *Log) takeLocked(line *scanned, s *source, now time.Time) {
	e := line.entry
	e.from = s
	// The time that a line itself holds counts only where its source gives none at all. Where it does, a line without one is the rest of a long line, and what looks like a time
	// at its start is not when it was written. What the SDK writes among the lines says nothing of the source.
	switch {
	case e.time == 0 && !s.stated:
		e.time = line.ownTime
	case e.time != 0 && e.flags&FlagSystem == 0:
		s.stated = true
	}
	if e.flags&FlagReplay != 0 {
		l.replayLocked(s, ReplayRunning)
	} else if !s.spoke && s.Replay == ReplayRunning {
		l.replayLocked(s, ReplayUnknown)
	}
	if !s.spoke {
		s.spoke, s.late = true, l.begunLocked()
	}
	if l.state.Status == StatusStarting {
		l.state.Status = StatusStreaming
	}
	if l.orderedLocked() {
		l.order.add(e, now)
	} else {
		l.numberLocked(e)
	}
}

// Report takes a report of the session. The counts of its catalog are not the log's.
func (l *Log) Report(event signals.SessionEvent) {
	l.change(func(time.Time) {
		switch event.Kind {
		case signals.SessionSource:
			l.hearLocked(event.Source)
			l.forgetSourcesLocked()
		case signals.SessionCaughtUp:
			l.replayLocked(l.sourceLocked(event.SourceID, nil), ReplayOver)
		case signals.SessionReady:
			if l.state.Status == StatusStarting {
				l.state.Status = StatusStreaming
			}
		case signals.SessionRetired:
			l.retireLocked(event.Retired.Sources)
			l.forgetSourcesLocked()
		case signals.SessionSummary, signals.SessionEnded:
		}
	})
}

// End takes the end of the session: what waited for its place goes, and the lines stay. A session that was denied takes them with it, as [Log.Revoke] does.
func (l *Log) End(cause hub.EndCause) {
	if cause == hub.EndDenied {
		l.Revoke()
		return
	}
	l.change(func(time.Time) {
		l.state.Status, l.state.Cause = StatusEnded, cause
		for _, s := range l.sources {
			if s.State.HoldsSlot() {
				s.State = signals.StateEnded
				l.changedLocked(s)
			}
		}
		l.order.flush()
	})
}

// Revoke drops every line at once, and the log takes and gives none from then on.
func (l *Log) Revoke() { l.drop(ErrRevoked, hub.EndDenied) }

// Close frees all that the log holds. Whoever closes it has closed its session.
func (l *Log) Close() {
	l.drop(ErrClosed, hub.EndClosed)
	l.engine.forget(l)
}

func (l *Log) drop(why error, cause hub.EndCause) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if errors.Is(l.refused, ErrClosed) {
		return
	}
	l.refused, l.state.Status, l.state.Cause, l.state.Opening = why, StatusEnded, cause, Opening{Ready: 0, Of: 0}
	l.blocks, l.sealed, l.sources, l.byID, l.byEntry, l.order = nil, 0, nil, nil, nil, newOrder(nil)
	l.engine.used.Add(-l.size)
	l.size = 0
	l.disarmLocked()
	l.tellLocked()
}

// SetShown says whether somebody looks at the log. The lines of one that is shown are the last to go when the engine is over its budget, and the newest of them keep their marks.
func (l *Log) SetShown(shown bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.shown = shown
}

func (l *Log) isShown() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.shown
}

// State returns how the log is, which it still says when it refuses everything else.
func (l *Log) State() State {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state
}

// Sources returns the sources in the order that they were heard of.
func (l *Log) Sources() ([]Source, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.refused != nil {
		return nil, l.refused
	}
	sources := make([]Source, len(l.sources))
	for i, s := range l.sources {
		sources[i] = s.Source
	}
	return sources, nil
}

// Watch returns a channel that has a value when the log changed since the last one was taken: lines, sources, its state or that it refuses. It has one from the start. Many changes
// make one value, and a log that nothing happens to makes none. The function ends the watch.
func (l *Log) Watch() (<-chan struct{}, func()) {
	changed := make(chan struct{}, 1)
	changed <- struct{}{}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.watchers = append(l.watchers, changed)
	return changed, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.watchers = slices.DeleteFunc(l.watchers, func(each chan struct{}) bool { return each == changed })
	}
}

func (l *Log) tellLocked() {
	for _, changed := range l.watchers {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
}

// change does what the session or the time asks for, lets go of the lines whose turn it is, and settles what follows: the next wake, the bytes held and who is told.
func (l *Log) change(do func(now time.Time)) {
	l.mu.Lock()
	if l.refused == nil {
		now := l.engine.clock.Now()
		do(now)
		l.releaseLocked(now)
		l.armLocked(now)
		l.accountLocked()
		l.tellLocked()
	}
	l.mu.Unlock()
	l.engine.trim()
}

// releaseLocked lets go of the lines whose turn it is. The first lines of a log of several sources wait for the sources that send what they already held, and then go all at once: shown
// as they come, the first screen would fill in above and below itself.
func (l *Log) releaseLocked(now time.Time) {
	waited := l.waits
	l.state.Opening = l.openingLocked()
	l.waits = l.state.Opening.Of > 0
	if l.waits && l.waitFrom.IsZero() {
		l.waitFrom = now
	}
	l.waits = l.waits && !l.order.full() && now.Sub(l.waitFrom) < longestWait
	if !l.waits {
		l.state.Opening = Opening{Ready: 0, Of: 0}
	}
	switch {
	case l.waits:
	case waited:
		l.order.flush()
	default:
		l.order.release(now)
	}
}

// openingLocked counts the sources that the first lines wait for, and those that they waited for before. It is zero once the log has a line, and when it waits for none.
func (l *Log) openingLocked() Opening {
	if l.begunLocked() || !l.orderedLocked() {
		return Opening{Ready: 0, Of: 0}
	}
	waiting, of := 0, 0
	for _, s := range l.sources {
		if s.waitedFor() {
			waiting, s.awaited = waiting+1, true
		}
		if s.awaited {
			of++
		}
	}
	if waiting == 0 {
		return Opening{Ready: 0, Of: 0}
	}
	return Opening{Ready: of - waiting, Of: of}
}

// armLocked sets the timer for the next line whose turn comes though the session sends nothing. One that fires too early sets the next.
func (l *Log) armLocked(now time.Time) {
	at := l.order.wake()
	if l.waits && !at.IsZero() {
		at = l.waitFrom.Add(longestWait)
	}
	if at.IsZero() {
		l.disarmLocked()
		return
	}
	if l.timer != nil && !l.wakes.After(at) {
		return
	}
	l.disarmLocked()
	l.wakes = at
	number := l.armed
	l.timer = l.engine.clock.AfterFunc(at.Sub(now), func() { l.wake(number) })
}

func (l *Log) disarmLocked() {
	l.armed++
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
}

func (l *Log) wake(number uint64) {
	l.change(func(time.Time) {
		if l.armed == number {
			l.timer = nil
		}
	})
}

// orderedLocked says whether the log has had two sources, whose lines are put in one order.
func (l *Log) orderedLocked() bool { return l.followed > 1 }

// begunLocked says whether the log has had a line.
func (l *Log) begunLocked() bool { return l.blocks[len(l.blocks)-1].next() > 1 }

// numberLocked puts an entry in the store, behind all that are there.
func (l *Log) numberLocked(e entry) {
	open := l.blocks[len(l.blocks)-1]
	e.from.newestLine = open.next()
	open.add(&e)
	if open.full() {
		open.seal(l.engine.clock.Now())
		l.sealed += open.size()
		l.blocks = append(l.blocks, newBlock(open.next()))
		l.forgetMarksLocked()
	}
}

// forgetMarksLocked has only the two newest blocks keep the marks of their lines: a reader that follows the log is no further behind for long.
func (l *Log) forgetMarksLocked() {
	const marked = 2
	if len(l.blocks) > marked {
		old := l.blocks[len(l.blocks)-marked-1]
		l.sealed -= old.size()
		old.forgetMarks()
		l.sealed += old.size()
	}
}

// accountLocked tells the engine what the log holds.
func (l *Log) accountLocked() {
	size := l.sealed + l.blocks[len(l.blocks)-1].size() + l.order.size()
	l.engine.used.Add(size - l.size)
	l.size = size
}

// oldest says when the newest line of the oldest sealed block came and whether the log is shown, or false when it has no such block.
func (l *Log) oldest() (time.Time, bool, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.blocks) < 2 { //nolint:mnd // One is open.
		return time.Time{}, false, false
	}
	return l.blocks[0].sealed, l.shown, true
}

// evict lets go of the oldest sealed block.
func (l *Log) evict() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.blocks) < 2 { //nolint:mnd // One is open.
		return
	}
	l.sealed -= l.blocks[0].size()
	l.blocks[0] = nil // The array behind blocks may stay a while.
	l.blocks = l.blocks[1:]
	l.forgetSourcesLocked()
	l.accountLocked()
	l.tellLocked()
}

package logengine

import (
	"sync"
	"sync/atomic"
	"time"
)

// DefaultBudget is the bytes that the lines of all open logs may take together.
const DefaultBudget = 256 << 20

// Clock is the time of an engine. Both members are required.
type Clock struct {
	Now func() time.Time
	// AfterFunc runs f in a goroutine of its own once d has passed, as [time.AfterFunc] does.
	AfterFunc func(d time.Duration, f func()) Timer
}

// Timer is what [Clock.AfterFunc] returns, as *time.Timer is.
type Timer interface{ Stop() bool }

// Engine holds the lines of the open logs under one budget. It is safe for use by many goroutines.
type Engine struct {
	budget   int64
	clock    Clock
	scanners sync.Pool // Of *scanner.
	// used is the bytes that the logs hold. Each log adds what it gained or lost.
	used atomic.Int64

	// mu guards logs. It is taken before the lock of a log and never while one is held.
	mu   sync.Mutex
	logs map[*Log]struct{}
}

// New returns an engine whose logs hold at most budget bytes together, but for the open block of each log and the lines that wait for their place in the order.
func New(budget int64, clock Clock) *Engine {
	return &Engine{
		budget: budget, clock: clock, scanners: sync.Pool{New: func() any { return newScanner() }}, used: atomic.Int64{},
		mu: sync.Mutex{}, logs: make(map[*Log]struct{}),
	}
}

// Open returns a new log, which is the sink of one session and is closed by whoever opened it.
func (e *Engine) Open() *Log {
	l := newLog(e)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.logs[l] = struct{}{}
	return l
}

func (e *Engine) forget(l *Log) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.logs, l)
}

// trim lets go of sealed blocks until the logs are within the budget: of the block whose newest line came first, and of one of a log that is shown only when no other log has
// one. It is called with no log locked.
func (e *Engine) trim() {
	if e.used.Load() <= e.budget {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for e.used.Load() > e.budget {
		var from *Log
		var oldest time.Time
		var shown bool
		for l := range e.logs {
			sealed, isShown, ok := l.oldest()
			if ok && (from == nil || (isShown == shown && sealed.Before(oldest)) || (!isShown && shown)) {
				from, oldest, shown = l, sealed, isShown
			}
		}
		if from == nil {
			return
		}
		from.evict()
	}
}

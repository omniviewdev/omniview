package graphhistorytest

import (
	"sync"
	"time"
)

// tally counts the events that a reference has announced and its handler has not been told of: the ones in the queue, the one that is being told, and the overflow of the
// commits that did not fit in the queue, which is told as one event. A reference is drained when it owes none.
type tally struct {
	mu    sync.Mutex
	idle  *sync.Cond
	owed  int
	ended bool
}

func newTally() *tally {
	owing := &tally{mu: sync.Mutex{}, idle: nil, owed: 0, ended: false}
	owing.idle = sync.NewCond(&owing.mu)
	return owing
}

// owe adds to what the handler is owed, which an event that was queued, or that overflowed, does before it can be taken, and takes from it when the handler has been told of
// an event or an event was not kept.
func (t *tally) owe(events int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.owed += events
	if t.owed == 0 {
		t.idle.Broadcast()
	}
}

// end says that nothing will be told any more, which the goroutine that calls the handler does when it ends, so that no one waits for it.
func (t *tally) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ended = true
	t.idle.Broadcast()
}

// wait blocks until nothing is owed or the goroutine that tells has ended, and says whether that came before limit, which only a handler that does not return keeps from.
func (t *tally) wait(limit time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	expired := false
	timer := time.AfterFunc(limit, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		expired = true
		t.idle.Broadcast()
	})
	defer timer.Stop()
	for t.owed > 0 && !t.ended && !expired {
		t.idle.Wait()
	}
	return t.owed <= 0 || t.ended
}

// Drain blocks until the handler has been told of every event that the reference has announced: those that are queued, the one that is being told, and the overflow of the
// commits that did not fit in the queue. The events that the frames committed so far give rise to are announced before the call that committed them returns, so that when the
// frames have been flushed there is no event that is not owed, and Drain is exact: it takes no time that a clock measures, and tells a test that nothing more will be told. It
// says whether it was drained before limit, which a handler that does not return keeps it from.
func (r *Reference) Drain(limit time.Duration) bool { return r.owing.wait(limit) }

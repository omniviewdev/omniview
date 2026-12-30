package agentcontext

import (
	"bytes"
	"encoding/json"
)

// watch is one caller that is told when its own answer is another.
type watch struct {
	gate    Gate
	window  string
	changed func()
	// last is the answer that the caller was last told of. The view's lock guards it.
	last []byte
}

// Watch calls changed when the answer that gate is given of the window, or with no name of the window that the person is
// in, is another than it was. The time at which a record was taken is no part of the comparison: a change that the gate
// shows nothing of, such as a navigation on a connection that is blocked, says nothing and cannot be timed.
//
// changed is called on one goroutine of the view, with no lock held, and must not block. Changes that come while it is
// being told are told once. A window that the host does not have answers [ErrNoWindow]. The function that Watch answers
// ends the watch; a call of changed that was decided before it ended the watch can still run after it has returned.
//
// The watch keeps gate. When the policy changes, the caller ends the watch and makes another with the gate of the new
// one.
func (v *View) Watch(gate Gate, window string, changed func()) (func(), error) {
	last, err := v.compared(gate, window)
	if err != nil {
		return nil, err
	}
	added := &watch{gate: gate, window: window, changed: changed, last: last}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return func() {}, nil
	}
	v.watches[added] = struct{}{}
	if v.stopped == nil {
		v.unfollow = v.health.Follow(v.Changed)
		v.stopped = make(chan struct{})
		go v.notify(v.stopped)
	}
	// What changed between the answer above and the watch being held is found by looking again.
	v.Changed()
	return func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		delete(v.watches, added)
	}, nil
}

// Changed says that something that an answer is computed from may have changed: a record, which window has the focus or
// is visible, a connection, its name or who owns it, a plugin, or which types the host holds of a connection. The store
// tells its view of the records, and [Health.Follow] of the findings once something is watched; whoever makes the view
// says the rest. It never blocks, and it may be called from any
// goroutine.
func (v *View) Changed() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// Close ends every watch and waits for the notify goroutine. No watch is told after it returns. It must not be called
// from a changed function.
func (v *View) Close() {
	v.mu.Lock()
	first := !v.closed
	v.closed = true
	clear(v.watches)
	stopped, unfollow := v.stopped, v.unfollow
	v.mu.Unlock()
	if first {
		close(v.stop)
		if unfollow != nil {
			unfollow()
		}
	}
	if stopped != nil {
		<-stopped
	}
}

// compared is what a watch holds of an answer: the answer without the time and the sentence that says it. It is nil for a
// window that is gone.
func (v *View) compared(gate Gate, window string) ([]byte, error) {
	out, err := v.answer(gate, window)
	if err != nil {
		return nil, err
	}
	out.ObservedAt, out.Note = "", ""
	return json.Marshal(out)
}

func (v *View) notify(stopped chan<- struct{}) {
	defer close(stopped)
	for {
		select {
		case <-v.stop:
			return
		case <-v.wake:
		}
		v.mu.Lock()
		watches := make([]*watch, 0, len(v.watches))
		for held := range v.watches {
			watches = append(watches, held)
		}
		v.mu.Unlock()
		for _, held := range watches {
			v.tell(held)
		}
	}
}

// tell computes the answer of one watch again, and tells it when it is another.
func (v *View) tell(held *watch) {
	// The one error of an answer is a window that is gone, which is another answer than any.
	now, _ := v.compared(held.gate, held.window)
	v.mu.Lock()
	_, open := v.watches[held]
	other := open && !bytes.Equal(held.last, now)
	if other {
		held.last = now
	}
	v.mu.Unlock()
	if other {
		held.changed()
	}
}

func (v *View) watching() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.watches)
}

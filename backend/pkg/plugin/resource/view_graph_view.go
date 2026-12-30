package resource

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// graphView is one reader of an upstream: the view of a window. It tells its window the picture of the upstream (graphPicture), in the order the upstream made it, through the delivery of
// the window, and keeps no queue of its own: what it has told is a count of the picture's, so what it owes the window is what the picture holds past those counts. A view that is built
// again (the reader asked to sync, the window could not be reached, a feed was read again from its first page) forgets them, and tells the picture from the start, as a new generation.
//
// Its worker goroutine waits for the upstream to say that the picture moved, and ends with the view: nothing runs while nothing is owed, and a window that is slow to take what it is told
// holds up its own views and no other reader of the upstream.
type graphView struct {
	id     string
	owner  string
	arm    *GraphViewArm
	up     *graphUpstream
	opener invocation.Request
	// ctx carries the principal of the reader, which the host is asked about again whenever the reader is to be told something new. It never ends the view.
	ctx context.Context
	// cursors are the private pull cursors of the view's page. The window's queue reads and advances them under its lock.
	cursors  viewdata.Cursors
	detached atomic.Bool
	wake     chan struct{}
	done     chan struct{}

	mu           sync.Mutex
	admission    *graphAdmission
	closed       bool
	unsubscribed bool
	hidden       *viewdata.Hidden
	synced       bool
	again        bool
	refused      bool
	removed      bool
	begun        bool
	// announced says that the view was told a reset of the delivery of the generation that is not begun yet.
	announced    bool
	revision     uint64
	generation   string
	sequence     uint64
	seenAnswer   uint64
	seenEpoch    uint64
	seenDeltas   int
	seenState    uint64
	seenDegraded bool
}

var _ viewdata.View = (*graphView)(nil)

// graphResetReason is the reason a view gives for a reset that asks its reader to take the first page again.
const graphResetReason = "resync"

// noItem is the item of a view that has nothing to tell.
func noItem() viewdata.Item {
	var item viewdata.Item
	return item
}

func newGraphView(ctx context.Context, arm *GraphViewArm, up *graphUpstream, opener invocation.Request, id, cursor string) *graphView {
	v := &graphView{
		id: id, owner: opener.Principal().Owner(), arm: arm, up: up, opener: opener, ctx: ctx, cursors: viewdata.Cursors{Current: cursor, Next: ""},
		detached: atomic.Bool{}, wake: make(chan struct{}, 1), done: make(chan struct{}),
		mu: sync.Mutex{}, admission: nil, closed: false, unsubscribed: false, hidden: new(viewdata.Hidden), synced: false, again: false, refused: false, removed: false, begun: false, announced: false, revision: 0, generation: "", sequence: 0,
		seenAnswer: 0, seenEpoch: 0, seenDeltas: 0, seenState: 0, seenDegraded: false,
	}
	go v.run()
	return v
}

// ID names the view.
func (v *graphView) ID() string { return v.id }

// Owner is the window the view tells.
func (v *graphView) Owner() string { return v.owner }

// Cursors are the private pull cursors of the view's page.
func (v *graphView) Cursors() *viewdata.Cursors { return &v.cursors }

// Standing is what the view is at the moment the delivery asks, read under the view's lock.
func (v *graphView) Standing() viewdata.Standing {
	v.mu.Lock()
	defer v.mu.Unlock()
	return viewdata.Standing{Closed: v.closed, Detached: v.detached.Load(), Unsubscribed: v.unsubscribed, Revision: v.revision}
}

// Detached says that the view was taken out of its upstream. It takes no lock.
func (v *graphView) Detached() bool { return v.detached.Load() }

// Admitter is pinned by Add before the view's sole worker takes another item.
func (v *graphView) Admitter() viewdata.Admitter {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.admission
}

// signal wakes the worker: the picture moved, or the view was asked to tell something again.
func (v *graphView) signal() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// revoke makes what the view has queued for its window and not told stale: the upstream took back what it was given to tell. The view is built again by its worker, which tells the window
// what the picture holds now.
func (v *graphView) revoke() {
	v.mu.Lock()
	v.revision++
	v.mu.Unlock()
}

// sync asks the worker to tell the window the picture from the start, in a generation of its own: the first time, it begins the view.
func (v *graphView) sync() {
	v.mu.Lock()
	v.synced, v.again = true, true
	v.mu.Unlock()
	v.signal()
}

// resyncLater asks the worker to build the view again, which tells the window what it holds from the start: the window was not told what the view made while it could not be reached.
func (v *graphView) resyncLater() {
	v.mu.Lock()
	v.again = v.synced
	v.mu.Unlock()
	v.signal()
}

// refuse says that the host refused the reader at hand-off: the worker retires it.
func (v *graphView) refuse() {
	v.mu.Lock()
	v.refused = true
	v.mu.Unlock()
	v.signal()
}

// close ends the view. What it has not told is let go of with it, except for a denial that the host refused the reader with (see terminal). A reader that closed the view itself will never pull
// what is left to tell, and says so (unsubscribe): a view that the host retired is one whose page is still there, and is told why.
func (v *graphView) close(unsubscribe bool) {
	// The pause of the reader's panel ends with its view, on every path that closes it.
	v.hidden.Stop()
	v.mu.Lock()
	if v.closed {
		v.unsubscribed = v.unsubscribed || unsubscribe
		v.mu.Unlock()
		return
	}
	v.closed, v.unsubscribed = true, unsubscribe
	v.revision++
	v.mu.Unlock()
	v.detached.Store(true)
	close(v.done)
	v.arm.delivery.Cancel(v)
}

// run is the view's worker: it tells the window what is owed each time it is woken, and ends with the view.
func (v *graphView) run() {
	for {
		select {
		case <-v.done:
			return
		case <-v.wake:
		}
		v.mu.Lock()
		removed, refused, synced := v.removed, v.refused, v.synced
		v.mu.Unlock()
		if removed {
			if synced {
				v.terminal(errorCodeNotFound)
			}
			v.close(false)
			return
		}
		if !synced {
			continue
		}
		if refused || !v.admitted() {
			v.arm.retire(v)
			return
		}
		for {
			item, ok := v.next()
			if !ok {
				break
			}
			v.arm.delivery.Add(item)
		}
	}
}

// next makes the event that the view owes its window now, and counts it as told. It answers nothing when the window holds all that the picture does.
func (v *graphView) next() (viewdata.Item, bool) {
	degraded := v.arm.delivery.Degraded(v.owner)
	// Withdrawal takes these locks in this order too. Never stamp an earlier picture with the revision after its withdrawal.
	v.up.mu.Lock()
	defer v.up.mu.Unlock()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || v.removed || !v.synced {
		return noItem(), false
	}
	pic := &v.up.pic
	v.admission = pic.admission
	if v.again || v.begun && pic.epoch != v.seenEpoch {
		v.again = false
		if v.begun {
			// The walk beside the answer moved and the answer did not: that the view is built again is itself what moved.
			signalled := pic.epoch != v.seenEpoch && pic.epoch == pic.signalled
			v.begun = false
			v.revision++
			if v.sequence > 0 {
				// What the window holds is no longer what the picture holds: it is told to build the view again, and what it was not told of the old generation is let go of. A window that
				// was told nothing of the generation holds nothing to build again.
				event := v.eventLocked(viewdata.KindReset)
				event.Reset = &viewdata.HostSourceViewReset{Reason: graphResetReason, Message: "The view is built again."}
				var bytes int
				if signalled {
					// With the state it is no bare control, and is held to the admission of the picture as the answer is. So it is of the delivery of the generation it announces.
					state := pic.state
					event.State, bytes = &state, viewdata.StateBytes
					v.announced = true
				}
				return v.itemLocked(event, bytes), true
			}
		}
	}
	if !v.begun {
		v.begun, v.generation, v.sequence = true, uuid.NewString(), 0
		v.seenAnswer, v.seenDeltas, v.seenState, v.seenEpoch, v.seenDegraded = 0, 0, 0, pic.epoch, false
		// A revision of its own would retire the reset that announced this generation, with what came before it, before a window that waits was told it.
		if !v.announced {
			v.revision++
		}
		v.announced = false
		if pic.answer == nil && pic.state.Phase == viewdata.PhaseLoading {
			// The reader holds a view that is loading until it is told otherwise: that is not news.
			v.seenState = pic.stateVersion
		}
	}
	state := pic.state
	if degraded && state.Freshness == viewdata.FreshnessLive {
		// What the window is told comes later while its budget is spent: the data is the last the host confirmed.
		state.Freshness = viewdata.FreshnessStale
	}
	switch {
	case pic.answer != nil && pic.answerVersion != v.seenAnswer:
		v.seenAnswer, v.seenState, v.seenDegraded = pic.answerVersion, pic.stateVersion, degraded
		event := v.eventLocked(viewdata.KindAnswer)
		event.Graph = &viewdata.GraphPayload{Read: v.up.binding.Read, Answer: pic.answer, Delta: nil}
		event.State = &state
		return v.itemLocked(event, len(pic.answer)+viewdata.StateBytes), true
	case pic.answer != nil && v.seenDeltas < len(pic.deltas):
		delta := pic.deltas[v.seenDeltas]
		v.seenDeltas++
		event := v.eventLocked(viewdata.KindDelta)
		event.Graph = &viewdata.GraphPayload{Read: v.up.binding.Read, Answer: nil, Delta: delta}
		return v.itemLocked(event, len(delta)), true
	case pic.stateVersion != v.seenState || degraded != v.seenDegraded:
		v.seenState, v.seenDegraded = pic.stateVersion, degraded
		event := v.eventLocked(viewdata.KindStatus)
		event.State = &state
		return v.itemLocked(event, viewdata.StateBytes), true
	}
	return noItem(), false
}

// terminal ends a reader with a denial or a removed connection. Only a denial is a bare control: not-found must still pass admission at each hand-off, including a page retry.
func (v *graphView) terminal(code string) {
	observation := noObservation()
	observation.Code = code
	state := viewdata.StateOfGraph(v.up.key, observation)
	v.mu.Lock()
	if v.closed {
		v.mu.Unlock()
		return
	}
	if !v.begun {
		v.begun, v.generation, v.sequence = true, uuid.NewString(), 0
		v.revision++
	}
	event := v.eventLocked(viewdata.KindStatus)
	event.State = &state
	item := v.itemLocked(event, viewdata.StateBytes)
	var delivered chan struct{}
	if code == errorCodeNotFound {
		v.admission = &graphAdmission{up: v.up, far: nil, notice: nil}
		delivered = make(chan struct{})
		item.Done = func() { close(delivered) }
	} else {
		item.Retained = true
	}
	v.mu.Unlock()
	v.arm.delivery.Add(item)
	if delivered != nil {
		// Only this view's worker waits for the hand-off (or expiry). Removal has already released the slot and watch.
		<-delivered
	}
}

// eventLocked is an event of the view's current generation, with the next place in its order and its kind, and nothing else.
func (v *graphView) eventLocked(kind string) viewdata.Event {
	v.sequence++
	var event viewdata.Event
	event.ViewID, event.ViewGeneration, event.Sequence, event.Kind = v.id, v.generation, strconv.FormatUint(v.sequence, 10), kind
	return event
}

// itemLocked is what the delivery is given: the event, of the view's delivery as it is now, and what it weighs. The events of a graph view are told at once: the arm has the rhythm of the
// hub's own coalescing, and the data plane adds no second delay to it.
func (v *graphView) itemLocked(event viewdata.Event, bytes int) viewdata.Item {
	var item viewdata.Item
	item.View, item.Revision, item.Event, item.Immediate = v, v.revision, event, true
	item.Bytes = max(viewdata.ControlBytes, bytes+viewdata.ControlBytes/4)
	return item
}

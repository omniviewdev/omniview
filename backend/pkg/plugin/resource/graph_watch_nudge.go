package resource

import (
	"slices"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// EventGraphWatchChanged tells a window that a watch of its has something to read: the hub's [graphquery.Nudge]. It carries no instant, no count, no resource and no population:
// whatever it says is nothing a window may not know, and the delta is read with [GraphQueryService.WatchNext], under the window's own principal and its reach of that moment.
//
// It has two shapes, by what the host can address. A native window is told through its own and by no other, with the token of the watch, which of its parts have something (the
// changes, what Info says of the connection, what the host's record says of it) and, when the watch no longer exists, why. The page of a browser cannot be addressed: Wails sends an
// event to every page, so what is sent there holds nothing at all, no token and no flag, and says only that something a page watches may have changed; each page then reads
// every watch it holds with WatchNext, and a watch that ended is told by the words of an unknown token. What reaches every page is the same bare event whatever the watch, so that a
// page learns of another's watches that something happened and nothing more.
const EventGraphWatchChanged = "resource/graph-watch/changed"

// graphWatchWindows tells the window of an owner that a watch of its has something to read, which is the hub's nudge: it is the hub's callback for it (see
// [graphquery.Config.Nudge]). It knows the window that each owner took its watches from, which it is told when the owner takes one, and forgets it when the owner is retired. The hub
// calls it from a goroutine for each owner that has something to tell, so it is safe for concurrent use, and it holds no lock across the call that reaches the window.
type graphWatchWindows struct {
	mu      sync.Mutex
	windows map[string]application.Window
	// retired are the owners that were let go of, newest last, bounded as the hub's own list of them is: a call of theirs that was still running when they were retired is given no
	// window to be told through, as the hub gives it no watch.
	retired []string
	// All browser pages receive the same event. One timer merges all their nudges, including those from different owners.
	clock   graphquery.Clock
	timer   graphquery.Timer
	pending map[string]struct{}
	// taps are the watches that an arm of the data plane holds for its upstreams, under the principal of the window that reads them: their nudges are told to the arm, and no window is told
	// of them (see [GraphViewArm]).
	taps map[graphWatchTap]func(graphquery.Nudge)
}

// graphWatchTap names a watch of an owner.
type graphWatchTap struct{ owner, token string }

func newGraphWatchWindows(clock graphquery.Clock) *graphWatchWindows {
	return &graphWatchWindows{
		mu: sync.Mutex{}, windows: make(map[string]application.Window), retired: nil, clock: clock, timer: nil, pending: make(map[string]struct{}),
		taps: make(map[graphWatchTap]func(graphquery.Nudge)),
	}
}

// tap routes the nudges of the watch of an owner to tell, in place of its window, until the function it answers is called. The window's own watches are told to the window as they were: the
// owner is the window's, and the token is the arm's.
func (w *graphWatchWindows) tap(owner, token string, tell func(graphquery.Nudge)) func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.taps == nil {
		return func() {}
	}
	key := graphWatchTap{owner: owner, token: token}
	w.taps[key] = tell
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.taps, key)
	}
}

// remember notes the window that an owner took a watch from, which the nudges of its watches are told to. An owner that was retired is not given one.
func (w *graphWatchWindows) remember(principal invocation.Principal, window application.Window) {
	if window == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if owner := principal.Owner(); w.windows != nil && !slices.Contains(w.retired, owner) {
		w.windows[owner] = window
	}
}

// forget lets go of the window of an owner that was retired, and keeps it from being given another.
func (w *graphWatchWindows) forget(owner string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.windows, owner)
	delete(w.pending, owner)
	if !slices.Contains(w.retired, owner) {
		w.retired = append(w.retired, owner)
		if over := len(w.retired) - graphquery.MaxRetiredOwners; over > 0 {
			w.retired = slices.Delete(w.retired, 0, over)
		}
	}
}

// tell tells the window of an owner a nudge. An owner whose window is not known, or is gone, is told nothing.
func (w *graphWatchWindows) tell(owner string, nudge graphquery.Nudge) {
	w.mu.Lock()
	if tap := w.taps[graphWatchTap{owner: owner, token: nudge.Token}]; tap != nil {
		w.mu.Unlock()
		tap(nudge)
		return
	}
	window := w.windows[owner]
	if invocation.IsBrowserPage(window) {
		w.pending[owner] = struct{}{}
		if w.timer == nil {
			if w.clock == nil {
				w.timer = time.AfterFunc(graphquery.WatchInterval, w.broadcast)
			} else {
				w.timer = w.clock.AfterFunc(graphquery.WatchInterval, w.broadcast)
			}
		}
		w.mu.Unlock()
		return
	}
	w.mu.Unlock()
	if window != nil {
		emitTo(window, EventGraphWatchChanged, nudge)
	}
}

// broadcast sends one bare event through any still-live page in the batch. No timer runs between batches.
func (w *graphWatchWindows) broadcast() {
	w.mu.Lock()
	var page application.Window
	for owner := range w.pending {
		page = w.windows[owner]
		break
	}
	clear(w.pending)
	w.timer = nil
	w.mu.Unlock()
	if page != nil {
		emitTo(page, EventGraphWatchChanged, graphquery.Nudge{Token: "", Data: false, Recording: false, Record: false, Ended: ""})
	}
}

func (w *graphWatchWindows) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.windows, w.pending, w.taps = nil, nil, nil
}

// emitTo is the one way the host tells a window an event of its own, and the only place that knows how far a window can be addressed. A native window is told through its own: no other
// window, and no listener of the event bus, hears it. A page of a browser cannot be: Wails sends what a page emits to every page and every socket, the audit gateway's included, so what
// reaches a page by this is what every one of them hears. A caller whose event carries data a page may not share with another sends such a page nothing of the kind (see
// [graphWatchWindows]), or accepts that the server mode, which is a development mode, is where it is heard by all.
func emitTo(window application.Window, name string, data any) {
	if invocation.IsBrowserPage(window) {
		window.EmitEvent(name, data)
		return
	}
	window.DispatchWailsEvent(&application.CustomEvent{Name: name, Data: data, Sender: ""})
}

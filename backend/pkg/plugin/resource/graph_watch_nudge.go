package resource

import (
	"slices"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// EventGraphWatchChanged tells a window that a watch of its has something to read: the hub's [graphquery.Nudge], which carries the token of the watch, which of its parts have
// something (the changes, what Info says of the connection, what the host's record says of it) and, when the watch no longer exists, why. It carries no instant, no count, no
// resource and no population: whatever it says is nothing a window may not know, and the delta is read with [GraphQueryService.WatchNext], under the window's own principal and its
// reach of that moment.
//
// It is told to the window that holds the watch and to no other, as far as the host can address one window: a native window is told through its own, and the page of a browser, which
// Wails cannot address, hears it among every page, with a token that only the window that holds the watch can read anything with, since WatchNext refuses any other caller with the
// words of an unknown token.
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
}

func newGraphWatchWindows() *graphWatchWindows {
	return &graphWatchWindows{mu: sync.Mutex{}, windows: make(map[string]application.Window), retired: nil}
}

// remember notes the window that an owner took a watch from, which the nudges of its watches are told to. An owner that was retired is not given one.
func (w *graphWatchWindows) remember(principal invocation.Principal, window application.Window) {
	if window == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if owner := principal.Owner(); !slices.Contains(w.retired, owner) {
		w.windows[owner] = window
	}
}

// forget lets go of the window of an owner that was retired, and keeps it from being given another.
func (w *graphWatchWindows) forget(owner string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.windows, owner)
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
	window := w.windows[owner]
	w.mu.Unlock()
	switch {
	case window == nil:
	case isBrowserPage(window):
		// Wails' server mode has no window to address: an event reaches every page. The nudge holds nothing that another page could use or learn.
		window.EmitEvent(EventGraphWatchChanged, nudge)
	default:
		window.DispatchWailsEvent(&application.CustomEvent{Name: EventGraphWatchChanged, Data: nudge, Sender: ""})
	}
}

// isBrowserPage says that a window is the page of a browser: the window that Wails makes for each connection of a page's events socket names it by a client.
func isBrowserPage(window application.Window) bool {
	_, page := window.(interface{ ClientID() string })
	return page
}

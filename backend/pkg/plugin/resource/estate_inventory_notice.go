package resource

import (
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// estateInventoryNoticeInterval is the least time between two [EventEstateInventoryChanged] for one window. The first change of a burst starts the wait, and the one event that ends it
// stands for every change that came meanwhile.
const estateInventoryNoticeInterval = 250 * time.Millisecond

// estateInventoryNotices tells windows that the index of names they search changed, with [EventEstateInventoryChanged]. The search store tells it, by owner, when a listing lands or the
// entries of a connection go (see [observedSearchStore.inventoryChangedLocked]). It tells the window that serves the owner, once in an interval, and with nothing in the event: a window
// that shows results searches again ([ObservedResourceSearch.SearchObservedResources]) under its own principal and its own reach, so it learns nothing that it could not read before.
//
// A native window is told through its own, and no other window or listener of the event bus hears it. The page of a browser cannot be addressed: Wails sends what it emits to every page
// and every socket, so that page is sent the same bare event (see [emitTo]).
//
// It holds a timer only for an owner that has a change to tell. An inventory that changes nothing holds none and tells nothing, whatever the time. The zero value is ready to use.
type estateInventoryNotices struct {
	mu      sync.Mutex
	windows viewdata.Windows
	// waiting holds the timer of each owner whose window is to be told.
	waiting map[string]*time.Timer
	closed  bool
}

// setWindows installs the windows that the notices are told to. Native composition only.
func (n *estateInventoryNotices) setWindows(windows viewdata.Windows) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.windows = windows
}

// changed says that the index of the owner's window changed. It never waits and calls nothing but the timer, so the search store calls it under its own lock.
func (n *estateInventoryNotices) changed(owner string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || n.windows == nil {
		return
	}
	if _, waiting := n.waiting[owner]; waiting {
		return
	}
	if n.waiting == nil {
		n.waiting = make(map[string]*time.Timer)
	}
	// The timer cannot run tell before this returns: tell takes the lock first.
	n.waiting[owner] = time.AfterFunc(estateInventoryNoticeInterval, func() { n.tell(owner) })
}

// tell ends the wait of an owner. It tells the window that serves the owner now, and no other: an owner with no window is told nothing. The wait ends before the event is sent, so a change
// that comes while it is sent starts the next one.
func (n *estateInventoryNotices) tell(owner string) {
	n.mu.Lock()
	delete(n.waiting, owner)
	windows, closed := n.windows, n.closed
	n.mu.Unlock()
	if closed || windows == nil {
		return
	}
	window, err := windows.WindowOf(owner)
	if err != nil || window == nil {
		return
	}
	emitTo(window, EventEstateInventoryChanged, nil)
}

// close lets go of every wait. A change that comes after it is told to no window.
func (n *estateInventoryNotices) close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed = true
	for _, timer := range n.waiting {
		timer.Stop()
	}
	clear(n.waiting)
}

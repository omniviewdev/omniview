package resource

import (
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// The first change starts a batch. A new batch waits at least this long after the previous delivery finishes.
const estateInventoryNoticeInterval = 250 * time.Millisecond

// estateInventoryNotices tells each affected native window privately. Wails broadcasts a browser event to
// every page, so only one page in the batch emits. Neither event carries data; each window searches again
// under its own principal. The search store can enter this lock, never the reverse.
type estateInventoryNotices struct {
	mu        sync.Mutex
	windows   viewdata.Windows
	waiting   map[string]struct{}
	sending   map[string]struct{}
	timer     *time.Timer
	callbacks sync.WaitGroup
	closed    bool
}

func (n *estateInventoryNotices) setWindows(windows viewdata.Windows) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return false
	}
	if windows == nil {
		n.detachLocked()
		return false
	}
	n.windows = windows
	return true
}

// changed is called under the store lock. Neither lookup nor dispatch holds either lock.
func (n *estateInventoryNotices) changed(owner string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || n.windows == nil {
		return
	}
	if _, queued := n.waiting[owner]; queued {
		return
	}
	if n.waiting == nil {
		n.waiting = make(map[string]struct{})
	}
	n.waiting[owner] = struct{}{}
	if n.timer == nil {
		n.startLocked()
	}
}

func (n *estateInventoryNotices) startLocked() {
	n.callbacks.Add(1)
	n.timer = time.AfterFunc(estateInventoryNoticeInterval, n.tell)
}

// Keep the timer occupied through delivery. Changes during a slow lookup or dispatch join the next
// batch, and retirement can remove an owner from either batch while the lock is released.
func (n *estateInventoryNotices) tell() {
	defer n.callbacks.Done()
	n.mu.Lock()
	n.sending, n.waiting = n.waiting, n.sending
	windows := n.windows
	broadcast := false
	for owner := range n.sending {
		n.mu.Unlock()
		window, err := windows.WindowOf(owner)
		n.mu.Lock()
		if _, current := n.sending[owner]; !current || err != nil || window == nil {
			continue
		}
		if invocation.IsBrowserPage(window) {
			if broadcast {
				continue
			}
			broadcast = true
		}
		n.mu.Unlock()
		emitTo(window, EventEstateInventoryChanged, nil)
		n.mu.Lock()
	}
	clear(n.sending)
	n.timer = nil
	if len(n.waiting) > 0 {
		n.startLocked()
	}
	n.mu.Unlock()
}

func (n *estateInventoryNotices) stopLocked() {
	if n.timer != nil && n.timer.Stop() {
		n.timer = nil
		n.callbacks.Done()
	}
}

func (n *estateInventoryNotices) retire(owner string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.waiting, owner)
	delete(n.sending, owner)
	if len(n.waiting) == 0 {
		n.stopLocked()
	}
}

func (n *estateInventoryNotices) detachLocked() {
	n.windows = nil
	n.stopLocked()
	clear(n.waiting)
	clear(n.sending)
}

func (n *estateInventoryNotices) close() {
	n.mu.Lock()
	n.closed = true
	n.detachLocked()
	n.mu.Unlock()
	n.callbacks.Wait()
}

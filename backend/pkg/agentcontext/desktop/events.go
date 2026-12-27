package desktop

import (
	"fmt"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/agentcontext"
)

// TopicWants is the event that says that the windows are to send more or less of their pages, or nothing. A window
// that hears it sends its page again.
const TopicWants = "agentcontext:wants"

// Events tells the windows when they are to send their pages.
type Events struct {
	store *agentcontext.Store
	emit  func(topic, payload string)
	// mu keeps the events in the order of the levels that they say.
	mu sync.Mutex
}

// NewEvents makes what tells the windows through emit, which must not block or call the relay.
func NewEvents(store *agentcontext.Store, emit func(topic, payload string)) *Events {
	return &Events{store: store, emit: emit, mu: sync.Mutex{}}
}

// SetSharing takes the sharing level as the relay says it: the store holds what the level allows before it returns, and
// the windows are told when it is another. The relay says it under its own lock.
func (e *Events) SetSharing(level agentcontext.Sharing) {
	e.mu.Lock()
	defer e.mu.Unlock()
	before := e.store.Sharing()
	e.store.SetSharing(level)
	if now := e.store.Sharing(); now != before {
		e.toldLocked(now)
	}
}

// PageLoaded drops the record of a window whose page has loaded, and asks the windows for theirs: the host hears of a
// load in no order with the calls of the page, so what it drops can be of the page that is there, and a page sends its
// record only when it changes.
func (e *Events) PageLoaded(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.store.Unload(name)
	e.toldLocked(e.store.Sharing())
}

func (e *Events) toldLocked(level agentcontext.Sharing) {
	e.emit(TopicWants, fmt.Sprintf(`{"sharing":%q}`, level))
}

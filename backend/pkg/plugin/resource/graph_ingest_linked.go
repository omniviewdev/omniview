package resource

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// EventLinkedChanged tells the windows that read links that what a linked read of a connection rests on changed: the catalog that lends, the plan of what its types declare, or what is listed of
// them. A read that could not say asks again (LinkedChangedPayload). The watch of a resource's neighbourhood cannot tell this: its answer is the same while a type that the resource declares a
// relationship to, and has none, is being listed. The event names the connection and nothing else, to a native window alone: a page of a browser, and whoever hears what a page is told, gets it
// empty.
const EventLinkedChanged = "resource/linked/changed"

// LinkedChangedPayload names the connection of an [EventLinkedChanged].
type LinkedChangedPayload struct {
	// Both are empty in what a page of a browser is told: any connection may have changed.
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
}

// The first change starts a batch, which tells of each connection once. It decides when a window hears, and nothing of what it is answered.
const linkedNoticeInterval = 250 * time.Millisecond

// linkedNotices tells the windows that read links of the connections that changed. A change is noted under any lock, and told from a timer that holds none.
type linkedNotices struct {
	mu sync.Mutex
	// windows are those that read links, by their owner, until the realm retires it.
	windows map[string]application.Window
	waiting map[ingestConnectionKey]struct{}
	timer   *time.Timer
	closed  bool
}

// remember notes a window that read links, but one whose owner is retired.
func (n *linkedNotices) remember(owner string, window application.Window, retired func(string) bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || retired(owner) {
		return
	}
	if n.windows == nil {
		n.windows = make(map[string]application.Window)
	}
	n.windows[owner] = window
}

func (n *linkedNotices) forget(owner string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.windows, owner)
}

func (n *linkedNotices) changed(key ingestConnectionKey) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || len(n.windows) == 0 {
		return
	}
	if n.waiting == nil {
		n.waiting = make(map[ingestConnectionKey]struct{})
	}
	n.waiting[key] = struct{}{}
	if n.timer == nil {
		n.timer = time.AfterFunc(linkedNoticeInterval, n.tell)
	}
}

func (n *linkedNotices) tell() {
	n.mu.Lock()
	waiting := n.waiting
	n.waiting, n.timer = nil, nil
	windows := slices.Collect(maps.Values(n.windows))
	n.mu.Unlock()
	if len(waiting) == 0 {
		return
	}
	var page application.Window
	for _, window := range windows {
		if invocation.IsBrowserPage(window) {
			page = window
			continue
		}
		for key := range waiting {
			emitTo(window, EventLinkedChanged, LinkedChangedPayload{PluginID: key.pluginID, ConnectionID: key.connection})
		}
	}
	// A guard: only the person's own window reads links (see [PluginGraphService.Contribution]), which no page of a browser is, so none is remembered. What one page emits every page hears, so that
	// if one ever were, it is emitted once and names nothing.
	if page != nil {
		emitTo(page, EventLinkedChanged, LinkedChangedPayload{PluginID: "", ConnectionID: ""})
	}
}

func (n *linkedNotices) close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed = true
	n.waiting, n.windows = nil, nil
	if n.timer != nil {
		n.timer.Stop()
		n.timer = nil
	}
}

// readsLinks notes the window of a call that reads links, to be told when what such a read rests on changes.
func (g *GraphIngest) readsLinks(ctx context.Context, principal invocation.Principal) {
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	if g == nil || g.ctrl == nil || !ok {
		return
	}
	g.linked.remember(principal.Owner(), window, g.ctrl.sources.delivery.Retired)
}

// linkedChanged says that what a linked read of a connection rests on changed.
func (g *GraphIngest) linkedChanged(key ingestConnectionKey) {
	if g != nil {
		g.linked.changed(key)
	}
}

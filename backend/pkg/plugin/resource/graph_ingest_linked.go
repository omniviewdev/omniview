package resource

import "sync"

// EventLinkedChanged tells every window that what a linked read of a connection rests on changed: the plan of what its types declare, or what is listed of them. A read that could not say asks again
// (LinkedChangedPayload). The watch of a resource's neighbourhood cannot tell this: its answer is the same while a type that the resource declares a relationship to, and has none, is being listed.
// The event names the connection and nothing else: no type, no resource and nothing of either.
const EventLinkedChanged = "resource/linked/changed"

// LinkedChangedPayload names the connection of an [EventLinkedChanged].
type LinkedChangedPayload struct {
	PluginID     string `json:"pluginID"`
	ConnectionID string `json:"connectionID"`
}

// linkedNotices sends one [EventLinkedChanged] for each connection that changed since the last was sent for it. A change is noted under any lock, and sent from a goroutine that holds none and
// ends once nothing waits: the changes that are noted while it sends one are told together.
type linkedNotices struct {
	mu      sync.Mutex
	waiting map[ingestConnectionKey]struct{}
	sending bool
}

func (n *linkedNotices) changed(key ingestConnectionKey, emitter EventEmitter) {
	if emitter == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.waiting == nil {
		n.waiting = make(map[ingestConnectionKey]struct{})
	}
	n.waiting[key] = struct{}{}
	if !n.sending {
		n.sending = true
		go n.send(emitter)
	}
}

func (n *linkedNotices) send(emitter EventEmitter) {
	n.mu.Lock()
	for len(n.waiting) > 0 {
		var key ingestConnectionKey
		for key = range n.waiting {
			break
		}
		delete(n.waiting, key)
		n.mu.Unlock()
		emitter.Emit(EventLinkedChanged, LinkedChangedPayload{PluginID: key.pluginID, ConnectionID: key.connection})
		n.mu.Lock()
	}
	n.sending = false
	n.mu.Unlock()
}

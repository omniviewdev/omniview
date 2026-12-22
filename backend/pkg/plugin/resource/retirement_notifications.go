package resource

import "sync"

// catalogRetirements are the subscribers of the retirements of the action catalogs. A retirement is made under the
// lifecycle and plugin locks, so it is queued and told on its own goroutine, which holds no lock: a subscriber may call
// into the controller.
type catalogRetirements struct {
	mu        sync.Mutex
	next      uint64
	callbacks map[uint64]func(plugin, connection string)
	queue     routeRetirements
}

// OnCatalogRetired is native composition only. The callback is told each time the action evidence of a connection, or of
// every connection of a plugin (connection ""), is retired for cause: the plugin starts or stops, its transport fails, or
// a source is retired for a profile change, a rebinding, a removal or a stop. A registry invalidation by a catalog read is
// none of these. Retirements are told one at a time and in order. A signal does not say that the route can be read: the
// transaction that changes a profile holds it until the change is published. The answer ends the subscription; a callback
// that is already being told may still run after it.
func (c *controller) OnCatalogRetired(callback func(plugin, connection string)) func() {
	subscribers := &c.catalogRetired
	subscribers.mu.Lock()
	defer subscribers.mu.Unlock()
	subscribers.next++
	id := subscribers.next
	if subscribers.callbacks == nil {
		subscribers.callbacks = make(map[uint64]func(string, string))
	}
	subscribers.callbacks[id] = callback
	return func() {
		subscribers.mu.Lock()
		defer subscribers.mu.Unlock()
		delete(subscribers.callbacks, id)
	}
}

// queueCatalogRetirement may be called under any controller lock.
func (c *controller) queueCatalogRetirement(pluginID, connection string) {
	c.catalogRetired.mu.Lock()
	subscribed := len(c.catalogRetired.callbacks) != 0
	c.catalogRetired.mu.Unlock()
	if subscribed {
		c.catalogRetired.queue.tell(authorityConnection{pluginID, connection}, c.tellCatalogRetired)
	}
}

func (c *controller) tellCatalogRetired(pluginID, connection string) {
	c.catalogRetired.mu.Lock()
	callbacks := make([]func(string, string), 0, len(c.catalogRetired.callbacks))
	for _, callback := range c.catalogRetired.callbacks {
		callbacks = append(callbacks, callback)
	}
	c.catalogRetired.mu.Unlock()
	for _, callback := range callbacks {
		callback(pluginID, connection)
	}
}

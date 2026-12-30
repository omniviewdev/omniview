package resource

import (
	"context"
	"sync"
)

// catalogRetirementBacklog bounds the signals that wait for one subscriber.
const catalogRetirementBacklog = 64

// catalogRetirements are the subscribers of the retirements of the action catalogs. A retirement is made under the
// lifecycle and plugin locks, so it is queued, for each subscriber apart, and told on that subscriber's own goroutine,
// which holds no lock: a subscriber may call into the controller, and one that does not return holds up no other.
type catalogRetirements struct {
	mu          sync.Mutex
	closed      bool
	subscribers map[*catalogSubscriber]struct{}
	// delivering counts the goroutines that deliver. It grows only while a subscriber is in subscribers, so once close
	// has emptied that it only falls, and the delivery that takes it to none closes joined, which close made.
	delivering int
	joined     chan struct{}
}

// catalogSubscriber is guarded by the mutex of its catalogRetirements.
type catalogSubscriber struct {
	callback func(plugin, connection string)
	// pending holds at most catalogRetirementBacklog signals. The zero route stands for all of them.
	pending []authorityConnection
	running bool
}

// OnCatalogRetired is native composition only. The callback is told each time the action evidence of a connection, or of
// every connection of a plugin (connection ""), is retired for cause: the plugin starts or stops, its transport fails, or
// a source is retired for a profile change, a rebinding, a removal or a stop. A registry invalidation by a catalog read is
// none of these.
//
// A subscriber is told of what retires after it subscribed, one signal at a time and in order. One that falls
// catalogRetirementBacklog signals behind has them replaced by a single signal that names no plugin and no connection:
// everything may have changed. A callback that panics is logged and told the next signal. The answer ends the
// subscription; a callback that is already running finishes. Shutdown ends every subscription.
//
// A signal says that what was read is stale, not that the route can be read now: a profile change holds its routes until it
// is published, and the signal of a plugin's start is told before its provider is published. So a read after a signal that
// fails UNAVAILABLE or RESET_REQUIRED is not final: a reader keeps its mark on the route and reads again on the next
// inventory change (OnInventoryChange).
func (c *controller) OnCatalogRetired(callback func(plugin, connection string)) func() {
	r := &c.catalogRetired
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return func() {}
	}
	if r.subscribers == nil {
		r.subscribers = make(map[*catalogSubscriber]struct{})
	}
	subscriber := &catalogSubscriber{callback: callback, pending: nil, running: false}
	r.subscribers[subscriber] = struct{}{}
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		subscriber.pending = nil
		delete(r.subscribers, subscriber)
	}
}

// queueCatalogRetirement may be called under any controller lock.
func (c *controller) queueCatalogRetirement(pluginID, connection string) {
	r := &c.catalogRetired
	route := authorityConnection{pluginID, connection}
	everything := authorityConnection{plugin: "", connection: ""}
	r.mu.Lock()
	defer r.mu.Unlock()
	for subscriber := range r.subscribers {
		switch {
		case len(subscriber.pending) == 1 && subscriber.pending[0] == everything:
			// The waiting signal covers this one.
		case len(subscriber.pending) == catalogRetirementBacklog:
			subscriber.pending = append(subscriber.pending[:0], everything)
		default:
			subscriber.pending = append(subscriber.pending, route)
		}
		if !subscriber.running {
			subscriber.running = true
			r.delivering++
			go c.deliverCatalogRetirements(subscriber)
		}
	}
}

func (c *controller) deliverCatalogRetirements(subscriber *catalogSubscriber) {
	r := &c.catalogRetired
	for {
		r.mu.Lock()
		if len(subscriber.pending) == 0 {
			subscriber.running = false
			r.delivering--
			if r.delivering == 0 && r.joined != nil {
				close(r.joined)
			}
			r.mu.Unlock()
			return
		}
		next := subscriber.pending[0]
		subscriber.pending = subscriber.pending[1:]
		r.mu.Unlock()
		c.tellCatalogRetired(subscriber.callback, next)
	}
}

func (c *controller) tellCatalogRetired(callback func(plugin, connection string), route authorityConnection) {
	defer func() {
		// What it panicked with may hold anything, so none of it is logged.
		if recover() != nil {
			c.logger.Errorw(context.Background(), "catalog retirement subscriber panicked", "pluginID", route.plugin)
		}
	}()
	callback(route.plugin, route.connection)
}

// close ends every subscription, drops what waits, and returns when the callbacks that are running have returned, or ctx
// has ended: a subscriber that does not return may not hold the shutdown.
func (r *catalogRetirements) close(ctx context.Context) {
	r.mu.Lock()
	r.closed = true
	for subscriber := range r.subscribers {
		subscriber.pending = nil
	}
	r.subscribers = nil
	if r.joined == nil {
		r.joined = make(chan struct{})
		if r.delivering == 0 {
			close(r.joined)
		}
	}
	joined := r.joined
	r.mu.Unlock()
	select {
	case <-joined:
	case <-ctx.Done():
	}
}

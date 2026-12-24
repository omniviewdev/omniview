package settings

import (
	"context"
	"sync"

	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

// PluginChangeHandler reacts to a committed change of one plugin's settings. Delivery follows
// pkgsettings.Notifier: the handler sees only the settings it subscribed to, one call at a time per plugin
// and in order, with changes that arrive close together folded into one set. The context ends when the
// subscription is cancelled or the plugin stops, and no call starts after the plugin stopped.
type PluginChangeHandler func(ctx context.Context, pluginID string, set pkgsettings.ChangeSet)

// Reactive lets host subsystems react to plugin settings changes without a restart and without a reload of
// anything the change does not concern. Changes come from commits the host made on a running plugin; the values
// handed to a plugin when it starts are a baseline, not a change. The sets hold real values: never log them.
type Reactive interface {
	// Subscribe calls fn for the changes of the settings the matcher accepts. An empty pluginID subscribes to
	// every plugin, including the ones that start later. The returned function cancels without waiting.
	Subscribe(pluginID string, match pkgsettings.Matcher, fn PluginChangeHandler) (cancel func())
	// SubscribeEffect calls fn for the changes of the settings that declare the effect (pkgsettings.Setting.Effects),
	// of every plugin. A plugin that declares nothing is never called.
	SubscribeEffect(effect pkgsettings.Effect, fn PluginChangeHandler) (cancel func())
}

type reaction struct {
	plugin  string
	match   func(pluginID string) pkgsettings.Matcher
	fn      PluginChangeHandler
	cancels map[string]func() // by plugin ID
}

// reactor holds the live subscriptions, and for each running plugin the values last in effect and the values subscribers were
// last told. Its zero value is ready.
//
// A plugin is live from its baseline until it stops. Each live plugin has a generation: a commit that began under one
// generation records and publishes nothing under another, so the change of a plugin that has stopped never reaches the
// subscribers of its next run. What is published is the difference between what is in effect and what subscribers last saw,
// worked out under one lock together with the hand-over, so commits that come back in any order still end on the value in effect.
type reactor struct {
	mu        sync.Mutex
	live      map[string]uint64
	values    map[string]map[string]any
	published map[string]map[string]any
	notifiers map[string]*pkgsettings.Notifier
	reactions map[uint64]*reaction
	next      uint64
	last      uint64
}

// attachLocked subscribes one reaction on the notifier of one plugin.
func (r *reactor) attachLocked(n *pkgsettings.Notifier, pluginID string, re *reaction) {
	if re.plugin != "" && re.plugin != pluginID {
		return
	}
	cancel := n.Subscribe(re.match(pluginID), func(ctx context.Context, set pkgsettings.ChangeSet) {
		re.fn(ctx, pluginID, set)
	})
	if re.cancels == nil {
		re.cancels = make(map[string]func())
	}
	re.cancels[pluginID] = cancel
}

// notifierLocked is the notifier of a live plugin, made when first needed. A plugin that is not live has none.
func (r *reactor) notifierLocked(pluginID string) *pkgsettings.Notifier {
	if n, ok := r.notifiers[pluginID]; ok {
		return n
	}
	if _, live := r.live[pluginID]; !live {
		return nil
	}
	if r.notifiers == nil {
		r.notifiers = make(map[string]*pkgsettings.Notifier)
	}
	n := pkgsettings.NewNotifier(pkgsettings.NotifierOptions{Debounce: 0, MaxDelay: 0, Logger: nil})
	r.notifiers[pluginID] = n
	for _, re := range r.reactions {
		r.attachLocked(n, pluginID, re)
	}
	return n
}

func (r *reactor) subscribe(plugin string, match func(string) pkgsettings.Matcher, fn PluginChangeHandler) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reactions == nil {
		r.reactions = make(map[uint64]*reaction)
	}
	r.next++
	id := r.next
	re := &reaction{plugin: plugin, match: match, fn: fn, cancels: nil}
	r.reactions[id] = re
	for pluginID, n := range r.notifiers {
		r.attachLocked(n, pluginID, re)
	}
	return func() {
		r.mu.Lock()
		delete(r.reactions, id)
		cancels := re.cancels
		re.cancels = nil
		r.mu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
	}
}

// baseline starts a generation of a plugin with the values it holds, which tell nobody, and answers the generation.
func (r *reactor) baseline(pluginID string, values map[string]any) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live == nil {
		r.live = make(map[string]uint64)
		r.values = make(map[string]map[string]any)
		r.published = make(map[string]map[string]any)
	}
	r.last++
	r.live[pluginID] = r.last
	r.values[pluginID] = cloneValues(values)
	r.published[pluginID] = cloneValues(values)
	return r.last
}

// generation is the generation a plugin runs under now, or zero when it does not run.
func (r *reactor) generation(pluginID string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.live[pluginID]
}

// record notes the values a commit of the generation persisted as the values in effect.
func (r *reactor) record(pluginID string, generation uint64, normalized map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if generation == 0 || r.live[pluginID] != generation {
		return
	}
	for id, value := range normalized {
		r.values[pluginID][id] = pkgsettings.CloneValue(value)
	}
}

// publish tells the subscribers of the generation what moved since they were last told. The hand-over never waits for a
// handler, so it is made under the lock: publishes of one plugin cannot overtake each other.
func (r *reactor) publish(pluginID string, generation uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if generation == 0 || r.live[pluginID] != generation {
		return
	}
	moved := pkgsettings.DiffValues(r.published[pluginID], r.values[pluginID])
	if moved.Len() == 0 {
		return
	}
	for _, id := range moved.Keys() {
		r.published[pluginID][id] = pkgsettings.CloneValue(r.values[pluginID][id])
	}
	if n := r.notifierLocked(pluginID); n != nil {
		n.Publish(moved)
	}
}

func cloneValues(values map[string]any) map[string]any {
	cloned := make(map[string]any, len(values))
	for id, value := range values {
		cloned[id] = pkgsettings.CloneValue(value)
	}
	return cloned
}

// retire ends the generation of a plugin that stopped, and with it the subscriptions: it waits for the running handlers to
// return, after their contexts end, so a handler blocked on the plugin is released.
func (r *reactor) retire(pluginID string) {
	r.mu.Lock()
	n := r.notifiers[pluginID]
	delete(r.notifiers, pluginID)
	delete(r.live, pluginID)
	delete(r.values, pluginID)
	delete(r.published, pluginID)
	for _, re := range r.reactions {
		delete(re.cancels, pluginID)
	}
	r.mu.Unlock()
	if n != nil {
		n.Close()
	}
}

// Subscribe implements Reactive.
func (c *controller) Subscribe(pluginID string, match pkgsettings.Matcher, fn PluginChangeHandler) func() {
	return c.react.subscribe(pluginID, func(string) pkgsettings.Matcher { return match }, fn)
}

// SubscribeEffect implements Reactive.
func (c *controller) SubscribeEffect(effect pkgsettings.Effect, fn PluginChangeHandler) func() {
	return c.react.subscribe("", func(pluginID string) pkgsettings.Matcher {
		return func(id string) bool { return c.declares(pluginID, id, effect) }
	}, fn)
}

// declares reports whether the plugin's schema gives the setting the effect.
func (c *controller) declares(pluginID, id string, effect pkgsettings.Effect) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, declared := range c.schemaCache[pluginID][id].Effects {
		if declared == effect {
			return true
		}
	}
	return false
}

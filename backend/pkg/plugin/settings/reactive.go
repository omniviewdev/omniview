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

// reactor holds the live subscriptions and the values last in effect per plugin. Its zero value is ready.
type reactor struct {
	mu        sync.Mutex
	values    map[string]map[string]any
	notifiers map[string]*pkgsettings.Notifier
	reactions map[uint64]*reaction
	next      uint64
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

func (r *reactor) notifierLocked(pluginID string) *pkgsettings.Notifier {
	if n, ok := r.notifiers[pluginID]; ok {
		return n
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

// record diffs the values a commit persisted against the ones last in effect, and remembers them.
func (r *reactor) record(pluginID string, normalized map[string]any) pkgsettings.ChangeSet {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.values == nil {
		r.values = make(map[string]map[string]any)
	}
	known := r.values[pluginID]
	if known == nil {
		known = make(map[string]any, len(normalized))
		r.values[pluginID] = known
	}
	moved := pkgsettings.DiffValues(known, normalized)
	for id, value := range normalized {
		known[id] = pkgsettings.CloneValue(value)
	}
	return moved
}

// baseline sets the values in effect for a plugin that just started, telling nobody.
func (r *reactor) baseline(pluginID string, values map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.values == nil {
		r.values = make(map[string]map[string]any)
	}
	known := make(map[string]any, len(values))
	for id, value := range values {
		known[id] = pkgsettings.CloneValue(value)
	}
	r.values[pluginID] = known
}

func (r *reactor) publish(pluginID string, set pkgsettings.ChangeSet) {
	if set.Len() == 0 {
		return
	}
	r.mu.Lock()
	n := r.notifierLocked(pluginID)
	r.mu.Unlock()
	n.Publish(set)
}

// retire ends the subscriptions of a plugin that stopped and waits for its running handlers to return. The
// handlers' contexts end first, so a handler blocked on the plugin is released.
func (r *reactor) retire(pluginID string, forgetValues bool) {
	r.mu.Lock()
	n := r.notifiers[pluginID]
	delete(r.notifiers, pluginID)
	for _, re := range r.reactions {
		delete(re.cancels, pluginID)
	}
	if forgetValues {
		delete(r.values, pluginID)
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

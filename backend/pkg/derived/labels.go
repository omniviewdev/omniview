package derived

import resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

// What the engine holds of a resource that a window shows, for the host's own reading of it. A value of a label leaves the
// engine for the host's Go alone: a condition is answered yes or no of it, and a column of a list is told the value only
// where the rule of what may be said of a label admits it.

// watcher is one caller that is told when what is held of a key may have changed.
type watcher struct{ changed func() }

// Held is what the engine holds of a resource.
type Held struct {
	Provider, Authority, Type string
	// Incarnation is empty for a resource whose source claims none.
	Incarnation, Name, Version string
	// Scope and Labels are the member's own: they are read and never written.
	Scope     []resourcev2.ScopeEntry
	Labels    map[string]string
	HasLabels bool
	// Facts are the derived facts of the object, nil where it has none.
	Facts *FactSet
}

// Held is what a session holds of the resource at key now; false while none does, also where the last values are kept
// for a watched key: a read that was refused or closed is answered from by no one.
func (e *Engine) Held(key string) (Held, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	n := e.entities[key]
	if n == nil || len(n.holders) == 0 {
		var none Held
		return none, false
	}
	return Held{
		Provider: n.provider, Authority: n.authority, Type: n.typ, Incarnation: n.uid, Name: n.name, Version: n.version,
		Scope: n.scope, Labels: n.labels, HasLabels: n.hasLabels, Facts: n.facts,
	}, true
}

// Watch tells changed, on a goroutine of its own, each time what Held says of the resource at key may have changed: it
// appeared, went, stopped or started being held, was relabelled, renamed or replaced by another object, or its facts changed. The release it returns ends the watch.
func (e *Engine) Watch(key string, changed func()) func() {
	watch := &watcher{changed: changed}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.watches == nil {
		e.watches = map[string]map[*watcher]struct{}{}
	}
	if e.watches[key] == nil {
		e.watches[key] = map[*watcher]struct{}{}
	}
	e.watches[key][watch] = struct{}{}
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.watches[key], watch)
		if len(e.watches[key]) == 0 {
			delete(e.watches, key)
		}
	}
}

// changedAt notes that what is held of key changed, for those that watch it. The lock is held.
func (e *Engine) changedAt(key string) {
	for watch := range e.watches[key] {
		e.told = append(e.told, watch.changed)
	}
}

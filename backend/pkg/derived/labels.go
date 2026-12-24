package derived

// The labels of a resource that a window shows, for the host's own tests of them. A value of a label leaves the engine for
// the host's Go alone, which answers yes or no of it.

// labelWatch is one caller that is told when the labels of a key may have changed.
type labelWatch struct{ changed func() }

// Held is what the engine holds of a resource that says whose it is, and its labels.
type Held struct {
	Provider, Authority, Type string
	// Labels is the member's own map: it is read and never written.
	Labels map[string]string
}

// Labels are the labels held of the resource at key; false while the engine holds none of it.
func (e *Engine) Labels(key string) (Held, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	n := e.entities[key]
	if n == nil || !n.hasLabels {
		return Held{Provider: "", Authority: "", Type: "", Labels: nil}, false
	}
	return Held{Provider: n.provider, Authority: n.authority, Type: n.typ, Labels: n.labels}, true
}

// WatchLabels tells changed, on a goroutine of its own, each time the labels of the resource at key may have changed:
// it appeared, went, or was relabelled. The release it returns ends the watch.
func (e *Engine) WatchLabels(key string, changed func()) func() {
	watch := &labelWatch{changed: changed}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.labelWatches == nil {
		e.labelWatches = map[string]map[*labelWatch]struct{}{}
	}
	if e.labelWatches[key] == nil {
		e.labelWatches[key] = map[*labelWatch]struct{}{}
	}
	e.labelWatches[key][watch] = struct{}{}
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.labelWatches[key], watch)
		if len(e.labelWatches[key]) == 0 {
			delete(e.labelWatches, key)
		}
	}
}

// relabelled notes that the labels of key changed, for those that watch it. The lock is held.
func (e *Engine) relabelled(key string) {
	for watch := range e.labelWatches[key] {
		e.labelTold = append(e.labelTold, watch.changed)
	}
}

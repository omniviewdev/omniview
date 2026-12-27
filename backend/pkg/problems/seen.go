package problems

import (
	"errors"
	"slices"
	"time"
)

// ErrChanged says a problem no longer says what a person was asked about, so nothing was done.
var ErrChanged = errors.New("the problem is no longer what was asked about")

// Seen is one problem as a person is asked about it: what it says, and that its connection has not been removed since.
type Seen struct {
	// Record is the record as it was shown.
	Record *Record

	fingerprint string
	removals    uint64
	// links are what was linked as it was seen: what was under it then, and why.
	links []*linkSet
}

// removed counts the removals of what a record is about. mu is held.
func (r *Registry) removed(of *Record) uint64 {
	plugin, connection := ownerOf(of, of.Source)
	return r.gone[removal{plugin, connection}] + r.gone[removal{plugin, ""}]
}

// ownerOf is the plugin and the connection that a record is of.
func ownerOf(of *Record, source Source) (string, string) {
	plugin, connection := of.Subject.Plugin, of.Subject.Connection
	if plugin == "" {
		plugin = source.Plugin
	}
	if connection == "" {
		connection = source.Connection
	}
	return plugin, connection
}

type removal struct{ plugin, connection string }

// Seen takes one record as it is now, or false for none.
func (r *Registry) Seen(source Source, key string) (Seen, bool) {
	// What has come due is settled first.
	r.Snapshot()
	r.mu.Lock()
	defer r.mu.Unlock()
	it := r.sources[source][key]
	if it == nil || it.shown == nil {
		return Seen{}, false //nolint:exhaustruct // Of no problem.
	}
	return Seen{Record: it.shown, fingerprint: it.marks.shown, removals: r.removed(it.shown), links: r.linked}, true
}

// holds says why what was seen is not what holds, or nil. mu is held.
func (r *Registry) holds(seen Seen) error {
	it := r.sources[seen.Record.Source][seen.Record.Key]
	switch {
	case it == nil:
		return ErrNoRecord
	case it.marks.shown != seen.fingerprint || r.removed(seen.Record) != seen.removals:
		return ErrChanged
	}
	return nil
}

// Keys are the keys that the list holds of a source, those that cool down among them, and those that left with a clear
// that proves nothing yet: a source that says one of those gone takes it back.
func (r *Registry) Keys(source Source) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := make([]string, 0, len(r.sources[source]))
	for key := range r.sources[source] {
		keys = append(keys, key)
	}
	for id := range r.held {
		if id.source == source {
			keys = append(keys, id.key)
		}
	}
	slices.Sort(keys)
	return keys
}

// ForgetPlugin drops the snoozes of what was about a plugin that was uninstalled.
func (r *Registry) ForgetPlugin(plugin string) error {
	return r.forget(removal{plugin, ""}, func(held snooze) bool { return held.plugin == plugin })
}

// forget drops the snoozes that are of what was removed, and counts the removal.
func (r *Registry) forget(of removal, matches func(snooze) bool) error {
	return r.mutate(func(time.Time) bool {
		r.gone[of]++
		r.forgetResolved(of)
		r.unlink(of)
		for id, held := range r.snoozes {
			if matches(held) {
				r.drop(id)
			}
		}
		return true
	})
}

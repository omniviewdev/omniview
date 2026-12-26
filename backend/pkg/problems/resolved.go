package problems

import (
	"cmp"
	"slices"
	"time"
)

// The bounds of what has resolved.
const (
	maxResolved  = 2000
	resolvedKept = 7 * 24 * time.Hour
)

// activitySource is a window's word that it cannot see the activity service: nothing broke that could heal.
const activitySource = "window:activity"

// Resolved is one problem that cooled out of the list, however often it did. It is kept in memory alone, and is never
// changed once listed.
type Resolved struct {
	// Record is the record as the list last showed it.
	Record *Record
	// FirstSeen is the earliest it was seen, and At when its source last stopped saying it.
	FirstSeen, At time.Time
	// After is zero where At is when it resolved. Where the connection was not read meanwhile, it resolved after After,
	// when it was last seen open, and At at the latest.
	After time.Time
	// ListedAt is when the entry came to be listed, which is its cooldown after At.
	ListedAt time.Time
	// Times is how often it opened, and Open how long it was in the list and said, all times together.
	Times int
	Open  time.Duration
	// OpenUnknown says that part of the time it was open was not read: Open is zero, not a sum with that in it.
	OpenUnknown bool
}

// proof says whether anyone saw that a record which cools down is no longer true.
type proof uint8

const (
	// presumed is of a source that stops saying a record only where it saw that: it says nothing more.
	presumed proof = iota
	unproven
	proven
)

// Unproven tells which of the records of source that cool down nobody has seen to be well: they leave the list as the
// others do, and are not listed as resolved. The others of source that cool down are proved, and stay so. A source says
// this after each publication, where it can stop saying a record without having seen it to be well.
func (r *Registry) Unproven(source Source, keys []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	doubted := make(map[string]bool, len(keys))
	for _, key := range keys {
		doubted[key] = true
	}
	for key, it := range r.sources[source] {
		switch {
		case it.coolUntil.IsZero() || it.proof == proven:
		case doubted[key]:
			it.proof = unproven
		default:
			it.proof = proven
		}
	}
}

// Resolved are what came to be listed at since or later, the latest resolved first, and the revision of the list that they are of.
// A record that is in the list again is not among them, nor after it left otherwise than by resolving again. A change of them is a change of the list: subscribers hear of
// it.
func (r *Registry) Resolved(since time.Time) ([]*Resolved, uint64) {
	r.settleDue()
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*Resolved
	for id, entry := range r.resolved {
		if !r.reopened[id] && !entry.ListedAt.Before(since) {
			out = append(out, entry)
		}
	}
	slices.SortFunc(out, func(a, b *Resolved) int {
		return cmp.Or(b.At.Compare(a.At), compareSources(a.Record.Source, b.Record.Source), cmp.Compare(a.Record.Key, b.Record.Key))
	})
	return out, r.revision
}

// resolve keeps that one record has cooled out. It is called for nothing that leaves otherwise. mu is held.
func (r *Registry) resolve(id identity, now time.Time) {
	it := r.sources[id.source][id.key]
	// A connection that nobody saw well yet may still be seen so: its row has left, its connection has not answered.
	awaited := it.proof == unproven && id.source.Name == connectionsName
	switch {
	// Not one that nobody saw well, or that the list never showed.
	case it.shown == nil || it.proof == unproven && !awaited || id.source.Name == activitySource:
	case !it.blind && !awaited:
		r.keepResolved(id, it, now)
	// One whose clear proves nothing yet waits for what does.
	default:
		it.blind = true
		r.held[id] = it
	}
}

// keepResolved lists one that resolved, unless its connection or plugin was removed since. mu is held.
func (r *Registry) keepResolved(id identity, it *item, now time.Time) {
	if it.removals != r.removed(it.shown) {
		return
	}
	// A sentence that came shortly before the problem went may be of what mended it: the one that stood longer is kept.
	record := it.shown
	if it.stoodFor > it.clearedAt.Sub(it.titledAt) {
		said := *record
		said.Title = it.stood
		record = &said
	}
	entry := &Resolved{
		Record: record, FirstSeen: it.first, At: it.clearedAt, After: it.after, ListedAt: now,
		Times: max(it.opens, it.shown.Count), Open: it.open, OpenUnknown: it.openUnknown,
	}
	if before := r.resolved[id]; before != nil {
		entry.Times = max(before.Times+it.opens, it.shown.Count)
		entry.Open += before.Open
		entry.OpenUnknown = entry.OpenUnknown || before.OpenUnknown
		if before.FirstSeen.Before(entry.FirstSeen) {
			entry.FirstSeen = before.FirstSeen
		}
	}
	if entry.OpenUnknown {
		entry.Open = 0
	}
	r.resolved[id] = entry
	delete(r.reopened, id)
}

// trimResolved drops what is too old, and what there is no room for: the room is shared as that of the list is, and of
// a source over its share the oldest go. mu is held.
func (r *Registry) trimResolved(now time.Time) {
	held := map[Source][]identity{}
	for id, it := range r.held {
		if !it.clearedAt.Add(resolvedKept).After(now) {
			delete(r.held, id)
		}
	}
	// The room of those that wait is shared as that of the list is, and of a source over its share the oldest go.
	if len(r.held) > r.past {
		for id := range r.held {
			held[id.source] = append(held[id.source], id)
		}
		for source, share := range divided(held, r.past) {
			slices.SortFunc(held[source], func(a, b identity) int {
				return cmp.Or(r.held[b].clearedAt.Compare(r.held[a].clearedAt), cmp.Compare(a.key, b.key))
			})
			for _, id := range held[source][share:] {
				delete(r.held, id)
			}
		}
	}
	for id, entry := range r.resolved {
		if !entry.At.Add(resolvedKept).After(now) {
			delete(r.resolved, id)
			delete(r.reopened, id)
			r.changed = true
		}
	}
	if len(r.resolved) <= r.past {
		return
	}
	of := map[Source][]*Resolved{}
	for id, entry := range r.resolved {
		of[id.source] = append(of[id.source], entry)
	}
	for source, share := range divided(of, r.past) {
		entries := of[source]
		slices.SortFunc(entries, func(a, b *Resolved) int {
			return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.Record.Key, b.Record.Key))
		})
		for _, entry := range entries[share:] {
			delete(r.resolved, identity{source, entry.Record.Key})
			delete(r.reopened, identity{source, entry.Record.Key})
			r.changed = true
		}
	}
}

// HasResolved says that a record that serves answers has resolved since since. serves is asked with no lock held.
func (r *Registry) HasResolved(since time.Time, serves func(*Record) bool) bool {
	entries, _ := r.Resolved(since)
	return slices.ContainsFunc(entries, func(entry *Resolved) bool { return serves(entry.Record) })
}

// HasGaps says that [Registry.Gaps] of since has a connection that was read and then was not.
func (r *Registry) HasGaps(since time.Time) bool {
	r.settleDue()
	r.mu.Lock()
	defer r.mu.Unlock()
	for of, w := range r.watches {
		for _, g := range w.gaps {
			if of.ID != "" && g.Why != NotStarted && (g.To.IsZero() || !g.To.Before(since)) {
				return true
			}
		}
	}
	return false
}

// forgetResolved drops what had resolved, and the gaps, a connection that was removed, or with no connection of a plugin. mu is held.
func (r *Registry) forgetResolved(of removal) {
	for one := range r.watches {
		if one.ID != "" && one.Plugin == of.plugin && (of.connection == "" || one.ID == of.connection) {
			delete(r.watches, one)
			r.changed = true
		}
	}
	for id, it := range r.held {
		plugin, connection := ownerOf(&it.said, id.source)
		if plugin == of.plugin && (of.connection == "" || connection == of.connection) {
			delete(r.held, id)
		}
	}
	for id, entry := range r.resolved {
		plugin, connection := ownerOf(entry.Record, id.source)
		if plugin == of.plugin && (of.connection == "" || connection == of.connection) {
			delete(r.resolved, id)
			delete(r.reopened, id)
			r.changed = true
		}
	}
}

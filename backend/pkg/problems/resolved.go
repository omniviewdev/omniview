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
	// under is what it stood under as it left the list, or nil.
	under *stoodUnder
}

// stoodUnder is what one that resolved stood under: a cause that is a record, which its source last said at since, or a
// thing.
type stoodUnder struct {
	cause identity
	since time.Time
	// part says that the cause is an owner: a cause that is none goes before it.
	part  bool
	thing *Thing
}

// noteUnder notes on each record that leaves now what it stood under as it left: a cause that clears or leaves with it,
// or a thing that several named. mu is held.
func (r *Registry) noteUnder(now time.Time) {
	var due map[identity]*item
	for id, until := range r.cooling {
		if until.After(now) {
			continue
		}
		if due == nil {
			due = map[identity]*item{}
		}
		due[id] = r.sources[id.source][id.key]
		due[id].stoodUnder = nil
	}
	if due == nil {
		return
	}
	r.noteCauses(due)
	r.noteThings(due)
}

// noteCauses notes on the records that leave the causes among the records that clear. mu is held.
func (r *Registry) noteCauses(due map[identity]*item) {
	for cause, links := range r.heading {
		if _, clearing := r.cooling[cause]; !clearing {
			continue
		}
		since := r.sources[cause.source][cause.key].clearedAt
		for _, link := range links {
			if one := due[link.to]; one != nil && (one.stoodUnder == nil || one.stoodUnder.part && !link.part) {
				one.stoodUnder = &stoodUnder{cause: cause, since: since, part: link.part, thing: nil}
			}
		}
	}
}

// noteThings notes on the records that leave under no record the thing that several named. mu is held.
func (r *Registry) noteThings(due map[identity]*item) {
	for _, set := range r.linked {
		for i := range set.links {
			link := &set.links[i]
			if !link.from.isThing() || link.weak || !link.shared {
				continue
			}
			if one := due[link.to]; one != nil && one.stoodUnder == nil {
				one.stoodUnder = &stoodUnder{cause: identity{}, since: time.Time{}, part: false, thing: link.from.thing} //nolint:exhaustruct // Of no record.
			}
		}
	}
}

// ResolvedGroup is one line of what resolved: a problem, or a cause with those that resolved under it.
type ResolvedGroup struct {
	*Resolved
	// Under is how many resolved under it.
	Under int
	// Thing is set for a line of a cause that is no record.
	Thing *Thing
}

// Grouped puts together what resolved with its cause, of the entries that a caller sees: the lines are in the order of
// the entries, and where the cause is none of them, or is a thing that sees does not say, each is its own.
func Grouped(entries []*Resolved, sees func(*Record) bool) []ResolvedGroup {
	tops := topsOf(entries)
	under := map[*Resolved]int{}
	things := map[Thing][]*Resolved{}
	for i, entry := range entries {
		top := tops[i]
		if top != entry {
			under[top]++
		}
		if top.under != nil && top.under.thing != nil {
			things[*top.under.thing] = append(things[*top.under.thing], entry)
		}
	}
	lines, taken := thingLines(things, sees)
	out := make([]ResolvedGroup, 0, len(entries))
	for i, entry := range entries {
		if line, ok := lines[entry]; ok {
			out = append(out, line)
			continue
		}
		if taken[entry] || tops[i] != entry {
			continue
		}
		out = append(out, ResolvedGroup{Resolved: entry, Under: under[entry], Thing: nil})
	}
	return out
}

// topsOf is, for each entry, the entry of the cause that it is a line with: itself where there is none.
func topsOf(entries []*Resolved) []*Resolved {
	byID := make(map[identity]*Resolved, len(entries))
	for _, entry := range entries {
		byID[identity{entry.Record.Source, entry.Record.Key}] = entry
	}
	// under is the entry of the cause that was clearing as this one left.
	under := func(entry *Resolved) *Resolved {
		if entry.under == nil || entry.under.thing != nil {
			return nil
		}
		cause := byID[entry.under.cause]
		if cause == nil || cause.At.Before(entry.under.since) || cause.At.Sub(entry.under.since) > maxCooldown {
			return nil
		}
		return cause
	}
	tops := make([]*Resolved, len(entries))
	for i, entry := range entries {
		top := entry
		for steps, cause := 0, under(top); cause != nil; cause = under(top) {
			// A circle of causes has no top: each is a line.
			if steps++; steps > len(entries) {
				top = entry
				break
			}
			top = cause
		}
		tops[i] = top
	}
	return tops
}

// thingLines are the lines of the things, by the entry that each stands in the place of, and the entries that are
// under one of them. under are, by its thing, the entries that resolved under it, in their order.
func thingLines(under map[Thing][]*Resolved, sees func(*Record) bool) (map[*Resolved]ResolvedGroup, map[*Resolved]bool) {
	lines, taken := map[*Resolved]ResolvedGroup{}, map[*Resolved]bool{}
	for thing, of := range under {
		byTime := slices.SortedFunc(slices.Values(of), func(a, b *Resolved) int { return a.At.Compare(b.At) })
		for start := 0; start < len(byTime); {
			end := start + 1
			for end < len(byTime) && byTime[end].At.Sub(byTime[end-1].At) <= cooldown {
				end++
			}
			// A thing that one alone stood under is said by that one.
			if together := byTime[start:end]; len(together) > 1 {
				line := thingLine(thing, together)
				if !sees(line.Record) {
					start = end
					continue
				}
				for _, one := range together {
					taken[one] = true
				}
				lines[of[slices.IndexFunc(of, func(e *Resolved) bool { return slices.Contains(together, e) })]] = line
			}
			start = end
		}
	}
	return lines, taken
}

// thingLine is the line of a thing and of the ones that resolved under it together.
func thingLine(thing Thing, under []*Resolved) ResolvedGroup {
	record := standIn(&thing, under[0].Record.Source)
	entry := &Resolved{Record: record, Times: 1} //nolint:exhaustruct // Its times are taken below.
	for i, one := range under {
		take(record, one.Record, i == 0)
		if i == 0 || one.FirstSeen.Before(entry.FirstSeen) {
			entry.FirstSeen = one.FirstSeen
		}
		entry.At, entry.ListedAt = later(entry.At, one.At), later(entry.ListedAt, one.ListedAt)
	}
	return ResolvedGroup{Resolved: entry, Under: len(under), Thing: &thing}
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
	case it.shown == nil || it.deleted || it.proof == unproven && !awaited || id.source.Name == activitySource:
	case !it.blind && !awaited:
		r.keepResolved(id, it, now)
	// One whose clear proves nothing yet waits for what does.
	default:
		it.blind = true
		r.held[id] = it
	}
}

// keepResolved takes one that was seen to be well: it lists it as resolved, unless its connection or plugin was removed since. mu is held.
func (r *Registry) keepResolved(id identity, it *item, now time.Time) {
	// It was seen to be well: what was hidden with it is open for a reason of its own.
	r.freeUnder(id)
	if it.removals != r.removed(it.shown) {
		return
	}
	// What was said shortly before the problem went may be of what mended it: the record that stood longer is listed.
	record := it.shown
	if it.stood != nil {
		record = it.stood
	}
	// A note was no problem, so none resolved.
	if record.Note() {
		return
	}
	entry := &Resolved{
		Record: record, FirstSeen: it.first, At: it.clearedAt, After: it.after, ListedAt: now,
		Times: max(it.opens, it.shown.Count), Open: it.open, OpenUnknown: it.openUnknown, under: it.stoodUnder,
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

// HasGaps says that [Registry.Lines] of since has something.
func (r *Registry) HasGaps(since time.Time) bool { return len(r.Lines(since)) != 0 }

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

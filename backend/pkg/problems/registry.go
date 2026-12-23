package problems

import (
	"maps"
	"slices"
	"sync"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// The bounds of the list and of its noise.
const (
	maxRecords  = 50_000
	cooldown    = 60 * time.Second
	maxCooldown = 10 * time.Minute
	flapWindow  = 10 * time.Minute
	flapCycles  = 3
	// maxCycles is how many clears of one record are remembered: enough to reach the longest cooldown.
	maxCycles = 8
)

// Snapshot is the list at one revision. Nothing of it is changed.
type Snapshot struct {
	Revision uint64
	// Records are in the order of the list.
	Records []*Record
	// Lost counts, by source, the records that the bounds left out of what it last published.
	Lost map[Source]int
}

// identity tells one record from every other.
type identity struct {
	source Source
	key    string
}

// item is one record that is held.
type item struct {
	// said is what the source published, and shown what the list says of it: a new object for every change.
	said  Record
	shown *Record
	// first is when the record was first seen, and reopens how often it came back in a cooldown.
	first   time.Time
	reopens int
	// coolUntil is when a record that is no longer said leaves. It is zero for one that is said.
	coolUntil time.Time
	// published is the last publication of its source that said it.
	published uint64
	// sourceOrder and targetOrder are the collation keys of the two names.
	sourceOrder, targetOrder []byte
}

// Registry is the list. It is safe for use from many goroutines, and calls nothing of its callers with a lock held.
type Registry struct {
	db Database
	// writing is held by the one writer of the database. mu is never held across a write.
	writing sync.Mutex

	mu      sync.Mutex
	sources map[Source]map[string]*item
	count   int
	cooling map[identity]*item
	history map[identity][]time.Time
	lost    map[Source]int
	snoozes map[identity]snooze
	taken   uint64
	// published counts the publications.
	published uint64
	down      bool
	revision  uint64
	sorted    []*Record
	collator  *collate.Collator
	buffer    collate.Buffer

	subscribers map[int]func(uint64)
	next        int
	timer       *time.Timer
	due         time.Time
	closed      bool
}

// New is an empty list that keeps what a person snoozes in db, which may be nil.
func New(db Database) *Registry {
	r := &Registry{ //nolint:exhaustruct // The zero values are those of an empty list.
		db: db, sources: map[Source]map[string]*item{}, cooling: map[identity]*item{}, history: map[identity][]time.Time{},
		lost: map[Source]int{}, snoozes: map[identity]snooze{}, subscribers: map[int]func(uint64){},
		// As the window orders names: numbers by value, and neither case nor accents count.
		collator: collate.New(language.Und, collate.Numeric, collate.Loose),
	}
	r.load()
	return r
}

// Close stops the timer. What is published after it is dropped.
func (r *Registry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	r.arm(time.Time{})
}

// Publish replaces what source says with records. A key that source said before and says no longer cools down, unless
// gone holds it: that one ended on purpose, or is proved to be no longer true, and leaves at once.
func (r *Registry) Publish(source Source, records []Record, gone []string) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	now := time.Now()
	r.prune(now)
	r.published++
	held := r.sources[source]
	if held == nil {
		held = map[string]*item{}
		r.sources[source] = held
	}
	changed, ended, lost := false, false, 0
	for i := range records {
		record, ok := bounded(records[i])
		if !ok {
			lost++
			continue
		}
		record.Source = source
		moved, unsnoozed := r.upsert(held, record, now)
		changed, ended = changed || moved, ended || unsnoozed
	}
	for _, key := range gone {
		if it, ok := held[key]; ok && it.published != r.published {
			r.drop(identity{source, key})
			delete(r.history, identity{source, key})
			changed = true
		}
	}
	changed = r.cool(source, held, now) || changed
	if len(held) == 0 {
		delete(r.sources, source)
	}
	if lost > 0 {
		r.lost[source] = lost
	} else {
		delete(r.lost, source)
	}
	changed = r.shed() || changed
	r.finish(changed, now)
	if ended {
		// What a change of a record ended is not to come back after a restart. A write that fails leaves it ended here.
		_ = r.save()
	}
}

// upsert takes one record of the publication under way. It says whether the list changed by it, and whether that ended a
// snooze. A key that the publication said already is its first record. mu is held.
func (r *Registry) upsert(held map[string]*item, record Record, now time.Time) (bool, bool) {
	it := held[record.Key]
	switch {
	case it == nil:
		it = &item{first: record.FirstSeen} //nolint:exhaustruct // The rest is derived below.
		if it.first.IsZero() {
			it.first = now
		}
		held[record.Key] = it
		r.count++
	case it.published == r.published:
		return false, false
	case !it.coolUntil.IsZero():
		it.coolUntil = time.Time{}
		it.reopens++
		delete(r.cooling, identity{record.Source, record.Key})
	case same(&it.said, &record):
		it.published = r.published
		return false, false
	}
	it.published = r.published
	if !record.FirstSeen.IsZero() && record.FirstSeen.Before(it.first) {
		it.first = record.FirstSeen
	}
	record.Labels = maps.Clone(record.Labels)
	it.said = record
	it.sourceOrder, it.targetOrder = r.order(record.SourceName), r.order(record.TargetName)
	return true, r.derive(it, now)
}

// cool starts the cooldown of what the publication under way did not say, and says whether there was any. mu is held.
func (r *Registry) cool(source Source, held map[string]*item, now time.Time) bool {
	changed := false
	for key, it := range held {
		if it.published == r.published || !it.coolUntil.IsZero() {
			continue
		}
		id := identity{source, key}
		r.history[id] = append(r.history[id], now)
		if over := len(r.history[id]) - maxCycles; over > 0 {
			r.history[id] = slices.Delete(r.history[id], 0, over)
		}
		it.coolUntil = now.Add(lasting(len(r.history[id])))
		r.cooling[id] = it
		r.derive(it, now)
		changed = true
	}
	return changed
}

// lasting is how long a record that is no longer said stays, after its clears of the last ten minutes.
func lasting(cycles int) time.Duration {
	out := cooldown
	for range max(cycles-flapCycles+1, 0) {
		out = min(out+out, maxCooldown)
	}
	return out
}

// prune forgets the clears that are older than the window in which they count. mu is held.
func (r *Registry) prune(now time.Time) {
	for id, cycles := range r.history {
		recent := slices.IndexFunc(cycles, func(at time.Time) bool { return now.Sub(at) < flapWindow })
		switch {
		case recent < 0:
			delete(r.history, id)
		case recent > 0:
			r.history[id] = cycles[recent:]
		}
	}
}

// derive makes what the list says of it, and says whether that ended a snooze. mu is held.
func (r *Registry) derive(it *item, now time.Time) bool {
	id := identity{it.said.Source, it.said.Key}
	out := it.said
	out.FirstSeen = it.first
	if out.LastSeen.IsZero() {
		out.LastSeen = now
	}
	out.Count = max(out.Count, 1) + it.reopens
	out.Flapping = len(r.history[id]) >= flapCycles
	ended := false
	switch {
	case !it.coolUntil.IsZero():
		out.State = StateResolving
		if it.shown != nil {
			out.LastSeen = it.shown.LastSeen
		}
	case out.State == StateOpen:
		if held, ok := r.snoozes[id]; ok {
			if held.holds(&it.said, now) {
				out.State = StateSnoozed
			} else {
				delete(r.snoozes, id)
				ended = true
			}
		}
	}
	it.shown = &out
	return ended
}

// order is the collation key of a name. mu is held.
func (r *Registry) order(name string) []byte {
	defer r.buffer.Reset()
	return slices.Clone(r.collator.KeyFromString(&r.buffer, name))
}

// drop removes one record. mu is held.
func (r *Registry) drop(id identity) {
	held := r.sources[id.source]
	delete(held, id.key)
	delete(r.cooling, id)
	r.count--
	if len(held) == 0 {
		delete(r.sources, id.source)
	}
}

// shed removes what there is no room for, the least severe first, and says whether it removed anything. mu is held.
func (r *Registry) shed() bool {
	if r.count <= maxRecords {
		return false
	}
	items := r.items()
	for _, it := range items[maxRecords:] {
		r.drop(identity{it.said.Source, it.said.Key})
		r.lost[it.said.Source]++
	}
	return true
}

// finish ends a change: it tells the subscribers where there is one, and unlocks. mu is held.
func (r *Registry) finish(changed bool, now time.Time) {
	var tell []func(uint64)
	if changed {
		r.revision++
		r.sorted = nil
		tell = slices.Collect(maps.Values(r.subscribers))
	}
	revision := r.revision
	r.arm(r.nextDue(now))
	r.mu.Unlock()
	for _, changed := range tell {
		changed(revision)
	}
}

// nextDue is when the next cooldown or snooze of a held record ends, or zero. mu is held.
func (r *Registry) nextDue(now time.Time) time.Time {
	var next time.Time
	earlier := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for _, it := range r.cooling {
		earlier(it.coolUntil)
	}
	for id, held := range r.snoozes {
		if !held.until.IsZero() && held.until.After(now) && r.sources[id.source][id.key] != nil {
			earlier(held.until)
		}
	}
	return next
}

// arm has the one timer fire at due, or stops it for a zero one. mu is held.
func (r *Registry) arm(due time.Time) {
	if r.closed {
		due = time.Time{}
	}
	if due.Equal(r.due) {
		return
	}
	r.due = due
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if !due.IsZero() {
		r.timer = time.AfterFunc(time.Until(due), r.expire)
	}
}

// expire ends the cooldowns and the snoozes whose time has come.
func (r *Registry) expire() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	now := time.Now()
	r.due, r.timer = time.Time{}, nil
	changed, ended := false, false
	for id, it := range r.cooling {
		if !it.coolUntil.After(now) {
			r.drop(id)
			changed = true
		}
	}
	for id, held := range r.snoozes {
		if held.until.IsZero() || held.until.After(now) {
			continue
		}
		delete(r.snoozes, id)
		ended = true
		if it := r.sources[id.source][id.key]; it != nil {
			r.derive(it, now)
			changed = true
		}
	}
	r.finish(changed, now)
	if ended {
		_ = r.save()
	}
}

// Snapshot is the list now.
func (r *Registry) Snapshot() Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sorted == nil {
		items := r.items()
		r.sorted = make([]*Record, len(items))
		for i, it := range items {
			r.sorted[i] = it.shown
		}
	}
	return Snapshot{Revision: r.revision, Records: r.sorted, Lost: maps.Clone(r.lost)}
}

// ForSubject are the records of one resource on one connection of plugin, in the order of the list.
func (r *Registry) ForSubject(plugin, connection, addressKey string) []*Record {
	var out []*Record
	for _, record := range r.Snapshot().Records {
		s := &record.Subject
		if s.Kind == SubjectResource && s.Plugin == plugin && s.Connection == connection && s.AddressKey == addressKey {
			out = append(out, record)
		}
	}
	return out
}

// Subscribe calls changed with the revision after every change. The function it returns ends the calls; one that runs
// goes on.
func (r *Registry) Subscribe(changed func(revision uint64)) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := r.next
	r.next++
	r.subscribers[id] = changed
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.subscribers, id)
	}
}

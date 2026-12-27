package problems

import (
	"cmp"
	"encoding/binary"
	"hash/maphash"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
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
	// Lost counts, by source, the records that the bounds left out of what it published.
	Lost map[Source]int

	// links are what the sources linked, and graph lays them over Records, built when it is first asked for.
	links []*linkSet
	graph *graph
}

type subscriber struct {
	changed func(uint64)
	after   uint64
	stopped atomic.Bool
}

// Registry is the list. It is safe for use from many goroutines, and calls nothing of its callers with a lock held.
type Registry struct {
	db Database
	// room and kept are the bounds of the records and of the snoozes.
	room, kept int
	// past is the bound of the resolved ones.
	past int
	// now is the wall clock: a sleep of the machine moves it and no timer.
	now func() time.Time
	// writing is held by the one writer of the database. mu is never held across a write.
	writing sync.Mutex

	mu      sync.Mutex
	sources map[Source]map[string]*item
	count   int
	// history are the clears of each record that still count, the latest last, also of one that has left.
	history map[identity][]time.Time
	// resolved are those that have cooled out, also of records that are in the list again.
	resolved map[identity]*Resolved
	// watches are the readings of the connections. asleep is set from a sleep of the machine to its wake, which
	// sleptAt and wokeAt are the latest of.
	watches map[Connection]*watch
	asleep  bool
	wokeAt  time.Time
	// mono is the monotonic clock, and lastWall and lastMono what both clocks said at the last change.
	mono     func() time.Duration
	lastWall time.Time
	lastMono time.Duration
	// held are the records that have left and whose clear proves nothing yet.
	held map[identity]*item
	// reopened are the resolved ones that have been in the list since: the last seen of them is not that.
	reopened map[identity]bool
	// sleptAt and sleptMono are both clocks as [Registry.Slept] was last said.
	sleptAt   time.Time
	sleptMono time.Duration
	lost      map[Source]int
	snoozes   map[identity]snooze
	// covered are the records that the snooze of a cause hides with it, by that cause, and unmuted those that a whole
	// group of which came back, under the change under way.
	covered map[coverKey]identity
	unmuted map[identity]bool
	// unsaved says that a change of the facts ended something that is written in the settings.
	unsaved bool
	// knows are what the sources said with their last publications of what is not there: see [Registry.Answered].
	knows map[Source]func(typ, check string) bool
	// gone counts the removals of connections and of plugins, for [Registry.Seen].
	gone map[removal]uint64
	// links are what each source linked. linked holds them in the order of their sources, and heading, by each
	// record that others are under, the links to those. orphaned are the ends of the links that no source says any more.
	// graph is the latest snapshot's.
	links    map[Source]*linkSet
	linked   []*linkSet
	heading  map[identity][]*heldLink
	orphaned map[identity]bool
	// unkept are the records whose kept links go before the list is shown next.
	unkept map[identity]bool
	graph  *graph
	// cooling and flaps are the records that time alone changes: those that leave, and those whose flapping ends.
	cooling map[identity]time.Time
	flaps   map[identity]time.Time
	// taken is the age of the latest snooze.
	taken int64
	// published counts the publications.
	published uint64
	seed      maphash.Seed
	down      bool
	collator  *collate.Collator
	buffer    collate.Buffer

	// moved are the records whose facts changed under the mutation under way, and changed says that what is shown did.
	moved   map[identity]bool
	changed bool

	revision    uint64
	sorted      []*Record
	subscribers []*subscriber
	delivering  bool
	told        uint64

	timer  *time.Timer
	due    time.Time
	armed  uint64
	closed bool
}

// New is an empty list that keeps what a person snoozes in db, which may be nil.
func New(db Database) *Registry {
	r := &Registry{ //nolint:exhaustruct // The zero values are those of an empty list.
		db: db, room: maxRecords, kept: maxSnoozes, past: maxResolved, sources: map[Source]map[string]*item{}, history: map[identity][]time.Time{}, lost: map[Source]int{},
		snoozes: map[identity]snooze{}, covered: map[coverKey]identity{}, unmuted: map[identity]bool{}, knows: map[Source]func(string, string) bool{}, gone: map[removal]uint64{}, cooling: map[identity]time.Time{}, flaps: map[identity]time.Time{},
		moved: map[identity]bool{}, resolved: map[identity]*Resolved{}, watches: map[Connection]*watch{}, held: map[identity]*item{}, reopened: map[identity]bool{}, seed: maphash.MakeSeed(),
		links: map[Source]*linkSet{}, heading: map[identity][]*heldLink{}, orphaned: map[identity]bool{}, unkept: map[identity]bool{},
		// As the window orders names: numbers by value, and neither case nor accents count.
		collator: collate.New(language.Und, collate.Numeric, collate.Loose),
	}
	// The wall clock and not the monotonic one, which stands still while the machine sleeps.
	r.now = func() time.Time { return time.Now().Round(0) }
	started := time.Now()
	r.mono = func() time.Duration { return time.Since(started) }
	r.load()
	return r
}

// Close stops the timer. What is published after it is dropped, and nobody is told anything more, also by a delivery
// that is under way.
func (r *Registry) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for _, s := range r.subscribers {
		s.stopped.Store(true)
	}
	r.subscribers = nil
	r.arm(time.Time{})
}

// apply runs one change of the facts: it settles what is due first, then has change, then shows what moved. change says
// whether the snoozes are to be saved, and apply says so of both.
func (r *Registry) apply(change func(now time.Time) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	now := r.now()
	lost := maps.Clone(r.lost)
	r.notice(now)
	save := r.settle(now)
	save = change(now) || save
	save, r.unsaved = save || r.unsaved, false
	r.show(now, !maps.Equal(lost, r.lost))
	return save
}

// mutate applies a change, saves where asked and tells the subscribers.
func (r *Registry) mutate(change func(now time.Time) bool) error {
	var err error
	if r.apply(change) {
		err = r.save()
	}
	r.deliver()
	return err
}

// Wake settles what has come due while no timer could say so, as after a sleep of the machine.
func (r *Registry) Wake() {
	// A write that fails leaves the snooze ended here.
	_ = r.mutate(func(time.Time) bool { return false })
}

// settle makes the facts those of now: what has cooled out leaves, snoozes that have ended go, and clears that count no
// more are forgotten. It says whether a snooze went. mu is held.
func (r *Registry) settle(now time.Time) bool {
	for id, until := range r.cooling {
		if !until.After(now) {
			r.hurry(id, now)
		}
	}
	r.noteUnder(now)
	for id, until := range r.cooling {
		if !until.After(now) {
			r.resolve(id, now)
			r.remove(id)
		}
	}
	r.trimResolved(now)
	ended := false
	for id, held := range r.snoozes {
		if !held.until.IsZero() && !held.until.After(now) {
			r.drop(id)
			ended = true
		}
	}
	for id, end := range r.flaps {
		if !end.After(now) {
			delete(r.flaps, id)
			r.moved[id] = true
		}
	}
	for id, clears := range r.history {
		if left := recent(clears, now); left == nil {
			delete(r.history, id)
		} else {
			r.history[id] = left
		}
	}
	return ended
}

// retitle keeps the record that stood longest, where next is worded otherwise than what is shown. mu is held.
func (r *Registry) retitle(id identity, it *item, next *Record, now time.Time) {
	if was := it.shown; was != nil && was.Title == next.Title && was.Label == next.Label && was.Severity == next.Severity {
		return
	}
	if it.shown != nil && it.coolUntil.IsZero() {
		if lasted := r.standing(id, it, now); lasted > it.stoodFor {
			it.stood, it.stoodFor = it.shown, lasted
		}
	}
	it.titledAt = now
}

// standing is how long what is shown has stood while it was read: a gap counts for no wording. mu is held.
func (r *Registry) standing(id identity, it *item, now time.Time) time.Duration {
	lasted := now.Sub(it.titledAt)
	for _, g := range r.gapsOf(id, it) {
		to := g.To
		if to.IsZero() {
			to = now
		}
		if g.Why != NotStarted && to.After(it.titledAt) {
			lasted -= to.Sub(later(g.From, it.titledAt))
		}
	}
	return lasted
}

// show presents what moved, and ends a revision where something that is shown differs. mu is held.
func (r *Registry) show(now time.Time, changed bool) {
	r.dropUnkept()
	for id := range r.moved {
		delete(r.moved, id)
		it := r.sources[id.source][id.key]
		if it == nil {
			continue
		}
		var held *snooze
		if s, ok := r.snoozes[id]; ok {
			held = &s
		}
		clears := r.history[id]
		_, hidden := r.mutedBy(id)
		next := present(it, clears, held, hidden, now)
		if was := it.shown; was != nil {
			next.freed = was.freed
			if putAway(was) && !putAway(&next) && !r.unmuted[id] {
				next.freed = r.revision + 1
			}
		}
		if next.Flapping {
			r.flaps[id] = clears[len(clears)-flapCycles].Add(flapWindow)
		} else {
			delete(r.flaps, id)
		}
		if it.shown == nil || it.shown.Flapping != next.Flapping || !same(it.shown, &next) {
			// One record is held where the list shows what was said, and a second only where it does not.
			shown := it.said
			if next.State != shown.State || next.Flapping != shown.Flapping || next.freed != shown.freed {
				copied := next
				shown = &copied
			}
			r.retitle(id, it, shown, now)
			it.shown = shown
			r.changed = true
		}
	}
	clear(r.unmuted)
	if r.changed || changed {
		r.changed = false
		r.revision++
		r.sorted, r.graph = nil, nil
	}
	r.arm(r.nextDue())
}

// nextDue is when time alone next changes something, or zero. mu is held.
func (r *Registry) nextDue() time.Time {
	var next time.Time
	earlier := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for _, at := range r.cooling {
		earlier(at)
	}
	for _, at := range r.flaps {
		earlier(at)
	}
	for _, entry := range r.resolved {
		earlier(entry.At.Add(resolvedKept))
	}
	for _, it := range r.held {
		earlier(it.clearedAt.Add(resolvedKept))
	}
	for _, held := range r.snoozes {
		if !held.until.IsZero() {
			earlier(held.until)
		}
	}
	// The clears of a record are forgotten when the latest counts no more.
	for _, clears := range r.history {
		earlier(clears[len(clears)-1].Add(flapWindow))
	}
	return next
}

// arm has the one timer fire at due, or stops it for a zero one. It is set anew each time, by what is left on the wall
// clock: after a sleep of the machine a timer set before it would be late by the time slept. mu is held.
func (r *Registry) arm(due time.Time) {
	if r.closed {
		due = time.Time{}
	}
	r.due = due
	r.armed++
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if !due.IsZero() {
		armed := r.armed
		r.timer = time.AfterFunc(due.Sub(r.now()), func() { r.expire(armed) })
	}
}

// expire settles what is due. A timer that another has taken the place of does nothing.
func (r *Registry) expire(armed uint64) {
	r.mu.Lock()
	if armed != r.armed {
		r.mu.Unlock()
		return
	}
	r.timer, r.due = nil, time.Time{}
	r.mu.Unlock()
	r.Wake()
}

// deliver tells the subscribers of the latest revision, one at a time, with no lock held. A call that changes the list
// while it is told, or beside it, leaves the delivery to the loop that runs.
func (r *Registry) deliver() {
	r.mu.Lock()
	if r.delivering {
		r.mu.Unlock()
		return
	}
	r.delivering = true
	for !r.closed && r.told < r.revision {
		r.told = r.revision
		revision, subscribers := r.told, slices.Clone(r.subscribers)
		r.mu.Unlock()
		for _, s := range subscribers {
			if !s.stopped.Load() && revision > s.after {
				s.changed(revision)
			}
		}
		r.mu.Lock()
	}
	r.delivering = false
	r.mu.Unlock()
}

// Publish replaces what source says with records. A key that source said before and says no longer cools down, unless
// gone holds it: that one ended on purpose, or is proved to be no longer true, and leaves at once.
func (r *Registry) Publish(source Source, records []Record, gone []string) {
	if !source.fits() {
		// An id is never cut: what a source that cannot be told apart says is left out, and counted under its name alone.
		unnamed := Source{Name: clip(source.Name, maxWordBytes), Plugin: "", Connection: "", Window: ""}
		_ = r.mutate(func(time.Time) bool {
			if len(records) > 0 {
				r.lost[unnamed] = len(records)
			} else {
				delete(r.lost, unnamed)
			}
			return false
		})
		return
	}
	// What a change of a record ended is not to come back after a restart. A write that fails leaves it ended here.
	_ = r.mutate(func(now time.Time) bool { return r.publish(source, records, gone, now) })
}

// publish takes one publication into the facts, and says whether a snooze ended by it. mu is held.
func (r *Registry) publish(source Source, records []Record, gone []string, now time.Time) bool {
	r.published++
	// What this one knows is said after it.
	delete(r.knows, source)
	held := r.sources[source]
	if held == nil {
		held = map[string]*item{}
		r.sources[source] = held
	}
	ended, lost := false, 0
	for i := range records {
		record, ok := bounded(records[i])
		if !ok {
			lost++
			continue
		}
		record.Source = source
		ended = r.upsert(held, record, &records[i], now) || ended
	}
	// The ones that problems are under leave last: whether any is left is known by then.
	var heads []identity
	for _, key := range gone {
		id := identity{source, key}
		delete(r.held, id)
		it, ok := held[key]
		switch {
		case !ok || it.published == r.published || it.deleted:
		case len(r.heading[id]) > 0 && it.shown != nil && it.coolUntil.IsZero():
			heads = append(heads, id)
		default:
			r.remove(id)
			delete(r.history, id)
		}
	}
	r.leave(heads, held, now)
	for key, it := range held {
		if it.published != r.published && it.coolUntil.IsZero() {
			r.clear(identity{source, key}, it, now)
		}
	}
	if len(held) == 0 {
		delete(r.sources, source)
	}
	if lost > 0 {
		r.lost[source] = lost
	} else {
		delete(r.lost, source)
	}
	r.shed()
	return ended
}

// upsert takes one record of the publication under way, record being it within its bounds and said as the source gave
// it. It says whether that ended a snooze. A key that the publication said already is its first record. mu is held.
func (r *Registry) upsert(held map[string]*item, record Record, said *Record, now time.Time) bool {
	it := held[record.Key]
	if it != nil && it.published == r.published {
		return false
	}
	removals := r.removed(&record)
	var hash maphash.Hash
	hash.SetSeed(r.seed)
	_, _ = hash.WriteString(said.Title)
	_, _ = hash.WriteString(said.EvidenceDigest)
	if tie := said.Tie; tie != nil {
		_, _ = hash.WriteString(tie.Timed)
		_, _ = hash.WriteString(tie.Open)
		_, _ = hash.WriteString(tie.Shown)
	}
	// What the source says of when and how often, which the record that is held says as the list counts it.
	var seen [3 * 8]byte
	binary.LittleEndian.PutUint64(seen[0:], uint64(said.FirstSeen.UnixNano()))
	binary.LittleEndian.PutUint64(seen[8:], uint64(said.LastSeen.UnixNano()))
	binary.LittleEndian.PutUint64(seen[16:], uint64(said.Count)) //nolint:gosec // Hashed, never read as a number.
	_, _ = hash.Write(seen[:])
	raw := hash.Sum64()
	id := identity{record.Source, record.Key}
	opens := 0
	switch {
	case it == nil:
		// The problem is back.
		delete(r.held, id)
		if r.resolved[id] != nil {
			r.reopened[id] = true
		}
		it = &item{first: now, born: r.revision + 1} //nolint:exhaustruct // The rest is set below.
		held[record.Key] = it
		r.count++
		opens = 1
		it.openedAt, it.seenAt = now, now
	case !it.coolUntil.IsZero():
		it.coolUntil, it.proof, it.blind, it.deleted = time.Time{}, presumed, false, false
		// What was held only while it cooled down is for its source to say again.
		r.unkeep(id)
		it.stood, it.stoodFor, it.titledAt = nil, 0, now
		delete(r.cooling, id)
		opens = 1
		it.openedAt = now
	case it.raw == raw && saidAsBefore(&record, it.said):
		it.published, it.removals = r.published, removals
		if r.sees(id, &record) {
			it.seenAt = now
		}
		return false
	}
	it.opens += opens
	if r.sees(id, &record) {
		it.seenAt = now
	}
	it.removals = removals
	it.published = r.published
	it.count = max(it.count+opens, record.Count)
	if !record.FirstSeen.IsZero() && (it.said == nil || record.FirstSeen.Before(it.first)) {
		it.first = record.FirstSeen
	}
	record = kept(record)
	record.FirstSeen, record.Count = it.first, it.count
	if record.LastSeen.IsZero() {
		record.LastSeen = now
	}
	record.born = it.born
	record.Group = groupOf(&record)
	var owner []byte
	if record.Group != "" {
		owner = r.collated(record.Labels[ownerLabel])
	}
	record.Order = orderOf(&record, r.collated(record.SourceName), r.collated(record.TargetName), owner)
	record.index()
	// A copy of its own, so that what is said as before allocates nothing.
	stored := record
	it.said, it.saidAt, it.raw, it.marks = &stored, now, raw, marksOf(said)
	r.moved[id] = true
	// A snooze that a change ends does so whether or not the record is one that shows it.
	ended := false
	if s, ok := r.snoozes[id]; ok && (s.changes() && s.fingerprint != s.against(it.marks) || worse(record.Severity, s.rank)) {
		r.drop(id)
		ended = true
	}
	// A cause that is listed for the first time since a restart hides what was hidden with it.
	if s, ok := r.snoozes[id]; ok && s.unseen {
		s.unseen = false
		r.snoozes[id] = s
		r.stir(id)
	}
	return r.heard(id, record.Severity, it.marks.words) || ended
}

// saidAsBefore says that record, whose own times and count the hash of what was said holds, says what held does.
func saidAsBefore(record, held *Record) bool {
	as := *record
	as.FirstSeen, as.LastSeen, as.Count = held.FirstSeen, held.LastSeen, held.Count
	return same(held, &as)
}

// clear starts the cooldown of a record that its source no longer says. mu is held.
func (r *Registry) clear(id identity, it *item, now time.Time) {
	clears, known := r.history[id]
	clears = append(clears, now)
	clears = clears[max(len(clears)-maxCycles, 0):]
	// The memory of clears is bounded like the list: past that a record is not told to flap.
	if known || len(r.history) < r.room {
		r.history[id] = clears
	}
	it.coolUntil = now.Add(lasting(len(recent(clears, now))))
	it.clearedAt = now
	it.open += now.Sub(it.openedAt)
	it.fresh, it.clearRead = false, time.Time{}
	_, it.needsRead = r.lastGap(id, it)
	it.needsRead = it.needsRead && id.source.Name == checksName
	r.judge(id, it)
	it.blind = r.blocked(id, it)
	// Settled here, before a clear that waits for a read is moved to the time of that read.
	if it.stood != nil && r.standing(id, it, now) >= it.stoodFor {
		it.stood = nil
	}
	r.cooling[id] = it.coolUntil
	r.moved[id] = true
}

// collated is the collation key of a name. mu is held.
func (r *Registry) collated(name string) []byte {
	defer r.buffer.Reset()
	return slices.Clone(r.collator.KeyFromString(&r.buffer, name))
}

// index writes what a search reads of the texts of a record.
func (r *Record) index() {
	r.Words = textfold.Fold(strings.Join([]string{r.Label, r.Title, r.SourceName, r.TargetName, r.ConnectionName}, "\n"))
	r.Target = textfold.Fold(r.TargetName)
	r.ClassLower = strings.ToLower(r.Class)
}

// Answered says what a source knows with the publication before it. gone says of a cause that the list does not hold,
// by its type and its check, each "" where it has none, that the source read what would say it: it is not there, and what
// was hidden with it is free. It is nil where what the source speaks of is not there to be read. It must not call the
// registry.
func (r *Registry) Answered(source Source, gone func(typ, check string) bool) {
	_ = r.mutate(func(time.Time) bool {
		if gone == nil {
			delete(r.knows, source)
			return false
		}
		r.knows[source] = gone
		// What cools down is still in the list, and may be back: it frees as it leaves.
		for id, held := range r.snoozes {
			if id.source == source && len(held.under) != 0 && r.sources[source][id.key] == nil && r.goneForSure(id) {
				r.freeUnder(id)
			}
		}
		return false
	})
}

// goneForSure says that a cause that the list does not hold is not there: its source says so, and the list cut none of
// what the source said. mu is held.
func (r *Registry) goneForSure(cause identity) bool {
	gone, held := r.knows[cause.source], r.snoozes[cause]
	return gone != nil && r.lost[cause.source] == 0 && gone(held.causeType, held.causeCheck)
}

// remove takes one record out of the list. mu is held.
func (r *Registry) remove(id identity) {
	held := r.sources[id.source]
	it := held[id.key]
	if it == nil {
		return
	}
	// One that the list has said nothing of leaves nothing to tell.
	r.changed = r.changed || it.shown != nil
	delete(held, id.key)
	delete(r.cooling, id)
	delete(r.flaps, id)
	r.count--
	if len(held) == 0 {
		delete(r.sources, id.source)
	}
	r.unkeep(id)
	if r.goneForSure(id) {
		r.freeUnder(id)
	}
}

// owner is who the room of the list is shared among: a plugin, over all its sources, or else a producer of the host. A
// plugin is not mistaken for a producer of the same name.
func owner(source Source) string {
	if source.Plugin != "" {
		return "plugin:" + source.Plugin
	}
	return "host:" + source.Name
}

// shares divides room among those that ask for counts of it: each has an equal share, and what one leaves of its share
// the others have.
func shares[K comparable](counts map[K]int, room int, order func(a, b K) int) map[K]int {
	keys := slices.SortedFunc(maps.Keys(counts), func(a, b K) int { return cmp.Or(cmp.Compare(counts[a], counts[b]), order(a, b)) })
	out := make(map[K]int, len(keys))
	for i, key := range keys {
		out[key] = min(counts[key], room/(len(keys)-i))
		room -= out[key]
	}
	return out
}

// divided is what each source keeps of room for the items it has: the room is shared among the owners, and an owner's
// share among its sources.
func divided[T any](items map[Source][]T, room int) map[Source]int {
	owners := map[string]int{}
	sources := map[string]map[Source]int{}
	for source, of := range items {
		name := owner(source)
		owners[name] += len(of)
		if sources[name] == nil {
			sources[name] = map[Source]int{}
		}
		sources[name][source] = len(of)
	}
	out := make(map[Source]int, len(items))
	for name, share := range shares(owners, room, cmp.Compare[string]) {
		maps.Copy(out, shares(sources[name], share, compareSources))
	}
	return out
}

// shed removes what there is no room for. What is open has the room first, and what is resolving what that leaves, which
// is no loss where it goes. Of a source over its share the last in the order go. mu is held.
func (r *Registry) shed() {
	if r.count <= r.room {
		return
	}
	open, resolving := map[Source][]*item{}, map[Source][]*item{}
	for source, held := range r.sources {
		for _, it := range held {
			if it.coolUntil.IsZero() {
				open[source] = append(open[source], it)
			} else {
				resolving[source] = append(resolving[source], it)
			}
		}
	}
	room := r.room
	for _, items := range [...]map[Source][]*item{open, resolving} {
		kept := divided(items, room)
		for source, of := range items {
			room -= kept[source]
			r.keep(source, of, kept[source])
		}
	}
}

// keep removes what of items is past the first count of them in the order. mu is held.
func (r *Registry) keep(source Source, items []*item, count int) {
	if count == len(items) {
		return
	}
	slices.SortFunc(items, func(a, b *item) int { return strings.Compare(a.said.Order, b.said.Order) })
	for _, it := range items[count:] {
		if it.coolUntil.IsZero() {
			r.lost[source]++
		}
		r.remove(identity{source, it.said.Key})
	}
}

// settleDue settles what has come due, whether or not the timer said so.
func (r *Registry) settleDue() {
	r.mu.Lock()
	due := !r.due.IsZero() && !r.now().Before(r.due)
	r.mu.Unlock()
	if due {
		r.Wake()
	}
}

// Snapshot is the list now: what has come due is settled first.
func (r *Registry) Snapshot() Snapshot {
	r.settleDue()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sorted == nil {
		items := r.items()
		r.sorted = make([]*Record, len(items))
		for i, it := range items {
			r.sorted[i] = it.shown
		}
	}
	if r.graph == nil && len(r.linked) > 0 {
		r.graph = &graph{records: r.sorted, links: r.linked} //nolint:exhaustruct // Built when first asked for.
	}
	return Snapshot{Revision: r.revision, Records: r.sorted, Lost: maps.Clone(r.lost), links: r.linked, graph: r.graph}
}

// ForSubject are the records of one resource on one connection of plugin, in the order of the list.
func (r *Registry) ForSubject(plugin, connection, addressKey string) []*Record {
	return r.Snapshot().ForSubject(plugin, connection, addressKey)
}

// ForSubject are the records of one resource on one connection of plugin, in the order of the list.
func (s Snapshot) ForSubject(plugin, connection, addressKey string) []*Record {
	var out []*Record
	for _, record := range s.Records {
		of := &record.Subject
		if of.Kind == SubjectResource && of.Plugin == plugin && of.Connection == connection && of.AddressKey == addressKey {
			out = append(out, record)
		}
	}
	return out
}

// Subscribe calls changed with the latest revision after changes of the list, one call at a time and in order. The
// function it returns ends the calls; one that runs goes on.
func (r *Registry) Subscribe(changed func(revision uint64)) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := &subscriber{changed: changed, after: r.revision, stopped: atomic.Bool{}}
	r.subscribers = append(r.subscribers, s)
	return func() {
		s.stopped.Store(true)
		r.mu.Lock()
		defer r.mu.Unlock()
		r.subscribers = slices.DeleteFunc(r.subscribers, func(other *subscriber) bool { return other == s })
	}
}

package problems

import (
	"cmp"
	"slices"
	"time"
)

// Why is why a connection was not read.
type Why string

// Watched says that a connection was read; the others are why one was not.
const (
	Watched      Why = ""
	NotStarted   Why = "not started"
	Asleep       Why = "asleep"
	NotConnected Why = "not connected"
	NotReadable  Why = "not readable"
	// LeftOff is of a connection that a person disconnected: the host holds it until they connect it. One that the host holds for its plugin is not.
	LeftOff Why = "left off"
	// PluginOff is of a connection whose plugin the person turned off.
	PluginOff Why = "turned off"
)

// chosen says that a time in which a connection is not read is the person's own choice.
func (w Why) chosen() bool { return w == LeftOff || w == PluginOff }

// Connection names one connection of a plugin.
type Connection struct{ Plugin, ID string }

// Gap is a time in which a connection was not read. To is zero while it lasts, and From is zero for one that began
// before the application did.
type Gap struct {
	From, To time.Time
	Why      Why
}

// The bounds of the gaps of one connection, which are kept as long as what has resolved: one that begins within
// adjacentGap of the end of the last is that one.
const (
	maxGaps     = 100
	adjacentGap = time.Minute
)

// The two producers that the registry judges otherwise than the rest: the states of the connections are the reading
// itself, and nothing says that the checks read anew after a sleep of the machine.
const (
	connectionsName = "connections"
	checksName      = "checks"
)

// watch is what is held of the reading of one connection.
type watch struct {
	gaps []Gap
	// lostAt is when the gap that lasts was begun, or taken up again.
	lostAt time.Time
	// unread is set from a sleep of the machine until the connection is read again.
	unread bool
}

func (w *watch) open() bool { return w != nil && len(w.gaps) != 0 && w.gaps[len(w.gaps)-1].To.IsZero() }

// lose begins a gap, unless one lasts.
func (w *watch) lose(why Why, now time.Time) bool {
	if w.open() {
		// What was lost and is then disconnected is left off, the whole of it.
		last := &w.gaps[len(w.gaps)-1]
		switch {
		case why.chosen() && !last.Why.chosen() && last.Why != NotStarted:
			last.Why = why
			return true
		// Connected again by a press that came to nothing: what was left off is over, and this is a loss.
		case why == NotConnected && last.Why == LeftOff:
			last.To = now
			w.gaps, w.lostAt = append(w.gaps, Gap{From: now, To: time.Time{}, Why: why}), now
			w.trim(now)
			return true
		}
		return false
	}
	// A gap that a person chose is not taken up again by a loss that follows it, nor a loss that is over by their choice.
	if n := len(w.gaps); n != 0 && !why.chosen() && w.gaps[n-1].Why != NotStarted && !w.gaps[n-1].Why.chosen() && now.Sub(w.gaps[n-1].To) <= adjacentGap {
		w.gaps[n-1].To, w.lostAt = time.Time{}, now
		return true
	}
	w.gaps, w.lostAt = append(w.gaps, Gap{From: now, To: time.Time{}, Why: why}), now
	w.trim(now)
	return true
}

func (w *watch) trim(now time.Time) {
	w.gaps = slices.DeleteFunc(w.gaps, func(g Gap) bool { return over(g, now) })
	w.gaps = slices.Delete(w.gaps, 0, max(len(w.gaps)-maxGaps, 0))
}

// over says that a gap ended too long ago to be kept.
func over(g Gap, now time.Time) bool { return !g.To.IsZero() && !g.To.Add(resolvedKept).After(now) }

// Watching says what a read of the states of the connections, asked for at asked, found of one: [Watched], or why it
// was not read. What was asked for before the machine woke says nothing.
func (r *Registry) Watching(plugin, connection string, missing Why, asked time.Time) {
	if connection == "" {
		return
	}
	_ = r.mutate(func(now time.Time) bool {
		// A sleep that was said may not have happened, or been said after its wake: a read that is asked for while the
		// monotonic clock has long run on was not made asleep.
		if r.asleep && r.mono()-r.sleptMono > awakeAfter {
			r.wake(r.sleptAt)
		}
		if r.asleep || asked.Before(r.wokeAt) {
			return false
		}
		of := Connection{plugin, connection}
		if w := r.watches[of]; w != nil {
			r.read(w, missing, now)
		} else {
			r.begin(of, missing, now)
		}
		return false
	})
}

// begin takes the first word of a connection. mu is held.
func (r *Registry) begin(of Connection, missing Why, now time.Time) {
	// Of a connection that was removed only a read of it begins anew: what still says that it is not there, as of
	// a plugin that was uninstalled, adds nothing.
	if missing != Watched && r.gone[removal{of.Plugin, of.ID}]+r.gone[removal{of.Plugin, ""}] != 0 {
		return
	}
	first := Gap{From: time.Time{}, To: time.Time{}, Why: NotStarted}
	if missing == Watched {
		first.To = now
	}
	r.watches[of] = &watch{gaps: []Gap{first}, unread: false}
	r.changed = true
}

// read takes what a read found of a connection that is watched already. mu is held.
func (r *Registry) read(w *watch, missing Why, now time.Time) {
	was := w.unread || w.open()
	if missing != NotReadable {
		w.unread = false
	}
	switch {
	case missing != Watched:
		r.changed = w.lose(missing, now) || r.changed
	case w.open():
		w.gaps[len(w.gaps)-1].To = now
		w.trim(now)
		r.changed = true
	}
	// Only what ends a gap or a wait can prove something.
	if was && !w.unread && !w.open() {
		r.release(now)
	}
}

// Slept says that the machine goes to sleep: nothing is read until each connection is read again.
func (r *Registry) Slept() {
	_ = r.mutate(func(now time.Time) bool {
		r.sleep(now)
		r.sleptAt, r.sleptMono = now, r.mono()
		return false
	})
}

// sleep begins the gaps of a sleep that began at from. mu is held.
func (r *Registry) sleep(from time.Time) {
	r.asleep = true
	// The connection with no name holds the sleeps alone.
	if r.watches[Connection{}] == nil { //nolint:exhaustruct // Of no connection.
		r.watches[Connection{}] = &watch{} //nolint:exhaustruct // Of no connection.
	}
	for of, w := range r.watches {
		w.unread = true
		// The sleeps alone are told to nobody.
		if w.lose(Asleep, from) && of.ID != "" {
			r.changed = true
		}
	}
}

// Woke says that the machine woke, and settles what came due meanwhile. The gaps of the connections last until each is
// read.
func (r *Registry) Woke() {
	_ = r.mutate(func(now time.Time) bool {
		r.wake(now)
		r.release(now)
		return false
	})
}

// wake ends a sleep at at. mu is held.
func (r *Registry) wake(at time.Time) {
	r.asleep, r.wokeAt = false, at
	if host := r.watches[Connection{}]; host.open() { //nolint:exhaustruct // Of no connection.
		host.gaps[len(host.gaps)-1].To = at
		host.unread = false
	}
}

// awakeAfter is how long the monotonic clock runs on after [Registry.Slept] before a read says the machine is awake.
const awakeAfter = time.Minute

// sleepJump is how far the wall clock runs ahead of the monotonic one, between two changes, for a sleep that nothing
// told of.
const sleepJump = 10 * time.Second

// notice takes a sleep that nothing told of from the clocks: the monotonic one stands still while the machine sleeps.
// mu is held.
func (r *Registry) notice(now time.Time) {
	mono := r.mono()
	if !r.lastWall.IsZero() {
		if slept := now.Sub(r.lastWall) - (mono - r.lastMono); slept > sleepJump {
			if !r.asleep {
				r.sleep(r.lastWall)
			}
			r.wake(r.lastWall.Add(slept))
		}
	}
	r.lastWall, r.lastMono = now, mono
}

// Gaps are, by connection, the times in which it was not read that lasted until since or later, the oldest first.
func (r *Registry) Gaps(since time.Time) map[Connection][]Gap {
	r.settleDue()
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	out := map[Connection][]Gap{}
	for of, w := range r.watches {
		if of.ID == "" {
			continue
		}
		for _, g := range w.gaps {
			if g.To.IsZero() || !g.To.Before(since) && !over(g, now) {
				out[of] = append(out[of], g)
			}
		}
	}
	return out
}

// Lines are the gaps that are said, of the connections that were not read since since against the person's will: not one
// they left off or that was never read, and none of a connection whose own row says it.
func (r *Registry) Lines(since time.Time) map[Connection][]Gap {
	out := r.Gaps(since)
	r.mu.Lock()
	defer r.mu.Unlock()
	for source, items := range r.sources {
		if source.Name != connectionsName {
			continue
		}
		for _, it := range items {
			if it.said.Subject.Kind == SubjectConnection {
				delete(out, Connection{it.said.Subject.Plugin, it.said.Subject.Connection})
			}
		}
	}
	for of, gaps := range out {
		gaps = slices.DeleteFunc(gaps, func(g Gap) bool { return g.Why == NotStarted || g.Why.chosen() })
		if len(gaps) == 0 {
			delete(out, of)
		} else {
			out[of] = gaps
		}
	}
	return out
}

// Lost are the connections that are lost now and that the number of open problems says nothing of, in order, and when
// the oldest of those losses began: connections that are not read against the person's will and have no row of their own
// that is counted there. A loss that was taken up again began then, and one that a sleep of the machine hid begins at
// the wake.
func (r *Registry) Lost() ([]Connection, time.Time) {
	r.settleDue()
	r.mu.Lock()
	defer r.mu.Unlock()
	counted := map[Connection]bool{}
	for source, items := range r.sources {
		if source.Name != connectionsName {
			continue
		}
		for _, it := range items {
			row := it.shown
			if row != nil && row.Subject.Kind == SubjectConnection && !putAway(row) && !isUnsure(row) && !row.Note() {
				counted[Connection{row.Subject.Plugin, row.Subject.Connection}] = true
			}
		}
	}
	var since time.Time
	var lost []Connection
	for of, w := range r.watches {
		if of.ID == "" || !w.open() || counted[of] {
			continue
		}
		if why := w.gaps[len(w.gaps)-1].Why; why == NotStarted || why.chosen() {
			continue
		}
		if began := later(w.lostAt, r.wokeAt); len(lost) == 0 || began.Before(since) {
			since = began
		}
		lost = append(lost, of)
	}
	slices.SortFunc(lost, func(a, b Connection) int {
		return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.ID, b.ID))
	})
	return lost, since
}

// watchOf is the reading of the connection that a record is of, or nil for one that nothing was told of. mu is held.
func (r *Registry) watchOf(id identity, record *Record) *watch {
	plugin, connection := ownerOf(record, id.source)
	if connection == "" {
		return nil
	}
	return r.watches[Connection{plugin, connection}]
}

// sees says that what a source says of a record now is of a reading that is under way. mu is held.
func (r *Registry) sees(id identity, record *Record) bool {
	w := r.watchOf(id, record)
	return !r.asleep && (w == nil || !w.unread && (id.source.Name == connectionsName || !w.open()))
}

// gapsOf are the gaps that hide when a record resolved. The states of a connection are read while it is not
// connected: only a sleep hides them. mu is held.
func (r *Registry) gapsOf(id identity, it *item) []Gap {
	w := r.watchOf(id, &it.said)
	if w == nil || id.source.Name == connectionsName {
		w = r.watches[Connection{}] //nolint:exhaustruct // Of no connection.
	}
	if w == nil {
		return nil
	}
	return w.gaps
}

// lastGap is the latest gap that began before the record was cleared, or false. mu is held.
func (r *Registry) lastGap(id identity, it *item) (Gap, bool) {
	gaps := r.gapsOf(id, it)
	for i := len(gaps) - 1; i >= 0; i-- {
		if gaps[i].Why != NotStarted && !gaps[i].From.After(it.clearedAt) {
			return gaps[i], true
		}
	}
	return Gap{}, false //nolint:exhaustruct // Of no gap.
}

// judge says what is known of the times of a record that was cleared at clearedAt. mu is held.
func (r *Registry) judge(id identity, it *item) {
	it.after = time.Time{}
	checked := id.source.Name == checksName
	// A check's objects are known to be as it says when they were last read anew, whatever its source says after.
	seen := it.seenAt
	if checked {
		seen = later(it.openedAt, it.readAt)
	}
	for _, g := range r.gapsOf(id, it) {
		if g.Why == NotStarted || g.From.After(it.clearedAt) {
			continue
		}
		if g.To.IsZero() || g.To.After(it.openedAt) {
			it.openUnknown = true
			if checked {
				it.after = later(g.From, seen)
				continue
			}
		}
		if it.after.IsZero() && (g.To.IsZero() || g.To.After(seen)) {
			it.after = later(g.From, seen)
		}
	}
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// blocked says that the clear of a record proves nothing yet: its connection is not read, or it is a check's and its
// objects were not read anew after the last gap. mu is held.
func (r *Registry) blocked(id identity, it *item) bool {
	w := r.watchOf(id, &it.said)
	if r.asleep || w != nil && (w.unread || id.source.Name != connectionsName && w.open()) {
		return true
	}
	// A connection that was on its way has answered once its own watch is closed: a read of another says nothing of it.
	if id.source.Name == connectionsName && it.proof == unproven && (w == nil || w.open()) {
		return true
	}
	// A check's object must have been read anew, and after the machine woke. A gap that is forgotten proves nothing.
	if !it.needsRead {
		return false
	}
	g, gapped := r.lastGap(id, it)
	since := later(g.From, r.wokeAt)
	return !gapped || !it.fresh || it.clearRead.Before(since.Truncate(time.Second))
}

// release takes the clears that now prove something: they resolved, as far as is known, now. mu is held.
func (r *Registry) release(now time.Time) {
	proved := func(id identity, it *item) bool {
		if !it.blind || r.blocked(id, it) {
			return false
		}
		switch g, gapped := r.lastGap(id, it); {
		case it.after.IsZero() && it.proof == unproven:
			// Seen failing then, and well only now.
			it.after = it.clearedAt
		case it.after.IsZero() && gapped:
			it.after = g.From
		}
		it.blind, it.clearedAt = false, now
		return true
	}
	for id := range r.cooling {
		proved(id, r.sources[id.source][id.key])
	}
	for id, it := range r.held {
		if proved(id, it) {
			delete(r.held, id)
			r.keepResolved(id, it, now)
			r.changed = true
		}
	}
}

// Proof is what a check's clear of one record stands on. An object of a provider without versions is at another one
// where its facts differ.
type Proof struct {
	// Fresh says that the object was judged clear at a version which the provider gave and the finding had not fired on,
	// and ClearReadAt when that version was read.
	Fresh       bool
	ClearReadAt time.Time
	// ReadAt is when the latest version that the finding fired on was read.
	ReadAt time.Time
	// Never says that nothing tells one version of the object from another, so that nothing more will be known.
	Never bool
}

// Proofs says what the clears of records of source stand on, by key. A check reads its subject alone. A source says
// this after it stops saying records, and again when it learns more.
func (r *Registry) Proofs(source Source, proofs map[string]Proof) {
	_ = r.mutate(func(now time.Time) bool {
		for key, proof := range proofs {
			id := identity{source, key}
			it := r.held[id]
			if live := r.sources[source][key]; live != nil {
				if live.coolUntil.IsZero() {
					continue
				}
				it = live
			}
			if it == nil {
				continue
			}
			it.fresh, it.clearRead, it.readAt = proof.Fresh, proof.ClearReadAt, proof.ReadAt
			r.judge(id, it)
			if proof.Never && it.needsRead {
				it.proof = unproven
				delete(r.held, id)
			}
		}
		r.release(now)
		return false
	})
}

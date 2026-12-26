package problems

import (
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
)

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
	// unread is set from a sleep of the machine until the connection is read again.
	unread bool
}

func (w *watch) open() bool { return w != nil && len(w.gaps) != 0 && w.gaps[len(w.gaps)-1].To.IsZero() }

// lose begins a gap, unless one lasts.
func (w *watch) lose(why Why, now time.Time) bool {
	if w.open() {
		return false
	}
	if n := len(w.gaps); n != 0 && w.gaps[n-1].Why != NotStarted && now.Sub(w.gaps[n-1].To) <= adjacentGap {
		w.gaps[n-1].To = time.Time{}
		return true
	}
	w.gaps = append(w.gaps, Gap{From: now, To: time.Time{}, Why: why})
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
		if r.asleep || asked.Before(r.wokeAt) {
			return false
		}
		of := Connection{plugin, connection}
		w := r.watches[of]
		if w == nil {
			// Of a connection that was removed only a read of it begins anew: what still says that it is not there, as of
			// a plugin that was uninstalled, adds nothing.
			if missing != Watched && r.gone[removal{plugin, connection}]+r.gone[removal{plugin, ""}] != 0 {
				return false
			}
			first := Gap{From: time.Time{}, To: time.Time{}, Why: NotStarted}
			if missing == Watched {
				first.To = now
			}
			r.watches[of] = &watch{gaps: []Gap{first}, unread: false}
			r.changed = true
			return false
		}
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
		return false
	})
}

// Slept says that the machine goes to sleep: nothing is read until each connection is read again.
func (r *Registry) Slept() {
	_ = r.mutate(func(now time.Time) bool {
		r.sleep(now)
		return false
	})
}

// sleep begins the gaps of a sleep. mu is held.
func (r *Registry) sleep(now time.Time) {
	r.asleep, r.sleptAt = true, now
	// The connection with no name holds the sleeps alone.
	if r.watches[Connection{}] == nil { //nolint:exhaustruct // Of no connection.
		r.watches[Connection{}] = &watch{} //nolint:exhaustruct // Of no connection.
	}
	for _, w := range r.watches {
		w.unread = true
		r.changed = w.lose(Asleep, now) || r.changed
	}
}

// Woke says that the machine woke, and settles what came due meanwhile. The gaps of the connections last until each is
// read.
func (r *Registry) Woke() {
	_ = r.mutate(func(now time.Time) bool {
		// A sleep that nothing told of is one all the same.
		if !r.asleep {
			r.sleep(now)
		}
		r.asleep, r.wokeAt = false, now
		if host := r.watches[Connection{}]; host.open() { //nolint:exhaustruct // Of no connection.
			host.gaps[len(host.gaps)-1].To = now
			host.unread = false
			r.changed = true
		}
		return false
	})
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

// judge says of a record that its source stops saying now whether that proves anything, and what is known of its
// times. mu is held.
func (r *Registry) judge(id identity, it *item, now time.Time) {
	w := r.watchOf(id, &it.said)
	it.blind = r.asleep || w != nil && (w.unread || id.source.Name != connectionsName && w.open()) ||
		id.source.Name == checksName && !r.sleptAt.IsZero() && !it.openedAt.After(r.sleptAt)
	// The states of a connection are read while it is not connected: only a sleep hides them.
	if w == nil || id.source.Name == connectionsName {
		w = r.watches[Connection{}] //nolint:exhaustruct // Of no connection.
	}
	it.after = time.Time{}
	if w == nil {
		return
	}
	for _, g := range w.gaps {
		if g.Why == NotStarted {
			continue
		}
		if g.To.IsZero() || g.To.After(it.openedAt) {
			it.openUnknown = true
		}
		if it.after.IsZero() && (g.To.IsZero() || g.To.After(it.seenAt)) {
			it.after = g.From
			if it.seenAt.After(g.From) {
				it.after = it.seenAt
			}
		}
	}
}

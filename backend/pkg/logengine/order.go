package logengine

import (
	"math"
	"slices"
	"time"
	"unsafe"
)

const (
	// holdTime is how long a line of a log of several sources is held, so that one that was written before it and comes after it can go first.
	holdTime = 150 * time.Millisecond
	// maxSkew is how far the clock of a source may run ahead of the others before it is no measure for them, in microseconds.
	maxSkew = 150_000
	// maxHeld and maxHeldText bound the lines that wait. Past them the oldest go, due or not.
	maxHeld     = 10_000
	maxHeldText = 16 << 20
	// longestWait is how long the first lines of a log wait for the sources that send what they already held, and how long that of a source that joins late is collected.
	longestWait = 3 * time.Second
	// noKey is less than every key.
	noKey = math.MinInt64
)

// order puts the lines of several sources in the order that they were written in, as far as that can be known of lines that are still coming. The lines of one source are never
// reordered. A line has a key: its time, or the key of the line before it in its source when it has none or an older one. It is held for holdTime, and when it is due every line
// goes whose key is not after its own, in the order of the keys. A line that comes too late for its place goes behind what went before it, with its own time.
//
// A source whose clock runs ahead of the others sets no such bound, as it would hurry their lines out before those between them had come. Its lines go when they are due.
//
// The rules are those of the log view of packages/kit (orderStage.ts and openingHold.ts).
type order struct {
	// out takes the lines in their order.
	out func(entry)
	// active are the sources that have lines here.
	active []*source
	// count and text are the lines held and their bytes.
	count, text int
	arrivals    uint64
	// lastKey is the key of the line that came last, and last the source of the line that went last.
	lastKey int64
	last    *source
	newest  []int64 // Room for bound to sort in.
}

func newOrder(out func(entry)) order {
	return order{out: out, active: nil, count: 0, text: 0, arrivals: 0, lastKey: 0, last: nil, newest: nil}
}

// held is a line that waits.
type held struct {
	entry

	key     int64
	due     time.Time
	arrival uint64
}

// queue is the part of a source that is the order's.
type queue struct {
	held []held
	// newest is the key of the newest line that the source ever had here.
	newest int64
	// late is a source whose first line came when the log had lines, and whose replay was not shown yet. What such a source already held is older than what is shown, so
	// it is collected and goes as one block behind a marker, rather than line by line between newer ones.
	late bool
	// collecting is true while the replay comes: replay is where it begins in held, and since when it began to come.
	collecting bool
	replay     int
	since      time.Time
}

func (o *order) size() int64 { return int64(o.text) + int64(o.count)*int64(unsafe.Sizeof(held{})) } //nolint:exhaustruct // Its size alone.

func (o *order) full() bool { return o.count > maxHeld || o.text > maxHeldText }

func (o *order) add(e entry, now time.Time) {
	s := e.from
	if s.collecting && e.flags&FlagReplay == 0 {
		o.join(s)
	}
	key := max(e.time, s.newest)
	if e.time == 0 {
		key = s.newest
		if key == noKey {
			key = o.lastKey
		}
	}
	s.newest, o.lastKey = key, key
	if len(s.held) == 0 {
		o.active = append(o.active, s)
	}
	if s.late && !s.collecting && e.flags&FlagReplay != 0 {
		s.collecting, s.replay, s.since = true, len(s.held), now
	}
	s.held = append(s.held, held{entry: e, key: key, due: now.Add(holdTime), arrival: o.arrivals})
	o.arrivals++
	o.count++
	o.text += len(e.text)
	if o.full() {
		o.joinAll()
	}
}

// join lets go of all that a collecting source has: the lines before its replay, the marker and the replay.
func (o *order) join(s *source) {
	s.collecting, s.late = false, false
	for i, count := 0, len(s.held); i < count; i++ {
		if i == s.replay {
			o.out(entry{text: nil, time: int64(count - i), from: s, level: 0, format: 0, flags: FlagJoined, marks: marks{spans: nil, styles: nil, read: true}})
		}
		o.take(s)
	}
}

func (o *order) joinAll() {
	for _, s := range slices.Clone(o.active) {
		if s.collecting {
			o.join(s)
		}
	}
}

// release lets go of what is due.
func (o *order) release(now time.Time) {
	for _, s := range slices.Clone(o.active) {
		if s.collecting && (s.replayed() || now.Sub(s.since) >= longestWait) {
			o.join(s)
		}
	}
	bound, usual := o.bound(now)
	o.merge(func(s *source) bool {
		next := &s.held[0]
		return !s.collecting && (next.key <= bound || o.full() || (s.newest > usual && !next.due.After(now)))
	})
}

// flush lets go of everything.
func (o *order) flush() {
	o.joinAll()
	o.merge(func(*source) bool { return true })
}

// merge lets go of the lines of the sources whose next line may go, the earliest key first.
func (o *order) merge(may func(*source) bool) {
	for {
		var next *source
		for _, s := range o.active {
			if may(s) && (next == nil || o.before(s, next)) {
				next = s
			}
		}
		if next == nil {
			return
		}
		o.take(next)
	}
}

// before says whether the next line of a goes before that of b. Of lines with one key the source that went last goes on, so that what it wrote in one moment stays together. A
// line with no time has only borrowed its key and gives no such right: it goes by arrival.
func (o *order) before(a, b *source) bool {
	x, y := &a.held[0], &b.held[0]
	switch {
	case x.key != y.key:
		return x.key < y.key
	case a == o.last && x.time != 0:
		return true
	case b == o.last && y.time != 0:
		return false
	}
	return x.arrival < y.arrival
}

// bound returns the largest key of the lines that are due, and the newest key that a source may have without running ahead of the others. A source that does sets no bound.
func (o *order) bound(now time.Time) (int64, int64) {
	o.newest = o.newest[:0]
	for _, s := range o.active {
		if !s.collecting {
			o.newest = append(o.newest, s.newest)
		}
	}
	if len(o.newest) == 0 {
		return noKey, noKey
	}
	slices.Sort(o.newest)
	usual := o.newest[len(o.newest)/2] + maxSkew
	bound := int64(noKey)
	for _, s := range o.active {
		if s.collecting || s.newest > usual {
			continue
		}
		for i := range s.held {
			if s.held[i].due.After(now) {
				break
			}
			bound = max(bound, s.held[i].key)
		}
	}
	return bound, usual
}

func (o *order) take(s *source) {
	next := s.held[0].entry
	s.held[0].text = nil // The array behind held may stay a while.
	s.held = s.held[1:]
	if len(s.held) == 0 {
		s.held = nil
		o.active = slices.DeleteFunc(o.active, func(each *source) bool { return each == s })
	}
	o.count--
	o.text -= len(next.text)
	o.last = s
	o.out(next)
}

// wake is the next time at which something is due though nothing comes, and zero when nothing is held.
func (o *order) wake() time.Time {
	var at time.Time
	for _, s := range o.active {
		next := s.held[0].due
		if s.collecting {
			next = s.since.Add(longestWait)
		}
		if at.IsZero() || next.Before(at) {
			at = next
		}
	}
	return at
}

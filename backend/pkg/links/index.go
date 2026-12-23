package links

import (
	"cmp"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// Index is the live key index of the host. It is the feed of keys that the ingest tells what its sources follow ([graphextract.KeyFeed]) and the [Reader] that the hub joins live ends
// through. It is safe for concurrent use, has no goroutine and no timer, and calls the handler of changes and nothing else.
type Index struct {
	limits Limits
	// mu guards shards, the connections of the index, and is held for the map alone. list is the same connections in order, which a lookup reads without a lock.
	mu     sync.RWMutex
	shards map[connection]*shard
	list   atomic.Pointer[[]*shard]
	closed atomic.Bool
	// clock numbers the changes of the connections, so that a connection that was let go of and made again never says a number it said before.
	clock atomic.Uint64
	// first is the oldest session still admitted after the person turned history off.
	first atomic.Uint64
	// total and resources are what every connection holds, in the account of the index and in resources.
	total     atomic.Int64
	resources atomic.Int64
	notify    atomic.Pointer[func(Change)]
}

// connection names a connection of a plugin.
type connection struct {
	plugin     string
	connection string
}

var (
	_ graphextract.KeyFeed = (*Index)(nil)
	_ Reader               = (*Index)(nil)
)

// New returns an empty index that holds at most what the limits allow.
func New(limits Limits) *Index {
	x := &Index{
		limits: limits, mu: sync.RWMutex{}, shards: make(map[connection]*shard), list: atomic.Pointer[[]*shard]{}, closed: atomic.Bool{},
		first: atomic.Uint64{}, total: atomic.Int64{}, resources: atomic.Int64{}, notify: atomic.Pointer[func(Change)]{},
	}
	x.publish()
	return x
}

// OnChange sets the function that is told when what the index holds of a connection changes: a key began or ended, or a list of a type ended or failed (see [Change]). It is called from the
// goroutine of the source that fed the index, after the index has let go of its locks, and must return at once and call nothing that could wait for the source, the host or a plugin. A
// frame that changed nothing and moved no phase tells nothing, and a listing tells its keys when it ends and not while it is under way. A nil function tells nobody.
func (x *Index) OnChange(handler func(Change)) {
	if handler == nil {
		x.notify.Store(nil)
		return
	}
	x.notify.Store(&handler)
}

// Close lets go of everything the index holds, and ignores every frame that comes after it, and every read answers nothing. It starts nothing and has nothing to wait for: the index has
// no goroutine. Calling it again does nothing.
func (x *Index) Close() {
	if x.closed.Swap(true) {
		return
	}
	x.clear()
}

// ForgetAll releases the whole index when history is switched off. Sessions numbered through the last one issued
// before the switch may still be draining, but none of their frames can recreate a cell.
func (x *Index) ForgetAll(through uint64) {
	x.first.Store(through + 1)
	x.clear()
}

func (x *Index) clear() {
	x.mu.Lock()
	shards := *x.list.Load()
	clear(x.shards)
	x.publish()
	x.mu.Unlock()
	for _, sh := range shards {
		sh.mu.Lock()
		for _, c := range sh.cells {
			sh.dropCell(c, nil)
		}
		sh.dead = true
		sh.mu.Unlock()
	}
}

// publish makes the list of connections that a read walks, from the map. The caller holds mu.
func (x *Index) publish() {
	shards := slices.SortedFunc(maps.Values(x.shards), func(a, b *shard) int {
		return cmp.Or(cmp.Compare(a.plugin, b.plugin), cmp.Compare(a.connection, b.connection))
	})
	x.list.Store(&shards)
}

// find returns the connection that a plugin and a name name, or nil.
func (x *Index) find(plugin, name string) *shard {
	x.mu.RLock()
	defer x.mu.RUnlock()
	return x.shards[connection{plugin: plugin, connection: name}]
}

// lockShard returns the connection of a source with its lock held, and makes it when create says to. A connection that was let go of while this waited for it is not returned: the
// registry is told, and the connection is found or made again.
func (x *Index) lockShard(plugin, name string, create bool) *shard {
	key := connection{plugin: plugin, connection: name}
	for {
		sh := x.find(plugin, name)
		if sh == nil {
			if !create {
				return nil
			}
			x.mu.Lock()
			if x.closed.Load() {
				x.mu.Unlock()
				return nil
			}
			if sh = x.shards[key]; sh == nil {
				sh = newShard(x, plugin, name)
				x.shards[key] = sh
				x.publish()
			}
			x.mu.Unlock()
		}
		sh.mu.Lock()
		if !sh.dead {
			return sh
		}
		sh.mu.Unlock()
		x.retire(sh)
	}
}

// retire takes a connection that was let go of out of the registry, if it is still there.
func (x *Index) retire(sh *shard) {
	key := connection{plugin: sh.plugin, connection: sh.connection}
	x.mu.Lock()
	if x.shards[key] == sh {
		delete(x.shards, key)
		x.publish()
	}
	x.mu.Unlock()
}

// apply runs one frame of a source on the type it follows, with the lock of its connection held, and tells the handler what it changed once the lock is let go. create says that the frame
// makes the type when the source has not: only the frames that begin to follow it do.
func (x *Index) apply(source graphextract.KeySource, create bool, run func(sh *shard, c *cell, changed *kindSet) bool) {
	if x.closed.Load() {
		return
	}
	sh := x.lockShard(source.Plugin, source.Connection, create)
	if sh == nil {
		return
	}
	changed := &kindSet{kinds: nil}
	moved := false
	if source.Session >= x.first.Load() {
		if c := sh.claim(source, create, changed); c != nil {
			dropped := c.dropped
			moved = run(sh, c, changed)
			if moved || c.dropped != dropped || len(changed.kinds) > 0 {
				sh.version = x.clock.Add(1)
			}
		}
	}
	sh.dead = len(sh.cells) == 0
	dead := sh.dead
	sh.mu.Unlock()
	if dead {
		x.retire(sh)
	}
	if handler := x.notify.Load(); handler != nil {
		if kinds := changed.sorted(); moved || len(kinds) > 0 {
			(*handler)(Change{Plugin: source.Plugin, Connection: source.Connection, Type: source.Type, Kinds: kinds, State: moved})
		}
	}
}

// Follow says that a source follows a type: the index holds it as cold until a list of it begins. A source that follows a type that an older source followed takes it over.
func (x *Index) Follow(source graphextract.KeySource) {
	x.apply(source, true, func(*shard, *cell, *kindSet) bool { return false })
}

// Begin says that a list of a unit of the type starts. The members the list names are held as they arrive, and what it does not name is let go when it ends complete.
func (x *Index) Begin(source graphextract.KeySource, unit string) {
	x.apply(source, true, func(sh *shard, c *cell, _ *kindSet) bool {
		if c.listing == 0 {
			c.dropped = 0
		}
		u := sh.unit(c, unit)
		if u == nil {
			c.listing++
			c.omitted++
			return false
		}
		if !u.listing {
			c.listing++
		}
		u.gen++
		u.listing = true
		return false
	})
}

// Part holds the members a list names, each with the keys it carries now.
func (x *Index) Part(source graphextract.KeySource, unit string, members []graphextract.KeyMember) {
	wired := wireOf(members)
	x.apply(source, false, func(sh *shard, c *cell, changed *kindSet) bool {
		u := c.units[unit]
		if u == nil && c.omitted > 0 {
			for i := range wired {
				if len(wired[i].keys) > 0 {
					c.dropped++
				}
			}
			return false
		}
		if changed != nil && u != nil && u.listing {
			changed = &u.pending
		}
		for i := range wired {
			sh.put(c, unit, &wired[i], changed)
		}
		return false
	})
}

// End ends the list of a unit. A complete list lets go of the resources of the unit that no part of it named. The type is indexed as of the time the list was made.
func (x *Index) End(source graphextract.KeySource, unit string, complete bool, listed time.Time) {
	x.apply(source, false, func(sh *shard, c *cell, changed *kindSet) bool {
		u := c.units[unit]
		if u == nil && c.omitted == 0 {
			return false
		}
		c.last = listState{indexed: true, failed: false, whole: complete, listedAt: listed}
		if u == nil {
			c.omitted--
			c.listing--
			return true
		}
		if u.listing {
			c.listing--
		}
		sh.finishUnit(c, u, changed)
		return true
	})
}

// EndPoll commits a single result for the type. An omitted scope of a whole poll has an empty new generation,
// just as if the source had begun that unit and sent no parts for it.
func (x *Index) EndPoll(source graphextract.KeySource, whole bool, listed time.Time) {
	x.apply(source, false, func(sh *shard, c *cell, changed *kindSet) bool {
		if c.listing == 0 {
			c.dropped = 0
		}
		c.last = listState{indexed: true, failed: false, whole: whole, listedAt: listed}
		for _, u := range c.units {
			if whole && !u.listing {
				u.gen++
			}
			sh.finishUnit(c, u, changed)
		}
		c.listing, c.omitted = 0, 0
		return true
	})
}

func (sh *shard) finishUnit(c *cell, u *unit, changed *kindSet) {
	if c.last.whole {
		sh.sweep(u, changed)
	}
	changed.take(&u.pending)
	u.listing, u.last = false, c.last
	sh.releaseUnit(c, u)
}

// FailPoll also covers a failure to open the session, before any unit was known. It keeps the time and keys of the last list.
func (x *Index) FailPoll(source graphextract.KeySource) {
	x.apply(source, false, func(sh *shard, c *cell, changed *kindSet) bool {
		moved := !c.last.failed || c.listing > 0
		c.last.failed = true
		for _, u := range c.units {
			if u.listing {
				changed.take(&u.pending)
				u.listing = false
				sh.releaseUnit(c, u)
			}
		}
		c.listing, c.omitted = 0, 0
		return moved
	})
}

// Update applies the changes of a source of updates to a unit: the members that appeared or changed with the keys they carry now, and the members that went.
func (x *Index) Update(source graphextract.KeySource, unit string, upserts []graphextract.KeyMember, removes []graphextract.KeyGone) {
	wired := wireOf(upserts)
	x.apply(source, false, func(sh *shard, c *cell, changed *kindSet) bool {
		for i := range wired {
			sh.put(c, unit, &wired[i], changed)
		}
		for _, gone := range removes {
			if id, found := sh.find(c, gone.Scope, gone.Name); found {
				sh.evict(c, id, changed)
			}
		}
		return false
	})
}

// Reset says that the source stopped observing a unit. What the index holds stays as the last seen. A list that ends in a reset failed, and so does a unit that lost its place; the
// reset that ends every list of a polled source (stopped) is the gap between two lists, and changes nothing.
func (x *Index) Reset(source graphextract.KeySource, unit string, reason graphhistory.ResetReason) {
	x.apply(source, false, func(sh *shard, c *cell, changed *kindSet) bool {
		u := c.units[unit]
		switch {
		case u == nil && c.omitted > 0:
			c.omitted--
			c.listing--
		case u == nil:
			if !c.last.indexed || c.last.failed || reason == graphhistory.ResetStopped {
				return false
			}
		case u.listing:
			changed.take(&u.pending)
			c.listing--
			u.listing, u.last.failed = false, true
			sh.releaseUnit(c, u)
		case u.last.indexed && !u.last.failed && reason != graphhistory.ResetStopped:
			u.last.failed = true
		default:
			return false
		}
		c.last.failed = true
		return true
	})
}

// Forget says that the source ended: what it fed is let go, and so is the connection when nothing else of it is held. A source that a newer one replaced forgets nothing of the newer one.
func (x *Index) Forget(source graphextract.KeySource) {
	x.apply(source, false, func(sh *shard, c *cell, changed *kindSet) bool {
		sh.dropCell(c, changed)
		return true
	})
}

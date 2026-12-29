package links

import (
	"cmp"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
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

// apply runs one frame of a source on the type it follows, with the lock of its connection held, and tells the handler what it changed once the lock is let go. claim finds the type, or
// makes it, and create says that it may make the connection for it.
func (x *Index) apply(source graphextract.KeySource, create bool, claim func(sh *shard, changed *kindSet) *cell, run func(sh *shard, c *cell, changed *kindSet) bool) {
	if x.closed.Load() {
		return
	}
	sh := x.lockShard(source.Plugin, source.Connection, create)
	if sh == nil {
		return
	}
	var changed *kindSet
	if x.notify.Load() != nil {
		changed = &kindSet{kinds: nil}
	}
	moved := false
	if c := claim(sh, changed); c != nil {
		moved = run(sh, c, changed)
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

// begun runs a frame that begins to follow the type when the source has not: it takes the type over from an older source, and keeps of what that one fed the scopes that keeps names.
func (x *Index) begun(source graphextract.KeySource, keeps func(scope string) bool, run func(sh *shard, c *cell, changed *kindSet) bool) {
	x.apply(source, true, func(sh *shard, changed *kindSet) *cell {
		if source.Session < x.first.Load() {
			return nil
		}
		return sh.claim(source, keeps, changed)
	}, run)
}

// told runs a frame of the source that holds the type. What an ended source says late, or one that a newer one replaced, is ignored and makes no type.
func (x *Index) told(source graphextract.KeySource, run func(sh *shard, c *cell, changed *kindSet) bool) {
	x.apply(source, false, func(sh *shard, _ *kindSet) *cell {
		if c := sh.cells[source.Type]; c != nil && c.session == source.Session {
			return c
		}
		return nil
	}, run)
}

// Follow says that a source follows a type: the index holds it as cold until a list of it begins. A source that follows a type that an older source followed takes it over, and what the older one
// fed is let go, but for the scopes that keeps names: those stay as the last that was seen, and are listed until a list of the new source ends.
func (x *Index) Follow(source graphextract.KeySource, keeps func(scope string) bool) {
	x.begun(source, keeps, func(*shard, *cell, *kindSet) bool { return false })
}

// Begin says that a list of the type names a unit. The members the list names are held as they arrive.
func (x *Index) Begin(source graphextract.KeySource, unit string) {
	x.begun(source, nil, func(sh *shard, c *cell, _ *kindSet) bool {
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
	x.told(source, func(sh *shard, c *cell, changed *kindSet) bool {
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

// End ends the list of the type, all its units together. What was not named since the list began is not known to be there now: a whole list lets go of it, in the units that it did not begin
// too, and one that was not whole keeps it as the last that was seen, until a whole one ends or it is settled.
func (x *Index) End(source graphextract.KeySource, whole bool, listed time.Time) {
	x.told(source, func(sh *shard, c *cell, changed *kindSet) bool {
		if c.listing == 0 {
			c.dropped = 0
		}
		c.last = listState{indexed: true, failed: false, whole: whole, listedAt: listed}
		for _, u := range c.units {
			if !u.listing {
				u.gen++
			}
			sh.finishUnit(c, u, whole || c.settle, changed)
		}
		c.listing, c.omitted, c.settle, c.taken = 0, 0, false, false
		return true
	})
}

// finishUnit ends what a list said of a unit, and lets go of what is not named since when sweep says so.
func (sh *shard) finishUnit(c *cell, u *unit, sweep bool, changed *kindSet) {
	if sweep {
		sh.sweep(u, changed)
	}
	changed.take(&u.pending)
	u.listing = false
	sh.releaseUnit(c, u)
}

// Suspend says that the source does not vouch for the type any more: a list of it failed, also before any unit was known, or it lost its place. What the index holds stays as the last that was
// seen, with the time of the last list. A type of updates that nothing was listed of is as it was, not known yet.
func (x *Index) Suspend(source graphextract.KeySource) {
	x.told(source, func(sh *shard, c *cell, changed *kindSet) bool {
		if !c.polled && !c.last.indexed && c.listing == 0 {
			return false
		}
		moved := !c.last.failed || c.listing > 0 || c.taken
		sh.suspend(c, changed)
		return moved
	})
}

func (sh *shard) suspend(c *cell, changed *kindSet) {
	for _, u := range c.units {
		if !u.listing {
			u.gen++
		}
		sh.finishUnit(c, u, c.settle, changed)
		u.gen++
	}
	c.last.failed = true
	c.listing, c.omitted, c.settle, c.taken = 0, 0, false, false
}

// Settle lets go of what is held as last seen: what neither the last list, nor an update after it, named, and all that is held when the source has not listed the type since it was suspended. It is
// for whoever follows the type now. While a list is under way that is not known yet, and is let go of when the list ends, however it ends.
func (x *Index) Settle(plugin, connection, typ string) {
	source := graphextract.KeySource{Plugin: plugin, Connection: connection, Type: typ, Session: 0, Polled: false}
	x.apply(source, false, func(sh *shard, _ *kindSet) *cell { return sh.cells[typ] }, func(sh *shard, c *cell, changed *kindSet) bool {
		if c.listing > 0 {
			c.settle = true
			return false
		}
		for _, u := range c.units {
			sh.finishUnit(c, u, true, changed)
		}
		return false
	})
}

// Update applies the changes of a source of updates to a unit: the members that went, and then the members that appeared or changed with the keys they carry now.
func (x *Index) Update(source graphextract.KeySource, unit string, upserts []graphextract.KeyMember, removes []graphextract.KeyGone) {
	wired := wireOf(upserts)
	x.told(source, func(sh *shard, c *cell, changed *kindSet) bool {
		for _, gone := range removes {
			if id, found := sh.find(c, gone.Scope, gone.Name); found {
				sh.evict(c, id, changed)
			}
		}
		for i := range wired {
			sh.put(c, unit, &wired[i], changed)
		}
		return false
	})
}

// Forget says that the source ended: what it fed is let go, and so is the connection when nothing else of it is held. A source that a newer one replaced forgets nothing of the newer one.
func (x *Index) Forget(source graphextract.KeySource) {
	x.told(source, func(sh *shard, c *cell, changed *kindSet) bool {
		sh.dropCell(c, changed)
		return true
	})
}

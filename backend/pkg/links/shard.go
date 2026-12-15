package links

import (
	"bytes"
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
)

// What a connection holds is kept in tables of fixed-size records that name each other by number, so that a key costs the bytes of its entries and no more than the one text of its value
// that is shared: a resource is a record with its name and the entries of its keys, a value is a record with the resources that carry a key of it, and the types, the scopes, the kinds
// and the relationships are texts that are held once (see [strTable]).

// nameKey finds a resource of a connection by what names it.
type nameKey struct {
	typ   uint32
	scope uint32
	name  string
}

// posting is a resource that holds a value or refers to it: the relationship, as the number of its text, is zero when it holds the value.
type posting struct {
	res uint32
	rel uint32
}

// value is a kind and a value that some resource of the connection carries a key of, as the digest of both, with the resources that carry it. It is held while one does.
type value struct {
	digest Digest
	kind   uint32
	posts  []posting
}

// keyEntry is a key of a resource: the value it names, its relationship, and where its posting is in the list of the value, so that a key ends without a search of the list.
type keyEntry struct {
	value uint32
	rel   uint32
	pos   uint32
}

// resource is a resource that bears keys. Its entries are ordered by the digest of the value and then the text of the relationship, which is the order a frame's keys are put in, so
// that two sets of keys are compared in one pass.
type resource struct {
	name  string
	typ   uint32
	scope uint32
	gen   uint32
	pos   uint32
	unit  *unit
	keys  []keyEntry
}

// unit is a population of a type that a source lists as one: a scope, or the whole type, as the history names it. A listing of it bumps its generation, a resource that the listing names
// takes it, and the resources that do not are the ones that a complete listing closes.
type unit struct {
	gen      uint32
	listing  bool
	indexed  bool
	failed   bool
	whole    bool
	listedAt time.Time
	members  []uint32
	dropped  int
	// pending are the kinds of the keys that began or ended in the parts of the listing that is under way: they are told when it ends, with the rest of what it changed, and not while it is
	// under way.
	pending kindSet
}

// cell is what a source follows of a connection: a type, and the units it lists it by. The session is the source that follows it, so that the end of one source is never taken for the end
// of the one that replaced it.
type cell struct {
	typ     string
	typID   uint32
	session uint64
	polled  bool
	units   map[string]*unit
}

// shard is one connection's index. Everything in it is guarded by mu, which is a leaf: nothing is called while it is held.
type shard struct {
	mu         sync.RWMutex
	index      *Index
	plugin     string
	connection string
	// dead says that the connection was let go of: no frame is applied to it, and the registry has removed it or is about to.
	dead     bool
	cells    map[string]*cell
	strs     strTable
	res      []resource
	free     []uint32
	names    map[nameKey]uint32
	values   []value
	vfree    []uint32
	byDigest map[Digest]uint32
	count    int
	used     int64
}

func newShard(index *Index, plugin, connection string) *shard {
	return &shard{
		mu: sync.RWMutex{}, index: index, plugin: plugin, connection: connection, dead: false, cells: make(map[string]*cell), strs: newStrTable(),
		res: []resource{{name: "", typ: 0, scope: 0, gen: 0, pos: 0, unit: nil, keys: nil}}, free: nil, names: make(map[nameKey]uint32),
		values: []value{{digest: Digest{}, kind: 0, posts: nil}}, vfree: nil, byDigest: make(map[Digest]uint32), count: 0, used: 0,
	}
}

// wireKey is a key of a frame, ready to be applied: the digest is made before the connection's lock is taken.
type wireKey struct {
	digest Digest
	kind   string
	rel    string
}

// wireMember is a member of a frame, ready to be applied, with its keys in order and none twice.
type wireMember struct {
	scope string
	name  string
	keys  []wireKey
}

func compareWire(a, b *wireKey) int {
	return cmp.Or(bytes.Compare(a.digest[:], b.digest[:]), strings.Compare(a.rel, b.rel))
}

// wireOf prepares the members of a frame: the digest of each key, in the order the index keeps them in, and a key the member names twice once. It takes no lock and keeps nothing of
// the frame: the texts are copied when a resource is held.
func wireOf(members []graphextract.KeyMember) []wireMember {
	wired := make([]wireMember, len(members))
	for i := range members {
		keys := make([]wireKey, len(members[i].Keys))
		for j, key := range members[i].Keys {
			keys[j] = wireKey{digest: DigestOf(key.Kind, key.Value), kind: key.Kind, rel: key.Relationship}
		}
		slices.SortFunc(keys, func(a, b wireKey) int { return compareWire(&a, &b) })
		keys = slices.CompactFunc(keys, func(a, b wireKey) bool { return compareWire(&a, &b) == 0 })
		wired[i] = wireMember{scope: members[i].Scope, name: members[i].Name, keys: keys}
	}
	return wired
}

// kindSet collects the kinds of the keys that began or ended in a frame, for the change it tells. A nil set collects nothing.
type kindSet struct {
	kinds []string
}

func (s *kindSet) add(kind string) {
	if s != nil && !slices.Contains(s.kinds, kind) {
		s.kinds = append(s.kinds, kind)
	}
}

// take adds the kinds of another set to this one, and empties the other.
func (s *kindSet) take(other *kindSet) {
	if s != nil {
		for _, kind := range other.kinds {
			s.add(kind)
		}
	}
	other.kinds = nil
}

func (s *kindSet) sorted() []string {
	if s == nil || len(s.kinds) == 0 {
		return nil
	}
	slices.Sort(s.kinds)
	return s.kinds
}

// charge puts what the connection holds on the account of the connection and of the index.
func (sh *shard) charge(delta int64) {
	sh.used += delta
	sh.index.total.Add(delta)
}

// fits says whether the connection and the index have room for a resource that costs need, which is the bytes of its keys and of itself if it is a new one.
func (sh *shard) fits(need int64, newResource bool) bool {
	limits := &sh.index.limits
	if sh.used+need > limits.ConnectionBytes || sh.index.total.Load()+need > limits.TotalBytes {
		return false
	}
	return !newResource || (sh.count < limits.ConnectionResources && sh.index.resources.Load() < int64(limits.TotalResources))
}

// claim finds the cell that the source follows, for a frame of the source. A frame of a source that is older than the one that holds the type is ignored; a source that begins to follow
// a type that an older source held takes it over, and what the older one fed is let go. Only a source that begins (create) takes a cell, so that what an ended source says late makes none.
func (sh *shard) claim(source graphextract.KeySource, create bool, changed *kindSet) *cell {
	c := sh.cells[source.Type]
	switch {
	case c != nil && c.session == source.Session:
		return c
	case c != nil && c.session > source.Session, !create:
		return nil
	}
	if c != nil {
		sh.dropCell(c, changed)
	}
	typID, added := sh.strs.intern(source.Type)
	sh.charge(added)
	c = &cell{typ: source.Type, typID: typID, session: source.Session, polled: source.Polled, units: make(map[string]*unit)}
	sh.cells[source.Type] = c
	return c
}

// unit returns the unit of a cell, and makes it when the cell has none of the name.
func (c *cell) unit(name string) *unit {
	u := c.units[name]
	if u == nil {
		u = &unit{gen: 0, listing: false, indexed: false, failed: false, whole: false, listedAt: time.Time{}, members: nil, dropped: 0, pending: kindSet{kinds: nil}}
		c.units[name] = u
	}
	return u
}

// find returns the number of the resource of a cell that a scope and a name name.
func (sh *shard) find(c *cell, scope, name string) (uint32, bool) {
	sid, held := sh.strs.lookup(scope)
	if !held {
		return 0, false
	}
	id, found := sh.names[nameKey{typ: c.typID, scope: sid, name: name}]
	return id, found
}

// put sets the keys of a member of a unit to the keys it names, as a frame of the source says them: the complete set. A member that names none holds none, and is no resource. A member
// that holds what it held is only taken by the listing that names it.
func (sh *shard) put(c *cell, u *unit, m *wireMember, changed *kindSet) {
	id, found := sh.find(c, m.scope, m.name)
	if len(m.keys) == 0 {
		if found {
			sh.remove(id, changed)
		}
		return
	}
	if found {
		r := &sh.res[id]
		if r.unit == u && sh.sameKeys(r, m.keys) {
			r.gen = u.gen
			return
		}
		sh.dropKinds(r, m.keys, changed)
		moved := r.unit != u
		sh.dropKeys(id, nil)
		if moved || !sh.fits(sh.keysCost(m.keys), false) {
			sh.remove(id, nil)
			if moved {
				sh.add(c, u, m, nil)
				return
			}
			u.dropped++
			return
		}
		sh.res[id].gen = u.gen
		sh.addKeys(id, m.keys, nil)
		return
	}
	sh.add(c, u, m, changed)
}

// sameKeys says whether a resource holds the keys that a member names.
func (sh *shard) sameKeys(r *resource, keys []wireKey) bool {
	if len(r.keys) != len(keys) {
		return false
	}
	for i := range keys {
		held := r.keys[i]
		if sh.values[held.value].digest != keys[i].digest || sh.strs.get(held.rel) != keys[i].rel {
			return false
		}
	}
	return true
}

// dropKinds adds to the change the kinds of the keys that a resource holds and the keys named do not both have.
func (sh *shard) dropKinds(r *resource, keys []wireKey, changed *kindSet) {
	if changed == nil {
		return
	}
	i, j := 0, 0
	for i < len(r.keys) && j < len(keys) {
		held := &r.keys[i]
		order := cmp.Or(bytes.Compare(sh.values[held.value].digest[:], keys[j].digest[:]), strings.Compare(sh.strs.get(held.rel), keys[j].rel))
		switch {
		case order == 0:
			i++
			j++
		case order < 0:
			changed.add(sh.strs.get(sh.values[held.value].kind))
			i++
		default:
			changed.add(keys[j].kind)
			j++
		}
	}
	for ; i < len(r.keys); i++ {
		changed.add(sh.strs.get(sh.values[r.keys[i].value].kind))
	}
	for ; j < len(keys); j++ {
		changed.add(keys[j].kind)
	}
}

// keysCost is what keys cost to hold: the entries, and a value for each digest that nothing holds a key of yet.
func (sh *shard) keysCost(keys []wireKey) int64 {
	cost := int64(len(keys)) * costKey
	for i := range keys {
		if i > 0 && keys[i].digest == keys[i-1].digest {
			continue
		}
		if _, held := sh.byDigest[keys[i].digest]; !held {
			cost += costValue
		}
	}
	return cost
}

// add holds a resource that is not held, if there is room: what does not fit is counted in its unit and left out.
func (sh *shard) add(c *cell, u *unit, m *wireMember, changed *kindSet) {
	if !sh.fits(costResource+int64(len(m.name))+sh.keysCost(m.keys), true) {
		u.dropped++
		return
	}
	scope, added := sh.strs.intern(m.scope)
	sh.charge(added)
	var id uint32
	if n := len(sh.free); n > 0 {
		id, sh.free = sh.free[n-1], sh.free[:n-1]
	} else {
		id = ref(len(sh.res))
		sh.res = append(sh.res, resource{name: "", typ: 0, scope: 0, gen: 0, pos: 0, unit: nil, keys: nil})
	}
	name := strings.Clone(m.name)
	sh.res[id] = resource{name: name, typ: c.typID, scope: scope, gen: u.gen, pos: ref(len(u.members)), unit: u, keys: nil}
	u.members = append(u.members, id)
	sh.names[nameKey{typ: c.typID, scope: scope, name: name}] = id
	sh.count++
	sh.index.resources.Add(1)
	sh.charge(costResource + int64(len(name)))
	sh.addKeys(id, m.keys, changed)
}

// addKeys posts the keys of a resource, in the order they are given in.
func (sh *shard) addKeys(id uint32, keys []wireKey, changed *kindSet) {
	entries := make([]keyEntry, len(keys))
	for i := range keys {
		vid := sh.valueFor(keys[i].digest, keys[i].kind)
		rel, added := sh.strs.intern(keys[i].rel)
		sh.charge(added + costKey)
		v := &sh.values[vid]
		entries[i] = keyEntry{value: vid, rel: rel, pos: ref(len(v.posts))}
		v.posts = append(v.posts, posting{res: id, rel: rel})
		changed.add(keys[i].kind)
	}
	sh.res[id].keys = entries
}

// valueFor returns the number of the value of a digest, which it holds if nothing held it.
func (sh *shard) valueFor(digest Digest, kind string) uint32 {
	if vid, held := sh.byDigest[digest]; held {
		return vid
	}
	var vid uint32
	if n := len(sh.vfree); n > 0 {
		vid, sh.vfree = sh.vfree[n-1], sh.vfree[:n-1]
	} else {
		vid = ref(len(sh.values))
		sh.values = append(sh.values, value{digest: Digest{}, kind: 0, posts: nil})
	}
	kindID, added := sh.strs.intern(kind)
	sh.charge(added + costValue)
	sh.values[vid] = value{digest: digest, kind: kindID, posts: nil}
	sh.byDigest[digest] = vid
	return vid
}

// dropKeys ends every key of a resource.
func (sh *shard) dropKeys(id uint32, changed *kindSet) {
	for i := range sh.res[id].keys {
		sh.unpost(id, i, changed)
	}
	sh.res[id].keys = nil
}

// unpost ends the i'th key of a resource: its posting is swapped out of the list of its value by the last, which is told where it is now, and a value that nothing carries is let go.
func (sh *shard) unpost(id uint32, i int, changed *kindSet) {
	held := sh.res[id].keys[i]
	v := &sh.values[held.value]
	last := len(v.posts) - 1
	if int(held.pos) != last {
		moved := v.posts[last]
		v.posts[held.pos] = moved
		for j := range sh.res[moved.res].keys {
			entry := &sh.res[moved.res].keys[j]
			if entry.value == held.value && entry.rel == moved.rel {
				entry.pos = held.pos
				break
			}
		}
	}
	v.posts = v.posts[:last]
	changed.add(sh.strs.get(v.kind))
	sh.charge(-costKey - sh.strs.release(held.rel))
	if last == 0 {
		delete(sh.byDigest, v.digest)
		sh.charge(-costValue - sh.strs.release(v.kind))
		*v = value{digest: Digest{}, kind: 0, posts: nil}
		sh.vfree = append(sh.vfree, held.value)
	}
}

// remove lets go of a resource and its keys.
func (sh *shard) remove(id uint32, changed *kindSet) {
	sh.dropKeys(id, changed)
	r := &sh.res[id]
	delete(sh.names, nameKey{typ: r.typ, scope: r.scope, name: r.name})
	u := r.unit
	last := len(u.members) - 1
	if int(r.pos) != last {
		moved := u.members[last]
		u.members[r.pos] = moved
		sh.res[moved].pos = r.pos
	}
	u.members = u.members[:last]
	sh.charge(-costResource - int64(len(r.name)) - sh.strs.release(r.scope))
	*r = resource{name: "", typ: 0, scope: 0, gen: 0, pos: 0, unit: nil, keys: nil}
	sh.free = append(sh.free, id)
	sh.count--
	sh.index.resources.Add(-1)
}

// sweep lets go of the resources of a unit that the listing which ended did not name: a complete listing closes what it leaves out. It goes from the last, which a removal swaps into
// the place of the one it removes, so that every resource is looked at once.
func (sh *shard) sweep(u *unit, changed *kindSet) {
	for i := len(u.members) - 1; i >= 0; i-- {
		if id := u.members[i]; sh.res[id].gen != u.gen {
			sh.remove(id, changed)
		}
	}
}

// dropCell lets go of a type that a source followed, with every resource that bears keys of it.
func (sh *shard) dropCell(c *cell, changed *kindSet) {
	for _, u := range c.units {
		for len(u.members) > 0 {
			sh.remove(u.members[len(u.members)-1], changed)
		}
	}
	sh.charge(-sh.strs.release(c.typID))
	delete(sh.cells, c.typ)
}

// state says what the index knows of a type: it is listing while a unit is, failed when one failed and none is listing, indexed when every unit that was listed ended, and cold when
// none has. It is as old as its oldest unit, and exhaustive only if each unit's last list was.
func (sh *shard) state(c *cell) TypeState {
	state := TypeState{Plugin: sh.plugin, Connection: sh.connection, Type: c.typ, Phase: Cold, Polled: c.polled, ListedAt: time.Time{}, Whole: true, Resources: 0, Dropped: 0}
	listing, failed, indexed := false, false, false
	for _, u := range c.units {
		state.Resources += len(u.members)
		state.Dropped += u.dropped
		listing, failed = listing || u.listing, failed || u.failed
		if !u.indexed {
			continue
		}
		indexed = true
		state.Whole = state.Whole && u.whole
		if state.ListedAt.IsZero() || u.listedAt.Before(state.ListedAt) {
			state.ListedAt = u.listedAt
		}
	}
	switch {
	case listing:
		state.Phase = Listing
	case failed:
		state.Phase = Failed
	case indexed:
		state.Phase = Indexed
	}
	state.Whole = state.Whole && indexed
	return state
}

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
	// incarnation is what the source said of the object with its keys (see [Index.Entry]).
	incarnation string
}

// listState is the last result of a listing of a type.
type listState struct {
	indexed  bool
	failed   bool
	whole    bool
	listedAt time.Time
}

// unit is a population of a type that a source lists as one: a scope, or the whole type, as the history names it. A listing of it bumps its generation, a resource that the listing names
// takes it, and the resources that do not are the ones that a whole listing closes. The generation is bumped too when the source stops vouching for what it said.
type unit struct {
	name    string
	gen     uint32
	listing bool
	members []uint32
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
	last    listState
	// listing counts open units, including those whose metadata did not fit (omitted). No name of an omitted unit is retained.
	listing int
	omitted int
	dropped int
	// taken says that another source took the type over and has listed none of it yet: what is held is what the one before it fed.
	taken bool
	// settle says that what the listing under way does not name is let go of when it ends, whole or not (see [Index.Settle]).
	settle bool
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
	scope       string
	name        string
	incarnation string
	keys        []wireKey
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
		wired[i] = wireMember{scope: members[i].Scope, name: members[i].Name, incarnation: members[i].Incarnation, keys: keys}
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
	if other == nil {
		return
	}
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

// claim finds the cell of the type for a source that begins to follow it, or to list it. A source that is older than the one that holds the type is given none. One that is newer takes the type
// over: what the older one fed is let go, but for the scopes that keeps names.
func (sh *shard) claim(source graphextract.KeySource, keeps func(scope string) bool, changed *kindSet) *cell {
	c := sh.cells[source.Type]
	switch {
	case c != nil && c.session == source.Session:
		return c
	case c != nil && c.session > source.Session:
		return nil
	case c != nil && keeps != nil && c.last.indexed:
		sh.narrow(c, keeps, changed)
		sh.suspend(c, changed)
		c.session, c.polled, c.taken = source.Session, source.Polled, true
		return c
	case c != nil:
		sh.dropCell(c, changed)
	}
	if _, held := sh.strs.lookup(source.Type); !held && !sh.fits(costText+int64(len(source.Type)), false) {
		return nil
	}
	typID, added := sh.strs.intern(source.Type)
	sh.charge(added)
	c = &cell{
		typ: sh.strs.get(typID), typID: typID, session: source.Session, polled: source.Polled, units: make(map[string]*unit),
		last: listState{indexed: false, failed: false, whole: false, listedAt: time.Time{}}, listing: 0, omitted: 0, dropped: 0, taken: false, settle: false,
	}
	sh.cells[c.typ] = c
	return c
}

// narrow lets go of the resources of a type in the scopes that keeps does not name.
func (sh *shard) narrow(c *cell, keeps func(scope string) bool, changed *kindSet) {
	kept := make(map[uint32]bool)
	for _, u := range c.units {
		for i := len(u.members) - 1; i >= 0; i-- {
			id := u.members[i]
			scope := sh.res[id].scope
			stays, asked := kept[scope]
			if !asked {
				stays = keeps(sh.strs.get(scope))
				kept[scope] = stays
			}
			if !stays {
				sh.remove(id, changed)
			}
		}
	}
}

// unit holds a unit only if the account has room for it and its name.
func (sh *shard) unit(c *cell, name string) *unit {
	if u := c.units[name]; u != nil {
		return u
	}
	cost := costUnit + int64(len(name))
	if !sh.fits(cost, false) {
		return nil
	}
	u := &unit{
		name: strings.Clone(name), gen: 0, listing: false, members: nil, pending: kindSet{kinds: nil},
	}
	c.units[u.name] = u
	sh.charge(cost)
	return u
}

func (sh *shard) releaseUnit(c *cell, u *unit) {
	if !u.listing && len(u.members) == 0 {
		delete(c.units, u.name)
		sh.charge(-costUnit - int64(len(u.name)))
	}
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
func (sh *shard) put(c *cell, name string, m *wireMember, changed *kindSet) {
	id, found := sh.find(c, m.scope, m.name)
	if len(m.keys) == 0 {
		if found {
			sh.evict(c, id, changed)
		}
		return
	}
	if !found {
		if !sh.add(c, name, m, changed) {
			c.dropped++
		}
		return
	}
	r := &sh.res[id]
	if r.unit.name == name && sh.sameKeys(r, m.keys) {
		r.gen = r.unit.gen
		if r.incarnation != m.incarnation {
			// Another object at the name is a change of the entry, though it carries the same keys.
			for i := range m.keys {
				changed.add(m.keys[i].kind)
			}
			sh.reincarnate(r, m.incarnation)
		}
		return
	}

	// Admission is decided after releasing the old keys. Only a successful replacement changes the symmetric difference;
	// a refusal ends every old key and starts none of the proposed ones.
	var delta, ended *kindSet
	var differences, removals [4]string
	if changed != nil {
		delta, ended = &kindSet{kinds: differences[:0]}, &kindSet{kinds: removals[:0]}
		sh.dropKinds(r, m.keys, delta)
	}
	if sh.replace(c, id, name, m, ended) {
		changed.take(delta)
	} else {
		c.dropped++
		changed.take(ended)
	}
}

func (sh *shard) replace(c *cell, id uint32, name string, m *wireMember, ended *kindSet) bool {
	r := &sh.res[id]
	if r.unit.name != name {
		sh.evict(c, id, ended)
		return sh.add(c, name, m, nil)
	}
	sh.dropKeys(id, ended)
	if !sh.fits(sh.keysCost("", m.keys), false) {
		sh.evict(c, id, nil)
		return false
	}
	r.gen = r.unit.gen
	sh.addKeys(id, m.keys, nil)
	sh.reincarnate(r, m.incarnation)
	return true
}

// reincarnate gives an entry the incarnation that was listed with its keys. The text is short and is charged as the name is; the bounds are on admission.
func (sh *shard) reincarnate(r *resource, incarnation string) {
	sh.charge(int64(len(incarnation)) - int64(len(r.incarnation)))
	r.incarnation = strings.Clone(incarnation)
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

// keysCost counts each missing digest and each new interned text once, even when the scope, kinds and relationships share a text.
func (sh *shard) keysCost(scope string, keys []wireKey) int64 {
	cost := int64(len(keys)) * costKey
	var scratch [8]string
	fresh := scratch[:0]
	include := func(text string) {
		if _, held := sh.strs.lookup(text); !held && !slices.Contains(fresh, text) {
			cost += costText + int64(len(text))
			fresh = append(fresh, text)
		}
	}
	include(scope)
	for i := range keys {
		include(keys[i].rel)
		if i > 0 && keys[i].digest == keys[i-1].digest {
			continue
		}
		if _, held := sh.byDigest[keys[i].digest]; !held {
			cost += costValue
			include(keys[i].kind)
		}
	}
	return cost
}

// add holds a resource that is not held, if there is room for it and its unit.
func (sh *shard) add(c *cell, unitName string, m *wireMember, changed *kindSet) bool {
	need := costResource + int64(len(m.name)+len(m.incarnation)) + sh.keysCost(m.scope, m.keys)
	if c.units[unitName] == nil {
		need += costUnit + int64(len(unitName))
	}
	if !sh.fits(need, true) {
		return false
	}
	u := sh.unit(c, unitName)
	if u == nil {
		return false
	}
	scope, added := sh.strs.intern(m.scope)
	sh.charge(added)
	var id uint32
	if n := len(sh.free); n > 0 {
		id, sh.free = sh.free[n-1], sh.free[:n-1]
	} else {
		id = ref(len(sh.res))
		sh.res = append(sh.res, resource{name: "", typ: 0, scope: 0, gen: 0, pos: 0, unit: nil, keys: nil, incarnation: ""})
	}
	name := strings.Clone(m.name)
	sh.res[id] = resource{name: name, typ: c.typID, scope: scope, gen: u.gen, pos: ref(len(u.members)), unit: u, keys: nil, incarnation: ""}
	u.members = append(u.members, id)
	sh.names[nameKey{typ: c.typID, scope: scope, name: name}] = id
	sh.count++
	sh.index.resources.Add(1)
	sh.charge(costResource + int64(len(name)))
	sh.addKeys(id, m.keys, changed)
	sh.reincarnate(&sh.res[id], m.incarnation)
	return true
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
	v.posts = trimSparse(v.posts[:last])
	changed.add(sh.strs.get(v.kind))
	sh.charge(-costKey - sh.strs.release(held.rel))
	if last == 0 {
		delete(sh.byDigest, v.digest)
		sh.charge(-costValue - sh.strs.release(v.kind))
		*v = value{digest: Digest{}, kind: 0, posts: nil}
		sh.vfree = append(sh.vfree, held.value)
	}
}

// trimSparse gives back a list's peak allocation when its population moves elsewhere. The gap between shrinking and growing amortizes the copy.
func trimSparse[T any](items []T) []T {
	if len(items) == 0 {
		return nil
	}
	if len(items) <= cap(items)/4 {
		return slices.Clone(items)
	}
	return items
}

// evict removes a single member outside a sweep, where the caller does not already release the unit.
func (sh *shard) evict(c *cell, id uint32, changed *kindSet) {
	u := sh.res[id].unit
	sh.remove(id, changed)
	sh.releaseUnit(c, u)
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
	u.members = trimSparse(u.members[:last])
	sh.charge(-costResource - int64(len(r.name)+len(r.incarnation)) - sh.strs.release(r.scope))
	*r = resource{name: "", typ: 0, scope: 0, gen: 0, pos: 0, unit: nil, keys: nil, incarnation: ""}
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
		sh.charge(-costUnit - int64(len(u.name)))
	}
	sh.charge(-sh.strs.release(c.typID))
	delete(sh.cells, c.typ)
}

// state says what the index knows of a type: it is listing while a unit is, or while the source that took it over has listed none of it, failed when the last list failed, indexed when it ended, and
// cold when none has.
func (sh *shard) state(c *cell) TypeState {
	state := TypeState{
		Plugin: sh.plugin, Connection: sh.connection, Type: c.typ, Phase: Cold, Polled: c.polled,
		ListedAt: c.last.listedAt, Whole: c.last.whole, Resources: 0, Dropped: c.dropped,
	}
	for _, u := range c.units {
		state.Resources += len(u.members)
	}
	switch {
	case c.listing > 0, c.taken:
		state.Phase = Listing
	case c.last.failed:
		state.Phase = Failed
	case c.last.indexed:
		state.Phase = Indexed
	}
	return state
}

package links

import (
	"cmp"
	"context"
	"slices"
)

// Reader is what the hub reads the live index through: the keys a resource carries, the resources that carry a value, and what the index knows of each type. It is the whole of what the
// hub is given of the index, and every answer is copied out of it. It answers for every connection that is open, whoever asks: what a caller may read is decided by its reach, which the
// hub applies to what it reads here. A resource that a lookup names is a resource of a connection that the caller may not be allowed to read, and the hub shows it as a stub or not at all.
type Reader interface {
	// Keys appends to into the keys that a resource carries, in no particular order, and reports whether the index holds the resource: one that bears no key is not held.
	Keys(resource Resource, into []Key) ([]Key, bool)
	// Lookup appends to into every resource of every connection that holds the key a digest names or refers to it, with the relationship it refers under, in no particular order.
	Lookup(digest Digest, into []Hit) []Hit
	// Holders fills a bounded page with holders (not references) from one connection. Start at zero and stop when next is zero.
	// A page examines at most len(page) postings, so an empty page can have a successor.
	// The index can change between pages. No caller code runs under its lock.
	Holders(ctx context.Context, plugin, connection string, digest Digest, offset int, page []Resource) (n, next int, err error)
	// States appends to into what the index knows of each type of each connection that bears keys, sorted by plugin, connection and type. A type that is not in the answer is not
	// followed for its keys; a type that is, and says it is cold, is one whose links are not known yet.
	States(into []TypeState) []TypeState
	// Generation is a number that changes whenever a key of a connection begins or ends, a type of it changes its phase or a listing ends, and zero for a connection the index does not hold. Two
	// reads of a connection that are between two equal numbers saw the same.
	Generation(plugin, connection string) uint64
}

// Keys appends the keys that a resource carries to into, as [Reader] says.
func (x *Index) Keys(resource Resource, into []Key) ([]Key, bool) {
	sh := x.find(resource.Plugin, resource.Connection)
	if sh == nil {
		return into, false
	}
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	c := sh.cells[resource.Type]
	if c == nil {
		return into, false
	}
	id, found := sh.find(c, resource.Scope, resource.Name)
	if !found {
		return into, false
	}
	for _, held := range sh.res[id].keys {
		v := &sh.values[held.value]
		into = append(into, Key{Kind: sh.strs.get(v.kind), Digest: v.digest, Relationship: sh.strs.get(held.rel)})
	}
	return into, true
}

// Lookup appends the resources that carry the key a digest names to into, as [Reader] says.
func (x *Index) Lookup(digest Digest, into []Hit) []Hit {
	for _, sh := range *x.list.Load() {
		into = sh.lookup(digest, into)
	}
	return into
}

// Holders reads just the requested shard. Do not collect other connections' postings even temporarily.
func (x *Index) Holders(ctx context.Context, plugin, connection string, digest Digest, offset int, page []Resource) (int, int, error) {
	sh := x.find(plugin, connection)
	if sh == nil || len(page) == 0 {
		return 0, 0, ctx.Err()
	}
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	vid, held := sh.byDigest[digest]
	if !held {
		return 0, 0, ctx.Err()
	}
	posts := sh.values[vid].posts
	n := 0
	end := min(len(posts), offset+len(page))
	for ; offset < end; offset++ {
		if err := ctx.Err(); err != nil {
			return 0, 0, err
		}
		p := posts[offset]
		if sh.strs.get(p.rel) != "" {
			continue
		}
		r := &sh.res[p.res]
		page[n] = Resource{Plugin: plugin, Connection: connection, Type: sh.strs.get(r.typ), Scope: sh.strs.get(r.scope), Name: r.name}
		n++
	}
	if offset < len(posts) {
		return n, offset, nil
	}
	return n, 0, ctx.Err()
}

// lookup appends the resources of the connection that carry the key a digest names.
func (sh *shard) lookup(digest Digest, into []Hit) []Hit {
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	vid, held := sh.byDigest[digest]
	if !held {
		return into
	}
	for _, p := range sh.values[vid].posts {
		r := &sh.res[p.res]
		into = append(into, Hit{
			Resource:     Resource{Plugin: sh.plugin, Connection: sh.connection, Type: sh.strs.get(r.typ), Scope: sh.strs.get(r.scope), Name: r.name},
			Relationship: sh.strs.get(p.rel),
		})
	}
	return into
}

// States appends what the index knows of each type that bears keys to into, as [Reader] says.
func (x *Index) States(into []TypeState) []TypeState {
	start := len(into)
	for _, sh := range *x.list.Load() {
		into = sh.states(into)
	}
	slices.SortFunc(into[start:], compareStates)
	return into
}

// State returns what the index knows of one type of one connection, and false for a type it is not told to follow.
func (x *Index) State(plugin, name, typ string) (TypeState, bool) {
	var none TypeState
	sh := x.find(plugin, name)
	if sh == nil {
		return none, false
	}
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	c := sh.cells[typ]
	if c == nil {
		return none, false
	}
	return sh.state(c), true
}

// states appends what the connection knows of each of its types.
func (sh *shard) states(into []TypeState) []TypeState {
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	for _, c := range sh.cells {
		into = append(into, sh.state(c))
	}
	return into
}

func compareStates(a, b TypeState) int {
	return cmp.Or(cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Connection, b.Connection), cmp.Compare(a.Type, b.Type))
}

// Generation says the number of the last change of a connection, as [Reader] says.
func (x *Index) Generation(plugin, connection string) uint64 {
	sh := x.find(plugin, connection)
	if sh == nil {
		return 0
	}
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	return sh.version
}

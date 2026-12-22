package toolcatalog

import (
	"crypto/sha256"
	"maps"
	"math/bits"
	"slices"
)

// What the fill keeps of a plugin's operations and actions is one fact for each id and content, with the connections that
// declare it, within the plugin's room: over any number of connections alike, no more than over one. What is past the room
// is counted, and read again when there is room.

// declarationKey names what one entry is made of: an id and its content.
type declarationKey struct{ id, content string }

func compareDeclarations(a, b declarationKey) int {
	return cmpStrings(a.id, a.content, b.id, b.content)
}

// digest is what an omission of the entry is counted by.
func (k declarationKey) digest() [sha256.Size]byte {
	var buffer [256]byte
	out := append(append(append(append(buffer[:0], "entry\x00"...), k.id...), 0), k.content...)
	return sha256.Sum256(out)
}

// connectionSet is a set of a plugin's connections, by their places in pluginFacts.
type connectionSet []uint64

// wordBits is how many places a word of a connectionSet holds.
const wordBits = 64

func (s *connectionSet) add(at int) {
	for len(*s) <= at/wordBits {
		*s = append(*s, 0)
	}
	(*s)[at/wordBits] |= 1 << (at % wordBits)
}

func (s connectionSet) remove(at int) {
	if at/wordBits < len(s) {
		s[at/wordBits] &^= 1 << (at % wordBits)
	}
}

func (s connectionSet) has(at int) bool {
	return at/wordBits < len(s) && s[at/wordBits]&(1<<(at%wordBits)) != 0
}

func (s connectionSet) empty() bool {
	return !slices.ContainsFunc(s, func(word uint64) bool { return word != 0 })
}

func (s connectionSet) intersects(other connectionSet) bool {
	for i := range min(len(s), len(other)) {
		if s[i]&other[i] != 0 {
			return true
		}
	}
	return false
}

// intersection are the connections that both sets have.
func intersection(a, b connectionSet) connectionSet {
	out := make(connectionSet, min(len(a), len(b)))
	for i := range out {
		out[i] = a[i] & b[i]
	}
	return out
}

// common is how many connections both sets have.
func (s connectionSet) common(other connectionSet) int {
	var count int
	for i := range min(len(s), len(other)) {
		count += bits.OnesCount64(s[i] & other[i])
	}
	return count
}

// heldFact is one operation or action as the connections of on declare it.
type heldFact struct {
	typ      string // "" for the operation that has no type
	face     string
	facet    *ResourceFacet // as if nothing of the type's actions were missing
	keywords []string
	op       string // "" for an action
	action   *actionFact
	on       connectionSet
}

// pluginFacts is what the fill keeps of one plugin's operations and actions.
type pluginFacts struct {
	connections []string // the places of the connection sets
	places      map[string]int
	types       map[string]map[declarationKey]*heldFact // by type, so that a read of one walks its own
	count       int
	// cut counts what was cut for room, and split are the ids of which a content was kept and another cut: the kept one
	// takes its suffix all the same.
	cut, split omissions
	// added counts the facts added since the room was last applied. stale says that a connection that may have had facts cut
	// is gone.
	added int
	stale bool
}

// factsOf is what is kept of plugin, made if there is none. publish is held.
func (b *Builder) factsOf(plugin string) *pluginFacts {
	f := b.fill.facts[plugin]
	if f == nil {
		f = &pluginFacts{
			connections: nil, places: map[string]int{}, types: map[string]map[declarationKey]*heldFact{}, count: 0,
			cut: omissions{keys: nil, more: 0}, split: omissions{keys: nil, more: 0}, added: 0, stale: false,
		}
		b.fill.facts[plugin] = f
	}
	return f
}

func (f *pluginFacts) place(connection string) int {
	at, known := f.places[connection]
	if !known {
		at = len(f.connections)
		f.places[connection] = at
		f.connections = append(f.connections, connection)
	}
	return at
}

// put says that connection declares fact under key.
func (f *pluginFacts) put(connection string, key declarationKey, fact heldFact) {
	of := f.types[fact.typ]
	if of == nil {
		of = map[declarationKey]*heldFact{}
		f.types[fact.typ] = of
	}
	kept := of[key]
	if kept == nil {
		if fact.action != nil {
			// Its own copy, so that the list it was read in is not kept for it.
			action := *fact.action
			fact.action = &action
		}
		kept = &fact
		of[key] = kept
		f.count++
		f.added++
	}
	kept.on.add(f.place(connection))
}

// drop takes back what connection declares of a type: its actions, its operations or both. It says whether there was any.
func (f *pluginFacts) drop(connection, typ string, actions, ops bool) bool {
	at, known := f.places[connection]
	if !known {
		return false
	}
	var dropped bool
	for key, fact := range f.types[typ] {
		if wanted := fact.action != nil && actions || fact.action == nil && ops; !wanted || !fact.on.has(at) {
			continue
		}
		dropped = true
		if fact.on.remove(at); fact.on.empty() {
			f.forget(typ, key)
		}
	}
	return dropped
}

func (f *pluginFacts) forget(typ string, key declarationKey) {
	delete(f.types[typ], key)
	f.count--
	if len(f.types[typ]) == 0 {
		delete(f.types, typ)
	}
}

// forgetRoute drops what was read of a connection that is gone. publish is held.
func (b *Builder) forgetRoute(route resourceRoute) {
	if facts := b.fill.facts[route.plugin]; facts != nil {
		for _, t := range b.fill.routes[route].types {
			facts.drop(route.connection, t.id, true, true)
		}
		facts.drop(route.connection, "", false, true)
		facts.stale = true
	}
	delete(b.fill.routes, route)
	delete(b.fill.failed, route)
	b.changed(route.plugin)
}

// visibility is which connections' facts a publication shows: the operations of every one that is held, and the actions of
// those that were not marked since they were read.
type visibility struct{ ops, actions connectionSet }

// shows is the one test of what is published, of what takes room and of whether there is room.
func (v visibility) shows(fact *heldFact) bool { return fact.on.intersects(v.of(fact)) }

func (v visibility) of(fact *heldFact) connectionSet {
	if fact.action != nil {
		return v.actions
	}
	return v.ops
}

func (v visibility) equal(other visibility) bool {
	return slices.Equal(v.ops, other.ops) && slices.Equal(v.actions, other.actions)
}

// visibilityLocked is what a publication over inventory shows of plugin's facts. publish and mu are held.
func (b *Builder) visibilityLocked(plugin string, facts *pluginFacts, inventory Inventory) visibility {
	var out visibility
	var configured map[string]bool
	if inventory.Complete {
		configured = make(map[string]bool, len(inventory.Configured[plugin]))
		for _, id := range inventory.Configured[plugin] {
			configured[id] = true
		}
	}
	for at, connection := range facts.connections {
		route := resourceRoute{plugin, connection}
		state := b.fill.routes[route]
		if state == nil || configured != nil && !configured[connection] {
			continue
		}
		out.ops.add(at)
		if b.markOf(route) <= state.seen {
			out.actions.add(at)
		}
	}
	return out
}

func (b *Builder) visibility(plugin string, facts *pluginFacts, inventory Inventory) visibility {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.visibilityLocked(plugin, facts, inventory)
}

// trimHeld applies each plugin's room over inventory to what was added since it was last applied. publish is held.
func (b *Builder) trimHeld(inventory Inventory) {
	for plugin, facts := range b.fill.facts {
		if facts.added > 0 {
			b.trim(plugin, facts, inventory)
		}
	}
}

type keyedFact struct {
	key  declarationKey
	fact *heldFact
}

// trim keeps the first facts by id that a publication shows, as many as the plugin's room. What it takes from a type is
// read again when there is room, and the type says until then that it lacks some. publish is held.
func (b *Builder) trim(plugin string, facts *pluginFacts, inventory Inventory) {
	b.trims++
	facts.added = 0
	if facts.count <= b.limits.perPlugin {
		return
	}
	all := make([]keyedFact, 0, facts.count)
	for _, of := range facts.types {
		for key, fact := range of {
			all = append(all, keyedFact{key, fact})
		}
	}
	slices.SortFunc(all, func(x, y keyedFact) int { return compareDeclarations(x.key, y.key) })
	visible := b.visibility(plugin, facts, inventory)
	var fit int
	var last string // the id of the last fact kept
	for _, one := range all {
		shown := visible.shows(one.fact)
		if shown && fit < b.limits.perPlugin {
			fit++
			last = one.key.id
			continue
		}
		if shown {
			facts.cut.addKey(one.key.digest())
			if last == one.key.id {
				facts.split.add(last)
			}
		}
		b.cutFrom(plugin, facts, one.fact)
		facts.forget(one.fact.typ, one.key)
	}
	b.changed(plugin)
}

// cutFrom marks the type of fact, for each connection that declares it, to be read again when there is room; one that lost
// an action says until then that it lacks some. publish is held.
func (b *Builder) cutFrom(plugin string, facts *pluginFacts, fact *heldFact) {
	for at, connection := range facts.connections {
		state := b.fill.routes[resourceRoute{plugin, connection}]
		if state == nil || !fact.on.has(at) {
			continue
		}
		i, found := slices.BinarySearchFunc(state.types, fact.typ, compareTypeID)
		if !found {
			continue
		}
		t := *state.types[i]
		t.trimmed, t.indexed = true, t.indexed && fact.action == nil
		state.types[i] = &t
	}
}

// reopen marks the types that lack something for room to be read again where their plugin has room now, and says whether
// any is. publish is held.
func (b *Builder) reopen() bool {
	b.trimHeld(b.inventory)
	var reopened bool
	for _, plugin := range slices.Collect(maps.Keys(b.fill.facts)) {
		facts := b.fill.facts[plugin]
		if facts.cut.more == 0 && len(facts.cut.keys) == 0 {
			continue
		}
		visible := b.visibility(plugin, facts, b.inventory)
		var shown int
		for _, of := range facts.types {
			for _, fact := range of {
				if visible.shows(fact) {
					shown++
				}
			}
		}
		if shown >= b.limits.perPlugin && !facts.stale {
			continue
		}
		reopened = b.reopenTypes(plugin, facts) || reopened
	}
	return reopened
}

// isSplit says that a content of id was cut for room while another was kept.
func (f *pluginFacts) isSplit(id string) bool {
	_, split := f.split.keys[sha256.Sum256([]byte(id))]
	return split
}

// reopenTypes forgets what was cut of plugin and asks for the types that lack something: what of them is cut again is
// counted again. publish is held.
func (b *Builder) reopenTypes(plugin string, facts *pluginFacts) bool {
	facts.cut, facts.split, facts.stale = omissions{keys: nil, more: 0}, omissions{keys: nil, more: 0}, false
	var reopened bool
	for route, state := range b.fill.routes {
		if route.plugin != plugin {
			continue
		}
		for i := range state.types {
			if !state.types[i].trimmed {
				continue
			}
			t := *state.types[i]
			t.trimmed, t.pending = false, t.within && t.actionable
			state.types[i] = &t
			state.reopened, reopened = true, true
		}
	}
	return reopened
}

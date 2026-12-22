package toolcatalog

import (
	"cmp"
	"crypto/sha256"
	"maps"
	"slices"
)

// What the fill holds is what each connection declared, each cut to the plugin's room on its own (connectionRoom). What is
// published of it is computed from that alone, at every publication: nothing of one selection is kept for the next.

// declarationKey names what one entry is made of: an id and its content.
type declarationKey struct{ id, content string }

func compareDeclarations(a, b declarationKey) int {
	return cmp.Or(cmp.Compare(a.id, b.id), cmp.Compare(a.content, b.content))
}

// digest is what an omission of the entry is counted by.
func (k declarationKey) digest() [sha256.Size]byte {
	var buffer [256]byte
	out := append(append(append(append(buffer[:0], "entry\x00"...), k.id...), 0), k.content...)
	return sha256.Sum256(out)
}

// declaration is what a connection declares under a key: an operation or an action of a type.
type declaration struct {
	typ    *typeState // nil for the operation that has no type
	op     string
	action *actionFact
}

// typeFace names a type as its entries say it.
type typeFace struct{ typ, face string }

// declarations walks what the connections of one plugin declare.
type declarations struct {
	states []*routeState
	stale  []bool // the connection was marked: its actions are left out
	scope  declarationKey
}

// each visits the declarations in the order of the connections.
func (d *declarations) each(visit func(at int, key declarationKey, what declaration)) {
	for at, state := range d.states {
		for _, t := range state.types {
			for i := range t.ops {
				visit(at, declarationKey{t.ops[i].id, t.ops[i].digest}, declaration{typ: t, op: t.ops[i].name, action: nil})
			}
			if d.stale[at] {
				continue
			}
			for i := range t.actions {
				action := &t.actions[i]
				visit(at, declarationKey{action.id, action.variant}, declaration{typ: t, op: "", action: action})
			}
		}
		if state.scopeValues {
			visit(at, d.scope, declaration{typ: nil, op: opScopeValues, action: nil})
		}
	}
}

// survey is what the connections declare: every distinct id and content, in order; the types whose actions a connection has
// not all given; and what has no entry already, each once, past maxOmitted an upper count.
type survey struct {
	keys      []declarationKey
	actions   map[declarationKey]typeFace // the keys that are actions, by the type they are of
	unindexed map[typeFace]bool
	left      map[[sha256.Size]byte]struct{}
	more      int
}

func (s *survey) count(o omissions) {
	for key := range o.keys {
		s.left[key] = struct{}{}
	}
	s.more += o.more
}

func (d *declarations) survey() survey {
	out := survey{
		keys: nil, actions: map[declarationKey]typeFace{}, unindexed: map[typeFace]bool{}, left: map[[sha256.Size]byte]struct{}{}, more: 0,
	}
	for at, state := range d.states {
		out.count(state.omitted)
		for _, t := range state.types {
			out.count(t.left)
			if d.stale[at] || !t.indexed {
				out.unindexed[typeFace{t.id, t.face}] = true
			}
		}
	}
	distinct := map[declarationKey]struct{}{}
	d.each(func(_ int, key declarationKey, what declaration) {
		distinct[key] = struct{}{}
		if what.action != nil {
			out.actions[key] = typeFace{what.typ.id, what.typ.face}
		}
	})
	out.keys = slices.SortedFunc(maps.Keys(distinct), compareDeclarations)
	return out
}

// cut is the first room keys. What is past them is counted, and the type of an action among it lacks some.
func (s *survey) cut(room int) []declarationKey {
	fits := min(len(s.keys), max(room, 0))
	for _, key := range s.keys[fits:] {
		s.left[key.digest()] = struct{}{}
		if of, action := s.actions[key]; action {
			s.unindexed[of] = true
		}
	}
	return s.keys[:fits]
}

// choice is one entry that fits the plugin's room, with the connections that declare it.
type choice struct {
	declaration
	connections []string
	more, last  int // last is the position after the last connection counted
}

// choose fills in the first declaration and the connections of the entries of keys, which are the ones that fit: nothing is
// gathered for what does not.
func (d *declarations) choose(keys []declarationKey, connections []string, limit int) []choice {
	chosen := make([]choice, len(keys))
	d.each(func(at int, key declarationKey, what declaration) {
		i, fits := slices.BinarySearchFunc(keys, key, compareDeclarations)
		if !fits {
			return
		}
		c := &chosen[i]
		if c.op == "" && c.action == nil {
			c.declaration = what
		}
		if connections[at] == "" || c.last == at+1 {
			return
		}
		c.last = at + 1
		if len(c.connections) >= limit {
			c.more++
			return
		}
		c.connections = append(c.connections, connections[at])
	})
	return chosen
}

// selectionStamp is the hold and the marks that a selection was made under.
type selectionStamp struct{ hold, marks uint64 }

// selectionInput reads under one hold of mu what a selection is made under: its stamp, whether what the fill holds is of
// the running hold, and which connections of routes were marked since they were read. publish is held.
func (b *Builder) selectionInput(routes map[string][]resourceRoute) (selectionStamp, bool, map[resourceRoute]bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	stamp := selectionStamp{hold: b.holdEpoch, marks: b.markSeq}
	if b.holds == 0 || b.fill.hold != b.holdEpoch {
		return stamp, false, nil
	}
	marked := map[resourceRoute]bool{}
	for _, of := range routes {
		for _, route := range of {
			if b.markOf(route) > b.fill.routes[route].seen {
				marked[route] = true
			}
		}
	}
	return stamp, true, marked
}

// selectionCurrent says that no hold or mark arrived since stamp was taken. mu is held.
func (b *Builder) selectionCurrent(stamp selectionStamp) bool {
	return b.holdEpoch == stamp.hold && b.markSeq == stamp.marks
}

// heldRoutes are the connections that are not gone and that the fill holds anything of, by plugin, in order. publish is
// held.
func (b *Builder) heldRoutes(inventory Inventory, names map[string]string) map[string][]resourceRoute {
	configured := map[resourceRoute]bool{}
	if inventory.Complete {
		for plugin, ids := range inventory.Configured {
			for _, id := range ids {
				configured[resourceRoute{plugin, id}] = true
			}
		}
	}
	out := map[string][]resourceRoute{}
	for route := range b.fill.routes {
		if _, running := names[route.plugin]; running && (!inventory.Complete || configured[route]) {
			out[route.plugin] = append(out[route.plugin], route)
		}
	}
	for _, routes := range out {
		slices.SortFunc(routes, compareRoutes)
	}
	return out
}

// resourceParts is the one selection of what is published of the fill: the resource entries of the running plugins over
// inventory, from what the connections declared under the running hold, without the actions of marked connections, cut so
// that they and the plugin's own part fit its bound. The caller publishes it only while its stamp is current. It writes
// nothing of the fill. publish is held.
func (b *Builder) resourceParts(inventory Inventory, names map[string]string, plugins map[string]part, number uint64) (map[string]part, selectionStamp) {
	routes := b.heldRoutes(inventory, names)
	stamp, held, marked := b.selectionInput(routes)
	if !held || len(routes) == 0 {
		return nil, stamp
	}
	out := make(map[string]part, len(routes))
	for plugin, of := range routes {
		room := b.limits.perPlugin - len(plugins[plugin].entries)
		out[plugin] = b.resourceEntries(plugin, of, marked, inventory.Connected[plugin], room, b.resources[plugin].entries, number)
	}
	return out, stamp
}

// resourceEntries makes the entries of one plugin from what its connections declared: one for each id and content that fits
// room, over the connections that declare it and are connected. previous keeps the objects that did not change.
func (b *Builder) resourceEntries(plugin string, routes []resourceRoute, marked map[resourceRoute]bool, connected []string, room int,
	previous []*Entry, number uint64,
) part {
	b.selections++
	declared := declarations{
		states: make([]*routeState, len(routes)), stale: make([]bool, len(routes)),
		scope: scopeKey(plugin),
	}
	connections := make([]string, len(routes))
	live := make(map[string]bool, len(connected))
	for _, id := range connected {
		live[id] = true
	}
	for at, route := range routes {
		declared.states[at] = b.fill.routes[route]
		declared.stale[at] = marked[route]
		if live[route.connection] {
			connections[at] = route.connection
		}
	}
	found := declared.survey()
	keys := found.cut(room)
	chosen := declared.choose(keys, connections, b.limits.connections)

	entries := make([]*Entry, len(chosen))
	for i := range chosen {
		c, key := &chosen[i], keys[i]
		name := key.id
		// The suffix is decided over all that is declared, also what the room leaves out.
		if i > 0 && found.keys[i-1].id == key.id || i+1 < len(found.keys) && found.keys[i+1].id == key.id {
			name = variantID(key.id, key.content)
		}
		content := resourceContent(plugin, key, c.declaration, found.unindexed, previous)
		entries[i] = settle(content, name, c.connections, c.more, previous, number)
	}
	slices.SortFunc(entries, func(a, b *Entry) int { return cmp.Compare(a.ID, b.ID) })
	if slices.Equal(entries, previous) {
		entries = previous
	}
	return part{entries: entries, omitted: len(found.left) + found.more, offered: nil}
}

// resourceContent is the entry that what declares under key: the published one when it says the same, or a new one.
func resourceContent(plugin string, key declarationKey, what declaration, unindexed map[typeFace]bool, previous []*Entry) *Entry {
	var facet *ResourceFacet
	var keywords []string
	if what.typ != nil {
		facet, keywords = what.typ.facet, what.typ.keywords
		if unindexed[typeFace{what.typ.id, what.typ.face}] {
			said := *facet
			said.ActionsIndexed = false
			facet = &said
		}
	}
	if entry := published(previous, key.id, key.content); entry != nil && sameFacet(entry.Resource, facet) {
		return entry
	}
	if what.action == nil {
		return newOpEntry(plugin, what.op, key.content, facet, keywords)
	}
	return newActionEntry(plugin, what.action, facet)
}

// sameResources says that two selections publish the same.
func sameResources(a, b map[string]part) bool {
	return maps.EqualFunc(a, b, func(x, y part) bool { return x.omitted == y.omitted && slices.Equal(x.entries, y.entries) })
}

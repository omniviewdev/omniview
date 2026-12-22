package toolcatalog

import (
	"cmp"
	"crypto/sha256"
	"maps"
	"slices"
)

// resourcePart is the resource entries of one plugin as they were last made, and what they were made of.
type resourcePart struct {
	part                  part
	version               uint64
	room                  int
	connected, configured []string
	complete              bool
	// marked are the connections that were marked and not read since: their actions are left out.
	marked []string
}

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

// declaration is what a connection declares under a key: an operation or an action of a type.
type declaration struct {
	typ    *typeState // nil for the operation that has no type
	op     string
	action *actionFact
}

// typeFace names a type as its entries say it.
type typeFace struct{ typ, face string }

// choice is one entry that fits the plugin's room, with the connections that declare it.
type choice struct {
	declaration
	// variant says that the id has other contents too.
	variant     bool
	connections []string
	more, last  int // last is the position after the last connection counted
}

// selectionStamp is the hold and the marks that a selection was made under.
type selectionStamp struct{ hold, marks uint64 }

// selectionInput reads under one hold of mu what a selection is made under: its stamp, whether what the fill holds is of
// the running hold, and the connections of routes that were marked since they were read. publish is held.
func (b *Builder) selectionInput(routes map[string][]resourceRoute) (selectionStamp, bool, map[string][]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	stamp := selectionStamp{hold: b.holdEpoch, marks: b.markSeq}
	if b.holds == 0 || b.fill.hold != b.holdEpoch {
		return stamp, false, nil
	}
	marked := map[string][]string{}
	for plugin, of := range routes {
		for _, route := range of {
			if b.markOf(route) > b.fill.routes[route].seen {
				marked[plugin] = append(marked[plugin], route.connection)
			}
		}
	}
	return stamp, true, marked
}

// selectionCurrent says that no hold or mark arrived since stamp was taken. mu is held.
func (b *Builder) selectionCurrent(stamp selectionStamp) bool {
	return b.holdEpoch == stamp.hold && b.markSeq == stamp.marks
}

// heldRoutes are the connections that the fill holds anything of, by plugin, in order. publish is held.
func (b *Builder) heldRoutes(names map[string]string) map[string][]resourceRoute {
	out := map[string][]resourceRoute{}
	for route := range b.fill.routes {
		if _, running := names[route.plugin]; running {
			out[route.plugin] = append(out[route.plugin], route)
		}
	}
	for _, routes := range out {
		slices.SortFunc(routes, compareRoutes)
	}
	return out
}

// outdated says that what is published was selected from facts or marks other than those held now. publish is held.
func (b *Builder) outdated() bool {
	routes := b.heldRoutes(b.names)
	_, held, marked := b.selectionInput(routes)
	if !held {
		return len(b.resources) > 0
	}
	if len(routes) != len(b.resources) {
		return true
	}
	for plugin := range routes {
		old, kept := b.resources[plugin]
		if !kept || old.version != b.fill.versions[plugin] || !slices.Equal(old.marked, marked[plugin]) {
			return true
		}
	}
	return false
}

// resourceParts is the one selection of what is published of the fill: the resource entries of the running plugins over
// inventory, from the facts held under the running hold, without the actions of marked connections, cut so that they and
// the plugin's own part fit its bound. A part whose facts, connections and room did not move is the one before. The caller
// publishes it only while its stamp is current. It writes nothing. publish is held.
func (b *Builder) resourceParts(inventory Inventory, names map[string]string, plugins map[string]part, number uint64) (map[string]resourcePart, selectionStamp) {
	read := b.heldRoutes(names)
	stamp, held, marked := b.selectionInput(read)
	if !held || len(read) == 0 {
		return nil, stamp
	}
	out := make(map[string]resourcePart, len(read))
	for plugin, routes := range read {
		next := resourcePart{
			part: part{entries: nil, omitted: 0, offered: nil}, version: b.fill.versions[plugin],
			room:      b.limits.perPlugin - len(plugins[plugin].entries),
			connected: inventory.Connected[plugin], configured: inventory.Configured[plugin], complete: inventory.Complete,
			marked: marked[plugin],
		}
		old, kept := b.resources[plugin]
		if kept && old.version == next.version && old.room == next.room && old.complete == next.complete &&
			slices.Equal(old.connected, next.connected) && slices.Equal(old.configured, next.configured) &&
			slices.Equal(old.marked, next.marked) {
			out[plugin] = old
			continue
		}
		if next.complete {
			routes = slices.DeleteFunc(routes, func(r resourceRoute) bool { return !slices.Contains(next.configured, r.connection) })
		}
		next.part = b.resourceEntries(plugin, routes, next, old.part.entries, number)
		out[plugin] = next
	}
	return out, stamp
}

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

// survey is every distinct id and content that the connections declare, in order, the types whose actions a connection has
// not all given, and what has no entry already, each once; past maxOmitted it is an upper count.
func (d *declarations) survey() ([]declarationKey, map[typeFace]bool, map[[sha256.Size]byte]struct{}, int) {
	unindexed := map[typeFace]bool{}
	left := map[[sha256.Size]byte]struct{}{}
	var more int
	count := func(o omissions) {
		for key := range o.keys {
			left[key] = struct{}{}
		}
		more += o.more
	}
	for at, state := range d.states {
		count(state.omitted)
		for _, t := range state.types {
			count(t.left)
			if d.stale[at] || !t.indexed {
				unindexed[typeFace{t.id, t.face}] = true
			}
		}
	}
	distinct := map[declarationKey]struct{}{}
	d.each(func(_ int, key declarationKey, _ declaration) { distinct[key] = struct{}{} })
	return slices.SortedFunc(maps.Keys(distinct), compareDeclarations), unindexed, left, more
}

// choose fills in the first declaration and the connections of the entries of keys, which are the ones that fit: nothing is
// made for what does not.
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

// resourceEntries makes the entries of one plugin from the facts of its connections: one for each id and content that fits
// its room, over the connections that declare it and are connected. previous keeps the objects that did not change.
func (b *Builder) resourceEntries(plugin string, routes []resourceRoute, over resourcePart, previous []*Entry, number uint64) part {
	declared := declarations{
		states: make([]*routeState, len(routes)), stale: make([]bool, len(routes)),
		scope: declarationKey{resourceID(plugin, LaneOp, "", opScopeValues), contentDigest(opScopeValues)},
	}
	connections := make([]string, len(routes))
	connected := make(map[string]bool, len(over.connected))
	for _, id := range over.connected {
		connected[id] = true
	}
	for at, route := range routes {
		declared.states[at] = b.fill.routes[route]
		declared.stale[at] = slices.Contains(over.marked, route.connection)
		if connected[route.connection] {
			connections[at] = route.connection
		}
	}
	keys, unindexed, left, more := declared.survey()
	fits := min(len(keys), max(over.room, 0))
	for _, key := range keys[fits:] {
		left[key.digest()] = struct{}{}
	}
	chosen := declared.choose(keys[:fits], connections, b.limits.connections)

	entries := make([]*Entry, len(chosen))
	for i := range chosen {
		c, key := &chosen[i], keys[i]
		c.variant = i > 0 && keys[i-1].id == key.id || i+1 < len(keys) && keys[i+1].id == key.id
		name := key.id
		if c.variant {
			name = variantID(key.id, key.content)
		}
		content := resourceContent(plugin, key, c.declaration, unindexed, previous)
		entries[i] = settle(content, name, c.connections, c.more, previous, number)
	}
	slices.SortFunc(entries, func(a, b *Entry) int { return cmp.Compare(a.ID, b.ID) })
	if slices.Equal(entries, previous) {
		entries = previous
	}
	return part{entries: entries, omitted: len(left) + more, offered: nil}
}

// resourceContent is the entry that what declares under key: the published one when it says the same, or a new one.
func resourceContent(plugin string, key declarationKey, what declaration, unindexed map[typeFace]bool, previous []*Entry) *Entry {
	var facet *ResourceFacet
	var keywords []string
	if what.typ != nil {
		facet, keywords = what.typ.facet, what.typ.keywords
		if facet.ActionsIndexed && unindexed[typeFace{what.typ.id, what.typ.face}] {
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

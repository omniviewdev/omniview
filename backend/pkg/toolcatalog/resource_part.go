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
	// ids are the connections that the states are of.
	ids    []string
	plugin string
	// connected says of each whether it is still connected.
	connected []bool
	scope     declarationKey
}

// each visits the declarations in the order of the connections.
func (d *declarations) each(visit func(at int, key declarationKey, what declaration)) {
	for at, state := range d.states {
		for _, t := range state.types {
			for i := range t.ops {
				visit(at, declarationKey{t.ops[i].id, t.ops[i].digest}, declaration{typ: t, op: t.ops[i].name, action: nil})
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
	gaps      gapSet // what has no entry, or lacks a connection, by the connection that declares it
}

func (s *survey) count(o omissions) {
	for key := range o.keys {
		s.left[key] = struct{}{}
	}
	s.more += o.more
}

// lacks adds a gap of what one connection of d declares.
func (s *survey) lacks(d *declarations, at int, typ string, missing Missing) {
	s.gaps.add(Gap{Plugin: d.plugin, Owner: "", Connection: d.ids[at], Type: typ}, missing)
}

func (o omissions) any() bool { return len(o.keys) > 0 || o.more > 0 }

// typeID is the type that a declaration is of, or "".
func (d declaration) typeID() string {
	if d.typ == nil {
		return ""
	}
	return d.typ.id
}

func (d *declarations) survey() survey {
	out := survey{
		keys: nil, actions: map[declarationKey]typeFace{}, unindexed: map[typeFace]bool{},
		left: map[[sha256.Size]byte]struct{}{}, more: 0, gaps: nil,
	}
	for at, state := range d.states {
		out.count(state.omitted)
		if state.omitted.any() {
			out.lacks(d, at, "", MissingEntries)
		}
		for _, t := range state.types {
			out.count(t.left)
			if !t.indexed {
				out.unindexed[typeFace{t.id, t.face}] = true
			}
			// What has no entry of a type is an action, and a type whose actions are not read lacks them all. A connection that
			// is gone says nothing of what is still to be read.
			switch {
			case t.left.any():
				out.lacks(d, at, t.id, MissingEntries|MissingActions)
			case !t.indexed && t.actionable && d.connected[at]:
				out.lacks(d, at, t.id, MissingActions)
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

// cut is the first room keys of what d declares. What is past them is counted, on each connection that declares it, and
// the type of an action among it lacks some.
func (s *survey) cut(d *declarations, room int) []declarationKey {
	fits := min(len(s.keys), max(room, 0))
	past := s.keys[fits:]
	if len(past) == 0 {
		return s.keys
	}
	for _, key := range past {
		s.left[key.digest()] = struct{}{}
		if of, action := s.actions[key]; action {
			s.unindexed[of] = true
		}
	}
	d.each(func(at int, key declarationKey, what declaration) {
		if _, left := slices.BinarySearchFunc(past, key, compareDeclarations); !left {
			return
		}
		missing := MissingEntries
		if what.action != nil {
			missing |= MissingActions
		}
		s.lacks(d, at, what.typeID(), missing)
	})
	return s.keys[:fits]
}

// choice is one entry that fits the plugin's room, with the connections that declare it.
type choice struct {
	declaration
	connections, offline []string
	more, last           int // last is the position after the last connection counted
}

// choose fills in the first declaration and the connections of the entries of keys, which are the ones that fit: nothing is
// gathered for what does not.
func (d *declarations) choose(keys []declarationKey, connections []string, limit int, found *survey) []choice {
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
		if c.last == at+1 {
			return
		}
		c.last = at + 1
		// What has no room on the entry is not on its row either: of an action, the type's actions are not all listed there.
		cut := MissingConnections
		if what.action != nil {
			cut |= MissingActions
		}
		switch {
		case connections[at] == "" && len(c.offline) < limit:
			c.offline = append(c.offline, d.ids[at])
		case connections[at] == "":
			found.lacks(d, at, what.typeID(), cut)
		case len(c.connections) >= limit:
			c.more++
			found.lacks(d, at, what.typeID(), cut)
		default:
			c.connections = append(c.connections, connections[at])
		}
	})
	return chosen
}

// selectionStamp is the hold and the marks that a selection was made under, and what it proves
// (Snapshot.ResourcesHost and Snapshot.ResourcesByPlugin).
type selectionStamp struct {
	hold, marks uint64
	host        Proof
	connections map[ConnectionRef]Proof
}

// routeProofLocked is the proof of one connection of a plugin. publish and mu are held.
func (b *Builder) routeProofLocked(route resourceRoute) Proof {
	state := b.fill.routes[route]
	if state == nil || state.lost || b.fill.failed[route] || b.markOf(route) > state.seen {
		return Proof{Complete: false, Reading: true}
	}
	proof := Proof{Complete: !state.partial, Reading: false}
	for _, t := range state.types {
		proof = proof.and(Proof{Complete: t.proven(), Reading: t.pending})
	}
	return proof
}

// proofInto writes what the selection proves into a snapshot that is not published yet.
func (s *selectionStamp) proofInto(snapshot *Snapshot) {
	all := s.host
	for _, proof := range s.connections {
		all = all.and(proof)
	}
	snapshot.ResourcesComplete, snapshot.ResourcesReading = all.Complete, all.Reading
	snapshot.ResourcesHost, snapshot.ResourcesByConnection = s.host, s.connections
}

// proves says that snapshot holds what the selection proves already.
func (s *selectionStamp) proves(snapshot *Snapshot) bool {
	return s.host == snapshot.ResourcesHost && maps.Equal(s.connections, snapshot.ResourcesByConnection)
}

// proveLocked says whether the resource entries over inventory are all there is, and whether more is still to be read:
// for the host, and for each connection of which not all is. It is the one proof of both, and what it does not prove is
// incomplete: a hold runs, the inventory was read in full, every running plugin with connections answered for them, every
// connected one was read since it connected and was marked, its catalog is a whole one, and every type of it is proven.
// Reading is what waiting can bring: not a type past the types whose actions are read, nor what was refused. publish and
// mu are held.
func (b *Builder) proveLocked(inventory Inventory, names map[string]string) (Proof, map[ConnectionRef]Proof) {
	if b.holds == 0 {
		return Proof{Complete: false, Reading: false}, nil
	}
	if b.fill.hold != b.holdEpoch || inventory.Unread || names == nil {
		return Proof{Complete: false, Reading: true}, nil
	}
	var connections map[ConnectionRef]Proof
	prove := func(of ConnectionRef, proof Proof) {
		if proof == (Proof{Complete: true, Reading: false}) {
			return
		}
		if connections == nil {
			connections = make(map[ConnectionRef]Proof)
		}
		if held, ok := connections[of]; ok {
			proof = proof.and(held)
		}
		connections[of] = proof
	}
	for _, plugin := range inventory.Unanswered {
		if _, running := names[plugin]; !running {
			continue
		}
		configured := inventory.Configured[plugin]
		if len(configured) == 0 {
			configured = []string{""}
		}
		for _, connection := range configured {
			prove(ConnectionRef{plugin, connection}, Proof{Complete: false, Reading: true})
		}
	}
	for plugin := range names {
		for _, connection := range inventory.Connected[plugin] {
			prove(ConnectionRef{plugin, connection}, b.routeProofLocked(resourceRoute{plugin, connection}))
		}
	}
	return Proof{Complete: inventory.Complete, Reading: !inventory.Complete}, connections
}

// proven says that nothing of the type's actions is missing without being counted: they were all read, it declares none, or
// those left out were counted against the connection's room. A read that answered no list proves nothing.
func (t *typeState) proven() bool {
	return !t.pending && (t.indexed || !t.actionable || t.cut)
}

// completenessMoved says that the published snapshot no longer says rightly whether it is all there is. publish is held.
func (b *Builder) completenessMoved() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	var now selectionStamp
	now.host, now.connections = b.proveLocked(confirmedOnly(b.inventory, b.confirmed), b.names)
	return !now.proves(&b.snapshot)
}

// selectionInput reads under one hold of mu what a selection is made under: its stamp, whether what the fill holds is of
// the running hold, and the connections of routes that contribute. A connection contributes what it declared only while
// that was read since it last connected and since it was marked; a denial leaves it nothing to contribute. publish is held.
func (b *Builder) selectionInput(inventory Inventory, names map[string]string, routes map[string][]resourceRoute) (selectionStamp, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	stamp := selectionStamp{hold: b.holdEpoch, marks: b.markSeq, host: Proof{Complete: false, Reading: false}, connections: nil}
	stamp.host, stamp.connections = b.proveLocked(inventory, names)
	if b.holds == 0 || b.fill.hold != b.holdEpoch {
		return stamp, false
	}
	for plugin, of := range routes {
		routes[plugin] = slices.DeleteFunc(of, func(route resourceRoute) bool {
			state := b.fill.routes[route]
			return b.markOf(route) > state.seen || state.lost && slices.Contains(inventory.Connected[plugin], route.connection)
		})
	}
	return stamp, true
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
// inventory, from what the connections that contribute declared under the running hold, cut so that they and the plugin's
// own part fit its bound. The caller publishes it only while its stamp is current. It writes
// nothing of the fill. publish is held.
func (b *Builder) resourceParts(inventory Inventory, names map[string]string, plugins map[string]part, number uint64) (map[string]part, selectionStamp) {
	routes := b.heldRoutes(inventory, names)
	stamp, held := b.selectionInput(inventory, names, routes)
	if !held || len(routes) == 0 {
		return nil, stamp
	}
	out := make(map[string]part, len(routes))
	for plugin, of := range routes {
		room := b.limits.perPlugin - len(plugins[plugin].entries)
		out[plugin] = b.resourceEntries(plugin, of, inventory.Connected[plugin], room, b.resources[plugin].entries, number)
	}
	return out, stamp
}

// resourceEntries makes the entries of one plugin from what its connections declared: one for each id and content that fits
// room, over the connections that declare it and are connected. previous keeps the objects that did not change.
func (b *Builder) resourceEntries(plugin string, routes []resourceRoute, connected []string, room int, previous []*Entry,
	number uint64,
) part {
	b.selections++
	declared := declarations{
		states: make([]*routeState, len(routes)), ids: make([]string, len(routes)), connected: make([]bool, len(routes)),
		plugin: plugin, scope: scopeKey(plugin),
	}
	connections := make([]string, len(routes))
	live := make(map[string]bool, len(connected))
	for _, id := range connected {
		live[id] = true
	}
	for at, route := range routes {
		declared.states[at], declared.ids[at], declared.connected[at] = b.fill.routes[route], route.connection, live[route.connection]
		if live[route.connection] {
			connections[at] = route.connection
		}
	}
	found := declared.survey()
	keys := found.cut(&declared, room)
	chosen := declared.choose(keys, connections, b.limits.connections, &found)

	entries := make([]*Entry, len(chosen))
	for i := range chosen {
		c, key := &chosen[i], keys[i]
		name := key.id
		// The suffix is decided over all that is declared, also what the room leaves out.
		if i > 0 && found.keys[i-1].id == key.id || i+1 < len(found.keys) && found.keys[i+1].id == key.id {
			name = variantID(key.id, key.content)
		}
		content := resourceContent(plugin, key, c.declaration, found.unindexed, previous)
		entries[i] = settle(content, name, c.connections, c.offline, c.more, previous, number)
	}
	slices.SortFunc(entries, func(a, b *Entry) int { return cmp.Compare(a.ID, b.ID) })
	if slices.Equal(entries, previous) {
		entries = previous
	}
	return part{entries: entries, omitted: len(found.left) + found.more, gaps: found.gaps, offered: nil}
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
	return maps.EqualFunc(a, b, func(x, y part) bool {
		return x.omitted == y.omitted && maps.Equal(x.gaps, y.gaps) && slices.Equal(x.entries, y.entries)
	})
}

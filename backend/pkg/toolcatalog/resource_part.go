package toolcatalog

import (
	"cmp"
	"crypto/sha256"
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

// markedRoutes are the connections of routes that were marked since what is held of them was read. publish is held.
func (b *Builder) markedRoutes(routes []resourceRoute) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var marked []string
	for _, route := range routes {
		if b.markOf(route) > b.fill.routes[route].seen {
			marked = append(marked, route.connection)
		}
	}
	return marked
}

// resourceRef is one declaration of a resource entry by one connection: an operation or an action of a type. content tells
// the declarations of one id apart.
type resourceRef struct {
	id, content string
	route       int
	typ         *typeState // nil for the operation that has no type
	op          string
	action      *actionFact
}

// resourceParts are the resource entries of the running plugins over inventory, from what the fill has read, cut so that
// they and the plugin's own part fit its bound. A part whose facts, connections and room did not move is the one before. It
// writes nothing. publish is held.
func (b *Builder) resourceParts(inventory Inventory, names map[string]string, plugins map[string]part, number uint64) map[string]resourcePart {
	if len(b.fill.routes) == 0 {
		return nil
	}
	read := map[string][]resourceRoute{}
	for route := range b.fill.routes {
		if _, running := names[route.plugin]; running {
			read[route.plugin] = append(read[route.plugin], route)
		}
	}
	out := make(map[string]resourcePart, len(read))
	for plugin, routes := range read {
		slices.SortFunc(routes, func(x, y resourceRoute) int { return cmp.Compare(x.connection, y.connection) })
		next := resourcePart{
			part: part{entries: nil, omitted: 0, offered: nil}, version: b.fill.versions[plugin],
			room:      b.limits.perPlugin - len(plugins[plugin].entries),
			connected: inventory.Connected[plugin], configured: inventory.Configured[plugin], complete: inventory.Complete,
			marked: b.markedRoutes(routes),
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
	return out
}

// declarations is what the connections of one plugin declare.
type declarations struct {
	refs []resourceRef
	// unindexed are the types, as their entries say them, whose actions a connection has not all given: no entry of theirs
	// says it has them.
	unindexed map[string]bool
	// omitted counts what has no entry, each once over the connections; past maxOmitted it is an upper count.
	omitted int
}

// appendRefs adds the declarations of one type by the connection at route: its actions only while they are not stale.
func appendRefs(refs []resourceRef, route int, t *typeState, stale bool) []resourceRef {
	for i := range t.ops {
		refs = append(refs, resourceRef{id: t.ops[i].id, content: t.ops[i].digest, route: route, typ: t, op: t.ops[i].name, action: nil})
	}
	if stale {
		return refs
	}
	for i := range t.actions {
		action := &t.actions[i]
		refs = append(refs, resourceRef{id: action.id, content: action.variant, route: route, typ: t, op: "", action: action})
	}
	return refs
}

// variantOf names a type as its entries say it.
func variantOf(t *typeState) string { return t.id + "\x00" + t.face }

func (b *Builder) declarationsOf(plugin string, routes []resourceRoute, marked []string) declarations {
	out := declarations{refs: nil, unindexed: map[string]bool{}, omitted: 0}
	left := map[[sha256.Size]byte]struct{}{}
	var more int
	count := func(o omissions) {
		for key := range o.keys {
			left[key] = struct{}{}
		}
		more += o.more
	}
	scopeID, scopeDigest := "", ""
	for at, route := range routes {
		state := b.fill.routes[route]
		stale := slices.Contains(marked, route.connection)
		count(state.omitted)
		for _, t := range state.types {
			count(t.left)
			if stale || !t.indexed {
				out.unindexed[variantOf(t)] = true
			}
			out.refs = appendRefs(out.refs, at, t, stale)
		}
		if state.scopeValues {
			if scopeID == "" {
				scopeID, scopeDigest = resourceID(plugin, LaneOp, "", opScopeValues), contentDigest(opScopeValues)
			}
			out.refs = append(out.refs, resourceRef{id: scopeID, content: scopeDigest, route: at, typ: nil, op: opScopeValues, action: nil})
		}
	}
	out.omitted = len(left) + more
	slices.SortStableFunc(out.refs, func(x, y resourceRef) int { return cmpStrings(x.id, x.content, y.id, y.content) })
	return out
}

// cutToRoom keeps the refs of the first room ids, and says how many ids it left out.
func cutToRoom(refs []resourceRef, room int) ([]resourceRef, int) {
	room = max(room, 0)
	ids, cut := 0, len(refs)
	for i := range refs {
		if i > 0 && refs[i].id == refs[i-1].id {
			continue
		}
		if ids++; ids > room {
			cut = min(cut, i)
		}
	}
	return refs[:cut], max(ids-room, 0)
}

// resourceEntries makes the entries of one plugin from the facts of its connections: one for each id and digest, over the
// connections that declare it and are connected. previous keeps the objects that did not change.
func (b *Builder) resourceEntries(plugin string, routes []resourceRoute, over resourcePart, previous []*Entry, number uint64) part {
	connections := make([][]string, len(routes))
	for at, route := range routes {
		if slices.Contains(over.connected, route.connection) {
			connections[at] = []string{route.connection}
		}
	}
	declared := b.declarationsOf(plugin, routes, over.marked)
	// Cut to the room before any entry or connection set is made.
	refs, cut := cutToRoom(declared.refs, over.room)
	omitted := declared.omitted + cut

	candidates := make([]candidate, 0, len(refs))
	var content *Entry
	for i := range refs {
		ref := &refs[i]
		if content == nil || ref.id != refs[i-1].id || ref.content != refs[i-1].content {
			content = resourceContent(plugin, ref, declared.unindexed, previous)
		}
		candidates = append(candidates, candidate{id: ref.id, entry: content, connections: connections[ref.route], more: 0, family: 0})
	}
	entries := merge(candidates, previous, b.limits.connections, number)
	// Variants of one id can be more than its room.
	if over.room < len(entries) {
		omitted += len(entries) - max(over.room, 0)
		entries = entries[:max(over.room, 0)]
	}
	return part{entries: entries, omitted: omitted, offered: nil}
}

// resourceContent is the entry that ref declares: the published one when it says the same, or a new one.
func resourceContent(plugin string, ref *resourceRef, unindexed map[string]bool, previous []*Entry) *Entry {
	var facet *ResourceFacet
	var keywords []string
	if ref.typ != nil {
		facet, keywords = ref.typ.facet, ref.typ.keywords
		if facet.ActionsIndexed && unindexed[variantOf(ref.typ)] {
			said := *facet
			said.ActionsIndexed = false
			facet = &said
		}
	}
	if entry := published(previous, ref.id, ref.content); entry != nil && sameFacet(entry.Resource, facet) {
		return entry
	}
	if ref.action == nil {
		return newOpEntry(plugin, ref.op, ref.content, facet, keywords)
	}
	return newActionEntry(plugin, ref.action, facet)
}

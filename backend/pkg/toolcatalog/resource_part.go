package toolcatalog

import (
	"cmp"
	"slices"
)

// resourcePart is the resource entries of one plugin as they were last made, and what they were made of.
type resourcePart struct {
	part                  part
	version               uint64
	room                  int
	connected, configured []string
	complete              bool
}

// resourceRef is one declaration of a resource entry by one connection: an operation or an action of a type.
type resourceRef struct {
	id, digest string
	route      int
	typ        *typeState // nil for the operation that has no type
	op         string
	action     *actionFact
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
		next := resourcePart{
			part: part{entries: nil, omitted: 0, offered: nil}, version: b.fill.versions[plugin],
			room:      b.limits.perPlugin - len(plugins[plugin].entries),
			connected: inventory.Connected[plugin], configured: inventory.Configured[plugin], complete: inventory.Complete,
		}
		old, kept := b.resources[plugin]
		if kept && old.version == next.version && old.room == next.room && old.complete == next.complete &&
			slices.Equal(old.connected, next.connected) && slices.Equal(old.configured, next.configured) {
			out[plugin] = old
			continue
		}
		slices.SortFunc(routes, func(x, y resourceRoute) int { return cmp.Compare(x.connection, y.connection) })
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
	// unindexed are the types whose actions a connection has not all given: no entry of theirs says it has them.
	unindexed map[string]bool
	// omitted counts what has no entry: a type that several connections declare once, as the largest count says it.
	omitted int
}

func (b *Builder) declarationsOf(plugin string, routes []resourceRoute) declarations {
	out := declarations{refs: nil, unindexed: map[string]bool{}, omitted: 0}
	scopeID, scopeDigest := "", ""
	for at, route := range routes {
		state := b.fill.routes[route]
		left := state.omitted
		for _, t := range state.types {
			left += t.left
			if !t.indexed {
				out.unindexed[t.id] = true
			}
			for i := range t.ops {
				out.refs = append(out.refs, resourceRef{id: t.ops[i].id, digest: t.ops[i].digest, route: at, typ: t, op: t.ops[i].name, action: nil})
			}
			for i := range t.actions {
				action := &t.actions[i]
				out.refs = append(out.refs, resourceRef{id: action.id, digest: action.digest, route: at, typ: t, op: "", action: action})
			}
		}
		out.omitted = max(out.omitted, left)
		if state.scopeValues {
			if scopeID == "" {
				scopeID, scopeDigest = resourceID(plugin, LaneOp, "", opScopeValues), contentDigest(opScopeValues)
			}
			out.refs = append(out.refs, resourceRef{id: scopeID, digest: scopeDigest, route: at, typ: nil, op: opScopeValues, action: nil})
		}
	}
	slices.SortStableFunc(out.refs, func(x, y resourceRef) int { return cmp.Or(cmp.Compare(x.id, y.id), cmp.Compare(x.digest, y.digest)) })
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
	declared := b.declarationsOf(plugin, routes)
	// Cut to the room before any entry or connection set is made.
	refs, cut := cutToRoom(declared.refs, over.room)
	omitted := declared.omitted + cut

	candidates := make([]candidate, 0, len(refs))
	var content *Entry
	for i := range refs {
		ref := &refs[i]
		if content == nil || ref.id != refs[i-1].id || ref.digest != refs[i-1].digest {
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
		if facet.ActionsIndexed && unindexed[ref.typ.id] {
			said := *facet
			said.ActionsIndexed = false
			facet = &said
		}
	}
	if entry := published(previous, ref.id, ref.digest); entry != nil && sameFacet(entry.Resource, facet) {
		return entry
	}
	if ref.action == nil {
		return newOpEntry(plugin, ref.op, ref.digest, facet, keywords)
	}
	if ref.action.entry.Generation == 0 && sameFacet(ref.action.entry.Resource, facet) {
		return ref.action.entry
	}
	out := *ref.action.entry
	out.Resource, out.Generation = facet, 0
	return &out
}

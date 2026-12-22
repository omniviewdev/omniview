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
	// visible are the connections whose facts it shows.
	visible visibility
}

// typeFace names a type as its entries say it.
type typeFace struct{ typ, face string }

// selectionStamp is the hold and the marks that a selection was made under.
type selectionStamp struct{ hold, marks uint64 }

// selectionInput reads under one hold of mu what a selection over inventory is made under: its stamp, whether what the fill
// holds is of the running hold, and what of it each plugin shows. publish is held.
func (b *Builder) selectionInput(plugins []string, inventory Inventory) (selectionStamp, bool, map[string]visibility) {
	b.mu.Lock()
	defer b.mu.Unlock()
	stamp := selectionStamp{hold: b.holdEpoch, marks: b.markSeq}
	if b.holds == 0 || b.fill.hold != b.holdEpoch {
		return stamp, false, nil
	}
	visible := make(map[string]visibility, len(plugins))
	for _, plugin := range plugins {
		visible[plugin] = b.visibilityLocked(plugin, b.factsOf(plugin), inventory)
	}
	return stamp, true, visible
}

// selectionCurrent says that no hold or mark arrived since stamp was taken. mu is held.
func (b *Builder) selectionCurrent(stamp selectionStamp) bool {
	return b.holdEpoch == stamp.hold && b.markSeq == stamp.marks
}

// heldPlugins are the running plugins that the fill holds anything of. publish is held.
func (b *Builder) heldPlugins(names map[string]string) []string {
	held := map[string]bool{}
	for route := range b.fill.routes {
		if _, running := names[route.plugin]; running {
			held[route.plugin] = true
		}
	}
	return slices.Sorted(maps.Keys(held))
}

// outdated says that what is published was selected from facts or marks other than those held now. publish is held.
func (b *Builder) outdated() bool {
	plugins := b.heldPlugins(b.names)
	_, held, visible := b.selectionInput(plugins, b.inventory)
	if !held {
		return len(b.resources) > 0
	}
	if len(plugins) != len(b.resources) {
		return true
	}
	for _, plugin := range plugins {
		old, kept := b.resources[plugin]
		if !kept || old.version != b.fill.versions[plugin] || !old.visible.equal(visible[plugin]) {
			return true
		}
	}
	return false
}

// resourceParts is the one selection of what is published of the fill: the resource entries of the running plugins over
// inventory, from the facts held under the running hold that a publication shows, cut so that they and the plugin's own
// part fit its bound. A part whose facts, connections and room did not move is the one before. The caller publishes it only
// while its stamp is current. It writes nothing. publish is held.
func (b *Builder) resourceParts(inventory Inventory, names map[string]string, plugins map[string]part, number uint64) (map[string]resourcePart, selectionStamp) {
	read := b.heldPlugins(names)
	stamp, held, visible := b.selectionInput(read, inventory)
	if !held || len(read) == 0 {
		return nil, stamp
	}
	out := make(map[string]resourcePart, len(read))
	for _, plugin := range read {
		next := resourcePart{
			part: part{entries: nil, omitted: 0, offered: nil}, version: b.fill.versions[plugin],
			room:      b.limits.perPlugin - len(plugins[plugin].entries),
			connected: inventory.Connected[plugin], configured: inventory.Configured[plugin], complete: inventory.Complete,
			visible: visible[plugin],
		}
		old, kept := b.resources[plugin]
		if kept && old.version == next.version && old.room == next.room && old.complete == next.complete &&
			slices.Equal(old.connected, next.connected) && slices.Equal(old.configured, next.configured) &&
			old.visible.equal(next.visible) {
			out[plugin] = old
			continue
		}
		next.part = b.resourceEntries(plugin, next, old.part.entries, number)
		out[plugin] = next
	}
	return out, stamp
}

// survey is what the types of the plugin's connections say beside the facts: the types whose actions a shown connection has
// not all given, and what has no entry already, each once; past maxOmitted it is an upper count.
func (b *Builder) survey(plugin string, facts *pluginFacts, visible visibility) (map[typeFace]bool, map[[sha256.Size]byte]struct{}, int) {
	unindexed := map[typeFace]bool{}
	left := map[[sha256.Size]byte]struct{}{}
	var more int
	count := func(o omissions) {
		for key := range o.keys {
			left[key] = struct{}{}
		}
		more += o.more
	}
	count(facts.cut)
	for at, connection := range facts.connections {
		if !visible.ops.has(at) {
			continue
		}
		state := b.fill.routes[resourceRoute{plugin, connection}]
		count(state.omitted)
		stale := !visible.actions.has(at)
		for _, t := range state.types {
			count(t.left)
			if stale || !t.indexed {
				unindexed[typeFace{t.id, t.face}] = true
			}
		}
	}
	return unindexed, left, more
}

// connectionList makes the connections of an entry from a set: the connected ones, in order, at most limit of them.
type connectionList struct {
	connected connectionSet
	places    []int // of the connected connections, in the order of their ids
	ids       []string
	limit     int
}

func newConnectionList(facts *pluginFacts, connected []string, limit int) connectionList {
	out := connectionList{connected: nil, places: nil, ids: facts.connections, limit: limit}
	for _, id := range slices.Sorted(slices.Values(connected)) {
		if at, known := facts.places[id]; known && !out.connected.has(at) {
			out.connected.add(at)
			out.places = append(out.places, at)
		}
	}
	return out
}

// of are the connected connections of on, and how many the limit left out.
func (l *connectionList) of(on connectionSet) ([]string, int) {
	total := on.common(l.connected)
	if total == 0 {
		return nil, 0
	}
	out := make([]string, 0, min(total, l.limit))
	for _, at := range l.places {
		if len(out) == cap(out) {
			break
		}
		if on.has(at) {
			out = append(out, l.ids[at])
		}
	}
	return out, total - len(out)
}

// resourceEntries makes the entries of one plugin from its facts: one for each id and content that fits its room, over the
// connections that declare it and are connected. previous keeps the objects that did not change.
func (b *Builder) resourceEntries(plugin string, over resourcePart, previous []*Entry, number uint64) part {
	facts := b.factsOf(plugin)
	unindexed, left, more := b.survey(plugin, facts, over.visible)
	shown := make([]keyedFact, 0, facts.count)
	for _, of := range facts.types {
		for key, fact := range of {
			if over.visible.shows(fact) {
				shown = append(shown, keyedFact{key, fact})
			}
		}
	}
	slices.SortFunc(shown, func(x, y keyedFact) int { return compareDeclarations(x.key, y.key) })
	fits := min(len(shown), max(over.room, 0))
	for _, one := range shown[fits:] {
		left[one.key.digest()] = struct{}{}
	}

	connections := newConnectionList(facts, over.connected, b.limits.connections)
	entries := make([]*Entry, fits)
	for i, one := range shown[:fits] {
		name := one.key.id
		if i > 0 && shown[i-1].key.id == name || i+1 < len(shown) && shown[i+1].key.id == name || facts.isSplit(name) {
			name = variantID(name, one.key.content)
		}
		of, others := connections.of(intersection(one.fact.on, over.visible.of(one.fact)))
		content := resourceContent(plugin, one.key, one.fact, unindexed, previous)
		entries[i] = settle(content, name, of, others, previous, number)
	}
	slices.SortFunc(entries, func(a, b *Entry) int { return cmp.Compare(a.ID, b.ID) })
	if slices.Equal(entries, previous) {
		entries = previous
	}
	return part{entries: entries, omitted: len(left) + more, offered: nil}
}

// resourceContent is the entry that fact declares under key: the published one when it says the same, or a new one.
func resourceContent(plugin string, key declarationKey, fact *heldFact, unindexed map[typeFace]bool, previous []*Entry) *Entry {
	facet := fact.facet
	if facet != nil && unindexed[typeFace{fact.typ, fact.face}] {
		said := *facet
		said.ActionsIndexed = false
		facet = &said
	}
	if entry := published(previous, key.id, key.content); entry != nil && sameFacet(entry.Resource, facet) {
		return entry
	}
	if fact.action == nil {
		return newOpEntry(plugin, fact.op, key.content, facet, fact.keywords)
	}
	return newActionEntry(plugin, fact.action, facet)
}

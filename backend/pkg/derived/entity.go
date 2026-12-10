package derived

import (
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	flagUser   uint8 = 1 << iota // reclassify the user tier
	flagPack                     // reclassify the pack tier
	flagParts                    // reclassify parts
	flagDirty                    // re-resolve (lineage, release, defaults)
	flagQueued                   // in the worker queue
	flagLocal                    // in the open batch

	needsResolve = flagUser | flagPack | flagParts | flagDirty
)

// entity is one resource in the store, keyed by its canonical address. Its
// strings and maps are the admitted member's own immutable values.
type entity struct {
	key       string
	visualKey string
	provider  string
	typ       string
	scope     []resourcev2.ScopeEntry
	uid       string
	name      string
	labels    map[string]string
	hasLabels bool
	facts     *FactSet
	holders   []entityHolder
	// Only the prefix attests the current facts and incarnation. Each member
	// attests only its own route and representation, and only when complete.
	matchingHolders int
	deleted         bool
	flags           uint8

	parentKey string
	parentUID string
	parent    *entity
	cycle     []*entity
	graphWalk uint64
	graphFrom uint64
	settled   uint64

	user       *classified
	pack       *classified
	inherited  *inherited
	lastParent *inherited
	style      *VisualStyle
	parts      []*partState
	visuals    *Visuals

	// layers caches this release's membership styles by supplying chart.
	layers map[layerKey]*releaseLayer
}

type entityHolder struct {
	holder         *Holder
	representation resourcev2.Representation
	route          resourcev2.AccessRoute
}

func (n *entity) holderIndex(h *Holder) int {
	for i := range n.holders {
		if n.holders[i].holder == h {
			return i
		}
	}
	return -1
}

func (n *entity) observeHolder(h *Holder, o *Observed) {
	at := n.holderIndex(h)
	if at < 0 {
		at = len(n.holders)
		n.holders = append(n.holders, entityHolder{holder: h, representation: o.Representation, route: o.Route})
	}
	head := n.matchingHolders
	if !o.Complete {
		if at < head {
			head--
			if at != head {
				n.holders[at] = n.holders[head]
			}
			n.holders[head] = entityHolder{
				holder: h, representation: resourcev2.Representation{ID: "", Revision: ""}, route: resourcev2.AccessRoute{Connection: ""},
			}
			n.matchingHolders = head
		}
		return
	}
	if member := &n.holders[at]; member.representation != o.Representation || member.route != o.Route {
		member.representation, member.route = o.Representation, o.Route
	}
	if at >= head {
		if at != head {
			n.holders[head], n.holders[at] = n.holders[at], n.holders[head]
		}
		n.matchingHolders++
	}
}

type partState struct {
	facts   *PartFacts
	key     string // "<category>/<name>"
	reclass bool
	user    *classified
	pack    *classified
	style   *VisualStyle
}

// The facts the host derives for every entity, besides its scope dimensions.
const (
	nameFact   = "name"
	typeFact   = "type"
	labelsFact = "labels"
)

// Lookup reads an entity fact: the host-derived name, type, labels and scope
// dimensions, then the plugin's derived facts.
func (n *entity) Lookup(name string) (Value, bool) {
	v := view{entity: n, name: n.name, labels: n.labels, hasLabels: n.hasLabels, facts: n.facts}
	return v.Lookup(name)
}

// typeOf is the key of n's type: its own rules and its index, not a part's.
func (n *entity) typeOf() typeKey { return typeKey{provider: n.provider, typ: n.typ, part: ""} }

// view is an entity's facts at one moment, to compare before and after.
type view struct {
	entity    *entity
	name      string
	labels    map[string]string
	hasLabels bool
	facts     *FactSet
}

func (v *view) Lookup(name string) (Value, bool) {
	switch name {
	case nameFact:
		return stringValue(v.name), true
	case typeFact:
		return stringValue(v.entity.typ), true
	case labelsFact:
		if !v.hasLabels {
			return absent()
		}
		return dictValue(v.labels), true
	}
	for _, entry := range v.entity.scope {
		if entry.Dimension == name {
			return stringValue(entry.Value), true
		}
	}
	return v.facts.Lookup(name)
}

// usedChanged reports whether a fact some rule reads differs.
func usedChanged(fields []fieldRef, before, after facts) bool {
	for _, ref := range fields {
		a, aok := ref.read(before)
		b, bok := ref.read(after)
		if aok != bok || (aok && !sameValues(a, b)) {
			return true
		}
	}
	return false
}

func sameValues(a, b Value) bool {
	if a.kind != b.kind {
		return false
	}
	switch a.kind {
	case valueStrings:
		return slices.Equal(a.list, b.list)
	case valueStringMap:
		return sameDict(a.dict, b.dict)
	case valueString, valueBool, valueNumber:
		// Held in text and num.
	}
	return a.text == b.text && a.num == b.num
}

func sameFactList(a, b []fact) bool {
	return slices.EqualFunc(a, b, func(x, y fact) bool { return x.name == y.name && sameValues(x.value, y.value) })
}

// lineageParent is the parent resolution walks to; cycle members have none.
func (n *entity) lineageParent() *entity {
	if n.cycle != nil {
		return nil
	}
	return n.parent
}

func (n *entity) parentInherited() *inherited {
	if n.cycle != nil || n.parent == nil {
		return nil
	}
	return n.parent.inherited
}

// observeChange applies an observation whose name, labels or facts changed.
func (e *Engine) observeChange(n *entity, o Observed) uint8 {
	before := &view{entity: n, name: n.name, labels: n.labels, hasLabels: n.hasLabels, facts: n.facts}
	oldFacts := n.facts
	n.name, n.labels, n.hasLabels, n.facts = o.Name, o.Labels, o.HasLabels, o.Facts
	after := &view{entity: n, name: n.name, labels: n.labels, hasLabels: n.hasLabels, facts: n.facts}
	var flags uint8
	if usedChanged(e.rulesFor(n.typeOf()).fields, before, after) {
		flags |= flagUser | flagPack
	}
	if oldFacts != o.Facts {
		if e.updateParts(n) {
			flags |= flagParts
		}
		e.updateLinks(n, oldFacts)
	}
	return flags
}

// updateParts matches the parts of n's facts to its part states, keeping the
// state (and style) of a part whose facts did not change.
func (e *Engine) updateParts(n *entity) bool {
	next := n.facts.Parts()
	if len(next) == 0 && len(n.parts) == 0 {
		return false
	}
	changed := false
	states := make([]*partState, 0, len(next))
	for i := range next {
		part := &next[i]
		var held *partState
		for _, state := range n.parts {
			if state.facts.Category == part.Category && state.facts.Name == part.Name {
				held = state
				break
			}
		}
		switch {
		case held == nil:
			held = &partState{facts: part, key: part.Category + "/" + part.Name, reclass: true, user: nil, pack: nil, style: nil}
			changed = true
			e.knowPart(n.provider, n.typ, part.Category)
		case !sameFactList(held.facts.facts, part.facts):
			held.reclass, changed = true, true
		}
		held.facts = part
		states = append(states, held)
	}
	removedStyled := false
	for _, state := range n.parts {
		if !slices.Contains(states, state) && state.style != nil {
			e.styles.release(state.style)
			state.style = nil
			e.emit(n, n.visualKey+"#"+state.key, nil)
			changed, removedStyled = true, true
		}
	}
	n.parts = states
	if removedStyled {
		// The record must stop carrying the part even when no remaining style changes.
		n.rebuildVisuals()
	}
	return changed
}

// controllerOf is the single controller link (none when there are several).
func controllerOf(set *FactSet) (string, string) {
	key, uid, found := "", "", false
	for i := range set.Links() {
		link := &set.links[i]
		if link.Relation != resourcev2.LinkRelationController {
			continue
		}
		if found {
			return "", ""
		}
		key, uid, found = link.TargetKey, link.UID, true
	}
	return key, uid
}

func hasMembers(set *FactSet) bool {
	for i := range set.Links() {
		if set.links[i].Relation == resourcev2.LinkRelationMember {
			return true
		}
	}
	return false
}

// updateLinks follows a change of n's controller and membership links.
func (e *Engine) updateLinks(n *entity, old *FactSet) {
	key, uid := controllerOf(n.facts)
	if key != n.parentKey || uid != n.parentUID {
		if n.parentKey != "" {
			e.unlinkChild(n.parentKey, n)
		}
		n.parentKey, n.parentUID = key, uid
		if key != "" {
			e.children[key] = append(e.children[key], n)
		}
		e.setParent(n, e.lookupParent(n))
	}
	_, wasRelease := e.releases[n]
	isRelease := hasMembers(n.facts)
	if wasRelease || isRelease {
		e.indexMembers(n, old, n.facts)
		if isRelease {
			e.releases[n] = struct{}{}
		} else {
			delete(e.releases, n)
		}
		n.layers = nil
	}
}

func (e *Engine) unlinkChild(parentKey string, child *entity) {
	children := e.children[parentKey]
	if at := slices.Index(children, child); at >= 0 {
		children = slices.Delete(children, at, at+1)
	}
	if len(children) == 0 {
		delete(e.children, parentKey)
	} else {
		e.children[parentKey] = children
	}
}

func (e *Engine) lookupParent(n *entity) *entity {
	if n.parentKey == "" {
		return nil
	}
	parent := e.entities[n.parentKey]
	if parent == nil || (n.parentUID != "" && parent.uid != "" && parent.uid != n.parentUID) {
		return nil
	}
	return parent
}

// relinkChildren rebinds the children that name p after p appeared or its
// incarnation changed.
func (e *Engine) relinkChildren(p *entity) {
	for _, child := range e.children[p.key] {
		e.setParent(child, e.lookupParent(child))
	}
}

func (e *Engine) setParent(n *entity, parent *entity) {
	if n.parent == parent {
		return
	}
	e.clearCycle(n)
	n.parent = parent
	e.graph = append(e.graph, n)
	e.enqueue(n, flagDirty)
}

func (e *Engine) clearCycle(n *entity) {
	if n.cycle == nil {
		return
	}
	for _, member := range n.cycle {
		member.cycle = nil
		e.graph = append(e.graph, member)
		e.enqueue(member, flagDirty)
	}
}

// repairGraph finds controller cycles among the entities whose parent changed.
// A cycle's members inherit nothing from each other.
func (e *Engine) repairGraph() {
	if len(e.graph) == 0 {
		return
	}
	e.walk++
	pass := e.walk
	var from uint64
	path := e.path[:0]
	for _, n := range e.graph {
		if n.deleted || n.parent == nil {
			continue
		}
		from++
		at := n
		for at != nil && at.cycle == nil && at.graphWalk != pass {
			at.graphWalk, at.graphFrom = pass, from
			path = append(path, at)
			at = at.parent
		}
		if at != nil && at.cycle == nil && at.graphWalk == pass && at.graphFrom == from {
			cycle := slices.Clone(path[slices.Index(path, at):])
			for _, member := range cycle {
				member.cycle = cycle
				e.enqueue(member, flagDirty)
			}
		}
		clear(path)
		path = path[:0]
	}
	e.path = path
	clear(e.graph)
	e.graph = e.graph[:0]
}

type memberRef struct {
	release *entity
	link    *Link
}

type layerKey struct {
	chart string
	icon  string
}

// indexMembers replaces release r's member links from old with those of next
// and queues every member they name.
func (e *Engine) indexMembers(r *entity, old, next *FactSet) {
	for i := range old.Links() {
		link := &old.links[i]
		if link.Relation != resourcev2.LinkRelationMember {
			continue
		}
		refs := slices.DeleteFunc(e.members[link.TargetKey], func(ref memberRef) bool { return ref.release == r })
		if len(refs) == 0 {
			delete(e.members, link.TargetKey)
		} else {
			e.members[link.TargetKey] = refs
		}
		if member := e.entities[link.TargetKey]; member != nil {
			e.enqueue(member, flagDirty)
		}
	}
	for i := range next.Links() {
		link := &next.links[i]
		if link.Relation != resourcev2.LinkRelationMember {
			continue
		}
		e.members[link.TargetKey] = append(e.members[link.TargetKey], memberRef{release: r, link: link})
		if member := e.entities[link.TargetKey]; member != nil {
			e.enqueue(member, flagDirty)
		}
	}
}

// invalidateRelease drops r's cached member styles and queues its members.
func (e *Engine) invalidateRelease(r *entity) {
	r.layers = nil
	for i := range r.facts.Links() {
		link := &r.facts.links[i]
		if link.Relation != resourcev2.LinkRelationMember {
			continue
		}
		if member := e.entities[link.TargetKey]; member != nil {
			e.enqueue(member, flagDirty)
		}
	}
}

func (n *entity) usesArtwork(url string) bool {
	if icon, ok := text(n, "chartIcon"); ok && icon == url {
		return true
	}
	for i := range n.facts.Links() {
		if icon, ok := text(&n.facts.links[i], "chartIcon"); ok && icon == url {
			return true
		}
	}
	return false
}

// releaseOf is n's own release-membership layer: nil when no release (or more
// than one link) names it.
func (e *Engine) releaseOf(n *entity) *releaseLayer {
	refs := e.members[n.key]
	if len(refs) != 1 || refs[0].release.deleted {
		return nil
	}
	return e.layerFor(refs[0].release, refs[0].link)
}

func (e *Engine) layerFor(r *entity, link *Link) *releaseLayer {
	chart, ok := text(link, "chart")
	if !ok {
		return blockedLayer
	}
	icon, _ := text(link, "chartIcon")
	key := layerKey{chart: chart, icon: icon}
	if layer := r.layers[key]; layer != nil {
		return layer
	}
	rules := e.rulesFor(r.typeOf())
	supply := fromPicks(e.classifyDirect(rules.user, link, r), e.classifyDirect(rules.pack, link, r))
	if supply.identity == "" {
		supply.identity = chart
	}
	if art := e.artwork(icon); art != nil {
		supply.glyph, supply.asset, supply.iconRule = "", art, nil
	}
	root := fromPicks(directOf(r.user), directOf(r.pack))
	if art := e.artwork(textOr(r, "chartIcon")); art != nil {
		root.glyph, root.asset, root.iconRule = "", art, nil
	}
	iconSide, toneSide := root, root
	if supply.glyph != "" || supply.asset != nil {
		iconSide = supply
	}
	if supply.tone != "" {
		toneSide = supply
	}
	layer := &releaseLayer{glyph: iconSide.glyph, asset: iconSide.asset, tone: toneSide.tone, identity: supply.identity, release: r,
		iconRule: iconSide.iconRule, toneRule: toneSide.toneRule, identityRule: supply.identityRule}
	if r.layers == nil {
		r.layers = map[layerKey]*releaseLayer{}
	}
	r.layers[key] = layer
	return layer
}

func textOr(source facts, name string) string {
	value, _ := text(source, name)
	return value
}

// classify runs one tier's buckets over source, keeping held when unchanged.
func (e *Engine) classify(buckets []*bucket, source facts, origin *entity, held *classified) *classified {
	if len(buckets) == 0 {
		return nil
	}
	e.pass++
	c := newClassifier(origin, nil)
	for _, b := range buckets {
		b.match(source, e.pass, &c)
	}
	return c.result(held)
}

func (e *Engine) classifyDirect(buckets []*bucket, source facts, origin *entity) picks {
	if len(buckets) == 0 {
		var none picks
		return none
	}
	e.pass++
	c := newClassifier(origin, nil)
	for _, b := range buckets {
		b.match(source, e.pass, &c)
	}
	return c.direct
}

// resolve recomputes n from its flags: classification, lineage, release
// membership and its style; it queues the children its inherited value reaches.
func (e *Engine) resolve(n *entity) {
	flags := n.flags & needsResolve
	n.flags &^= needsResolve
	rules := e.rulesFor(n.typeOf())
	userBefore, packBefore := directOf(n.user), directOf(n.pack)
	if flags&flagUser != 0 {
		n.user = e.classify(rules.user, n, n, n.user)
	}
	if flags&flagPack != 0 {
		n.pack = e.classify(rules.pack, n, n, n.pack)
	}
	if _, release := e.releases[n]; release && (directOf(n.user) != userBefore || directOf(n.pack) != packBefore) {
		e.invalidateRelease(n)
	}
	parent := n.parentInherited()
	n.lastParent = parent
	release := e.releaseOf(n)
	if next := inheritedFrom(n.user, n.pack, release, parent, n.inherited); !sameInherited(next, n.inherited) {
		n.inherited = next
		for _, child := range e.children[n.key] {
			if child.parent == n && child.cycle == nil {
				e.enqueue(child, 0)
			}
		}
	}
	value := resolveEntity(n.user, n.pack, release, parent, e.defaultFor(n.provider, n.typ))
	self := e.styles.swap(&n.style, value, value.above)
	if self {
		e.emit(n, n.visualKey, n.style)
	}
	parts := false
	if flags&flagParts != 0 {
		parts = e.resolveParts(n)
	}
	if self || parts {
		n.rebuildVisuals()
	}
}

func (e *Engine) resolveParts(n *entity) bool {
	changed := false
	for _, part := range n.parts {
		if part.reclass {
			part.reclass = false
			rules := e.rulesFor(typeKey{provider: n.provider, typ: n.typ, part: part.facts.Category})
			part.user = e.classify(rules.user, part.facts, n, part.user)
			part.pack = e.classify(rules.pack, part.facts, n, part.pack)
		}
		value := resolveDirect(part.user, part.pack)
		if e.styles.swap(&part.style, value, value.above) {
			changed = true
			e.emit(n, n.visualKey+"#"+part.key, part.style)
		}
	}
	return changed
}

func (n *entity) rebuildVisuals() {
	var parts map[string]*VisualStyle
	for _, part := range n.parts {
		if part.style != nil {
			if parts == nil {
				parts = make(map[string]*VisualStyle, len(n.parts))
			}
			parts[part.key] = part.style
		}
	}
	if n.style == nil && parts == nil {
		n.visuals = nil
		return
	}
	n.visuals = &Visuals{Self: n.style, Parts: parts}
}

func (e *Engine) emit(n *entity, key string, style *VisualStyle) {
	if e.sink != nil {
		e.sink.Changed(Change{Key: key, Entity: n.visualKey, Style: style, Shared: false, holders: n.holders, route: routeAll})
	}
}

func (e *Engine) rulesFor(key typeKey) *typeRules {
	if held := e.rules[key]; held != nil {
		return held
	}
	rules := newTypeRules(e.user, e.pack, key)
	e.rules[key] = rules
	return rules
}

package graphextract

import (
	"cmp"
	"slices"
	"strings"
	"sync"
)

// Holder names a member that holds a selector, as the source of its type names it: the type, and the key the source keeps
// the member by.
type Holder struct {
	Type string
	Key  string
}

// Candidate is a member of a type that a selector may select, with its labels.
type Candidate struct {
	Type   string
	Scope  string
	Name   string
	Labels map[string]string
}

// Selection is what a holder selects: the members of one type in one scope that its selector matches.
type Selection struct {
	Type     string
	Scope    string
	Selector Selector
}

// Coverage says in which scopes of a type the index holds every member of it: all of them, or the listed ones, sorted.
type Coverage struct {
	All    bool
	Scopes []string
}

func (c Coverage) has(scope string) bool {
	if c.All {
		return true
	}
	_, found := slices.BinarySearch(c.Scopes, scope)
	return found
}

// Index answers the two questions that selector edges ask. Which members does a selector select: the labels of the members
// of each type are kept in postings, one for each pair of label key and value, so that a selector reads the shortest
// posting of its pairs and tests the members in it, and never every member of a scope. And which selectors does a change
// of the labels of one member touch: each selector is listed under one of its pairs, so that a member whose labels
// changed finds the selectors that hold a pair it has or had, and tests those, and a few more that name no pair. What the
// index finds that way is what is recorded again, and it is the only thing that is: see [Index.Drain].
//
// A scope is answered only while the source of its type vouches for every member of it (see [Index.Cover]). While it does not,
// a selector in it is answered by none, and a change of its members marks nobody: what a holder says of what it selects is left
// as the history holds it. When the scope is covered again every holder that selects in it is marked, once, and each says what
// it selects now.
//
// The index holds the labels of the members it is given, and the selectors of the holders, and nothing else. The sources
// of the types that a connection records feed it, each its own type, from their own goroutines: it is safe for them to
// call it at once.
type Index struct {
	mu     sync.Mutex
	types  map[string]*typeState
	scopes map[scopeKey]*scopeState
	// held lists the selections of each holder, one for each of its declarations that selects. A holder has few, so a list that
	// is read by origin is as quick as a map and a fraction of its size, and the selections of one holder are found without
	// reading those of the others.
	held  map[Holder][]*selection
	dirty map[Holder]struct{}
	// epoch numbers the checks of a change, so that a selector is tested once for it.
	epoch uint64
}

// NewIndex returns an index with no member and no selector.
func NewIndex() *Index {
	return &Index{
		mu: sync.Mutex{}, types: make(map[string]*typeState), scopes: make(map[scopeKey]*scopeState), held: make(map[Holder][]*selection),
		dirty: make(map[Holder]struct{}), epoch: 0,
	}
}

type pair struct {
	key   string
	value string
}

// posting holds the members that carry one label. A member that went stays in it until the dead are as many as the live.
type posting struct {
	pair    pair
	members []*member
	dead    int
}

// member is the labels of a candidate, as the postings that hold it. Its text is the postings': a pair is held once however
// many members carry it, and none of it is the memory of a frame that was read.
type member struct {
	name   string
	labels []*posting
	gen    uint64
	dead   bool
}

// Get returns the value of one label of the member.
func (m *member) Get(key string) (string, bool) {
	for _, held := range m.labels {
		if held.pair.key == key {
			return held.pair.value, true
		}
	}
	return "", false
}

// holds reports whether the member has exactly these labels.
func (m *member) holds(labels map[string]string) bool {
	if len(m.labels) != len(labels) {
		return false
	}
	for _, held := range m.labels {
		if value, ok := labels[held.pair.key]; !ok || value != held.pair.value {
			return false
		}
	}
	return true
}

type scopeKey struct {
	typ   string
	scope string
}

type typeState struct {
	// gen numbers the listings of the type: what a listing does not name again is gone (see [Index.End]).
	gen   uint64
	cover Coverage
}

// selection is one selector of one holder, and where it is listed.
type selection struct {
	holder   Holder
	origin   string
	target   scopeKey
	selector Selector
	// pair is the pair of the selector the selection is listed under, and listed says that it is under one: a selector that
	// names no pair is listed apart, and tested for every change.
	pair   pair
	listed bool
	// gen is the listing of the type of its holder that last named it.
	gen  uint64
	dead bool
	seen uint64
}

// selections is a list of selections, whose dead ones stay in it until they are as many as the live.
type selections struct {
	items []*selection
	dead  int
}

// scopeState is what the index keeps of one type in one scope: its members and their postings, and the selections that
// select in it.
type scopeState struct {
	members  map[string]*member
	postings map[pair]*posting
	byPair   map[pair]*selections
	scan     selections
	// selecting counts the live selections of the scope.
	selecting int
}

func newScopeState() *scopeState {
	return &scopeState{members: make(map[string]*member), postings: make(map[pair]*posting), byPair: make(map[pair]*selections), scan: selections{items: nil, dead: 0}, selecting: 0}
}

func (x *Index) typeOf(typ string) *typeState {
	state := x.types[typ]
	if state == nil {
		state = &typeState{gen: 0, cover: Coverage{All: false, Scopes: nil}}
		x.types[typ] = state
	}
	return state
}

func (x *Index) scopeOf(key scopeKey) *scopeState {
	scope := x.scopes[key]
	if scope == nil {
		scope = newScopeState()
		x.scopes[key] = scope
	}
	return scope
}

// covers reports whether the source of a type vouches for every member of it in a scope.
func (x *Index) covers(typ, scope string) bool {
	state := x.types[typ]
	return state != nil && state.cover.has(scope)
}

// tidy forgets a scope that holds no member and no selection.
func (x *Index) tidy(key scopeKey, scope *scopeState) {
	if len(scope.members) == 0 && scope.selecting == 0 {
		delete(x.scopes, key)
	}
}

// add keeps a member in the scope, with the postings of its labels, and returns it.
func (s *scopeState) add(name string, labels map[string]string, gen uint64) *member {
	added := &member{name: strings.Clone(name), labels: make([]*posting, 0, len(labels)), gen: gen, dead: false}
	for key, value := range labels {
		label := pair{key: key, value: value}
		held := s.postings[label]
		if held == nil {
			label = pair{key: strings.Clone(key), value: strings.Clone(value)}
			held = &posting{pair: label, members: nil, dead: 0}
			s.postings[label] = held
		}
		held.members = append(held.members, added)
		added.labels = append(added.labels, held)
	}
	s.members[added.name] = added
	return added
}

// drop ends a member that the scope no longer names: it stays in its postings until they are mostly dead.
func (s *scopeState) drop(gone *member) {
	gone.dead = true
	for _, held := range gone.labels {
		held.dead++
		if held.dead*2 >= len(held.members) {
			held.members = slices.DeleteFunc(held.members, func(m *member) bool { return m.dead })
			held.dead = 0
			if len(held.members) == 0 {
				delete(s.postings, held.pair)
			}
		}
	}
}

// list puts a selection where a change of labels finds it.
func (s *scopeState) list(added *selection) {
	s.selecting++
	var chosen pair
	found := false
	for key, value := range added.selector.matchLabels {
		if !found || key < chosen.key {
			chosen, found = pair{key: key, value: value}, true
		}
	}
	if !found {
		s.scan.items = append(s.scan.items, added)
		return
	}
	added.pair, added.listed = chosen, true
	list := s.byPair[chosen]
	if list == nil {
		list = &selections{items: nil, dead: 0}
		s.byPair[chosen] = list
	}
	list.items = append(list.items, added)
}

// unlist ends a selection: it stays in its list until the dead are as many as the live.
func (s *scopeState) unlist(gone *selection) {
	gone.dead = true
	s.selecting--
	list := &s.scan
	if gone.listed {
		list = s.byPair[gone.pair]
	}
	list.dead++
	if list.dead*2 >= len(list.items) {
		list.items = slices.DeleteFunc(list.items, func(item *selection) bool { return item.dead })
		list.dead = 0
		if gone.listed && len(list.items) == 0 {
			delete(s.byPair, gone.pair)
		}
	}
}

// match returns the names of the members the selector selects, the first limit of them in the order of their names, and how
// many it selects.
func (s *scopeState) match(selector Selector, limit int) ([]string, int) {
	var names []string
	collect := func(m *member) {
		if !m.dead && selector.Matches(m) {
			names = append(names, m.name)
		}
	}
	if pairs := selector.matchLabels; len(pairs) > 0 {
		var shortest *posting
		for key, value := range pairs {
			held := s.postings[pair{key: key, value: value}]
			if held == nil {
				return nil, 0
			}
			if shortest == nil || len(held.members)-held.dead < len(shortest.members)-shortest.dead {
				shortest = held
			}
		}
		for _, m := range shortest.members {
			collect(m)
		}
	} else {
		for _, m := range s.members {
			collect(m)
		}
	}
	total := len(names)
	slices.Sort(names)
	return names[:min(total, limit)], total
}

// touched marks the holders whose selection a change of one member alters: the selections that select it before and not after,
// or after and not before. A member that is new has no before, and one that goes has no after.
func (x *Index) touched(scope *scopeState, before, after *member) {
	if scope.selecting == 0 {
		return
	}
	x.epoch++
	test := func(list *selections) {
		for _, held := range list.items {
			if held.dead || held.seen == x.epoch {
				continue
			}
			held.seen = x.epoch
			if (before != nil && held.selector.Matches(before)) != (after != nil && held.selector.Matches(after)) {
				x.dirty[held.holder] = struct{}{}
			}
		}
	}
	for _, m := range [...]*member{before, after} {
		if m == nil {
			continue
		}
		for _, label := range m.labels {
			if list := scope.byPair[label.pair]; list != nil {
				test(list)
			}
		}
	}
	test(&scope.scan)
}

// Put keeps a member of a type with its labels, in place of what it held of the member. A change of the labels marks the
// holders whose selection it alters, in a scope that is covered. A member whose labels did not change marks nothing.
func (x *Index) Put(c Candidate) {
	x.mu.Lock()
	defer x.mu.Unlock()
	state := x.typeOf(c.Type)
	scope := x.scopeOf(scopeKey{typ: c.Type, scope: c.Scope})
	before := scope.members[c.Name]
	if before != nil && before.holds(c.Labels) {
		before.gen = state.gen
		return
	}
	after := scope.add(c.Name, c.Labels, state.gen)
	if state.cover.has(c.Scope) {
		x.touched(scope, before, after)
	}
	if before != nil {
		scope.drop(before)
	}
}

// Remove forgets a member, and marks the holders whose selection it was in, in a scope that is covered.
func (x *Index) Remove(typ, scope, name string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	key := scopeKey{typ: typ, scope: scope}
	held := x.scopes[key]
	if held == nil || held.members[name] == nil {
		return
	}
	gone := held.members[name]
	if x.covers(typ, scope) {
		x.touched(held, gone, nil)
	}
	delete(held.members, name)
	held.drop(gone)
	x.tidy(key, held)
}

// Begin says that the source of a type lists it again: what it has put since the last listing and does not put again before
// [Index.End] is gone.
func (x *Index) Begin(typ string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.typeOf(typ).gen++
}

// End ends the listing of a type that [Index.Begin] began: the members and the selections of the type that the listing did
// not name are forgotten, and the holders whose selection a member was in are marked, in a scope that is covered.
func (x *Index) End(typ string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	state := x.typeOf(typ)
	for key, scope := range x.scopes {
		if key.typ == typ {
			x.endScope(key, scope, state)
		}
	}
	for holder, list := range x.held {
		if holder.Type == typ {
			x.endHolder(holder, list, state.gen)
		}
	}
}

// endScope forgets the members of a scope that the listing did not name, and marks the holders whose selection one of them was in
// when the scope is covered.
func (x *Index) endScope(key scopeKey, scope *scopeState, state *typeState) {
	covered := state.cover.has(key.scope)
	for name, m := range scope.members {
		if m.gen >= state.gen {
			continue
		}
		if covered {
			x.touched(scope, m, nil)
		}
		delete(scope.members, name)
		scope.drop(m)
	}
	x.tidy(key, scope)
}

// endHolder forgets the selections of a holder that the listing of its type did not name again.
func (x *Index) endHolder(holder Holder, list []*selection, gen uint64) {
	kept := list[:0]
	for _, held := range list {
		if held.gen < gen {
			x.unlist(held)
		} else {
			kept = append(kept, held)
		}
	}
	clear(list[len(kept):])
	if len(kept) == 0 {
		delete(x.held, holder)
	} else {
		x.held[holder] = kept
	}
}

// Cover says in which scopes of a type the index now holds every member: the source of the type vouches for them. A selection in
// a scope that it covers is answered, and one in a scope it does not is not (see [Index.Select]). Every holder that selects in a
// scope that is covered now and was not before is marked: it can say what it selects. A scope that stops being covered marks
// nobody, because a holder that was recorded again then would say nothing: the history keeps the edges it holds until the scope
// is covered again.
func (x *Index) Cover(typ string, cover Coverage) {
	x.mu.Lock()
	defer x.mu.Unlock()
	state := x.typeOf(typ)
	before := state.cover
	state.cover = cover
	for _, list := range x.held {
		for _, held := range list {
			if held.target.typ == typ && !before.has(held.target.scope) && cover.has(held.target.scope) {
				x.dirty[held.holder] = struct{}{}
			}
		}
	}
}

// Forget drops what the index holds for a type whose source ended: its members and what is covered of it, and the selections
// of its holders. The selections that select in the type are kept, and are answered by none until a source covers the type.
func (x *Index) Forget(typ string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	delete(x.types, typ)
	for key, scope := range x.scopes {
		if key.typ == typ {
			clear(scope.members)
			clear(scope.postings)
			x.tidy(key, scope)
		}
	}
	for holder, list := range x.held {
		if holder.Type == typ {
			for _, gone := range list {
				x.unlist(gone)
			}
			delete(x.held, holder)
		}
	}
}

// Release forgets every selection of a holder, as it goes or no longer has a selector. It reads the selections of the holder and
// no other.
func (x *Index) Release(holder Holder) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, gone := range x.held[holder] {
		x.unlist(gone)
	}
	delete(x.held, holder)
}

// Unselect forgets one selection of a holder: the one its declaration of this origin made.
func (x *Index) Unselect(holder Holder, origin string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if held := x.selectionOf(holder, origin); held != nil {
		x.drop(held)
	}
}

// selectionOf returns the selection that the declaration of an origin made for a holder, or nil.
func (x *Index) selectionOf(holder Holder, origin string) *selection {
	for _, held := range x.held[holder] {
		if held.origin == origin {
			return held
		}
	}
	return nil
}

// drop forgets one selection of its holder: it is taken from the list of the holder, whose order means nothing, and from the scope it
// selects in.
func (x *Index) drop(gone *selection) {
	list := x.held[gone.holder]
	last := len(list) - 1
	list[slices.Index(list, gone)] = list[last]
	list[last] = nil
	if last == 0 {
		delete(x.held, gone.holder)
	} else {
		x.held[gone.holder] = list[:last]
	}
	x.unlist(gone)
}

// unlist takes a selection out of the scope it selects in.
func (x *Index) unlist(gone *selection) {
	if scope := x.scopes[gone.target]; scope != nil {
		scope.unlist(gone)
		x.tidy(gone.target, scope)
	}
}

// Select keeps a selection of a holder, in place of the one its declaration of this origin made before, and answers it: the
// names of the members it selects in the scope, the first limit of them in the order of their names, and how many it selects.
// It answers nothing when the index does not cover the scope: it does not hold every member of it, so that no answer, not
// even none, is one to record. The selection is kept all the same, so that the holder is marked when the scope is covered.
func (x *Index) Select(holder Holder, origin string, want Selection, limit int) ([]string, int, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	target := scopeKey{typ: want.Type, scope: want.Scope}
	state := x.typeOf(holder.Type)
	held := x.selectionOf(holder, origin)
	if held != nil && held.target == target && held.selector.Equal(want.Selector) {
		held.gen = state.gen
	} else {
		if held != nil {
			x.drop(held)
		}
		held = &selection{holder: holder, origin: origin, target: target, selector: want.Selector, pair: pair{key: "", value: ""}, listed: false, gen: state.gen, dead: false, seen: 0}
		x.held[holder] = append(x.held[holder], held)
		x.scopeOf(target).list(held)
	}
	if !x.covers(want.Type, want.Scope) {
		return nil, 0, false
	}
	names, total := x.scopes[target].match(want.Selector, limit)
	return names, total, true
}

// Drain returns the holders that the changes since it was last called marked, in the order of their types and keys, and
// forgets them. A holder is recorded again for what it selects now: nothing is sent for one whose selection is as it was.
func (x *Index) Drain() []Holder {
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.dirty) == 0 {
		return nil
	}
	holders := make([]Holder, 0, len(x.dirty))
	for holder := range x.dirty {
		holders = append(holders, holder)
	}
	clear(x.dirty)
	slices.SortFunc(holders, func(a, b Holder) int { return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Key, b.Key)) })
	return holders
}

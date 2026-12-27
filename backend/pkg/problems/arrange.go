package problems

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The arrangement of the list is computed from the links of a snapshot for one caller, each time from nothing: no group
// is stored.

// The beginnings of the id of a group, which tell it from the Group of a folded row.
const (
	groupOfRecord = "c:"
	groupOfThing  = "t:"
)

// IsGroup says that an id is that of the problems under a cause, and not of those of one owner.
func IsGroup(id string) bool {
	return strings.HasPrefix(id, groupOfRecord) || strings.HasPrefix(id, groupOfThing)
}

// Group is one cause and the problems under it.
type Group struct {
	// ID is what its members are asked for by.
	ID string
	// Head is the record of the cause, or for a thing a record that stands for it in a list: it is in no snapshot.
	Head *Record
	// Thing is set for a cause that is no record.
	Thing *Thing
	// Members are the problems under it, in the order of the list.
	Members []*Record
	// Place is the order of the worst of the head and the members: where the group stands.
	Place string
	// Unsure says that the head and every member is stale or unknown.
	Unsure bool
	// Late says that nothing was under this cause in the list that is on screen: it is new to it.
	Late bool
}

// Arrangement says which problem stands under which, for one caller.
type Arrangement struct {
	// Groups are in the order of their places.
	Groups []*Group
	under  map[*Record]*Group
	heads  map[*Record]*Group
	// things are the groups of the things by their numbers in the graph, nil for one that has no problem under it,
	// stands the records of those that are causes, and access what the caller sees: all of an arrangement of the whole
	// list, which that of a search is made from.
	things []*Group
	stands []*Record
	access func(*Record) bool
}

// Under is the group that a record is counted under, or nil for one that is a row of its own.
func (a Arrangement) Under(r *Record) *Group { return a.under[r] }

// Heading is the group that a record heads, or nil.
func (a Arrangement) Heading(r *Record) *Group { return a.heads[r] }

// Group is the group of an id, or nil.
func (a Arrangement) Group(id string) *Group {
	for _, group := range a.Groups {
		if group.ID == id {
			return group
		}
	}
	return nil
}

// graph is the links of a snapshot laid over its records by number, so that arranging them looks nothing up. It holds
// what no caller and no time changes, and is built once.
type graph struct {
	once    sync.Once
	records []*Record
	links   []*linkSet

	// nodes are the records that a link is of, in the order of the list, and at is the position of each in records.
	nodes []*Record
	at    []int
	node  map[*Record]int
	// edges are the causes of the node i from first[i] to first[i+1].
	edges []edge
	first []int
	// things are the causes that are no record, and from the source that first linked each.
	things []Thing
	from   []Source
}

// edge is one cause of a node: the node record, or the thing with the number thing. The other of the two is -1.
type edge struct {
	record, thing int
	since         uint64
	part, weak    bool
	// shared is as [heldLink.shared].
	shared bool
	reason string
}

// Linked says that a link stands between records of the snapshot, or to a thing: only then can one row stand for
// several records.
func (s Snapshot) Linked() bool { return len(s.resolved().edges) != 0 }

// resolved is the graph of a snapshot, built.
func (s Snapshot) resolved() *graph {
	g := s.graph
	if g == nil {
		g = &graph{records: s.Records, links: s.links} //nolint:exhaustruct // Built below.
	}
	g.once.Do(g.build)
	return g
}

func (g *graph) build() {
	links := 0
	for _, set := range g.links {
		links += len(set.links)
	}
	if links == 0 {
		return
	}
	g.lay(g.causeEdges(g.number(links), links))
}

// number takes the records that a link is of for nodes, in the order of the list, and gives the node of each.
func (g *graph) number(links int) map[identity]int {
	const ends = 2
	// The node of every record that a link is of, or -1 for one that is not listed.
	numbers := make(map[identity]int, links*ends)
	for _, set := range g.links {
		for i := range set.links {
			link := &set.links[i]
			numbers[link.to] = -1
			if !link.from.isThing() {
				numbers[link.from.record] = -1
			}
		}
	}
	for at, record := range g.records {
		id := identity{record.Source, record.Key}
		if _, ok := numbers[id]; ok {
			numbers[id] = len(g.nodes)
			g.nodes, g.at = append(g.nodes, record), append(g.at, at)
		}
	}
	g.node = make(map[*Record]int, len(g.nodes))
	for i, record := range g.nodes {
		g.node[record] = i
	}
	return numbers
}

// nodeEdge is an edge and the node that it is of.
type nodeEdge struct {
	node int
	edge edge
}

// causeEdges are the edges of the links whose ends are listed, and takes the things they name.
func (g *graph) causeEdges(numbers map[identity]int, links int) []nodeEdge {
	things := map[[3]string]int{}
	found := make([]nodeEdge, 0, links)
	for _, set := range g.links {
		for i := range set.links {
			link := &set.links[i]
			under := numbers[link.to]
			if under < 0 {
				continue
			}
			e := edge{record: -1, thing: -1, since: link.since, part: link.part, weak: link.weak, shared: link.shared, reason: link.reason}
			if link.from.isThing() {
				thing := *link.from.thing
				key := [3]string{thing.Plugin, thing.Connection, thing.Key}
				n, ok := things[key]
				if !ok {
					n = len(g.things)
					things[key] = n
					g.things, g.from = append(g.things, thing), append(g.from, set.source)
				}
				e.thing = n
			} else if e.record = numbers[link.from.record]; e.record < 0 {
				continue
			}
			found = append(found, nodeEdge{under, e})
		}
	}
	return found
}

// lay puts the edges of each node together.
func (g *graph) lay(found []nodeEdge) {
	slices.SortStableFunc(found, func(a, b nodeEdge) int { return cmp.Compare(a.node, b.node) })
	g.first = make([]int, len(g.nodes)+1)
	g.edges = make([]edge, len(found))
	for i, one := range found {
		g.edges[i] = one.edge
		g.first[one.node+1]++
	}
	for i := range g.nodes {
		g.first[i+1] += g.first[i]
	}
}

func (g *graph) of(node int) []edge { return g.edges[g.first[node]:g.first[node+1]] }

// putAway says that somebody does not want to see a record: it is under nothing and heads nothing.
func putAway(r *Record) bool { return r.State == StateSnoozed || r.State == StateSuppressed }

// isUnsure says that a record is listed after all the ones that were evaluated.
func isUnsure(r *Record) bool { return r.Stale || r.Unknown }

// The words of the top of a node that is under nothing, and the number of a thing as a top.
const noTop = -1

func thingTop(n int) int { return -2 - n }

func topThing(top int) int { return -2 - top }

// arranging is the work of one arrangement.
type arranging struct {
	g      *graph
	access func(*Record) bool
	asOf   uint64
	// seen says of each node whether it can be grouped: 0 not asked, 1 it can, 2 it cannot.
	seen []uint8
	// stand are the records that stand for the things, nil for one that no caller's problem is under, or that the
	// caller does not see.
	stand []*Record
	// probable are the records of the things that two rows or more name by links that are not sure: nothing folds under
	// one, and it is only named ([Causes]).
	probable []*Record
	// lasting says of each thing that two rows named it and that all that name it now cool down: it keeps its head.
	lasting []bool
	top     []int
	// past arranges what there was at asOf, and was is what each node was under in that, or noTop: a problem that was
	// in the list by then stays there.
	past bool
	was  []int
	// of is the arrangement of the whole list, for that of what a search asks for, and has no things for that of the
	// whole list itself.
	of Arrangement
}

// eligible says that a node can be under a cause or be one: the caller sees it and nobody put it away.
func (a *arranging) eligible(node int) bool {
	if a.seen[node] == 0 {
		a.seen[node] = 2
		if r := a.g.nodes[node]; !putAway(r) && a.access(r) {
			a.seen[node] = 1
		}
	}
	return a.seen[node] == 1
}

// old says that a node was in the list at the revision asked for.
func (a *arranging) old(node int) bool { return a.g.nodes[node].born <= a.asOf }

// pinned says that a node stays where it was at the revision asked for.
func (a *arranging) pinned(node int) bool { return !a.past && a.asOf > 0 && a.old(node) }

// there says that a record could be grouped at the revision asked for: it was in the list, and nobody had put it away.
func (a *arranging) there(r *Record) bool { return r.born <= a.asOf && r.freed <= a.asOf }

// folds says that an edge of a node folds it: the link is sure and both ends can be grouped. As of a revision, only
// what was there then folds the past, and no link moves a problem that was in the list by then.
func (a *arranging) folds(node int, e *edge) bool {
	if e.weak || !a.eligible(node) {
		return false
	}
	if a.past {
		if !a.there(a.g.nodes[node]) || e.since > a.asOf || e.thing < 0 && !a.there(a.g.nodes[e.record]) {
			return false
		}
	} else if a.pinned(node) {
		return false
	}
	if e.thing >= 0 {
		return a.stand[e.thing] != nil
	}
	return a.eligible(e.record)
}

// rowKey tells the rows of a list apart: the Group of a folded one, or the record itself.
func rowKey(r *Record) string {
	if r.Group != "" {
		return r.Group
	}
	return r.Order
}

// things makes the records that stand for the things: one with the worst severity of the problems that name it, and none
// for a thing that fewer than two rows name, which the row says already, or that the caller does not see.
func (a *arranging) things() {
	g := a.g
	if len(g.things) == 0 {
		return
	}
	a.stand = make([]*Record, len(g.things))
	// A search decides nothing: it takes the things that are causes in the whole list, those that it has itself.
	if a.searching() {
		for i, stand := range a.of.stands {
			if stand != nil {
				a.stand[i] = a.asked(stand)
			}
		}
		return
	}
	for i := range g.things {
		a.stand[i] = standIn(&g.things[i], g.from[i])
	}
	named := newRows(len(g.things))
	shared, open := make([]bool, len(g.things)), make([]bool, len(g.things))
	for node := range g.nodes {
		for _, e := range g.of(node) {
			if e.thing >= 0 && a.folds(node, &e) {
				member := g.nodes[node]
				shared[e.thing] = shared[e.thing] || e.shared
				open[e.thing] = open[e.thing] || member.State != StateResolving
				take(a.stand[e.thing], member, named.add(e.thing, member))
			}
		}
	}
	a.named()
	a.lasting = make([]bool, len(g.things))
	for i, stand := range a.stand {
		a.lasting[i] = shared[i] && !open[i]
		if !named.several[i] && (!a.lasting[i] || named.first[i] == "") {
			a.stand[i] = nil
			continue
		}
		stand.Words = textfold.Fold(strings.Join([]string{stand.Label, stand.Title, stand.SourceName, stand.ConnectionName}, "\n"))
		stand.Target = textfold.Fold(stand.TargetName)
		if !a.access(stand) {
			a.stand[i] = nil
		}
	}
}

// named makes the records of the things that are only probably a cause, as things does those that rows fold under.
func (a *arranging) named() {
	g := a.g
	var rows thingRows
	for node := range g.nodes {
		for _, e := range g.of(node) {
			if e.thing < 0 || !e.weak || !a.eligible(node) {
				continue
			}
			if a.probable == nil {
				a.probable, rows = make([]*Record, len(g.things)), newRows(len(g.things))
			}
			if a.probable[e.thing] == nil {
				a.probable[e.thing] = standIn(&g.things[e.thing], g.from[e.thing])
			}
			member := g.nodes[node]
			take(a.probable[e.thing], member, rows.add(e.thing, member))
		}
	}
	for i, stand := range a.probable {
		if stand != nil && (!rows.several[i] || !a.access(stand)) {
			a.probable[i] = nil
		}
	}
}

// thingOf is the record of the thing of an edge, as sure as the edge is.
func (a *arranging) thingOf(e *edge) *Record {
	if e.weak {
		if a.probable == nil {
			return nil
		}
		return a.probable[e.thing]
	}
	return a.stand[e.thing]
}

// searching says that the arrangement is of what a search asks for, out of that of the whole list.
func (a *arranging) searching() bool { return a.of.things != nil }

// asked is the record of a thing for this arrangement, which puts its own place on it, or nil where the search does not
// have the thing.
func (a *arranging) asked(stand *Record) *Record {
	out := *stand
	if !a.access(&out) {
		return nil
	}
	return &out
}

// take gives the record of a thing what one of the problems under it says: the first its names, and every one its
// severity and the times that it was seen.
func take(stand, member *Record, first bool) {
	if first {
		stand.SourceName, stand.ConnectionName = member.SourceName, member.ConnectionName
		stand.Severity, stand.FirstSeen, stand.LastSeen = member.Severity, member.FirstSeen, member.LastSeen
		return
	}
	if member.Severity.Rank() > stand.Severity.Rank() {
		stand.Severity = member.Severity
	}
	if member.FirstSeen.Before(stand.FirstSeen) {
		stand.FirstSeen = member.FirstSeen
	}
	if member.LastSeen.After(stand.LastSeen) {
		stand.LastSeen = member.LastSeen
	}
}

// thingRows are the rows that are under each thing, as far as it takes to know whether there are several.
type thingRows struct {
	first   []string
	several []bool
}

func newRows(things int) thingRows {
	return thingRows{first: make([]string, things), several: make([]bool, things)}
}

// add takes one problem under a thing, and says whether it is the first.
func (t thingRows) add(thing int, member *Record) bool {
	switch row := rowKey(member); t.first[thing] {
	case "":
		t.first[thing] = row
		return true
	case row:
	default:
		t.several[thing] = true
	}
	return false
}

// standIn is the record that stands for a thing in a list. A thing of no connection is of the host.
func standIn(thing *Thing, from Source) *Record {
	return &Record{ //nolint:exhaustruct // A thing has no evidence, class or labels.
		Source: Source{Name: from.Name, Plugin: thing.Plugin, Connection: thing.Connection, Window: ""}, Key: thing.Key,
		Subject: Subject{Kind: SubjectNone, Plugin: thing.Plugin, Connection: thing.Connection}, //nolint:exhaustruct // No page and no resource.
		Label:   thing.TypeName, Title: thing.Name, TargetName: thing.Name, TypeNames: [3]string{thing.TypeName},
		Severity: severity.Info, State: StateOpen, Count: 1, thing: true,
	}
}

// head is the record of a cause, of a node or of a thing.
func (a *arranging) head(top int) *Record {
	if top >= 0 {
		return a.g.nodes[top]
	}
	return a.stand[topThing(top)]
}

// better says that the edge x is the cause to draw a problem under rather than y: a cause before an owner, then the more
// severe, then a record before a thing, then the key.
func (a *arranging) better(x, y *edge) bool {
	if x.part != y.part {
		return y.part
	}
	of := func(e *edge) *Record {
		if e.thing >= 0 {
			return a.thingOf(e)
		}
		return a.g.nodes[e.record]
	}
	p, q := of(x), of(y)
	if order := cmp.Compare(p.Severity.Rank(), q.Severity.Rank()); order != 0 {
		return order > 0
	}
	if (x.thing >= 0) != (y.thing >= 0) {
		return y.thing >= 0
	}
	from, to := p.Source, q.Source
	if x.thing >= 0 {
		// Which source linked a thing first changes as others do.
		from.Name, to.Name = "", ""
	}
	return cmp.Or(compareSources(from, to), cmp.Compare(p.Key, q.Key)) < 0
}

// circles finds the strongly connected parts of the causes, as Tarjan does, without recursion.
type circles struct {
	a *arranging
	// out marks the nodes that are on a circle. index is the number that a node was reached with, from 1, and low the
	// least that it reaches back to. open says that a node is on the stack.
	out, open  []bool
	index, low []int
	stack      []int
	// path is the walk under way: each node of it and the next of its edges.
	path    []step
	reached int
}

type step struct{ node, next int }

// circled marks the nodes that are on a circle of causes: those of a strongly connected part of more than one.
func (a *arranging) circled() []bool {
	n := len(a.g.nodes)
	c := &circles{a: a, out: make([]bool, n), open: make([]bool, n), index: make([]int, n), low: make([]int, n), stack: nil, path: nil, reached: 0}
	for root := range n {
		if c.index[root] != 0 || a.g.first[root] == a.g.first[root+1] {
			continue
		}
		c.enter(root)
		for len(c.path) > 0 {
			c.walk()
		}
	}
	return c.out
}

func (c *circles) enter(node int) {
	c.reached++
	c.index[node], c.low[node], c.open[node] = c.reached, c.reached, true
	c.stack = append(c.stack, node)
	c.path = append(c.path, step{node, c.a.g.first[node]})
}

// walk follows the next cause of the last node of the path, or leaves the node when it has none left.
func (c *circles) walk() {
	at := &c.path[len(c.path)-1]
	node := at.node
	if at.next == c.a.g.first[node+1] {
		c.leave(node)
		return
	}
	e := &c.a.g.edges[at.next]
	at.next++
	if e.thing >= 0 || !c.a.folds(node, e) {
		return
	}
	switch to := e.record; {
	case c.index[to] == 0:
		c.enter(to)
	case c.open[to]:
		c.low[node] = min(c.low[node], c.index[to])
	}
}

// leave takes a node off the path, and the part that it began off the stack.
func (c *circles) leave(node int) {
	c.path = c.path[:len(c.path)-1]
	if len(c.path) > 0 {
		parent := c.path[len(c.path)-1].node
		c.low[parent] = min(c.low[parent], c.low[node])
	}
	if c.low[node] != c.index[node] {
		return
	}
	from := len(c.stack) - 1
	for c.stack[from] != node {
		from--
	}
	for _, one := range c.stack[from:] {
		c.open[one], c.out[one] = false, len(c.stack)-from > 1
	}
	c.stack = c.stack[:from]
}

// parents is the cause that each node is drawn under, or noTop.
func (a *arranging) parents() []int {
	g := a.g
	circled := a.circled()
	parent := make([]int, len(g.nodes))
	for node := range g.nodes {
		parent[node] = noTop
		if a.pinned(node) {
			// Where it was, for as long as that is still a cause.
			if was := a.was[node]; was >= 0 && a.eligible(was) || was < noTop && a.stand[topThing(was)] != nil {
				parent[node] = was
			}
			continue
		}
		if circled[node] {
			continue
		}
		var best *edge
		for i := g.first[node]; i < g.first[node+1]; i++ {
			if e := &g.edges[i]; a.folds(node, e) && (best == nil || a.better(e, best)) {
				best = e
			}
		}
		switch {
		case best == nil:
		case best.thing >= 0:
			parent[node] = thingTop(best.thing)
		default:
			parent[node] = best.record
		}
	}
	return parent
}

// tops finds what each node is under: the top of the chain of the causes that are drawn.
func (a *arranging) tops() {
	g := a.g
	parent := a.parents()
	for node := range a.top {
		a.top[node] = noTop
	}
	// No chain comes back: a circle has no parent.
	done := make([]bool, len(g.nodes))
	var chain []int
	for node := range g.nodes {
		chain = chain[:0]
		at := node
		for !done[at] && parent[at] >= 0 {
			chain = append(chain, at)
			at = parent[at]
		}
		top := a.top[at]
		if !done[at] {
			done[at], top = true, parent[at]
			a.top[at] = top
		}
		// One that is under nothing is the top of what is under it.
		if top == noTop {
			top = at
		}
		for _, one := range chain {
			a.top[one], done[one] = top, true
		}
	}
}

// owners keeps a folded row whole: the problems of one owner go under a cause when all of them that are open are under
// that one. A part that others are under is a row of its own, so an owner that keeps its parts out can end what made
// another owner whole: it goes on until nothing changes.
func (a *arranging) owners() {
	for a.keepWhole() {
	}
}

// keepWhole takes out of its cause every owner that is not whole under it, and says whether there was one.
func (a *arranging) keepWhole() bool {
	g := a.g
	changed := false
	heads := make([]bool, len(g.nodes))
	for _, top := range a.top {
		if top >= 0 {
			heads[top] = true
		}
	}
	looked := map[string]bool{}
	for node, top := range a.top {
		group := g.nodes[node].Group
		if top == noTop || group == "" || heads[node] || looked[group] {
			continue
		}
		looked[group] = true
		if parts := g.owned(node); !a.allUnder(parts, top, heads) {
			for _, part := range parts {
				// What is pinned was whole when it was folded: what came since is what does not join it.
				if n, linked := g.node[part]; linked && a.top[n] != noTop && !a.pinned(n) {
					a.top[n], changed = noTop, true
				}
			}
		}
	}
	return changed
}

// owned are the records of the owner of a node: they stand together in the list.
func (g *graph) owned(node int) []*Record {
	group, from := g.nodes[node].Group, g.at[node]
	to := from + 1
	for from > 0 && g.records[from-1].Group == group {
		from--
	}
	for to < len(g.records) && g.records[to].Group == group {
		to++
	}
	return g.records[from:to]
}

// allUnder says that every open part of an owner is under top. A part that others are under is a row of its own.
func (a *arranging) allUnder(parts []*Record, top int, heads []bool) bool {
	for _, part := range parts {
		n, linked := a.g.node[part]
		if linked && heads[n] || putAway(part) || a.past && !a.there(part) || !a.access(part) {
			continue
		}
		if !linked || a.top[n] != top {
			return false
		}
	}
	return true
}

// Arrange says which problem of a snapshot stands under which for a caller: access is what it sees and, for a search,
// asks for. asOf is the revision of the list that is on screen: a problem that was a row of it stays one, unless its
// link and the cause it leads to were both there by then. Zero is the list now. Every record that access has is a row
// or under one, and under one only.
func Arrange(s Snapshot, access func(*Record) bool, asOf uint64) Arrangement {
	return arrange(s, access, asOf, Arrangement{}) //nolint:exhaustruct // There is no list that it is out of.
}

// Search is the arrangement of what a search asks for, out of this one of the whole list of the snapshot. Which things
// are causes is decided there: one is a row where asked has it, with those of its problems that asked has, or none.
func (a Arrangement) Search(s Snapshot, asked func(*Record) bool, asOf uint64) Arrangement {
	return arrange(s, asked, asOf, a)
}

func arrange(s Snapshot, access func(*Record) bool, asOf uint64, of Arrangement) Arrangement {
	g := s.resolved()
	if len(g.edges) == 0 {
		return Arrangement{Groups: nil, under: nil, heads: nil, things: nil, stands: nil, access: access}
	}
	a := newArranging(g, access)
	a.of = of
	// Which things are causes, and the records that stand for them, are of the list now.
	a.things()
	if asOf > 0 {
		a.pin(asOf)
	}
	a.settle()
	out := a.groups()
	out.stands, out.access = a.stand, access
	return out
}

func newArranging(g *graph, access func(*Record) bool) *arranging {
	return &arranging{ //nolint:exhaustruct // Of the list now.
		g: g, access: access, seen: make([]uint8, len(g.nodes)), top: make([]int, len(g.nodes)),
	}
}

// pin arranges what there was at a revision, to know what was under which cause by then.
func (a *arranging) pin(asOf uint64) {
	now := a.stand
	a.asOf, a.past = asOf, true
	// A thing is weighed by what was under it then, which decides between two causes.
	if a.searching() {
		a.stand = a.then(asOf)
	} else {
		a.things()
	}
	a.settle()
	a.was = slices.Clone(a.top)
	// A thing that rows stay under is one, also where the list now draws them nowhere else.
	for _, top := range a.was {
		if top < noTop && now[topThing(top)] == nil {
			now[topThing(top)] = a.stand[topThing(top)]
		}
	}
	a.stand, a.past = now, false
}

// then are the records of the things that a search has of those that were causes in the whole list at a revision.
func (a *arranging) then(asOf uint64) []*Record {
	whole := newArranging(a.g, a.of.access)
	whole.asOf, whole.past = asOf, true
	whole.things()
	whole.settle()
	for i, stand := range whole.stand {
		if stand != nil {
			whole.stand[i] = a.asked(stand)
		}
	}
	return whole.stand
}

// settle arranges until every thing that is a cause has two rows or more: one that is left with one row, where a
// folded one could not go under it, is none, and what named it is arranged again without it. Each round drops one or
// more.
func (a *arranging) settle() {
	for {
		a.tops()
		a.owners()
		if !a.dropLonely() {
			return
		}
	}
}

// dropLonely takes out the things that one row alone is under, and says whether there was one.
func (a *arranging) dropLonely() bool {
	// One that is a cause in the whole list is one in a search that has a single row of it.
	if len(a.g.things) == 0 || a.searching() {
		return false
	}
	under := newRows(len(a.g.things))
	for node, top := range a.top {
		if top < noTop {
			under.add(topThing(top), a.g.nodes[node])
		}
	}
	dropped := false
	for n, first := range under.first {
		if first != "" && !under.several[n] && !a.lasting[n] {
			a.stand[n], dropped = nil, true
		}
	}
	return dropped
}

// groups puts the arrangement together from the tops.
func (a *arranging) groups() Arrangement {
	out := Arrangement{
		Groups: nil, under: map[*Record]*Group{}, heads: map[*Record]*Group{}, things: make([]*Group, len(a.g.things)),
		stands: nil, access: nil,
	}
	byTop, stood := a.gather(&out)
	for _, group := range out.Groups {
		if was, ok := stood[group]; ok {
			group.Place, group.Unsure = was.place, was.unsure
		}
		// A thing has no order of its own: it stands where its worst member would, told apart from that member.
		if group.Thing != nil {
			group.Place += "\x00" + group.ID
			group.Head.Order, group.Head.Stale = group.Place, group.Unsure
			// A search has the head of the whole list, which says this of all that is under it.
			if !a.searching() {
				group.Head.State = stateOf(group.Members)
			}
			out.heads[group.Head] = group
		}
	}
	for top, group := range byTop {
		group.Late = a.asOf > 0 && !slices.Contains(a.was, top)
		if top < noTop {
			out.things[topThing(top)] = group
		}
	}
	a.alone(&out)
	slices.SortFunc(out.Groups, func(x, y *Group) int { return strings.Compare(x.Place, y.Place) })
	return out
}

// stateOf is that of a thing: what is under it cools down when the thing is there again.
func stateOf(members []*Record) State {
	if slices.ContainsFunc(members, func(r *Record) bool { return r.State != StateResolving }) {
		return StateOpen
	}
	return StateResolving
}

// standing is where a group stands and whether it is unsure.
type standing struct {
	place  string
	unsure bool
}

// gather makes the group of every top and puts its members into it. stood is what the list asked for had of each
// group: a group stands there, so that what came since moves no cause on screen or between two pages.
func (a *arranging) gather(out *Arrangement) (map[int]*Group, map[*Group]standing) {
	byTop, stood := map[int]*Group{}, map[*Group]standing{}
	// The nodes are in the order of the list, so the members of a group are.
	for node, top := range a.top {
		if top == noTop {
			continue
		}
		member := a.g.nodes[node]
		group := byTop[top]
		if group == nil {
			group = a.group(top)
			if top >= 0 {
				a.place(stood, group, group.Head)
				out.heads[group.Head] = group
			}
			byTop[top] = group
			out.Groups = append(out.Groups, group)
		}
		a.place(stood, group, member)
		group.Members = append(group.Members, member)
		out.under[member] = group
	}
	return byTop, stood
}

// group is that of a top, with no member yet.
func (a *arranging) group(top int) *Group {
	head := a.head(top)
	out := &Group{ID: "", Head: head, Thing: nil, Members: nil, Place: "", Unsure: true, Late: false}
	if top >= 0 {
		out.ID = CauseID(head)
		return out
	}
	thing := a.g.things[topThing(top)]
	out.Thing, out.ID = &thing, groupOfThing+hashed(thing.Plugin, thing.Connection, thing.Key)
	return out
}

// place has one more record, the head or a member, say where its group stands.
func (a *arranging) place(stood map[*Group]standing, group *Group, r *Record) {
	if group.Place == "" || r.Order < group.Place {
		group.Place = r.Order
	}
	group.Unsure = group.Unsure && isUnsure(r)
	if a.asOf > 0 && r.born > a.asOf {
		return
	}
	was, ok := stood[group]
	if !ok || r.Order < was.place {
		was.place = r.Order
	}
	was.unsure = (!ok || was.unsure) && isUnsure(r)
	stood[group] = was
}

// CauseID is the id of the group that a record heads.
func CauseID(r *Record) string {
	return groupOfRecord + hashed(r.Source.Name, r.Source.Plugin, r.Source.Connection, r.Source.Window, r.Key)
}

// alone adds to the arrangement of a search the things that it has itself and none of whose problems it has: each
// stands where it does in the whole list.
func (a *arranging) alone(out *Arrangement) {
	if !a.searching() {
		return
	}
	for n, stand := range a.stand {
		if stand == nil || out.things[n] != nil || a.of.things[n] == nil {
			continue
		}
		whole := a.of.things[n]
		group := &Group{
			ID: whole.ID, Head: stand, Thing: whole.Thing, Members: nil, Place: whole.Place, Unsure: whole.Unsure, Late: a.asOf > 0,
		}
		stand.Order, stand.Stale = group.Place, group.Unsure
		out.Groups, out.heads[stand], out.things[n] = append(out.Groups, group), group, group
	}
}

// hashed is a short name of parts that no other parts have.
func hashed(parts ...string) string {
	var quoted []byte
	for _, part := range parts {
		quoted = strconv.AppendQuote(quoted, part)
	}
	sum := sha256.Sum256(quoted)
	return hex.EncodeToString(sum[:12])
}

// Cause is what a row and a sheet name as the cause of a problem.
type Cause struct {
	// Head is the record of the cause, or the one that stands for a thing.
	Head  *Record
	Thing *Thing
	// Weak is of a cause that is probable and not sure.
	Weak   bool
	Reason string
}

// Causes says what the links of a snapshot hold of each problem, whatever folds and whenever it was linked.
type Causes struct {
	a *arranging
	// heading are the nodes that a problem the caller sees has for a sure cause, built when first asked for.
	heading []bool
	// by are the nodes that have a cause of a word at some step up their chain, built when the word is first asked for.
	by map[string][]bool
}

// CausesOf reads the causes of a snapshot for a caller: a cause that it does not see is left out without a trace.
func CausesOf(s Snapshot, access func(*Record) bool) *Causes {
	g := s.resolved()
	a := newArranging(g, access)
	// A thing is a cause where the list would draw it.
	a.things()
	return &Causes{a: a, heading: nil, by: nil}
}

// sees says that the caller sees the cause of an edge.
func (c *Causes) sees(e *edge) bool {
	if e.thing >= 0 {
		return c.a.thingOf(e) != nil
	}
	return c.a.access(c.a.g.nodes[e.record])
}

// edgesOf are the causes of a record, none for one that nothing was linked to.
func (c *Causes) edgesOf(r *Record) []edge {
	node, ok := c.a.g.node[r]
	if !ok || len(c.a.g.edges) == 0 {
		return nil
	}
	return c.a.g.of(node)
}

func (c *Causes) cause(e *edge) Cause {
	out := Cause{Head: nil, Thing: nil, Weak: e.weak, Reason: e.reason}
	if e.thing >= 0 {
		thing := c.a.g.things[e.thing]
		out.Head, out.Thing = c.a.thingOf(e), &thing
		return out
	}
	out.Head = c.a.g.nodes[e.record]
	return out
}

// Of is the cause that is named for a record: a sure one before a probable one, then as the list draws it.
func (c *Causes) Of(r *Record) (Cause, bool) { return c.named(r, true) }

// Because is [Causes.Of] without the owners: what the record is because of, not what it is part of.
func (c *Causes) Because(r *Record) (Cause, bool) { return c.named(r, false) }

func (c *Causes) named(r *Record, owners bool) (Cause, bool) {
	var best *edge
	edges := c.edgesOf(r)
	for i := range edges {
		e := &edges[i]
		if (owners || !e.part) && c.sees(e) && (best == nil || best.weak && !e.weak || best.weak == e.weak && c.a.better(e, best)) {
			best = e
		}
	}
	if best == nil {
		return Cause{Head: nil, Thing: nil, Weak: false, Reason: ""}, false
	}
	return c.cause(best), true
}

// Symptom says that a record has a sure cause.
func (c *Causes) Symptom(r *Record) bool {
	edges := c.edgesOf(r)
	for i := range edges {
		if !edges[i].weak && c.sees(&edges[i]) {
			return true
		}
	}
	return false
}

// Root says that a record is a sure cause of another and has none.
func (c *Causes) Root(r *Record) bool {
	// What a thing stands for is under nothing, and is there for what is under it.
	if r.thing {
		return true
	}
	node, ok := c.a.g.node[r]
	if !ok {
		return false
	}
	if c.heading == nil {
		c.heading = make([]bool, len(c.a.g.nodes))
		for under := range c.a.g.nodes {
			for _, e := range c.a.g.of(under) {
				if e.thing < 0 && !e.weak && c.a.access(c.a.g.nodes[under]) {
					c.heading[e.record] = true
				}
			}
		}
	}
	return c.heading[node] && !c.Symptom(r)
}

// By says that one of the causes of a record, at any step up its chain, is one that match has, which is what word says
// for all who ask with it: every record of a search asks, and the chains are walked once.
func (c *Causes) By(word string, r *Record, match func(*Record) bool) bool {
	node, ok := c.a.g.node[r]
	if !ok || len(c.a.g.edges) == 0 {
		return false
	}
	below, ok := c.by[word]
	if !ok {
		below = c.below(match)
		if c.by == nil {
			c.by = map[string][]bool{}
		}
		c.by[word] = below
	}
	return below[node]
}

// below marks the nodes with a cause that match has at some step up their chain: those under one itself, and all that
// are under those.
func (c *Causes) below(match func(*Record) bool) []bool {
	g := c.a.g
	out, under := make([]bool, len(g.nodes)), make([][]int, len(g.nodes))
	var found []int
	for node := range g.nodes {
		for _, e := range g.of(node) {
			if !c.sees(&e) {
				continue
			}
			var cause *Record
			if e.thing >= 0 {
				cause = c.a.stand[e.thing]
			} else {
				cause, under[e.record] = g.nodes[e.record], append(under[e.record], node)
			}
			if !out[node] && match(cause) {
				out[node], found = true, append(found, node)
			}
		}
	}
	for i := 0; i < len(found); i++ {
		for _, node := range under[found[i]] {
			if !out[node] {
				out[node], found = true, append(found, node)
			}
		}
	}
	return out
}

package problems

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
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
}

// Arrangement says which problem stands under which, for one caller.
type Arrangement struct {
	// Groups are in the order of their places.
	Groups []*Group
	under  map[*Record]*Group
	heads  map[*Record]*Group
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
	reason        string
}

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
			e := edge{record: -1, thing: -1, since: link.since, part: link.part, weak: link.weak, reason: link.reason}
			if link.from.isThing() {
				thing := link.from.thing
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
	top   []int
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

// folds says that an edge of a node folds it: the link is sure, it was there when the list was asked for, or the problem
// was not, and both ends can be grouped.
func (a *arranging) folds(node int, e *edge) bool {
	if e.weak || a.asOf > 0 && e.since > a.asOf && a.g.nodes[node].born <= a.asOf || !a.eligible(node) {
		return false
	}
	if e.thing >= 0 {
		return a.stand[e.thing] != nil
	}
	return a.eligible(e.record)
}

// rowOf tells the rows of a list apart: the Group of a folded one, or the record itself.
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
	for i := range g.things {
		a.stand[i] = standIn(&g.things[i], g.from[i])
	}
	named := newRows(len(g.things))
	for node := range g.nodes {
		for _, e := range g.of(node) {
			if e.thing >= 0 && a.folds(node, &e) {
				member := g.nodes[node]
				take(a.stand[e.thing], member, named.add(e.thing, member))
			}
		}
	}
	for i, stand := range a.stand {
		if !named.several[i] {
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
		Severity: severity.Info, State: StateOpen, Count: 1,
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
			return a.stand[e.thing]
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
	return cmp.Or(compareSources(p.Source, q.Source), cmp.Compare(p.Key, q.Key)) < 0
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
// that one.
func (a *arranging) owners() {
	g := a.g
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
				if n, linked := g.node[part]; linked {
					a.top[n] = noTop
				}
			}
		}
	}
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
		if linked && heads[n] || putAway(part) || !a.access(part) {
			continue
		}
		if !linked || a.top[n] != top {
			return false
		}
	}
	return true
}

// Arrange says which problem of a snapshot stands under which for a caller: access is what it sees and, for a search,
// asks for. A link that was made after the revision asOf moves no problem that was in the list by then; zero is the list
// now. Every record that access has is a row or under one, and under one only.
func Arrange(s Snapshot, access func(*Record) bool, asOf uint64) Arrangement {
	g := s.resolved()
	if len(g.edges) == 0 {
		return Arrangement{Groups: nil, under: nil, heads: nil}
	}
	a := &arranging{g: g, access: access, asOf: asOf, seen: make([]uint8, len(g.nodes)), stand: nil, top: make([]int, len(g.nodes))}
	a.things()
	// A thing that is left with one row, where a folded one could not go under it, is no cause, and what named it is
	// arranged again without it: each round drops one or more.
	for {
		a.tops()
		a.owners()
		if !a.dropLonely() {
			return a.groups()
		}
	}
}

// dropLonely takes out the things that one row alone is under, and says whether there was one.
func (a *arranging) dropLonely() bool {
	if len(a.g.things) == 0 {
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
		if first != "" && !under.several[n] {
			a.stand[n], dropped = nil, true
		}
	}
	return dropped
}

// groups puts the arrangement together from the tops.
func (a *arranging) groups() Arrangement {
	out := Arrangement{Groups: nil, under: map[*Record]*Group{}, heads: map[*Record]*Group{}}
	byTop := map[int]*Group{}
	// The nodes are in the order of the list, so the members of a group are.
	for node, top := range a.top {
		if top == noTop {
			continue
		}
		member := a.g.nodes[node]
		group := byTop[top]
		if group == nil {
			head := a.head(top)
			group = &Group{ID: "", Head: head, Thing: nil, Members: nil, Place: member.Order, Unsure: true}
			if top >= 0 {
				group.ID = groupOfRecord + hashed(head.Source.Name, head.Source.Plugin, head.Source.Connection, head.Source.Window, head.Key)
				group.Place = min(member.Order, head.Order)
				group.Unsure = isUnsure(head)
				out.heads[head] = group
			} else {
				thing := a.g.things[topThing(top)]
				group.Thing = &thing
				group.ID = groupOfThing + hashed(thing.Plugin, thing.Connection, thing.Key)
			}
			byTop[top] = group
			out.Groups = append(out.Groups, group)
		}
		group.Members = append(group.Members, member)
		group.Unsure = group.Unsure && isUnsure(member)
		out.under[member] = group
	}
	for _, group := range out.Groups {
		// A thing has no order of its own: it stands where its worst member would, told apart from that member.
		if group.Thing != nil {
			group.Place += "\x00" + group.ID
			group.Head.Order, group.Head.Stale = group.Place, group.Unsure
			out.heads[group.Head] = group
		}
	}
	slices.SortFunc(out.Groups, func(x, y *Group) int { return strings.Compare(x.Place, y.Place) })
	return out
}

// hashed is a short name of parts that no other parts have.
func hashed(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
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
}

// CausesOf reads the causes of a snapshot for a caller: a cause that it does not see is left out without a trace.
func CausesOf(s Snapshot, access func(*Record) bool) *Causes {
	g := s.resolved()
	a := &arranging{g: g, access: access, asOf: 0, seen: make([]uint8, len(g.nodes)), stand: nil, top: nil}
	// A thing is a cause where the list would draw it.
	a.things()
	return &Causes{a: a, heading: nil}
}

// sees says that the caller sees the cause of an edge.
func (c *Causes) sees(e *edge) bool {
	if e.thing >= 0 {
		return c.a.stand[e.thing] != nil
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
		out.Head, out.Thing = c.a.stand[e.thing], &thing
		return out
	}
	out.Head = c.a.g.nodes[e.record]
	return out
}

// Of is the cause that is named for a record: a sure one before a probable one, then as the list draws it.
func (c *Causes) Of(r *Record) (Cause, bool) {
	var best *edge
	edges := c.edgesOf(r)
	for i := range edges {
		e := &edges[i]
		if c.sees(e) && (best == nil || best.weak && !e.weak || best.weak == e.weak && c.a.better(e, best)) {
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

// By says that one of the causes of a record, at any step up its chain, is one that match has.
func (c *Causes) By(r *Record, match func(*Record) bool) bool {
	node, ok := c.a.g.node[r]
	if !ok || len(c.a.g.edges) == 0 {
		return false
	}
	seen := map[int]bool{node: true}
	queue := []int{node}
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		for _, e := range c.a.g.of(at) {
			switch {
			case !c.sees(&e):
			case e.thing >= 0:
				if match(c.a.stand[e.thing]) {
					return true
				}
			case !seen[e.record]:
				if match(c.a.g.nodes[e.record]) {
					return true
				}
				seen[e.record] = true
				queue = append(queue, e.record)
			}
		}
	}
	return false
}

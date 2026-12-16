package graphquery

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// nodeID names a resource of an answer by what the history and the live index both know of it.
type nodeID struct{ plugin, connection, key string }

// matchKey is a reference of a node, by rule and by the digest of its value.
type matchKey struct {
	node   int
	rule   string
	digest links.Digest
}

// beyondKey is a node and a rule the history told a link beyond the reach for.
type beyondKey struct {
	node int
	rule string
}

// stubKey is one stub under a near node: each distinct combination is told once, however many resources stand behind it.
type stubKey struct {
	near     int
	kind     string
	rule     string
	strength graphhistory.KeyStrength
	plugin   string
	typ      string
}

type servedKey struct {
	environment graphhistory.Environment
	typ         string
}

type served struct {
	plugin string
	found  bool
}

// role says which way a node stands to the value of a key it carries.
type role uint8

const (
	// roleRefers is a node that refers to the value: the ends it is linked to hold it.
	roleRefers role = iota
	// roleHeld is a node that holds the value: the ends it is linked to refer to it. This side of a reference is not capped.
	roleHeld
	// rolePeer is a node that holds a value that other holders of the rule hold too: a rule of holders or a pair.
	rolePeer
)

// farEnd is a resource of the live index that a link reaches and the caller may read, named in the caller's terms.
type farEnd struct {
	res     links.Resource
	address resourcev2.ResourceAddress
	named   Resource
}

// joiner makes the links of one neighbourhood that the history does not make: the links of the pairs that have an end that is live only, from the live key index, and the stubs of what lies
// beyond the reach. It starts from the nodes of an answer, which are the history's (or the live walk's), and adds the far ends it finds: it follows no link from a far end it adds.
type joiner struct {
	c        *call
	l        *linkCall
	request  *NeighbourhoodRequest
	hood     *Neighbourhood
	seam     bool
	atNow    bool
	maxNodes int
	// near is how many nodes the answer held when the join began: the nodes whose keys are joined.
	near int
	ids  map[nodeID]int
	// live holds the keys, with their values, of the nodes of a live walk, which read them from the resources themselves.
	live map[int][]graphhistory.Key

	edges  []Edge
	stubs  map[stubKey]struct{}
	cuts   map[string]map[links.Resource]struct{}
	causes []Cause

	seamCuts     map[string]int
	seamDangling map[string]int
	adjust       map[string]int
	matched      map[matchKey]struct{}
	beyond       map[beyondKey]struct{}
	places       map[servedKey]served

	hits    []links.Hit
	keys    []links.Key
	farKeys []links.Key
}

func newJoiner(c *call, request *NeighbourhoodRequest, seam bool) *joiner {
	maxNodes := request.MaxNodes
	if maxNodes == 0 {
		maxNodes = MaxNeighbourhoodNodes
	}
	return &joiner{
		c: c, l: c.link, request: request, hood: nil, seam: seam, atNow: request.At == "", maxNodes: maxNodes, near: 0, ids: make(map[nodeID]int), live: nil,
		edges: nil, stubs: make(map[stubKey]struct{}), cuts: make(map[string]map[links.Resource]struct{}), causes: nil,
		seamCuts: make(map[string]int), seamDangling: make(map[string]int), adjust: make(map[string]int), matched: make(map[matchKey]struct{}),
		beyond: make(map[beyondKey]struct{}), places: make(map[servedKey]served), hits: nil, keys: nil, farKeys: nil,
	}
}

// start gives the joiner the answer it joins into, and names its nodes.
func (j *joiner) start(hood *Neighbourhood) {
	j.hood, j.near = hood, len(hood.Nodes)
	for i := range hood.Nodes {
		if resource := &hood.Nodes[i].Resource; resource.Reference != nil {
			j.ids[nodeID{plugin: resource.PluginID, connection: resource.Route.Connection, key: resource.AddressKey}] = i
		}
	}
}

// seamEdge holds a link that the history made to the rules, and makes the edge a window reads. A reference that the history joined is a reference that is not dangling.
func (j *joiner) seamEdge(link *graphhistory.Link, held, target int) (Edge, error) {
	rule, err := j.l.rules.check(link)
	if err != nil {
		return Edge{}, err
	}
	via := link.Via
	if rule.Join == graphhistory.JoinReference {
		j.matched[matchKey{node: held, rule: rule.Name, digest: links.DigestOf(via.Kind, via.Value)}] = struct{}{}
	}
	sense, _ := edgeSense(link.Sense)
	source, end := edgeEnds(sense, held, target)
	return Edge{
		Source: source, Target: end, Type: link.Relationship, Label: link.Label, Sense: sense, Origin: OriginKeys, Via: j.viaOf(rule, via.Value, via.With),
		Conflict: link.Conflict, From: Instant(link.From), To: Instant(link.To),
	}, nil
}

// viaOf says what made a link, in the terms of a window: a value of a kind that the host stores as a hash is never told.
func (j *joiner) viaOf(rule *graphhistory.KeyLinkRule, value string, with *graphhistory.LinkKey) *Via {
	if j.l.src.Sensitive(rule.Kind) {
		value = ""
	}
	via := &Via{Kind: rule.Kind, Value: value, Rule: rule.Name, Strength: string(rule.Strength), With: nil}
	if with != nil {
		secondary := with.Value
		if j.l.src.Sensitive(with.Kind) {
			secondary = ""
		}
		via.With = &ViaKey{Kind: with.Kind, Value: secondary}
	}
	return via
}

// takeSeam holds what the history says of the links beyond the links themselves: how many holders it left out, which references it found no holder for, and where it says that a link
// leaves the reach. What names a rule that is not in force is the history's fault.
func (j *joiner) takeSeam(ctx context.Context, cuts []graphhistory.LinkCut, dangling []graphhistory.DanglingCount) error {
	for _, cut := range cuts {
		if j.l.rules.byName[cut.Rule] == nil || cut.Count <= 0 {
			return resourcev2.NewError("INTERNAL", "Graph history counted links that no rule in force makes.")
		}
		j.seamCuts[cut.Rule] += cut.Count
	}
	for _, count := range dangling {
		if j.l.rules.byName[count.Rule] == nil || count.Count <= 0 {
			return resourcev2.NewError("INTERNAL", "Graph history counted references that no rule in force joins.")
		}
		j.seamDangling[count.Rule] += count.Count
	}
	return ctx.Err()
}

// takeBeyond holds the links to what lies outside the reach that the history told of a node, as stubs. The history tells them only when it is asked; each must be a combination that a
// rule in force makes, and the plugin that serves the type is named from every open connection, never from what the caller reads. A type that no open connection serves in the environment
// is one the host cannot name a plugin for: the host's own environment is one, and a stub of it is never made.
func (j *joiner) takeBeyond(ctx context.Context, node int, beyond []graphhistory.BeyondLink) error {
	if len(beyond) > 0 && (j == nil || !j.l.stubsTold()) {
		return resourcev2.NewError("INTERNAL", "Graph history returned links beyond the reach that were not asked for.")
	}
	for i := range beyond {
		link := &beyond[i]
		rule := j.l.rules.byName[link.Rule]
		if rule == nil || rule.Kind != link.Kind || rule.Strength != link.Strength {
			return resourcev2.NewError("INTERNAL", "Graph history returned a link beyond the reach that no rule in force makes.")
		}
		j.beyond[beyondKey{node: node, rule: rule.Name}] = struct{}{}
		if plugin, found := j.serving(ctx, link.Environment, link.Type); found {
			j.stubs[stubKey{near: node, kind: rule.Kind, rule: rule.Name, strength: rule.Strength, plugin: plugin, typ: link.Type}] = struct{}{}
		}
	}
	return ctx.Err()
}

// serving names the plugin that serves a type in an environment, once for a call.
func (j *joiner) serving(ctx context.Context, environment graphhistory.Environment, typ string) (string, bool) {
	key := servedKey{environment: environment, typ: typ}
	if known, asked := j.places[key]; asked {
		return known.plugin, known.found
	}
	plugin, found := j.c.hub.policy.ServedBy(ctx, environment, typ)
	j.places[key] = served{plugin: plugin, found: found}
	return plugin, found
}

// join joins the keys of every node the answer held, and makes the links of the pairs that have an end that is live only.
func (j *joiner) join(ctx context.Context) error {
	for node := range j.near {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := j.node(ctx, node); err != nil {
			return err
		}
	}
	return nil
}

// resourceOf names a node of the answer as the index names a resource.
func (j *joiner) resourceOf(node int) (links.Resource, bool) {
	resource := &j.hood.Nodes[node].Resource
	if resource.Reference == nil {
		return links.Resource{Plugin: "", Connection: "", Type: "", Scope: "", Name: ""}, false
	}
	address := &resource.Reference.Address
	return links.Resource{Plugin: resource.PluginID, Connection: resource.Route.Connection, Type: address.Type, Scope: access.ScopeKey(address.Scope), Name: address.ID}, true
}

func (j *joiner) node(ctx context.Context, node int) error {
	self, named := j.resourceOf(node)
	if !named {
		return nil
	}
	keys, held := j.l.src.Keys(self, j.keys[:0])
	j.keys = keys
	if !held {
		return nil
	}
	slices.SortFunc(keys, compareKeys)
	for _, key := range keys {
		for _, rule := range j.l.rules.byKind[key.Kind] {
			if err := j.keyRule(ctx, node, self, key, rule); err != nil {
				return err
			}
		}
	}
	return nil
}

// keyRule joins one key of a node by one rule: a key that refers is joined to the holders, a key that is held to the resources that refer to it and to the other holders of it.
func (j *joiner) keyRule(ctx context.Context, node int, self links.Resource, key links.Key, rule *graphhistory.KeyLinkRule) error {
	switch rule.Join {
	case graphhistory.JoinReference:
		switch key.Relationship {
		case rule.Relationship:
			return j.group(ctx, node, self, key, rule, roleRefers)
		case "":
			return j.group(ctx, node, self, key, rule, roleHeld)
		}
	case graphhistory.JoinHolders:
		if key.Relationship == "" {
			return j.group(ctx, node, self, key, rule, rolePeer)
		}
	case graphhistory.JoinPair:
		if key.Relationship == "" && key.Kind == rule.Kind {
			return j.group(ctx, node, self, key, rule, rolePeer)
		}
	}
	return nil
}

// group makes the links of one key of one node under one rule. Reach comes first: the ends the caller may not read are set aside before anything is ordered, capped or counted, so that
// they take no place in an order, no slot of a cap and no part of a count. The ends are then ordered (see [compareResources]), byte for byte, and the first
// [graphhistory.MaxLinksPerReference] of a reference or a shared value are linked, with the rest counted among the ends that were cut. The resources that refer to a value that this node
// holds are not capped.
func (j *joiner) group(ctx context.Context, node int, self links.Resource, key links.Key, rule *graphhistory.KeyLinkRule, as role) error {
	ends := j.candidates(self, key, rule, as)
	visible, hidden, err := j.partition(ctx, node, ends)
	if err != nil {
		return err
	}
	if as == roleRefers {
		j.reference(node, rule, key.Digest, len(visible) > 0 || (j.l.stubsTold() && len(hidden) > 0))
	}
	slices.SortFunc(visible, func(a, b farEnd) int { return compareResources(a.res, b.res) })
	if as != roleHeld && len(visible) > graphhistory.MaxLinksPerReference {
		for _, far := range visible[graphhistory.MaxLinksPerReference:] {
			j.cut(rule.Name, far.res)
		}
		visible = visible[:graphhistory.MaxLinksPerReference]
	}
	for _, far := range visible {
		j.link(node, self, far, key, rule, as)
	}
	if j.l.stubsTold() {
		for _, far := range hidden {
			j.stubs[stubKey{near: node, kind: rule.Kind, rule: rule.Name, strength: rule.Strength, plugin: far.Plugin, typ: far.Type}] = struct{}{}
		}
	}
	return nil
}

// candidates are the resources of the index that a key links a node to, before reach: the holders of a value that a node refers to, the resources that refer to a value that it holds, or
// its peers, other than the node itself, once each and in order.
func (j *joiner) candidates(self links.Resource, key links.Key, rule *graphhistory.KeyLinkRule, as role) []links.Resource {
	want := ""
	if as == roleHeld {
		want = rule.Relationship
	}
	j.hits = j.l.src.Lookup(key.Digest, j.hits[:0])
	ends := make([]links.Resource, 0, len(j.hits))
	for i := range j.hits {
		if hit := &j.hits[i]; hit.Relationship == want && hit.Resource != self {
			ends = append(ends, hit.Resource)
		}
	}
	slices.SortFunc(ends, compareResources)
	ends = slices.Compact(ends)
	if rule.Join == graphhistory.JoinPair {
		ends = j.sharing(ends, self, rule.With)
	}
	return ends
}

// sharing keeps the ends that hold a value of the second kind of a pair that the node holds as well: a pair links two resources only where both kinds match.
func (j *joiner) sharing(ends []links.Resource, self links.Resource, with string) []links.Resource {
	own, held := j.l.src.Keys(self, nil)
	if !held {
		return nil
	}
	kept := ends[:0]
	for _, far := range ends {
		keys, found := j.l.src.Keys(far, j.farKeys[:0])
		j.farKeys = keys
		if found && sharesHeld(own, keys, with) {
			kept = append(kept, far)
		}
	}
	return kept
}

// sharesHeld says whether two sets of keys hold one value of a kind.
func sharesHeld(a, b []links.Key, kind string) bool {
	for i := range a {
		if a[i].Kind != kind || a[i].Relationship != "" {
			continue
		}
		for k := range b {
			if b[k].Kind == kind && b[k].Relationship == "" && b[k].Digest == a[i].Digest {
				return true
			}
		}
	}
	return false
}

// partition sets aside the ends the caller may not read. An end that is recorded where the node is too belongs to the history, which joins it, and is left to it. What is left is the ends
// that are live only, which only the host knows, and which the caller may read.
func (j *joiner) partition(ctx context.Context, node int, ends []links.Resource) ([]farEnd, []links.Resource, error) {
	var visible []farEnd
	var hidden []links.Resource
	for _, far := range ends {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		end, readable := j.reads(ctx, far)
		switch {
		case !readable:
			hidden = append(hidden, far)
		case !j.recordedPair(node, &end):
			visible = append(visible, end)
		}
	}
	return visible, hidden, nil
}

// reads names an end of the index in the caller's terms and says whether the caller may read it: the rules of the caller must permit the connection, and the host's admission, which is
// asked of the resource, must. What the host cannot name, a connection that is gone, is not one the caller reads.
func (j *joiner) reads(ctx context.Context, far links.Resource) (farEnd, bool) {
	var none farEnd
	if !j.c.hub.policy.Permits(j.c.principal, access.Key{Plugin: far.Plugin, Connection: far.Connection}) {
		return none, false
	}
	provider, authority, bound := j.l.src.Binding(ctx, far.Plugin, far.Connection, far.Type)
	scope, err := graphhistory.ParseScopeKey(far.Scope)
	if !bound || err != nil {
		return none, false
	}
	entries := make([]resourcev2.ScopeEntry, len(scope))
	for i, entry := range scope {
		entries[i] = resourcev2.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	address := resourcev2.ResourceAddress{Provider: provider, Authority: authority, Type: far.Type, Scope: entries, ID: far.Name}
	key, err := resourcev2.AddressKey(address)
	if err != nil {
		return none, false
	}
	route := resourcev2.AccessRoute{Connection: far.Connection}
	if j.c.hub.admit(ctx, j.c.operation, access.Location{PluginID: far.Plugin, Route: route, Reference: resourcev2.ResourceReference{Address: address, Incarnation: nil}}) != nil {
		return none, false
	}
	reference := resourcev2.ResourceReference{Address: address, Incarnation: nil}
	named := Resource{PluginID: far.Plugin, Subject: resourcev2.Subject{Route: route, Reference: &reference, Part: nil}, AddressKey: key}
	return farEnd{res: far, address: address, named: named}, true
}

// recordedPair says whether a pair is one the history joins: the node is a resource it records, and so is the end, which is so when the connection of the end is read by the history now,
// in the type and the scope of the end. A pair of two such resources is never made here.
func (j *joiner) recordedPair(node int, far *farEnd) bool {
	if !j.seam || j.hood.Nodes[node].Unresolved {
		return false
	}
	_, why := j.c.reach.Ref(far.res.Plugin, far.named.Route, resourcev2.ResourceReference{Address: far.address, Incarnation: nil})
	return why == access.Reads
}

// reference says what the join found of a reference of a node: whether a holder was found that the caller may be told of. For the history's answer it takes back what the history counted as a
// reference with no holder when the holder is one it cannot see, which is live only; for a live walk, which the history has not seen, it counts what no holder was found for.
func (j *joiner) reference(node int, rule *graphhistory.KeyLinkRule, digest links.Digest, found bool) {
	if !j.seam {
		if !found {
			j.adjust[rule.Name]++
		}
		return
	}
	_, joined := j.matched[matchKey{node: node, rule: rule.Name, digest: digest}]
	_, beyond := j.beyond[beyondKey{node: node, rule: rule.Name}]
	if found && !joined && !beyond {
		j.adjust[rule.Name]--
	}
}

func (j *joiner) cut(rule string, far links.Resource) {
	if j.cuts[rule] == nil {
		j.cuts[rule] = make(map[links.Resource]struct{})
	}
	j.cuts[rule][far] = struct{}{}
}

// cause says that a bound cut the answer.
func (j *joiner) cause(cause Cause) {
	if !slices.Contains(j.causes, cause) {
		j.causes = append(j.causes, cause)
	}
}

// link makes the link of a node to one end, and the end a node of the answer when it is not one: it takes a place only where the walk has the depth and the answer the room.
func (j *joiner) link(node int, self links.Resource, far farEnd, key links.Key, rule *graphhistory.KeyLinkRule, as role) {
	end, placed := j.place(node, far, rule, as)
	if !placed {
		return
	}
	held, target := node, end
	switch {
	case as == roleHeld:
		held, target = end, node
	case as == rolePeer && compareResources(far.res, self) < 0:
		held, target = end, node
	}
	sense, _ := edgeSense(rule.Sense)
	source, last := edgeEnds(sense, held, target)
	via := j.viaOf(rule, j.valueOf(node, key), nil)
	if rule.Join == graphhistory.JoinPair {
		via.With = &ViaKey{Kind: rule.With, Value: ""}
	}
	j.edges = append(j.edges, Edge{
		Source: source, Target: last, Type: rule.Relationship, Label: "", Sense: sense, Origin: OriginKeys, Via: via, Conflict: j.disagree(self, far.res, rule),
		From: "", To: "",
	})
}

// valueOf is the value of a key of a node, when the node is one the live walk read and holds the keys of: the index holds digests and no value, and a window is told what the host can say.
func (j *joiner) valueOf(node int, key links.Key) string {
	for i := range j.live[node] {
		if held := &j.live[node][i]; held.Kind == key.Kind && links.DigestOf(held.Kind, held.Value) == key.Digest {
			return held.Value
		}
	}
	return ""
}

// place finds the node of an end, or makes it: an end the answer holds is linked wherever it is, a new one needs the depth the walk is asked for, in the sense the link reads, and a place
// among the nodes that the request allows. A resource the caller may read that the answer lacks says so with the bound that kept it out.
func (j *joiner) place(node int, far farEnd, rule *graphhistory.KeyLinkRule, as role) (int, bool) {
	id := nodeID{plugin: far.named.PluginID, connection: far.named.Route.Connection, key: far.named.AddressKey}
	if end, held := j.ids[id]; held {
		return end, true
	}
	depth, reaches := j.depthOf(node, rule.Sense, as)
	if !reaches {
		j.cause(CauseDepth)
		return 0, false
	}
	if len(j.hood.Nodes) >= j.maxNodes {
		j.cause(CauseNodes)
		return 0, false
	}
	j.hood.Nodes = append(j.hood.Nodes, Node{Resource: far.named, Depth: depth, State: NodeLive, Unresolved: false, Stub: nil})
	j.ids[id] = len(j.hood.Nodes) - 1
	return j.ids[id], true
}

// depthOf is the depth of an end that a link reaches from a node, in the sense the link reads: a link that reads from the node to the end is crossed down from a node that is at the root or below it,
// and one that reads from the end to the node is crossed up from a node at the root or above it. A link that reads both ways is crossed down when it can be, as the history does.
func (j *joiner) depthOf(node int, sense graphhistory.Sense, as role) (int, bool) {
	depth := j.hood.Nodes[node].Depth
	down := sense == graphhistory.SenseSymmetric || (as == roleRefers && sense == graphhistory.SenseForward) || (as == roleHeld && sense == graphhistory.SenseInverse)
	up := sense == graphhistory.SenseSymmetric || (as == roleRefers && sense == graphhistory.SenseInverse) || (as == roleHeld && sense == graphhistory.SenseForward)
	if down && depth >= 0 && depth+1 <= j.request.Down {
		return depth + 1, true
	}
	if up && depth <= 0 && depth-1 >= -j.request.Up {
		return depth - 1, true
	}
	return 0, false
}

// disagree says whether two holders of one value of a rule of holders disagree on another exclusive key: each holds a value of a kind the rule compares them on, and they share none.
func (j *joiner) disagree(self, far links.Resource, rule *graphhistory.KeyLinkRule) bool {
	if rule.Join != graphhistory.JoinHolders || len(rule.Agree) == 0 {
		return false
	}
	own, _ := j.l.src.Keys(self, nil)
	other, _ := j.l.src.Keys(far, nil)
	for _, kind := range rule.Agree {
		if holdsKind(own, kind) && holdsKind(other, kind) && !sharesHeld(own, other, kind) {
			return true
		}
	}
	return false
}

func holdsKind(keys []links.Key, kind string) bool {
	return slices.ContainsFunc(keys, func(key links.Key) bool { return key.Kind == kind && key.Relationship == "" })
}

// finish puts the links the join made into the answer, one link to a pair of resources, and the stubs, the cuts and the references with no holder.
func (j *joiner) finish() {
	slices.SortStableFunc(j.edges, func(a, b Edge) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Target, b.Target), cmp.Compare(a.Via.Rule, b.Via.Rule))
	})
	j.hood.Edges = keepLeast(append(j.hood.Edges, j.edges...))
	j.addStubs()
	j.mergeCuts()
	j.mergeDangling()
	if len(j.causes) > 0 {
		j.hood.Truncation.Truncated = true
		for _, cause := range j.causes {
			if !slices.Contains(j.hood.Truncation.Causes, cause) {
				j.hood.Truncation.Causes = append(j.hood.Truncation.Causes, cause)
			}
		}
	}
}

// keepLeast keeps one link of the keys for each pair of resources: the one of the least kind, then the least second kind, then the least rule. An edge that a resource declared is not one of them.
func keepLeast(edges []Edge) []Edge {
	type pair struct{ a, b int }
	least := make(map[pair]int)
	dropped := make([]bool, len(edges))
	for i := range edges {
		edge := &edges[i]
		if edge.Origin != OriginKeys {
			continue
		}
		key := pair{a: min(edge.Source, edge.Target), b: max(edge.Source, edge.Target)}
		first, seen := least[key]
		switch {
		case !seen:
			least[key] = i
		case lessLink(edge, &edges[first]):
			dropped[first], least[key] = true, i
		default:
			dropped[i] = true
		}
	}
	kept := edges[:0]
	for i := range edges {
		if !dropped[i] {
			kept = append(kept, edges[i])
		}
	}
	return kept
}

func lessLink(a, b *Edge) bool {
	return cmp.Or(cmp.Compare(a.Via.Kind, b.Via.Kind), cmp.Compare(withKind(a), withKind(b)), cmp.Compare(a.Via.Rule, b.Via.Rule)) < 0
}

func withKind(edge *Edge) string {
	if edge.Via.With == nil {
		return ""
	}
	return edge.Via.With.Kind
}

// addStubs makes a node for each stub, under the node it is the link of, in the depth the node allows: a stub is a leaf, one step from the node in a direction the walk was asked to go. It
// sets no cause for a stub it leaves out, so that what lies beyond the reach moves nothing the caller reads.
func (j *joiner) addStubs() {
	for _, stub := range slices.SortedFunc(maps.Keys(j.stubs), compareStubs) {
		depth, reaches := j.stubDepth(stub.near)
		if !reaches {
			continue
		}
		if j.stubsMade() >= graphhistory.MaxBeyondLinks {
			j.cause(CauseEdges)
			return
		}
		rule := j.l.rules.byName[stub.rule]
		j.hood.Nodes = append(j.hood.Nodes, Node{
			Resource: Resource{PluginID: stub.plugin, Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil, Part: nil}, AddressKey: ""},
			Depth:    depth, State: NodeLive, Unresolved: false, Stub: &Stub{Plugin: stub.plugin, Type: stub.typ},
		})
		j.hood.Edges = append(j.hood.Edges, Edge{
			Source: stub.near, Target: len(j.hood.Nodes) - 1, Type: rule.Relationship, Label: "", Sense: SenseSymmetric, Origin: OriginKeys,
			Via: &Via{Kind: stub.kind, Value: "", Rule: stub.rule, Strength: string(stub.strength), With: nil}, Conflict: false, From: "", To: "",
		})
	}
}

func (j *joiner) stubsMade() int {
	made := 0
	for i := range j.hood.Nodes {
		if j.hood.Nodes[i].Stub != nil {
			made++
		}
	}
	return made
}

func (j *joiner) stubDepth(node int) (int, bool) {
	depth := j.hood.Nodes[node].Depth
	switch {
	case depth >= 0 && depth+1 <= j.request.Down:
		return depth + 1, true
	case depth <= 0 && depth-1 >= -j.request.Up:
		return depth - 1, true
	}
	return 0, false
}

// mergeCuts adds the resources this join cut to the ones the history cut: they are different pairs, and each is counted once.
func (j *joiner) mergeCuts() {
	counts := maps.Clone(j.seamCuts)
	for rule, ends := range j.cuts {
		counts[rule] += len(ends)
	}
	for _, rule := range slices.Sorted(maps.Keys(counts)) {
		j.hood.LinkCuts = append(j.hood.LinkCuts, LinkCut{Rule: rule, Count: counts[rule]})
	}
	if len(counts) > 0 {
		j.cause(CauseFanOut)
	}
}

// mergeDangling says how many references of the nodes found no holder the caller may read: the history's count, less the references that a live end holds, which it cannot see.
func (j *joiner) mergeDangling() {
	rules := make(map[string]struct{}, len(j.seamDangling)+len(j.adjust))
	for rule := range j.seamDangling {
		rules[rule] = struct{}{}
	}
	for rule := range j.adjust {
		rules[rule] = struct{}{}
	}
	for _, name := range slices.Sorted(maps.Keys(rules)) {
		if count := j.seamDangling[name] + j.adjust[name]; count > 0 {
			j.hood.Coverage.Dangling = append(j.hood.Coverage.Dangling, Dangling{Kind: j.l.rules.byName[name].Kind, Rule: name, Count: count})
		}
	}
}

// compareResources is the order of the ends of the live index: the history orders holders by environment, type, scope key and name, byte for byte, and an end that is live only has no
// environment. A connection stands for it: what a connection reads is the environments it names, so the ends of one come together, and the order is stable, which is all the cap needs.
func compareResources(a, b links.Resource) int {
	return cmp.Or(cmp.Compare(a.Connection, b.Connection), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Plugin, b.Plugin))
}

func compareKeys(a, b links.Key) int {
	return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Relationship, b.Relationship), slices.Compare(a.Digest[:], b.Digest[:]))
}

func compareStubs(a, b stubKey) int {
	return cmp.Or(
		cmp.Compare(a.near, b.near), cmp.Compare(a.plugin, b.plugin), cmp.Compare(a.typ, b.typ), cmp.Compare(a.kind, b.kind), cmp.Compare(a.rule, b.rule), cmp.Compare(a.strength, b.strength),
	)
}

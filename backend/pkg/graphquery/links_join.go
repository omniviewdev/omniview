package graphquery

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// liveHolders reads only admitted live shards. Postings are unordered, so keep the first limit
// distinct admitted resources in index order, including the caller's one lookahead slot.
func (c *call) liveHolders(ctx context.Context, request *FindRequest, unit graphhistory.Unit, keys []graphhistory.Key, limit int) ([]Match, bool, error) {
	var result holderPage
	result.limit = limit
	for _, connection := range c.reach.Connections() {
		if !c.link.liveUnit(connection, unit) {
			continue
		}
		for _, key := range keys {
			digest := links.DigestOf(key.Kind, key.Value)
			if err := result.collect(ctx, c, connection.Key, unit, request.Prefix, digest); err != nil {
				return nil, false, err
			}
		}
	}
	// A list that nothing was added to is empty and not nil: a nil list is sent as null.
	if result.matches == nil {
		result.matches = []Match{}
	}
	return result.matches, result.scan, ctx.Err()
}

// Postings are not ordered. Keep just the first limit distinct, admitted members in
// index order, reusing one bounded read buffer across the admitted connections.
type holderPage struct {
	limit   int
	scan    bool
	page    []links.Resource
	held    []links.Resource
	matches []Match
}

func (p *holderPage) collect(ctx context.Context, c *call, key access.Key, unit graphhistory.Unit, prefix string, digest links.Digest) error {
	if p.page == nil {
		p.page = make([]links.Resource, max(p.limit, graphhistory.DefaultFindResults))
	}
	offset := 0
	for range maxFeedReads {
		n, next, err := c.link.src.Holders(ctx, key.Plugin, key.Connection, digest, offset, p.page)
		if err != nil {
			return err
		}
		for _, far := range p.page[:n] {
			if err = ctx.Err(); err != nil {
				return err
			}
			p.add(ctx, c, key, unit, prefix, far)
		}
		if next == 0 {
			return nil
		}
		offset = next
	}
	p.scan = true
	return nil
}

func (p *holderPage) add(ctx context.Context, c *call, key access.Key, unit graphhistory.Unit, prefix string, far links.Resource) {
	if unit.Type != "" && far.Type != unit.Type || unit.Scope != "" && far.Scope != unit.Scope || !strings.HasPrefix(far.Name, prefix) {
		return
	}
	if !c.link.livesInIndex(key, far.Type) || !c.link.current(key, far.Type) {
		return
	}
	i, exists := slices.BinarySearchFunc(p.held, far, compareResources)
	if exists || i >= p.limit {
		return
	}
	named, _ := c.readHolder(ctx, far, true)
	if named.Reference == nil {
		return
	}
	if len(p.held) == p.limit {
		p.held, p.matches = p.held[:p.limit-1], p.matches[:p.limit-1]
	}
	p.held = slices.Insert(p.held, i, far)
	p.matches = slices.Insert(p.matches, i, Match{Resource: named, State: NodeLive, Removed: false, RemovedAt: "", RemovedGap: "", Attributes: nil})
}

func (l *linkCall) liveUnit(connection access.Connection, unit graphhistory.Unit) bool {
	if connection.Reason != access.Reads && connection.Reason != access.NeverRecorded || !l.hasLive(connection.Key) {
		return false
	}
	if unit.Type == "" {
		return true
	}
	return l.livesInIndex(connection.Key, unit.Type)
}

// nodeID names a resource of an answer by what the history and the live index both know of it.
type nodeID struct{ plugin, connection, key string }

// valueKey names the ends of one value that the roots of a linked read share: the rule, what the far end does with the value, and the values that the near node holds of it.
type valueKey struct{ rule, relationship, values string }

// valueEnds are what one value was looked up to: the ends that are not the history's to join, and, on the capped side, the recorded holders that the caller reads, as many as the cap.
type valueEnds struct {
	ends     []farEnd
	recorded []graphhistory.Ref
}

// cappedValue is a value that the root of a linked read joined on the capped side: by what it is looked up, and by what the history listed of it.
type cappedValue struct {
	ends   valueKey
	listed matchKey
}

// linkedRootKeys is what the join of one root is given: the keys that the live walk read of it, none included, or, for a recorded root, the keys that the index held of it before the
// history's changes were read.
type linkedRootKeys struct {
	walked bool
	keys   []graphhistory.Key
	read   []links.Key
}

// recordedKeys is what the join of a recorded root is given: the keys that the index holds of it now, none when its type is not listed.
func (j *joiner) recordedKeys(root *Resource) linkedRootKeys {
	address := &root.Reference.Address
	connection := access.Key{Plugin: root.PluginID, Connection: root.Route.Connection}
	read := linkedRootKeys{walked: false, keys: nil, read: nil}
	if connection == access.HostKey() || j.l.current(connection, address.Type) {
		read.read = j.keysHeld(links.Resource{
			Plugin: root.PluginID, Connection: root.Route.Connection, Type: address.Type, Scope: access.ScopeKey(address.Scope), Name: address.ID,
		}, nil)
	}
	return read
}

// noteListed keeps, for the root of a linked read, a recorded holder that the history listed it with by a key on the capped side. The root is the node 0 of the join of its live ends.
func (c *call) noteListed(listed map[matchKey][]graphhistory.Ref, root, far graphhistory.Ref, link *graphhistory.Link) {
	rule := c.link.rules.byName[link.Via.Rule]
	// The cap of a rule of references is on the side that refers: the resources that refer to a holder are not capped.
	if link.Source != root && rule.Join == graphhistory.JoinReference {
		return
	}
	key := groupKey(0, rule, links.DigestOf(link.Via.Kind, link.Via.Value))
	listed[key] = append(listed[key], far)
}

// matchKey is a reference of a node, by rule and by the digest of its value.
type matchKey struct {
	node   int
	rule   string
	digest links.Digest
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
	res   links.Resource
	key   links.Key
	named Resource
}

// An admission is good only for this read, and never past a stall of the connection.
type endAdmission struct {
	named   Resource
	refused bool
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

	dangling map[string]int
	// open and shut are the relationships of the references of the node that is joined now: held by no resource, and those of which that is not known.
	open, shut []string
	// whole are the types that the index holds all of, by the connections that a node with an unanswered reference is of.
	whole map[access.Key][]string
	// readsAll says whether the caller reads whole populations, once it was asked.
	readsAll *bool
	matched  map[matchKey]int
	places   map[servedKey]served

	// values holds, for the join of a linked read, what each value that it has looked up was looked up to, so that the roots that share a value look it up once. It is nil for a neighbourhood.
	values map[valueKey]valueEnds
	// capped are the values of the capped side that the root a linked read joins now joined, and read its keys as the index held them, for a recorded root.
	capped []cappedValue
	read   []links.Key

	// All groups reuse the same scratch space. A resource can be a candidate for many near nodes.
	ends map[links.Resource]endAdmission
	// host are the host's own nodes, read when the first is needed.
	host map[links.Resource][]links.Key
	// hostHits are the host's own nodes by the keys they carry.
	hostHits   map[links.Digest][]links.Hit
	candidates map[links.Resource]links.Key
	visible    []farEnd
	hidden     []links.Resource
	hits       []links.Hit
	keys       []links.Key
	farKeys    []links.Key
}

func newJoiner(c *call, request *NeighbourhoodRequest, seam bool) *joiner {
	maxNodes := request.MaxNodes
	if maxNodes == 0 {
		maxNodes = MaxNeighbourhoodNodes
	}
	return &joiner{
		c: c, l: c.link, request: request, hood: nil, seam: seam, atNow: request.At == "", maxNodes: maxNodes, near: 0, ids: make(map[nodeID]int), live: nil,
		edges: nil, stubs: make(map[stubKey]struct{}), cuts: make(map[string]map[links.Resource]struct{}), causes: nil,
		dangling: nil, open: nil, shut: nil, whole: nil, readsAll: nil, matched: make(map[matchKey]int), places: make(map[servedKey]served), hits: nil, keys: nil, farKeys: nil,
		ends: nil, host: nil, hostHits: nil, candidates: nil, visible: nil, hidden: nil, values: nil, capped: nil, read: nil,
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
	edge, rule, err := j.c.keyedEdge(link, held, target)
	if err != nil {
		return Edge{}, err
	}
	digest := links.DigestOf(link.Via.Kind, link.Via.Value)
	j.matched[groupKey(held, rule, digest)]++
	if rule.Join != graphhistory.JoinReference {
		j.matched[groupKey(target, rule, digest)]++
	}
	return edge, nil
}

// checkSeam validates the history's aggregates but never publishes them. They include resources the hub cannot
// check. Withholding them only after a refusal would itself reveal the refusal. Keep unrelated bounds intact.
func (j *joiner) checkSeam(ctx context.Context, out *graphhistory.NeighbourhoodResult) error {
	for _, cut := range out.LinkCuts {
		if j.l.rules.byName[cut.Rule] == nil || cut.Count <= 0 {
			return resourcev2.NewError("INTERNAL", "Graph history counted links that no rule in force makes.")
		}
	}
	for _, count := range out.Coverage.Dangling {
		if j.l.rules.byName[count.Rule] == nil || count.Count <= 0 {
			return resourcev2.NewError("INTERNAL", "Graph history counted references that no rule in force joins.")
		}
	}
	if len(out.LinkCuts) != 0 {
		truncation := &out.Truncation
		truncation.Causes = slices.DeleteFunc(truncation.Causes, func(cause graphhistory.Cause) bool { return cause == graphhistory.CauseFanOut })
		truncation.Truncated = len(truncation.Causes) > 0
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
	plugin, found := j.l.walk.ServedBy(ctx, environment, typ)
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
	if !named || j.hood.Nodes[node].State != NodeLive {
		return nil
	}
	connection := access.Key{Plugin: self.Plugin, Connection: self.Connection}
	j.keys = j.keys[:0]
	if current, walked := j.live[node]; walked {
		for _, key := range current {
			j.keys = append(j.keys, links.Key{Kind: key.Kind, Digest: links.DigestOf(key.Kind, key.Value), Relationship: key.Relationship})
		}
	} else if j.values != nil {
		j.keys = append(j.keys, j.read...)
	} else if connection == access.HostKey() || j.l.current(connection, self.Type) {
		j.keys = j.keysHeld(self, j.keys)
	}
	slices.SortFunc(j.keys, compareKeys)
	j.open, j.shut = j.open[:0], j.shut[:0]
	for i, key := range j.keys {
		if key.Relationship != "" && !j.follows(key) {
			j.shut = append(j.shut, key.Relationship)
		}
		for _, rule := range j.l.rules.byKind[key.Kind] {
			if rule.Join == graphhistory.JoinPair && i > 0 && j.keys[i-1].Kind == key.Kind {
				continue
			}
			if err := j.keyRule(ctx, node, self, key, rule); err != nil {
				return err
			}
		}
	}
	j.answer(ctx, node, connection, self.Type)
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

// A pair is a single group per node and rule, even if several of its primary values match.
func groupKey(node int, rule *graphhistory.KeyLinkRule, digest links.Digest) matchKey {
	if rule.Join == graphhistory.JoinPair {
		digest = links.Digest{}
	}
	return matchKey{node: node, rule: rule.Name, digest: digest}
}

// group collects visible ends before ordering. Recorded matches occupy the first slots; the uncapped reverse side occupies none.
func (j *joiner) group(ctx context.Context, node int, self links.Resource, key links.Key, rule *graphhistory.KeyLinkRule, as role) error {
	j.l.used[access.Key{Plugin: self.Plugin, Connection: self.Connection}] = true
	var visible []farEnd
	var hidden []links.Resource
	var err error
	if j.values != nil {
		visible, err = j.sharedEnds(ctx, node, self, key, rule, as)
	} else {
		visible, hidden, err = j.partition(ctx, self, key, rule, as)
	}
	if err != nil {
		return err
	}
	if as == roleRefers && j.values == nil {
		j.noteReference(node, self, key, rule)
	}
	if !j.seam && as == roleRefers && len(visible) == 0 && len(hidden) == 0 {
		if j.dangling == nil {
			j.dangling = make(map[string]int)
		}
		j.dangling[rule.Name]++
	}
	slices.SortFunc(visible, func(a, b farEnd) int { return compareResources(a.res, b.res) })
	room := max(0, graphhistory.MaxLinksPerReference-j.matched[groupKey(node, rule, key.Digest)])
	if as != roleHeld && len(visible) > room {
		for _, far := range visible[room:] {
			j.cut(rule.Name, far.res)
		}
		visible = visible[:room]
	}
	for _, far := range visible {
		j.link(node, self, far, far.key, rule, as)
	}
	for _, far := range hidden {
		j.stubs[stubKey{near: node, kind: rule.Kind, rule: rule.Name, strength: rule.Strength, plugin: far.Plugin, typ: far.Type}] = struct{}{}
	}
	return nil
}

// sharedEnds is the ends of one value that are live only and that the caller may read, the first of them in the order of the index, without the node that asks: as many as the cap on a
// reference and one more, which says that the cap cut them, or, for the side that is not capped, as a count holds. The index is asked once for a value, however many roots share it, and no
// further than the ends that are kept.
func (j *joiner) sharedEnds(ctx context.Context, node int, self links.Resource, key links.Key, rule *graphhistory.KeyLinkRule, as role) ([]farEnd, error) {
	id := valueKey{rule: rule.Name, relationship: "", values: string(key.Digest[:])}
	if as == roleHeld {
		id.relationship = rule.Relationship
	}
	if rule.Join == graphhistory.JoinPair {
		// The ends of a pair hold a value of each of its kinds that the node holds too: they are those of all the values the node holds, and a value it only refers to is none of them.
		var values []byte
		for _, held := range j.keys {
			if held.Relationship == "" && (held.Kind == rule.Kind || held.Kind == rule.With) {
				values = append(values, held.Digest[:]...)
			}
		}
		id.values = string(values)
	}
	found, known := j.values[id]
	if !known {
		var err error
		if found, err = j.lookUp(ctx, key, rule, as); err != nil {
			return nil, err
		}
		j.values[id] = found
	}
	if as != roleHeld {
		j.capped = append(j.capped, cappedValue{ends: id, listed: groupKey(node, rule, key.Digest)})
	}
	j.visible = j.visible[:0]
	for _, far := range found.ends {
		if far.res != self {
			j.visible = append(j.visible, far)
		}
	}
	return j.visible, nil
}

// sparesOfAValue is how many ends of a value a linked read keeps past the most a root is linked to: one that says that the bound cut them, and one that may be the root that asks.
const sparesOfAValue = 2

// lookUp reads the ends of a value for [joiner.sharedEnds]: the ends of the role, in reach and admitted, up to the bound and its spares. For a recorded root the recorded ones are the
// history's to join, and on the capped side as many of them as the cap are kept, to say whether they fill it.
func (j *joiner) lookUp(ctx context.Context, key links.Key, rule *graphhistory.KeyLinkRule, as role) (valueEnds, error) {
	keep, recorded := graphhistory.MaxLinksPerReference+sparesOfAValue, graphhistory.MaxLinksPerReference
	if as == roleHeld {
		keep, recorded = MaxCount+sparesOfAValue, 0
	}
	if !j.seam {
		recorded = 0
	}
	var none links.Resource
	j.collect(none, key, rule, as)
	var found valueEnds
	for _, far := range slices.SortedFunc(maps.Keys(j.candidates), compareResources) {
		if len(found.ends) == keep && len(found.recorded) == recorded {
			break
		}
		if err := ctx.Err(); err != nil {
			return found, err
		}
		if ref, is := j.recordedHolder(far, rule); is && j.seam {
			if err := j.keepRecorded(ctx, &found, ref, recorded); err != nil {
				return found, err
			}
		} else if end, readable := j.candidate(ctx, far, rule); readable && len(found.ends) < keep {
			found.ends = append(found.ends, farEnd{res: far, key: j.candidates[far], named: end.named})
		}
	}
	return found, nil
}

// keepRecorded keeps a recorded holder of a value that the caller reads, once, while there are fewer than asked for.
func (j *joiner) keepRecorded(ctx context.Context, found *valueEnds, ref graphhistory.Ref, most int) error {
	if len(found.recorded) == most || slices.Contains(found.recorded, ref) {
		return nil
	}
	admitted, err := j.c.admitEnd(ctx, ref, true)
	if admitted {
		found.recorded = append(found.recorded, ref)
	}
	return err
}

// recordedHolder is the recorded resource that a candidate of the index names, and whether it is one that holds the value by the rule: a candidate of a rule of a pair shares a second kind
// too.
func (j *joiner) recordedHolder(far links.Resource, rule *graphhistory.KeyLinkRule) (graphhistory.Ref, bool) {
	var none graphhistory.Ref
	route, reference, ok := holderReference(far)
	if !ok {
		return none, false
	}
	ref, why := j.c.reach.Ref(far.Plugin, route, reference)
	if why != access.Reads {
		return none, false
	}
	if rule.Join == graphhistory.JoinPair {
		j.farKeys = j.keysHeld(far, j.farKeys[:0])
		if !sharesHeld(j.keys, j.farKeys, rule.With) {
			return none, false
		}
	}
	return ref, true
}

// candidate admits one candidate of the index: it shares what the rule asks, a list of its type ended once, and the caller may read it. The second result is false for one that is not a match
// that the caller reads; the first then says whether it is refused.
func (j *joiner) candidate(ctx context.Context, far links.Resource, rule *graphhistory.KeyLinkRule) (endAdmission, bool) {
	var none endAdmission
	if rule.Join == graphhistory.JoinPair {
		j.farKeys = j.keysHeld(far, j.farKeys[:0])
		if !sharesHeld(j.keys, j.farKeys, rule.With) {
			return none, false
		}
	}
	connection := access.Key{Plugin: far.Plugin, Connection: far.Connection}
	if connection != access.HostKey() && !j.l.current(connection, far.Type) {
		return none, false
	}
	end, known := j.ends[far]
	if !known {
		end.named, end.refused = j.c.readHolder(ctx, far, j.seam)
		if j.ends == nil {
			j.ends = make(map[links.Resource]endAdmission)
		}
		j.ends[far] = end
	}
	if end.named.Reference == nil {
		return end, false
	}
	j.l.used[connection] = true
	return end, true
}

// collect collects each distinct hit once. A pair takes the union across all primary values before the one cap.
func (j *joiner) collect(self links.Resource, key links.Key, rule *graphhistory.KeyLinkRule, as role) {
	want := ""
	if as == roleHeld {
		want = rule.Relationship
	}
	keys := []links.Key{key}
	if rule.Join == graphhistory.JoinPair {
		keys = j.keys
	}
	clear(j.candidates)
	for _, primary := range keys {
		if primary.Kind != key.Kind || primary.Relationship != key.Relationship {
			continue
		}
		j.hits = j.lookup(primary.Digest, j.hits[:0])
		for _, hit := range j.hits {
			if hit.Relationship != want || hit.Resource == self {
				continue
			}
			if j.candidates == nil {
				j.candidates = make(map[links.Resource]links.Key)
			}
			if _, seen := j.candidates[hit.Resource]; !seen {
				j.candidates[hit.Resource] = primary
			}
		}
	}
}

// hostNodes are the host's own nodes that carry keys and that the caller reads, with their keys as the index says keys. No index holds them.
func (j *joiner) hostNodes() map[links.Resource][]links.Key {
	if j.host != nil {
		return j.host
	}
	j.host, j.hostHits = make(map[links.Resource][]links.Key), make(map[links.Digest][]links.Hit)
	host := access.HostKey()
	if !slices.ContainsFunc(j.c.reach.Connections(), func(one access.Connection) bool { return one.Key == host && one.Reason == access.Reads }) {
		return j.host
	}
	for _, node := range j.l.src.HostNodes() {
		res := links.Resource{Plugin: host.Plugin, Connection: host.Connection, Type: node.Type, Scope: node.Scope, Name: node.Name}
		route, reference, ok := holderReference(res)
		if !ok {
			continue
		}
		reference.Address.Provider, reference.Address.Authority = access.HostPlugin, access.HostAuthority
		if _, why := j.c.reach.Ref(host.Plugin, route, reference); why != access.Reads {
			continue
		}
		keys := make([]links.Key, len(node.Keys))
		for i, key := range node.Keys {
			digest := links.DigestOf(key.Kind, key.Value)
			keys[i] = links.Key{Kind: key.Kind, Digest: digest, Relationship: key.Relationship}
			j.hostHits[digest] = append(j.hostHits[digest], links.Hit{Resource: res, Relationship: key.Relationship})
		}
		j.host[res] = keys
	}
	return j.host
}

// keysHeld is [links.Reader.Keys] of the index and of the host's own nodes.
func (j *joiner) keysHeld(resource links.Resource, into []links.Key) []links.Key {
	if resource.Plugin == access.HostPlugin && resource.Connection == access.HostConnection {
		return append(into, j.hostNodes()[resource]...)
	}
	keys, _ := j.l.src.Keys(resource, into)
	return keys
}

// lookup is [links.Reader.Lookup] of the index and, for a node that no history holds, of the host's own nodes: the history joins those with what it holds.
func (j *joiner) lookup(digest links.Digest, into []links.Hit) []links.Hit {
	into = j.l.src.Lookup(digest, into)
	if j.seam {
		return into
	}
	j.hostNodes()
	return append(into, j.hostHits[digest]...)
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

// partition distinguishes a refusal (eligible for a stub) from an end that is not listed, not connected or capped (not a match at all).
func (j *joiner) partition(ctx context.Context, self links.Resource, key links.Key, rule *graphhistory.KeyLinkRule, as role) ([]farEnd, []links.Resource, error) {
	j.collect(self, key, rule, as)
	j.visible, j.hidden = j.visible[:0], j.hidden[:0]
	for far, primary := range j.candidates {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if end, readable := j.candidate(ctx, far, rule); readable {
			j.visible = append(j.visible, farEnd{res: far, key: primary, named: end.named})
		} else if end.refused && j.l.stubsTold() {
			j.hidden = append(j.hidden, far)
		}
	}
	return j.visible, j.hidden, nil
}

// readHolder checks the population before asking the plugin for a binding. A missing recording does not imply a live listing.
func (c *call) readHolder(ctx context.Context, far links.Resource, seam bool) (Resource, bool) {
	var none Resource
	connection := access.Key{Plugin: far.Plugin, Connection: far.Connection}
	route, reference, ok := holderReference(far)
	if !ok {
		return none, false
	}
	_, why := c.reach.Ref(far.Plugin, route, reference)
	switch why {
	case access.Reads:
		if seam {
			return none, false // Both ends are recorded; only the history joins this pair.
		}
	case access.NeverRecorded:
		if !c.link.livesInIndex(connection, far.Type) {
			return none, false
		}
	case access.NotObserved:
		// The history does not read it just now, so that it joins no pair of it: the index holds what was seen of it last.
		if !awaited(c.reach, connection, far.Type) {
			return none, false
		}
	case access.NotPermitted, access.Unlisted:
		return none, true
	case access.NotConnected, access.Capped:
		return none, false
	}
	var named Resource
	var refused bool
	var err error
	c.link.walk.Check(ctx, connection, func(part context.Context) {
		provider, authority, bound := c.link.src.Binding(part, far.Plugin, far.Connection, far.Type)
		if !bound {
			return
		}
		reference.Address.Provider, reference.Address.Authority = provider, authority
		location := access.Location{PluginID: far.Plugin, Route: route, Reference: reference}
		if c.hub.admit(part, c.operation, location) != nil {
			// A refusal inside a recorded population is silent, as it is for a recorded root.
			refused = why == access.NeverRecorded
			return
		}
		named, err = namedResource(location)
	})
	if err != nil || c.link.walk.Stalled(connection) {
		return none, false
	}
	return named, refused
}

// holderReference is how a resource of the index is named to the reach: the route and the reference, without the provider and authority that the connection's binding adds. It is false for one
// whose scope is no scope.
func holderReference(far links.Resource) (resourcev2.AccessRoute, resourcev2.ResourceReference, bool) {
	route := resourcev2.AccessRoute{Connection: far.Connection}
	scope, err := graphhistory.ParseScopeKey(far.Scope)
	if err != nil {
		var none resourcev2.ResourceReference
		return route, none, false
	}
	entries := make([]resourcev2.ScopeEntry, len(scope))
	for i, entry := range scope {
		entries[i] = resourcev2.ScopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	return route, resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{Provider: "", Authority: "", Type: far.Type, Scope: entries, ID: far.Name}, Incarnation: nil}, true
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
	via := j.l.viaOf(rule, j.valueOf(node, key), nil)
	if rule.Join == graphhistory.JoinPair {
		via = j.pairVia(node, far.res, rule)
	}
	j.edges = append(j.edges, Edge{
		Source: source, Target: last, Type: rule.Relationship, Label: "", Sense: sense, Origin: OriginKeys, Via: via, Conflict: j.disagree(self, far.res, rule),
		From: "", To: "",
	})
}

// pairVia says what made the link of a pair: the two kinds, and the least value of each that both ends hold, in byte order, as the history says it of a pair it joins. The index holds the digests of
// values and no value, so the values are told when the near node is one that the live walk read the keys of: its values are the shared ones where the far end holds their digests. A link of a near
// node that is recorded says the two kinds and the rule and no value: the values are the live end's, and a neighbourhood does not go to its plugin for them.
func (j *joiner) pairVia(node int, far links.Resource, rule *graphhistory.KeyLinkRule) *Via {
	primary, secondary, told := j.pairValues(node, far, rule)
	if !told {
		primary, secondary = "", ""
	}
	return j.l.viaOf(rule, primary, &graphhistory.LinkKey{Kind: rule.With, Value: secondary})
}

// pairValues is the least shared value of each kind of a rule of a pair, from the keys that the live walk read of the near node, and false when there are none or when they share nothing of a kind
// with the far end.
func (j *joiner) pairValues(node int, far links.Resource, rule *graphhistory.KeyLinkRule) (string, string, bool) {
	held := j.live[node]
	if len(held) == 0 {
		return "", "", false
	}
	j.farKeys = j.keysHeld(far, j.farKeys[:0])
	primary, foundPrimary := leastShared(held, j.farKeys, rule.Kind)
	secondary, foundSecondary := leastShared(held, j.farKeys, rule.With)
	return primary, secondary, foundPrimary && foundSecondary
}

// leastShared is the least value, in byte order, of a kind that the keys of a node hold and that the other end holds too: the digest of a value says whether the other end holds it.
func leastShared(held []graphhistory.Key, other []links.Key, kind string) (string, bool) {
	var least string
	found := false
	for i := range held {
		key := &held[i]
		if key.Kind != kind || key.Relationship != "" || (found && key.Value >= least) {
			continue
		}
		digest := links.DigestOf(kind, key.Value)
		if slices.ContainsFunc(other, func(shared links.Key) bool {
			return shared.Kind == kind && shared.Relationship == "" && shared.Digest == digest
		}) {
			least, found = key.Value, true
		}
	}
	return least, found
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
	j.hood.Nodes = append(j.hood.Nodes, Node{Resource: far.named, Depth: depth, State: NodeLive, Unresolved: false, Stub: nil, Attributes: nil})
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
	own := j.keysHeld(self, nil)
	other := j.keysHeld(far, nil)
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
	j.reportCounts()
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

// addStubs uses only the node slots left after all readable ends have been placed.
func (j *joiner) addStubs() {
	made := 0
	for _, stub := range slices.SortedFunc(maps.Keys(j.stubs), compareStubs) {
		depth, reaches := j.stubDepth(stub.near)
		if !reaches {
			continue
		}
		if len(j.hood.Nodes) >= j.maxNodes || made >= graphhistory.MaxBeyondLinks {
			j.cause(CauseNodes)
			return
		}
		made++
		rule := j.l.rules.byName[stub.rule]
		j.hood.Nodes = append(j.hood.Nodes, Node{
			Resource: Resource{PluginID: stub.plugin, Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil, Part: nil}, AddressKey: "", Handle: ""},
			Depth:    depth, State: NodeLive, Unresolved: false, Stub: &Stub{Plugin: stub.plugin, Type: stub.typ}, Attributes: nil,
		})
		j.hood.Edges = append(j.hood.Edges, Edge{
			Source: stub.near, Target: len(j.hood.Nodes) - 1, Type: rule.Relationship, Label: "", Sense: SenseSymmetric, Origin: OriginKeys,
			Via: &Via{Kind: stub.kind, Value: "", Rule: stub.rule, Strength: string(stub.strength), With: nil}, Conflict: false, From: "", To: "",
		})
	}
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

// reportCounts includes only cuts of admitted live matches and unresolved references of a live walk.
func (j *joiner) reportCounts() {
	for _, rule := range slices.Sorted(maps.Keys(j.cuts)) {
		j.hood.LinkCuts = append(j.hood.LinkCuts, LinkCut{Rule: rule, Count: len(j.cuts[rule])})
	}
	if len(j.cuts) > 0 {
		j.cause(CauseFanOut)
	}
	for _, name := range slices.Sorted(maps.Keys(j.dangling)) {
		j.hood.Coverage.Dangling = append(j.hood.Coverage.Dangling, Dangling{Kind: j.l.rules.byName[name].Kind, Rule: name, Count: j.dangling[name]})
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

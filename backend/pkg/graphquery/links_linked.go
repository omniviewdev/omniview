package graphquery

import (
	"cmp"
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// How a linked read follows links. The history joins the pairs that both ends of are recorded, in the first hop it counts and lists; the hub joins the ends that are live only, one root at a
// time with the joiner of a neighbourhood, and appends them to the list of the root after what the history, or the live walk, listed.

// followLinked has a linked read of recorded roots follow the links that keys make, for a caller that follows them and reads every member of its reach: the history caps the holders of a
// reference before the host admits any of them, so that one it refused would take the place of one that the caller reads. Every other caller is given the plain read.
func (c *call) followLinked(ctx context.Context, request *LinkedRequest) error {
	c.beginLinks(ctx, request.Links, request.Relationships)
	if c.link != nil && !c.wholeReach(ctx) {
		c.link = nil
	}
	if c.link == nil {
		return nil
	}
	c.link.historyCaps = true
	return c.reachLinked(ctx)
}

// linkedJoiner joins the live ends of the roots of a linked read, one root at a time. seam says that the history made the list of the roots, so that a pair that both ends of are recorded is
// not joined again. It places every end it finds, up to the most a count holds, and looks each value up once for all the roots.
func (c *call) linkedJoiner(at Instant, seam bool) *joiner {
	join := newJoiner(c, &NeighbourhoodRequest{
		Target: c.target, At: at, Up: 1, Down: 1, Relationships: nil, Attributes: nil, Counts: false, CountBy: "", MaxNodes: MaxCount + 1, Links: c.link.mode,
	}, seam)
	join.values = make(map[valueKey]valueEnds)
	return join
}

// linkedEnd is a live end that a key joins a root to, and the link that joins them.
type linkedEnd struct {
	node Node
	edge Edge
}

// linkedEnds is what the join of one root found: the live ends of the types that were asked for, and whether there were more than a count holds, the cap left one out, or the count of the root
// is not proved exact.
type linkedEnds struct {
	ends             []linkedEnd
	more, cut, lower bool
}

// endsOf joins the keys of one root and returns the live ends of the types that were asked for, in order of plugin, type, scope and name. One link stands for an end, as in a neighbourhood.
func (j *joiner) endsOf(ctx context.Context, root Resource, of *linkedRootKeys, types []string) (linkedEnds, error) {
	// Only the nodes, the root first, and the edges the join appends are read of it.
	j.hood = new(Neighbourhood)
	j.hood.Nodes = []Node{{Resource: root, Depth: 0, State: NodeLive, Unresolved: false, Stub: nil, Attributes: nil, Findings: nil}}
	j.near, j.edges, j.causes, j.keys, j.capped, j.read = 1, j.edges[:0], j.causes[:0], j.keys[:0], j.capped[:0], of.read
	clear(j.ids)
	clear(j.stubs)
	clear(j.cuts)
	j.ids[nodeID{plugin: root.PluginID, connection: root.Route.Connection, key: root.AddressKey}] = 0
	j.live = nil
	if of.walked {
		j.live = map[int][]graphhistory.Key{0: of.keys}
	}
	var none linkedEnds
	if err := j.node(ctx, 0); err != nil {
		return none, err
	}
	slices.SortStableFunc(j.edges, func(a, b Edge) int {
		return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Target, b.Target), cmp.Compare(a.Via.Rule, b.Via.Rule))
	})
	kept := keepLeast(j.edges)
	ends := make([]linkedEnd, 0, len(kept))
	for _, edge := range kept {
		// The root is the node 0 and no live end is another resource's near node, so the other end of the edge is the sum of the two.
		node := j.hood.Nodes[edge.Source+edge.Target]
		if !slices.Contains(types, node.Resource.Reference.Address.Type) {
			continue
		}
		node.Depth = 1
		if edge.Source != 0 && edge.Sense != SenseSymmetric {
			node.Depth = -1
		}
		ends = append(ends, linkedEnd{node: node, edge: edge})
	}
	slices.SortFunc(ends, func(a, b linkedEnd) int { return compareListed(&a.node.Resource, &b.node.Resource) })
	return linkedEnds{ends: ends, more: slices.Contains(j.causes, CauseNodes), cut: len(j.cuts) > 0, lower: false}, nil
}

// compareListed is the order in which the live ends of a root are listed: by plugin, type, scope key and name, and by connection when those are the same.
func compareListed(a, b *Resource) int {
	first, second := &a.Reference.Address, &b.Reference.Address
	return cmp.Or(
		cmp.Compare(a.PluginID, b.PluginID), cmp.Compare(first.Type, second.Type), cmp.Compare(access.ScopeKey(first.Scope), access.ScopeKey(second.Scope)),
		cmp.Compare(first.ID, second.ID), cmp.Compare(a.Route.Connection, b.Route.Connection),
	)
}

// showEnds gives the live ends that a root was listed with, from a position of its list on, as the caller is told a resource: with a handle for one that is told handles (see [call.shown]).
func (c *call) showEnds(root *LinkedRoot, from int) error {
	for i := from; i < len(root.Nodes); i++ {
		resource, err := c.shown(root.Nodes[i].Resource)
		if err != nil {
			return err
		}
		root.Nodes[i].Resource = resource
	}
	return nil
}

// appendEnds lists the live ends of a root after what it lists, counts them, cuts the list at the limit and names in the truncation what cut it. A far resource is listed and counted once:
// one that the list holds, or that rest names as counted and not listed, is left out. disjoint says that what is listed and counted holds no live resource, as that of the history does; a
// live walk can count one, and when it did not name all that it counted, whether an end is among the others is unknown, so that the count is then a lower bound, as it is when the join says so.
func appendEnds(truncation *Truncation, root *LinkedRoot, found *linkedEnds, rest []nodeID, limit int, disjoint bool) {
	held := make(map[nodeID]bool, len(root.Nodes)+len(rest))
	for i := range root.Nodes {
		resource := &root.Nodes[i].Resource
		held[nodeID{plugin: resource.PluginID, connection: resource.Route.Connection, key: resource.AddressKey}] = true
	}
	for _, id := range rest {
		held[id] = true
	}
	whole := disjoint || root.Count.N == len(held)
	added := 0
	for i := range found.ends {
		resource := &found.ends[i].node.Resource
		if held[nodeID{plugin: resource.PluginID, connection: resource.Route.Connection, key: resource.AddressKey}] {
			continue
		}
		added++
		if len(root.Nodes) >= limit {
			continue
		}
		position := len(root.Nodes) + 1
		edge := found.ends[i].edge
		if edge.Source == 0 {
			edge.Target = position
		} else {
			edge.Source = position
		}
		root.Nodes, root.Edges = append(root.Nodes, found.ends[i].node), append(root.Edges, edge)
	}
	bounded := found.more || found.lower
	switch {
	case added == 0:
	case whole:
		root.Count.N += added
	default:
		// The ones listed and the ones added are all counted, and so are those that the walk counted.
		root.Count.N, bounded = max(root.Count.N, len(held)+added), true
	}
	if root.Count.N > MaxCount {
		root.Count.N, bounded = MaxCount, true
	}
	if len(root.Nodes) > limit {
		root.Nodes, root.Edges = root.Nodes[:limit], root.Edges[:limit]
	}
	if bounded {
		root.Count.AtLeast = true
		cutBy(truncation, CauseScan)
	}
	if root.Count.N > len(root.Nodes) {
		cutBy(truncation, CauseNodes)
	}
	if found.cut {
		cutBy(truncation, CauseFanOut)
	}
}

// cutBy names a bound that cut an answer, once.
func cutBy(truncation *Truncation, cause Cause) {
	if !slices.Contains(truncation.Causes, cause) {
		truncation.Causes = append(truncation.Causes, cause)
	}
	truncation.Truncated = true
}

// completeLinked appends to the list of each found root of a recorded read the resources that keys join it to and that are live only, which no history holds, when the read is of now, and
// says how far to trust the links of the answer. A read of another instant has no live end to join: what the history does not record is told as left out. The count of a root is a lower
// bound unless [joiner.countIsExact] proves it exact, which it never does of another instant.
func (c *call) completeLinked(ctx context.Context, request *LinkedRequest, asked *graphhistory.LinkedQuery, batch *linkedBatch, answer *Linked) error {
	atNow := request.At == ""
	join := c.linkedJoiner(request.At, true)
	named, read, err := c.readRecordedRoots(ctx, join, asked, batch, answer)
	if err != nil {
		return err
	}
	// The keys are read before the changes are, so that a root that changed by the time its keys were read is seen to have.
	var changes []rootChange
	if atNow {
		if changes, err = c.changedSince(ctx, request, asked, batch, earlierSnapshot(asked.At, graphhistory.Instant(answer.Settled))); err != nil {
			return err
		}
	}
	limit := cmp.Or(request.PerRoot, DefaultLinkedPerRoot)
	untold := answer.Coverage.UnobservedTotal > len(answer.Coverage.Unobserved)
	// Named before the roots are counted: no count of an answer that names a type asked for as pending is exact.
	if atNow && c.namePending(&answer.Coverage, asked.Kinds) {
		untold = true
	}
	// The hub leaves the recorded pairs to the history, which joined them by the rules it had accepted: they are those in force only if it held them when the read began and holds them now.
	unjoined := atNow && (!c.link.held || !c.link.src.HistoryHolds(c.link.active))
	for i, position := range batch.positions {
		root := &answer.Roots[position]
		if !root.Found {
			continue
		}
		var found linkedEnds
		// The keys of the index are what the root holds now, and the history's list is of its snapshot: a root that was replaced or removed since is joined by none.
		if !atNow || changes[i] == rootReplaced {
			found.lower = true
		} else {
			if found, err = join.endsOf(ctx, named[i], &read[i], asked.Kinds); err != nil {
				return err
			}
			proof := rootProof{root: &named[i], types: asked.Kinds, unobserved: answer.Coverage.Unobserved, found: &found, live: false, unjoined: unjoined, listed: batch.listed[i]}
			found.lower = untold || changes[i] != rootUnchanged || !join.countIsExact(&proof)
		}
		from := len(root.Nodes)
		appendEnds(&answer.Truncation, root, &found, nil, limit, true)
		if err = c.showEnds(root, from); err != nil {
			return err
		}
	}
	c.linkCoverage(&answer.Coverage, atNow, true)
	return ctx.Err()
}

// readRecordedRoots names each found root of a recorded read, by its place among those asked of the history, and reads the keys that the index holds of it now.
func (c *call) readRecordedRoots(ctx context.Context, join *joiner, asked *graphhistory.LinkedQuery, batch *linkedBatch, answer *Linked) ([]Resource, []linkedRootKeys, error) {
	named := make([]Resource, len(batch.positions))
	read := make([]linkedRootKeys, len(batch.positions))
	for i, position := range batch.positions {
		if !answer.Roots[position].Found {
			continue
		}
		var err error
		if named[i], err = c.namedOf(ctx, asked.Roots[i], ""); err != nil {
			return nil, nil, err
		}
		if join.atNow {
			read[i] = join.recordedKeys(&named[i])
		}
	}
	return named, read, nil
}

// rootAt is the resource that a linked read asked about at a position of its answer.
func (r *LinkedRequest) rootAt(position int) *resourcev2.ResourceReference {
	if r.Target.Reference != nil {
		return r.Target.Reference
	}
	return &r.Roots[position]
}

// rootChange is what became of a root of a linked read since the instant the history read it: nothing, a change of the object that its name holds, or another object or none.
type rootChange uint8

const (
	rootUnchanged rootChange = iota
	rootModified
	rootReplaced
)

// changedSince says, for each root that was asked of the history, what became of it since the instant it was read: it was removed or added since, a change of it names another incarnation
// than the request did, or it changed. One read of the changes of their populations says it for all of them; when they are more than it holds, any of them may have been replaced. A history
// that settles no instant says nothing to read from, and any of them may have changed.
func (c *call) changedSince(ctx context.Context, request *LinkedRequest, asked *graphhistory.LinkedQuery, batch *linkedBatch, since graphhistory.Instant) ([]rootChange, error) {
	changed := make([]rootChange, len(asked.Roots))
	if len(asked.Roots) == 0 {
		return changed, nil
	}
	if since == "" {
		for i := range changed {
			changed[i] = rootModified
		}
		return changed, nil
	}
	places := make(map[graphhistory.Ref][]int, len(asked.Roots))
	populations := make([]graphhistory.Population, 0, len(asked.Roots))
	for i, root := range asked.Roots {
		places[root] = append(places[root], i)
		population := graphhistory.Population{Environment: root.Environment, Type: root.Type, Scope: root.Scope}
		if !slices.Contains(populations, population) {
			populations = append(populations, population)
		}
	}
	feed, err := c.hub.reader.PopulationChanges(ctx, graphhistory.PopulationChangesQuery{
		Populations: populations, From: since, To: "", Limit: graphhistory.MaxChangeEntries, Cursor: "", Allow: asked.Allow,
	})
	if err != nil {
		return nil, c.words(ctx, err)
	}
	for _, change := range feed.Nodes {
		for _, i := range places[change.Ref] {
			if change.Kind != graphhistory.ChangeModified || staleIncarnation(request.rootAt(batch.positions[i]), change.Incarnation) {
				changed[i] = rootReplaced
			} else {
				changed[i] = max(changed[i], rootModified)
			}
		}
	}
	if feed.Next != "" {
		for i := range changed {
			changed[i] = rootReplaced
		}
	}
	return changed, nil
}

// liveJoin is what a live walk of a linked read found, as the hub joins it: the roots the walk was given, where each is answered, the keys it read of them, the neighbours that it counted and
// did not list, and the types of far ends and the list limit of the request.
type liveJoin struct {
	roots     []resourcev2.ResourceReference
	positions []int
	keys      []LiveKeys
	rest      []LiveRest
	types     []string
	limit     int
}

// read holds what the walk says of its roots to what a walk can say: the keys and the neighbours of each root by its place, once, within the bounds of each.
func (walked *liveJoin) read(listed func(i int) int) (map[int][]graphhistory.Key, map[int][]string, error) {
	keys := make(map[int][]graphhistory.Key, len(walked.keys))
	for _, held := range walked.keys {
		_, twice := keys[held.Node]
		if twice || held.Node < 0 || held.Node >= len(walked.roots) || len(held.Keys) > graphhistory.MaxKeys ||
			slices.ContainsFunc(held.Keys, func(key graphhistory.Key) bool { return key.Validate() != nil }) {
			return nil, nil, brokenLive()
		}
		keys[held.Node] = held.Keys
	}
	rest := make(map[int][]string, len(walked.rest))
	for _, named := range walked.rest {
		_, twice := rest[named.Node]
		if twice || named.Node < 0 || named.Node >= len(walked.roots) || listed(named.Node)+len(named.AddressKeys) > MaxLinkedPerRoot || slices.Contains(named.AddressKeys, "") {
			return nil, nil, brokenLive()
		}
		rest[named.Node] = named.AddressKeys
	}
	return keys, rest, nil
}

// completeLive joins the keys of the roots of a live walk, whose values the walk read, to what the live index and the other connections hold: no history lists any of them, so every pair is
// the hub's to join.
func (c *call) completeLive(ctx context.Context, walked *liveJoin, answer *Linked) error {
	if err := c.reachLinked(ctx); err != nil {
		return err
	}
	keys, rest, err := walked.read(func(i int) int { return len(answer.Roots[walked.positions[i]].Nodes) })
	if err != nil {
		return err
	}
	join := c.linkedJoiner("", false)
	// A type that the walk could not read, or that is pending, may hold what a root is linked to.
	untold := c.namePending(&answer.Coverage, walked.types) || len(answer.Coverage.Unread) > 0
	for i := range walked.roots {
		root := &answer.Roots[walked.positions[i]]
		if !root.Found {
			continue
		}
		key, addressErr := resourcev2.AddressKey(walked.roots[i].Address)
		if addressErr != nil {
			return brokenLive()
		}
		named := Resource{
			PluginID: c.target.PluginID, Subject: resourcev2.Subject{Route: c.target.Route, Reference: &walked.roots[i], Part: nil}, AddressKey: key, Handle: "",
		}
		// The keys that the walk read are the root's, none included.
		found, joinErr := join.endsOf(ctx, named, &linkedRootKeys{walked: true, keys: keys[i], read: nil}, walked.types)
		if joinErr != nil {
			return joinErr
		}
		proof := rootProof{root: &named, types: walked.types, unobserved: nil, found: &found, live: true, unjoined: false, listed: nil}
		found.lower = untold || !join.countIsExact(&proof)
		uncounted := make([]nodeID, len(rest[i]))
		for k, address := range rest[i] {
			uncounted[k] = nodeID{plugin: c.target.PluginID, connection: c.target.Route.Connection, key: address}
		}
		from := len(root.Nodes)
		appendEnds(&answer.Truncation, root, &found, uncounted, walked.limit, false)
		if joinErr = c.showEnds(root, from); joinErr != nil {
			return joinErr
		}
	}
	c.linkCoverage(&answer.Coverage, true, false)
	return ctx.Err()
}

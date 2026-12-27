package resource

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func liveNotFound() error {
	return resourcev2.NewError("NOT_FOUND", "The resource is not listed on this connection.")
}

func (w *liveWalk) present(reference resourcev2.ResourceReference) bool {
	header := w.observed[refOf(reference.Address)]
	return header != nil && header.reference.Address.Provider == reference.Address.Provider && header.reference.Address.Authority == reference.Address.Authority &&
		(reference.Incarnation == nil || sameIncarnation(reference.Incarnation, header.reference.Incarnation))
}

// Project after applying the ingest's size limits to the whole declaration. Selecting just the last
// name must not disclose a value the ingest would have dropped from an overfull object.
func (w *liveWalk) recordedFacts(ref graphhistory.Ref, all *map[string]json.RawMessage) error {
	changing, latest := graphAttributes(w.facts[ref], w.tracked[ref.Type])
	if len(changing)+len(latest) == 0 {
		return nil
	}
	return json.Unmarshal(joinAttributes(changing, string(latest)), all)
}

func (w *liveWalk) projectFacts(ref graphhistory.Ref, names []string) (json.RawMessage, error) {
	if len(names) == 0 {
		return nil, nil
	}
	var all map[string]json.RawMessage
	if err := w.recordedFacts(ref, &all); err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return json.RawMessage("{}"), nil
	}
	maps.DeleteFunc(all, func(name string, _ json.RawMessage) bool { return !slices.Contains(names, name) })
	return json.Marshal(all)
}

// A declared edge can name a resource the walk did not need to list. Read its scope only if a
// projection needs it. A name missing from a complete listing stays unresolved.
func (w *liveWalk) needFacts(ctx context.Context, ref graphhistory.Ref) error {
	if w.observed[ref] != nil || w.whole[ref.Type] {
		return nil
	}
	if node, ok := w.nodeOf(ref); ok {
		for _, target := range w.targets {
			if target.Type == ref.Type && addressWithinScope(node.address, target.Scope) {
				return nil
			}
		}
		return w.addTarget(ctx, ref.Type, node.address.Scope, true)
	}
	return nil
}

func (w *liveWalk) loadFacts(ctx context.Context, root graphhistory.Ref, listed []graphhistory.Ref) error {
	before := len(w.targets)
	if len(w.request.Attributes) > 0 {
		for _, ref := range listed {
			if err := w.needFacts(ctx, ref); err != nil {
				return err
			}
		}
	}
	if w.request.CountBy != "" {
		var work liveCountWork
		_, err := w.eachNeighbour(ctx, root, graphquery.MaxTally, &work, func(step liveStep, _ int) error {
			return w.needFacts(ctx, step.far)
		})
		if err != nil {
			return err
		}
	}
	if before != len(w.targets) {
		return w.load(ctx)
	}
	return nil
}

// A batch can see a resource more than once. Its work bound counts the steps of the batch,
// whereas the live resource bound counts each reached address just once across all the roots.
type liveCountWork struct {
	reached map[graphhistory.Ref]bool
	steps   int
	cut     bool
}

// Charge visible directed steps before testing their relationship, far type or first visit.
// The last step itself is allowed: only more work makes the total a lower bound.
func (work *liveCountWork) scan(ctx context.Context, w *liveWalk, root graphhistory.Ref, sign int, relations []string) []liveStep {
	if work.cut || ctx.Err() != nil {
		return nil
	}
	remaining := graphhistory.MaxCountScan - work.steps
	var steps []liveStep
	w.graph.visitSteps(root, sign, func(step liveStep) bool {
		if ctx.Err() != nil {
			return false
		}
		if w.admittedName(ctx, step.far) {
			if remaining == 0 {
				w.contributes(step.far)
				work.cut = true
				return false
			}
			steps = append(steps, step)
		}
		return true
	})
	if ctx.Err() != nil || len(steps) == 0 {
		return nil
	}
	// The lower bound must be the same prefix of walk order as the recorded arm,
	// independent of the order in which the sources supplied their members.
	orderLiveSteps(steps)
	if len(steps) > remaining {
		w.contributes(steps[remaining].far)
		steps, work.cut = steps[:remaining], true
	}
	work.steps += len(steps)
	for _, step := range steps {
		w.contributes(step.far)
	}
	if len(relations) != 0 {
		steps = slices.DeleteFunc(steps, func(step liveStep) bool { return !slices.Contains(relations, step.edge.relationship) })
	}
	return steps
}

func (work *liveCountWork) reach(ref graphhistory.Ref, count, bound int) bool {
	if count >= bound {
		return false
	}
	if work.reached == nil {
		return true
	}
	if len(work.reached) >= maxGraphResultItems && !work.reached[ref] {
		return false
	}
	work.reached[ref] = true
	return true
}

// Count distinct visible neighbours, in step order, down before up. The list and its fan-out
// limit never decide the total. A bound is hit only on the first additional visible neighbour.
func (w *liveWalk) eachNeighbour(ctx context.Context, root graphhistory.Ref, bound int, work *liveCountWork, take func(liveStep, int) error) (graphquery.Count, error) {
	var count graphquery.Count
	// A found slot after the last available step is unstarted, even if its
	// root would prove isolated. A missing slot still says nothing.
	if work.cut || work.steps == graphhistory.MaxCountScan {
		work.cut, count.AtLeast = true, true
		return count, ctx.Err()
	}
	seen := make(map[graphhistory.Ref]bool)
	for _, sign := range [...]int{1, -1} {
		for _, step := range work.scan(ctx, w, root, sign, w.request.Relationships) {
			if err := ctx.Err(); err != nil {
				return count, err
			}
			if step.far == root || seen[step.far] || !w.farType(step.far.Type) {
				continue
			}
			if !work.reach(step.far, count.N, bound) {
				count.AtLeast = true
				return count, nil
			}
			seen[step.far] = true
			count.N++
			if err := take(step, sign); err != nil {
				return count, err
			}
		}
	}
	count.AtLeast = work.cut || w.cut || len(w.unread) > 0
	return count, ctx.Err()
}

func (w *liveWalk) firstHop(ctx context.Context, root graphhistory.Ref) (*graphquery.Counts, error) {
	var counts graphquery.Counts
	counts.ByRelationship = []graphquery.RelationshipCount{}
	groups := make(map[graphquery.RelationshipCount]int)
	values := make(map[string]int)
	limit := min(graphquery.MaxCount, maxGraphResultItems-1)
	if w.request.CountBy != "" {
		limit = graphquery.MaxTally
	}
	var work liveCountWork
	total, err := w.eachNeighbour(ctx, root, limit, &work, func(step liveStep, sign int) error {
		var key graphquery.RelationshipCount
		key.Relationship, key.Sense, key.Type = step.edge.relationship, senseAnswer(step.edge.sense), step.far.Type
		key.Direction = graphquery.CountDown
		if sign < 0 {
			key.Direction = graphquery.CountUp
		}
		i, ok := groups[key]
		if !ok {
			i = len(counts.ByRelationship)
			groups[key] = i
			counts.ByRelationship = append(counts.ByRelationship, key)
		}
		counts.ByRelationship[i].Count.N++
		if w.request.CountBy == "" {
			return nil
		}
		var all map[string]json.RawMessage
		if err := w.recordedFacts(step.far, &all); err != nil {
			return err
		}
		value := all[w.request.CountBy]
		i, ok = values[string(value)]
		if !ok {
			i = len(counts.ByAttribute)
			values[string(value)] = i
			var group graphquery.AttributeCount
			group.Value = value
			counts.ByAttribute = append(counts.ByAttribute, group)
		}
		counts.ByAttribute[i].Count.N++
		return nil
	})
	if err != nil {
		return nil, err
	}
	counts.Total = &total
	if total.AtLeast {
		for i := range counts.ByRelationship {
			counts.ByRelationship[i].Count.AtLeast = true
		}
		for i := range counts.ByAttribute {
			counts.ByAttribute[i].Count.AtLeast = true
		}
	}
	return &counts, nil
}

// Linked shares demand and the result reservation across the batch. Check the roots first: a stale
// or absent root must not cause a listing of its neighbours or spend their scan allowance.
func (l *GraphLive) Linked(ctx context.Context, request graphquery.LiveRequest, roots []resourcev2.ResourceReference, types []string) (graphquery.LiveLinked, error) {
	var none graphquery.LiveLinked
	w, err := l.newWalk(ctx, request)
	if err != nil {
		return none, err
	}
	defer w.close()
	w.linkedTypes = types
	if err = w.reserveResult(); err != nil {
		return none, err
	}
	for i := range roots {
		a := &roots[i].Address
		if authority, ok := w.authorities[a.Type]; !ok || a.Provider != w.catalog.Provider || authority != a.Authority {
			continue
		}
		if err = w.addTarget(ctx, a.Type, a.Scope, true); err != nil {
			return none, err
		}
	}
	if err = w.load(ctx); err != nil {
		return none, err
	}
	front := make([]liveNode, 0, len(roots))
	for i := range roots {
		if w.present(roots[i]) {
			node, nodeErr := nodeAt(roots[i].Address)
			if nodeErr != nil {
				return none, nodeErr
			}
			front = append(front, node)
<<<<<<< HEAD
			w.expanded[node.key] = true
=======
>>>>>>> origin/main
			if w.keyReaders[node.address.Type] != nil {
				// The hub joins the keys with the types of other connections, whichever types of this one are asked for.
				w.keyed[node.key] = true
			}
		}
	}
	if len(front) > 0 {
		if err = w.expandLevel(ctx, front, true, true); err != nil {
			return none, err
		}
	}
	out, rest, err := w.linkedAnswer(ctx, roots)
	if err != nil {
		return none, err
	}
	return graphquery.LiveLinked{Linked: out, Keys: w.rootKeys(roots), Rest: rest}, nil
}

// rootKeys is what the walk read of the keys of the roots of a linked read, each by its place among them: the hub joins them with what the live index holds. A walk that was not asked for
// keys read none.
func (w *liveWalk) rootKeys(roots []resourcev2.ResourceReference) []graphquery.LiveKeys {
	var keys []graphquery.LiveKeys
	for i := range roots {
		if held := w.keys[refOf(roots[i].Address)]; len(held) > 0 {
			keys = append(keys, graphquery.LiveKeys{Node: i, Keys: slices.Clone(held)})
		}
	}
	return keys
}

func (w *liveWalk) expandLevel(ctx context.Context, front []liveNode, down, up bool) error {
	if down {
		if err := w.expand(ctx, front, 1); err != nil {
			return err
		}
	}
	if up {
		if err := w.expand(ctx, front, -1); err != nil {
			return err
		}
	}
	return w.load(ctx)
}

// linkedAnswer lists and counts the neighbours of the roots. The facts of what it lists can take a further round: when a listing changed by then, it chooses again from what that round read, so
// that an answer never joins a link of one round with a listing of a later one. It ends, since a round follows only a type or a scope that no round has read.
func (w *liveWalk) linkedAnswer(ctx context.Context, roots []resourcev2.ResourceReference) (graphquery.Linked, []graphquery.LiveRest, error) {
	for {
		before := len(w.targets)
		out, rest, listed, err := w.chooseLinked(ctx, roots)
		if err != nil {
			return graphquery.Linked{}, nil, err
		}
		if before != len(w.targets) {
			w.moved = false
			if err = w.load(ctx); err != nil {
				return graphquery.Linked{}, nil, err
			}
			if w.moved {
				continue
			}
		}
		out.Coverage.Unread = w.gaps()
		if err = w.nameLinked(&out, listed); err != nil {
			return graphquery.Linked{}, nil, err
		}
		if err = w.finish(ctx); err != nil {
			return graphquery.Linked{}, nil, err
		}
		return out, rest, nil
	}
}

func (w *liveWalk) chooseLinked(ctx context.Context, roots []resourcev2.ResourceReference) (graphquery.Linked, []graphquery.LiveRest, [][]graphhistory.Ref, error) {
	var out graphquery.Linked
	var rest []graphquery.LiveRest
	out.Roots = make([]graphquery.LinkedRoot, len(roots))
	var cuts liveCauses
	work := liveCountWork{reached: make(map[graphhistory.Ref]bool, len(roots)), steps: 0, cut: false}
	for i := range roots {
		if w.answers(roots[i]) {
			ref := refOf(roots[i].Address)
			work.reached[ref] = true
			w.contributes(ref)
		}
	}
	listed := make([][]graphhistory.Ref, len(roots))
	for i := range roots {
		slot := &out.Roots[i]
		slot.Nodes, slot.Edges = []graphquery.Node{}, []graphquery.Edge{}
		if !w.answers(roots[i]) {
			continue
		}
		slot.Found = true
		root := refOf(roots[i].Address)
		var uncounted []string
		count, err := w.eachNeighbour(ctx, root, graphquery.MaxCount, &work, func(step liveStep, sign int) error {
			if len(slot.Nodes) >= w.request.MaxNodes {
				uncounted = w.nameUncounted(uncounted, len(slot.Nodes), step.far)
				return nil
			}
			var node graphquery.Node
			node.Depth = sign
			slot.Nodes = append(slot.Nodes, node)
			slot.Edges = append(slot.Edges, step.edge.between(root, 0, len(slot.Nodes)))
			listed[i] = append(listed[i], step.far)
			return w.needFacts(ctx, step.far)
		})
		if err != nil {
			return graphquery.Linked{}, nil, nil, err
		}
		if len(uncounted) > 0 {
			rest = append(rest, graphquery.LiveRest{Node: i, AddressKeys: uncounted})
		}
		count.AtLeast = count.AtLeast || w.keyless[root]
		slot.Count = count
		cuts |= listCuts(count, len(slot.Nodes))
	}
	out.Truncation = cuts.truncation()
	return out, rest, listed, nil
}

// answers says whether a root of a linked read is there, and was when the read began: what a root that came later holds was not read, and to answer it would say that nothing is linked to it.
func (w *liveWalk) answers(root resourcev2.ResourceReference) bool {
	if !w.present(root) {
		return false
	}
	observed := w.observed[refOf(root.Address)]
	return observed != nil && w.expanded[observed.key]
}

// listCuts says which bounds cut the list of one root that lists so many of what it counted.
func listCuts(count graphquery.Count, listed int) liveCauses {
	var cuts liveCauses
	if count.AtLeast {
		cuts |= liveCutScan
	}
	if count.N > listed {
		cuts |= liveCutNodes
	}
	return cuts
}

// nameUncounted adds to the neighbours of a root that the walk counted and did not list the address key of one more, as [liveWalk.nodeAnswer] names it, for a hub that joins keys: it tells
// these apart from the far ends that it joins, by their identity and nothing more. One that nothing can name is left out, and the hub then knows the count only as a lower bound.
func (w *liveWalk) nameUncounted(uncounted []string, listed int, ref graphhistory.Ref) []string {
	if !w.request.Keys || listed+len(uncounted) >= graphquery.MaxLinkedPerRoot {
		return uncounted
	}
	if observed := w.observed[ref]; observed != nil {
		return append(uncounted, observed.key)
	}
	if named, found := w.nodeOf(ref); found {
		return append(uncounted, named.key)
	}
	return uncounted
}

// Charge the encoded page and one root at a time. A batch can hold 5,000 projected nodes;
// escaped addresses and incarnation tokens can be much larger than their raw lengths.
func (w *liveWalk) nameLinked(out *graphquery.Linked, listed [][]graphhistory.Ref) error {
	var noRoot liveNode
	return graphquery.CheckLiveLinkedDelivery(out, func(i int, root *graphquery.LinkedRoot) error {
		for j, ref := range listed[i] {
			node, nodeErr := w.nodeAnswer(ref, noRoot, root.Nodes[j].Depth)
			if nodeErr != nil {
				return nodeErr
			}
			root.Nodes[j] = node
		}
		return nil
	})
}

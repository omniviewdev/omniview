package resource

import (
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Path searches a level at a time. An undirected path may change direction at every hop, unlike
// the independent up and down sweeps of a neighbourhood. The first visit fixes the predecessor.
func (l *GraphLive) Path(ctx context.Context, request graphquery.LiveRequest, to resourcev2.ResourceReference) (graphquery.Path, error) {
	w, err := l.newWalk(ctx, request)
	if err != nil {
		return graphquery.Path{}, err
	}
	defer w.close()
	if err = w.reserveResult(); err != nil {
		return graphquery.Path{}, err
	}
	for _, address := range [...]resourcev2.ResourceAddress{w.root.Address, to.Address} {
		if err = w.addTarget(ctx, address.Type, address.Scope, false); err != nil {
			return graphquery.Path{}, err
		}
	}
	root, err := nodeAt(w.root.Address)
	if err != nil {
		return graphquery.Path{}, err
	}
	if err = w.load(ctx); err != nil {
		return graphquery.Path{}, err
	}
	if !w.present(w.root) || !w.present(to) {
		return graphquery.Path{}, liveNotFound()
	}
	destination := refOf(to.Address)
	w.contributes(root.ref)
	w.contributes(destination)
	search := livePathSearch{to: destination, previous: map[graphhistory.Ref]liveStep{root.ref: {far: root.ref, edge: nil}}, cuts: 0}
	if err = search.run(ctx, w, root); err != nil {
		return graphquery.Path{}, err
	}
	return search.answer(ctx, w, root)
}

type livePathSearch struct {
	to       graphhistory.Ref
	previous map[graphhistory.Ref]liveStep
	cuts     liveCauses
}

func (s *livePathSearch) run(ctx context.Context, w *liveWalk, root liveNode) error {
	if root.ref == s.to {
		return nil
	}
	front := []liveNode{root}
	for level := 0; len(front) > 0; level++ {
		if err := w.expandLevel(ctx, front, true, w.request.Up > 0); err != nil {
			return err
		}
		var next []liveNode
		for _, here := range front {
			if s.visit(ctx, w, here.ref, level, &next) {
				return nil
			}
		}
		front = next
	}
	return nil
}

// visit returns true once the destination or a hard search bound ends the walk.
func (s *livePathSearch) visit(ctx context.Context, w *liveWalk, here graphhistory.Ref, level int, next *[]liveNode) bool {
	for _, step := range s.steps(ctx, w, here) {
		if _, seen := s.previous[step.far]; seen {
			continue
		}
		if level == w.request.Down {
			s.cuts |= liveCutDepth
			return true
		}
		if len(s.previous) >= graphhistory.MaxPathNodes {
			s.cuts |= liveCutNodes
			return true
		}
		s.previous[step.far] = liveStep{far: here, edge: step.edge}
		if step.far == s.to {
			return true
		}
		if node, ok := w.nodeOf(step.far); ok {
			*next = append(*next, node)
		}
	}
	return false
}

func (s *livePathSearch) steps(ctx context.Context, w *liveWalk, ref graphhistory.Ref) []liveStep {
	steps := w.graph.steps(ref, 1, w.request.Relationships)
	if w.request.Up > 0 {
		for _, step := range w.graph.steps(ref, -1, w.request.Relationships) {
			if step.edge.sense != graphhistory.SenseSymmetric {
				steps = append(steps, step)
			}
		}
		slices.SortStableFunc(steps, func(a, b liveStep) int { return compareLiveRefs(a.far, b.far) })
	}
	steps = slices.DeleteFunc(steps, func(step liveStep) bool { return !w.visible(ctx, step.far) })
	if len(steps) > graphquery.MaxNeighbourhoodNodes {
		s.cuts |= liveCutFanOut
		steps = steps[:graphquery.MaxNeighbourhoodNodes]
	}
	return steps
}

func (s *livePathSearch) answer(ctx context.Context, w *liveWalk, root liveNode) (graphquery.Path, error) {
	var out graphquery.Path
	out.Nodes, out.Edges = []graphquery.Node{}, []graphquery.Edge{}
	if w.cut {
		s.cuts |= liveCutFanOut
	}
	_, out.Found = s.previous[s.to]
	if !out.Found && len(w.unread) > 0 {
		s.cuts |= liveCutScan
	}
	out.Truncation, out.Coverage.Unread = s.cuts.truncation(), w.gaps()
	if !out.Found {
		return liveDelivery(out, w.finish(ctx))
	}
	var refs []graphhistory.Ref
	for ref := s.to; ref != root.ref; ref = s.previous[ref].far {
		refs = append(refs, ref)
	}
	refs = append(refs, root.ref)
	slices.Reverse(refs)
	// Two declarations can point at the same intermediate address without either listing
	// it. Resolve just the chosen chain, not all candidates seen by the search.
	before := len(w.targets)
	for _, ref := range refs {
		if err := w.needFacts(ctx, ref); err != nil {
			return graphquery.Path{}, err
		}
	}
	if before != len(w.targets) {
		if err := w.load(ctx); err != nil {
			return graphquery.Path{}, err
		}
		out.Coverage.Unread = w.gaps()
	}
	for i, ref := range refs {
		node, err := w.nodeAnswer(ref, root, i)
		if err != nil {
			return graphquery.Path{}, err
		}
		out.Nodes = append(out.Nodes, node)
		if i > 0 {
			out.Edges = append(out.Edges, s.previous[ref].edge.between(refs[i-1], i-1, i))
		}
	}
	return liveDelivery(out, w.finish(ctx))
}

// Dependents receives the split from the hub. A resource reached by both walks counts once in
// each, while cycles, repeated edges and a second route in the same direction add nothing.
func (l *GraphLive) Dependents(ctx context.Context, request graphquery.LiveRequest, up, down []string) (graphquery.Dependents, error) {
	w, err := l.newWalk(ctx, request)
	if err != nil {
		return graphquery.Dependents{}, err
	}
	defer w.close()
	if err = w.reserveResult(); err != nil {
		return graphquery.Dependents{}, err
	}
	root, err := nodeAt(w.root.Address)
	if err != nil {
		return graphquery.Dependents{}, err
	}
	if err = w.addTarget(ctx, root.ref.Type, root.address.Scope, false); err != nil {
		return graphquery.Dependents{}, err
	}
	if err = w.load(ctx); err != nil {
		return graphquery.Dependents{}, err
	}
	if !w.present(w.root) {
		return graphquery.Dependents{}, liveNotFound()
	}
	// Project the first level once, but ask only for holders of the relationships each
	// sweep follows. An unrelated population's refusal cannot turn a total into a bound.
	w.dependUp, w.dependDown = up, down
	w.contributes(root.ref)
	if err = w.expandLevel(ctx, []liveNode{root}, len(down) > 0, len(up) > 0); err != nil {
		return graphquery.Dependents{}, err
	}
	var total graphquery.Count
	counts := make(map[string]int)
	work := liveCountWork{reached: map[graphhistory.Ref]bool{root.ref: true}, steps: 0, cut: false}
	for _, sweep := range []struct {
		sign, depth int
		relations   []string
	}{{-1, request.Up, up}, {1, request.Down, down}} {
		if work.cut {
			break
		}
		if len(sweep.relations) == 0 {
			continue
		}
		bound := graphquery.MaxTally
		if sweep.depth == 1 {
			bound = graphquery.MaxCount
		}
		count, countErr := w.countDependents(ctx, root, sweep.sign, sweep.depth, sweep.relations, bound, counts, &work)
		if countErr != nil {
			return graphquery.Dependents{}, countErr
		}
		total.N += count.N
		total.AtLeast = total.AtLeast || count.AtLeast
	}
	var cuts liveCauses
	if total.AtLeast || work.cut || w.cut || len(w.unread) > 0 {
		total.AtLeast, cuts = true, liveCutScan
	}
	var out graphquery.Dependents
	out.Total, out.Truncation, out.Coverage.Unread = &total, cuts.truncation(), w.gaps()
	out.ByType = make([]graphquery.TypeCount, 0, len(counts))
	for _, typ := range slices.Sorted(maps.Keys(counts)) {
		out.ByType = append(out.ByType, graphquery.TypeCount{Type: typ, Count: graphquery.Count{N: counts[typ], AtLeast: total.AtLeast}})
	}
	return liveDelivery(out, w.finish(ctx))
}

func (w *liveWalk) expandDependents(ctx context.Context, front []liveNode, level, sign int) error {
	// The first projection was shared by both directions.
	if level == 1 {
		return nil
	}
	return w.expandLevel(ctx, front, sign > 0, sign < 0)
}

func (w *liveWalk) countDependents(ctx context.Context, root liveNode, sign, depth int, relations []string, limit int, counts map[string]int, work *liveCountWork) (graphquery.Count, error) {
	var count graphquery.Count
	seen := map[graphhistory.Ref]bool{root.ref: true}
	front := []liveNode{root}
	for level := 1; len(front) > 0; level++ {
		if err := w.expandDependents(ctx, front, level, sign); err != nil {
			return count, err
		}
		var next []liveNode
		for _, node := range front {
			for _, step := range work.scan(ctx, w, node.ref, sign, relations) {
				if seen[step.far] {
					continue
				}
				if !work.reach(step.far, count.N, limit) {
					count.AtLeast = true
					return count, nil
				}
				seen[step.far] = true
				count.N++
				counts[step.far.Type]++
				next = w.extend(next, step.far, level < depth)
			}
			if work.cut || ctx.Err() != nil {
				count.AtLeast = work.cut
				return count, ctx.Err()
			}
		}
		front = next
	}
	return count, ctx.Err()
}

func (w *liveWalk) extend(front []liveNode, ref graphhistory.Ref, more bool) []liveNode {
	if more {
		if node, ok := w.nodeOf(ref); ok {
			return append(front, node)
		}
	}
	return front
}

package resource

import (
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// follow takes the edges that a sweep crosses from the nodes of its level to the nodes of the next. A resource a sweep has reached is not followed from again, and at most
// [maxGraphResultItems] resources are reached: a walk that would reach more is over a limit of the live graph.
func (w *liveWalk) follow(ctx context.Context, front []liveNode, sign int, seen map[graphhistory.Ref]bool) ([]liveNode, error) {
	var next []liveNode
	for _, node := range front {
		for _, step := range w.graph.steps(node.ref, sign, w.request.Relationships) {
			if seen[step.far] || !w.visible(ctx, step.far) {
				continue
			}
			if len(seen) >= maxGraphResultItems {
				return nil, resourcev2.NewError("RESOURCE_LIMIT", "Graph traversal frontier limit reached.")
			}
			seen[step.far] = true
			if far, named := w.nodeOf(step.far); named {
				next = append(next, far)
			}
		}
	}
	return next, nil
}

// traverse checks the root against the listing before following its edges. A deletion reviews several roots against one projection, one at a time.
func (w *liveWalk) traverse(ctx context.Context, root liveNode, incarnation *string) (liveWalked, error) {
	if observed := w.observed[root.ref]; observed != nil {
		if incarnation != nil && !sameIncarnation(incarnation, observed.reference.Incarnation) {
			return liveWalked{}, resourcev2.NewError("RESET_REQUIRED", "Graph root incarnation retired.")
		}
	} else if w.own[root.key] != 0 {
		return liveWalked{}, resourcev2.NewError("NOT_FOUND", "Graph declaring root is not observed in the complete population.")
	}
	if err := w.reserveResult(); err != nil {
		return liveWalked{}, err
	}
	capNodes := w.request.MaxNodes
	if capNodes <= 0 || capNodes > graphquery.MaxNeighbourhoodNodes {
		capNodes = graphquery.MaxNeighbourhoodNodes
	}
	return w.graph.walk(root.ref, w.request.Up, w.request.Down, w.request.Relationships, capNodes, func(ref graphhistory.Ref) bool { return w.visible(ctx, ref) }), nil
}

// answer ends the walk: the sweeps over the edges that were read give the nodes and the edges of the answer.
func (w *liveWalk) answer(ctx context.Context, root liveNode) (graphquery.LiveNeighbourhood, error) {
	var walked liveWalked
	var err error
	for {
		// The facts of what it found can take a further round. When a listing changed by then, it chooses again from what that round read, as a linked read does. It ends: a round follows only a list
		// that no round has read.
		before := len(w.targets)
		w.moved = false
		if walked, err = w.traverse(ctx, root, w.root.Incarnation); err != nil {
			return graphquery.LiveNeighbourhood{}, err
		}
		if w.request.Counts || len(w.request.Attributes) > 0 {
			// The root was listed first, and can be gone by a later round.
			if w.observed[root.ref] == nil {
				return graphquery.LiveNeighbourhood{}, liveNotFound()
			}
			if err = w.loadFacts(ctx, root.ref, walked.refs); err != nil {
				return graphquery.LiveNeighbourhood{}, err
			}
		}
		if !w.moved || before == len(w.targets) {
			break
		}
	}
	index := make(map[graphhistory.Ref]int, len(walked.refs))
	nodes := make([]graphquery.Node, 0, len(walked.refs))
	for _, ref := range walked.refs {
		node, err := w.nodeAnswer(ref, root, walked.depths[ref])
		if err != nil {
			return graphquery.LiveNeighbourhood{}, err
		}
		index[ref] = len(nodes)
		nodes = append(nodes, node)
	}
	edges := make([]graphquery.Edge, 0, len(walked.edges))
	for _, held := range walked.edges {
		edges = append(edges, held.answer(index[held.holder], index[held.target]))
	}
	causes := walked.causes
	if w.cut {
		causes |= liveCutFanOut
	}
	var counts *graphquery.Counts
	if w.request.Counts {
		counts, err = w.firstHop(ctx, root.ref)
		if err != nil {
			return graphquery.LiveNeighbourhood{}, err
		}
		if counts.Total.AtLeast {
			causes |= liveCutScan
		}
	}
	// The hub admits the named root itself. A projected walk also relies on
	// that member's current listing rather than just the caller's reference.
	if w.request.Counts || len(w.request.Attributes) > 0 {
		w.contributes(root.ref)
	}
	if err = w.finish(ctx); err != nil {
		return graphquery.LiveNeighbourhood{}, err
	}
	// The walk read the keys of the resources it read the edges of: the hub joins what it found with what the live index holds, and says the value of a key from them.
	var keys []graphquery.LiveKeys
	for position, ref := range walked.refs {
		if held := w.keys[ref]; len(held) > 0 {
			keys = append(keys, graphquery.LiveKeys{Node: position, Keys: slices.Clone(held)})
		}
	}
	return liveDelivery(graphquery.LiveNeighbourhood{Nodes: nodes, Edges: edges, Truncation: causes.truncation(), Unread: w.gaps(), Keys: keys, Counts: counts, ProviderOnly: w.providerOnly, Computed: w.computed}, nil)
}

func (w *liveWalk) gaps() []graphquery.Unread {
	unread := make([]graphquery.Unread, 0, len(w.unread))
	for _, typ := range slices.Sorted(maps.Keys(w.unread)) {
		unread = append(unread, graphquery.Unread{Connection: w.route.Connection, Type: typ, Reason: w.unread[typ]})
	}
	return unread
}

func (w *liveWalk) reserveResult() error {
	if !w.resultHeld && !w.live.ctrl.graphResults.reserveLimit(maxGraphResultBytes, maxGraphAggregateResultBytes) {
		return apperror.Busy(resourcev2.NewError("RESOURCE_LIMIT", "Aggregate graph result delivery is saturated."))
	}
	w.resultHeld = true
	return nil
}

func (e *liveEdge) answer(holder, target int) graphquery.Edge {
	sense := senseAnswer(e.sense)
	if sense == graphquery.SenseInverse {
		holder, target = target, holder
	}
	return graphquery.Edge{Source: holder, Target: target, Type: e.relationship, Label: e.label, Sense: sense, Origin: graphquery.OriginLive, Via: nil, Conflict: false, Attributes: e.attributes, From: "", To: ""}
}

// between names a step in reading order, whether the walk crossed it forward or back.
func (e *liveEdge) between(from graphhistory.Ref, i, j int) graphquery.Edge {
	if e.holder != from {
		i, j = j, i
	}
	return e.answer(i, j)
}

func liveGrantChanged() error {
	return resourcev2.NewError("FORBIDDEN", "Access to a resource in the graph changed.")
}

// A result can depend on a name the page does not show: a neighbour beyond its list
// limit, the proof of a cut, an intermediate step or a counted resource. Charge the
// distinct names to the walk's existing metadata ledger before keeping them.
func (w *liveWalk) contributes(ref graphhistory.Ref) {
	if w.request.Admit == nil || w.contributors[ref] || w.contributionErr != nil {
		return
	}
	const entryBytes = 128
	const tooLarge = "Graph admission limit reached."
	if len(w.contributors) >= graphhistory.MaxCountScan+maxGraphResultItems {
		w.contributionErr = resourcev2.NewError("RESOURCE_LIMIT", tooLarge)
		return
	}
	if w.contributionErr = w.reserveMetadata(entryBytes+len(ref.Type)+len(ref.Scope)+len(ref.Name), tooLarge); w.contributionErr != nil {
		return
	}
	if w.contributors == nil {
		w.contributors = make(map[graphhistory.Ref]bool)
	}
	w.contributors[ref] = true
}

// Admission of the populations alone cannot authorize an aggregate. Ask again
// after loading facts and checking all source watermarks, including for names
// known only by reference. Discard the whole page if any grant has narrowed.
func (w *liveWalk) finish(ctx context.Context) error {
	if err := w.current(ctx); err != nil {
		return err
	}
	for ref := range w.contributors {
		if err := ctx.Err(); err != nil {
			return err
		}
		if member := w.observed[ref]; member != nil {
			if w.request.Admit(ctx, member.reference) != nil {
				return liveGrantChanged()
			}
		} else {
			node, named := w.nodeOf(ref)
			if !named || w.request.Admit(ctx, resourcev2.ResourceReference{Address: node.address, Incarnation: nil}) != nil {
				return liveGrantChanged()
			}
		}
	}
	return ctx.Err()
}

func (w *liveWalk) visible(ctx context.Context, ref graphhistory.Ref) bool {
	if !w.admittedName(ctx, ref) {
		return false
	}
	w.contributes(ref)
	return true
}

// Test a name before charging a graph limit. Never retain unlisted names from a member's
// document here: a field can mention arbitrarily many names before the first admitted edge.
func (w *liveWalk) admittedName(ctx context.Context, ref graphhistory.Ref) bool {
	if ctx.Err() != nil {
		return false
	}
	if w.request.Admit == nil {
		return true
	}
	// A listed member passed admitHeader before it entered the projection.
	if w.observed[ref] != nil || w.operation != graphquery.OperationLinked && ref == refOf(w.root.Address) {
		return true
	}
	node, named := w.nodeOf(ref)
	return named && w.request.Admit(ctx, resourcev2.ResourceReference{Address: node.address, Incarnation: nil}) == nil
}

// nodeAnswer names a resource of the answer. A resource that a source listed stands live, as the member it listed. The root is the resource the call named, as it was listed when
// it was, and stands live: the call was admitted for it. A resource that only a relationship names is unresolved and stands removed: nothing of its name was listed now,
// which is all the walk can say of it, and it has no incarnation.
func (w *liveWalk) nodeAnswer(ref graphhistory.Ref, root liveNode, depth int) (graphquery.Node, error) {
	reference, key, unresolved := w.root, root.key, false
	switch observed := w.observed[ref]; {
	case observed != nil:
		reference, key = observed.reference, observed.key
	case ref == root.ref:
	default:
		named, found := w.nodeOf(ref)
		if !found {
			return graphquery.Node{}, resourcev2.NewError("INTERNAL", "Graph relationship names a resource that nothing can name.")
		}
		reference, key, unresolved = resourcev2.ResourceReference{Address: named.address, Incarnation: nil}, named.key, true
	}
	state := graphquery.NodeLive
	if unresolved {
		state = graphquery.NodeRemoved
	}
	// As in the ingest, an opaque source token that cannot be recorded is not a graph
	// incarnation. In particular a single native token may exceed the graph's result limit.
	if reference.Incarnation != nil && !graphhistory.ValidText(*reference.Incarnation) {
		reference.Incarnation = nil
	}
	resource := graphquery.Resource{PluginID: w.pluginID, Subject: resourcev2.Subject{Route: w.route, Reference: &reference, Part: nil}, AddressKey: key}
	attributes, err := w.projectFacts(ref, w.request.Attributes)
	if err != nil {
		return graphquery.Node{}, err
	}
	return graphquery.Node{Resource: resource, Depth: depth, State: state, Unresolved: unresolved, Stub: nil, Attributes: attributes}, nil
}

func senseAnswer(sense graphhistory.Sense) graphquery.Sense {
	switch sense {
	case graphhistory.SenseInverse:
		return graphquery.SenseInverse
	case graphhistory.SenseSymmetric:
		return graphquery.SenseSymmetric
	case graphhistory.SenseForward:
		return graphquery.SenseForward
	}
	return graphquery.SenseForward
}

// A deletion must account even for types outside the recorded graph. Read a bounded number of their snapshots at once so the review does not hold the connection's
// session allowance, or leave a watch open for each type. The review has one deadline, not a fresh one for each batch.
const (
	maxDeletePopulations = 256
	deleteSnapshotBatch  = 8
)

// cutAt marks a gap shared by every root of the projection. A review logs the kind once where its read failed, not once per selected object.
func (w *liveWalk) cutAt(typ, reason string, err error) {
	w.cut = true
	if w.review {
		w.live.ctrl.logDeleteGap(typ, reason, err)
	}
}

// ownership builds one projection per scope. Stop waiting for sources at the read deadline; use the remaining review budget to verify what arrived.
func (l *GraphLive) ownership(proof, read context.Context, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference, limit int) (*liveWalk, error) {
	walk, err := l.prepareWalk(read, graphquery.LiveRequest{
		Operation: "resource.Get", Target: graphquery.Target{PluginID: pluginID, Route: route, Reference: &reference}, Up: 0, Down: graphquery.MaxNeighbourhoodDepth,
		Relationships: []string{string(resourcev2.RelOwns)}, MaxNodes: limit + 1, Admit: nil, Attributes: nil, Counts: false, CountBy: "",
	}, true)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]sourceMember)
	metadataBytes := 0
	read = context.WithValue(WithObservation(read, walk.observation), skipVisualDemandKey{}, true)
	proof = WithObservation(proof, walk.observation)
	for batch := range slices.Chunk(walk.ownershipTargets(), deleteSnapshotBatch) {
		walk.ownershipBatch(proof, read, batch, seen, &metadataBytes)
	}
	if err = walk.projectMembers(proof, seen, metadataBytes); err != nil {
		walk.close()
		return nil, err
	}
	return walk, nil
}

// owned lists verified descendants nearest first. An unresolved endpoint has no incarnation that a deletion could cite.
func (w *liveWalk) owned(ctx context.Context, reference resourcev2.ResourceReference) ([]resourcev2.ResourceReference, bool) {
	root, err := nodeAt(reference.Address)
	if err != nil {
		w.live.ctrl.logDeleteGap(reference.Address.Type, "root address", err)
		return nil, false
	}
	walked, err := w.traverse(ctx, root, reference.Incarnation)
	if err != nil {
		w.live.ctrl.logDeleteGap(reference.Address.Type, "ownership traversal", err)
		return nil, false
	}
	if walked.causes != 0 {
		w.live.ctrl.logDeleteGap(reference.Address.Type, "traversal limit", nil)
	}
	complete := !w.cut && walked.causes == 0
	owned := make([]resourcev2.ResourceReference, 0, len(walked.refs)-1)
	for _, ref := range walked.refs[1:] {
		if observed := w.observed[ref]; observed != nil {
			owned = append(owned, observed.reference)
		} else {
			w.live.ctrl.logDeleteGap(ref.Type, "unresolved dependent", nil)
			complete = false
		}
	}
	return owned, complete
}

// ownershipTargets includes every stored type that can name an owner in the root's scope, whether by a declaration or a link. Ownership is held on the child, so one
// listing of each such type suffices for all levels. A create-only request type has no stored members; a readable type without listing support is incomplete evidence.
func (w *liveWalk) ownershipTargets() []resourcev2.ReadTarget {
	root := w.root.Address
	byType := make(map[string]resourcev2.ResourceType, len(w.catalog.Types))
	for _, d := range w.catalog.Types {
		byType[d.Type] = d
	}
	kept := map[string]bool{root.Type: true}
	declared := make(map[string][]resourcev2.RelationshipDescriptor)
	var targets []resourcev2.ReadTarget
	for _, d := range w.catalog.Types {
		edges, admitted := w.declarations[d.Type]
		if !admitted || !ingestSameEnvironment(d, byType[root.Type]) {
			continue
		}
		for _, edge := range edges {
			if edge.Type == resourcev2.RelOwns && ingestRecordable(d, edge, byType) {
				declared[d.Type] = append(declared[d.Type], edge)
			}
		}
		if len(declared[d.Type]) == 0 && !slices.Contains(d.Links, resourcev2.LinkRelationOwns) {
			continue
		}
		if len(targets) == maxDeletePopulations {
			w.cutAt(d.Type, "population limit", nil)
			break
		}
		target, err := w.typeTarget(d.Type, root.Scope)
		if err != nil {
			w.cutAt(d.Type, "population target", err)
			continue
		}
		kept[d.Type], w.whole[d.Type] = true, true
		targets = append(targets, target)
	}
	w.readers, w.candidates = readersOf(kept, byType, declared)
	return targets
}

func ownershipPopulation(d resourcev2.ResourceType, scope []resourcev2.ScopeEntry) bool {
	for _, entry := range scope {
		if !slices.ContainsFunc(d.IdentityDimensions, func(dim resourcev2.Dimension) bool { return dim.Name == entry.Dimension }) {
			return false
		}
	}
	return slices.ContainsFunc(d.Capabilities, func(c resourcev2.Capability) bool {
		return c.Operation != resourcev2.OperationCreate && c.Operation != resourcev2.OperationAction
	})
}

// ownershipBatch starts only the sources of this batch. A failed population makes the evidence incomplete but does not erase a sibling or a nearer dependent.
func (w *liveWalk) ownershipBatch(proof, read context.Context, batch []resourcev2.ReadTarget, seen map[string]sourceMember, metadataBytes *int) {
	interests := make([]*sourceInterest, 0, len(batch))
	for _, target := range batch {
		if err := read.Err(); err != nil {
			w.cutAt(target.Type, "read deadline", err)
			continue
		}
		interest, err := w.openPopulation(read, target, "none")
		if err != nil {
			w.cutAt(target.Type, "open snapshot", err)
			if interest != nil {
				w.live.ctrl.sources.releaseInterest(interest)
			}
			continue
		}
		interests = append(interests, interest)
	}
	defer w.live.ctrl.sources.releaseInterests(interests)
	for _, interest := range interests {
		retained, before := 0, *metadataBytes
		p, err := graphPopulationUntil(proof, read, interest, func(member sourceMember) error {
			return w.take(seen, member, &retained, metadataBytes)
		})
		p.retained, p.ledger, p.aggregate = retained, &w.retained, &w.live.ctrl.graphRetained
		if err == nil {
			err = w.live.ctrl.sources.graphPopulationCurrent(p)
		}
		if err != nil {
			reason := "read snapshot"
			if p.enumeration == readCoveragePartial || p.enumeration == resourcev2.EnumerationUnknown {
				reason = p.enumeration + " enumeration"
			}
			w.cutAt(interest.target.Type, reason, err)
			p.release()
			// A failed snapshot may have delivered rows before it failed. Each type is listed exactly once.
			if *metadataBytes != before {
				maps.DeleteFunc(seen, func(_ string, m sourceMember) bool { return m.header.reference.Address.Type == interest.target.Type })
				*metadataBytes = before
			}
			continue
		}
		p.interest, p.changed = nil, nil
		w.populations = append(w.populations, p)
		if w.candidates[p.target.Type] {
			w.index.Cover(p.target.Type, graphextract.Coverage{All: len(w.root.Address.Scope) == 0, Scopes: []string{refOf(w.root.Address).Scope}})
		}
	}
}

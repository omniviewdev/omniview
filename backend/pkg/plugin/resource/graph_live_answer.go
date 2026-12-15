package resource

import (
	"context"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// follow takes the edges that a sweep crosses from the nodes of its level to the nodes of the next. A resource a sweep has reached is not followed from again, and at most
// [maxGraphResultItems] resources are reached: a walk that would reach more is over a limit of the live graph.
func (w *liveWalk) follow(front []liveNode, sign int, seen map[graphhistory.Ref]bool) ([]liveNode, error) {
	var next []liveNode
	for _, node := range front {
		for _, step := range w.graph.steps(node.ref, sign, w.request.Relationships) {
			if seen[step.far] {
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

// answer ends the walk: the root must be what the sources say it is, and the sweeps over the edges that were read give the nodes and the edges of the answer.
func (w *liveWalk) answer(ctx context.Context, root liveNode) (graphquery.LiveNeighbourhood, error) {
	if observed := w.observed[root.ref]; observed != nil {
		if w.root.Incarnation != nil && !sameIncarnation(w.root.Incarnation, observed.reference.Incarnation) {
			return graphquery.LiveNeighbourhood{}, resourcev2.NewError("RESET_REQUIRED", "Graph root incarnation retired.")
		}
	} else if w.own[root.key] != 0 {
		return graphquery.LiveNeighbourhood{}, resourcev2.NewError("NOT_FOUND", "Graph declaring root is not observed in the complete population.")
	}
	if !w.live.ctrl.graphResults.reserveLimit(maxGraphResultBytes, maxGraphAggregateResultBytes) {
		return graphquery.LiveNeighbourhood{}, resourcev2.NewError("RESOURCE_LIMIT", "Aggregate graph result delivery is saturated.")
	}
	w.resultHeld = true
	capNodes := w.request.MaxNodes
	if capNodes <= 0 || capNodes > graphquery.MaxNeighbourhoodNodes {
		capNodes = graphquery.MaxNeighbourhoodNodes
	}
	walked := w.graph.walk(root.ref, w.request.Up, w.request.Down, w.request.Relationships, capNodes)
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
		sense := senseAnswer(held.sense)
		source, target := index[held.holder], index[held.target]
		if sense == graphquery.SenseInverse {
			source, target = target, source
		}
		edges = append(edges, graphquery.Edge{Source: source, Target: target, Type: held.relationship, Label: held.label, Sense: sense, Origin: "", Via: nil, From: "", To: ""})
	}
	causes := walked.causes
	if w.cut {
		causes |= liveCutFanOut
	}
	unread := make([]graphquery.Unread, 0, len(w.unread))
	for _, typ := range slices.Sorted(maps.Keys(w.unread)) {
		unread = append(unread, graphquery.Unread{Connection: w.route.Connection, Type: typ, Reason: w.unread[typ]})
	}
	if err := w.current(ctx); err != nil {
		return graphquery.LiveNeighbourhood{}, err
	}
	return graphquery.LiveNeighbourhood{Nodes: nodes, Edges: edges, Truncation: causes.truncation(), Unread: unread}, nil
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
	resource := graphquery.Resource{PluginID: w.pluginID, Subject: resourcev2.Subject{Route: w.route, Reference: &reference, Part: nil}, AddressKey: key}
	return graphquery.Node{Resource: resource, Depth: depth, State: state, Unresolved: unresolved}, nil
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

// liveOwnedBeyond is the nodes a walk for what a resource owns holds beyond the ones it lists: the resource, and one more owned, which says that there are more.
const liveOwnedBeyond = 2

// Owned lists the resources the host's graph says a resource owns: the ones that hold an owner edge that reads from it, which is what a deletion of it takes with it by
// ownership. A resource that the walk could only name, and not read, is listed without an incarnation. The answer is not complete when a type that can hold such an edge was
// refused or the walk was cut by a bound: a list that says nothing of what it could not read is a wrong one. At most limit are listed, and one more says that there are more.
func (l *GraphLive) Owned(ctx context.Context, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference, limit int) ([]resourcev2.ResourceReference, bool, error) {
	answer, err := l.Neighbourhood(ctx, graphquery.LiveRequest{
		Operation: "resource.Get", Target: graphquery.Target{PluginID: pluginID, Route: route, Reference: &reference}, Up: 0, Down: 1,
		Relationships: []string{string(resourcev2.RelOwns)}, MaxNodes: limit + liveOwnedBeyond,
	})
	if err != nil {
		return nil, false, err
	}
	var owned []resourcev2.ResourceReference
	for _, edge := range answer.Edges {
		if edge.Source == 0 && edge.Target > 0 && answer.Nodes[edge.Target].Resource.Reference != nil {
			owned = append(owned, *answer.Nodes[edge.Target].Resource.Reference)
		}
	}
	return owned, len(answer.Unread) == 0 && !answer.Truncation.Truncated, nil
}

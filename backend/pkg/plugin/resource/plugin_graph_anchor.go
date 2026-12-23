package resource

import (
	"context"
	"reflect"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A view of a contributor reads the graph around the subject of its page, the one resource of another plugin that it may name, as the root of a neighbourhood, a linked read and an explanation.
// The read is the person's window's own, and the host narrows its answer to the subject and the contributor's own resources before the plugin is told anything: a resource of any other is in
// no answer, neither as a node, nor as a step of a chain, nor in a count or in what was not read. The subject is named to the plugin by its plugin alone.

// anchored says whether a read is rooted at the subject of the page, which is another plugin's.
func anchored(caller PluginGraphCaller, target graphquery.Target) bool {
	subject := caller.Subject
	return subject != nil && subject.Reference != nil && subject.PluginID != caller.Plugin &&
		target.PluginID == subject.PluginID && target.Route == subject.Route && reflect.DeepEqual(target.Reference, subject.Reference)
}

// admitAnchored refuses, before anything is admitted, a read from a subject that the person's own window does not make for a plugin that shows a page: the read follows links.
func (s *PluginGraphService) admitAnchored(ctx context.Context, caller PluginGraphCaller) error {
	if err := s.admitPage(ctx, caller); err != nil {
		return err
	}
	if window, _ := s.queries.policy.AuthenticatedWindow(ctx); !s.queries.ownsWindow(ctx, window) {
		return resourcev2.NewError("FORBIDDEN", "Links are read by the person's own window.")
	}
	return nil
}

func (s *PluginGraphService) anchoredNeighbourhood(ctx context.Context, caller PluginGraphCaller, request graphquery.NeighbourhoodRequest) (graphquery.Neighbourhood, error) {
	var none graphquery.Neighbourhood
	if err := s.admitAnchored(ctx, caller); err != nil {
		return none, err
	}
	if request.Counts {
		return none, graphquery.Invalid("A neighbourhood that the page of a plugin reads holds no counts.")
	}
	// The caller's budget counts what it is told, so it is applied after the answer is narrowed.
	budget := request.MaxNodes
	request.MaxNodes = 0
	answer, err := s.queries.Neighbourhood(ctx, request)
	if err != nil {
		return none, err
	}
	return narrowedHood(answer, caller.Plugin, budget), nil
}

func (s *PluginGraphService) anchoredLinked(ctx context.Context, caller PluginGraphCaller, request graphquery.LinkedRequest) (graphquery.Linked, error) {
	var none graphquery.Linked
	if err := s.admitAnchored(ctx, caller); err != nil {
		return none, err
	}
	if len(request.Roots) > 0 {
		return none, pageRefusal()
	}
	// The list of one plugin is cut after the other plugins' are taken out of it.
	perRoot := request.PerRoot
	if perRoot == 0 {
		perRoot = graphquery.DefaultLinkedPerRoot
	}
	request.PerRoot = graphquery.MaxLinkedPerRoot
	answer, err := s.queries.Linked(ctx, request)
	if err != nil {
		return none, err
	}
	return narrowedLinked(answer, caller.Plugin, perRoot), nil
}

func (s *PluginGraphService) anchoredExplanation(ctx context.Context, caller PluginGraphCaller, request graphquery.ExplainRequest) (graphquery.Explanation, error) {
	var none graphquery.Explanation
	if err := s.admitAnchored(ctx, caller); err != nil {
		return none, err
	}
	if to := request.To; to.Reference == nil || !graphquery.ContributorMayRead(caller.Plugin, to.PluginID, to.Reference.Address.Type) {
		return none, pageRefusal()
	}
	answer, err := s.queries.Explain(ctx, request)
	if err != nil {
		return none, err
	}
	return narrowedExplanation(answer, caller.Plugin), nil
}

// toldRoot is the subject as a contributor is told it: its plugin, and nothing that names it.
func toldRoot(node graphquery.Node) graphquery.Node {
	var root graphquery.Node
	root.Resource.PluginID, root.Depth, root.State, root.Unresolved = node.Resource.PluginID, node.Depth, node.State, node.Unresolved
	return root
}

// toldEdge is a link as a contributor is told it: no value of a key, no fact and no label that a resource declared.
func toldEdge(edge graphquery.Edge, source, target int) graphquery.Edge {
	edge.Source, edge.Target, edge.Label, edge.Attributes = source, target, "", nil
	if edge.Via != nil {
		via := *edge.Via
		via.Value, via.With = "", nil
		edge.Via = &via
	}
	return edge
}

// contributorTold says whether a node of a window's answer may be told to a contributor. A stub is of a resource that even the window may not read, and a node with no reference names no type to ask of.
func contributorTold(plugin string, node *graphquery.Node) bool {
	reference := node.Resource.Reference
	return node.Stub == nil && reference != nil && graphquery.ContributorMayRead(plugin, node.Resource.PluginID, reference.Address.Type)
}

// anchorPage keeps of what an answer says of how far to trust it what is the contributor's own to know: what was skipped and is not indexed of its own connections. Populations of a connection name
// no plugin, so none is told; that the answer is partial stays.
func anchorPage(page graphquery.Page, plugin string) graphquery.Page {
	page.Next = ""
	coverage := &page.Coverage
	coverage.Unobserved, coverage.UnobservedTotal, coverage.Unread = []graphquery.Population{}, 0, nil
	coverage.Skipped = slices.DeleteFunc(append([]graphquery.Skipped{}, coverage.Skipped...), func(one graphquery.Skipped) bool { return !graphquery.ContributorMayRead(plugin, one.Plugin, "") })
	coverage.Indexing = slices.DeleteFunc(slices.Clone(coverage.Indexing), func(one graphquery.Indexing) bool {
		return !graphquery.ContributorMayRead(plugin, one.Plugin, one.Type)
	})
	if len(coverage.Indexing) == 0 {
		coverage.Indexing = nil
	}
	return page
}

// joinedToSubject says which nodes of a neighbourhood are the subject, its first, or the contributor's own and joined to it by a chain of its own.
func joinedToSubject(answer graphquery.Neighbourhood, plugin string) []bool {
	reached := make([]bool, len(answer.Nodes))
	reached[0] = true
	mine := func(i int) bool {
		return i == 0 || contributorTold(plugin, &answer.Nodes[i])
	}
	for grew := true; grew; {
		grew = false
		for _, edge := range answer.Edges {
			for _, step := range [...][2]int{{edge.Source, edge.Target}, {edge.Target, edge.Source}} {
				if reached[step[0]] && !reached[step[1]] && mine(step[1]) {
					reached[step[1]], grew = true, true
				}
			}
		}
	}
	return reached
}

// narrowedHood keeps the subject, the first node, and the contributor's own nodes that a chain of its own nodes joins to it, at most budget of them in all when a budget is given.
func narrowedHood(answer graphquery.Neighbourhood, plugin string, budget int) graphquery.Neighbourhood {
	out := graphquery.Neighbourhood{Page: anchorPage(answer.Page, plugin), Nodes: []graphquery.Node{}, Edges: []graphquery.Edge{}, LinkCuts: nil, Counts: nil}
	if len(answer.Nodes) == 0 {
		return out
	}
	reached := joinedToSubject(answer, plugin)
	// Where each node of the window's answer is in the plugin's: 0 is one it is not told, and a node's position is its number less one.
	at := make([]int, len(answer.Nodes))
	for i := range answer.Nodes {
		if !reached[i] {
			continue
		}
		if budget > 0 && len(out.Nodes) == budget {
			out.Truncation.Truncated = true
			break
		}
		node := answer.Nodes[i]
		node.Findings = nil
		if i == 0 {
			node = toldRoot(node)
		}
		out.Nodes = append(out.Nodes, node)
		at[i] = len(out.Nodes)
	}
	for _, edge := range answer.Edges {
		if source, target := at[edge.Source], at[edge.Target]; source > 0 && target > 0 {
			out.Edges = append(out.Edges, toldEdge(edge, source-1, target-1))
		}
	}
	return out
}

// narrowedLinked keeps of each root the rows of the contributor's own resources, the first perRoot of them, and counts those alone.
func narrowedLinked(answer graphquery.Linked, plugin string, perRoot int) graphquery.Linked {
	out := graphquery.Linked{Page: anchorPage(answer.Page, plugin), Roots: make([]graphquery.LinkedRoot, len(answer.Roots))}
	for r := range answer.Roots {
		root := &answer.Roots[r]
		kept := graphquery.LinkedRoot{Found: root.Found, Nodes: []graphquery.Node{}, Edges: []graphquery.Edge{}, Count: graphquery.Count{N: 0, AtLeast: root.Count.AtLeast}}
		for i := range root.Nodes {
			if !contributorTold(plugin, &root.Nodes[i]) {
				continue
			}
			kept.Count.N++
			if len(kept.Nodes) == perRoot {
				continue
			}
			node := root.Nodes[i]
			node.Findings = nil
			kept.Nodes = append(kept.Nodes, node)
			edge := root.Edges[i]
			// The ends of an edge are positions: 0 is the root, and the other is the node's.
			source, target := 0, len(kept.Nodes)
			if edge.Source != 0 {
				source, target = len(kept.Nodes), 0
			}
			kept.Edges = append(kept.Edges, toldEdge(edge, source, target))
		}
		out.Roots[r] = kept
	}
	return out
}

// narrowedExplanation keeps a chain that crosses no resource of another plugin between its ends; another chain is told as no relation.
func narrowedExplanation(answer graphquery.Explanation, plugin string) graphquery.Explanation {
	out := graphquery.Explanation{Page: anchorPage(answer.Page, plugin), Related: answer.Related, Reason: answer.Reason, Nodes: []graphquery.Node{}, Edges: []graphquery.Edge{}, Keys: nil}
	if !answer.Related || len(answer.Nodes) == 0 {
		return out
	}
	for i := 1; i < len(answer.Nodes); i++ {
		if !contributorTold(plugin, &answer.Nodes[i]) {
			out.Related, out.Reason = false, graphquery.ExplainUnrelated
			return out
		}
	}
	out.Nodes = slices.Clone(answer.Nodes)
	out.Nodes[0] = toldRoot(out.Nodes[0])
	for i := range out.Nodes {
		out.Nodes[i].Findings = nil
	}
	for _, edge := range answer.Edges {
		out.Edges = append(out.Edges, toldEdge(edge, edge.Source, edge.Target))
	}
	return out
}

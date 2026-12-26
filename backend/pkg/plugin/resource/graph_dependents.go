package resource

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// GraphDependents counts what depends on one resource for the confirmation of a destructive action, by the hub's [graphquery.Hub.Dependents] read. It reads as the caller of the context it is
// given, which is the window of the person who is asked: the boundary admits the read for that window and the hub computes the reach of that window's principal, so what the person may not read
// is not counted, and no read is wider than the person's own.
type GraphDependents struct {
	boundary *invocation.Boundary
	hub      *graphquery.Hub
	reads    *GraphReadPool
}

var _ actions.DependentCounter = (*GraphDependents)(nil)

// NewGraphDependents returns the counter over the host's boundary, the hub and the pool that the reads of the graph share, so that a count takes a place of the pool as the read of a window does.
func NewGraphDependents(boundary *invocation.Boundary, hub *graphquery.Hub, reads *GraphReadPool) *GraphDependents {
	return &GraphDependents{boundary: boundary, hub: hub, reads: reads}
}

// CountDependents answers [access.NotCounted] for every case in which the graph gave no number: the boundary refused the read, the history is not there or is not ready, the connection is
// not one the person may read, the pool was busy or the read ran out of time. It never tells which of these it was, so that a connection the person may not read is answered as a
// connection with no history is.
func (g *GraphDependents) CountDependents(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts {
	target := graphquery.Target{PluginID: plugin, Route: route, Reference: &reference}
	if err := graphquery.ValidateTarget(target, graphquery.TargetResource); err != nil || g.hub == nil || g.reads == nil {
		return access.NotCounted()
	}
	admitted, err := g.boundary.Admit(ctx, graphquery.OperationDependents, referenceTarget(plugin, route, reference))
	if err != nil {
		return access.NotCounted()
	}
	// The two walks are read apart, so that a resource that both reach is not added up twice.
	up, down := graphquery.DependentWalks()
	var above, below graphquery.Dependents
	err = g.reads.Run(admitted, func(ctx context.Context) error {
		// Recorded only: a connection that records nothing is never read live here, so that it answers as one the person may not read, and never as one with nothing that depends on it.
		read := func(relationships []string) (graphquery.Dependents, error) {
			return g.hub.Dependents(ctx, principalOf(ctx), graphquery.DependentsRequest{Target: target, At: "", Depth: 0, Relationships: relationships}, graphquery.WithRecordedOnly())
		}
		var readErr error
		if above, readErr = read(up); readErr != nil {
			return readErr
		}
		below, readErr = read(down)
		return readErr
	})
	if err != nil {
		return access.NotCounted()
	}
	return bothWalks(dependentCountsOf(&above), dependentCountsOf(&below))
}

// bothWalks is the two walks of a count as one count of resources. A walk counts each resource once, but says which types it reached and how many of each, never which resources. A type that both walks reached
// may hold the same resource in both, so its number is the larger of the two and a least one, and so is the total; a type that one walk alone reached is added up as it is.
func bothWalks(above, below access.DependentCounts) access.DependentCounts {
	if above.Total == nil || below.Total == nil {
		return access.NotCounted()
	}
	total := access.DependentNumber{N: above.Total.N + below.Total.N, AtLeast: above.Total.AtLeast || below.Total.AtLeast}
	for _, one := range below.ByType {
		at := slices.IndexFunc(above.ByType, func(other access.DependentCount) bool { return other.Type == one.Type })
		if at < 0 {
			above.ByType = append(above.ByType, one)
			continue
		}
		total.N -= min(above.ByType[at].N, one.N)
		total.AtLeast = true
		above.ByType[at].DependentNumber = access.DependentNumber{N: max(above.ByType[at].N, one.N), AtLeast: true}
	}
	above.Total, above.Partial = &total, above.Partial || below.Partial
	return above
}

var _ actions.LinkReader = (*GraphDependents)(nil)

// LinkedResources reads what keys link to the target: its neighbourhood one hop up and down, as the window that is asked, so that what a person may not read is told as the page of the target tells it, a plugin and a type. It walks a connection
// that records nothing live, as that page does, and starts none. Every refusal, error or timeout is [access.LinksNotChecked], which never says why.
func (g *GraphDependents) LinkedResources(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) (*access.LinkedEvidence, actions.Users) {
	unread := new(access.LinksNotChecked())
	target := graphquery.Target{PluginID: plugin, Route: route, Reference: &reference}
	if err := graphquery.ValidateTarget(target, graphquery.TargetResource); err != nil || g.hub == nil || g.reads == nil {
		return unread, actions.Users{Read: nil, More: true}
	}
	admitted, err := g.boundary.Admit(ctx, graphquery.OperationNeighbourhood, referenceTarget(plugin, route, reference))
	if err != nil {
		return unread, actions.Users{Read: nil, More: true}
	}
	var answer graphquery.Neighbourhood
	err = g.reads.Run(admitted, func(ctx context.Context) error {
		var readErr error
		request := graphquery.NeighbourhoodRequest{
			Target: target, At: "", Up: 1, Down: 1, Relationships: nil, Attributes: nil, Counts: false, CountBy: "", MaxNodes: graphquery.MaxNeighbourhoodNodes, Links: graphquery.LinksStrong,
		}
		answer, readErr = g.hub.Neighbourhood(ctx, principalOf(ctx), request, graphquery.WithPerson(), graphquery.WithStubs())
		return readErr
	})
	if err != nil {
		return unread, actions.Users{Read: nil, More: true}
	}
	return linkedOf(plugin, &answer), usersOf(&answer)
}

// scopeSaid is the values of a scope, as a person reads them.
func scopeSaid(scope []resourcev2.ScopeEntry) string {
	values := make([]string, len(scope))
	for i, entry := range scope {
		values[i] = entry.Value
	}
	return strings.Join(values, "/")
}

// usersOf is who the answer says uses the resource it starts with: the far ends of the links of the relationship "uses" that point at it, however each was made, one of a declared reference as one that keys made.
func usersOf(answer *graphquery.Neighbourhood) actions.Users {
	users := actions.Users{Read: nil, More: linksReadInPart(answer)}
	read := make(map[int]bool)
	for _, edge := range answer.Edges {
		if edge.Type != "uses" || edge.Sense == graphquery.SenseSymmetric || edge.Source != 0 && edge.Target != 0 {
			continue
		}
		far := edge.Source + edge.Target
		if far <= 0 || far >= len(answer.Nodes) {
			continue
		}
		switch node := &answer.Nodes[far]; {
		case node.Stub != nil:
			// The walk gives a hidden end no direction: it may be one that uses the target.
			users.More = true
		case edge.Target == 0 && node.Resource.Reference != nil && !read[far]:
			read[far] = true
			users.Read = append(users.Read, actions.User{
				Plugin: node.Resource.PluginID, Type: node.Resource.Reference.Address.Type, Connection: node.Resource.Route.Connection,
				Scope: access.ScopeKey(node.Resource.Reference.Address.Scope), Name: node.Resource.Reference.Address.ID, In: scopeSaid(node.Resource.Reference.Address.Scope),
			})
		}
	}
	return users
}

// linkedOf is what a question carries of the hub's answer about the resource it starts with: the resources that an edge keys made joins to it, those of other plugins than the target's first, then by type and name, at most
// [access.MaxLinkedEvidence] of them and the rest counted. No value of a key is carried. It is nil where the answer is whole and there is none.
func linkedOf(plugin string, answer *graphquery.Neighbourhood) *access.LinkedEvidence {
	found := make(map[int]access.LinkedResource)
	for _, edge := range answer.Edges {
		far, direction := edge.Target, "to"
		if edge.Target == 0 {
			far, direction = edge.Source, "from"
		} else if edge.Source != 0 {
			continue
		}
		if edge.Via == nil || far <= 0 || far >= len(answer.Nodes) {
			continue
		}
		if edge.Sense == graphquery.SenseSymmetric {
			direction = "same"
		}
		if _, twice := found[far]; twice {
			continue
		}
		node := &answer.Nodes[far]
		item := access.LinkedResource{Direction: direction, Relationship: edge.Type, Plugin: "", Type: "", Connection: "", Name: "", Hidden: false}
		switch {
		case node.Stub != nil:
			// What a stub stands for is out of reach: nothing of the node but the stub is read. The walk gives its edge no direction, so none is told.
			item.Direction, item.Plugin, item.Type, item.Hidden = "", node.Stub.Plugin, node.Stub.Type, true
		case node.Resource.Reference != nil:
			item.Plugin, item.Type, item.Name = node.Resource.PluginID, node.Resource.Reference.Address.Type, node.Resource.Reference.Address.ID
			item.Connection = node.Resource.Route.Connection
		default:
			continue
		}
		found[far] = item
	}
	items := slices.SortedFunc(maps.Values(found), func(a, b access.LinkedResource) int {
		if other := cmp.Compare(boolOf(a.Plugin == plugin), boolOf(b.Plugin == plugin)); other != 0 {
			return other
		}
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Connection, b.Connection), cmp.Compare(a.Plugin, b.Plugin))
	})
	omitted := max(0, len(items)-access.MaxLinkedEvidence)
	if omitted > 0 {
		items = items[:access.MaxLinkedEvidence]
	}
	// The walk tells the hidden resources of one type and rule as one, so with one of them how many are linked is not known.
	partial := linksReadInPart(answer) || slices.ContainsFunc(slices.Collect(maps.Values(found)), func(one access.LinkedResource) bool { return one.Hidden })
	if len(items) == 0 && !partial {
		return nil
	}
	return &access.LinkedEvidence{Items: items, Omitted: omitted, Partial: partial, Reason: ""}
}

func boolOf(value bool) int {
	if value {
		return 1
	}
	return 0
}

// linksReadInPart says whether a link could be missing from the answer: a bound cut it (the depth is not one: the question is of the first hop and no further), a connection or a population was not read, or a type's keys are not all known or not
// current. A connection that is closed is left out of the walk with no word of it, and so of this.
func linksReadInPart(answer *graphquery.Neighbourhood) bool {
	coverage := &answer.Coverage
	if slices.ContainsFunc(answer.Truncation.Causes, func(cause graphquery.Cause) bool { return cause != graphquery.CauseDepth }) || coverage.Partial || len(coverage.Skipped) > 0 || coverage.IndexingTotal > 0 {
		return true
	}
	return slices.ContainsFunc(coverage.Indexing, func(one graphquery.Indexing) bool { return one.State != graphquery.IndexIndexed || one.Stale })
}

// dependentCountsOf is what a question carries of the hub's answer: the numbers by type, and nothing of the answer's page or of what the hub knows of the history. An answer that holds no
// total is one the hub could not count, and is not a count of none.
func dependentCountsOf(answer *graphquery.Dependents) access.DependentCounts {
	if answer.Total == nil || answer.Reason != "" {
		return access.NotCounted()
	}
	var byType []access.DependentCount
	for _, one := range answer.ByType {
		byType = append(byType, access.DependentCount{Type: one.Type, DependentNumber: access.DependentNumber{N: one.Count.N, AtLeast: one.Count.AtLeast}})
	}
	coverage := &answer.Coverage
	partial := coverage.Partial || len(coverage.Skipped) > 0 || len(coverage.Unread) > 0 || answer.Truncation.Truncated
	total := access.DependentNumber{N: answer.Total.N, AtLeast: answer.Total.AtLeast}
	return access.DependentCounts{Total: &total, ByType: byType, OmittedTypes: 0, Partial: partial, Reason: ""}
}

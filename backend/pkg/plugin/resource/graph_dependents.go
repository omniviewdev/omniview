package resource

import (
	"context"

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
	var answer graphquery.Dependents
	err = g.reads.Run(admitted, func(ctx context.Context) error {
		var readErr error
		// Recorded only: a connection that records nothing is never read live here, so that it answers as one the person may not read, and never as one with nothing that depends on it.
		answer, readErr = g.hub.Dependents(ctx, principalOf(ctx), graphquery.DependentsRequest{Target: target, At: "", Depth: 0, Relationships: nil}, graphquery.WithRecordedOnly())
		return readErr
	})
	if err != nil {
		return access.NotCounted()
	}
	return dependentCountsOf(&answer)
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

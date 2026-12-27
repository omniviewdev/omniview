package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// GraphCauses reads what resources are linked to for the host itself, which links problems to their causes in no
// caller's call: the boundary admits the read as the host's own, and it takes a place of the pool that the reads of the
// graph share.
type GraphCauses struct {
	boundary *invocation.Boundary
	hub      *graphquery.Hub
	reads    *GraphReadPool
}

// NewGraphCauses returns the reader over the host's boundary, the hub and the pool of its reads.
func NewGraphCauses(boundary *invocation.Boundary, hub *graphquery.Hub, reads *GraphReadPool) *GraphCauses {
	return &GraphCauses{boundary: boundary, hub: hub, reads: reads}
}

// Linked is [graphquery.Hub.Linked], read as the host, of up to [graphquery.MaxHostRoots] resources. A live connection
// is walked once for all of them. What is recorded is read [graphquery.MaxLinkedRoots] at a time, and the answers are
// put together: of the coverage only what says that something may be missing is kept. Where one of those reads fails,
// the roots answered before it are returned with the error.
func (g *GraphCauses) Linked(ctx context.Context, request graphquery.LinkedRequest) (graphquery.Linked, error) {
	var answer graphquery.Linked
	admitted, err := g.boundary.Admit(invocation.HostContext(ctx), graphquery.OperationLinked, invocation.Target{
		Provider: request.Target.PluginID, Connection: request.Target.Route.Connection,
		ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	if err != nil {
		return answer, fmt.Errorf("admitting the read: %w", err)
	}
	answer, err = g.read(admitted, request)
	if !errors.Is(err, graphquery.ErrManyRootsRecorded) {
		return answer, err
	}
	var all graphquery.Linked
	for batch := range slices.Chunk(request.Roots, graphquery.MaxLinkedRoots) {
		request.Roots = batch
		if answer, err = g.read(admitted, request); err != nil {
			return all, err
		}
		all.Roots = append(all.Roots, answer.Roots...)
		all.Coverage.Partial = all.Coverage.Partial || answer.Coverage.Partial
		all.Coverage.Skipped = append(all.Coverage.Skipped, answer.Coverage.Skipped...)
	}
	return all, nil
}

// read is one read of the hub, in a place of the pool.
func (g *GraphCauses) read(ctx context.Context, request graphquery.LinkedRequest) (graphquery.Linked, error) {
	var answer graphquery.Linked
	err := g.reads.Run(ctx, func(ctx context.Context) error {
		var readErr error
		answer, readErr = g.hub.Linked(ctx, principalOf(ctx), request)
		return readErr
	})
	return answer, err
}

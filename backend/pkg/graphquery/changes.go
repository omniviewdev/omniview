package graphquery

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Changes returns what changed in a window among one resource and its neighbours, as slim entries in order of time, a page at a time. The neighbours are those of
// the resource as it was at the start of the window and as it was at its end: a resource linked to it only inside the window may be missing. As for a
// neighbourhood, a resource that the connection does not observe, and a relationship that reaches one, is not among them. The cursor of a page is the hub's, sealed for
// the caller and the request it continues.
func (h *Hub) Changes(ctx context.Context, principal invocation.Principal, request ChangesRequest) (Changes, error) {
	if err := ValidateTarget(request.Target, TargetResource); err != nil {
		return Changes{}, err
	}
	if err := validateWalk(request.Up, request.Down, request.Relationships); err != nil {
		return Changes{}, err
	}
	if err := validateWindow(request.From, request.To); err != nil {
		return Changes{}, err
	}
	if err := validatePage(request.Limit, MaxChangeEntries, request.Cursor); err != nil {
		return Changes{}, err
	}
	c, err := h.open(ctx, OperationChanges, principal, request.Target)
	if err != nil {
		return Changes{}, err
	}
	cursor, err := c.continues(request.Cursor, c.request().target(&request.Target).count(request.Up).count(request.Down).list(request.Relationships).text(string(request.From), string(request.To)))
	if err != nil {
		return Changes{}, err
	}
	out, err := h.reader.Changes(ctx, graphhistory.ChangesQuery{
		Root: subject(c.reach.Environment, *request.Target.Reference), Up: request.Up, Down: request.Down, Relationships: request.Relationships, Links: false,
		From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Limit: request.Limit, Cursor: cursor, Allow: c.reach.Allow,
	})
	if err != nil {
		return Changes{}, c.words(ctx, err)
	}
	if err = checkBounds(len(out.Nodes)+len(out.Links)+len(out.Keys), MaxChangeEntries, out.Coverage, c.reach.Allow); err != nil {
		return Changes{}, err
	}
	return c.changesOf(ctx, out)
}

// changesOf names the resources of every change in the caller's terms and admits each of them again. The changes of keys are no part of the answer: a read that
// follows no link has none to tell of, and the history's own are of resources of the caller's reach alone.
func (c *call) changesOf(ctx context.Context, out graphhistory.ChangesResult) (Changes, error) {
	nodes := make([]NodeChange, 0, len(out.Nodes))
	for i := range out.Nodes {
		change := &out.Nodes[i]
		resource, err := c.resourceOf(ctx, change.Ref, change.Incarnation)
		if err != nil {
			return Changes{}, err
		}
		nodes = append(nodes, NodeChange{Kind: ChangeKind(change.Kind), At: Instant(change.At), AtGap: Instant(change.AtGap), Resource: resource})
	}
	edges := make([]EdgeChange, 0, len(out.Links))
	for i := range out.Links {
		change := &out.Links[i]
		edge, err := c.edgeChangeOf(ctx, change)
		if err != nil {
			return Changes{}, err
		}
		edges = append(edges, edge)
	}
	page, err := c.pageOf(out.Next, out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return Changes{}, err
	}
	return Changes{Page: page, Nodes: nodes, Edges: edges}, nil
}

func (c *call) edgeChangeOf(ctx context.Context, change *graphhistory.LinkChange) (EdgeChange, error) {
	held, err := c.resourceOf(ctx, change.Link.Source, "")
	if err != nil {
		return EdgeChange{}, err
	}
	target, err := c.resourceOf(ctx, change.Link.Target, "")
	if err != nil {
		return EdgeChange{}, err
	}
	sense, err := storedLink(&change.Link)
	if err != nil {
		return EdgeChange{}, err
	}
	source, end := edgeEnds(sense, held, target)
	return EdgeChange{
		Kind: ChangeKind(change.Kind), At: Instant(change.At), AtGap: Instant(change.AtGap), Source: source, Target: end,
		Type: change.Link.Relationship, Label: change.Link.Label, Sense: sense, Origin: OriginStored, Via: nil,
	}, nil
}

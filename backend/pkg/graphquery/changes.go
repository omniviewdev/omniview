package graphquery

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Changes returns what changed in a window among one resource and its neighbours, as slim entries in order of time, a page at a time. The neighbours are those of
// the resource as it was at the start of the window and as it was at its end: a resource linked to it only inside the window may be missing. As for a
// neighbourhood, a resource that the connection does not observe, and a relationship that reaches one, is not among them. The cursor of a page is the hub's, sealed for
// caller and the request it continues.
//
// A request that follows links (its mode is not off, and the host has rules that join keys) is answered with the links that keys make as it is with the edges that resources declare: a link
// opens and closes in the window as an edge does, and says what made it (the kind of the key, the rule, its strength, and the kind of the second key of a pair, never a value). The history joins
// the keys of the resources it records, at every instant of the window; a resource that is live only has no history, so its links are left out, and the coverage names the types that were:
// the live key index holds what is now, and a window is no instant. The reach is widened to the connections the caller may read that bear keys, as a neighbourhood's is, each end of a link is
// admitted for the caller again, and what the history counts of the holders it left out is withheld, as a neighbourhood withholds it: it counts resources the hub cannot check. Only a window
// or the host follows links, and a stub is no part of the answer.
func (h *Hub) Changes(ctx context.Context, principal invocation.Principal, request ChangesRequest, opts ...Option) (Changes, error) {
	if err := ValidateTarget(request.Target, TargetResource); err != nil {
		return Changes{}, err
	}
	if err := validateWalk(request.Up, request.Down, request.Relationships); err != nil {
		return Changes{}, err
	}
	if !request.Links.Valid() {
		return Changes{}, Invalid("Changes follow links in the mode off, strong or all.")
	}
	if err := validateWindow(request.From, request.To); err != nil {
		return Changes{}, err
	}
	if err := validatePage(request.Limit, MaxChangeEntries, request.Cursor); err != nil {
		return Changes{}, err
	}
	c, cursor, err := h.openPage(ctx, OperationChanges, principal, request.Target, request.Cursor, func(f *fields) *fields {
		return f.target(&request.Target).count(request.Up).count(request.Down).list(request.Relationships).text(string(request.From), string(request.To), string(request.Links))
	}, opts)
	if err != nil {
		return Changes{}, err
	}
	c.beginLinks(request.Links, request.Relationships)
	if c.link != nil {
		if err = c.reachLinked(ctx); err != nil {
			return Changes{}, err
		}
	}
	out, err := h.reader.Changes(ctx, graphhistory.ChangesQuery{
		Root: c.root, Up: request.Up, Down: request.Down, Relationships: request.Relationships, Links: c.link != nil, Weak: c.link.weak(),
		From: graphhistory.Instant(request.From), To: graphhistory.Instant(request.To), Limit: request.Limit, Cursor: cursor, Allow: c.reach.Allow(),
	})
	if err != nil {
		return Changes{}, c.words(ctx, err)
	}
	if err = checkBounds(len(out.Nodes)+len(out.Links)+len(out.Keys), MaxChangeEntries, out.Coverage, c.reach.Allow()); err != nil {
		return Changes{}, err
	}
	if err = c.admitChanges(ctx, &out); err != nil {
		return Changes{}, err
	}
	changes, err := c.changesOf(ctx, out)
	if err != nil {
		return Changes{}, err
	}
	if c.link != nil {
		c.linkCoverage(&changes.Coverage, false, true)
	}
	return changes, nil
}

// admitChanges holds what the history returned of a call that follows links to what the call asked, and admits for the caller again each resource that a change names in a connection that the
// call added for its links, and each end of a link that keys made: a change that names a refused resource is left out, silently, as a refused resource inside a recorded population is for
// a neighbourhood. What the history counts of the holders it cut is withheld: it counts resources that the hub cannot check, and a count that is withheld only after a refusal would tell of it.
func (c *call) admitChanges(ctx context.Context, out *graphhistory.ChangesResult) error {
	if c.link == nil {
		if len(out.LinkCuts) > 0 {
			return resourcev2.NewError("INTERNAL", "Graph history counted links that were not asked for.")
		}
		return nil
	}
	ends, err := c.checkChangeLinks(out)
	if err != nil {
		return err
	}
	denied := make(map[graphhistory.Ref]bool)
	for i := range out.Nodes {
		if err = c.admitChange(ctx, out.Nodes[i].Ref, ends, denied); err != nil {
			return err
		}
	}
	for i := range out.Links {
		for _, ref := range [...]graphhistory.Ref{out.Links[i].Link.Source, out.Links[i].Link.Target} {
			if err = c.admitChange(ctx, ref, ends, denied); err != nil {
				return err
			}
		}
	}
	out.Nodes = slices.DeleteFunc(out.Nodes, func(change graphhistory.NodeChange) bool { return denied[change.Ref] })
	out.Links = slices.DeleteFunc(out.Links, func(change graphhistory.LinkChange) bool {
		return denied[change.Link.Source] || denied[change.Link.Target]
	})
	if len(out.LinkCuts) > 0 {
		truncation := &out.Truncation
		truncation.Causes = slices.DeleteFunc(truncation.Causes, func(cause graphhistory.Cause) bool { return cause == graphhistory.CauseFanOut })
		truncation.Truncated = len(truncation.Causes) > 0
	}
	return ctx.Err()
}

// checkChangeLinks holds the links that keys made, and the cuts the history counted, to the rules in force: what no rule makes is the history's fault. It says which resources are the ends of a
// link that keys made, which are admitted as the far ends of a neighbourhood's links are.
func (c *call) checkChangeLinks(out *graphhistory.ChangesResult) (map[graphhistory.Ref]bool, error) {
	ends := make(map[graphhistory.Ref]bool)
	for i := range out.Links {
		link := &out.Links[i].Link
		if link.Via == nil {
			continue
		}
		if _, err := c.link.rules.check(link); err != nil {
			return nil, err
		}
		ends[link.Source], ends[link.Target] = true, true
	}
	for _, cut := range out.LinkCuts {
		if c.link.rules.byName[cut.Rule] == nil || cut.Count <= 0 {
			return nil, resourcev2.NewError("INTERNAL", "Graph history counted links that no rule in force makes.")
		}
	}
	return ends, nil
}

// admitChange admits a resource that a change names once for the call, and notes it in denied, with whether it was refused.
func (c *call) admitChange(ctx context.Context, ref graphhistory.Ref, ends, denied map[graphhistory.Ref]bool) error {
	if _, asked := denied[ref]; asked {
		return nil
	}
	ok, err := c.admitEnd(ctx, ref, ends[ref])
	if err != nil {
		return err
	}
	denied[ref] = !ok
	return nil
}

// changesOf names the resources of every change in the caller's terms and admits each of them again. The changes of keys are no part of the answer: a read that
// follows no link has none to tell of, and the history's own are of resources of the caller's reach alone.
func (c *call) changesOf(ctx context.Context, out graphhistory.ChangesResult) (Changes, error) {
	nodes, err := c.nodeChangesOf(ctx, out.Nodes)
	if err != nil {
		return Changes{}, err
	}
	edges, err := c.edgeChangesOf(ctx, out.Links, c.link != nil)
	if err != nil {
		return Changes{}, err
	}
	page, err := c.pageOf(out.Next, out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return Changes{}, err
	}
	return Changes{Page: page, Nodes: nodes, Edges: edges}, nil
}

// nodeChangesOf names the resources of the changes of resources in the caller's terms. The feed of the changes of populations, which a watch reads, is translated by the same
// functions as the changes around one resource: a typed read of the changes of populations takes them from here.
func (c *call) nodeChangesOf(ctx context.Context, in []graphhistory.NodeChange) ([]NodeChange, error) {
	nodes := make([]NodeChange, 0, len(in))
	for i := range in {
		change := &in[i]
		resource, err := c.resourceOf(ctx, change.Ref, change.Incarnation)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, NodeChange{Kind: ChangeKind(change.Kind), At: Instant(change.At), AtGap: Instant(change.AtGap), Resource: resource})
	}
	return nodes, nil
}

// edgeChangesOf names the ends of the changes of links in the caller's terms: see edgeChangeOf for keyed.
func (c *call) edgeChangesOf(ctx context.Context, in []graphhistory.LinkChange, keyed bool) ([]EdgeChange, error) {
	edges := make([]EdgeChange, 0, len(in))
	for i := range in {
		edge, err := c.edgeChangeOf(ctx, &in[i], keyed)
		if err != nil {
			return nil, err
		}
		edges = append(edges, edge)
	}
	return edges, nil
}

// edgeChangeOf names the ends of a change of a link in the caller's terms. A read that follows no link has no change of one that keys made, and what the history returns as
// such is its fault; a read that follows the links of keys (keyed) tells it with what joined the two ends, and without the value of the key.
func (c *call) edgeChangeOf(ctx context.Context, change *graphhistory.LinkChange, keyed bool) (EdgeChange, error) {
	held, err := c.resourceOf(ctx, change.Link.Source, "")
	if err != nil {
		return EdgeChange{}, err
	}
	target, err := c.resourceOf(ctx, change.Link.Target, "")
	if err != nil {
		return EdgeChange{}, err
	}
	origin, via := OriginStored, (*Via)(nil)
	var sense Sense
	if keyed && change.Link.Via != nil {
		sense, err = keyedLink(&change.Link)
		origin, via = OriginKeys, &Via{Kind: change.Link.Via.Kind, Value: "", Rule: change.Link.Via.Rule, Strength: string(change.Link.Via.Strength), With: nil}
		if with := change.Link.Via.With; with != nil {
			via.With = &ViaKey{Kind: with.Kind, Value: ""}
		}
	} else {
		sense, err = storedLink(&change.Link)
	}
	if err != nil {
		return EdgeChange{}, err
	}
	source, end := edgeEnds(sense, held, target)
	return EdgeChange{
		Kind: ChangeKind(change.Kind), At: Instant(change.At), AtGap: Instant(change.AtGap), Source: source, Target: end,
		Type: change.Link.Relationship, Label: change.Link.Label, Sense: sense, Origin: origin, Via: via,
	}, nil
}

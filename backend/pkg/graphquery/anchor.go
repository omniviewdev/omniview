package graphquery

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The anchor of a read.
//
// The UI of a plugin reads the connections of its own plugin, and the one resource of another plugin that its page is about (see [access.Anchors]): the root of a neighbourhood or of an explanation. The
// history is asked about the populations that the caller reads and about the one that holds the root, which is the only way to find the root, and the rest of that population is not the caller's. It is
// dropped from what the history answers before anything of the answer is named, counted or told: every resource of it but the root, and every resource that the walk reached only through one of them, which
// the caller could not tell from a link of what it may read. The answer is then the answer of a caller that reads its own connections and that one resource, whether or not the population holds anything
// else, which is what a test of this package holds it to.
//
// Depth is the caller's choice, not a reported cut. If the history hit an internal cap, the missing resources cannot be recovered by filtering: refuse the whole read.
// Otherwise walk the visible edges again before ordering the answer or applying the caller's node budget.

type pageProof struct {
	issuer *handles
	bound  binding
}

// PageAnchor marks the resource the host mounted this plugin UI on. Only native host code sets it,
// from its own page state, never from a request. A caller can return the same resource by handle.
func (h *Hub) PageAnchor(principal invocation.Principal, target Target) Target {
	if access.Anchors(principal.Kind()) && target.PluginID != principal.Plugin() && target.Reference != nil {
		target.page = &pageProof{issuer: h.handles, bound: pageBinding(principal, &target)}
	}
	return target
}

// Bind the full target, including the incarnation and scope, not a mutable reference pointer.
func pageBinding(principal invocation.Principal, target *Target) binding {
	f := &fields{sum: sha256.New()}
	return f.text(principal.Holder(), string(principal.Kind())).target(target).digest()
}

func (h *Hub) approved(principal invocation.Principal, target *Target) bool {
	return target.page != nil && target.page.issuer == h.handles && target.page.bound == pageBinding(principal, target)
}

// anchoring adds the anchor of a read to its options when the read takes one and its caller may name one: the target of the read, which a read that takes an anchor names as the root of what it reads.
func anchoring(operation string, principal invocation.Principal, target *Target, opts []Option) []Option {
	if !takesAnchor(operation) || !access.Anchors(principal.Kind()) {
		return opts
	}
	return append([]Option{anchoredAt(target)}, opts...)
}

// maxNodesAsked is the most nodes the history is asked for: what the request says, and for an anchored call the most it holds, so that the cut that the request asks for is made here, after what the caller may
// not read is dropped.
func (c *call) maxNodesAsked(requested int) int {
	if c.anchored != nil {
		return 0
	}
	return requested
}

// walkError refuses an incomplete anchored walk before any of it is mapped. A capped list of
// unobserved populations can also have displaced visible entries.
func (c *call) walkError(ctx context.Context, err error, cut graphhistory.Truncation, coverage graphhistory.Coverage) error {
	if c.anchored != nil && (errors.Is(err, graphhistory.ErrLimit) || coverage.UnobservedTotal > len(coverage.Unobserved) ||
		(cut.Truncated && len(cut.Causes) == 0) || slices.ContainsFunc(cut.Causes, func(cause graphhistory.Cause) bool { return cause != graphhistory.CauseDepth })) {
		return anchoredTooLarge()
	}
	return c.words(ctx, err)
}

// anchoredTooLarge is the answer to an anchored read that the history cut: what it cut cannot be told from what the caller may not read, so the whole read is refused, in the same words for every read
// that takes an anchor.
func anchoredTooLarge() error {
	return resourcev2.NewError("RESOURCE_LIMIT", "The neighbourhood is too large to read from here.")
}

// A sweep never changes direction. Keep both distances even after one wins: the other can reach
// different nodes and edges. On equal distances the downward sweep wins.
const unreached = MaxNeighbourhoodDepth + 1

type distances struct{ up, down int }

func (d distances) depth() int {
	if d.up < d.down {
		return -d.up
	}
	return d.down
}

type visibleWalk map[graphhistory.Ref]distances

// step follows a relationship that reads from a to b. Advance only from the preceding level,
// so the order of the seam's edges cannot shorten a walk.
func (walk visibleWalk) step(a, b graphhistory.Ref, level int, request *NeighbourhoodRequest) {
	from, to := walk[a], walk[b]
	if level <= request.Down && from.down == level-1 && to.down == unreached {
		to.down = level
		walk[b] = to
	}
	if level <= request.Up && to.up == level-1 && from.up == unreached {
		from.up = level
		walk[a] = from
	}
}

func (c *call) visibleDistances(out *graphhistory.NeighbourhoodResult, request *NeighbourhoodRequest) visibleWalk {
	walk := make(visibleWalk, len(out.Nodes))
	for i := range out.Nodes {
		ref := out.Nodes[i].Ref
		if ref == c.root {
			walk[ref] = distances{up: 0, down: 0}
		} else if c.within(ref) {
			walk[ref] = distances{up: unreached, down: unreached}
		}
	}
	out.Links = slices.DeleteFunc(out.Links, func(link graphhistory.Link) bool {
		_, source := walk[link.Source]
		_, target := walk[link.Target]
		return !source || !target
	})
	// Depth is at most five; scan the bounded edge set per level rather than building two adjacency lists.
	for level := 1; level <= max(request.Up, request.Down); level++ {
		for i := range out.Links {
			link := &out.Links[i]
			a, b := edgeEnds(Sense(link.Sense), link.Source, link.Target)
			walk.step(a, b, level, request)
			if link.Sense == graphhistory.SenseSymmetric {
				walk.step(b, a, level, request)
			}
		}
	}
	return walk
}

// admitWalk removes refused resources before reconstructing the visible graph.
func (c *call) admitWalk(ctx context.Context, out *graphhistory.NeighbourhoodResult, request *NeighbourhoodRequest) error {
	kept := out.Nodes[:0]
	for i := range out.Nodes {
		ref := out.Nodes[i].Ref
		if c.anchored != nil && !c.within(ref) {
			continue // Only the anchor of the extra population may be named, even for admission.
		}
		admitted, err := c.admitEnd(ctx, ref, true)
		if err != nil {
			return err
		}
		if admitted {
			kept = append(kept, out.Nodes[i])
		}
	}
	out.Nodes = kept
	c.keepVisible(out, request)
	return nil
}

// keepVisible reconstructs both sweeps before cutting. An edge is in the answer only if a
// visible sweep reached both ends; a hidden detour can otherwise add an edge between sweeps.
func (c *call) keepVisible(out *graphhistory.NeighbourhoodResult, request *NeighbourhoodRequest) {
	walk := c.visibleDistances(out, request)
	kept := out.Nodes[:0]
	for i := range out.Nodes {
		node := &out.Nodes[i]
		dist, ok := walk[node.Ref]
		if !ok || dist.depth() == unreached {
			continue
		}
		node.Depth = dist.depth()
		kept = append(kept, *node)
	}
	// A relationship can be the sole record of a resource. If only hidden relationships named
	// an otherwise absent root, they cannot give it a node or a handle.
	if len(kept) == 1 && kept[0].Unresolved {
		delete(walk, kept[0].Ref)
		kept = kept[:0]
	}
	slices.SortFunc(kept, func(a, b graphhistory.Node) int {
		return cmp.Or(cmp.Compare(magnitude(a.Depth), magnitude(b.Depth)), cmp.Compare(b.Depth, a.Depth), compareRefs(a.Ref, b.Ref))
	})
	out.Truncation = graphhistory.Cut()
	if request.MaxNodes > 0 && len(kept) > request.MaxNodes {
		cut := make(visibleWalk, request.MaxNodes)
		kept = graphhistory.ShareNodes(kept, request.MaxNodes, func(node graphhistory.Node) (graphhistory.Ref, int) { return node.Ref, node.Depth })
		for i := range kept {
			cut[kept[i].Ref] = walk[kept[i].Ref]
		}
		walk = cut
		out.Truncation = graphhistory.Cut(graphhistory.CauseNodes)
	}
	out.Nodes = kept
	out.Links = slices.DeleteFunc(out.Links, walk.excluded)
	// After start and sense, keep the provider's order by attributes then
	// interval end. Comparing the end alone would reorder parallel edges.
	slices.SortStableFunc(out.Links, walk.compareLinks)
	visible := make([]graphhistory.Population, 0, len(kept))
	for i := range kept {
		ref := kept[i].Ref
		if c.anchored == nil || ref != c.root {
			visible = append(visible, graphhistory.Population{Environment: ref.Environment, Type: ref.Type, Scope: ref.Scope})
		}
	}
	c.restrictCoverage(&out.Coverage, visible, request.At)
}

func (walk visibleWalk) excluded(link graphhistory.Link) bool {
	a, source := walk[link.Source]
	b, target := walk[link.Target]
	return !source || !target || (max(a.up, b.up) == unreached && max(a.down, b.down) == unreached)
}

func magnitude(depth int) int { return max(depth, -depth) }

func compareRefs(a, b graphhistory.Ref) int {
	return cmp.Or(cmp.Compare(a.Environment, b.Environment), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Name, b.Name))
}

func (walk visibleWalk) compareLinks(a, b graphhistory.Link) int {
	nearest := func(link *graphhistory.Link) int {
		return min(magnitude(walk[link.Source].depth()), magnitude(walk[link.Target].depth()))
	}
	return cmp.Or(cmp.Compare(nearest(&a), nearest(&b)), compareRefs(a.Source, b.Source), compareRefs(a.Target, b.Target),
		cmp.Compare(a.Relationship, b.Relationship), cmp.Compare(a.Label, b.Label), cmp.Compare(a.From, b.From), cmp.Compare(a.Sense, b.Sense))
}

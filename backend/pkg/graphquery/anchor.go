package graphquery

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The anchor of a read.
//
// The UI of a plugin reads the connections of its own plugin, and the one resource of another plugin that its page is about (see [access.Anchors]): the root of a neighbourhood or of an explanation. The
// history is asked about the populations that the caller reads and about the one that holds the root, which is the only way to find the root, and the rest of that population is not the caller's. It is
// dropped from what the history answers before anything of the answer is named, counted or told: every resource of it but the root, and every resource that the walk reached only through one of them, which
// the caller could not tell from a link of what it may read. The answer is then the answer of a caller that reads its own connections and that one resource, whether or not the population holds anything
// else, which is what a test of this package holds it to.
//
// What the walk says of its own cuts is held to the same rule. The depth of a walk that has an anchor is what the caller chose and never a bound that cut it, as it is for the changes around a resource, because a
// resource at the last level that has a link to a resource of the population of the anchor looks, to the history, like one that has a link to a resource the answer lacks. The most nodes the caller asked for
// is applied here, to the nodes the caller reads, and the history is asked for the most it holds, so that what the rest of the population holds does not take the place of a node that the caller may read. A
// walk of more than that many nodes, hidden ones included, is still cut by the history and says so.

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

// keepVisible drops what the caller may not read from the answer of the history to an anchored neighbourhood: every node outside the populations the caller reads but the root, every node that the walk reached
// only through one of them, and every edge of a node that is dropped. It then holds the answer to the most nodes the request asked for, and tells that cut as the history would have, and takes away the cause of
// depth, which is what the caller chose. The nodes of the history come in the order of their distance from the root, so that what is kept of the walk is what it reached first. The coverage does not name
// the population of the anchor as one that was not observed: that is what the plugin that holds the anchor records of itself, and the connection that holds it is not one the caller was told.
func (c *call) keepVisible(out *graphhistory.NeighbourhoodResult, maxNodes int) {
	c.withoutAnchorCoverage(&out.Coverage)
	reached := c.reachedFromRoot(out)
	out.Nodes = slices.DeleteFunc(out.Nodes, func(node graphhistory.Node) bool { _, ok := reached[node.Ref]; return !ok })
	cut := maxNodes > 0 && len(out.Nodes) > maxNodes
	if cut {
		out.Nodes = out.Nodes[:maxNodes]
	}
	kept := make(map[graphhistory.Ref]struct{}, len(out.Nodes))
	for i := range out.Nodes {
		kept[out.Nodes[i].Ref] = struct{}{}
	}
	out.Links = slices.DeleteFunc(out.Links, func(link graphhistory.Link) bool {
		_, hasHeld := kept[link.Source]
		_, hasTarget := kept[link.Target]
		return !hasHeld || !hasTarget
	})
	out.Truncation = anchoredTruncation(out.Truncation, cut)
}

// withoutAnchorCoverage takes the population of the anchor out of the populations that a coverage says were not observed, and what was said of how many.
func (c *call) withoutAnchorCoverage(coverage *graphhistory.Coverage) {
	listed := len(coverage.Unobserved)
	coverage.Unobserved = slices.DeleteFunc(coverage.Unobserved, func(population graphhistory.Population) bool {
		return slices.Contains(c.anchored.Populations, population)
	})
	if removed := listed - len(coverage.Unobserved); removed > 0 {
		coverage.UnobservedTotal -= removed
		coverage.Partial = coverage.UnobservedTotal > 0
	}
}

// reachedFromRoot is the resources that the walk reaches from the root through links whose two ends the caller reads, the root being one of them: a resource that only a resource the caller may not read
// links to the root is not reached.
func (c *call) reachedFromRoot(out *graphhistory.NeighbourhoodResult) map[graphhistory.Ref]struct{} {
	root := c.anchored.Root
	visible := func(ref graphhistory.Ref) bool { return ref == root || c.within(ref) }
	reached := map[graphhistory.Ref]struct{}{root: {}}
	for changed := true; changed; {
		changed = false
		for i := range out.Links {
			held, target := out.Links[i].Source, out.Links[i].Target
			_, hasHeld := reached[held]
			_, hasTarget := reached[target]
			if hasHeld != hasTarget && visible(held) && visible(target) {
				reached[held], reached[target], changed = struct{}{}, struct{}{}, true
			}
		}
	}
	return reached
}

// anchoredTruncation is what an anchored answer says of the bounds that cut it: what the history said, without the depth, and with the cause of nodes when the answer was cut to the most nodes asked for here.
func anchoredTruncation(truncation graphhistory.Truncation, cut bool) graphhistory.Truncation {
	causes := make([]graphhistory.Cause, 0, len(truncation.Causes)+1)
	if cut {
		causes = append(causes, graphhistory.CauseNodes)
	}
	for _, cause := range truncation.Causes {
		if cause != graphhistory.CauseDepth && (!cut || cause != graphhistory.CauseNodes) {
			causes = append(causes, cause)
		}
	}
	return graphhistory.Cut(causes...)
}

// withoutDepth is the truncation of an anchored answer without the cause of depth, which is what the caller chose and not a bound that cut it.
func withoutDepth(truncation Truncation) Truncation {
	causes := make([]Cause, 0, len(truncation.Causes))
	for _, cause := range truncation.Causes {
		if cause != CauseDepth {
			causes = append(causes, cause)
		}
	}
	return Truncation{Truncated: len(causes) > 0, Causes: causes}
}

package graphquery

import "fmt"

// A view of a contributor reads `linked` from the subject of its page. It is answered by the join of a contribution (see [Hub.Contributed]), which reads the contributor's own resources alone from
// the start, so that the answer is the same whether or not other plugins' resources are there.

// ContributionOfLinked is what a `linked` read from the subject of a page asks of the join. The join reads the subject as it is linked now, by keys, and holds no recorded facts, so a request for
// anything else is refused.
func ContributionOfLinked(request *LinkedRequest) (ContributionRequest, error) {
	none := ContributionRequest{Links: "", Asks: nil}
	switch {
	case len(request.Roots) > 0:
		return none, Invalid("A linked read from a page's subject has that one root.")
	case request.At != "" || len(request.Attributes) > 0:
		return none, Invalid("A linked read from a page's subject is of now, and holds no recorded facts.")
	case request.Links == LinksOff:
		return none, Invalid("A linked read from a page's subject follows the links that keys make.")
	case request.PerRoot < 0 || request.PerRoot > MaxLinkedPerRoot:
		return none, Invalid(fmt.Sprintf("A linked read lists at most %d resources of a root.", MaxLinkedPerRoot))
	}
	return ContributionRequest{
		Links: request.Links,
		Asks:  []LinkedAsk{{ID: "linked", Kinds: request.Types, Relationships: request.Relationships, Weak: request.Links == LinksAll}},
	}, nil
}

// Linked is the answer of [ContributionOfLinked]'s request as a `linked` read tells it: the first perRoot resources, of at most as many as a contribution reads. A list that was cut says so.
func (c Contribution) Linked(perRoot int) (Linked, error) {
	var out Linked
	ask := &c.Asks[0]
	if ask.Refused != "" {
		return out, Invalid(ask.Refused + " is not a type of the plugin.")
	}
	if perRoot == 0 {
		perRoot = DefaultLinkedPerRoot
	}
	nodes, edges, cut := ask.Nodes, ask.Edges, ask.Truncated
	if len(nodes) > perRoot {
		nodes, edges, cut = nodes[:perRoot], edges[:perRoot], true
	}
	out.Coverage, out.Truncation = ask.Coverage, Truncation{Truncated: cut, Causes: []Cause{}}
	if cut {
		out.Truncation.Causes = []Cause{CauseRows}
	}
	out.Roots = []LinkedRoot{{Found: !c.Unrecorded, Nodes: nodes, Edges: edges, Count: Count{N: len(ask.Nodes), AtLeast: ask.Truncated || ask.Coverage.Partial}}}
	return out, nil
}

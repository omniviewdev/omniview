package graphquery

import (
	"context"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// MaxAsks is the most selections one contribution's read answers. Their types together are held to [MaxCountTypes].
const MaxAsks = 32

// LinkedAsk is one selection of the links of a page's subject that a contributor asks about: one offer or one condition of its bindings.
type LinkedAsk struct {
	ID string `json:"id"`
	// Kinds are types of the contributor's own plugin. A type of another plugin, and of the host, matches nothing.
	Kinds []string `json:"kinds"`
	// Relationships limits the links the ask is answered from. Empty takes every one.
	Relationships []string `json:"relationships,omitempty"`
	// Weak takes the probable links too, when the request follows them.
	Weak bool `json:"weak,omitempty"`
}

// ContributionRequest is what a contributor asks of the subject of the page it contributes to.
type ContributionRequest struct {
	// Links is [LinksAll] when the person has the probable links listed, and the strong ones otherwise.
	Links LinkMode    `json:"links,omitempty"`
	Asks  []LinkedAsk `json:"asks"`
}

// LinkedVerdict says whether the subject is linked to what an ask names.
type LinkedVerdict string

const (
	LinkedYes LinkedVerdict = "yes"
	LinkedNo  LinkedVerdict = "no"
	// LinkedUnknown is the answer while something that could hold a link is not indexed, was not read or was cut.
	LinkedUnknown LinkedVerdict = "unknown"
)

// AskAnswer is the answer to one ask: the verdict, computed over every match, and the first matches. As in a [LinkedRoot], Edges[i] is the one of Nodes[i], and its ends are positions: 0 is the subject.
type AskAnswer struct {
	ID        string        `json:"id"`
	Linked    LinkedVerdict `json:"linked"`
	Nodes     []Node        `json:"nodes"`
	Edges     []Edge        `json:"edges"`
	Truncated bool          `json:"truncated"`
}

// Contribution is the answer to a [ContributionRequest], one entry for each ask, in the order of the request.
type Contribution struct {
	// Unrecorded says that nothing can be said of the subject: nothing of it is recorded or listed. Every ask is then unknown.
	Unrecorded bool        `json:"unrecorded,omitempty"`
	Asks       []AskAnswer `json:"asks"`
	Coverage   Coverage    `json:"coverage"`
}

// Contributed answers what a contributor asks of the subject of a page: the person's own window reads, with the reach and the handles of the contributor ([WithContribution]).
//
// The history keeps one link for each neighbour of those a walk asks for, so an ask that names relationships, or takes the probable links, cannot be answered from a walk that does not: there is
// one walk for each such selection, and one for all the asks that make none.
func (h *Hub) Contributed(ctx context.Context, principal invocation.Principal, subject Target, request ContributionRequest, opts ...Option) (Contribution, error) {
	walks, err := walksOf(&request)
	if err != nil {
		return Contribution{}, err
	}
	var answer Contribution
	answer.Asks = make([]AskAnswer, len(request.Asks))
	for i := range request.Asks {
		answer.Asks[i] = AskAnswer{ID: request.Asks[i].ID, Linked: LinkedUnknown, Nodes: []Node{}, Edges: []Edge{}, Truncated: false}
	}
	contributor := optionsOf(opts).contributor.Plugin()
	for n := range walks {
		walk := &walks[n]
		linked, readErr := h.Linked(ctx, principal, LinkedRequest{
			Target: subject, Roots: nil, omitted: 0, At: "", Types: walk.kinds, Relationships: walk.relationships, Attributes: nil, PerRoot: MaxLinkedPerRoot, Links: walk.mode,
		}, opts...)
		if ReadReasonOf(readErr) == ReadNotRecorded {
			answer.Unrecorded = true
			break
		}
		if readErr != nil {
			return Contribution{}, readErr
		}
		if n == 0 {
			answer.Coverage = linked.Coverage
		}
		for _, i := range walk.asks {
			answerAsk(&answer.Asks[i], &request.Asks[i], contributor, &linked)
		}
	}
	// An answer lists are empty and never null.
	if answer.Coverage.Unobserved == nil {
		answer.Coverage.Unobserved = []Population{}
	}
	if answer.Coverage.Skipped == nil {
		answer.Coverage.Skipped = []Skipped{}
	}
	return answer, nil
}

// askWalk is one walk of the links of a subject and the asks that are answered from it.
type askWalk struct {
	relationships []string
	mode          LinkMode
	kinds         []string
	asks          []int
}

func walksOf(request *ContributionRequest) ([]askWalk, error) {
	if len(request.Asks) == 0 || len(request.Asks) > MaxAsks {
		return nil, Invalid(fmt.Sprintf("A contribution asks from one to %d things of its subject.", MaxAsks))
	}
	var walks []askWalk
	var all []string
	ids := make(map[string]bool, len(request.Asks))
	for i := range request.Asks {
		ask := &request.Asks[i]
		if ask.ID == "" || ids[ask.ID] || len(ask.Kinds) == 0 {
			return nil, Invalid("Each ask of a contribution has an identifier of its own and names a type.")
		}
		ids[ask.ID] = true
		mode := LinksStrong
		if ask.Weak && request.Links == LinksAll {
			mode = LinksAll
		}
		relationships := slices.Compact(slices.Sorted(slices.Values(ask.Relationships)))
		n := slices.IndexFunc(walks, func(one askWalk) bool { return one.mode == mode && slices.Equal(one.relationships, relationships) })
		if n < 0 {
			n, walks = len(walks), append(walks, askWalk{relationships: relationships, mode: mode, kinds: nil, asks: nil})
		}
		walks[n].asks = append(walks[n].asks, i)
		walks[n].kinds = slices.Compact(slices.Sorted(slices.Values(append(walks[n].kinds, ask.Kinds...))))
		all = append(all, ask.Kinds...)
	}
	if len(slices.Compact(slices.Sorted(slices.Values(all)))) > MaxCountTypes {
		return nil, Invalid(fmt.Sprintf("The asks of a contribution name at most %d types together.", MaxCountTypes))
	}
	return walks, nil
}

// answerAsk answers one ask from the walk of its selection: from every match the walk found, before the list of the ask is cut.
func answerAsk(answer *AskAnswer, ask *LinkedAsk, contributor string, linked *Linked) {
	root := &linked.Roots[0]
	matches := 0
	for i := range root.Nodes {
		node := &root.Nodes[i]
		if node.Stub != nil || node.Resource.PluginID != contributor || node.Resource.Reference == nil || !slices.Contains(ask.Kinds, node.Resource.Reference.Address.Type) {
			continue
		}
		matches++
		if len(answer.Nodes) == DefaultLinkedPerRoot {
			continue
		}
		edge, position := root.Edges[i], len(answer.Nodes)+1
		if edge.Source == 0 {
			edge.Target = position
		} else {
			edge.Source = position
		}
		answer.Nodes, answer.Edges = append(answer.Nodes, *node), append(answer.Edges, edge)
	}
	cut := linked.unfollowed || !root.Found || root.Count.AtLeast || root.Count.N > len(root.Nodes)
	answer.Truncated = matches > len(answer.Nodes) || matches > 0 && cut
	switch {
	case matches > 0:
		answer.Linked = LinkedYes
	case cut || unread(&linked.Coverage, contributor, ask.Kinds):
		answer.Linked = LinkedUnknown
	default:
		answer.Linked = LinkedNo
	}
}

// unread says whether something that could hold a link to one of the types was not read: a connection that was skipped, or a type that was not observed, not read or is not indexed yet.
func unread(coverage *Coverage, plugin string, kinds []string) bool {
	return coverage.UnobservedTotal > len(coverage.Unobserved) || coverage.IndexingTotal > 0 ||
		slices.ContainsFunc(coverage.Skipped, func(one Skipped) bool { return one.Plugin == plugin }) ||
		slices.ContainsFunc(coverage.Unobserved, func(one Population) bool { return slices.Contains(kinds, one.Type) }) ||
		slices.ContainsFunc(coverage.Unread, func(one Unread) bool { return slices.Contains(kinds, one.Type) }) ||
		slices.ContainsFunc(coverage.Indexing, func(one Indexing) bool {
			return one.Plugin == plugin && one.State != IndexIndexed && slices.Contains(kinds, one.Type)
		})
}

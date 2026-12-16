package graphquery

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// ExplainReason says why two resources are not shown to be related: the word a window chooses its sentence from.
type ExplainReason string

// The reasons that two resources are not shown to be related. They are declared together, in one block of one file.
const (
	// ExplainOutOfReach means that one of the two is not read: the caller may not read it, or nothing of it was ever recorded. The two are told alike, so that the answer says nothing of what
	// exists beyond what the caller may read, and a window words them alike.
	ExplainOutOfReach ExplainReason = "outOfReach"
	// ExplainNotRecorded means that the history cannot say: a population that the answer rests on was not observed at the instant, or the instant lies before the history of one, or the
	// connection is not reading the type of one just now.
	ExplainNotRecorded ExplainReason = "notRecorded"
	// ExplainUnrelated means that both were recorded and observed, and no chain of the relationships that resources declared joins them within the hops that were asked for.
	ExplainUnrelated ExplainReason = "unrelated"
)

// ExplainRequest asks whether two resources are related, and how.
type ExplainRequest struct {
	// From and To name two resources of one connection. A plugin UI may also explain its page anchor against a resource of its own plugin.
	// A chain is crossed either way.
	From Target `json:"from"`
	To   Target `json:"to"`
	// At is the instant to read, and now when empty.
	At Instant `json:"at"`
	// Hops is how many relationships the chain may cross, from zero to MaxPathHops: DefaultExplainHops when zero, which asks whether the two are related directly.
	Hops int `json:"hops"`
}

// Explanation says whether two resources are related and, when they are, by which chain of relationships; when they are not, it says why not.
type Explanation struct {
	Page
	// Related is true when a chain of at most the hops that were asked for joins the two.
	Related bool `json:"related"`
	// Reason says why they are not related, and is left out when they are.
	Reason ExplainReason `json:"reason,omitempty"`
	// Nodes and Edges are the chain, as a path holds it: the resources, the first of the two first, and the relationships between them, each with its origin, its relationship, its sense
	// and the interval it held for. They are empty, never null, when the two are not related.
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}

// Explain says whether two resources are related as of an instant, or now, and how: the shortest chain of the relationships that resources declared that crosses at most the hops that
// were asked for, in either direction, with the origin, the relationship, the sense and the interval of each relationship. When they are not related it says why: that one of the two is
// out of the caller's reach or was never recorded, which is one answer; that the history cannot say, because a population the answer rests on was not observed then; or that both were
// observed and are not related within the hops. A resource the caller may not read changes nothing in the answer: it is never a link of a chain, and it is told as a resource that was
// never recorded. Only a plugin UI explaining its page anchor against its own plugin can name a second connection.
func (h *Hub) Explain(ctx context.Context, principal invocation.Principal, request ExplainRequest, opts ...Option) (Explanation, error) {
	if err := validateExplain(principal, &request); err != nil {
		return Explanation{}, err
	}
	if access.Anchors(principal.Kind()) && request.To.PluginID != principal.Plugin() && !h.approved(principal, &request.To) {
		return Explanation{}, historyForbidden()
	}
	c, ends, err := h.openEnds(ctx, OperationExplain, principal, &request.From, &request.To, anchoring(OperationExplain, principal, &request.From, opts))
	if err != nil {
		return Explanation{}, err
	}
	if c.anchored != nil && cmp.Or(request.Hops, DefaultExplainHops) > anchoredHops {
		return Explanation{}, Invalid("A chain from the resource of a page that is another plugin's crosses one relationship: it is explained against what it is linked to directly.")
	}
	reason, pending, err := c.unreadEnds(ctx, &request, ends)
	if err != nil {
		return Explanation{}, err
	}
	if reason != "" {
		return c.unexplained(reason, pending)
	}
	query := graphhistory.PathQuery{
		From: ends[0].ref, To: ends[1].ref, Direction: graphhistory.PathAny, At: graphhistory.Instant(request.At), MaxHops: cmp.Or(request.Hops, DefaultExplainHops),
		Relationships: nil, Links: false, Weak: false, Allow: c.allow(),
	}
	out, err := h.reader.Path(ctx, query)
	if errors.Is(err, graphhistory.ErrNotFound) {
		// The history says it of a resource the list leaves out as it says it of one it never recorded, and so does the answer.
		return c.unexplained(ExplainOutOfReach, nil)
	}
	if err = c.walkError(ctx, err, out.Truncation, out.Coverage); err != nil {
		return Explanation{}, err
	}
	if c.anchored != nil {
		var visible []graphhistory.Population
		if end := query.To; end != c.anchored.Root {
			visible = []graphhistory.Population{{Environment: end.Environment, Type: end.Type, Scope: end.Scope}}
		}
		c.restrictCoverage(&out.Coverage, visible, request.At)
		out.Truncation = graphhistory.Cut()
	}
	if out.Found && len(out.Nodes) > 0 {
		if staleIncarnation(request.From.Reference, out.Nodes[0].Incarnation) || staleIncarnation(request.To.Reference, out.Nodes[len(out.Nodes)-1].Incarnation) {
			return Explanation{}, notFound()
		}
	} else if !out.Found {
		// An unsuccessful search returns neither endpoint. Check named incarnations at that same
		// snapshot: a replacement may have lost the relationship altogether.
		for i, target := range [...]*Target{&request.From, &request.To} {
			if err = h.checkRoot(ctx, ends[i].ref, target.Reference, query.Allow, query.At, out.Settled); err != nil {
				return Explanation{}, c.words(ctx, err)
			}
		}
	}
	path, err := c.pathOf(ctx, &query, out)
	if err != nil {
		return Explanation{}, err
	}
	explained := Explanation{Page: path.Page, Related: path.Found, Reason: "", Nodes: path.Nodes, Edges: path.Edges}
	if !path.Found {
		explained.Reason = ExplainUnrelated
		if out.Coverage.Partial || out.Coverage.BeforeHistoryStart {
			explained.Reason = ExplainNotRecorded
		}
	}
	return explained, nil
}

// validateExplain checks what an explanation asks before the host is asked about it.
func validateExplain(principal invocation.Principal, request *ExplainRequest) error {
	if access.Anchors(principal.Kind()) && request.From.PluginID != principal.Plugin() && request.To.PluginID == principal.Plugin() {
		if err := ValidateTarget(request.From, TargetResource); err != nil {
			return err
		}
		if err := ValidateTarget(request.To, TargetResource); err != nil {
			return err
		}
	} else if err := ValidateEnds(request.From, request.To); err != nil {
		return err
	}
	if err := validateInstant(request.At); err != nil {
		return err
	}
	if request.Hops < 0 || request.Hops > MaxPathHops {
		return Invalid(fmt.Sprintf("A chain crosses at most %d relationships.", MaxPathHops))
	}
	return nil
}

// unreadEnds says what to answer when the call cannot read one of the two resources. A resource of a type or a scope that the connection does not read, and one that the history never
// recorded, are out of reach, which is one answer; a type that the connection reads and is not reading just now is not recorded; and a connection that is not open, or that the caller may not
// read, is refused as it is for every read. Out of reach comes before not recorded, so that the answer does not depend on which of the two resources is which. The populations it returns
// are those of the types that are not read just now, as the request names them.
func (c *call) unreadEnds(ctx context.Context, request *ExplainRequest, ends [2]pathEnd) (ExplainReason, []Population, error) {
	var reason ExplainReason
	var pending []Population
	for i, target := range [...]*Target{&request.From, &request.To} {
		switch ends[i].why {
		case access.Reads:
		case access.Unlisted, access.NeverRecorded:
			return ExplainOutOfReach, nil, nil
		case access.NotObserved:
			reason = ExplainNotRecorded
			population := Population{Connection: target.Route.Connection, Type: target.Reference.Address.Type, Scope: ""}
			if !containsPopulation(pending, population) {
				pending = append(pending, population)
			}
		case access.NotConnected, access.NotPermitted, access.Capped:
			return "", nil, c.refusal(ctx, ends[i].why)
		}
	}
	return reason, pending, nil
}

func containsPopulation(populations []Population, population Population) bool {
	for i := range populations {
		if populations[i] == population {
			return true
		}
	}
	return false
}

// unexplained is the answer that no relationship was looked for in. Its page says what the reach says and nothing the history knows: the same page whatever the reason a resource is
// not read, so that nothing of what lies beyond the caller's reach can be told from it. A reason that names populations says that they were not observed.
func (c *call) unexplained(reason ExplainReason, unobserved []Population) (Explanation, error) {
	coverage, err := c.coverageOf(graphhistory.Coverage{Partial: false, Unobserved: nil, UnobservedTotal: 0, HistoryStart: "", BeforeHistoryStart: false, Dangling: nil})
	if err != nil {
		return Explanation{}, err
	}
	if len(unobserved) > 0 {
		coverage.Partial, coverage.Unobserved, coverage.UnobservedTotal = true, unobserved, len(unobserved)
	}
	page := Page{Next: "", Coverage: coverage, Truncation: truncationOf(graphhistory.Cut()), Settled: ""}
	return Explanation{Page: page, Related: false, Reason: reason, Nodes: []Node{}, Edges: []Edge{}}, nil
}

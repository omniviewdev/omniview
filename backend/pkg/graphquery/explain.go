package graphquery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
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
	// Links says which of the links that keys make the chain crosses, besides the relationships that resources declare, as [PathRequest.Links] says it of a path: strong ones when it is empty, none for
	// [LinksOff], and the weak ones as well for [LinksAll]. A call that follows them tells, in [Explanation.Keys], what the keys of the two resources say, and a window or the host may name the second
	// resource in another connection that it may read and that bears keys.
	Links LinkMode `json:"links,omitempty"`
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
	// Keys is what the keys of the two resources say, for a call that follows links: the keys that joined the links of the chain, and, when the two are not related and the read is of now, why no key
	// links them (see [KeyReason]). It is left out for every other call, and for two resources of which the caller may not read both.
	Keys []KeyReason `json:"keys,omitempty"`
}

// Explain says whether two resources are related as of an instant, or now, and how: the shortest chain of the relationships that resources declared that crosses at most the hops that
// were asked for, in either direction, with the origin, the relationship, the sense and the interval of each relationship. When they are not related it says why: that one of the two is
// out of the caller's reach or was never recorded, which is one answer; that the history cannot say, because a population the answer rests on was not observed then; or that both were
// observed and are not related within the hops. A resource the caller may not read changes nothing in the answer: it is never a link of a chain, and it is told as a resource that was
// never recorded. Only a plugin UI explaining its page anchor against its own plugin, and a window or the host that follows links, can name a second connection.
//
// A call that follows links (see [ExplainRequest.Links]) crosses the links that the history joins from the keys of recorded resources, as [Hub.Path] does, and says what the keys of the two resources
// say: the key, the rule and its strength for each link of the chain, and, for two resources that are not related, whether a key is missing on one end, no reference of one holds a value that the other holds,
// a kind of key that both hold has no rule, or the index does not know the keys of a type yet. A resource that is live only is out of reach to this read, as it is to every read of the history.
func (h *Hub) Explain(ctx context.Context, principal invocation.Principal, request ExplainRequest, opts ...Option) (Explanation, error) {
	if err := h.validateExplain(principal, &request); err != nil {
		return Explanation{}, err
	}
	if access.Anchors(principal.Kind()) && request.To.PluginID != principal.Plugin() && !h.approved(principal, &request.To) {
		return Explanation{}, historyForbidden()
	}
	c, ends, err := h.openEnds(ctx, OperationExplain, principal, &request.From, &request.To, request.Links, nil, anchoring(OperationExplain, principal, &request.From, opts))
	live, err := c.useLive(request.At, err)
	if err != nil {
		return Explanation{}, err
	}
	if live {
		return c.liveExplain(ctx, &request)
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
		Relationships: nil, Links: c.link != nil, Weak: c.link.weak(), Allow: c.allow(),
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
	path, err := c.pathOf(ctx, &query, out, &request.From, &request.To)
	if err != nil {
		return Explanation{}, err
	}
	explained := Explanation{Page: path.Page, Related: path.Found, Reason: "", Nodes: path.Nodes, Edges: path.Edges, Keys: nil}
	if c.link != nil {
		explained.Keys = c.explainKeys(&request, &path)
	}
	if !path.Found {
		explained.Reason = ExplainUnrelated
		if out.Coverage.Partial || out.Coverage.BeforeHistoryStart {
			explained.Reason = ExplainNotRecorded
		}
	}
	return explained, nil
}

// validateExplain checks what an explanation asks before the host is asked about it.
func (h *Hub) validateExplain(principal invocation.Principal, request *ExplainRequest) error {
	if !request.Links.Valid() {
		return Invalid("An explanation follows links in the mode off, strong or all.")
	}
	if access.Anchors(principal.Kind()) && request.From.PluginID != principal.Plugin() && request.To.PluginID == principal.Plugin() {
		if err := ValidateTarget(request.From, TargetResource); err != nil {
			return err
		}
		if err := ValidateTarget(request.To, TargetResource); err != nil {
			return err
		}
	} else if err := h.validateEndsOf(principal, request.From, request.To, request.Links, nil); err != nil {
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

// explainKeys says what the keys of the two resources of an explanation that follows links say: the key, the rule and its strength of each link of the chain, and, for two resources that are not related
// by a read of now, why no key links them. Both resources are ones the caller may read, so it says nothing of what lies outside the reach, and it reads the live key index, which holds what is now: a read of
// another instant says what the chain says and no more.
func (c *call) explainKeys(request *ExplainRequest, path *Path) []KeyReason {
	var reasons []KeyReason
	for i := range path.Edges {
		if via := path.Edges[i].Via; path.Edges[i].Origin == OriginKeys && via != nil {
			reasons = append(reasons, KeyReason{Reason: KeyReasonMatched, End: "", Kind: via.Kind, Rule: via.Rule, Strength: via.Strength, Value: via.Value})
		}
	}
	if path.Found || request.At != "" {
		return reasons
	}
	var held [2][]links.Key
	ready := true
	for i, target := range [...]*Target{&request.From, &request.To} {
		end, address := KeyEndFrom, &target.Reference.Address
		if i == 1 {
			end = KeyEndTo
		}
		connection := access.Key{Plugin: target.PluginID, Connection: target.Route.Connection}
		switch {
		case !slices.ContainsFunc(c.link.indexed[connection], func(state links.TypeState) bool { return state.Type == address.Type }):
			reasons, ready = append(reasons, reasonOf(KeyReasonNoKey, end, "")), false
		case !c.link.current(connection, address.Type):
			reasons, ready = append(reasons, reasonOf(KeyReasonCold, end, "")), false
		default:
			resource := links.Resource{Plugin: target.PluginID, Connection: target.Route.Connection, Type: address.Type, Scope: access.ScopeKey(address.Scope), Name: address.ID}
			if held[i], _ = c.link.src.Keys(resource, nil); len(held[i]) == 0 {
				reasons, ready = append(reasons, reasonOf(KeyReasonNoKey, end, "")), false
			}
		}
	}
	if !ready {
		return reasons
	}
	return append(reasons, c.link.unmatched(held)...)
}

// unmatched says why the keys of two resources, which both hold some, do not link them: a value of a kind that both hold that no rule in force joins, or no reference of one that holds a value that the
// other holds.
func (l *linkCall) unmatched(held [2][]links.Key) []KeyReason {
	slices.SortFunc(held[0], compareKeys)
	slices.SortFunc(held[1], compareKeys)
	if reasons, shared := l.unruled(held); shared {
		return reasons
	}
	var reasons []KeyReason
	for i, keys := range held {
		for _, key := range keys {
			if reason := reasonOf(KeyReasonNoMatch, [...]KeyEnd{KeyEndFrom, KeyEndTo}[i], key.Kind); key.Relationship != "" && l.joins(key.Kind, key.Relationship) && !slices.Contains(reasons, reason) {
				reasons = append(reasons, reason)
			}
		}
	}
	if len(reasons) == 0 {
		reasons = append(reasons, reasonOf(KeyReasonNoMatch, "", ""))
	}
	return reasons
}

// unruled says which kinds of the values that both resources hold no rule that the read follows joins, and whether they hold any value in common at all.
func (l *linkCall) unruled(held [2][]links.Key) ([]KeyReason, bool) {
	var reasons []KeyReason
	shared := false
	for _, a := range held[0] {
		for _, b := range held[1] {
			if a.Kind != b.Kind || a.Digest != b.Digest || a.Relationship != "" && b.Relationship != "" {
				continue
			}
			shared = true
			if reason := reasonOf(KeyReasonNoRule, "", a.Kind); !l.joins(a.Kind, a.Relationship+b.Relationship) && !slices.Contains(reasons, reason) {
				reasons = append(reasons, reason)
			}
		}
	}
	return reasons, shared
}

// reasonOf is a reason that names no rule, no strength and no value.
func reasonOf(reason KeyReasonKind, end KeyEnd, kind string) KeyReason {
	return KeyReason{Reason: reason, End: end, Kind: kind, Rule: "", Strength: "", Value: ""}
}

// joins says whether a rule that the read follows joins the keys of a kind: a rule of holders when the keys are held, and a rule of references of the relationship when one refers.
func (l *linkCall) joins(kind, relationship string) bool {
	return slices.ContainsFunc(l.rules.byKind[kind], func(rule *graphhistory.KeyLinkRule) bool {
		if relationship == "" {
			return rule.Join == graphhistory.JoinHolders
		}
		return rule.Join == graphhistory.JoinReference && rule.Relationship == relationship
	})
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

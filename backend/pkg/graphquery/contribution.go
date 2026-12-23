package graphquery

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
)

// What a contributor to a page is linked to is its own read, and not a walk of the graph cut down afterwards. It is a join of the keys that the index holds of the subject of the page with the
// keys of the resources that the contributor asks about: its own, in its own connections, of the types and relationships that the asks name. Nothing is bounded before that restriction, so that
// what a verdict says does not change with a resource the contributor does not ask about: not with how many others share a value, nor with another ask of the same read.
//
// The index holds what the open connections list now, of the types that declare keys, recorded or not, so the join reads no history: a link that only a declaration of one connection makes is
// no part of a contribution.

const (
	// MaxAsks is the most selections one contribution's read answers. Their types together are held to [MaxCountTypes].
	MaxAsks = 32
	// MaxAskID is the most bytes of the identifier of an ask.
	MaxAskID = 8 << 10
)

// LinkedAsk is one selection of the links of a page's subject that a contributor asks about: one offer or one condition of its bindings.
type LinkedAsk struct {
	ID string `json:"id"`
	// Kinds are types of the contributor's own plugin.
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
	// LinkedUnknown is the answer while something that could hold a link is not listed.
	LinkedUnknown LinkedVerdict = "unknown"
)

// AskAnswer is the answer to one ask: the verdict, and the first matches. As in a [LinkedRoot], Edges[i] is the one of Nodes[i], and its ends are positions: 0 is the subject.
type AskAnswer struct {
	ID        string        `json:"id"`
	Linked    LinkedVerdict `json:"linked"`
	Nodes     []Node        `json:"nodes"`
	Edges     []Edge        `json:"edges"`
	Truncated bool          `json:"truncated"`
	// Coverage names what of the ask is not listed yet.
	Coverage Coverage `json:"coverage"`
	// Refused names a type of the ask that the contributor's plugin does not have.
	Refused string `json:"refused,omitempty"`
}

// Contribution is the answer to a [ContributionRequest], one entry for each ask, in the order of the request.
type Contribution struct {
	// Unrecorded says that nothing can be said of the subject: nothing of it is recorded or listed. Every ask is then unknown.
	Unrecorded bool        `json:"unrecorded,omitempty"`
	Asks       []AskAnswer `json:"asks"`
}

// Contributed answers what a contributor asks of the subject of a page, which the person's own window reads for it. Each row carries the handle that opens it for the contributor.
//
// The subject is read once: its identity and its keys are looked at again after the join, and an answer of a subject that changed meanwhile is made again once, and then says that nothing is
// known. A subject that is not there, or is not the incarnation the page names, fails the call.
func (h *Hub) Contributed(ctx context.Context, principal, contributor invocation.Principal, subject Target, request ContributionRequest) (Contribution, error) {
	if err := validateAsks(&request); err != nil {
		return Contribution{}, err
	}
	if subject.Reference == nil || contributor.Kind() != invocation.KindPluginUI || contributor.Plugin() == "" {
		return Contribution{}, Invalid("A contribution reads from the one resource it names as its subject.")
	}
	answer := unknownContribution(&request)
	for range 2 {
		err := h.present(ctx, principal, subject)
		if ReadReasonOf(err) == ReadNotRecorded {
			answer.Unrecorded = true
			return answer, nil
		}
		if err != nil || !h.asksForLinks(ctx, principal, LinksStrong) {
			return answer, err
		}
		of := h.subjectKeys(subject)
		joined, err := h.joinContribution(ctx, contributor, &of, &request)
		if err != nil {
			return Contribution{}, err
		}
		if err = h.present(ctx, principal, subject); err != nil {
			return Contribution{}, err
		}
		if again := h.subjectKeys(subject); again.equal(&of) {
			return joined, nil
		}
	}
	return answer, ctx.Err()
}

// Confirm says whether an answer may still go out: the subject is there as it was named, and every far end of it is still listed and still read by the window and by the contributor.
func (h *Hub) Confirm(ctx context.Context, principal, contributor invocation.Principal, subject Target, answer *Contribution) (bool, error) {
	if answer.Unrecorded {
		return true, nil
	}
	if err := h.present(ctx, principal, subject); err != nil {
		return false, err
	}
	for i := range answer.Asks {
		for k := range answer.Asks[i].Nodes {
			node := &answer.Asks[i].Nodes[k].Resource
			address := &node.Reference.Address
			far := links.Resource{Plugin: node.PluginID, Connection: node.Route.Connection, Type: address.Type, Scope: access.ScopeKey(address.Scope), Name: address.ID}
			if _, held := h.links.Keys(far, nil); !held {
				return false, ctx.Err()
			}
			if _, readable := h.endOf(ctx, contributor, far); !readable {
				return false, ctx.Err()
			}
		}
	}
	return true, ctx.Err()
}

// Withdrawn is the answer that says nothing of any ask, for one that could not be confirmed.
func Withdrawn(request ContributionRequest) Contribution { return unknownContribution(&request) }

func unknownContribution(request *ContributionRequest) Contribution {
	answer := Contribution{Unrecorded: false, Asks: make([]AskAnswer, len(request.Asks))}
	for i := range request.Asks {
		var coverage Coverage
		coverage.Partial, coverage.Unobserved, coverage.Skipped = true, []Population{}, []Skipped{}
		answer.Asks[i] = AskAnswer{ID: request.Asks[i].ID, Linked: LinkedUnknown, Nodes: []Node{}, Edges: []Edge{}, Truncated: false, Coverage: coverage, Refused: ""}
	}
	return answer
}

func validateAsks(request *ContributionRequest) error {
	if len(request.Asks) == 0 || len(request.Asks) > MaxAsks {
		return Invalid(fmt.Sprintf("A contribution asks from one to %d things of its subject.", MaxAsks))
	}
	var all []string
	ids := make(map[string]bool, len(request.Asks))
	for i := range request.Asks {
		ask := &request.Asks[i]
		if ask.ID == "" || len(ask.ID) > MaxAskID || ids[ask.ID] || len(ask.Kinds) == 0 || slices.ContainsFunc(ask.Kinds, func(kind string) bool { return kind == "" || !ValidText(kind) }) {
			return Invalid("Each ask of a contribution has an identifier of its own and names a type.")
		}
		ids[ask.ID] = true
		all = append(all, ask.Kinds...)
		if err := validateWalk(0, 0, ask.Relationships); err != nil {
			return err
		}
	}
	if len(slices.Compact(slices.Sorted(slices.Values(all)))) > MaxCountTypes {
		return Invalid(fmt.Sprintf("The asks of a contribution name at most %d types together.", MaxCountTypes))
	}
	return nil
}

// present reads the subject as the window reads it: it fails when the subject is not there, or is not the incarnation that is named, recorded or live.
func (h *Hub) present(ctx context.Context, principal invocation.Principal, subject Target) error {
	answer, err := h.Linked(ctx, principal, LinkedRequest{
		Target: subject, Roots: nil, omitted: 0, At: "", Types: []string{subject.Reference.Address.Type}, Relationships: nil, Attributes: nil, PerRoot: 1, Links: LinksOff,
	})
	if err == nil && (len(answer.Roots) != 1 || !answer.Roots[0].Found) {
		return notFound()
	}
	return err
}

// subjectKeys is what the index holds of the subject at one time.
type subjectKeys struct {
	self links.Resource
	keys []links.Key
	// known says that the keys are all that the subject carries: its type is listed, or the host says that the type declares none.
	known bool
}

func (s *subjectKeys) equal(other *subjectKeys) bool {
	return s.known == other.known && slices.Equal(s.keys, other.keys)
}

func (h *Hub) subjectKeys(subject Target) subjectKeys {
	address := &subject.Reference.Address
	of := subjectKeys{
		self: links.Resource{Plugin: subject.PluginID, Connection: subject.Route.Connection, Type: address.Type, Scope: access.ScopeKey(address.Scope), Name: address.ID},
		keys: nil, known: false,
	}
	of.keys, _ = h.links.Keys(of.self, nil)
	slices.SortFunc(of.keys, compareKeys)
	of.known = slices.ContainsFunc(h.links.States(nil), func(state links.TypeState) bool {
		return state.Plugin == of.self.Plugin && state.Connection == of.self.Connection && state.Type == of.self.Type && state.Phase == links.Indexed
	})
	// A type that declares no key is in no index, and what is known of it is that nothing is linked to it.
	if declared, planned := h.declares(of.self.Plugin, of.self.Connection, of.self.Type); planned && !declared && len(of.keys) == 0 {
		of.known = true
	}
	return of
}

// declares says whether a type of a connection declares keys, and then whether the host has planned the connection, without which it cannot say.
func (h *Hub) declares(plugin, connection, typ string) (bool, bool) {
	for _, one := range h.links.Bearing() {
		if one.Plugin == plugin && one.Connection == connection {
			return slices.Contains(one.Types, typ), one.Planned
		}
	}
	return false, false
}

// keyedBy is a resource that a key joins to the subject, by a rule.
type keyedBy struct {
	rule *graphhistory.KeyLinkRule
	key  links.Key
	as   role
}

// joinEnds joins the keys of the subject with the index, and keeps the resources that wanted accepts, with every rule that joins each. Nothing is bounded here.
func (h *Hub) joinEnds(of *subjectKeys, rules []graphhistory.KeyLinkRule, wanted func(links.Resource) bool) map[links.Resource][]keyedBy {
	ends := make(map[links.Resource][]keyedBy)
	var hits []links.Hit
	for _, key := range of.keys {
		for i := range rules {
			rule := &rules[i]
			as, relationship, joins := joinsAs(rule, key)
			if !joins {
				continue
			}
			hits = h.links.Lookup(key.Digest, hits[:0])
			for _, hit := range hits {
				if hit.Relationship == relationship && hit.Resource != of.self && wanted(hit.Resource) && h.agreesAsPair(of, rule, hit.Resource) {
					ends[hit.Resource] = append(ends[hit.Resource], keyedBy{rule: rule, key: key, as: as})
				}
			}
		}
	}
	return ends
}

// joinsAs says what a key of the subject is to a rule, and under which relationship the far ends it joins carry the value.
func joinsAs(rule *graphhistory.KeyLinkRule, key links.Key) (role, string, bool) {
	switch {
	case rule.Kind != key.Kind:
	case rule.Join != graphhistory.JoinReference:
		return rolePeer, "", key.Relationship == ""
	case key.Relationship == rule.Relationship:
		return roleRefers, "", true
	case key.Relationship == "":
		return roleHeld, rule.Relationship, true
	}
	return rolePeer, "", false
}

// agreesAsPair holds the far end of a rule of two kinds to the second of them.
func (h *Hub) agreesAsPair(of *subjectKeys, rule *graphhistory.KeyLinkRule, far links.Resource) bool {
	if rule.Join != graphhistory.JoinPair {
		return true
	}
	keys, _ := h.links.Keys(far, nil)
	return sharesHeld(of.keys, keys, rule.With)
}

// endOf names a resource of the index for the contributor: the window reads it, and so does the contributor.
func (h *Hub) endOf(ctx context.Context, contributor invocation.Principal, far links.Resource) (Resource, bool) {
	var none Resource
	request, admitted := invocation.FromContext(ctx)
	if !admitted || !h.policy.Permits(contributor, access.Key{Plugin: far.Plugin, Connection: far.Connection}) || !request.PermitsConnection(ctx, far.Plugin, far.Connection) {
		return none, false
	}
	route, reference, ok := holderReference(far)
	if !ok {
		return none, false
	}
	provider, authority, bound := h.links.Binding(ctx, far.Plugin, far.Connection, far.Type)
	if !bound {
		return none, false
	}
	reference.Address.Provider, reference.Address.Authority = provider, authority
	location := access.Location{PluginID: far.Plugin, Route: route, Reference: reference}
	if h.admit(ctx, OperationLinked, location) != nil {
		return none, false
	}
	named, err := namedResource(location)
	return named, err == nil
}

// ownTypes is what the index has of the types of the contributor's plugin: those that declare keys in a connection that the contributor reads, and the states of those.
type ownTypes struct {
	states   []links.TypeState
	bearing  []KeyBearing
	unlisted []Indexing
	// unplanned are the connections of which the host cannot yet say which types declare keys.
	unplanned []Skipped
	// catalog holds the types that a connection of the contributor declares keys for or is observed to have, and known says that one said its types.
	catalog map[string]bool
	known   bool
}

func (h *Hub) ownTypesOf(ctx context.Context, contributor invocation.Principal) (ownTypes, error) {
	out := ownTypes{states: nil, bearing: nil, unlisted: nil, unplanned: nil, catalog: make(map[string]bool), known: false}
	request, admitted := invocation.FromContext(ctx)
	reads := func(plugin, connection string) bool {
		return admitted && plugin == contributor.Plugin() && h.policy.Permits(contributor, access.Key{Plugin: plugin, Connection: connection}) && request.PermitsConnection(ctx, plugin, connection)
	}
	reach, err := h.policy.Reach(ctx, contributor, nil)
	if err != nil {
		return out, err
	}
	for _, state := range h.links.States(nil) {
		if reads(state.Plugin, state.Connection) {
			out.states, out.catalog[state.Type] = append(out.states, state), true
		}
	}
	for _, one := range h.links.Bearing() {
		if !reads(one.Plugin, one.Connection) {
			continue
		}
		if !one.Planned {
			out.unplanned = append(out.unplanned, Skipped{Plugin: one.Plugin, Connection: one.Connection, Reason: SkipNotObserved})
			continue
		}
		out.bearing = append(out.bearing, one)
		for _, typ := range one.Types {
			out.catalog[typ] = true
		}
	}
	for _, connection := range reach.Connections() {
		if connection.Plugin != contributor.Plugin() || connection.Reason != access.Reads {
			continue
		}
		out.known = true
		for _, one := range reach.Allow() {
			out.catalog[one.Type] = true
		}
	}
	return out, nil
}

// pending names what of the types of an ask the index does not have whole in a connection that the contributor reads.
func (l *ownTypes) pending(kinds []string) []Indexing {
	var out []Indexing
	for _, one := range l.bearing {
		for _, kind := range kinds {
			if !slices.Contains(one.Types, kind) {
				continue
			}
			i := slices.IndexFunc(l.states, func(state links.TypeState) bool {
				return state.Plugin == one.Plugin && state.Connection == one.Connection && state.Type == kind
			})
			switch {
			case i < 0:
				out = append(out, Indexing{Plugin: one.Plugin, Connection: one.Connection, Type: kind, State: IndexCold, Polled: false, Stale: false, ListedAt: "", Dropped: 0})
			case l.states[i].Phase != links.Indexed || !l.states[i].Whole:
				out = append(out, Indexing{
					Plugin: one.Plugin, Connection: one.Connection, Type: kind, State: indexStateOf(l.states[i].Phase), Polled: l.states[i].Polled, Stale: false,
					ListedAt: instantOf(l.states[i].ListedAt), Dropped: 0,
				})
			}
		}
	}
	return out
}

func (h *Hub) joinContribution(ctx context.Context, contributor invocation.Principal, of *subjectKeys, request *ContributionRequest) (Contribution, error) {
	answer := unknownContribution(request)
	have, err := h.ownTypesOf(ctx, contributor)
	if err != nil {
		return answer, err
	}
	key := h.handleKey(contributor, true)
	if key == nil {
		return answer, notFound()
	}
	var kinds []string
	for i := range request.Asks {
		kinds = append(kinds, request.Asks[i].Kinds...)
	}
	ends := h.joinEnds(of, strongFirst(h.links.Rules()), func(far links.Resource) bool {
		return far.Plugin == contributor.Plugin() && slices.Contains(kinds, far.Type) && slices.ContainsFunc(have.states, func(state links.TypeState) bool {
			return state.Connection == far.Connection && state.Type == far.Type && state.Phase == links.Indexed
		})
	})
	join := askJoin{
		hub: h, contributor: contributor, key: key, of: of, have: &have, ends: ends, found: slices.SortedFunc(maps.Keys(ends), compareResources), admitted: make(map[links.Resource]Resource),
		probable: request.Links == LinksAll,
	}
	for i := range request.Asks {
		if err = join.answer(ctx, &request.Asks[i], &answer.Asks[i]); err != nil {
			return answer, err
		}
	}
	return answer, ctx.Err()
}

func strongFirst(rules []graphhistory.KeyLinkRule) []graphhistory.KeyLinkRule {
	ordered := slices.Clone(rules)
	slices.SortFunc(ordered, func(a, b graphhistory.KeyLinkRule) int {
		// A strong rule stands for an end before a weak one.
		return cmp.Or(compareBool(a.Strength == graphhistory.KeyWeak, b.Strength == graphhistory.KeyWeak), cmp.Compare(a.Name, b.Name))
	})
	return ordered
}

// askJoin is what one join of a subject's keys found, from which each ask is answered.
type askJoin struct {
	hub         *Hub
	contributor invocation.Principal
	key         *handleKey
	of          *subjectKeys
	have        *ownTypes
	ends        map[links.Resource][]keyedBy
	found       []links.Resource
	admitted    map[links.Resource]Resource
	probable    bool
}

func (j *askJoin) answer(ctx context.Context, ask *LinkedAsk, out *AskAnswer) error {
	if j.have.known {
		if n := slices.IndexFunc(ask.Kinds, func(kind string) bool { return !j.have.catalog[kind] }); n >= 0 {
			out.Linked, out.Refused = LinkedNo, ask.Kinds[n]
			return nil
		}
	}
	for _, far := range j.found {
		by, asked := j.ruleOf(ask, far)
		if !asked {
			continue
		}
		named, err := j.end(ctx, far)
		if err != nil {
			return err
		}
		if named.Reference == nil {
			continue
		}
		if len(out.Nodes) == DefaultLinkedPerRoot {
			out.Truncated = true
			break
		}
		out.Nodes = append(out.Nodes, Node{Resource: named, Depth: 1, State: NodeLive, Unresolved: false, Stub: nil, Attributes: nil, Findings: nil})
		out.Edges = append(out.Edges, askEdge(len(out.Nodes), j.of.self, far, by))
	}
	out.Coverage.Indexing = j.have.pending(ask.Kinds)
	out.Coverage.Skipped = append(out.Coverage.Skipped, j.have.unplanned...)
	out.Coverage.Partial = !j.of.known || len(out.Coverage.Indexing) > 0 || len(j.have.unplanned) > 0
	switch {
	case len(out.Nodes) > 0:
		out.Linked = LinkedYes
	case out.Coverage.Partial:
		out.Linked = LinkedUnknown
	default:
		out.Linked = LinkedNo
	}
	return nil
}

// ruleOf is the first rule by which an end answers an ask, if it does.
func (j *askJoin) ruleOf(ask *LinkedAsk, far links.Resource) (*keyedBy, bool) {
	if !slices.Contains(ask.Kinds, far.Type) {
		return nil, false
	}
	n := slices.IndexFunc(j.ends[far], func(one keyedBy) bool {
		return (len(ask.Relationships) == 0 || slices.Contains(ask.Relationships, one.rule.Relationship)) && (one.rule.Strength != graphhistory.KeyWeak || ask.Weak && j.probable)
	})
	if n < 0 {
		return nil, false
	}
	return &j.ends[far][n], true
}

// end names an end and seals its handle, once for all the asks; one that is not read is the zero resource.
func (j *askJoin) end(ctx context.Context, far links.Resource) (Resource, error) {
	if named, known := j.admitted[far]; known {
		return named, nil
	}
	named, readable := j.hub.endOf(ctx, j.contributor, far)
	if readable {
		handle, err := j.key.seal(&Target{PluginID: named.PluginID, Route: named.Route, Reference: named.Reference, page: nil}, false)
		if err != nil {
			return Resource{}, err
		}
		named.Handle = handle
	}
	j.admitted[far] = named
	return named, nil
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

// askEdge is the link of the subject, at the position 0, with the end at a position, in the sense of the rule that joins them. The index holds digests alone and no time: the value is not said and
// the link has no interval.
func askEdge(position int, self, far links.Resource, by *keyedBy) Edge {
	held, target := 0, position
	if by.as == roleHeld || by.as == rolePeer && compareResources(far, self) < 0 {
		held, target = position, 0
	}
	sense, _ := edgeSense(by.rule.Sense)
	source, end := edgeEnds(sense, held, target)
	return Edge{
		Source: source, Target: end, Type: by.rule.Relationship, Label: "", Sense: sense, Origin: OriginKeys,
		Via:      &Via{Kind: by.rule.Kind, Value: "", Rule: by.rule.Name, Strength: string(by.rule.Strength), With: nil},
		Conflict: false, Attributes: nil, From: "", To: "",
	}
}

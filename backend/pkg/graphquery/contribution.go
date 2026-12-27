package graphquery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a contributor to a page is linked to is its own read, and not a walk of the graph cut down afterwards. It is a join of the keys that the index holds of the subject of the page with the
// keys of the resources that the contributor asks about, of the types and relationships that the asks name: its own, in its own connections; or those of the page's plugin that it is lent, in the
// page's connection alone. Nothing is bounded before that restriction, so that what a verdict says does not change with a resource the contributor does not ask about: not with how many others
// share a value, nor with another ask of the same read.
//
// The index holds what the open connections list now, of the types that declare keys, recorded or not, so the join of keys reads no history. What the page's plugin declares between its own
// types is read besides, for an ask of those (see contribution_declared.go).
//
// Every end is held to the reach of the call, as the far end of a link of a window's read is: the index keeps the keys of what a connection listed once, which says nothing of whether it is
// still read.

const (
	// MaxAsks is the most selections one contribution's read answers. Their types together are held to [MaxCountTypes].
	MaxAsks = 32
	// MaxAskID is the most bytes of the identifier of an ask.
	MaxAskID = 8 << 10
)

// LinkedAsk is one selection of the links of a page's subject that a contributor asks about: one offer or one condition of its bindings.
type LinkedAsk struct {
	ID string `json:"id"`
	// Of is the plugin of the page's connection, for an ask of types that it lends. Empty asks of the contributor's own.
	Of string `json:"of,omitempty"`
	// Kinds are types of the plugin that Of names, or of the contributor's own.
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
	// NotLent names the types of an ask of another plugin that are not shared with the contributor. The rows and the
	// verdict are of the others.
	NotLent []string `json:"notLent,omitempty"`
}

// Contribution is the answer to a [ContributionRequest], one entry for each ask, in the order of the request.
type Contribution struct {
	// Unrecorded says that nothing can be said of the subject: nothing of it is recorded or listed, or no resource history is recorded (the person's choice, or a build that has none) and nothing declared links it. No ask is then known to
	// be linked.
	Unrecorded bool        `json:"unrecorded,omitempty"`
	Asks       []AskAnswer `json:"asks"`
	// rests is what the answer was joined from; nil for an answer that rests on nothing of the index.
	rests *answerSet
}

// Contributed answers what a contributor asks of the subject of a page, which the person's own window reads for it. Each row carries the handle that opens it for the contributor.
//
// The caller publishes the answer only after [Hub.Readmit] has asked the far checks again and then [Hub.Stands] says that the answer still says what the index says. A subject that is not
// there, or is not the incarnation the page names, recorded, live or in the index, fails the call.
func (h *Hub) Contributed(ctx context.Context, principal, contributor invocation.Principal, subject Target, request ContributionRequest) (Contribution, error) {
	if err := validateAsks(&request); err != nil {
		return Contribution{}, err
	}
	if subject.Reference == nil || contributor.Kind() != invocation.KindPluginUI || contributor.Plugin() == "" {
		return Contribution{}, Invalid("A contribution reads from the one resource it names as its subject.")
	}
	answer := unknownContribution(&request)
	var kinds []string
	for i := range request.Asks {
		if request.Asks[i].Of == "" {
			kinds = append(kinds, request.Asks[i].Kinds...)
		}
	}
	rests := &answerSet{
		request: request, kinds: kinds, of: h.subjectKeys(subject), lent: nil, states: nil,
		have: ownTypes{states: nil, bearing: nil, unlisted: nil, unplanned: nil, catalog: nil, known: false}, admitted: nil, declared: nil, unfollowed: false,
	}
	rests.lent = h.lendings(ctx, contributor, rests)
	rests.states = h.statesOf(contributor, rests)
	declarations := make(LiveDeclarations)
	err := h.present(ctx, principal, subject, declarations)
	if ReadReasonOf(err) == ReadNotRecorded {
		answer.Unrecorded = true
		return answer, nil
	}
	if err != nil {
		return answer, err
	}
	if named := incarnationOf(subject.Reference); named != "" && rests.of.incarnation != "" && named != rests.of.incarnation {
		return answer, notFound()
	}
	// Links are read by the person's own window.
	if h.links == nil || !h.linkCaller(ctx, principal) {
		return answer, nil
	}
	if rests.declared, err = h.declaredOf(ctx, principal, contributor, subject, rests, declarations); err != nil {
		return answer, err
	}
	// With the history off no key is followed, as the window follows none: what is declared is still read.
	if rests.unfollowed = !h.asksForLinks(ctx, principal, LinksStrong); rests.unfollowed {
		rests.unfollow(&rests.of)
	}
	answer, err = h.joinContribution(ctx, contributor, rests)
	answer.rests = rests
	// With no key followed and nothing declared, nothing is known of the subject, which is said of the answer. What is not lent is said even so, ask by ask. What is on its way or was not read may
	// be linked, and then it is not said.
	answer.Unrecorded = err == nil && rests.unfollowed && !rests.declaredUnread() && !slices.ContainsFunc(answer.Asks, func(one AskAnswer) bool {
		return len(one.Nodes) > 0 || len(one.NotLent) > 0 || len(one.Coverage.Indexing) > 0
	})
	return answer, err
}

// answerSet is what an answer was joined from, kept for [Hub.Stands]: what was asked, the subject as the index held it, what was lent, the listing of the asked types and of the subject's, the
// types of the contributor's plugin, and what the host said of each far end it was asked about.
type answerSet struct {
	request ContributionRequest
	// kinds are the types that the asks name of the contributor's own plugin.
	kinds []string
	of    subjectKeys
	// lent says of each type that an ask names of the page's plugin whether the contributor is lent it, in the page's connection.
	lent     map[string]access.Lending
	states   []heldState
	have     ownTypes
	admitted map[links.Resource]namedEnd
	// declared is what the declared relationships of the subject gave each ask, by its identifier, and unfollowed says that no key is followed beside them.
	declared   map[string]*declaredEnds
	unfollowed bool
}

// declaredUnread says that a declared read of an ask could not be made.
func (s *answerSet) declaredUnread() bool {
	for _, declared := range s.declared {
		if declared.unread {
			return true
		}
	}
	return false
}

// unfollow takes from what the index holds of the subject what an answer that follows no key may not rest on: nothing is then joined by one, and nothing is known to be without.
func (s *answerSet) unfollow(of *subjectKeys) {
	of.keys, of.known = nil, false
}

// heldState is what an answer read of the listing of a type.
type heldState struct {
	plugin, connection, typ string
	phase                   links.Phase
	whole                   bool
	dropped                 int
}

// page is the connection that the subject of a page is of, the one connection that lends to a contributor.
func (s *answerSet) page() access.Key {
	return access.Key{Plugin: s.of.self.Plugin, Connection: s.of.self.Connection}
}

// lendings asks, for a linked row, what the contributor is lent now of the types that the asks name of the page's plugin. An ask that names another plugin is lent nothing and is not asked.
func (h *Hub) lendings(ctx context.Context, contributor invocation.Principal, set *answerSet) map[string]access.Lending {
	page := set.page()
	var kinds []string
	for i := range set.request.Asks {
		if ask := &set.request.Asks[i]; ask.Of == page.Plugin {
			for _, kind := range ask.Kinds {
				if !slices.Contains(kinds, kind) {
					kinds = append(kinds, kind)
				}
			}
		}
	}
	if len(kinds) == 0 {
		return nil
	}
	lent := make(map[string]access.Lending, len(kinds))
	for i, lending := range h.policy.MayReadEach(ctx, contributor, page, "get", kinds) {
		lent[kinds[i]] = lending
	}
	return lent
}

// lends says whether a resource is of a type that is lent, in the connection that lends. It is one more way to a far end than the rule of the contributor's UI, for a linked row and its handle
// ([Hub.OpenPageHandle]) alone: a view's own reads are still held to its own plugin by the policy's Permits, the page's admission (`PluginGraphService.admitPage`), the window's refusal of
// another plugin's name (`namesAnother`) and `useBinding`'s opened handle. A view reads a lent type by one more way of its own: a binding that names `of`, which the data plane asks
// [access.Policy.MayRead] about before it opens a view and before it tells one (`resource.lentRead`).
func lends(lent map[string]access.Lending, page access.Key, far links.Resource) bool {
	return far.Plugin == page.Plugin && far.Connection == page.Connection && lent[far.Type].State == access.Lent
}

// statesOf reads the states that an answer set of a contributor rests on.
func (h *Hub) statesOf(contributor invocation.Principal, set *answerSet) []heldState {
	var held []heldState
	page := set.page()
	for _, one := range h.links.States(nil) {
		own := one.Plugin == contributor.Plugin() && slices.Contains(set.kinds, one.Type) && h.policy.Permits(contributor, access.Key{Plugin: one.Plugin, Connection: one.Connection})
		self := one.Plugin == page.Plugin && one.Connection == page.Connection && one.Type == set.of.self.Type
		if own || self || lends(set.lent, page, links.Resource{Plugin: one.Plugin, Connection: one.Connection, Type: one.Type, Scope: "", Name: ""}) {
			held = append(held, heldState{plugin: one.Plugin, connection: one.Connection, typ: one.Type, phase: one.Phase, whole: one.Whole, dropped: one.Dropped})
		}
	}
	slices.SortFunc(held, func(a, b heldState) int {
		return cmp.Or(cmp.Compare(a.plugin, b.plugin), cmp.Compare(a.connection, b.connection), cmp.Compare(a.typ, b.typ))
	})
	return held
}

// Stands says whether an answer still says what the index says: what is lent is asked again, every value of the subject is looked up again, and the rows, the cut mark and the verdict of each ask
// are compared with what the answer shows. What the index holds besides, however much of it changed, does not matter. It reads the index and what the policy lends, which the host answers from
// what it holds, and admits nothing, so that the caller can look last, after every check of the host. An end that the host was not asked about and that would show is a difference.
func (h *Hub) Stands(ctx context.Context, contributor invocation.Principal, answer *Contribution) bool {
	set := answer.rests
	if set == nil {
		return true
	}
	of := h.keysOfSubject(set.of.self)
	if set.unfollowed {
		set.unfollow(&of)
	}
	if of.incarnation != set.of.incarnation || !maps.Equal(set.lent, h.lendings(ctx, contributor, set)) || !slices.Equal(set.states, h.statesOf(contributor, set)) {
		return false
	}
	join, moved := h.joinAsks(contributor, set, &of)
	if moved {
		return false
	}
	now := unknownContribution(&set.request)
	for i := range set.request.Asks {
		if join.answer(ctx, &set.request.Asks[i], &now.Asks[i]) != nil || !reflect.DeepEqual(shown(answer.Asks[i]), shown(now.Asks[i])) {
			return false
		}
	}
	return true
}

// shown is an answer to an ask without its handles, which are sealed anew each time.
func shown(answer AskAnswer) AskAnswer {
	answer.Nodes = slices.Clone(answer.Nodes)
	for i := range answer.Nodes {
		answer.Nodes[i].Resource.Handle = ""
	}
	return answer
}

// contributorKeys are the connections of the contributor's plugin that the index or the plan knows and that the contributor reads, each once.
func (h *Hub) contributorKeys(contributor invocation.Principal) []access.Key {
	var keys []access.Key
	add := func(plugin, connection string) {
		key := access.Key{Plugin: plugin, Connection: connection}
		if plugin == contributor.Plugin() && h.policy.Permits(contributor, key) && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	for _, state := range h.links.States(nil) {
		add(state.Plugin, state.Connection)
	}
	for _, one := range h.links.Bearing() {
		add(one.Plugin, one.Connection)
	}
	return keys
}

// Readmit asks the checks of the far ends again: it says whether every far end of an answer is still read by the window and by the contributor, or lent to it, as the incarnation that its handle
// names.
func (h *Hub) Readmit(ctx context.Context, contributor invocation.Principal, answer *Contribution) (bool, error) {
	if answer.rests == nil {
		return true, nil
	}
	page := answer.rests.page()
	ends, err := h.endsFor(ctx, contributor, page, h.lendings(ctx, contributor, answer.rests))
	if err != nil {
		return false, err
	}
	for i := range answer.Asks {
		for k := range answer.Asks[i].Nodes {
			node := &answer.Asks[i].Nodes[k].Resource
			if answer.Asks[i].Edges[k].Origin != OriginKeys {
				if !ends.referenced(ctx, node) {
					return false, ctx.Err()
				}
				continue
			}
			address := &node.Reference.Address
			far := links.Resource{Plugin: node.PluginID, Connection: node.Route.Connection, Type: address.Type, Scope: access.ScopeKey(address.Scope), Name: address.ID}
			if _, state := ends.of(ctx, far, incarnationOf(node.Reference)); state != endRead {
				return false, ctx.Err()
			}
		}
	}
	return true, ctx.Err()
}

func incarnationOf(reference *resourcev2.ResourceReference) string {
	if reference == nil || reference.Incarnation == nil {
		return ""
	}
	return *reference.Incarnation
}

// Withdrawn is the answer that says nothing of any ask, for one that could not be confirmed.
func Withdrawn(request ContributionRequest) Contribution { return unknownContribution(&request) }

func unknownContribution(request *ContributionRequest) Contribution {
	answer := Contribution{Unrecorded: false, Asks: make([]AskAnswer, len(request.Asks)), rests: nil}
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
		if ask.ID == "" || len(ask.ID) > MaxAskID || ids[ask.ID] || !ValidText(ask.Of) || len(ask.Kinds) == 0 || slices.ContainsFunc(ask.Kinds, func(kind string) bool { return kind == "" || !ValidText(kind) }) {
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
func (h *Hub) present(ctx context.Context, principal invocation.Principal, subject Target, declarations LiveDeclarations) error {
	answer, err := h.Linked(ctx, principal, LinkedRequest{
		Target: subject, Roots: nil, omitted: 0, exact: nil, declarations: declarations, At: "", Types: []string{subject.Reference.Address.Type}, Relationships: nil, Attributes: nil, PerRoot: 1,
		Links: LinksOff,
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
	// incarnation is of the subject's entry, empty when the index does not hold it or was told none.
	incarnation string
	// known says that the keys are all that the subject carries: its type is listed, or the host says that the type declares none.
	known bool
}

func (h *Hub) subjectKeys(subject Target) subjectKeys {
	address := &subject.Reference.Address
	return h.keysOfSubject(links.Resource{Plugin: subject.PluginID, Connection: subject.Route.Connection, Type: address.Type, Scope: access.ScopeKey(address.Scope), Name: address.ID})
}

func (h *Hub) keysOfSubject(self links.Resource) subjectKeys {
	of := subjectKeys{self: self, keys: nil, incarnation: "", known: false}
	entry, held := h.links.Entry(of.self, nil)
	of.keys, of.incarnation = entry.Keys, entry.Incarnation
	slices.SortFunc(of.keys, compareKeys)
	// A subject that is in the index has its keys. One that is not has none when its type is listed whole, or declares none.
	of.known = held || slices.ContainsFunc(h.links.States(nil), func(state links.TypeState) bool {
		return state.Plugin == of.self.Plugin && state.Connection == of.self.Connection && state.Type == of.self.Type && listedAll(&state)
	})
	if declared, planned := h.declares(of.self.Plugin, of.self.Connection, of.self.Type); planned && !declared {
		of.known = true
	}
	return of
}

// listedAll says that the index holds every resource of a type: a list of it ended, whole, and the index left none out.
func listedAll(state *links.TypeState) bool {
	return state.Phase == links.Indexed && state.Whole && state.Dropped == 0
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

// joinedEnd is a resource that keys join to the subject, as its entry said it.
type joinedEnd struct {
	incarnation string
	by          []keyedBy
}

// joinEnds joins the keys of the subject with the index, and keeps the resources that wanted accepts, with every rule that joins each. A join is made of the entry of the far end as it was
// read. It reports that something moved when an entry no longer carries the value that it was found by. Nothing is bounded here.
func (h *Hub) joinEnds(of *subjectKeys, rules []graphhistory.KeyLinkRule, wanted func(links.Resource) bool) (map[links.Resource]*joinedEnd, bool) {
	join := endJoin{hub: h, of: of, read: make(map[links.Resource]links.Entry), ends: make(map[links.Resource]*joinedEnd), moved: false}
	var hits []links.Hit
	for _, key := range of.keys {
		for i := range rules {
			as, relationship, joins := joinsAs(&rules[i], key)
			if !joins {
				continue
			}
			hits = h.links.Lookup(key.Digest, hits[:0])
			for _, hit := range hits {
				if hit.Relationship == relationship && hit.Resource != of.self && wanted(hit.Resource) {
					join.take(hit.Resource, relationship, keyedBy{rule: &rules[i], key: key, as: as})
				}
			}
		}
	}
	return join.ends, join.moved
}

// endJoin gathers the ends of one join, reading the entry of each far end once.
type endJoin struct {
	hub   *Hub
	of    *subjectKeys
	read  map[links.Resource]links.Entry
	ends  map[links.Resource]*joinedEnd
	moved bool
}

// take keeps a far end that a key led to by a rule, if its entry carries what the rule joins.
func (j *endJoin) take(far links.Resource, relationship string, by keyedBy) {
	entry, known := j.read[far]
	if !known {
		entry, _ = j.hub.links.Entry(far, nil)
		j.read[far] = entry
	}
	if !slices.ContainsFunc(entry.Keys, func(one links.Key) bool { return one.Digest == by.key.Digest && one.Relationship == relationship }) {
		j.moved = true
		return
	}
	// A rule of two kinds also takes a value of the second.
	if by.rule.Join == graphhistory.JoinPair && !sharesHeld(j.of.keys, entry.Keys, by.rule.With) {
		return
	}
	if j.ends[far] == nil {
		j.ends[far] = &joinedEnd{incarnation: entry.Incarnation, by: nil}
	}
	j.ends[far].by = append(j.ends[far].by, by)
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

// farEnds names the resources of the index for a contributor: the window reads them, and so does the contributor.
type farEnds struct {
	hub         *Hub
	contributor invocation.Principal
	request     invocation.Request
	reach       access.Reach
	states      []links.TypeState
	// page is the connection of the page's subject, and lent what the contributor is lent of it.
	page access.Key
	lent map[string]access.Lending
}

// endsFor computes what the window reaches of the connections of the contributor's plugin, and of the page's when something of it is lent, as a read that follows links does (see
// [call.reachLinked]).
func (h *Hub) endsFor(ctx context.Context, contributor invocation.Principal, page access.Key, lent map[string]access.Lending) (*farEnds, error) {
	request, admitted := invocation.FromContext(ctx)
	if !admitted {
		return nil, kindForbidden()
	}
	ends := &farEnds{hub: h, contributor: contributor, request: request, reach: access.Reach{}, states: h.links.States(nil), page: page, lent: lent}
	live := func(key access.Key) bool {
		return slices.ContainsFunc(ends.states, func(state links.TypeState) bool {
			if state.Plugin != key.Plugin || state.Connection != key.Connection {
				return false
			}
			_, listed := h.links.LiveScopes(key.Plugin, key.Connection, state.Type)
			return listed
		})
	}
	keys := h.contributorKeys(contributor)
	for _, one := range lent {
		if one.State == access.Lent && !slices.Contains(keys, page) {
			// First, so that the bound on connections never cuts the one that the page is of.
			keys = slices.Insert(keys, 0, page)
		}
	}
	reach, err := h.policy.LinkWalk().Extend(ctx, request, access.Reach{}, keys, h.gate.Enabled, live, nil)
	if err != nil {
		return nil, h.Words(ctx, OperationLinked, err)
	}
	ends.reach = reach
	return ends, nil
}

// endState says whether an end that a key leads to is read, and why not.
type endState int

const (
	endRead endState = iota
	// endRefused is an end that a rule keeps from the call: it is no row, and nothing is told of it.
	endRefused
	// endUnread is an end that cannot be read now, by the state of its connection or of its type: what is linked is then not wholly known.
	endUnread
)

// of names a resource of the index as the incarnation that the index holds of it, and as none while it holds none. It is read when its type is listed now and the reach covers it: a
// population that is recorded by its scope, and one that is followed for its keys alone by a current listing of its scope.
func (e *farEnds) of(ctx context.Context, far links.Resource, incarnation string) (Resource, endState) {
	var none Resource
	h := e.hub
	if !lends(e.lent, e.page, far) && !h.policy.Permits(e.contributor, access.Key{Plugin: far.Plugin, Connection: far.Connection}) || !e.request.PermitsConnection(ctx, far.Plugin, far.Connection) {
		return none, endRefused
	}
	if !slices.ContainsFunc(e.states, func(state links.TypeState) bool {
		return state.Plugin == far.Plugin && state.Connection == far.Connection && state.Type == far.Type && state.Phase == links.Indexed
	}) {
		return none, endUnread
	}
	route, reference, ok := holderReference(far)
	if !ok {
		return none, endRefused
	}
	switch _, why := e.reach.Ref(far.Plugin, route, reference); why {
	case access.Reads:
	case access.NeverRecorded:
		scopes, listed := h.links.LiveScopes(far.Plugin, far.Connection, far.Type)
		if !listed {
			return none, endUnread
		}
		if !slices.Contains(scopes, "") && !slices.Contains(scopes, far.Scope) {
			return none, endRefused
		}
	case access.NotPermitted, access.Unlisted:
		return none, endRefused
	case access.NotConnected, access.NotObserved, access.Capped:
		return none, endUnread
	}
	provider, authority, bound := h.links.Binding(ctx, far.Plugin, far.Connection, far.Type)
	if !bound {
		return none, endUnread
	}
	reference.Address.Provider, reference.Address.Authority = provider, authority
	if incarnation != "" {
		reference.Incarnation = &incarnation
	}
	location := access.Location{PluginID: far.Plugin, Route: route, Reference: reference}
	if h.admit(ctx, OperationLinked, location) != nil {
		return none, endRefused
	}
	named, err := namedResource(location)
	if err != nil {
		return none, endUnread
	}
	return named, endRead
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

// listingOf is what the index has of the types of some connections: those that declare keys, their states, and the connections that the host cannot say that of yet.
func (h *Hub) listingOf(states []links.TypeState, of []access.Key) ownTypes {
	out := ownTypes{states: nil, bearing: nil, unlisted: nil, unplanned: nil, catalog: nil, known: false}
	for _, state := range states {
		if slices.Contains(of, access.Key{Plugin: state.Plugin, Connection: state.Connection}) {
			out.states = append(out.states, state)
		}
	}
	for _, one := range h.links.Bearing() {
		if !slices.Contains(of, access.Key{Plugin: one.Plugin, Connection: one.Connection}) {
			continue
		}
		if !one.Planned {
			out.unplanned = append(out.unplanned, Skipped{Plugin: one.Plugin, Connection: one.Connection, Reason: SkipNotObserved})
			continue
		}
		out.bearing = append(out.bearing, one)
	}
	return out
}

// ownTypesOf reads the types of the contributor's plugin. The catalogue says which types the plugin has only when it is whole: a connection that the contributor reads has said what it
// observes and waits for, and none is left that the host has not planned.
func (h *Hub) ownTypesOf(ends *farEnds, kinds []string) ownTypes {
	own := h.contributorKeys(ends.contributor)
	out := h.listingOf(ends.states, own)
	out.catalog = make(map[string]bool)
	for _, state := range out.states {
		out.catalog[state.Type] = true
	}
	for _, one := range out.bearing {
		for _, typ := range slices.Concat(one.Types, one.LeftOut) {
			out.catalog[typ] = true
		}
	}
	for _, connection := range ends.reach.Connections() {
		if connection.Plugin != ends.contributor.Plugin() {
			continue
		}
		out.known = out.known || connection.Reason == access.Reads
		for _, waited := range connection.Unobserved {
			out.catalog[waited.Type] = true
		}
	}
	for _, kind := range kinds {
		if slices.ContainsFunc(own, func(key access.Key) bool { return ends.reach.Observes(key, kind) }) {
			out.catalog[kind] = true
		}
	}
	out.known = out.known && len(out.unplanned) == 0
	return out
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
			case !listedAll(&l.states[i]):
				out = append(out, Indexing{
					Plugin: one.Plugin, Connection: one.Connection, Type: kind, State: indexStateOf(l.states[i].Phase), Polled: l.states[i].Polled, Stale: false,
					ListedAt: instantOf(l.states[i].ListedAt), Dropped: l.states[i].Dropped,
				})
			}
		}
	}
	return out
}

// joinAsks is the join of a subject's keys with the index as it is now, from which the asks of a set are answered; it reports that something moved during it (see [Hub.joinEnds]). The asks of
// the contributor's own types and those of lent ones are joined apart, so that what is lent is answered the same whatever the contributor's own connections hold.
func (h *Hub) joinAsks(contributor invocation.Principal, set *answerSet, of *subjectKeys) (askJoin, bool) {
	join := askJoin{
		reached: nil, key: nil, of: of, have: &set.have, own: joinedEnds{ends: nil, found: nil}, lentEnds: joinedEnds{ends: nil, found: nil},
		page: set.page(), lent: set.lent, listed: ownTypes{states: nil, bearing: nil, unlisted: nil, unplanned: nil, catalog: nil, known: false},
		admitted: set.admitted, probable: set.request.Links == LinksAll, declared: set.declared, unfollowed: set.unfollowed,
	}
	// The rules of the subject's connection and of what is asked about, never of every plugin (see [LinkSource.RulesFor]).
	ends := func(of *subjectKeys, connections []access.Key, wanted func(links.Resource) bool) (joinedEnds, bool) {
		found, moved := h.joinEnds(of, strongFirst(h.links.RulesFor(connections)), wanted)
		return joinedEnds{ends: found, found: slices.SortedFunc(maps.Keys(found), compareResources)}, moved
	}
	var movedOwn, movedLent bool
	if len(set.kinds) > 0 {
		join.own, movedOwn = ends(of, append(h.contributorKeys(contributor), join.page), func(far links.Resource) bool {
			return far.Plugin == contributor.Plugin() && slices.Contains(set.kinds, far.Type)
		})
	}
	if len(set.lent) > 0 {
		if !set.unfollowed {
			join.listed = h.listingOf(h.links.States(nil), []access.Key{join.page})
		}
		join.lentEnds, movedLent = ends(of, []access.Key{join.page}, func(far links.Resource) bool { return lends(set.lent, join.page, far) })
	}
	return join, movedOwn || movedLent
}

func (h *Hub) joinContribution(ctx context.Context, contributor invocation.Principal, set *answerSet) (Contribution, error) {
	answer := unknownContribution(&set.request)
	reached, err := h.endsFor(ctx, contributor, set.page(), set.lent)
	if err != nil {
		return answer, err
	}
	key := h.handleKey(contributor, true)
	if key == nil {
		return answer, notFound()
	}
	set.have, set.admitted = h.ownTypesOf(reached, set.kinds), make(map[links.Resource]namedEnd)
	if set.unfollowed {
		// Keys that are not followed leave nothing out that will come: no type is said to be still listed, and no connection skipped.
		set.have.bearing, set.have.unplanned = nil, nil
	}
	// What moved during this join is found by the last comparison, which looks every value up again.
	join, _ := h.joinAsks(contributor, set, &set.of)
	join.reached, join.key = reached, key
	for i := range set.request.Asks {
		if err = join.answer(ctx, &set.request.Asks[i], &answer.Asks[i]); err != nil {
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

// joinedEnds is what one join found: the ends, and their resources in order.
type joinedEnds struct {
	ends  map[links.Resource]*joinedEnd
	found []links.Resource
}

// askJoin is what the joins of a subject's keys found, from which each ask is answered.
type askJoin struct {
	// reached asks the host of an end that was not asked about yet; nil when the join repeats another and asks nothing.
	reached *farEnds
	key     *handleKey
	of      *subjectKeys
	have    *ownTypes
	// own are the ends of the contributor's own types, and lentEnds those of what it is lent of the page's connection, whose listing is listed.
	own        joinedEnds
	lentEnds   joinedEnds
	page       access.Key
	lent       map[string]access.Lending
	listed     ownTypes
	admitted   map[links.Resource]namedEnd
	probable   bool
	declared   map[string]*declaredEnds
	unfollowed bool
}

func (j *askJoin) answer(ctx context.Context, ask *LinkedAsk, out *AskAnswer) error {
	if ask.Of != "" {
		return j.answerLent(ctx, ask, out)
	}
	if j.have.known {
		if n := slices.IndexFunc(ask.Kinds, func(kind string) bool { return !j.have.catalog[kind] }); n >= 0 {
			out.Linked, out.Refused, out.Coverage.Partial = LinkedNo, ask.Kinds[n], false
			return nil
		}
	}
	declared := j.declared[ask.ID]
	unread, err := j.rows(ctx, ask, j.own, declared, out)
	if err != nil {
		return err
	}
	out.Coverage.Indexing = j.have.pending(ask.Kinds)
	out.Coverage.Skipped = append(out.Coverage.Skipped, j.have.unplanned...)
	out.Coverage.Partial = unread || !j.of.known || len(out.Coverage.Indexing) > 0 || len(j.have.unplanned) > 0
	out.Coverage.HistoryOff = j.unfollowed
	declared.cover(j.page.Plugin, j.page.Connection, out)
	out.Linked = verdictOf(out)
	return nil
}

// answerLent answers an ask of types of another plugin. A plugin that is not the page's lends nothing here, and the answer is that of a type that is not shared: it does not say that the plugin
// is there. No connection is named in it.
func (j *askJoin) answerLent(ctx context.Context, ask *LinkedAsk, out *AskAnswer) error {
	var lent []string
	unknown := false
	for _, kind := range ask.Kinds {
		var lending access.Lending
		if ask.Of == j.page.Plugin {
			lending = j.lent[kind]
		}
		switch lending.State {
		case access.Lent:
			lent = append(lent, kind)
		case access.LendingUnknown:
			// A type whose marks are not known just now is on its way, so that a card keeps the rows it shows of it.
			unknown = true
			out.Coverage.Indexing = append(out.Coverage.Indexing, Indexing{
				Plugin: j.page.Plugin, Connection: "", Type: kind, State: IndexCold, Polled: false, Stale: false, ListedAt: "", Dropped: 0,
			})
		case access.LendingRefused, "":
			// The empty state is that of an ask of another plugin than the page's, which nothing was asked of.
			out.NotLent = append(out.NotLent, kind)
		}
	}
	out.Coverage.Partial = unknown
	if len(lent) > 0 {
		declared := j.declared[ask.ID]
		unread, err := j.rows(ctx, &LinkedAsk{ID: ask.ID, Of: ask.Of, Kinds: lent, Relationships: ask.Relationships, Weak: ask.Weak}, j.lentEnds, declared, out)
		if err != nil {
			return err
		}
		for _, pending := range j.listed.pending(lent) {
			pending.Connection = ""
			out.Coverage.Indexing = append(out.Coverage.Indexing, pending)
		}
		for _, skipped := range j.listed.unplanned {
			skipped.Connection = ""
			out.Coverage.Skipped = append(out.Coverage.Skipped, skipped)
		}
		out.Coverage.Partial = unknown || unread || !j.of.known || len(out.Coverage.Indexing) > 0 || len(out.Coverage.Skipped) > 0
		out.Coverage.HistoryOff = j.unfollowed
		declared.cover(j.page.Plugin, "", out)
	}
	out.Linked = verdictOf(out)
	return nil
}

func verdictOf(answer *AskAnswer) LinkedVerdict {
	switch {
	case len(answer.Nodes) > 0:
		return LinkedYes
	case answer.Coverage.Partial:
		return LinkedUnknown
	}
	return LinkedNo
}

// rows adds the first matches of an ask among the ends of a join and those that declared relationships give it, and reports that an end of it cannot be read now. An end that both give is one row,
// the declared one.
func (j *askJoin) rows(ctx context.Context, ask *LinkedAsk, of joinedEnds, declared *declaredEnds, out *AskAnswer) (bool, error) {
	unread := false
	for _, far := range declared.beside(of.found) {
		resource, edge, state, err := j.row(ctx, ask, of, declared, far)
		if err != nil {
			return false, err
		}
		if state != endRead {
			unread = unread || state == endUnread
			continue
		}
		if len(out.Nodes) == DefaultLinkedPerRoot {
			out.Truncated = true
			break
		}
		position := len(out.Nodes) + 1
		edge.Source, edge.Target = edge.Source*position, edge.Target*position
		out.Nodes = append(out.Nodes, Node{Resource: resource, Depth: depthOfFar(&edge), State: NodeLive, Unresolved: false, Stub: nil, Attributes: nil, Findings: nil})
		out.Edges = append(out.Edges, edge)
	}
	return unread, nil
}

// row names what joins one resource to the subject for an ask: the declared relationship where one does, and else a key. The ends of its edge are the positions 0 for the subject and 1 for the
// resource. One that the ask does not take is answered as one that is refused.
func (j *askJoin) row(ctx context.Context, ask *LinkedAsk, of joinedEnds, declared *declaredEnds, far links.Resource) (Resource, Edge, endState, error) {
	var none Resource
	var noEdge Edge
	if declared != nil {
		if end, named := declared.ends[far]; named {
			resource := end.resource
			// The join that only compares answers seals nothing: a handle is no part of what it compares.
			if j.key == nil {
				return resource, end.edge, endRead, nil
			}
			handle, err := j.key.seal(&Target{PluginID: resource.PluginID, Route: resource.Route, Reference: resource.Reference, page: nil}, false)
			resource.Handle = handle
			return resource, end.edge, endRead, err
		}
	}
	by, asked := j.ruleOf(ask, far.Type, of.ends[far])
	if !asked {
		return none, noEdge, endRefused, nil
	}
	end, err := j.end(ctx, far, of.ends[far].incarnation)
	if err != nil || end.state != endRead {
		return none, noEdge, end.state, err
	}
	return end.resource, askEdge(1, j.of.self, far, by), endRead, nil
}

// ruleOf is the rule by which an end answers an ask, if it does: a strong one where one does, whichever of the keys each joins by, and else the first weak one.
func (j *askJoin) ruleOf(ask *LinkedAsk, typ string, end *joinedEnd) (*keyedBy, bool) {
	if !slices.Contains(ask.Kinds, typ) {
		return nil, false
	}
	var probable *keyedBy
	for i := range end.by {
		one := &end.by[i]
		if len(ask.Relationships) > 0 && !slices.Contains(ask.Relationships, one.rule.Relationship) {
			continue
		}
		if one.rule.Strength != graphhistory.KeyWeak {
			return one, true
		}
		if probable == nil && ask.Weak && j.probable {
			probable = one
		}
	}
	return probable, probable != nil
}

// namedEnd is an end as it was named for a join.
type namedEnd struct {
	resource Resource
	state    endState
}

// errNotAsked is that of an end which the host was not asked about, in a join that asks nothing.
var errNotAsked = errors.New("the host was not asked about this end")

// end names an end and seals its handle, once for all the asks.
func (j *askJoin) end(ctx context.Context, far links.Resource, incarnation string) (namedEnd, error) {
	named, known := j.admitted[far]
	if known {
		return named.under(incarnation), nil
	}
	if j.reached == nil {
		return named, errNotAsked
	}
	named.resource, named.state = j.reached.of(ctx, far, incarnation)
	if named.state == endRead {
		handle, err := j.key.seal(&Target{PluginID: named.resource.PluginID, Route: named.resource.Route, Reference: named.resource.Reference, page: nil}, false)
		if err != nil {
			return named, err
		}
		named.resource.Handle = handle
	}
	j.admitted[far] = named
	return named, nil
}

// under is an end as the incarnation that the index holds of it now.
func (n namedEnd) under(incarnation string) namedEnd {
	if n.state != endRead || incarnationOf(n.resource.Reference) == incarnation {
		return n
	}
	reference := *n.resource.Reference
	reference.Incarnation = nil
	if incarnation != "" {
		reference.Incarnation = &incarnation
	}
	n.resource.Reference = &reference
	return n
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

// depthOfFar is [Node.Depth] of the resource at the other end of the subject's edge (position zero): behind it when the edge reads to the subject. An edge that reads both ways counts as ahead.
func depthOfFar(edge *Edge) int {
	if edge.Sense != SenseSymmetric && edge.Target == 0 {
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

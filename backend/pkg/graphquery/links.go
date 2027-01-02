package graphquery

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the hub does with links, in one place.
//
// The history joins the keys of the resources it records, when it reads, by the rules in force (see [graphhistory.KeyLinkRule]); a resource that is only live, which no history holds, has its
// keys in the host's live key index, and a link of a pair that has such an end is made here, from the index and, for the host's own nodes, from what the host lists of them. A pair that both ends of are recorded is the history's: the hub never makes it, so
// that a pair is one link and never two, and a type that is recorded from now on turns the pair over to the history without a second link.
//
// Reach comes before everything. A resource the caller may not read is not a link, a count, a cut, a mark that more exist or a place in an order: the hub filters what the index says by the
// reach of the call before it orders, caps or counts anything. The one thing that is told of it is a stub, which the host asks the history for ([graphhistory.NeighbourhoodQuery.Beyond]) and
// makes from the live index only for the callers that a person is at (a window of the host and the host itself): a plugin, an agent and an automation are never told that anything is there.
// A stub holds the plugin and the type of the far end and nothing else.

// LinkSource is what the hub joins the live ends of keys through, which the host gives it: its live key index, the rules that join keys now, and what the host knows of the connections the
// index holds. It answers for every connection that is open, whoever asks: what a caller may read is decided by the reach of the call, which the hub applies to every answer before it returns
// one, and it never tells a caller what the source holds of a connection the caller may not read.
type LinkSource interface {
	// Reader is the live key index: the keys a resource carries, the resources that carry a key and what the index knows of each type. Its answers are digests of values, never values.
	links.Reader
	// Follows says whether the host reads the keys of any connection: false for a build without a history, which holds no index of them.
	Follows() bool
	// Rules lists the rules that join keys that are in force now, in the order the history was given them. A hub that follows links reads them for each call.
	Rules() []graphhistory.KeyLinkRule
	// RulesFor lists the rules that the declarations of the given connections alone make, and the keys that those connections have configured. Whether a rule is in force depends on everything that holds
	// its kind, so an answer to a plugin is joined by these: by [LinkSource.Rules] it would say what other plugins hold.
	RulesFor(of []access.Key) []graphhistory.KeyLinkRule
	// Sensitive says whether the values of a kind are stored as a keyed hash and never told to a window.
	Sensitive(kind string) bool
	// Kinds merges only the declarations of the given connections, sorted by name. The rules used for joins remain global.
	Kinds(allowed []access.Key) []KeyKind
	// Declared says, of each of the given connections that is open, what every type of its catalog declares that can link it. It is of the plan the host made from the catalog, and asks no plugin.
	Declared(allowed []access.Key) []ConnectionDeclarations
	// Binding says what the host names the resources of a type of a connection by: the provider and the authority their addresses carry. It reports false for a connection that is not open
	// or a type that the host does not follow.
	Binding(ctx context.Context, plugin, connection, typ string) (provider, authority string, ok bool)
	// LiveOnly says that a type of a connection is followed for its keys alone, so that the index is all that the host holds of it. The index holds no resource of a scope that the connection does
	// not list, and what it holds of a type goes when the plugin refuses the type.
	LiveOnly(plugin, connection, typ string) bool
	// HistoryHolds says whether these are the rules in force and the history has accepted them, so that it joins the pairs that it records by them.
	HistoryHolds(rules []graphhistory.KeyLinkRule) bool
	// Bearing says, of each connection that is open, which of its types declare keys, whether or not the index holds any of them yet: what is not listed here as bearing can be linked by no
	// key.
	Bearing() []KeyBearing
	// ListsEverywhere says that a connection follows a type in every scope, so that a whole list of it holds every resource of the type that the connection has.
	ListsEverywhere(plugin, connection, typ string) bool
	// LeavesOut says that a value of a kind may have been left out of the keys of a resource of a connection that holds the kind, so that a lookup that finds nothing does not mean that nothing holds
	// the value. A value that names nothing is not one of them.
	LeavesOut(plugin, connection, kind string) bool
	// HostNodes lists the nodes that the host records of itself and that carry keys, in no order. They are in the history and not in the index: the hub joins them with the ends that are live only,
	// once the reach of the call says that the caller reads them.
	HostNodes() []hostgraph.Node
	// Indexing says what the index knows of the keys of one connection: each type that bears keys with how far it is listed, and what the host left out of the keys it read. When person is
	// true, a person reads, and the host lists again, once and without waiting, the polled types of the connection that the index holds older than its bound; it never lists on a timer.
	// It checks no reach of its own: the hub calls it for the connections the caller may read.
	Indexing(plugin, connection string, person bool) LinkIndexing
}

// hasRules says whether the call follows links and a rule is in force to join them by.
func (l *linkCall) hasRules() bool { return l != nil && len(l.rules.byName) > 0 }

// KeyBearing is what the host says of the types of one open connection that declare keys (see [LinkSource.Bearing]).
type KeyBearing struct {
	Plugin     string
	Connection string
	// Planned is false while the host has not made the plan of what it follows of the connection, or the catalog it made it from is out of date: which of its types bear keys is then not known.
	Planned bool
	// Types are the types of the plan that declare keys, those that the plan left out among them.
	Types []string
	// LeftOut are the types that the plan has reason to record and leaves out, whether or not they declare keys: the history holds no relationship that one of them is an end of.
	LeftOut []string
}

// LinkIndexing is what the host says of the keys of one connection (see [LinkSource.Indexing]).
type LinkIndexing struct {
	// Types are the types of the connection that bear keys, sorted by type, each with how far the index knows it.
	Types []links.TypeState
	// Left is what the host left out of the keys of the resources of the connection, sorted by kind and reason: it holds no value.
	Left []KeyLeft
}

// KeyLeft says that values of a kind were left out of the keys of a connection's resources, and why: the reasons are the words of [KeysLeft].
type KeyLeft struct {
	Kind   string
	Reason string
	Count  int
}

// linkRules is the rules in force that a read follows, as the read holds them: by name, and by each kind that a key takes part in a rule through. A rule that is weak is held only when the
// read asks for weak links, so that a weak link in an answer to one that did not is the history's fault.
type linkRules struct {
	byName map[string]*graphhistory.KeyLinkRule
	byKind map[string][]*graphhistory.KeyLinkRule
}

// followed says whether a read in a mode, over the relationships it names, crosses the links of a rule: a weak rule only in the mode that follows weak links, and, when the read names
// relationships, the rules of those alone. The rules a watch follows are decided by it as the rules of a read are.
func followed(rule *graphhistory.KeyLinkRule, mode LinkMode, relationships []string) bool {
	if rule.Strength == graphhistory.KeyWeak && mode != LinksAll {
		return false
	}
	return len(relationships) == 0 || slices.Contains(relationships, rule.Relationship)
}

func newLinkRules(rules []graphhistory.KeyLinkRule, mode LinkMode, relationships []string) *linkRules {
	held := &linkRules{byName: make(map[string]*graphhistory.KeyLinkRule, len(rules)), byKind: make(map[string][]*graphhistory.KeyLinkRule)}
	for i := range rules {
		rule := &rules[i]
		if !followed(rule, mode, relationships) {
			continue
		}
		held.byName[rule.Name] = rule
		held.byKind[rule.Kind] = append(held.byKind[rule.Kind], rule)
		if rule.Join == graphhistory.JoinPair {
			held.byKind[rule.With] = append(held.byKind[rule.With], rule)
		}
	}
	return held
}

// check holds a link that the history says keys made to the rule it names: the rule must be one that the read follows, and the link must be what the rule says of the links it makes. What
// the history returns that the rules do not allow is its fault, and fails the call.
func (r *linkRules) check(link *graphhistory.Link) (*graphhistory.KeyLinkRule, error) {
	via := link.Via
	rule := r.byName[via.Rule]
	if rule == nil || via.Kind != rule.Kind || via.Strength != rule.Strength || link.Relationship != rule.Relationship || link.Sense != rule.Sense ||
		(rule.Join == graphhistory.JoinPair) != (via.With != nil) || (via.With != nil && via.With.Kind != rule.With) || (link.Conflict && rule.Join != graphhistory.JoinHolders) {
		return nil, resourcev2.NewError("INTERNAL", "Graph history returned a link that no rule in force makes.")
	}
	return rule, nil
}

// linkCall is what a read that follows links keeps for the call: the rules, the source, the connections the call added to reach the far ends of links, and what it asked the host once.
type linkCall struct {
	rules *linkRules
	src   LinkSource
	mode  LinkMode
	// stubs says that the caller is told of a resource it may not read that a link reaches, as a stub.
	stubs bool
	// only holds the connections that the call added to its reach for the far ends of links: they are not ones the call named, and a read does not say they were skipped.
	only map[access.Key]struct{}
	walk *access.LinkWalk
	// widened says the link walk added recorded populations, not just live-only types.
	widened bool
	// historyCaps says that the history joins the recorded holders of the read, and caps them before the hub admits any of them: only then is a population that is added held to being
	// read whole.
	historyCaps bool
	// bearing is what the host says of the types that declare keys, of each connection the caller may read, for a linked read.
	bearing []KeyBearing
	// active are the rules in force that a linked read was begun with, and held whether the history had accepted them by then.
	active []graphhistory.KeyLinkRule
	held   bool
	// indexed is the snapshot of the types that the index follows. A live-only type needs its own positive listing.
	indexed map[access.Key][]links.TypeState
	live    map[access.Key][]string
	used    map[access.Key]bool
}

// linkedOnly says whether a connection is one that the call added for the far ends of its links.
func (l *linkCall) linkedOnly(key access.Key) bool {
	if l == nil {
		return false
	}
	_, added := l.only[key]
	return added
}

// weak says whether the read follows weak links.
func (l *linkCall) weak() bool { return l != nil && l.mode == LinksAll }

// stubsTold says whether the call asks the history for the links to what lies outside its reach.
func (l *linkCall) stubsTold() bool { return l != nil && l.stubs }

// viaOf says what made a link, in the terms of a window: a value of a kind that the host stores as a hash is never told.
func (l *linkCall) viaOf(rule *graphhistory.KeyLinkRule, value string, with *graphhistory.LinkKey) *Via {
	if l.src.Sensitive(rule.Kind) {
		value = ""
	}
	via := &Via{Kind: rule.Kind, Value: value, Rule: rule.Name, Strength: string(rule.Strength), With: nil}
	if with != nil {
		secondary := with.Value
		if l.src.Sensitive(with.Kind) {
			secondary = ""
		}
		via.With = &ViaKey{Kind: with.Kind, Value: secondary}
	}
	return via
}

// keyedEdge makes the edge of a link that the history made from keys, once it has held the link to the rules that the read follows: what the history returns that no rule makes is its fault, and so is
// a link of keys in a read that asked for none. held and target are the positions of the two ends as the history stored the link; the edge reads in the sense of its rule.
func (c *call) keyedEdge(link *graphhistory.Link, held, target int) (Edge, *graphhistory.KeyLinkRule, error) {
	if c.link == nil {
		return Edge{}, nil, answeredWrongly("Graph history returned a link that keys made when none was asked for.")
	}
	rule, err := c.link.rules.check(link)
	if err != nil {
		return Edge{}, nil, err
	}
	sense, _ := edgeSense(link.Sense)
	source, end := edgeEnds(sense, held, target)
	return Edge{
		Source: source, Target: end, Type: link.Relationship, Label: link.Label, Sense: sense, Origin: OriginKeys, Via: c.link.viaOf(rule, link.Via.Value, link.Via.With),
		Conflict: link.Conflict, Attributes: nil, From: Instant(link.From), To: Instant(link.To),
	}, rule, nil
}

// checkLinkCuts holds what the history counted of the holders it left out of the links of a read to the rules the read follows. It counts resources that the hub cannot check, so no read that
// does not admit by member tells the count; a count of a rule that is not in force, or of none, is the history's fault.
func (c *call) checkLinkCuts(cuts []graphhistory.LinkCut) error {
	for _, cut := range cuts {
		if cut.Count <= 0 || c.link == nil || c.link.rules.byName[cut.Rule] == nil {
			return resourcev2.NewError("INTERNAL", "Graph history counted links that no rule in force makes.")
		}
	}
	return nil
}

// withholdFanOut takes the bound on how many holders one reference joins out of what a read that follows links says it was cut by: the bound counts holders that the hub cannot check, so its presence
// would change with a resource that the caller may not read.
func withholdFanOut(truncation *graphhistory.Truncation) {
	truncation.Causes = slices.DeleteFunc(truncation.Causes, func(cause graphhistory.Cause) bool { return cause == graphhistory.CauseFanOut })
	truncation.Truncated = len(truncation.Causes) > 0
}

// wholeReader checks the population through the connection actually offering it, before the access walk spends a slot on it.
func (c *call) wholeReader(ctx context.Context) func(access.Location) bool {
	return func(location access.Location) bool {
		return c.hub.wholePopulation != nil && c.hub.wholePopulation(ctx, c.operation, location)
	}
}

// linkCaller is checked at the call boundary and again when reading. A browser or audit session can also have KindWindow.
func (h *Hub) linkCaller(ctx context.Context, principal invocation.Principal) bool {
	return principal.Kind() == invocation.KindHost || h.ownWindow(ctx, principal)
}

func (h *Hub) eligibleRules(ctx context.Context, principal invocation.Principal, mode LinkMode) []graphhistory.KeyLinkRule {
	if !h.asksForLinks(ctx, principal, mode) {
		return nil
	}
	return h.links.Rules()
}

// asksForLinks says whether a caller follows key links in this mode, whether or not a rule is in force.
func (h *Hub) asksForLinks(ctx context.Context, principal invocation.Principal, mode LinkMode) bool {
	return h.links != nil && mode != LinksOff && mode.Valid() && h.linkCaller(ctx, principal) && h.gate.Active() && h.links.Follows()
}

// FollowsLinks reports whether the caller can cross a key link in this mode over the requested relationships.
// The service checks this before admitting a second connection. The hub checks again at execution.
func (h *Hub) FollowsLinks(ctx context.Context, principal invocation.Principal, mode LinkMode, relationships []string) bool {
	rules := h.eligibleRules(ctx, principal, mode)
	return slices.ContainsFunc(rules, func(rule graphhistory.KeyLinkRule) bool { return followed(&rule, mode, relationships) })
}

func (c *call) beginLinks(ctx context.Context, mode LinkMode, relationships []string) {
	// A linked read counts what keys join, and must know what it cannot join: it follows links with no rule in force too. What bears keys is read before the rules, since a plan is published
	// with its rules in force: every connection seen planned has its rules in what is read after.
	counts := c.operation == OperationLinked && c.hub.asksForLinks(ctx, c.principal, mode)
	var bearing []KeyBearing
	if counts {
		bearing = c.hub.links.Bearing()
	}
	active := c.hub.eligibleRules(ctx, c.principal, mode)
	if len(active) == 0 && !counts {
		return
	}
	held := counts && c.hub.links.HistoryHolds(active)
	if mode == "" {
		mode = LinksStrong
	}
	rules := newLinkRules(active, mode, relationships)
	if len(rules.byName) == 0 && !counts {
		return
	}
	c.link = &linkCall{
		rules: rules, src: c.hub.links, mode: mode, stubs: c.stubs, only: make(map[access.Key]struct{}), walk: c.hub.policy.LinkWalk(), widened: false, historyCaps: false, bearing: bearing, active: active, held: held,
		indexed: make(map[access.Key][]links.TypeState), live: make(map[access.Key][]string), used: make(map[access.Key]bool),
	}
}

// reachLinked widens the reach of a call that follows links to the connections the caller may read that bear keys, and to the host's own source when the caller reads it: a link ends in
// a resource of another connection, which the call did not name, and that resource is read if the caller may read it. What the caller may read is the policy's, which is asked for every
// connection and decides each: a connection it refuses is not added, and does not count toward the bound on how many are. The first connection of the reach stays the one the call named.
func (c *call) reachLinked(ctx context.Context) error {
	l := c.link
	var added []access.Key
	states := l.src.States(nil)
	for i := 0; i < len(states); {
		key := access.Key{Plugin: states[i].Plugin, Connection: states[i].Connection}
		first := i
		for i < len(states) && states[i].Plugin == key.Plugin && states[i].Connection == key.Connection {
			i++
		}
		l.indexed[key] = states[first:i]
		if !slices.ContainsFunc(c.reach.Connections(), func(one access.Connection) bool { return one.Key == key }) {
			added = append(added, key)
			l.only[key] = struct{}{}
		}
	}
	l.only[access.HostKey()] = struct{}{}
	request, _ := invocation.FromContext(ctx)
	l.bearing = slices.DeleteFunc(slices.Clone(l.bearing), func(one KeyBearing) bool { return !request.PermitsConnection(ctx, one.Plugin, one.Connection) })
	var keep func(access.Location) bool
	if c.operation == OperationPath || c.operation == OperationExplain || c.operation == OperationFind || l.historyCaps {
		keep = c.wholeReader(ctx)
	}
	reach, err := l.walk.Extend(ctx, request, c.reach, added, c.hub.gate.Enabled, l.hasLive, keep)
	if err != nil {
		return c.words(ctx, err)
	}
	if len(reach.Allow()) > 0 {
		if err = graphhistory.ValidateAllow(reach.Allow()); err != nil {
			return c.words(ctx, err)
		}
	}
	l.widened = len(reach.Allow()) > len(c.reach.Allow())
	c.reach, c.isLaid = reach, false
	return nil
}

type endpointKeys [2][]links.Key

// endpoint reads only the admitted endpoints of an explanation. A cold index cannot prove absence.
func (l *linkCall) endpoint(target *Target) ([]links.Key, KeyReasonKind) {
	address := &target.Reference.Address
	connection := access.Key{Plugin: target.PluginID, Connection: target.Route.Connection}
	at := slices.IndexFunc(l.indexed[connection], func(state links.TypeState) bool { return state.Type == address.Type })
	if at < 0 {
		return nil, KeyReasonNoKey
	}
	if !l.current(connection, address.Type) {
		return nil, KeyReasonCold
	}
	resource := links.Resource{Plugin: target.PluginID, Connection: target.Route.Connection, Type: address.Type, Scope: access.ScopeKey(address.Scope), Name: address.ID}
	keys, _ := l.src.Keys(resource, nil)
	switch {
	case len(keys) > 0:
		return keys, ""
	case !l.indexed[connection][at].Complete():
		return nil, KeyReasonCold
	}
	return nil, KeyReasonNoKey
}

// hasLive asks the host once, after connection admission. Absence from recorded reach alone never admits a type.
func (l *linkCall) hasLive(key access.Key) bool {
	types, known := l.live[key]
	if !known {
		for _, state := range l.indexed[key] {
			if l.src.LiveOnly(key.Plugin, key.Connection, state.Type) {
				types = append(types, state.Type)
			}
		}
		l.live[key] = types
	}
	return len(types) > 0
}

// awaited says that a connection records a type and does not observe it just now, by its own answer, and not that the plugin refused the type or that the connection could not be asked.
func awaited(reach access.Reach, key access.Key, typ string) bool {
	return slices.ContainsFunc(reach.Connections(), func(one access.Connection) bool {
		return one.Key == key && slices.ContainsFunc(one.Unobserved, func(waited access.Unobserved) bool { return waited.Type == typ && waited.Reason == access.Pending })
	})
}

// current says that what the index holds of a type may be read now. While the type is listed again, or its last list failed or was not whole, that is what was seen last, and the coverage of the
// answer says that it may not be all.
func (l *linkCall) current(key access.Key, typ string) bool {
	return !l.walk.Stalled(key) && slices.ContainsFunc(l.indexed[key], func(state links.TypeState) bool {
		return state.Type == typ && state.Shown()
	})
}

func (c *call) admitEnd(ctx context.Context, ref graphhistory.Ref, keyEnd bool) (bool, error) {
	return c.admitWithin(ctx, ref, keyEnd, c.link != nil)
}

// admitWithin is [call.admitEnd], with the host asked under the bound of the link walk on its connection, or with the call's own context.
func (c *call) admitWithin(ctx context.Context, ref graphhistory.Ref, keyEnd, bounded bool) (bool, error) {
	if _, known := c.located[ref]; known || ref == c.root {
		return true, nil
	}
	if !c.within(ref) {
		return false, resourcev2.NewError("INTERNAL", "Graph history returned a resource the caller may not read.")
	}
	location, err := c.locate(ref)
	if err != nil {
		return false, err
	}
	key := access.Key{Plugin: location.PluginID, Connection: location.Route.Connection}
	if !keyEnd && !c.link.linkedOnly(key) {
		return true, nil // A declared neighbour in the original reach keeps the ordinary admission in resourceOf.
	}
	if !bounded {
		// Population and unlinked reads admit before paging, as does a watch without a live index.
		err = c.hub.admit(ctx, c.operation, location)
	} else if !c.link.walk.Check(ctx, key, func(part context.Context) {
		err = c.hub.admit(part, c.operation, location)
	}) {
		return false, ctx.Err()
	}
	if err != nil {
		return false, ctx.Err()
	}
	_, err = c.admittedResource(ref, location, true)
	return err == nil, err
}

// instantOf is a time as an instant of the hub: the microseconds since the epoch, in text. A zero time is no instant.
func instantOf(at time.Time) Instant {
	if at.IsZero() {
		return ""
	}
	return Instant(strconv.FormatInt(at.UnixMicro(), 10))
}

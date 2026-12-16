package graphquery

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/links"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the hub does with links, in one place.
//
// The history joins the keys of the resources it records, when it reads, by the rules in force (see [graphhistory.KeyLinkRule]); a resource that is only live, which no history holds, has its
// keys in the host's live key index, and a link of a pair that has such an end is made here, from the index. A pair that both ends of are recorded is the history's: the hub never makes it, so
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
	// Rules lists the rules that join keys that are in force now, in the order the history was given them. A hub that follows links reads them for each call.
	Rules() []graphhistory.KeyLinkRule
	// Sensitive says whether the values of a kind are stored as a keyed hash and never told to a window.
	Sensitive(kind string) bool
	// Binding says what the host names the resources of a type of a connection by: the provider and the authority their addresses carry. It reports false for a connection that is not open
	// or a type that the host does not follow.
	Binding(ctx context.Context, plugin, connection, typ string) (provider, authority string, ok bool)
	// Indexing says what the index knows of the keys of one connection: each type that bears keys with how far it is listed, and what the host left out of the keys it read. When person is
	// true, a person reads, and the host lists again, once and without waiting, the polled types of the connection that the index holds older than its bound; it never lists on a timer.
	// It checks no reach of its own: the hub calls it for the connections the caller may read.
	Indexing(plugin, connection string, person bool) LinkIndexing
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

func newLinkRules(rules []graphhistory.KeyLinkRule, mode LinkMode, relationships []string) *linkRules {
	held := &linkRules{byName: make(map[string]*graphhistory.KeyLinkRule, len(rules)), byKind: make(map[string][]*graphhistory.KeyLinkRule)}
	for i := range rules {
		rule := &rules[i]
		if (rule.Strength == graphhistory.KeyWeak && mode != LinksAll) || (len(relationships) > 0 && !slices.Contains(relationships, rule.Relationship)) {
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

// stubsFor says whether a kind of caller may be told that something it may not read is linked: the person's own windows and the host, and no other. A plugin, an agent and an automation are
// told nothing of what lies outside what they read, whatever the host asks.
func stubsFor(kind invocation.Kind) bool {
	switch kind {
	case invocation.KindWindow, invocation.KindHost:
		return true
	case invocation.KindPluginUI, invocation.KindPlugin, invocation.KindAgent, invocation.KindAutomation:
		return false
	}
	return false
}

// beginLinks decides whether the call follows links, and keeps what it needs for them when it does: a hub with no source follows none, a request that says off follows none, and with no rule
// in force there is no link to make, which leaves the read as it always was.
func (c *call) beginLinks(mode LinkMode, relationships []string) {
	src := c.hub.links
	if src == nil || mode == LinksOff {
		return
	}
	if mode == "" {
		mode = LinksStrong
	}
	rules := newLinkRules(src.Rules(), mode, relationships)
	if len(rules.byName) == 0 {
		return
	}
	c.link = &linkCall{rules: rules, src: src, mode: mode, stubs: c.stubs && stubsFor(c.principal.Kind()), only: make(map[access.Key]struct{})}
}

// reachLinked widens the reach of a call that follows links to the connections the caller may read that bear keys, and to the host's own source when the caller reads it: a link ends in
// a resource of another connection, which the call did not name, and that resource is read if the caller may read it. What the caller may read is the policy's, which is asked for every
// connection and decides each: a connection it refuses is not added, and does not count toward the bound on how many are. The first connection of the reach stays the one the call named.
func (c *call) reachLinked(ctx context.Context) error {
	named := c.targets()
	known := make(map[access.Key]struct{}, len(named))
	for _, target := range named {
		known[access.Key{Plugin: target.Provider, Connection: target.Connection}] = struct{}{}
	}
	var added []access.Key
	for _, state := range c.link.src.States(nil) {
		key := access.Key{Plugin: state.Plugin, Connection: state.Connection}
		if _, seen := known[key]; seen {
			continue
		}
		known[key] = struct{}{}
		if c.hub.policy.Permits(c.principal, key) {
			added = append(added, key)
		}
	}
	if _, seen := known[access.HostKey()]; !seen && c.hub.policy.Permits(c.principal, access.HostKey()) {
		added = append(added, access.HostKey())
	}
	if room := access.MaxConnections - len(named); len(added) > room {
		added = added[:max(room, 0)]
	}
	if len(added) == 0 {
		return nil
	}
	targets := slices.Clone(named)
	for _, key := range added {
		targets = append(targets, invocation.Target{Provider: key.Plugin, Connection: key.Connection, ResourceType: "", Object: "", Action: "", Scope: nil})
		c.link.only[key] = struct{}{}
	}
	reach, err := c.hub.policy.Reach(ctx, c.principal, targets)
	if err != nil {
		return c.words(ctx, err)
	}
	if err = graphhistory.ValidateAllow(reach.Allow()); err != nil {
		return c.words(ctx, err)
	}
	c.reach, c.isLaid = reach, false
	return nil
}

// instantOf is a time as an instant of the hub: the microseconds since the epoch, in text. A zero time is no instant.
func instantOf(at time.Time) Instant {
	if at.IsZero() {
		return ""
	}
	return Instant(strconv.FormatInt(at.UnixMicro(), 10))
}

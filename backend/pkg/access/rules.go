package access

import "github.com/omniviewdev/omniview/backend/pkg/invocation"

// extent is how much of the host a kind of caller may read. Its zero value reads nothing, so a kind that nobody gave a
// rule to is refused.
type extent uint8

const (
	readsNothing extent = iota
	// readsEvery is every connection the host has open.
	readsEvery
	// readsOwnPlugin is the connections of the caller's own plugin.
	readsOwnPlugin
	// readsAllowed is the connections the relay's policy allows the session of an agent.
	readsAllowed
	// readsGrant is the one connection that the grant of an automation names, and no other.
	readsGrant
)

// extentOf says how much a kind of caller may read: today's rules, until the permission model replaces them. The switch
// names every kind, so one added to the invocation package without a case here is a lint failure and a failure of the
// table test of this package; until it has a case it reads nothing.
func extentOf(kind invocation.Kind) extent {
	switch kind {
	case invocation.KindHost, invocation.KindWindow:
		return readsEvery
	case invocation.KindPluginUI, invocation.KindPlugin:
		return readsOwnPlugin
	case invocation.KindAgent:
		return readsAllowed
	case invocation.KindAutomation:
		// A grant is for one connection, and an automation reads that one: a person who made the grant could read it by
		// construction, and nothing the grant does needs more.
		return readsGrant
	}
	return readsNothing
}

// readsHost says whether a kind of caller reads what the host records of itself: the populations of the host environment, which no plugin
// serves. The host and the person at a window of the host read them; a plugin, an agent and an automation never do, whatever connections they
// read and whatever the policy for agents says of the host's own source. The switch names every kind, as extentOf does, so that a kind added to the invocation package without a case here reads none of it.
func readsHost(kind invocation.Kind) bool {
	switch kind {
	case invocation.KindHost, invocation.KindWindow:
		return true
	case invocation.KindPluginUI, invocation.KindPlugin, invocation.KindAgent, invocation.KindAutomation:
		return false
	}
	return false
}

// rule says which connections one caller may read: the extent of its kind, and the facts of the caller that the extent
// needs.
type rule struct {
	extent extent
	// plugin is the plugin of a plugin-ui or a plugin caller.
	plugin string
	// grant is the connection that the grant of an automation names.
	grant Key
	// session is the session of an agent: the unit the policy for agents is asked about.
	session string
	agents  AgentPolicy
	// host says that the caller reads what the host records of itself (see [readsHost]).
	host bool
	// anchors says that the caller may name one anchor in a call (see [Anchors]).
	anchors bool
}

// ruleOf returns the rule of a caller, and [ErrDenied] for a kind that reads nothing, which an agent does while there is no policy for agents and when it has no session to ask the policy about.
func ruleOf(caller invocation.Principal, agents AgentPolicy) (rule, error) {
	kind := caller.Kind()
	reach := extentOf(kind)
	if reach == readsNothing || (reach == readsAllowed && (agents == nil || caller.Session() == "")) {
		var none rule
		return none, ErrDenied
	}
	_, plugin, connection := caller.Grant()
	return rule{extent: reach, plugin: caller.Plugin(), grant: Key{Plugin: plugin, Connection: connection}, session: caller.Session(), agents: agents, host: readsHost(kind), anchors: Anchors(kind)}, nil
}

// permits says whether the rule lets its caller read a connection, or the host's own source when the key is [HostKey]. It is asked before the host is, so it says
// the same of a connection that exists and of one that does not.
func (r rule) permits(key Key) bool {
	if key == HostKey() {
		return r.host
	}
	switch r.extent {
	case readsEvery:
		return true
	case readsOwnPlugin:
		return r.plugin != "" && key.Plugin == r.plugin
	case readsAllowed:
		return r.agents != nil && r.agents.Reads(r.session, key.Plugin, key.Connection)
	case readsGrant:
		return key == r.grant
	case readsNothing:
	}
	return false
}

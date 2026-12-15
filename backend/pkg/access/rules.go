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
	// readsAllowed is the connections the relay's policy allows an agent.
	readsAllowed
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
		// An automation has no constructor until action phase P11 adds one with its grant.
		return readsNothing
	}
	return readsNothing
}

// rule says which connections one caller may read: the extent of its kind, and the facts of the caller that the extent
// needs.
type rule struct {
	extent extent
	// plugin is the plugin of a plugin-ui or a plugin caller.
	plugin string
	agents AgentPolicy
}

// ruleOf returns the rule of a caller of a kind, and [ErrDenied] for a kind that reads nothing, which an agent does while there is no policy for agents.
func ruleOf(kind invocation.Kind, plugin string, agents AgentPolicy) (rule, error) {
	reach := extentOf(kind)
	if reach == readsNothing || (reach == readsAllowed && agents == nil) {
		var none rule
		return none, ErrDenied
	}
	return rule{extent: reach, plugin: plugin, agents: agents}, nil
}

// permits says whether the rule lets its caller read a connection. It is asked before the host is, so it says the same
// of a connection that exists and of one that does not.
func (r rule) permits(key Key) bool {
	switch r.extent {
	case readsEvery:
		return true
	case readsOwnPlugin:
		return r.plugin != "" && key.Plugin == r.plugin
	case readsAllowed:
		return r.agents != nil && r.agents.Reads(key.Plugin, key.Connection)
	case readsNothing:
	}
	return false
}

package access_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Permits is the rule of a caller's kind for one connection, said without asking the host anything: it agrees, for every kind of caller and every connection, with what a Reach
// that names the connection lists as not permitted, and it never says yes to what the rules refuse.
func TestPermitsAgreesWithTheReachOfEveryKindOfCallerAndAsksTheHostNothing(t *testing.T) {
	sources := &counting{Sources: estate(), observed: 0}
	policies := map[string]*access.Policy{
		"no policy for agents": access.New(sources),
		"agents":               withAgents(sources),
	}
	var absent invocation.Principal
	callers := map[string]invocation.Principal{
		"host": host(), "window": window(), "plugin-ui of p1": pluginUI("p1"), "plugin of p2": plugin("p2"), "plugin with no name": plugin(""), "agent": agent(), "no caller": absent,
		"another call of the agent session": agent(), "agent of another session": agentOf("session-2"), "agent with no session": agentOf(""),
		"plugin of p1":       plugin("p1"),
		"automation of p1 a": automation("p1", "a"),
		"automation of p3 d": invocation.ForAutomation(invocation.NewGrantHandle("grant-0002", "p3", "d")).Principal(),
	}
	probes := []access.Key{key("p1", "a"), key("p1", "b"), key("p2", "c"), key("p1", "idle"), key("p1", "not-open"), key("p3", "d"), key("", "")}
	for policyName, policy := range policies {
		for callerName, caller := range callers {
			for _, probe := range probes {
				reach, err := policy.Reach(context.Background(), caller, []invocation.Target{target(probe.Plugin, probe.Connection)})
				before := sources.observed
				permitted := policy.Permits(caller, probe)
				require.Equal(t, before, sources.observed, "%s, %s, %v: the host is asked nothing", policyName, callerName, probe)
				if errors.Is(err, access.ErrDenied) {
					assert.False(t, permitted, "%s, %s, %v: a kind that reads nothing may read no connection", policyName, callerName, probe)
					continue
				}
				require.NoError(t, err)
				assert.Equal(t, reasons(reach)[probe] != access.NotPermitted, permitted, "%s, %s, %v: the reach lists what Permits refuses as not permitted and nothing else", policyName, callerName, probe)
			}
		}
	}
}

func TestPermitsReadsTheRuleOfTheKindAndNothingTheCallerSays(t *testing.T) {
	// Neither Connected nor Observe is available: the rules alone must answer every probe.
	policy := access.New(nil, access.WithAgents(accesstest.NewAgents(agentSession, key("p1", "a"))))
	assert.True(t, policy.Permits(host(), key("p9", "never-opened")), "the host and a window read any connection, open or not")
	assert.True(t, policy.Permits(window(), key("p2", "c")))
	assert.True(t, policy.Permits(plugin("p1"), key("p1", "b")), "a plugin reads the connections of its own plugin")
	assert.False(t, policy.Permits(plugin("p1"), key("p2", "c")), "and no other plugin's")
	assert.True(t, policy.Permits(plugin("p2"), key("p2", "c")))
	assert.False(t, policy.Permits(plugin("p2"), key("p1", "a")))
	assert.True(t, policy.Permits(pluginUI("p1"), key("p1", "a")))
	assert.False(t, policy.Permits(pluginUI("p1"), key("p2", "c")))
	assert.False(t, policy.Permits(plugin(""), key("", "")), "a plugin that names none reads none, not those of the plugin that has no name")
	assert.True(t, policy.Permits(agent(), key("p1", "a")), "an agent reads what the policy for agents allows its session")
	assert.True(t, policy.Permits(agent(), key("p1", "a")), "and so does every other call of the session, each a principal of its own")
	assert.False(t, policy.Permits(agent(), key("p1", "b")))
	assert.False(t, policy.Permits(agentOf("session-2"), key("p1", "a")), "another session reads none of what the first reads")
	assert.False(t, policy.Permits(agentOf(""), key("p1", "a")), "and a call that names no session reads none")
	withoutAgents := access.New(nil)
	assert.False(t, withoutAgents.Permits(agent(), key("p1", "a")), "and nothing while the host gave it no policy")
	assert.True(t, withoutAgents.Permits(host(), key("p1", "a")))
	var zero invocation.Principal
	assert.False(t, policy.Permits(zero, key("p1", "a")), "a caller without a rule reads nothing")
	granted := automation("p1", "a")
	assert.True(t, policy.Permits(granted, key("p1", "a")), "an automation reads the one connection of its grant")
	assert.False(t, policy.Permits(granted, key("p1", "b")), "and no other, though its plugin has it")
	assert.False(t, policy.Permits(granted, key("p2", "c")))
}

func TestPermitsSaysTheSameOfAConnectionThatExistsAndOneThatDoesNot(t *testing.T) {
	policy := withAgents(estate())
	for name, caller := range map[string]invocation.Principal{
		"a plugin's UI": pluginUI("p2"), "an agent": agent(), "an agent of another session": agentOf("session-2"), "an automation": automation("p9", "z"),
	} {
		require.Equal(t, policy.Permits(caller, key("p1", "idle")), policy.Permits(caller, key("p1", "not-open")), "%s: a connection that is open and one that is not", name)
		require.Equal(t, policy.Permits(caller, key("p1", "b")), policy.Permits(caller, key("p1", "not-open")), "%s: a connection that observes types and one that is not open", name)
	}
	require.False(t, policy.Permits(pluginUI("p2"), key("p1", "a")))
	require.False(t, policy.Permits(pluginUI("p2"), key("p1", "not-open")))
	require.False(t, policy.Permits(agent(), key("p1", "b")), "an open connection the session may not read")
	require.False(t, policy.Permits(agent(), key("p1", "not-open")), "and one that is not open, the same")
}

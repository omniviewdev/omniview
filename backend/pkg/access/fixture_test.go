package access_test

import (
	"context"
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

func key(plugin, connection string) access.Key {
	return access.Key{Plugin: plugin, Connection: connection}
}

func target(plugin, connection string) invocation.Target {
	return invocation.Target{Provider: plugin, Connection: connection, ResourceType: "", Object: "", Action: "", Scope: nil}
}

// narrowed is a target that reads one type of a connection.
func narrowed(plugin, connection, typ string) invocation.Target {
	named := target(plugin, connection)
	named.ResourceType = typ
	return named
}

func targets(keys ...access.Key) []invocation.Target {
	named := make([]invocation.Target, len(keys))
	for i, each := range keys {
		named[i] = target(each.Plugin, each.Connection)
	}
	return named
}

func host() invocation.Principal { return invocation.NewScope(invocation.KindHost).Principal() }

func window() invocation.Principal { return invocation.ForWindow(nil, "", nil).Principal() }

func pluginUI(plugin string) invocation.Principal {
	return invocation.ForPluginUI(plugin, window()).Principal()
}

func plugin(name string) invocation.Principal { return invocation.ForPlugin(name).Principal() }

// agentSession is the session of the agent that the tests call as, and of the policy for agents that lets it read what the estate says it may.
const agentSession = "session-1"

// agent is one call of the agent session of the tests: each call of a session is a principal of its own.
func agent() invocation.Principal { return agentOf(agentSession) }

// agentOf is one call of an agent session.
func agentOf(session string) invocation.Principal { return invocation.ForAgent(session).Principal() }

// automation is an automation whose grant is for the connection of the plugin.
func automation(plugin, connection string) invocation.Principal {
	return invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", plugin, connection)).Principal()
}

// estate is a host with four open connections: two of plugin p1 to one cluster, one of plugin p2 to another, and one of
// p1 that observes nothing but has a type of its plan that it does not observe now.
func estate() *accesstest.Sources {
	idle := accesstest.Observing("p1", "idle", "env-1")
	idle.Unobserved = []access.Unobserved{{Type: "jobs", Reason: access.Pending}}
	return accesstest.NewSources(
		accesstest.Observing("p2", "c", "env-2", "deployments"),
		accesstest.Observing("p1", "b", "env-1", "pods", "nodes"),
		idle,
		accesstest.Observing("p1", "a", "env-1", "pods", "nodes"),
	)
}

// withAgents is the policy over the estate that lets the agent session of the tests read a of p1 and c of p2, and no other session read any.
func withAgents(sources access.Sources) *access.Policy {
	return access.New(sources, access.WithAgents(accesstest.NewAgents(agentSession, key("p1", "a"), key("p2", "c"))))
}

func reasons(reach access.Reach) map[access.Key]access.Reason {
	byKey := make(map[access.Key]access.Reason, len(reach.Connections()))
	for _, connection := range reach.Connections() {
		byKey[connection.Key] = connection.Reason
	}
	return byKey
}

func keysOf(reach access.Reach) []access.Key {
	keys := make([]access.Key, 0, len(reach.Connections()))
	for _, connection := range reach.Connections() {
		keys = append(keys, connection.Key)
	}
	return keys
}

func population(environment, typ string) graphhistory.Population {
	return graphhistory.Population{Environment: graphhistory.Environment(environment), Type: typ, Scope: ""}
}

// many returns n connections of one plugin, each to a cluster of its own, that observe the same types.
func many(n int, types ...string) []accesstest.Connection {
	connections := make([]accesstest.Connection, n)
	for i := range connections {
		connections[i] = accesstest.Observing("p1", fmt.Sprintf("c%03d", i), graphhistory.Environment(fmt.Sprintf("env-%03d", i)), types...)
	}
	return connections
}

// typesOf returns n type names.
func typesOf(n int) []string {
	types := make([]string, n)
	for i := range types {
		types[i] = fmt.Sprintf("t%04d", i)
	}
	return types
}

// counting is sources that count how often the host is asked what a connection observes.
type counting struct {
	access.Sources
	observed int
}

func (c *counting) Observe(ctx context.Context, plugin, connection string) (access.Observation, error) {
	c.observed++
	return c.Sources.Observe(ctx, plugin, connection)
}

// failing is sources whose host cannot tell what one connection observes.
type failing struct {
	access.Sources
	key access.Key
	err error
}

func (f failing) Observe(ctx context.Context, plugin, connection string) (access.Observation, error) {
	if (access.Key{Plugin: plugin, Connection: connection}) == f.key {
		var none access.Observation
		return none, f.err
	}
	return f.Sources.Observe(ctx, plugin, connection)
}

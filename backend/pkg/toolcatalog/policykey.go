package toolcatalog

import (
	"strings"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The groups of the operations of a resource type.
const (
	groupRead      = "read"
	groupWrite     = "write"
	groupTelemetry = "telemetry"
)

// opGroup is the group of an operation, or "" for one the catalog does not know.
func opGroup(op string) string {
	switch op {
	case "get", "enumerate", opScopeValues:
		return groupRead
	case "create", "update", "delete":
		return groupWrite
	case "events", "health", "metrics", "logs":
		return groupTelemetry
	}
	if strings.HasPrefix(op, "query.") {
		return groupRead
	}
	return ""
}

// policyKey is the name a policy decides an entry under: <plugin>/resource/<group> for an operation,
// <plugin>/resource/action for a resource action, <plugin>/<name> for a connection or plugin action, and the id itself for a
// host tool, whose plugin and local name spell it. An operation of no group has no key.
func policyKey(lane Lane, plugin, name string) string {
	switch lane {
	case LaneOp:
		group := opGroup(name)
		if group == "" {
			return ""
		}
		return plugin + "/resource/" + group
	case LaneAction:
		return plugin + "/resource/action"
	case LaneConnectionAction, LanePluginAction, LaneHost:
		return plugin + "/" + name
	}
	return ""
}

// trustedRead is actions.AgentToolPolicy.TrustedReadOnly said in the index: only the host's own classification makes a read
// trusted. An operation is one by its group, a host tool by the effect its host code declares. An action of a plugin is
// never one, whatever it declares.
func trustedRead(lane Lane, name string, effect sdkaction.Effect) bool {
	switch lane {
	case LaneOp:
		group := opGroup(name)
		return group == groupRead || group == groupTelemetry
	case LaneHost:
		return effect == sdkaction.EffectRead
	case LaneAction, LaneConnectionAction, LanePluginAction:
		return false
	}
	return false
}

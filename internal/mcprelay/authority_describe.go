package mcprelay

import (
	"context"
	"reflect"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// A description of catalog entries reads the live catalog of a connection, and runs nothing of it. A grouped tool's
// admission may ask the person (see [Authority.Bind]), so a description has one of its own: a bound read, with no tool and
// no question, for which the native boundary admits the reads of that one catalog and nothing else.

const (
	// describeToolName is the tool that describes catalog entries, and the subject of its audit events.
	describeToolName = "omniview_tools_describe"
	// describeOperation is what the audit calls the admission of a description.
	describeOperation ReadOperation = "tools.describe"
)

// describeRoute is the live catalog of one connection of a plugin, which a description is built from.
type describeRoute struct {
	plugin, connection string
	// start lets the description start the connection, which the agent named.
	start bool
}

// admits says whether a description may do operation on target. A nil route is that of no description.
func (d *describeRoute) admits(operation string, target invocation.Target) bool {
	if d == nil || operation == "resource.StartConnection" && !d.start {
		return false
	}
	return liveCatalogRead(d.plugin, d.connection, operation, target)
}

// liveCatalogRead says whether operation on target is one that the live catalog of one connection of a plugin is built with:
// the start of the connection, its resource types, the address of a type, the actions of a type and the plugin's features.
func liveCatalogRead(plugin, connection, operation string, target invocation.Target) bool {
	expected := invocation.Target{Provider: plugin, Connection: connection} //nolint:exhaustruct // An operation adds what it names.
	switch operation {
	case "resource.StartConnection", opResourceCatalog:
	case "resource.Features":
		expected.Connection = ""
	case "resource.ResolveTarget", "resource.GetActions":
		if target.ResourceType == "" {
			return false
		}
		expected.ResourceType = target.ResourceType
		if operation == "resource.GetActions" {
			expected.Scope = map[string]string{"resource-scope": "null", "authority": ""}
		}
	default:
		return false
	}
	return reflect.DeepEqual(target, expected)
}

// BindDescribe admits one description of entries that are read from the live catalog of a connection of a plugin's own, for
// the session that ctx names (see [Authority.Session]), and audits it. tools are the tools that run the entries: the policy
// must have each of them on for the connection, as a call of it would need. The description holds that policy: a change of it
// or of the credential and the end of the session cancel it, and [Authority.EndRead] drops its reply when it is no longer
// valid. It needs no consent. start lets it start the connection, and is for a connection that the agent named.
//
// It answers errAuthority where a tool is off on the connection, or none is given.
func (a *Authority) BindDescribe(
	ctx context.Context, plugin, connection string, tools []ToolInfo, start bool,
) (context.Context, BoundRead, error) {
	read := &readBinding{
		operation: describeOperation, subject: describeToolName, plugin: plugin,
		describes: &describeRoute{plugin: plugin, connection: connection, start: start},
	}
	return a.admitRead(ctx, read, connection, nil, func(cfg *Config) error {
		off := func(tool ToolInfo) bool {
			return tool.PluginID != plugin || tool.ConnectionOwner != "" || !cfg.ConnectionEnabled(plugin, connection, tool)
		}
		if plugin == "" || connection == "" || len(tools) == 0 || slices.ContainsFunc(tools, off) {
			return errAuthority
		}
		return nil
	})
}

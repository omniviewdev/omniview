package mcprelay

import (
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
)

// The tools of the catalog judge every entry by one rule. Each entry has one subject, the published tool that runs it today,
// and an entry is told of, described and called only where that tool is: the rule cannot be wider than tools/list and the
// calls of the published tools.

// What a person switched off hides what it showed. The types of a plugin and the actions of them are learned by its
// discover tool, so an entry of a type is used only where that tool is too. The connections of a plugin are learned by its
// list_connections, so where that is off no connection of the plugin is named.

// discoverGroup is the group of the grouped tool that says what the types of a plugin are.
const discoverGroup = "discover"

// subjectKey finds a published tool: a grouped one by its plugin and group, a connection or plugin action by its plugin,
// id and the owner it borrows from.
type subjectKey struct{ plugin, name, owner string }

// catalogAccess is the policy and the published tools of one moment. One answer is made under one of them.
type catalogAccess struct {
	cfg     Config
	groups  map[subjectKey]*ToolInfo
	actions map[subjectKey]*ToolInfo
	// hosts are the tools of the host's families, by their id.
	hosts map[string]*ToolInfo
	// lists are the list_connections tools, by plugin.
	lists map[string]*ToolInfo
	// opGroups are the groups of the grouped tools, by operation.
	opGroups map[string]string
	// projected says that the relay has published what it read of the host.
	projected bool
}

// catalogAccess copies what an answer is judged by, under one hold of r.mu.
func (r *Relay) catalogAccess() *catalogAccess {
	operations := resourceGroupOperations()
	opGroups := make(map[string]string, len(operations))
	for _, operation := range operations {
		opGroups[operation.name] = operation.group
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// A policy is replaced whole and never changed in place, so this is a copy of it.
	out := &catalogAccess{
		cfg: r.cfg, groups: map[subjectKey]*ToolInfo{}, actions: map[subjectKey]*ToolInfo{}, hosts: map[string]*ToolInfo{},
		lists:    map[string]*ToolInfo{},
		opGroups: opGroups, projected: r.inventoryReady,
	}
	for _, tool := range r.published {
		switch {
		case tool.BuiltIn && tool.Name == listConnectionsTool:
			out.lists[tool.PluginID] = &tool
		case tool.Group != "":
			out.groups[subjectKey{plugin: tool.PluginID, name: tool.Group, owner: ""}] = &tool
		case tool.Host:
			out.hosts[tool.Name] = &tool
		case tool.actionPin != nil:
			out.actions[subjectKey{plugin: tool.PluginID, name: tool.Name, owner: tool.ConnectionOwner}] = &tool
		}
	}
	return out
}

// subject is the published tool that runs entry, or nil. A grouped tool is one that the relay made: a plugin's own action of
// the same name has no group. An action and a host tool are the subject only as the descriptor that the entry was made of.
func (a *catalogAccess) subject(entry *toolcatalog.Entry) *ToolInfo {
	var tool *ToolInfo
	switch entry.Lane {
	case toolcatalog.LaneOp:
		operation := entry.Name
		// Each query language of a type is an entry of its own.
		if strings.HasPrefix(operation, "query.") {
			operation = "native_query"
		}
		group, known := a.opGroups[operation]
		if !known {
			return nil
		}
		return a.groups[subjectKey{plugin: entry.Plugin, name: group, owner: ""}]
	case toolcatalog.LaneAction:
		return a.groups[subjectKey{plugin: entry.Plugin, name: resourceActionGroup, owner: ""}]
	case toolcatalog.LaneConnectionAction, toolcatalog.LanePluginAction:
		tool = a.actions[subjectKey{plugin: entry.Plugin, name: entry.Name, owner: entry.Owner}]
	case toolcatalog.LaneHost:
		tool = a.hosts[entry.ID]
	}
	if tool == nil || tool.descriptorDigest != entry.Digest {
		return nil
	}
	return tool
}

// discovery is the tool besides its subject that entry needs: the discover tool of its plugin for an entry of a type, and
// none for another. It is false where one is needed and is not published.
func (a *catalogAccess) discovery(entry *toolcatalog.Entry) (*ToolInfo, bool) {
	if entry.Lane != toolcatalog.LaneOp && entry.Lane != toolcatalog.LaneAction {
		return nil, true
	}
	tool := a.groups[subjectKey{plugin: entry.Plugin, name: discoverGroup, owner: ""}]
	return tool, tool != nil
}

// listed says whether the agent may be told the connections of plugin, its own and those it borrows: its list_connections is
// published and the policy of now allows it.
func (a *catalogAccess) listed(plugin string) bool {
	tool := a.lists[plugin]
	return tool != nil && a.cfg.offered(*tool)
}

// access is the rule as the catalog asks it.
func (a *catalogAccess) access() toolcatalog.Access {
	// told says whether a connection may be told of at all.
	told := func(plugin, owner, connection string) bool {
		return a.cfg.PluginOn(plugin) && agentout.ShownAsIs(connection, agentout.IdentifierBytes) &&
			a.cfg.connectionAllowed(Scope{PluginID: plugin, OwnerID: owner, ConnectionID: connection})
	}
	return toolcatalog.Access{
		Entry: func(entry *toolcatalog.Entry) bool {
			tool := a.subject(entry)
			if tool == nil {
				return false
			}
			if _, discovered := a.discovery(entry); !discovered {
				return false
			}
			// A tool of no connection is judged here alone: the policy may have moved since it was published.
			return tool.Scope == ScopeConnection || a.cfg.offered(*tool)
		},
		Runs: func(entry *toolcatalog.Entry, connection string) bool {
			tool := a.subject(entry)
			if tool == nil || !agentout.ShownAsIs(connection, agentout.IdentifierBytes) ||
				!a.cfg.ConnectionEnabled(entry.Plugin, connection, *tool) {
				return false
			}
			discover, discovered := a.discovery(entry)
			return discovered && (discover == nil || a.cfg.ConnectionEnabled(entry.Plugin, connection, *discover))
		},
		Named: func(plugin, owner, connection string) bool {
			return a.listed(plugin) && told(plugin, owner, connection)
		},
		Connection: told,
	}
}

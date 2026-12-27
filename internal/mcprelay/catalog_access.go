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

// catalogAccess is the policy and the published tools of one moment. One answer is made under one of them, on one
// goroutine: it keeps what it has judged.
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
	// runs is what the policy says of a tool on a connection, and named of a connection of a plugin: the entries of one
	// tool share their connections, and a policy is not asked twice.
	runs  map[toolOn]bool
	named map[connectionOf]bool
	// lastEntry is the entry that was asked about last, and lastTool and lastDiscover its tools: a search asks about each
	// connection of an entry in turn.
	lastEntry              *toolcatalog.Entry
	lastTool, lastDiscover *ToolInfo
	// answers is where each question of this reply stands (catalog_ask.go), and withheld says that a search left something
	// out that needs a yes.
	answers  map[sayGate]sayState
	withheld bool
}

// toolOn is a connection that a tool is judged on, with the discover tool that it needs besides, or nil.
type toolOn struct {
	tool, discover *ToolInfo
	connection     string
}

// connectionOf is a connection of a plugin, or one that owner lends it.
type connectionOf struct{ plugin, owner, connection string }

// connectionName says whether a connection may be told of, and named.
type connectionName struct{ told, named bool }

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
		runs: map[toolOn]bool{}, named: map[connectionOf]bool{}, answers: map[sayGate]sayState{},
		lastEntry: nil, lastTool: nil, lastDiscover: nil,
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

// runsOn says whether tool, and discover where one is needed, may be called on connection.
func (a *catalogAccess) runsOn(tool, discover *ToolInfo, connection string) bool {
	on := toolOn{tool: tool, discover: discover, connection: connection}
	runs, judged := a.runs[on]
	if !judged {
		runs = agentout.ShownAsIs(connection, agentout.IdentifierBytes) &&
			a.cfg.ConnectionEnabled(tool.PluginID, connection, *tool) &&
			(discover == nil || a.cfg.ConnectionEnabled(tool.PluginID, connection, *discover))
		a.runs[on] = runs
	}
	return runs
}

// tools are the subject of entry and the discover tool that it needs besides, or nil and nil where it cannot run.
func (a *catalogAccess) tools(entry *toolcatalog.Entry) (*ToolInfo, *ToolInfo) {
	if a.lastEntry != entry {
		a.lastEntry, a.lastTool, a.lastDiscover = entry, a.subject(entry), nil
		if a.lastTool != nil {
			discover, discovered := a.discovery(entry)
			if !discovered {
				a.lastTool = nil
			}
			a.lastDiscover = discover
		}
	}
	return a.lastTool, a.lastDiscover
}

// name is what a connection of plugin may be told of. It is named where the person may be given the list of the plugin's
// connections: what the list_connections tool says, after its question where it has one.
func (a *catalogAccess) name(plugin, owner, connection string) connectionName {
	of := connectionOf{plugin: plugin, owner: owner, connection: connection}
	told, judged := a.named[of]
	if !judged {
		told = a.cfg.PluginOn(plugin) && agentout.ShownAsIs(connection, agentout.IdentifierBytes) &&
			a.cfg.connectionAllowed(Scope{PluginID: plugin, OwnerID: owner, ConnectionID: connection})
		a.named[of] = told
	}
	return connectionName{told: told, named: told && a.listed(plugin) && a.may(sayGate{plugin: plugin, connection: ""})}
}

// access is the rule as the catalog asks it.
func (a *catalogAccess) access() toolcatalog.Access {
	return toolcatalog.Access{
		Entry: func(entry *toolcatalog.Entry) bool {
			tool, _ := a.tools(entry)
			// A tool of no connection is judged here alone: the policy may have moved since it was published.
			return tool != nil && (tool.Scope == ScopeConnection || a.cfg.offered(*tool))
		},
		Runs: func(entry *toolcatalog.Entry, connection string) bool {
			tool, discover := a.tools(entry)
			return tool != nil && a.runsOn(tool, discover, connection)
		},
		Named: func(plugin, owner, connection string) bool {
			return a.name(plugin, owner, connection).named
		},
		Connection: func(plugin, owner, connection string) bool {
			return a.name(plugin, owner, connection).told
		},
	}
}

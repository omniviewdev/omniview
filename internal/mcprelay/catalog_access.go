package mcprelay

import (
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
)

// The tools of the catalog judge every entry by one rule. Each entry has one subject, the published tool that runs it today,
// and an entry is told of, described and called only where that tool is: the rule cannot be wider than tools/list and the
// calls of the published tools.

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
	// opGroups are the groups of the grouped tools, by operation.
	opGroups map[string]string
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
		opGroups: opGroups,
	}
	for _, tool := range r.published {
		switch {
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

// access is the rule as the catalog asks it.
func (a *catalogAccess) access() toolcatalog.Access {
	return toolcatalog.Access{
		Entry: func(entry *toolcatalog.Entry) bool {
			tool := a.subject(entry)
			// A tool of no connection is judged here alone: the policy may have moved since it was published.
			return tool != nil && (tool.Scope == ScopeConnection || a.cfg.GlobalEnabled(*tool))
		},
		Runs: func(entry *toolcatalog.Entry, connection string) bool {
			tool := a.subject(entry)
			return tool != nil && agentout.ShownAsIs(connection, agentout.IdentifierBytes) &&
				a.cfg.ConnectionEnabled(entry.Plugin, connection, *tool)
		},
		Connection: func(plugin, owner, connection string) bool {
			return a.cfg.PluginOn(plugin) && agentout.ShownAsIs(connection, agentout.IdentifierBytes) &&
				a.cfg.connectionAllowed(Scope{PluginID: plugin, OwnerID: owner, ConnectionID: connection})
		},
	}
}

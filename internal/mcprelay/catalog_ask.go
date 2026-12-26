package mcprelay

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
)

// What a direct tool gives only after a question, a tool of the catalog gives only after the same question. This is the one
// place that says which question each thing needs:
//
//	the ids and names of the connections of a plugin           <plugin>_list_connections
//	the types, operations, actions and schemas of what a       <plugin>_resource_discover on that connection
//	connection holds
//	what a call reads or changes                               the tool that runs the entry: the call is that tool's call
//
// The list of the catalog asks the first for each plugin that it lists. A description asks the second for what it reads. A
// search asks both of a connection that it names, and else gives neither: it leaves out what would need a yes.

// sayGate is what a person may be asked about before it is said: the connections of plugin, where connection is "", else
// what that connection of plugin holds.
type sayGate struct{ plugin, connection string }

// sayState is where a question of one reply stands.
type sayState uint8

const (
	unjudged sayState = iota
	needsAsking
	maySay
	refusedToSay
)

// asker is the tool whose question a person is asked before q is said, or nil.
func (a *catalogAccess) asker(q sayGate) *ToolInfo {
	if q.connection == "" {
		if tool := a.lists[q.plugin]; tool != nil && a.cfg.Confirm(q.plugin, "", *tool) {
			return tool
		}
		return nil
	}
	if tool := a.groups[subjectKey{plugin: q.plugin, name: discoverGroup, owner: ""}]; tool != nil && a.cfg.Confirm(q.plugin, q.connection, *tool) {
		return tool
	}
	return nil
}

// judge is where q stands: the policy says once whether it needs asking, and [Relay.ask] writes what the person said.
func (a *catalogAccess) judge(q sayGate) sayState {
	at := a.answers[q]
	if at == unjudged {
		at = maySay
		if a.asker(q) != nil {
			at = needsAsking
		}
		a.answers[q] = at
	}
	return at
}

// may says whether q may be said: nobody is asked about it, or the person said yes for this reply.
func (a *catalogAccess) may(q sayGate) bool { return a.judge(q) == maySay }

// ask asks the person about q where that is still open, once for a reply, and says whether q may be said. The question is a
// call of the direct tool, so that what is asked, the audit events and what an answer is remembered by are those of the
// direct call. Nothing of it is dispatched.
func (r *Relay) ask(ctx context.Context, req *mcp.CallToolRequest, view *catalogAccess, q sayGate) bool {
	if view.judge(q) != needsAsking {
		return view.may(q)
	}
	view.answers[q] = refusedToSay
	tool := view.asker(q)
	var arguments any = struct{}{}
	if q.connection != "" {
		arguments = map[string]any{actions.MCPConnectionID: q.connection, groupOperationArg: "catalog", argArguments: struct{}{}}
	}
	raw, err := json.Marshal(arguments)
	if err != nil {
		return false
	}
	result, err := r.callTool(context.WithValue(ctx, askOnlyKey{}, true), req, *tool, raw,
		calledAs{name: tool.MCPName, connections: connectionsToolName, digest: "", entry: "", title: ""})
	if err == nil && result != nil && !result.IsError {
		view.answers[q] = maySay
	}
	return view.may(q)
}

// askOnlyKey marks a call that the catalog makes of a tool to ask its question: nothing of it is dispatched.
type askOnlyKey struct{}

// searched is the rule of a search: [catalogAccess.access], without what a person is asked about before it is said. A
// description and a call keep the whole rule: the one asks before it reads, and the other is the call of its tool.
func (a *catalogAccess) searched() toolcatalog.Access {
	out := a.access()
	runs := out.Runs
	out.Runs = func(entry *toolcatalog.Entry, connection string) bool {
		if !runs(entry, connection) {
			return false
		}
		if entry.Lane != toolcatalog.LaneOp && entry.Lane != toolcatalog.LaneAction {
			return true
		}
		if a.may(sayGate{plugin: entry.Plugin, connection: connection}) {
			return true
		}
		a.withheld = true
		return false
	}
	return out
}

// prepareSearch asks what a search of the connections that query names would give of each, their names and what they hold,
// and connects those that are not connected. A connection that the agent may not be told of is asked about by no one. It
// answers what the reply says of what is not listed, or "": of a search that names no connection, which connections are not
// connected.
func (r *Relay) prepareSearch(
	ctx, agent context.Context, req *mcp.CallToolRequest, view *catalogAccess, query toolcatalog.Query,
) string {
	inventory := r.builder.Snapshot().Inventory
	named := query.NamedConnections()
	if len(named) == 0 {
		return unconnectedNote(view.unconnected(inventory, query.Plugin))
	}
	note := ""
	for _, connection := range named {
		for _, of := range holders(inventory, connection) {
			// A plugin that the search rules out has no row to give: nobody is asked about it, and nothing of it is connected.
			if !query.AllowsPlugin(of.plugin) || !view.name(of.plugin, of.owner, connection).told || !r.ask(ctx, req, view, sayGate{plugin: of.plugin, connection: ""}) || of.owner != "" {
				continue
			}
			r.ask(ctx, req, view, sayGate{plugin: of.plugin, connection: connection})
			if _, failed := r.connect(ctx, agent, req, view, of.plugin, connection); failed != "" {
				note = failed
			}
		}
	}
	return note
}

// holders are the plugins whose connections, their own or lent to them, hold the id connection, in order.
func holders(inventory toolcatalog.Inventory, connection string) []connectionTools {
	found := map[connectionTools]bool{}
	for _, held := range []map[string][]string{inventory.Configured, inventory.Connected} {
		for plugin, ids := range held {
			if slices.Contains(ids, connection) {
				found[connectionTools{plugin: plugin, owner: ""}] = true
			}
		}
	}
	for _, loan := range inventory.Lent {
		if loan.Connection == connection {
			found[connectionTools{plugin: loan.Consumer, owner: loan.Owner}] = true
		}
	}
	return slices.SortedFunc(maps.Keys(found), compareRoutes)
}

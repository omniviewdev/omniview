package mcprelay

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The catalog holds what the resources of a connection are only while it is connected. A tool of the catalog that names a
// connection connects it, as a direct call would. One that names none connects nothing, which could start every login of
// every connection, and says which are not connected.

const (
	noteStartFailed     = "The connection could not be started."
	noteNameToConnect   = "Name one as connection_id to connect it."
	noteUnconnected     = "Resources of connections that are not connected are not listed: "
	noteSomeUnconnected = "Some connections are not connected, so their resources are not listed. " + noteNameToConnect
	// maxNamedUnconnected is how many connections a note names.
	maxNamedUnconnected = 5
)

var errNotStarted = errors.New("the plugin answered that the connection is not up")

// pluginOf is the plugin that the id of an entry is of.
func pluginOf(entryID string) string {
	plugin, _, _ := strings.Cut(entryID, "/")
	return plugin
}

// connect connects connection of plugin where it is configured and not connected, as a call of the plugin's discover tool
// would: only where the agent may use that tool on it, and after that tool's question where it has one. It returns when the
// catalog has read what the connection holds, or ctx ends. agent is the context of the agent's session. It answers why the
// connection that it was to start is not up, a code and a note, or nothing.
func (r *Relay) connect(
	ctx, agent context.Context, req *mcp.CallToolRequest, view *catalogAccess, plugin, connection string,
) (string, string) {
	inventory := r.builder.Snapshot().Inventory
	if !slices.Contains(inventory.Configured[plugin], connection) || slices.Contains(inventory.Connected[plugin], connection) {
		return "", ""
	}
	discover := view.groups[subjectKey{plugin: plugin, name: discoverGroup, owner: ""}]
	if discover == nil || !view.name(plugin, "", connection).told || !view.cfg.ConnectionEnabled(plugin, connection, *discover) {
		return "", ""
	}
	gate := sayGate{plugin: plugin, connection: connection}
	if !r.ask(ctx, req, view, gate) {
		return codeForbidden, noteNeedsYes
	}
	// view is the policy from before any question was open: a person who has since asked to be asked here is not passed over.
	if view.asker(gate) == nil && r.catalogAccess().asker(gate) != nil {
		return "", ""
	}
	bound, _, err := r.authority.BindDescribe(agent, plugin, connection, []ToolInfo{*discover}, true)
	if err != nil {
		return "", "" // The person's choice moved.
	}
	// As long as a direct call may take: a login that is left open ends with it.
	limited, end := context.WithTimeout(bound, toolCallTimeout)
	defer end()
	status, err := r.connections.StartConnection(limited, plugin, connection)
	switch {
	case resourcev2.ErrorCode(err) == codeUnsupported:
		err = nil
	case err == nil && status.Status != "" && status.Status != sdktypes.ConnectionStatusConnected:
		err = errNotStarted // A plugin answers for a connection that it cannot reach with its status.
	}
	if r.authority.EndRead(bound, err) != nil {
		return codeNotConnected, noteStartFailed
	}
	r.builder.Request()
	wait, cancel := context.WithTimeout(ctx, r.readTimeout)
	defer cancel()
	r.builder.WaitContext(wait)
	return "", ""
}

// unconnected are the connections of plugin, or of every plugin where it is "", that the agent may connect and whose
// resources are not listed until it does: the ids of those that may be named without a question, and whether there are
// others.
func (a *catalogAccess) unconnected(inventory toolcatalog.Inventory, plugin string) ([]string, bool) {
	var named []string
	more := false
	for of, ids := range inventory.Configured {
		discover := a.groups[subjectKey{plugin: of, name: discoverGroup, owner: ""}]
		if plugin != "" && of != plugin || discover == nil {
			continue
		}
		for _, id := range ids {
			if slices.Contains(inventory.Connected[of], id) || !a.cfg.ConnectionEnabled(of, id, *discover) {
				continue
			}
			switch name := a.name(of, "", id); {
			case !name.told:
			case name.named:
				named = append(named, id)
			default:
				more = true
			}
		}
	}
	slices.Sort(named)
	return slices.Compact(named), more
}

// unconnectedNote says what [catalogAccess.unconnected] found, and is "" where that is nothing.
func unconnectedNote(named []string, more bool) string {
	if len(named) == 0 {
		if more {
			return noteSomeUnconnected
		}
		return ""
	}
	note := noteUnconnected + strings.Join(named[:min(len(named), maxNamedUnconnected)], ", ")
	if over := len(named) - maxNamedUnconnected; over > 0 {
		note += " and " + strconv.Itoa(over) + " more"
	}
	return note + ". " + noteNameToConnect
}

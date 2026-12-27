package mcprelay

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The catalog holds what the resources of a connection are only while it is connected. A tool of the catalog that names a
// connection connects it, as a direct call would. One that names none connects nothing, which could start every login of
// every connection, and says which are not connected.

const (
	noteStartFailed     = "The connection could not be started."
	noteStillStarting   = "The connection is still starting. Ask again."
	noteAwaitsSignIn    = "The connection waits for a person to sign in. Ask again once they have."
	noteNeedsSignIn     = "The connection needs a sign-in. Ask the person to sign in, then ask again."
	noteStartSlow       = "The connection did not start in time. It may be waiting for a person to sign in."
	notePolicyMoved     = "The permission changed. Call again."
	noteNameToConnect   = "Name one as connection_id to connect it."
	noteUnconnected     = "Resources of connections that are not connected are not listed: "
	noteSomeUnconnected = "Some connections are not connected, so their resources are not listed. " + noteNameToConnect
	// maxNamedUnconnected is how many connections a note names.
	maxNamedUnconnected = 5
)

// notUp says why a connection that was started is not up, or nothing where it is. A plugin answers for one that it cannot
// reach with its status, and the host refuses an agent a start that would sign in.
func notUp(status sdktypes.ConnectionStatus, err error) string {
	switch code := resourcev2.ErrorCode(err); {
	case code == codeUnauthorized:
		return noteNeedsSignIn
	case code == codeTimeout || errors.Is(err, context.DeadlineExceeded):
		return noteStartSlow
	case errors.Is(err, resource.ErrConnectionDisconnected):
		return resource.ConnectionDisconnectedSentence
	case errors.Is(err, resource.ErrPluginKeepsStopping):
		return resource.PluginKeepsStoppingSentence
	case err != nil:
		return noteStartFailed
	}
	switch {
	case status.Status == "" || status.Status == sdktypes.ConnectionStatusConnected:
		return ""
	case status.Status == sdktypes.ConnectionStatusPending && status.WaitsFor == sdktypes.ConnectionWaitsForLogin:
		return noteAwaitsSignIn
	case status.Status == sdktypes.ConnectionStatusPending:
		return noteStillStarting
	case status.Status == sdktypes.ConnectionStatusUnauthorized:
		return noteNeedsSignIn
	case status.Status == sdktypes.ConnectionStatusTimeout:
		return noteStartSlow
	}
	return noteStartFailed
}

// startFor starts a connection for an agent, for as long as tools stay on for it: the start can outlive the call.
func (r *Relay) startFor(ctx context.Context, plugin, connection string, tools ...ToolInfo) (sdktypes.ConnectionStatus, error) {
	return r.connections.StartConnection(resource.ForAgent(ctx, r.authority.standing(plugin, connection, tools)), plugin, connection)
}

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
	// As long as a direct call may take. The start goes on after it, and the next call joins it.
	limited, end := context.WithTimeout(bound, toolCallTimeout)
	defer end()
	status, err := r.startFor(limited, plugin, connection, *discover)
	if resourcev2.ErrorCode(err) == codeUnsupported {
		status, err = sdktypes.ConnectionStatus{}, nil //nolint:exhaustruct // A plugin of no start says nothing of one.
	}
	if errors.Is(r.authority.EndRead(bound, err), errResultRetired) {
		return codeUnavailable, notePolicyMoved
	}
	if note := notUp(status, err); note != "" {
		return codeNotConnected, note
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

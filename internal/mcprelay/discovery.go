package mcprelay

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Discovery follows changes. The tool list of the relay is a projection (project) of the tool catalog that the relay's
// builder makes, and nothing wakes it on a clock: each input tells the builder when it changed, and its Request coalesces
// the calls, so that a burst of changes costs one more build and no change costs none.
//
//	input of a build                      told by                                                    where
//	the actions of the plugins            the connections' OnInventoryChange: a plugin started       Options.Connections
//	                                      or stopped
//	the tools of the host's families      toolcatalog.HostTools.Subscribe                            Options.HostTools
//	the connections each plugin lists     the connections' OnInventoryChange: a plugin started       Options.Connections
//	                                      or stopped, a profile saved, imported, reset or removed,
//	                                      connections found again
//	the readiness of each connection      the same: a start, a stop, and the loss or the recovery    Options.Connections
//	                                      that the host's own health checks find
//	the connections a plugin may borrow   BorrowedChanged: a plugin started, stopped or was          Options.BorrowedChanged
//	                                      replaced; and the owner's connections, as above
//	the policy                            the settings service: each change projects over the        settings.go
//	                                      inventory at once and reads none of it
//
// What a client lists is the tool set of the server. The server tells every session that the list changed when a tool is added, and when a tool is removed that it held, so the relay adds a tool only when what a client
// lists of it is new (sameListing) and removes one only when it was listed: a change that does not change the list tells no session. A tool whose host-only parts changed (the generation of its plugin, its consent) is
// published as it is now and served so (listedHandler). The notification carries no data: a client lists again.
//
// A signal that is missed does not leave the list wrong for good. Each build reads every input again, so any later signal repairs an input that told nobody. And no discovery is trusted for ever: each says how long of
// the relay's clock it may be trusted without a signal, and the next tools/list or tools/call of any session after that asks for another (askWhenAged). That is a test of the time of a request and not a timer: it wakes
// nothing, a relay that nobody asks does nothing at all, and a request waits for nothing: it is answered from the list as published, and a session is told if the new discovery changed it. A discovery that could not read the
// connections of the host is trusted for less. Only a transient failure of the states may reuse readiness, once and only for profiles the host still lists.
const (
	methodToolsList = "tools/list"
	methodToolsCall = "tools/call"
	// trustComplete is how long of the relay's clock a discovery that read every input is trusted without a signal: the most that a signal that nobody sent leaves the list wrong for a client that asks.
	trustComplete = 5 * time.Minute
	// trustPartial is how long a discovery that could not read the connections of the host is trusted: the least between two discoveries that requests ask for because of it.
	trustPartial = 30 * time.Second
)

// inventoryTrust is how long a discovery is trusted without a signal: complete says that it read every input.
func inventoryTrust(complete bool) time.Duration {
	if complete {
		return trustComplete
	}
	return trustPartial
}

// toolListing is what the relay does to the list that sessions are given: the tool set of the server. The server tells the sessions when a tool is added or a held tool is removed, so what a test sees of this seam is
// what the sessions are told.
type toolListing interface {
	AddTool(tool *mcp.Tool, handler mcp.ToolHandler)
	RemoveTools(names ...string)
}

var _ toolListing = (*mcp.Server)(nil)

// sameListing says whether two tools are listed alike: what tools/list tells a client of them is the same.
func sameListing(a, b ToolInfo) bool {
	return reflect.DeepEqual(mcpTool(a), mcpTool(b))
}

// listedHandler is what the server holds for a published tool. It serves the tool as it is published when the call arrives, so a change that only the host uses rebinds the tool without listing it again.
func (r *Relay) listedHandler(name string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		r.mu.Lock()
		tool, listed := r.published[name]
		r.mu.Unlock()
		if !listed {
			return errorResult(disabledTool(name)), nil
		}
		return r.handler(tool)(ctx, req)
	}
}

// The native controller can isolate a failed plugin and limit a call's read
// to one plugin. Other connection services offer only the strict aggregate.
func (r *Relay) connectionStates(ctx context.Context, pluginID string) (map[string][]resource.ConnectionState, error) {
	if source, ok := r.connections.(interface {
		DiscoverConnectionStates(context.Context, string) (map[string][]resource.ConnectionState, error)
	}); ok {
		return source.DiscoverConnectionStates(ctx, pluginID)
	}
	return r.connections.GetAllConnectionStates(ctx)
}

// noteStillReading is said instead of a refusal of a connection while the plugin's first list has not come.
const (
	noteStillReading    = "The plugin is still reading its connections. Ask again shortly."
	refusalStillReading = codeUnavailable + ": " + noteStillReading
)

// stillReading says that the host does not have the first list of one of these plugins' connections yet: of none of their
// connections can it be said that it is not there.
func (r *Relay) stillReading(ctx context.Context, plugins ...string) bool {
	source, ok := r.connections.(interface {
		ReadingConnections(context.Context) ([]string, error)
	})
	if !ok {
		return false
	}
	reading, err := source.ReadingConnections(invocation.HostContext(ctx))
	return err == nil && slices.ContainsFunc(plugins, func(plugin string) bool { return slices.Contains(reading, plugin) })
}

// readConnections reads the connections of the host into inventory, which is complete until a read fails. A failure of
// the states that may pass is marked, so that the catalog keeps the last readiness once for the profiles still listed.
// The policy decides by the ids that were listed from here on, before the catalog is made of them (id_view.go); a list
// that could not be read leaves the ids of the last one that could.
func (r *Relay) readConnections(ctx context.Context, inventory *toolcatalog.Inventory) {
	inventory.Complete = false
	listed, err := r.connections.ListConnectionIdentities(ctx)
	if err != nil {
		return // no current profiles against which to check old IDs
	}
	inventory.Configured = configuredIDs(listed)
	r.takeView(viewOf(listed))
	states, err := r.connectionStates(ctx, "")
	if err == nil {
		inventory.Connected = connectedIDs(states)
		// A plugin whose states could not be read is left out with no error: it is named, and the rest stays complete.
		inventory.Unanswered = unanswered(inventory.Configured, states)
		inventory.Complete = true
		return
	}
	if errors.Is(err, access.ErrDenied) || errors.Is(err, fs.ErrPermission) {
		return
	}
	switch apperror.ForResource(err, "").Code {
	case codeTimeout, codeUnavailable, "CONNECTION_ERROR", "PROVIDER_ERROR":
		inventory.Transient = true
	}
}

// unanswered are the plugins of configured that states says nothing of, in order.
func unanswered(configured map[string][]string, states map[string][]resource.ConnectionState) []string {
	var silent []string
	for pluginID := range configured {
		if _, answered := states[pluginID]; !answered {
			silent = append(silent, pluginID)
		}
	}
	slices.Sort(silent)
	return silent
}

// configuredIDs is the ids of the connections that each plugin lists.
func configuredIDs(listed map[string][]resource.ConnectionIdentity) map[string][]string {
	ids := make(map[string][]string, len(listed))
	for pluginID, connections := range listed {
		for _, connection := range connections {
			ids[pluginID] = append(ids[pluginID], connection.ID)
		}
	}
	return ids
}

// connectedIDs is the ids of the connections that are connected and whose state could be read.
func connectedIDs(states map[string][]resource.ConnectionState) map[string][]string {
	ids := make(map[string][]string, len(states))
	for pluginID, connections := range states {
		ids[pluginID] = readyIDs(connections)
	}
	return ids
}

func readyIDs(states []resource.ConnectionState) []string {
	var ids []string
	for _, state := range states {
		if state.ReadinessError == nil && state.Readiness == sdktypes.ConnectionStatusConnected {
			ids = append(ids, state.Connection.ID)
		}
	}
	return ids
}

// askWhenAged is the receiving middleware that gives the inventory its next read once the last one is no longer trusted: a tools/list or a tools/call of any session asks for a discovery then. It does not wait for it.
func (r *Relay) askWhenAged() mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == methodToolsList || method == methodToolsCall {
				r.refreshAged()
			}
			result, err := next(ctx, method, req)
			if err != nil && method == methodToolsCall {
				if name, withdrawn := r.withdrawnTool(req, err); withdrawn {
					return errorResult(disabledTool(name)), nil
				}
			}
			return result, err
		}
	}
}

// The SDK looks up the handler after the middleware starts. If withdrawal
// won that race, give the same refusal as a handler already in flight.
// Never-offered names and argument errors on live tools stay SDK errors.
func (r *Relay) withdrawnTool(req mcp.Request, err error) (string, bool) {
	var lookup *jsonrpc.Error
	params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
	if !ok || !errors.As(err, &lookup) || lookup.Code != jsonrpc.CodeInvalidParams {
		return "", false
	}
	r.mu.Lock()
	listed, known := r.registered[params.Name]
	r.mu.Unlock()
	return params.Name, known && !listed
}

// refreshAged asks for a discovery when the one that the inventory comes from is no longer trusted. Until that discovery says how long it is trusted, the request that asked is the only one that does: the next may ask
// after trustPartial.
func (r *Relay) refreshAged() {
	r.mu.Lock()
	due := r.inventoryReady && r.loaded && !r.stopped
	if due {
		now := r.clock.Now()
		due = !now.Before(r.inventoryUntil)
		if due {
			r.inventoryUntil = now.Add(trustPartial)
		}
	}
	r.mu.Unlock()
	if due {
		r.builder.Request()
	}
}

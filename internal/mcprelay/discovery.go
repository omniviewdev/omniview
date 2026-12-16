package mcprelay

import (
	"context"
	"reflect"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Discovery follows changes. The tool list of the relay is a function of the inputs of discover, and nothing wakes it on a clock: each input tells the relay when it changed, and requestDiscovery coalesces the calls, so
// that a burst of changes costs one more discovery and no change costs none.
//
//	input of discover                     told by                                                    where
//	the tools of the plugins              the tools controller: a plugin's tools registered or       Options.Tools
//	                                      retired, or the plugin published as running
//	the tools of the host's families      HostTools.Subscribe                                        Options.HostTools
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
// A signal that is missed does not leave the list wrong for good. Each discovery reads every input again, so any later signal repairs an input that told nobody. And no discovery is trusted for ever: each says how long of
// the relay's clock it may be trusted without a signal, and the next tools/list or tools/call of any session after that asks for another (askWhenAged). That is a test of the time of a request and not a timer: it wakes
// nothing, a relay that nobody asks does nothing at all, and a request waits for nothing: it is answered from the list as published, and a session is told if the new discovery changed it. A discovery that could not read the
// connections of the host (a call failed or timed out) keeps what the last discovery read of them, which spares the list a flap that tells every session twice, and is trusted for less.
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
			return errorResult("tool is not available"), nil
		}
		return r.handler(tool)(ctx, req)
	}
}

// connectionInventory is what discovery read of the connections of the host: the ones each plugin lists, and the ones that are connected.
type connectionInventory struct {
	configured, connected map[string][]string
	// complete says that both were read. A read that failed leaves the value that the last discovery that read it found.
	complete bool
}

// readConnections reads the connections of the host. A read that fails (a plugin that is stopping, a call that timed out) says nothing of the connections, so it leaves what the last discovery read, and the discovery
// is trusted for less (trustPartial).
func (r *Relay) readConnections(ctx context.Context) connectionInventory {
	r.mu.Lock()
	inventory := connectionInventory{configured: orEmpty(r.configuredConnections), connected: orEmpty(r.discoveredConnections), complete: true}
	r.mu.Unlock()
	if profiles, err := r.connections.ListAllConnections(ctx); err == nil {
		inventory.configured = configuredIDs(profiles)
	} else {
		inventory.complete = false
	}
	if states, err := r.connections.GetAllConnectionStates(ctx); err == nil {
		inventory.connected = connectedIDs(states)
	} else {
		inventory.complete = false
	}
	return inventory
}

func orEmpty(ids map[string][]string) map[string][]string {
	if ids == nil {
		return map[string][]string{}
	}
	return ids
}

// configuredIDs is the ids of the connections that each plugin lists.
func configuredIDs(listed map[string][]sdktypes.Connection) map[string][]string {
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
		for _, state := range connections {
			if state.ReadinessError == nil && state.Readiness == sdktypes.ConnectionStatusConnected {
				ids[pluginID] = append(ids[pluginID], state.Connection.ID)
			}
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
			return next(ctx, method, req)
		}
	}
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
		r.requestDiscovery()
	}
}

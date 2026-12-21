package mcprelay

import (
	"context"
	"encoding/json"
	"slices"
	"sort"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// The connection actions and the plugin actions of a plugin are offered to an agent only when the plugin opted in with an
// explicit Presentation.Agent of true (actions.MCPConnectionActionEligible). The relay reads them from the hub, builds one
// tool of each and runs a call through the hub's pipeline, the one a window's run takes: the hub resolves the action from its
// own cache, asks nothing a second time (the relay asked) and, for an action that names a ConnectionOwner, mints the delegation
// of the borrowed connection after the person's consent, for that one call. Nothing here makes or holds a token.
//
// Every call of these tools is asked of the person, a read as well: they are tools of a plugin (AgentCustomTool).
// An action that did not opt in has no tool and no name: a call of its name is the unknown tool of a name that never existed.

// agentActionSource is the hub as the relay reads it: the actions that opted in to agents, and the ordinary list of a route.
type agentActionSource interface {
	ObserveAgentActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, actions.ActionObservation, error)
	ObserveActions(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, actions.ActionObservation, error)
}

// ownerObserver reads the catalog of a connection as one instance of it, which is what the relay pins of an owner's connection.
type ownerObserver interface {
	ObserveCatalog(ctx context.Context, pluginID string, route resourcev2.AccessRoute) (resourcev2.Catalog, resource.Observation, error)
}

// agentActionTools names and describes the tools of the opted-in descriptors of one plugin, as the tools of a plugin are
// named: <plugin>_<id>, held to the tool id rule, with the connection injected into the schema of a connection action. The
// answer of a hub action is a tagged value, which no output schema of the descriptor describes, so none is advertised.
//
// The tool is a projection of the action for an agent, and it is validated as one. An agent runs an action once, as a call: what
// only a window uses (that the answer follows records, how often, a dry run) is not part of the tool, and an action that declares
// it is offered all the same. The pin of the call and the consent bind the descriptor as the plugin declared it, all of it.
func agentActionTools(pluginID, pluginName string, list []sdkaction.Descriptor) []ToolInfo {
	descriptors := slices.Clone(list)
	sort.SliceStable(descriptors, func(i, j int) bool { return descriptors[i].ID < descriptors[j].ID })
	var infos []ToolInfo
	for i := range descriptors {
		declared := &descriptors[i]
		if !actions.MCPConnectionActionEligible(declared) {
			continue
		}
		projected := declared.Clone()
		projected.Follows, projected.MinIntervalMs, projected.Preview = nil, 0, ""
		info := toolInfo(pluginID, pluginName, projected, pluginTool)
		info.OutputSchema = nil
		if info.Status == StatusOK {
			digest, err := sdkaction.DescriptorDigest(*declared)
			if err != nil {
				info.Status = StatusInvalidSchema
			}
			info.descriptorDigest = digest
		}
		pin := declared.Clone()
		info.actionPin = &pin
		infos = append(infos, info)
	}
	return infos
}

// agentActionCatalog is the tools of the connection and plugin actions that every running plugin opted in to agents.
func (r *Relay) agentActionCatalog(ctx context.Context, declared map[string]tools.PluginTools, connected, configured map[string][]string) []ToolInfo {
	if r.connections == nil {
		return nil
	}
	source, ok := r.connections.(agentActionSource)
	if !ok {
		return nil
	}
	plugins, err := r.connections.ListPlugins(ctx)
	if err != nil {
		return nil
	}
	sort.Strings(plugins)
	r.mu.Lock()
	cfg := r.cfg
	r.mu.Unlock()
	var out []ToolInfo
	for _, id := range plugins {
		name := r.pluginName(id, declared)
		if list, _, listErr := source.ObserveAgentActions(ctx, id, resourcev2.AccessRoute{Connection: ""}); listErr == nil {
			out = append(out, agentActionTools(id, name, list)...)
		}
		route, found := r.listingConnection(ctx, &cfg, id, plugins, connected, configured)
		if !found {
			continue
		}
		if list, _, listErr := source.ObserveAgentActions(ctx, id, resourcev2.AccessRoute{Connection: route}); listErr == nil {
			out = append(out, agentActionTools(id, name, list)...)
		}
	}
	return out
}

// listingConnection names a connection to read the connection actions of plugin id under. The descriptors do not depend on the
// connection (the hub reads them with no catalog of the plugin), so any connection that the plugin may run on serves: its own, else
// one that it may borrow. A borrowed one is sent to the plugin on that route, so it is one that the plugin may use: started, granted
// and shared, exposed by the person for this plugin and not blocked under its owner, and lent by no other owner too. A plugin with no
// such connection has no connection to run a connection action on, and offers none: no id of a connection that fails any of it is sent.
func (r *Relay) listingConnection(ctx context.Context, cfg *Config, id string, plugins []string, connected, configured map[string][]string) (string, bool) {
	for _, ids := range [][]string{connected[id], configured[id]} {
		if len(ids) > 0 {
			return slices.Min(ids), true
		}
	}
	if r.borrowedConnections == nil {
		return "", false
	}
	return r.lentListingConnection(ctx, cfg, id, plugins)
}

// lentListingConnection is the borrowed half of listingConnection.
func (r *Relay) lentListingConnection(ctx context.Context, cfg *Config, id string, plugins []string) (string, bool) {
	owners := map[string]int{}
	candidates := map[string][]string{}
	for _, owner := range plugins {
		if owner == id {
			continue
		}
		if all, err := r.borrowedConnections(ctx, id, owner, false); err == nil {
			for _, connection := range all {
				owners[connection.ID]++
			}
		}
		started, err := r.borrowedConnections(ctx, id, owner, true)
		if err != nil {
			continue
		}
		for _, connection := range started {
			candidates[owner] = append(candidates[owner], connection.ID)
		}
	}
	var usable []string
	for owner, ids := range candidates {
		for _, connection := range ids {
			if owners[connection] == 1 && cfg.BorrowAllowed(id, owner, connection) {
				usable = append(usable, connection)
			}
		}
	}
	if len(usable) == 0 {
		return "", false
	}
	return slices.Min(usable), true
}

// hubPin is what the person is asked about, taken before the question. The plugin instance that runs the action and, for an action
// that borrows a connection, the owner's connection as one instance: a replacement of either under the same ids between the question
// and the dispatch is not what the person agreed to, so it ends the call and is refused at the dispatch.
type hubPin struct {
	observation actions.ActionObservation
	lifetimes   []context.Context
	owner       *ownerPin
}

type ownerPin struct {
	observer ownerObserver
	plugin   string
	route    resourcev2.AccessRoute
	observed resource.Observation
}

// fence runs at the last moment before the grant of the connection is made.
func (p *ownerPin) fence(ctx context.Context) error {
	_, now, err := p.observer.ObserveCatalog(invocation.HostContext(ctx), p.plugin, p.route)
	if err != nil || !now.Same(p.observed) {
		return resourcev2.NewError("RESET_REQUIRED", "The owner's connection changed.")
	}
	return nil
}

type hubPinKey struct{}

// pinHubAction reads the plugin's actions and the owner's connection at the route of the call and keeps what it read. A refusal is
// the closed sentence of the code. The descriptor must be the one the call is listed, asked and recorded for.
func (r *Relay) pinHubAction(ctx context.Context, tool ToolInfo, connection *sdktypes.Connection) (*hubPin, string) {
	source, ok := r.connections.(agentActionSource)
	if !ok {
		return nil, toolFailed
	}
	host := invocation.HostContext(ctx)
	var route resourcev2.AccessRoute
	if tool.Scope == ScopeConnection && connection != nil {
		route.Connection = connection.ID
	}
	var list []sdkaction.Descriptor
	var observation actions.ActionObservation
	var err error
	if tool.ConnectionOwner != "" {
		list, observation, err = source.ObserveAgentActions(host, tool.PluginID, route)
	} else {
		list, observation, err = source.ObserveActions(host, tool.PluginID, route, "")
	}
	if err != nil {
		return nil, safeToolFailure(resourcev2.ErrorCode(err))
	}
	index := slices.IndexFunc(list, func(d sdkaction.Descriptor) bool { return d.ID == tool.Name })
	if index < 0 || !actions.MCPConnectionActionEligible(&list[index]) {
		return nil, safeToolFailure("RESET_REQUIRED")
	}
	if digest, digestErr := sdkaction.DescriptorDigest(list[index]); digestErr != nil || digest != tool.descriptorDigest {
		return nil, safeToolFailure("RESET_REQUIRED")
	}
	pin := &hubPin{observation: observation, lifetimes: []context.Context{observation.Lifetime()}, owner: nil}
	if tool.ConnectionOwner == "" {
		return pin, ""
	}
	observer, ok := r.connections.(ownerObserver)
	if !ok || connection == nil {
		return nil, toolFailed
	}
	ownerRoute := resourcev2.AccessRoute{Connection: connection.ID}
	_, observed, err := observer.ObserveCatalog(host, tool.ConnectionOwner, ownerRoute)
	if err != nil {
		return nil, safeToolFailure(resourcev2.ErrorCode(err))
	}
	_, lifetime := observed.Generation()
	pin.lifetimes = append(pin.lifetimes, lifetime)
	pin.owner = &ownerPin{observer: observer, plugin: tool.ConnectionOwner, route: ownerRoute, observed: observed}
	return pin, ""
}

// dispatchHubAction runs the call of an action tool through the hub. The route is the connection the call was admitted for,
// the owner's when the action borrows one; the descriptor is the pin of the listing, which the hub checks against its own cache,
// and the observation of the pin is the instance that the person was asked about. The answer is a plugin's: it goes through the same
// reply path as the answer of any plugin's tool.
func (r *Relay) dispatchHubAction(ctx context.Context, tool ToolInfo, attempt *agentAttempt, args []byte) (*mcp.CallToolResult, error) {
	pin, _ := ctx.Value(hubPinKey{}).(*hubPin)
	if pin == nil {
		return nil, errAuthority
	}
	input, err := resourcev2.JSONToValue(args)
	if err != nil {
		return nil, actions.MCPPreflightError(err)
	}
	// A connection action names its route and a plugin action names none: there is no resource, no type and no operation ID,
	// and the hub alone sets a token.
	var request resourcev2.ActionRequest
	request.Action, request.Input, request.ExpectedDescriptor = tool.Name, input, tool.actionPin
	if attempt.connection != nil {
		request.Route = resourcev2.AccessRoute{Connection: attempt.connection.ID}
	}
	ctx = actions.WithActionObservation(ctx, pin.observation)
	if pin.owner != nil {
		ctx = actions.WithDelegationFence(ctx, pin.owner.fence)
	}
	value, err := actions.DispatchMCPConnectionAction(ctx, r.connections, tool.PluginID, request)
	// Keep native admission evidence even if retirement fences the reply.
	attempt.dispatched = err == nil || !attestedNotDispatched(err)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	reply, err := pluginToolResult(ctx, tool, attempt.connectionID(), &sdktools.Result{
		Content: []sdktools.Content{{Text: string(encoded)}}, StructuredContent: encoded, IsError: false, ErrorCode: "",
	})
	return checkedToolResult(reply, err)
}

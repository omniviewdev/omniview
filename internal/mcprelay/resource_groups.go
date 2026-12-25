package mcprelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Every plugin with resources is offered through five grouped tools,
// `<plugin>_resource_<group>`, one per kind of operation: discover, read,
// write, action and telemetry. A grouped tool names its operation in its
// arguments and is resolved against the live catalog of the connection it
// targets, so a plugin's hundreds of resource types are five tools whatever
// their number, and the tools are offered for a configured connection before
// it is connected: the first call starts it. Policy is applied to each group
// and connection; consent is bound to the operation the call resolves to.

const groupOperationArg = "operation"
const resourceReadGroup = "read"

// resourceTelemetryGroup is the group of the tools that read what a resource reports of itself: events, health, metrics and logs.
const resourceTelemetryGroup = "telemetry"

// resourceGroupOperation identifies a catalog operation without trusting a
// caller to supply provider bindings, target authority, or capability metadata.
type resourceGroupOperation struct {
	name, group, operation, verb string
	readOnly                     bool
	selector                     string
	routeLane                    bool
}

// resourceGroupOperations are the operations of the grouped tools, by group.
//
//nolint:goconst,exhaustruct // A table: each row names its operation as the catalog does and leaves unset the fields it does not use.
func resourceGroupOperations() []resourceGroupOperation {
	return []resourceGroupOperation{
		{name: "catalog", group: "discover", operation: "resource.Catalog", readOnly: true, routeLane: true},
		{name: "get", group: resourceReadGroup, operation: "resource.Get", readOnly: true},
		{name: "enumerate", group: resourceReadGroup, operation: "resource.Enumerate", readOnly: true},
		{name: "native_query", group: resourceReadGroup, operation: "resource.NativeQuery", readOnly: true, selector: "language"},
		{name: "create", group: resourceWriteGroup, operation: opResourceMutate, verb: "create"},
		{name: "update", group: resourceWriteGroup, operation: opResourceMutate, verb: "update"},
		{name: "delete", group: resourceWriteGroup, operation: opResourceMutate, verb: "delete"},
		{name: "action", group: resourceActionGroup, operation: opResourceAction, selector: "action"},
		{name: "scope_values", group: "discover", operation: "resource.ScopeValues", readOnly: true, routeLane: true},
		{name: "events", group: resourceTelemetryGroup, operation: opGetResourceEvents, readOnly: true, routeLane: true},
		{name: "health", group: resourceTelemetryGroup, operation: opGetHealth, readOnly: true, routeLane: true},
		{name: "metrics", group: resourceTelemetryGroup, operation: opMetricQuery, readOnly: true},
		{name: "logs", group: resourceTelemetryGroup, operation: "logs.CreateSession", readOnly: true},
	}
}

// resourceGroups are the groups, in the order their tools are listed.
func resourceGroups() []string {
	return []string{"discover", resourceReadGroup, resourceWriteGroup, resourceActionGroup, resourceTelemetryGroup}
}

// resourceGroupTools are the grouped resource tools of one plugin.
func resourceGroupTools(pluginID, pluginName string) []ToolInfo {
	operations := resourceGroupOperations()
	out := make([]ToolInfo, 0, len(resourceGroups()))
	for _, group := range resourceGroups() {
		properties := map[string]any{
			actions.MCPConnectionID: map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyMinLength: 1},
			groupOperationArg:       map[string]any{actions.SchemaKeyType: actions.SchemaTypeString},
			"resource_type":         map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyMinLength: 1, actions.SchemaKeyDescription: "Exact resource type from the " + pluginID + " resource catalog."},
			"arguments":             map[string]any{actions.SchemaKeyType: actions.SchemaTypeObject, actions.SchemaKeyDescription: "Arguments for the selected live resource tool, excluding connection_id."},
		}
		var alternatives []any
		readOnly := true
		for _, op := range operations {
			if op.group != group {
				continue
			}
			// In particular, action effects are unknown until exact resolution.
			readOnly = readOnly && op.readOnly
			required := []string{groupOperationArg}
			if op.operation != "resource.ScopeValues" && op.operation != "resource.Catalog" {
				required = append(required, "resource_type")
			}
			if op.selector != "" {
				properties[op.selector] = map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyMinLength: 1}
				required = append(required, op.selector)
			}
			alternatives = append(alternatives, map[string]any{
				actions.SchemaKeyProperties: map[string]any{groupOperationArg: map[string]any{actions.SchemaKeyConst: op.name}},
				actions.SchemaKeyRequired:   required,
			})
		}
		description := "Call " + ident.MCPName(pluginID, "resource_discover") + " with operation catalog to discover live types, operations and argument schemas. " +
			"Start the selected connection if needed, then invoke the matching advertised operation. Resource references retain their catalog authority."
		if group == resourceWriteGroup {
			description += " " + replacesWhole
		}
		out = append(out, ToolInfo{
			MCPName: ident.MCPName(pluginID, "resource_"+group), PluginID: pluginID, PluginName: pluginName, Name: "resource_" + group,
			Title:       titleName(pluginID, pluginName) + " resource " + group,
			Description: description,
			Scope:       ScopeConnection, ReadOnly: readOnly, Destructive: !readOnly,
			Idempotent: readOnly, OpenWorld: true, Status: StatusOK, Group: group,
			InputSchema: map[string]any{
				actions.SchemaKeyType:                 actions.SchemaTypeObject,
				actions.SchemaKeyProperties:           properties,
				actions.SchemaKeyRequired:             []string{actions.MCPConnectionID, groupOperationArg, "arguments"},
				actions.SchemaKeyOneOf:                alternatives,
				actions.SchemaKeyAdditionalProperties: false,
			},
		})
	}
	return out
}

func resourceGroupSelectedOperation(group string, raw []byte) (resourceGroupOperation, error) {
	var selection struct {
		Operation string `json:"operation"`
	}
	if err := json.Unmarshal(raw, &selection); err != nil {
		return resourceGroupOperation{}, err
	}
	for _, candidate := range resourceGroupOperations() {
		if candidate.group == group && candidate.name == selection.Operation {
			return candidate, nil
		}
	}
	return resourceGroupOperation{}, errors.New("invalid operation")
}

type resourceGroupArguments struct {
	Operation    string          `json:"operation"`
	ResourceType string          `json:"resource_type"`
	Arguments    json.RawMessage `json:"arguments"`
	Language     string          `json:"language"`
	Action       string          `json:"action"`
}

func parseResourceGroupArguments(op resourceGroupOperation, raw []byte) (resourceGroupArguments, error) {
	var request resourceGroupArguments
	if err := resourcev2.ValidateJSON(raw); err != nil {
		return request, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return request, groupArgumentError(err)
	}
	if request.Operation != op.name {
		return request, errors.New("invalid operation")
	}
	if len(request.Arguments) == 0 || string(request.Arguments) == "null" {
		return request, errors.New("arguments must be an object")
	}
	if request.ResourceType == "" && op.operation != "resource.ScopeValues" && op.operation != "resource.Catalog" {
		return request, errors.New("resource_type is required")
	}
	if (op.selector == "language" && request.Language == "") || (op.selector == "action" && request.Action == "") {
		return request, fmt.Errorf("%s is required", op.selector)
	}
	if (op.selector != "language" && request.Language != "") || (op.selector != "action" && request.Action != "") {
		return request, errors.New("unexpected operation selector")
	}
	return request, nil
}

// groupArgumentError is what an agent is told of arguments that do not decode: a fixed sentence, and the name of an argument that
// is not known, which the agent wrote, in the envelope and cut. The decoder's own words are not passed on.
func groupArgumentError(err error) error {
	const unknown = "json: unknown field "
	if rest, ok := strings.CutPrefix(err.Error(), unknown); ok {
		if name, unquoteErr := strconv.Unquote(rest); unquoteErr == nil {
			return errors.New("unknown argument " + echoed("", name))
		}
	}
	return errors.New("arguments are not valid")
}

// catalogArguments are what a call of the catalog operation asks for besides a resource type, which it names in its arguments:
// {"action": id} for one action in full, and {"after": key} for the tools that follow the last of a compact list.
func catalogArguments(arguments json.RawMessage) (string, string) {
	var asked struct {
		Action string `json:"action"`
		After  string `json:"after"`
	}
	if json.Unmarshal(arguments, &asked) != nil {
		return "", ""
	}
	return asked.Action, asked.After
}

// resolveResourceGroupTool chooses only a freshly observed catalog binding of
// the grouped tool's own plugin. The returned arguments have been checked
// against that binding's complete MCP schema.
//
//nolint:cyclop,gocognit,gocyclo // One pass keeps the selection and its checks in one place.
func resolveResourceGroupTool(op resourceGroupOperation, pluginID, connectionID string, raw []byte, catalog []ToolInfo) (ToolInfo, []byte, error) {
	request, err := parseResourceGroupArguments(op, raw)
	if err != nil {
		return ToolInfo{}, nil, err
	}
	var original map[string]json.RawMessage
	if err := json.Unmarshal(request.Arguments, &original); err != nil || original == nil {
		return ToolInfo{}, nil, errors.New("arguments must be an object")
	}
	if _, exists := original[actions.MCPConnectionID]; exists {
		return ToolInfo{}, nil, errors.New("arguments must not contain connection_id")
	}
	if op.routeLane && op.operation != "resource.ScopeValues" && op.operation != "resource.Catalog" {
		var reference struct {
			Address struct {
				Type string `json:"type"`
			} `json:"address"`
		}
		if err := json.Unmarshal(original["reference"], &reference); err != nil || reference.Address.Type != request.ResourceType {
			return ToolInfo{}, nil, errors.New("reference type does not match resource_type")
		}
	}
	var args map[string]any
	if err := json.Unmarshal(request.Arguments, &args); err != nil || args == nil {
		return ToolInfo{}, nil, errors.New("arguments must be an object")
	}
	var selected *ToolInfo
	for i := range catalog {
		tool := &catalog[i]
		b := tool.Resource
		if tool.Status != StatusOK || tool.PluginID != pluginID || b == nil || b.PluginID != pluginID || b.Route.Connection != connectionID || b.Operation != op.operation || b.Verb != op.verb {
			continue
		}
		if b.Operation == opResourceAction && !actions.MCPResourceActionEligible(b.ActionDescriptor) {
			continue
		}
		if b.Types != nil {
			if _, ok := b.Types[request.ResourceType]; !ok {
				continue
			}
		} else if op.operation != "resource.ScopeValues" && b.Type != request.ResourceType {
			continue
		}
		if op.selector == "language" && b.Language != request.Language || op.selector == "action" && b.Action != request.Action {
			continue
		}
		if selected != nil {
			return ToolInfo{}, nil, errors.New("ambiguous resource operation in catalog")
		}
		selected = tool
	}
	if selected == nil {
		return ToolInfo{}, nil, errors.New("resource operation is not advertised for this connection and type")
	}
	// Said before the schema, which would only say that the arguments do not match it.
	if selected.Resource.Operation == opMetricQuery {
		var requested struct {
			MetricIDs []string `json:"metricIDs"`
		}
		// Arguments that do not decode as this are for the schema to refuse.
		if json.Unmarshal(request.Arguments, &requested) == nil {
			if unlisted := selected.Resource.listsMetrics(requested.MetricIDs); unlisted != nil {
				return ToolInfo{}, nil, unlisted
			}
		}
	}
	args[actions.MCPConnectionID] = connectionID
	schemaJSON, err := json.Marshal(selected.InputSchema)
	if err != nil {
		return ToolInfo{}, nil, err
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(schemaJSON, &schema); err != nil {
		return ToolInfo{}, nil, err
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		return ToolInfo{}, nil, err
	}
	if err := resolved.Validate(args); err != nil {
		return ToolInfo{}, nil, errors.New("arguments do not match live resource schema")
	}
	encoded, err := json.Marshal(original)
	if err != nil {
		return ToolInfo{}, nil, err
	}
	return *selected, encoded, nil
}

type resourceGroupDescriptor struct {
	Name         string         `json:"name"`
	Title        string         `json:"title"`
	Description  string         `json:"description"`
	ReadOnly     bool           `json:"read_only"`
	Destructive  bool           `json:"destructive"`
	Idempotent   bool           `json:"idempotent"`
	OpenWorld    bool           `json:"open_world"`
	ResourceType string         `json:"resource_type,omitempty"`
	Operation    string         `json:"operation"`
	Language     string         `json:"language,omitempty"`
	Action       string         `json:"action,omitempty"`
	InputSchema  map[string]any `json:"input_schema"`
}

// resourceGroupCatalogDescriptors are what the catalog operation answers: each
// live operation of one plugin's catalog, under the grouped tool that runs it.
func resourceGroupCatalogDescriptors(pluginID string, catalog []ToolInfo) []resourceGroupDescriptor {
	operations := resourceGroupOperations()
	descriptors := make([]resourceGroupDescriptor, 0, len(catalog))
	for _, item := range catalog {
		b := item.Resource
		if item.Status != StatusOK || item.PluginID != pluginID || b == nil || b.PluginID != pluginID {
			continue
		}
		if b.Operation == opResourceAction && !actions.MCPResourceActionEligible(b.ActionDescriptor) {
			continue
		}
		for _, op := range operations {
			if b.Operation != op.operation || b.Verb != op.verb {
				continue
			}
			descriptor := resourceGroupDescriptor{
				Name: ident.MCPName(pluginID, "resource_"+op.group), Title: item.Title, Description: item.Description,
				ReadOnly: item.ReadOnly, Destructive: item.Destructive, Idempotent: item.Idempotent, OpenWorld: item.OpenWorld, ResourceType: b.Type,
				Operation: op.name, Language: b.Language, Action: b.Action, InputSchema: item.InputSchema,
			}
			if b.Types == nil {
				descriptors = append(descriptors, descriptor)
				break
			}
			types := make([]string, 0, len(b.Types))
			for resourceType := range b.Types {
				types = append(types, resourceType)
			}
			sort.Strings(types)
			for _, resourceType := range types {
				descriptor.ResourceType = resourceType
				descriptors = append(descriptors, descriptor)
			}
			break
		}
	}
	return descriptors
}

// dispatchResourceGroup runs one call of a grouped tool: it starts the
// connection (a provider without a connection lifecycle has nothing to
// start), reads the connection's live catalog, and either answers it (the
// catalog operation) or resolves the operation the call names in it.
func (r *Relay) dispatchResourceGroup(ctx context.Context, t ToolInfo, connection *sdktypes.Connection, argsJSON []byte) (*mcp.CallToolResult, error) {
	if t.Group == "" || connection == nil || connection.ID == "" || r.connections == nil {
		return nil, errors.New("invalid grouped resource invocation")
	}
	size := agentout.ResponseBytesFrom(ctx)
	op, err := resourceGroupSelectedOperation(t.Group, argsJSON)
	if err != nil {
		return errorFitting(err.Error(), size), nil
	}
	request, err := parseResourceGroupArguments(op, argsJSON)
	if err != nil {
		return errorFitting(err.Error(), size), nil
	}
	if _, err = r.connections.StartConnection(ctx, t.PluginID, connection.ID); err != nil && resourcev2.ErrorCode(err) != codeUnsupported {
		return nil, err
	}
	var selection resourceActionSelection
	var left notOffered
	selection.notOffered = &left
	switch op.operation {
	case "resource.Catalog":
		selection.listing, selection.listedType = true, request.ResourceType
	case opResourceAction:
		selection.exactType = request.ResourceType
	}
	route := ResourceRoute{PluginID: t.PluginID, PluginName: t.PluginName, Route: resourcev2.AccessRoute{Connection: connection.ID}}
	catalog, err := buildResourceCatalog(ctx, r.connections, []ResourceRoute{route},
		ResourceReaders{Logs: r.logs, LogsV2: r.logsV2, Metrics: r.metrics, Facts: r.facts}, selection)
	if err != nil {
		return nil, err
	}
	finalizeCatalog(catalog)
	if op.operation == "resource.Catalog" {
		action, after := catalogArguments(request.Arguments)
		return catalogResult(ctx, t.PluginID, connection.ID, catalogRequest{resourceType: request.ResourceType, action: action, after: after, notOffered: left},
			resourceGroupCatalogDescriptors(t.PluginID, catalog))
	}
	tool, args, err := resolveResourceGroupTool(op, t.PluginID, connection.ID, argsJSON, catalog)
	if err != nil {
		return errorFitting(err.Error(), size), nil
	}
	return r.dispatchResolvedResource(ctx, tool, args)
}

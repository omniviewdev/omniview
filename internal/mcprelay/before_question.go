package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// beforeQuestionTimeout is how long the look at the arguments may hold up the question.
const beforeQuestionTimeout = 10 * time.Second

// cannotRun is the refusal of a call whose arguments are wrong, and nil for one that may run. It is asked before a person is, so that nobody decides about a call that
// can do nothing. It decides nothing else: the arguments are checked again, against what the plugin offers then, when the call begins.
func (r *Relay) cannotRun(ctx context.Context, tool ToolInfo, connection *sdktypes.Connection, args []byte) *mcp.CallToolResult {
	switch {
	case tool.Group != "":
		if err := r.groupCannotRun(ctx, tool, connection, args); err != nil {
			return r.refusalResult(err.Error())
		}
	case tool.Host:
		r.mu.Lock()
		call, ok := r.hostCalls[tool.MCPName]
		r.mu.Unlock()
		if ok && call.digest == tool.descriptorDigest && !validHostToolJSON(call.input, args) {
			return r.refusalResult(toolShapeRefused)
		}
	case tool.actionPin != nil:
		if err := pluginToolCannotRun(tool, args); err != nil {
			return r.refusalResult(err.Error())
		}
	}
	return nil
}

// pluginToolCannotRun asks what the hub asks of the input of an action.
func pluginToolCannotRun(tool ToolInfo, args []byte) error {
	input, err := resourcev2.JSONToValue(args)
	if err == nil && resourcev2.ValidateActionInput(*tool.actionPin, input) == nil {
		return nil
	}
	var schema jsonschema.Schema
	var sent map[string]any
	encoded, err := json.Marshal(tool.actionPin.ParamsSchema)
	if err != nil || json.Unmarshal(encoded, &schema) != nil || json.Unmarshal(args, &sent) != nil {
		return errors.New(toolShapeRefused)
	}
	return shapeRefusal(tool.PluginID, toolShapeRefused, &schema, sent)
}

// groupCannotRun looks at a call of a grouped tool as far as it can without doing anything. To start a connection is what the first question is about, so a call to one that
// is not started is looked at without its catalog. The catalog is read as the host, for no run: what is found is bound to nothing.
func (r *Relay) groupCannotRun(ctx context.Context, tool ToolInfo, connection *sdktypes.Connection, args []byte) error {
	op, err := resourceGroupSelectedOperation(tool.Group, args)
	if err != nil {
		return err
	}
	request, err := parseResourceGroupArguments(op, args)
	if err != nil {
		return err
	}
	if connection == nil || op.operation == opResourceCatalog || !slices.Contains(r.readyConnections(ctx, tool.PluginID), connection.ID) {
		return nil
	}
	ctx, cancel := context.WithTimeout(invocation.HostContext(ctx), beforeQuestionTimeout)
	defer cancel()
	// Its actions are read as a list is: with no observation, and so with no evidence of a run.
	selection := resourceActionSelection{all: false, exactType: "", listing: op.operation == opResourceAction, listedType: request.ResourceType, notOffered: nil}
	route := ResourceRoute{PluginID: tool.PluginID, PluginName: tool.PluginName, Route: resourcev2.AccessRoute{Connection: connection.ID}}
	catalog, err := buildResourceCatalog(ctx, r.connections, []ResourceRoute{route},
		ResourceReaders{Logs: r.logs, LogsV2: r.logsV2, Metrics: r.metrics, Facts: r.facts}, selection)
	if err != nil {
		return nil // Nothing is known of the arguments: the call begins as it always did, and says what is wrong.
	}
	finalizeCatalog(catalog)
	_, _, err = resolveResourceGroupTool(op, tool.PluginID, connection.ID, args, catalog)
	return err
}
